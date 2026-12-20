const USAGE_REFRESH_MS = 5000;
const THEME_KEY = "chunk-panel-theme";

export function initPanel() {
  initSidebar();
  initThemeToggle();
  initUsagePolling();
  initUpdateWait();
  initUpdateConfirm();
  initConfirmForms();
  initFileDialogs();
  initFileTree();
  initFileUpload();
  initSubdomainCheck();
  initRuntimeVersionSelect();
  initRuntimeJobWait();
  initAppDepsPolling();
  initSiteJobPolling();
  initSiteTypeToggle();
  initSecretToggle();
}

function initSiteTypeToggle() {
  document.querySelectorAll("[data-framework-select]").forEach((frameworkSelect) => {
    const form = frameworkSelect.closest("form");
    if (!form) return;
    const phpField = form.querySelector("[data-php-version-field]");
    const docField = form.querySelector("[data-docroot-field]");
    const sync = () => {
      const framework = frameworkSelect.value;
      const isPHP = framework !== "static";
      const isCustom = framework === "custom";
      if (phpField) {
        phpField.hidden = !isPHP;
        phpField.querySelectorAll("select, input").forEach((control) => {
          control.disabled = !isPHP;
        });
      }
      if (docField) {
        docField.hidden = !isCustom;
        docField.querySelectorAll("select, input").forEach((control) => {
          control.disabled = !isCustom;
        });
      }
    };
    frameworkSelect.addEventListener("change", sync);
    sync();
  });
}

function initSiteJobPolling() {
  const node = document.querySelector('[data-site-job][data-running="true"]');
  if (!node) return;
  const id = node.dataset.siteJob;
  if (!id) return;
  const message = node.querySelector("[data-site-job-message]");
  const poll = async () => {
    try {
      const res = await fetch(`/sites/jobs/status?id=${encodeURIComponent(id)}`, {
        cache: "no-store",
        credentials: "same-origin",
        headers: { Accept: "application/json" },
      });
      if (res.redirected && new URL(res.url, window.location.origin).pathname === "/login") {
        window.location.href = "/login";
        return;
      }
      const contentType = res.headers.get("content-type") || "";
      if (res.ok && contentType.includes("application/json")) {
        const data = await res.json();
        if (message && data.message) message.textContent = data.message;
        if (!data.running) {
          window.location.reload();
          return;
        }
      }
    } catch {
      // Coba lagi selama job berjalan.
    }
    window.setTimeout(poll, 2000);
  };
  window.setTimeout(poll, 1000);
}

function initRuntimeJobWait() {
  const el = document.querySelector("[data-runtime-job]");
  if (!el || el.dataset.running !== "true") return;
  const message = el.querySelector("[data-runtime-job-message]");
  const poll = async () => {
    try {
      const res = await fetch("/admin/runtimes/status", {
        cache: "no-store",
        credentials: "same-origin",
        headers: { Accept: "application/json" },
      });
      if (res.ok) {
        const contentType = res.headers.get("content-type") || "";
        if (!contentType.includes("application/json")) {
          window.location.href = "/login";
          return;
        }
        const data = await res.json();
        if (message && data.message) message.textContent = data.message;
        if (!data.running) {
          window.location.href = "/admin/runtimes";
          return;
        }
      }
    } catch {
      // Coba lagi selama job berjalan.
    }
    window.setTimeout(poll, 2000);
  };
  window.setTimeout(poll, 1000);
}

function initAppDepsPolling() {
  const nodes = Array.from(document.querySelectorAll('[data-deps-job][data-running="true"]'));
  if (!nodes.length) return;
  const poll = async () => {
    let anyRunning = false;
    for (const node of nodes) {
      const id = node.dataset.depsJob;
      if (!id) continue;
      try {
        const res = await fetch(`/apps/install-deps/status?id=${encodeURIComponent(id)}`, {
          cache: "no-store",
          credentials: "same-origin",
          headers: { Accept: "application/json" },
        });
        if (res.redirected && new URL(res.url, window.location.origin).pathname === "/login") {
          window.location.href = "/login";
          return;
        }
        const contentType = res.headers.get("content-type") || "";
        if (!res.ok || !contentType.includes("application/json")) {
          anyRunning = true;
          continue;
        }
        const data = await res.json();
        const message = node.querySelector("[data-deps-message]");
        if (message && data.message) message.textContent = data.message;
        if (data.running) {
          anyRunning = true;
        } else {
          window.location.reload();
          return;
        }
      } catch {
        anyRunning = true;
      }
    }
    if (anyRunning) window.setTimeout(poll, 2000);
  };
  window.setTimeout(poll, 1000);
}

