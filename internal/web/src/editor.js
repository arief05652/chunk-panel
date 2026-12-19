import { basicSetup } from "codemirror";
import { EditorView, keymap } from "@codemirror/view";
import { EditorState } from "@codemirror/state";
import { indentWithTab } from "@codemirror/commands";
import { HighlightStyle, syntaxHighlighting } from "@codemirror/language";
import { tags } from "@lezer/highlight";
import { html } from "@codemirror/lang-html";
import { css } from "@codemirror/lang-css";
import { javascript } from "@codemirror/lang-javascript";
import { json } from "@codemirror/lang-json";
import { python } from "@codemirror/lang-python";
import { markdown } from "@codemirror/lang-markdown";
import { sql } from "@codemirror/lang-sql";
import { xml } from "@codemirror/lang-xml";
import { php } from "@codemirror/lang-php";

const form = document.querySelector("[data-file-edit]");
const shell = form ? form.querySelector("[data-editor-shell]") : null;
const input = form ? form.querySelector("[data-editor-input]") : null;

if (form && shell && input) {
  initEditor(form, shell, input);
}

function languageForPath(filePath) {
  const ext = (filePath.split(".").pop() || "").toLowerCase();
  switch (ext) {
    case "html":
    case "htm":
      return { label: "HTML", extension: html() };
    case "php":
      return { label: "PHP", extension: php() };
    case "css":
      return { label: "CSS", extension: css() };
    case "js":
    case "mjs":
    case "cjs":
    case "jsx":
      return { label: ext === "jsx" ? "JSX" : "JavaScript", extension: javascript({ jsx: true }) };
    case "ts":
    case "tsx":
      return { label: ext === "tsx" ? "TSX" : "TypeScript", extension: javascript({ jsx: true, typescript: true }) };
    case "json":
      return { label: "JSON", extension: json() };
    case "py":
      return { label: "Python", extension: python() };
    case "md":
    case "markdown":
      return { label: "Markdown", extension: markdown() };
    case "sql":
      return { label: "SQL", extension: sql() };
    case "xml":
    case "svg":
      return { label: ext === "svg" ? "SVG" : "XML", extension: xml() };
    default:
      return { label: "Text", extension: [] };
  }
}

function initEditor(editForm, editorShell, editorInput) {
  const filePath = editForm.dataset.editorPath || "";
  const language = languageForPath(filePath);
  const languageBadge = document.querySelector("[data-editor-language]");
  const statusBadge = document.querySelector("[data-editor-status]");
  if (languageBadge) languageBadge.textContent = language.label;

  let dirty = false;
  const setDirty = (value) => {
    dirty = value;
    if (!statusBadge) return;
    statusBadge.textContent = value ? "Belum disimpan" : "Tersimpan";
    statusBadge.className = value ? "panel-badge-amber" : "panel-badge-slate";
  };

  const highlightStyle = HighlightStyle.define([
    { tag: [tags.keyword, tags.controlKeyword, tags.operatorKeyword], color: "var(--code-keyword)" },
    { tag: [tags.string, tags.regexp, tags.special(tags.string)], color: "var(--code-string)" },
    { tag: [tags.comment, tags.meta], color: "var(--code-comment)", fontStyle: "italic" },
    { tag: [tags.number, tags.bool, tags.null, tags.atom], color: "var(--code-number)" },
    { tag: [tags.tagName], color: "var(--code-tag)" },
    { tag: [tags.attributeName], color: "var(--code-attribute)" },
    { tag: [tags.propertyName, tags.typeName, tags.className], color: "var(--code-property)" },
    { tag: [tags.variableName, tags.definition(tags.variableName)], color: "var(--code-variable)" },
    { tag: [tags.operator, tags.punctuation], color: "var(--code-operator)" },
  ]);

  const editorTheme = EditorView.theme({
    "&": {
      backgroundColor: "var(--panel-input)",
      color: "var(--panel-text)",
      fontSize: "13px",
    },
    "&.cm-focused": { outline: "none" },
    ".cm-scroller": {
      fontFamily: "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace",
      lineHeight: "1.65",
    },
    ".cm-content": { padding: "12px 0" },
    ".cm-gutters": {
      backgroundColor: "var(--panel-subtle)",
      color: "var(--panel-muted)",
      borderRight: "1px solid var(--panel-border)",
    },
    ".cm-activeLine": { backgroundColor: "var(--panel-subtle)" },
    ".cm-activeLineGutter": {
      backgroundColor: "var(--panel-subtle)",
      color: "var(--panel-text)",
    },
    ".cm-cursor, .cm-dropCursor": { borderLeftColor: "var(--panel-text)" },
    "&.cm-focused .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection": {
      backgroundColor: "var(--panel-accent-soft)",
    },
    ".cm-selectionMatch": { backgroundColor: "var(--panel-accent-soft)" },
    ".cm-searchMatch": {
      backgroundColor: "var(--panel-subtle)",
      outline: "1px solid var(--panel-accent-border)",
    },
    ".cm-tooltip, .cm-panels": {
      backgroundColor: "var(--panel-surface)",
      borderColor: "var(--panel-border)",
      color: "var(--panel-text)",
    },
  });

  const submitForm = () => {
    editorInput.value = view.state.doc.toString();
    setDirty(false);
    if (typeof editForm.requestSubmit === "function") {
      editForm.requestSubmit();
    } else {
      editForm.submit();
    }
  };

  const state = EditorState.create({
    doc: editorInput.value,
    extensions: [
      basicSetup,
      language.extension,
      syntaxHighlighting(highlightStyle),
      editorTheme,
      keymap.of([
        indentWithTab,
        {
          key: "Mod-s",
          preventDefault: true,
          run: () => {
            submitForm();
            return true;
          },
        },
      ]),
      EditorView.updateListener.of((update) => {
        if (update.docChanged && !dirty) setDirty(true);
      }),
    ],
  });

  editorInput.hidden = true;
  const host = document.createElement("div");
  host.className = "panel-editor-host";
  editorShell.appendChild(host);
  const view = new EditorView({ state, parent: host });
  view.focus();

  editForm.addEventListener("submit", () => {
    editorInput.value = view.state.doc.toString();
    setDirty(false);
  });

  window.addEventListener("beforeunload", (event) => {
    if (!dirty) return;
    event.preventDefault();
    event.returnValue = "";
  });
}
