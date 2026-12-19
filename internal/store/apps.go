package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

var ErrNoPort = errors.New("port aplikasi habis")

type App struct {
	ID             int64
	SiteID         int64
	UserID         int64
	Label          string
	Workdir        string
	Command        string
	Port           int
	Status         string
	Runtime        string
	RuntimeVersion string
	CreatedAt      string
	Username       string
	OwnerDisabled  bool
}

const appColumns = `a.id, a.site_id, s.user_id, s.label, a.workdir, a.command, a.port, a.status, a.runtime, a.runtime_version, a.created_at`

func scanApp(row rowScanner) (App, error) {
	var app App
	err := row.Scan(&app.ID, &app.SiteID, &app.UserID, &app.Label, &app.Workdir, &app.Command, &app.Port, &app.Status, &app.Runtime, &app.RuntimeVersion, &app.CreatedAt)
	return app, err
}

func (s *Store) CreateApp(ctx context.Context, userID int64, label, workdir, command string, portMin, portMax int) (App, error) {
	return s.CreateAppWithRuntime(ctx, userID, label, workdir, command, "", "", portMin, portMax)
}

// CreateAppWithRuntime memilih port bebas dalam range lalu menyimpan site dan app dalam satu transaksi.
func (s *Store) CreateAppWithRuntime(ctx context.Context, userID int64, label, workdir, command, runtime, runtimeVersion string, portMin, portMax int) (App, error) {
	if portMin < 1 || portMax > 65535 || portMin > portMax {
		return App{}, ErrNoPort
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return App{}, err
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `SELECT port FROM apps`)
	if err != nil {
		return App{}, err
	}
	used := map[int]bool{}
	for rows.Next() {
		var port int
		if err := rows.Scan(&port); err != nil {
			rows.Close()
			return App{}, err
		}
		used[port] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return App{}, err
	}
	rows.Close()

	port := 0
	for p := portMin; p <= portMax; p++ {
		if !used[p] {
			port = p
			break
		}
	}
	if port == 0 {
		return App{}, ErrNoPort
	}

	res, err := tx.ExecContext(ctx,
		`INSERT INTO sites (user_id, label, type, doc_root) VALUES (?, ?, 'app', ?)`,
		userID, label, workdir,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return App{}, ErrConflict
		}
		return App{}, err
	}
	siteID, err := res.LastInsertId()
	if err != nil {
		return App{}, err
	}
	res, err = tx.ExecContext(ctx,
		`INSERT INTO apps (site_id, workdir, command, port, status, runtime, runtime_version) VALUES (?, ?, ?, ?, 'stopped', ?, ?)`,
		siteID, workdir, command, port, runtime, runtimeVersion,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return App{}, ErrConflict
		}
		return App{}, err
	}
	appID, err := res.LastInsertId()
	if err != nil {
		return App{}, err
	}
	if err := tx.Commit(); err != nil {
		return App{}, err
	}
	return s.AppByID(ctx, appID)
}

func (s *Store) AppByID(ctx context.Context, id int64) (App, error) {
	var app App
	var disabled int
	err := s.db.QueryRowContext(ctx, `
		SELECT a.id, a.site_id, s.user_id, s.label, a.workdir, a.command, a.port, a.status, a.runtime, a.runtime_version, a.created_at,
		       u.username, u.disabled
		FROM apps a
		JOIN sites s ON s.id = a.site_id
		JOIN users u ON u.id = s.user_id
		WHERE a.id = ?`, id,
	).Scan(&app.ID, &app.SiteID, &app.UserID, &app.Label, &app.Workdir, &app.Command, &app.Port, &app.Status, &app.Runtime, &app.RuntimeVersion, &app.CreatedAt, &app.Username, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return App{}, ErrNotFound
	}
	if err != nil {
		return App{}, err
	}
	app.OwnerDisabled = disabled != 0
	return app, nil
}

func (s *Store) AppByIDForUser(ctx context.Context, id, userID int64) (App, error) {
	app, err := s.AppByID(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return App{}, ErrNotFound
	}
	if err != nil {
		return App{}, err
	}
	if app.UserID != userID {
		return App{}, ErrNotFound
	}
	return app, nil
}

func (s *Store) AppBySiteID(ctx context.Context, siteID int64) (App, error) {
	var app App
	var disabled int
	err := s.db.QueryRowContext(ctx, `
		SELECT a.id, a.site_id, s.user_id, s.label, a.workdir, a.command, a.port, a.status, a.runtime, a.runtime_version, a.created_at,
		       u.username, u.disabled
		FROM apps a
		JOIN sites s ON s.id = a.site_id
		JOIN users u ON u.id = s.user_id
		WHERE a.site_id = ?`, siteID,
	).Scan(&app.ID, &app.SiteID, &app.UserID, &app.Label, &app.Workdir, &app.Command, &app.Port, &app.Status, &app.Runtime, &app.RuntimeVersion, &app.CreatedAt, &app.Username, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return App{}, ErrNotFound
	}
	if err != nil {
		return App{}, err
	}
	app.OwnerDisabled = disabled != 0
	return app, nil
}

func (s *Store) ListAppsByUser(ctx context.Context, userID int64) ([]App, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.id, a.site_id, s.user_id, s.label, a.workdir, a.command, a.port, a.status, a.runtime, a.runtime_version, a.created_at
		FROM apps a
		JOIN sites s ON s.id = a.site_id
		WHERE s.user_id = ?
		ORDER BY s.label`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var apps []App
	for rows.Next() {
		app, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		apps = append(apps, app)
	}
	return apps, rows.Err()
}

func (s *Store) SetAppStatus(ctx context.Context, id int64, status string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE apps SET status = ? WHERE id = ?`, status, id)
	return err
}

func (s *Store) CountAppsByRuntimeVersion(ctx context.Context, runtime, version string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM apps WHERE runtime = ? AND runtime_version = ?`, runtime, version).Scan(&n)
	return n, err
}