function initRuntimeVersionSelect() {
  document.querySelectorAll("[data-runtime-select]").forEach((runtimeSelect) => {
    const form = runtimeSelect.closest("form");
    const versionSelect = form ? form.querySelector("[data-runtime-version-select]") : null;
    if (!versionSelect) return;
    const sync = () => {
      const runtime = runtimeSelect.value;
      let firstVisible = null;
      let selectedVisible = false;
      Array.from(versionSelect.options).forEach((option) => {
        const match = !option.dataset.runtime || option.dataset.runtime === runtime;
        option.hidden = !match;
        option.disabled = !match;
        if (match) {
          if (!firstVisible) firstVisible = option;
          if (option.selected) selectedVisible = true;
        }
      });
      if (!selectedVisible && firstVisible) firstVisible.selected = true;
    };
    runtimeSelect.addEventListener("change", sync);
    sync();
  });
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

function initThemeToggle() {
  const buttons = document.querySelectorAll("[data-theme-toggle]");
  if (!buttons.length) return;
  const media = window.matchMedia ? window.matchMedia("(prefers-color-scheme: dark)") : null;
  const apply = (dark) => {
    document.documentElement.classList.toggle("dark", dark);
    const label = dark ? "Mode terang" : "Mode gelap";
    buttons.forEach((button) => {
      button.setAttribute("aria-pressed", dark ? "true" : "false");
      button.setAttribute("aria-label", label);
      button.title = label;
      const text = button.querySelector("[data-theme-label]");
      if (text) text.textContent = label;
    });
  };
  apply(document.documentElement.classList.contains("dark"));
  buttons.forEach((button) => {
    button.addEventListener("click", () => {
      const dark = !document.documentElement.classList.contains("dark");
      apply(dark);
      try {
        window.localStorage.setItem(THEME_KEY, dark ? "dark" : "light");
      } catch {
        // localStorage bisa diblokir browser; tema tetap berlaku untuk halaman ini.
      }
    });
  });
  if (media) {
    media.addEventListener("change", (event) => {
      let saved = null;
      try {
        saved = window.localStorage.getItem(THEME_KEY);
      } catch {
        saved = null;
      }
      if (!saved) apply(event.matches);
    });
  }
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
        const value = data[key];
        el.textContent = el.dataset.usageSuffix && typeof value === "number" ? `${value}${el.dataset.usageSuffix}` : String(value);
      }
    });
    root.querySelectorAll("[data-usage-bar]").forEach((el) => {
      const key = el.dataset.usageBar;
      const value = Number(key && data[key] ? data[key] : 0);
      const clamped = Math.max(0, Math.min(100, Number.isFinite(value) ? value : 0));
      if (el instanceof HTMLProgressElement) {
        el.value = clamped;
      } else if (el instanceof SVGElement) {
        el.setAttribute("stroke-dasharray", `${clamped} 100`);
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

  poll();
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

function initConfirmForms() {
  document.querySelectorAll("form[data-confirm]").forEach((form) => {
    form.addEventListener("submit", (event) => {
      const message = form.dataset.confirm || "Lanjutkan aksi ini?";
      if (!window.confirm(message)) event.preventDefault();
    });
  });
}

function initFileTree() {
  const root = document.querySelector("[data-file-tree]");
  if (!root) return;
  const list = root.querySelector("[data-tree-list]");
  const toggle = root.querySelector("[data-tree-toggle]");
  const body = root.querySelector("[data-tree-body]");
  if (!list) return;

  if (toggle && body) {
    toggle.addEventListener("click", () => {
      const hidden = body.classList.toggle("hidden");
      toggle.textContent = hidden ? "Buka" : "Tutup";
      toggle.setAttribute("aria-expanded", hidden ? "false" : "true");
    });
  }

  const currentPath = (root.dataset.treeCurrent || ".").replace(/^\/+/, "") || ".";
  const isEdit = root.dataset.treeMode === "edit";
  const cache = new Map();
  const expanded = new Set(["."]);
  const parts = currentPath === "." ? [] : currentPath.split("/");
  const expandCount = isEdit ? Math.max(0, parts.length - 1) : parts.length;
  for (let i = 1; i <= expandCount; i += 1) {
    expanded.add(parts.slice(0, i).join("/"));
  }

  const svg = {
    chevron: '<svg class="h-3.5 w-3.5 transition-transform" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="m9 5 7 7-7 7"/></svg>',
    folder: '<svg class="h-4 w-4 shrink-0 text-panel-muted" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M2.25 6.75A2.25 2.25 0 0 1 4.5 4.5h4.19a2.25 2.25 0 0 1 1.59.66l1.31 1.31a2.25 2.25 0 0 0 1.59.66h6.32a2.25 2.25 0 0 1 2.25 2.25v7.87a2.25 2.25 0 0 1-2.25 2.25H4.5a2.25 2.25 0 0 1-2.25-2.25V6.75Z"/></svg>',
    file: '<svg class="h-4 w-4 shrink-0 text-panel-muted" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M19.5 14.25v-2.625a3.375 3.375 0 0 0-3.375-3.375h-1.5A1.125 1.125 0 0 1 13.5 7.125v-1.5a3.375 3.375 0 0 0-3.375-3.375H8.25m2.25 0H5.625c-.621 0-1.125.504-1.125 1.125v17.25c0 .621.504 1.125 1.125 1.125h12.75c.621 0 1.125-.504 1.125-1.125V11.25a9 9 0 0 0-9-9Z"/></svg>',
  };

  const load = async (dir) => {
    const key = dir || ".";
    if (cache.has(key)) return cache.get(key);
    const res = await fetch(`/api/files/tree?path=${encodeURIComponent(key)}`, {
      cache: "no-store",
      credentials: "same-origin",
      headers: { Accept: "application/json" },
    });
    if (res.redirected && new URL(res.url, window.location.origin).pathname === "/login") {
      window.location.href = "/login";
      throw new Error("login");
    }
    const contentType = res.headers.get("content-type") || "";
    if (!res.ok || !contentType.includes("application/json")) {
      const text = await res.text();
      throw new Error(text.trim() || "Gagal memuat folder.");
    }
    const data = await res.json();
    const entries = Array.isArray(data.entries) ? data.entries : [];
    cache.set(key, entries);
    return entries;
  };

  const makeLink = (entry, depth) => {
    const row = document.createElement("div");
    row.className = "panel-tree-row";
    row.style.setProperty("--tree-depth", String(depth));
    if (entry.type === "dir") {
      const button = document.createElement("button");
      button.type = "button";
      button.className = "panel-tree-toggle";
      button.setAttribute("aria-label", `${expanded.has(entry.path) ? "Tutup" : "Buka"} folder ${entry.name}`);
      button.setAttribute("aria-expanded", expanded.has(entry.path) ? "true" : "false");
      button.innerHTML = svg.chevron;
      if (expanded.has(entry.path)) button.classList.add("is-open");
      button.addEventListener("click", () => {
        if (expanded.has(entry.path)) expanded.delete(entry.path);
        else expanded.add(entry.path);
        renderTree();
      });
      row.appendChild(button);
    } else {
      const spacer = document.createElement("span");
      spacer.className = "panel-tree-spacer";
      row.appendChild(spacer);
    }
    const link = document.createElement("a");
    const active = entry.path === currentPath;
    link.className = `panel-tree-link${active ? " is-active" : ""}`;
    link.href = entry.type === "dir"
      ? `/files?path=${encodeURIComponent(entry.path)}`
      : `/files/edit?path=${encodeURIComponent(entry.path)}`;
    const icon = document.createElement("span");
    icon.className = "panel-tree-icon";
    icon.innerHTML = entry.type === "dir" ? svg.folder : svg.file;
    const name = document.createElement("span");
    name.className = "truncate";
    name.textContent = entry.name;
    link.append(icon, name);
    row.appendChild(link);
    return row;
  };

  let renderSeq = 0;
  const renderTree = async () => {
    const seq = ++renderSeq;
    const fragment = document.createDocumentFragment();
    const rootRow = document.createElement("a");
    rootRow.className = `panel-tree-link panel-tree-home${currentPath === "." ? " is-active" : ""}`;
    rootRow.href = "/files";
    const rootIcon = document.createElement("span");
    rootIcon.className = "panel-tree-icon";
    rootIcon.innerHTML = svg.folder;
    const rootLabel = document.createElement("span");
    rootLabel.textContent = "Home";
    rootRow.append(rootIcon, rootLabel);
    fragment.appendChild(rootRow);

    const renderDir = async (dir, depth, container) => {
      let entries;
      try {
        entries = await load(dir);
      } catch (error) {
        if (seq !== renderSeq) return;
        const message = document.createElement("p");
        message.className = "panel-tree-empty text-red-500 dark:text-red-300";
        message.textContent = error instanceof Error ? error.message : "Gagal memuat folder.";
        container.appendChild(message);
        return;
      }
      if (seq !== renderSeq) return;
      if (!entries.length) {
        const empty = document.createElement("p");
        empty.className = "panel-tree-empty";
        empty.textContent = "Folder kosong";
        container.appendChild(empty);
        return;
      }
      for (const entry of entries) {
        if (seq !== renderSeq) return;
        container.appendChild(makeLink(entry, depth));
        if (entry.type === "dir" && expanded.has(entry.path)) {
          const children = document.createElement("div");
          children.className = "panel-tree-children";
          container.appendChild(children);
          await renderDir(entry.path, depth + 1, children);
        }
      }
    };

    const entriesContainer = document.createElement("div");
    entriesContainer.className = "space-y-0.5";
    fragment.appendChild(entriesContainer);
    if (seq === renderSeq) list.replaceChildren(fragment);
    await renderDir(".", 0, entriesContainer);
  };

  renderTree();
}

function initFileDialogs() {
  const renameDialog = document.querySelector("[data-rename-dialog]");
  if (renameDialog) {
    const form = renameDialog.querySelector("form");
    const pathInput = form ? form.querySelector('input[name="path"]') : null;
    const nameInput = renameDialog.querySelector("[data-rename-input]");
    const pathLabel = renameDialog.querySelector("[data-rename-path]");
    document.querySelectorAll("[data-file-rename]").forEach((button) => {
      button.addEventListener("click", () => {
        if (pathInput) pathInput.value = button.dataset.path || "";
        if (nameInput) nameInput.value = button.dataset.name || "";
        if (pathLabel) pathLabel.textContent = button.dataset.path || "";
        if (typeof renameDialog.showModal === "function") {
          renameDialog.showModal();
          if (nameInput) {
            nameInput.focus();
            nameInput.select();
          }
        }
      });
    });
    renameDialog.querySelectorAll("[data-dialog-close]").forEach((button) => {
      button.addEventListener("click", () => renameDialog.close());
    });
    renameDialog.addEventListener("click", (event) => {
      if (event.target === renameDialog) renameDialog.close();
    });
  }

  const deleteDialog = document.querySelector("[data-delete-dialog]");
  if (deleteDialog) {
    const form = deleteDialog.querySelector("form");
    const pathInput = form ? form.querySelector('input[name="path"]') : null;
    const nameLabel = deleteDialog.querySelector("[data-delete-name]");
    document.querySelectorAll("[data-file-delete]").forEach((button) => {
      button.addEventListener("click", () => {
        if (pathInput) pathInput.value = button.dataset.path || "";
        if (nameLabel) nameLabel.textContent = button.dataset.name || "";
        if (typeof deleteDialog.showModal === "function") deleteDialog.showModal();
      });
    });
    deleteDialog.querySelectorAll("[data-dialog-close]").forEach((button) => {
      button.addEventListener("click", () => deleteDialog.close());
    });
    deleteDialog.addEventListener("click", (event) => {
      if (event.target === deleteDialog) deleteDialog.close();
    });
  }

  const extractDialog = document.querySelector("[data-extract-dialog]");
  if (extractDialog) {
    const form = extractDialog.querySelector("form");
    const pathInput = form ? form.querySelector('input[name="path"]') : null;
    const destInput = extractDialog.querySelector("[data-extract-dest]");
    const nameLabel = extractDialog.querySelector("[data-extract-name]");
    document.querySelectorAll("[data-file-extract]").forEach((button) => {
      button.addEventListener("click", () => {
        if (pathInput) pathInput.value = button.dataset.path || "";
        if (destInput) destInput.value = button.dataset.dest || ".";
        if (nameLabel) nameLabel.textContent = button.dataset.name || "";
        if (typeof extractDialog.showModal === "function") {
          extractDialog.showModal();
          if (destInput) {
            destInput.focus();
            destInput.select();
          }
        }
      });
    });
    extractDialog.querySelectorAll("[data-dialog-close]").forEach((button) => {
      button.addEventListener("click", () => extractDialog.close());
    });
    extractDialog.addEventListener("click", (event) => {
      if (event.target === extractDialog) extractDialog.close();
    });
  }
}

function initFileUpload() {
  const form = document.querySelector("[data-upload-form]");
  if (!form) return;
  const dropzone = form.querySelector("[data-upload-dropzone]");
  const input = form.querySelector("[data-upload-input]");
  const submit = form.querySelector("[data-upload-submit]");
  const status = form.querySelector("[data-upload-status]");
  if (!dropzone || !input) return;
  const csrfInput = form.querySelector('input[name="csrf_token"]');
  const pathInput = form.querySelector('input[name="path"]');
  let uploading = false;
  let dragDepth = 0;

  const setStatus = (message, isError = false) => {
    if (!status) return;
    status.hidden = !message;
    status.textContent = message || "";
    status.className = message ? `mt-2 ${isError ? "panel-alert-error" : "panel-alert-info"}` : "mt-2 hidden text-xs text-panel-muted";
  };

  const uploadFiles = async (files) => {
    const list = Array.from(files || []).filter(Boolean);
    if (!list.length || uploading) return;
    uploading = true;
    if (submit) submit.disabled = true;
    input.disabled = true;
    const csrf = csrfInput ? csrfInput.value : "";
    const dir = pathInput ? pathInput.value : ".";
    let okCount = 0;
    const errors = [];
    for (let i = 0; i < list.length; i += 1) {
      const file = list[i];
      setStatus(`Mengunggah ${i + 1}/${list.length}: ${file.name}`);
      const data = new FormData();
      data.append("csrf_token", csrf);
      data.append("path", dir);
      data.append("file", file, file.name);
      try {
        const res = await fetch("/files/upload", {
          method: "POST",
          body: data,
          credentials: "same-origin",
          headers: { Accept: "application/json" },
        });
        if (res.redirected && new URL(res.url, window.location.origin).pathname === "/login") {
          window.location.href = "/login";
          return;
        }
        const contentType = res.headers.get("content-type") || "";
        if (!contentType.includes("application/json")) {
          const text = await res.text();
          throw new Error(text.trim() || "Respons server tidak valid. Muat ulang halaman.");
        }
        const result = await res.json();
        if (!res.ok) throw new Error(result.error || "Upload gagal.");
        okCount += 1;
      } catch (error) {
        errors.push(`${file.name}: ${error instanceof Error ? error.message : "Upload gagal."}`);
      }
    }
    uploading = false;
    if (submit) submit.disabled = false;
    input.disabled = false;
    input.value = "";
    if (errors.length === 0) {
      setStatus(`Berhasil mengunggah ${okCount} file. Memuat ulang...`);
      window.location.reload();
      return;
    }
    const successText = okCount > 0 ? `${okCount} file berhasil. ` : "";
    setStatus(`${successText}Gagal: ${errors.join("; ")}`, true);
  };

  form.addEventListener("submit", (event) => {
    if (!input.files || !input.files.length) return;
    event.preventDefault();
    uploadFiles(input.files);
  });

  input.addEventListener("change", () => {
    const count = input.files ? input.files.length : 0;
    if (count > 1) setStatus(`${count} file dipilih. Klik Upload untuk mengunggah.`);
    else setStatus("");
  });

  dropzone.addEventListener("dragenter", (event) => {
    event.preventDefault();
    dragDepth += 1;
    dropzone.dataset.dragging = "true";
  });
  dropzone.addEventListener("dragover", (event) => {
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = "copy";
    dropzone.dataset.dragging = "true";
  });
  dropzone.addEventListener("dragleave", () => {
    dragDepth = Math.max(0, dragDepth - 1);
    if (dragDepth === 0) delete dropzone.dataset.dragging;
  });
  dropzone.addEventListener("drop", (event) => {
    event.preventDefault();
    dragDepth = 0;
    delete dropzone.dataset.dragging;
    const transfer = event.dataTransfer;
    if (!transfer) return;
    const files = [];
    const folders = [];
    if (transfer.items && transfer.items.length) {
      Array.from(transfer.items).forEach((item) => {
        if (item.kind !== "file") return;
        const entry = item.webkitGetAsEntry ? item.webkitGetAsEntry() : null;
        if (entry && entry.isDirectory) {
          folders.push(entry.name);
          return;
        }
        const file = item.getAsFile();
        if (file) files.push(file);
      });
    } else {
      files.push(...Array.from(transfer.files || []));
    }
    if (folders.length) {
      const names = folders.slice(0, 3).join(", ");
      const more = folders.length > 3 ? ` dan ${folders.length - 3} folder lain` : "";
      setStatus(`Folder tidak bisa diupload langsung: ${names}${more}. Zip folder dulu, upload file zip, lalu klik Extract.`, true);
      return;
    }
    if (files.length) uploadFiles(files);
  });

  const hasFiles = (event) => {
    if (!event.dataTransfer) return false;
    return Array.from(event.dataTransfer.types || []).includes("Files");
  };
  ["dragover", "drop"].forEach((type) => {
    window.addEventListener(type, (event) => {
      if (hasFiles(event)) event.preventDefault();
    });
  });
}

function initSubdomainCheck() {
  document.querySelectorAll("[data-subdomain-form]").forEach((form) => {
    const input = form.querySelector("[data-subdomain-input]");
    const status = form.querySelector("[data-subdomain-status]");
    const submit = form.querySelector("[data-subdomain-submit]");
    if (!input) return;
    let timer = 0;
    let seq = 0;

    const setState = (available, message) => {
      if (submit) submit.disabled = available === false;
      if (!status) return;
      if (!message) {
        status.hidden = true;
        status.textContent = "";
        status.className = "mt-2 block";
        return;
      }
      status.hidden = false;
      status.textContent = message;
      const tone = available === true ? "panel-alert-success" : available === false ? "panel-alert-error" : "panel-alert-warning";
      status.className = `mt-2 block ${tone}`;
    };

    const check = async () => {
      const label = input.value.trim().toLowerCase();
      if (!label) {
        setState(true, "");
        return;
      }
      const current = ++seq;
      try {
        const params = new URLSearchParams({
          label,
          kind: input.dataset.subdomainKind || "site",
        });
        const res = await fetch(`/api/subdomain/check?${params.toString()}`, {
          cache: "no-store",
          credentials: "same-origin",
          headers: { Accept: "application/json" },
        });
        if (current !== seq) return;
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const data = await res.json();
        if (current !== seq) return;
        setState(Boolean(data.available), data.message || "");
      } catch {
        if (current !== seq) return;
        setState(null, "Tidak bisa memeriksa subdomain sekarang. Server tetap memvalidasi saat disimpan.");
      }
    };

    input.addEventListener("input", () => {
      window.clearTimeout(timer);
      timer = window.setTimeout(check, 350);
    });
    if (input.value.trim()) check();
  });
}

function initSecretToggle() {
  document.querySelectorAll("[data-secret-toggle]").forEach((button) => {
    button.addEventListener("click", () => {
      const wrapper = button.closest("dd") || button.parentElement;
      const input = wrapper ? wrapper.querySelector("[data-secret-input]") : null;
      if (!input) return;
      const show = input.type === "password";
      input.type = show ? "text" : "password";
      button.textContent = show ? "Sembunyikan" : "Tampilkan";
    });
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
