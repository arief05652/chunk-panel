const USAGE_REFRESH_MS = 5000;

export function initPanel() {
  initSidebar();
  initUsagePolling();
  initUpdateWait();
  initUpdateConfirm();
}

function initSidebar() {
  const sidebar = document.querySelector("[data-sidebar]");
  if (!sidebar) return;
  const overlay = document.querySelector("[data-sidebar-overlay]");
  const setOpen = (open) => {
    sidebar.dataset.open = open ? "true" : "false";
    if (overlay) overlay.hidden = !open;
  };
  document.querySelectorAll("[data-sidebar-toggle]").forEach((button) => {
    button.addEventListener("click", () => setOpen(sidebar.dataset.open !== "true"));
  });
  if (overlay) overlay.addEventListener("click", () => setOpen(false));
  sidebar.querySelectorAll("a").forEach((link) => {
    link.addEventListener("click", () => setOpen(false));
  });
  document.addEventListener("keydown", (event) => {
    if (event.key === "Escape") setOpen(false);
  });
}

function initUsagePolling() {
  const root = document.querySelector("[data-usage-root]");
  if (!root) return;
  const url = root.dataset.usageUrl || "/api/usage";
  const errorEl = root.querySelector("[data-usage-error]");
  const updatedEl = root.querySelector("[data-usage-updated]");

  const apply = (data) => {
    root.querySelectorAll("[data-usage-field]").forEach((el) => {
      const key = el.dataset.usageField;
      if (key && Object.prototype.hasOwnProperty.call(data, key)) {
        el.textContent = data[key];
      }
    });
    root.querySelectorAll("[data-usage-bar]").forEach((el) => {
      const key = el.dataset.usageBar;
      const value = Number(key && data[key] ? data[key] : 0);
      const clamped = Math.max(0, Math.min(100, Number.isFinite(value) ? value : 0));
      if (el instanceof HTMLProgressElement) {
        el.value = clamped;
      }
    });
    if (errorEl) {
      if (data.error) {
        errorEl.textContent = data.error;
        errorEl.hidden = false;
      } else {
        errorEl.hidden = true;
      }
    }
    if (updatedEl) {
      updatedEl.textContent = new Date().toLocaleTimeString("id-ID", {
        hour: "2-digit",
        minute: "2-digit",
        second: "2-digit",
      });
    }
  };

  const poll = async () => {
    try {
      const res = await fetch(url, {
        cache: "no-store",
        credentials: "same-origin",
        headers: { Accept: "application/json" },
      });
      if (res.status === 401) {
        window.location.href = "/login";
        return;
      }
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      apply(await res.json());
    } catch {
      if (errorEl) {
        errorEl.textContent = "Gagal memperbarui monitoring. Coba lagi.";
        errorEl.hidden = false;
      }
    }
  };

  window.setInterval(poll, USAGE_REFRESH_MS);
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) poll();
  });
}

function initUpdateConfirm() {
  const form = document.querySelector("[data-confirm-update]");
  if (!form) return;
  form.addEventListener("submit", (event) => {
    if (!window.confirm("Update panel sekarang? Service akan restart beberapa detik.")) {
      event.preventDefault();
    }
  });
}

function initUpdateWait() {
  const el = document.querySelector("[data-update-wait]");
  if (!el) return;
  const initial = el.dataset.currentVersion || "";
  const message = el.querySelector("[data-update-wait-message]");
  const deadline = Date.now() + 180000;
  const poll = async () => {
    if (Date.now() > deadline) {
      if (message) message.textContent = "Update belum selesai. Muat ulang halaman atau cek log update.";
      return;
    }
    try {
      const res = await fetch("/admin/update/status", {
        cache: "no-store",
        credentials: "same-origin",
        headers: { Accept: "application/json" },
      });
      if (res.ok) {
        const data = await res.json();
        if (data.current_version && data.current_version !== initial) {
          window.location.href = "/admin/update";
          return;
        }
      }
    } catch {
      // Service sedang restart; coba lagi.
    }
    window.setTimeout(poll, 2000);
  };
  window.setTimeout(poll, 2500);
}
