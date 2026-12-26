# AGENTS.md

Chunk Panel: Go single binary hosting panel for root/systemd Linux. SQLite via `modernc.org/sqlite` (no CGO). UI docs and user-facing text are Indonesian; keep new strings Indonesian.

## Commands

- `just check` — required pre-commit check: builds CSS/JS, runs `go test ./...`, `go vet ./...`, and `bash tests/installer_test.sh`.
- `go test ./internal/web -run TestName` — focused Go test.
- `go test -race ./internal/web ./internal/fastcgi ./internal/system ./internal/files ./internal/sftpserver` — race checks.
- `bash tests/installer_test.sh` — installer logic tests; no VM/root needed.
- `npm run test:e2e` — Playwright browser tests against local fixture; set `E2E_BASE_URL`/`E2E_USERNAME`/`E2E_PASSWORD` for live mode.
- `./run-local.sh` — non-root local run using `.local/`; create admin with `./run-local.sh admin create --username admin`. User/systemd operations fail locally without root.
- `just dev` — Air live reload (`DEV_MODE=1`).
- `just fmt` — `gofmt -w cmd internal`.

Always rebuild assets after editing `internal/web/src/*` or Tailwind classes in templates: `npm run build:css` and `npm run build:js` (or `just css js`). `internal/web/static/*` is generated and embedded into the binary; commit the rebuilt files.

## Layout

- `cmd/panel/main.go` — CLI entrypoint (`serve`, `admin`, `update`, `uninstall`, `version`).
- `internal/web` — Gin server, handlers, `html/template` pages, embedded assets, HTTP tests. `pageData` in `server.go` feeds templates.
- `internal/store` — SQLite queries/models. `internal/db/migrations/*.sql` are embedded and auto-applied in filename order.
- `internal/system` — systemd slices/units, PHP-FPM, Node/Python/PHP CLI/Custom apps, framework site actions/queue/scheduler units (`site.go`), MariaDB, runtime versions, quotas.
- `internal/files` — user home file manager and disk usage/quota.
- `internal/maintenance` — self-update and uninstall; `install.sh` is the production installer.
- `internal/sftpserver` — embedded SFTP server.
- `tests/installer_test.sh` — shell tests for installer helper logic.

## Gotchas

- **Adding a user field:** add migration, update `User`, `userColumns`, `scanUser`, `UpdateLimits`, and the separate hand-written `SessionUser` query in `internal/store/store.go` (easy to miss). Update all limit form/parser callers and tests.
- **Adding a Site field:** add migration, update `Site` (`Framework`, `QueueEnabled`, `SchedulerEnabled`, `Enabled`), `siteColumns`, `scanSite`, and the hand-written `ListAllSites` and `SiteByLabel` queries in `internal/store/sites.go` (besides `siteColumns`, easy to miss). Update site form/parser callers and tests.
- **Site docroot and delete:** site base folder is always `sites/<label>`; `sites.doc_root` stores the actual docroot (e.g. `sites/<label>/public` for Laravel/CI4, root for CI3/native/custom empty). Deleting a site removes the entire `sites/<label>` base folder, plus queue/scheduler units via `RemoveSiteServices`.
- **Do not call `runuser`/setuid from the panel.** The service runs with `NoNewPrivileges=true`; per-user app dependency and site framework commands must use `systemd-run --quiet --wait --pipe --collect --uid=web_<user> --gid=web_<user> ...` as in `internal/system/app_deps.go` and `internal/system/site.go`. Site actions use the optional `siteHosting` interface in `internal/web/site_actions.go` (`RunSiteCommand`, `InstallSiteDependencies`, `PrepareSite`, `ApplySiteServices`, `RemoveSiteServices`, `SiteServiceLogs`); keep the hosting adapter implementing it.
- **Queue/scheduler cleanup:** per-site units `hosting-queue-<user>-<label>.service` and `hosting-scheduler-<user>-<label>.service` + `.timer` must be removed on site delete (`RemoveSiteServices`) and user delete (`RemoveUser`).
- **App runtime validation:** allowed runtimes are `node`, `python`, `php`, `custom`, plus legacy empty value (allowed without runtime version, runs with system PATH). `custom` has no version and no dependency install button; PHP CLI requires an installed PHP version (8.2–8.5 only).
- **Installer packages:** installer installs Composer to `/usr/local/bin/composer` with sha256 verification, `unzip`, `git`, PHP `bcmath`/`opcache`, and wraps discovered PHP CLI binaries at `/etc/hosting-panel/php-bin/<version>/php` for site/app commands.
- **Systemd unit is duplicated** in `install.sh` (`install_unit`) and `internal/maintenance/update.go` (`writeUnit`). Change both together.
- **Admin vs user routing:** admin is management-only and must stay blocked from `/sites`, `/apps`, `/files`, `/databases`, `/account`, `/api/usage` (`withUser`/`withAdmin`). Do not add hosting routes to admin nav.
- **Sessions:** regular users may have multiple active sessions at once; admin login intentionally replaces the old admin session. Do not add a unique index on `sessions.user_id`.
- **Product invariants:** quota checks count combined sites+apps for `max_subdomains` and `cp_<user>_*` DB size in disk usage; deleting/disabling/uninstalling must keep cleaning OS users, home, apps, PHP configs, and `cp_*` DBs as implemented. Reserved subdomains `portofolio`/`wirelab` and existing DNS records must not be modified.
- **Secrets:** `db.key` must remain `0600`; never print Cloudflare tokens, DB passwords, or private keys. `WHATSAPP_NUMBER` in production config is a placeholder until replaced.
- **Framework/runtime tests:** `internal/web/frameworks_test.go` covers site framework presets, router deny/fallback, site actions/units, and app runtime changes; `internal/system/site_test.go` covers PHP wrapper/site command/unit generation.

## Releases

- Version string appears in `install.sh`, `README.md`, `internal/web/templates/admin_update.html`, and `tests/installer_test.sh`; bump all together. Current release: `v0.11.0`.
- Pushing a `v*` tag runs `.github/workflows/release.yml`: tests, builds `linux-amd64`/`linux-arm64`, creates checksums and GitHub release. `just check` must pass before tagging.
- Installer flags `--check`/`--dry-run` are read-only; `--upgrade` and uninstall touch the live system. Do not run destructive installer commands without explicit confirmation.
