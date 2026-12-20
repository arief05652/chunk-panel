const { test, expect } = require("@playwright/test");

const liveBaseURL = process.env.E2E_BASE_URL || "";
const username = process.env.E2E_USERNAME || "alice";
const password = process.env.E2E_PASSWORD || "password123";
const siteID = process.env.E2E_SITE_ID || "1";

async function login(page) {
  await page.goto("/login");
  await page.fill('input[name="username"]', username);
  await page.fill('input[name="password"]', password);
  await page.click('button[type="submit"]');
  await expect(page).toHaveURL(/\/dashboard$/);
}

test.afterEach(async ({ page }) => {
  if (!page.url().startsWith("http") || page.url().includes("/login")) return;
  try {
    await page.goto("/dashboard");
    await page.getByRole("button", { name: "Logout" }).click();
    await expect(page).toHaveURL(/\/login$/);
  } catch {
    // Sesi mungkin sudah berakhir karena test gagal sebelum login.
  }
});

async function runComposerInstall(page) {
  await page.goto(`/sites/detail?id=${siteID}`);
  await page.getByRole("button", { name: "Composer Install" }).click();
  const job = page.locator("[data-site-job]");
  await expect(job).toBeVisible();
  return job;
}

test("fixture: hapus file vendor lalu Composer Install berhasil", async ({ page }) => {
  test.skip(Boolean(liveBaseURL), "hanya untuk fixture lokal");
  await login(page);

  let job = await runComposerInstall(page);
  await expect(job).toContainText("vendor ada tetapi bukan folder", { timeout: 20000 });

  await page.goto("/files?path=sites/blog");
  await page.locator('[data-file-delete][data-path="sites/blog/vendor"]').click();
  await page.locator('dialog[data-delete-dialog] button[type="submit"]').click();
  await expect(page.locator('[data-file-delete][data-path="sites/blog/vendor"]')).toHaveCount(0);

  job = await runComposerInstall(page);
  await expect(job).toContainText("Selesai.", { timeout: 20000 });
});

test("fixture: drop folder ditolak dengan pesan zip", async ({ page }) => {
  test.skip(Boolean(liveBaseURL), "hanya untuk fixture lokal");
  await login(page);
  await page.goto("/files?path=sites/blog");
  await page.evaluate(() => {
    const dropzone = document.querySelector("[data-upload-dropzone]");
    const event = new Event("drop", { bubbles: true, cancelable: true });
    Object.defineProperty(event, "dataTransfer", {
      value: {
        files: [],
        items: [
          {
            kind: "file",
            webkitGetAsEntry: () => ({ isDirectory: true, name: "public" }),
            getAsFile: () => null,
          },
        ],
      },
    });
    dropzone.dispatchEvent(event);
  });
  await expect(page.locator("[data-upload-status]")).toContainText(
    "Folder tidak bisa diupload langsung: public. Zip folder dulu",
  );
});

test("fixture: Extract to folder membuang folder induk zip", async ({ page }) => {
  test.skip(Boolean(liveBaseURL), "hanya untuk fixture lokal");
  await login(page);
  await page.goto("/files?path=sites/blog");
  await page.locator('[data-file-extract][data-path="sites/blog/laravel.zip"]').click();
  const dialog = page.locator("dialog[data-extract-dialog]");
  await expect(dialog).toBeVisible();
  await expect(dialog.locator('input[name="dest"]')).toHaveValue("sites/blog");
  await expect(dialog.locator('input[name="strip_top"]')).toBeChecked();
  await dialog.getByRole("button", { name: "Extract" }).click();
  await expect(page).toHaveURL(/\/files\?path=sites%2Fblog$/);
  await expect(page.getByRole("link", { name: "artisan" })).toBeVisible();
  await expect(page.getByRole("link", { name: "README.md" })).toBeVisible();
  await expect(page.getByRole("link", { name: "chunk-laravel" })).toHaveCount(0);
});

test("fixture: kontrol layanan PHP dan log situs di detail", async ({ page }) => {
  test.skip(Boolean(liveBaseURL), "hanya untuk fixture lokal");
  await login(page);
  await page.goto("/sites/detail?id=1");
  await expect(page.getByRole("button", { name: "Stop" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Restart" })).toBeVisible();
  await page.getByRole("button", { name: "Restart" }).click();
  await expect(page.locator(".panel-alert-success")).toContainText("Layanan PHP di-restart.");
  await page.getByRole("button", { name: "Stop" }).click();
  await expect(page.locator(".panel-alert-success")).toContainText("Layanan PHP dihentikan.");
  await page.locator('a[href="/sites/detail?id=1&log=php"]').click();
  await expect(page).toHaveURL(/log=php/);
  await expect(page.locator("main")).toContainText("php-fpm log siap");
  await expect(page.locator("main")).toContainText("[2026] laravel fixture log");
});

test("live: Composer Install tidak gagal karena file vendor", async ({ page }) => {
  test.skip(!liveBaseURL, "set E2E_BASE_URL, E2E_USERNAME, E2E_PASSWORD untuk mode live");
  test.skip(!process.env.E2E_USERNAME || !process.env.E2E_PASSWORD, "kredensial live wajib lewat environment variable");
  await login(page);

  const job = await runComposerInstall(page);
  await expect(job).toContainText(/Gagal|Selesai/, { timeout: 120000 });
  const text = await job.innerText();
  expect(text).not.toContain("vendor exists and is not a directory");
  expect(text).not.toContain("vendor ada tetapi bukan folder");
  expect(text).toContain("Selesai.");
});
