"use strict";

// Sprintless Coder: a code editor in the project, on the folder the project
// has on the developer's dev environment and the change being worked on
// there. Everything typed here is written to that folder as it is typed, and
// everything that changes there, by an editor on the machine, by git or by
// Claude, shows here as it happens. The sprintless tool on the machine does
// the reading and writing; the server passes it on.
//
// This file is loaded after app.js and uses what that defines.

const coder = {
  built: false,
  key: null, // the project and machine the page listens to, as "project\nmachine"
  events: null, // the stream of what happens there
  connected: false, // the tool on the machine has a line to the server
  heard: false, // the server has said whether it has
  claude: false, // Claude Code is installed on the machine
  claudeVersion: "",
  managed: false, // the machine is an environment the server keeps
  tree: null, // {branch, files: [{path, status}], unsynced, truncated}
  problem: "", // why the folder cannot be read
  files: [], // the open files: {path, model, hash, dirty, saving, again, timer, conflict, note, view}
  active: null, // the path of the file in front
  diff: false, // the file in front is shown against the last commit
  side: "files", // files, search or changes
  expanded: new Set(load("sprintless.coder.expanded", [])),
  filter: "",
  matches: null, // what the last search found
  chat: { running: false, turns: [] },
  engine: load("sprintless.coder.engine", ""),
  panes: { editor: true, preview: true, chat: true, ...load("sprintless.coder.panes", {}) },
  // How wide the parts are, in pixels. The first of editor, preview and
  // chat that is shown takes the room that is left.
  sizes: { side: 240, preview: 460, chat: 340, ...load("sprintless.coder.sizes", {}) },
  preview: null, // {url} or {problem}, for the key
  previewPath: "/",
  out: { preview: null, chat: null }, // the windows of the parts that are shown in a window of their own
  box: null, // how the environment on the server is, when that is the machine
  boxTimer: null,
  monaco: null,
  editor: null,
  differ: null,
  loading: null,
  el: {},
};

// A window that shows one part of the Coder by itself, opened from the
// Coder with ?only=chat in its address.
const SOLO = new URLSearchParams(location.search).get("only") === "chat" ? "chat" : null;
if (SOLO) {
  document.body.classList.add("coder-solo");
  coder.panes = { editor: false, preview: false, chat: true };
}

// The icon for moving a part to a window of its own: a window with an arrow out of it.
function popOutIcon() {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("class", "coder-icon");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  for (const d of ["M14 4h6v6", "M20 4l-8.5 8.5", "M18 14v4a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h4"]) {
    const path = document.createElementNS(ns, "path");
    path.setAttribute("d", d);
    svg.append(path);
  }
  return svg;
}

// popOut moves the preview or the chat to a browser window of its own. The
// Coder takes it back when that window is closed.
function popOut(id) {
  const [projectId] = coder.key.split("\n");
  const to = id === "preview" ? coder.preview.url.replace(/\/$/, "") + coder.previewPath : `/${projectId}/coder?only=chat`;
  const size = id === "preview" ? "width=1200,height=850" : "width=480,height=800";
  const win = window.open(to, `sprintless-${id}-${projectId}`, `popup,${size}`);
  if (!win) return toast("The browser did not let the window open. Allow pop-ups for Sprintless.");
  coder.out[id] = win;
  // Something stays in the Coder.
  if (!["editor", "preview", "chat"].some((part) => coder.panes[part] && !coder.out[part])) coder.panes.editor = true;
  renderCoder(project());
}

// dock takes a part back into the Coder, closing its window if it is open.
function dock(id) {
  const win = coder.out[id];
  coder.out[id] = null;
  if (win && !win.closed) win.close();
  coder.panes[id] = true;
  save("sprintless.coder.panes", coder.panes);
  if (state.tab === "coder") renderCoder(project());
  if (id === "preview") drawPreview(true);
}

// A window that was closed gives its part back.
setInterval(() => {
  for (const id of ["preview", "chat"]) if (coder.out[id]?.closed) dock(id);
}, 500);

const popOutButton = (id, label) =>
  h("button", { class: "coder-pop-out", title: `Move ${label} to a window of its own`, "aria-label": `Move ${label} to a window of its own`, onclick: () => popOut(id) }, popOutIcon());

const coderAt = (rest) => {
  const [project, machine] = coder.key.split("\n");
  return `/api/projects/${encodeURIComponent(project)}/coder/${encodeURIComponent(machine)}${rest}`;
};
// On a server nobody signs in to, the server is told who asks.
const asPerson = () => (state.me.login ? "" : `?person=${encodeURIComponent(state.user)}`);

// The icon of the Coder: angle brackets with a spark, for code that Claude
// helps write.
function coderIcon() {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("class", "coder-icon");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  for (const d of ["M8 8l-4.5 4L8 16", "M16 8l4.5 4L16 16", "M12 5.5l1 2.6 2.6 1-2.6 1-1 2.6-1-2.6-2.6-1 2.6-1z"]) {
    const path = document.createElementNS(ns, "path");
    path.setAttribute("d", d);
    svg.append(path);
  }
  return svg;
}

// ---- The editor ----

// loadMonaco fetches the editor the first time the Coder is opened.
function loadMonaco() {
  if (coder.loading) return coder.loading;
  const base = state.info?.monaco;
  coder.loading = new Promise((resolve, reject) => {
    if (!base) return reject(new Error("This build of Sprintless has no editor in it."));
    const script = document.createElement("script");
    script.src = `${base}/loader.js`;
    script.onerror = () => reject(new Error("The editor could not be fetched from the server."));
    script.onload = () => {
      window.require.config({ paths: { vs: base } });
      window.require(["vs/editor/editor.main"], () => resolve(window.monaco), reject);
    };
    document.head.append(script);
  });
  return coder.loading;
}

async function startEditor() {
  if (coder.editor || coder.starting) return;
  coder.starting = true;
  try {
    const monaco = (coder.monaco = await loadMonaco());
    // The editor sees one file at a time, so what it would say about types
    // and imports across files would be wrong. It still checks the syntax.
    for (const defaults of [monaco.languages.typescript?.typescriptDefaults, monaco.languages.typescript?.javascriptDefaults]) {
      defaults?.setDiagnosticsOptions({ noSemanticValidation: true, noSyntaxValidation: false });
    }
    const options = {
      theme: "vs",
      automaticLayout: true,
      fontSize: 13,
      fontFamily: getComputedStyle(document.documentElement).getPropertyValue("--mono"),
      minimap: { enabled: false },
      scrollBeyondLastLine: false,
      renderWhitespace: "selection",
      tabSize: 2,
      padding: { top: 8 },
    };
    coder.editor = monaco.editor.create(coder.el.editor, { ...options, model: null });
    coder.differ = monaco.editor.createDiffEditor(coder.el.differ, { ...options, renderSideBySide: true, originalEditable: false });
    // Ctrl+S writes now what would be written in a moment anyway.
    const now = () => {
      const f = activeFile();
      if (f) saveFile(f, true);
    };
    coder.editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyS, now);
    coder.differ.getModifiedEditor().addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyS, now);
    coder.editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyP, () => {
      coder.side = "files";
      drawSide();
      coder.el.side.querySelector(".coder-filter")?.focus();
    });
    coder.editor.onDidChangeCursorPosition(drawStatus);
    showActive();
  } catch (err) {
    coder.el.empty.textContent = err.message || "The editor could not be started.";
  }
  coder.starting = false;
}

const activeFile = () => coder.files.find((f) => f.path === coder.active);

// openFile brings a file to the front, fetching it when it is not open yet.
async function openFile(path, line) {
  let f = coder.files.find((x) => x.path === path);
  if (!f) {
    let got;
    try {
      got = await api("GET", coderAt(`/file?path=${encodeURIComponent(path)}`));
    } catch (err) {
      return toast(err.message);
    }
    if (coder.files.some((x) => x.path === path)) return openFile(path, line);
    f = { path, hash: got.hash, dirty: false };
    if (got.missing) f.note = "This file is not in the folder any more.";
    else if (got.binary) f.note = "This file is not text, so it cannot be shown here.";
    else if (got.tooLarge) f.note = "This file is too large to open in the editor.";
    else if (coder.monaco) {
      const uri = coder.monaco.Uri.file(`/${coder.key.replace("\n", "/")}/${path}`);
      f.model = coder.monaco.editor.getModel(uri) || coder.monaco.editor.createModel(got.content, undefined, uri);
      f.model.setValue(got.content);
      f.model.onDidChangeContent(() => {
        if (f.loading) return;
        f.dirty = true;
        clearTimeout(f.timer);
        f.timer = setTimeout(() => saveFile(f), 400);
        drawTabs();
      });
    }
    coder.files.push(f);
  }
  const before = activeFile();
  if (before?.model && coder.editor && !coder.diff) before.view = coder.editor.saveViewState();
  coder.active = path;
  coder.diff = false;
  showActive();
  if (line && f.model && coder.editor) {
    coder.editor.revealLineInCenter(line);
    coder.editor.setPosition({ lineNumber: line, column: 1 });
  }
  coder.editor?.focus();
}

// saveFile writes what the editor holds to the folder on the machine. The
// server is told which version the editor started from, and refuses when the
// file has become another in the meantime.
async function saveFile(f, now) {
  clearTimeout(f.timer);
  if (!f.model || (!f.dirty && !now) || f.conflict) return;
  if (f.saving) return void (f.again = true);
  f.saving = true;
  const content = f.model.getValue();
  const version = f.model.getAlternativeVersionId();
  try {
    const res = await fetch(coderAt(`/file?path=${encodeURIComponent(f.path)}&base=${encodeURIComponent(f.hash || "")}`), {
      method: "PUT",
      headers: { "Content-Type": "text/plain; charset=utf-8" },
      body: content,
    });
    const data = await res.json().catch(() => ({}));
    if (res.status === 409 && data.error === "conflict") {
      f.conflict = true;
    } else if (!res.ok) {
      throw new Error(data.error || `The server answered ${res.status}`);
    } else {
      f.hash = data.hash;
      f.failed = "";
      if (f.model.getAlternativeVersionId() === version) f.dirty = false;
    }
  } catch (err) {
    // Kept in the editor and tried again with the next thing typed.
    f.failed = err.message;
  }
  f.saving = false;
  if (f.again || (f.dirty && !f.conflict && !f.failed)) {
    f.again = false;
    f.timer = setTimeout(() => saveFile(f), 400);
  }
  drawTabs();
  showBanner();
  drawStatus();
}

// reloadFile takes the file as it is on the machine now, when it is another
// than the editor has. What is being typed is never replaced by it.
async function reloadFile(f, force) {
  if (!force && (f.dirty || f.saving || f.conflict)) return;
  let got;
  try {
    got = await api("GET", coderAt(`/file?path=${encodeURIComponent(f.path)}`), undefined, false);
  } catch {
    return;
  }
  if (!force && (f.dirty || f.saving)) return;
  if (got.missing) {
    f.note = f.model ? "" : "This file is not in the folder any more.";
    f.gone = true;
    f.hash = "";
  } else if (f.model && !got.binary && !got.tooLarge && (got.hash !== f.hash || force)) {
    f.gone = false;
    if (f.model.getValue() !== got.content) {
      // Replaced as one edit, so the place in the file is kept.
      f.loading = true;
      f.model.pushEditOperations([], [{ range: f.model.getFullModelRange(), text: got.content }], () => null);
      f.loading = false;
    }
    f.hash = got.hash;
    f.dirty = false;
  } else if (!got.missing) {
    f.gone = false;
  }
  f.conflict = false;
  drawTabs();
  showBanner();
}

function closeFile(path) {
  const i = coder.files.findIndex((f) => f.path === path);
  if (i < 0) return;
  const [f] = coder.files.splice(i, 1);
  // What was typed last is written before the file is let go.
  const done = f.dirty && !f.conflict ? saveFile(f, true) : Promise.resolve();
  done.finally(() => f.model?.dispose());
  if (coder.active === path) {
    coder.active = (coder.files[i] || coder.files[i - 1])?.path ?? null;
    coder.diff = false;
  }
  showActive();
}

// showActive puts the file in front into the editor: as it is, or beside
// what it was in the last commit.
async function showActive() {
  drawTabs();
  drawSide();
  const f = activeFile();
  const { editor, differ, empty } = coder.el;
  const show = (el) => {
    for (const x of [editor, differ, empty]) x.hidden = x !== el;
  };
  showBanner();
  drawStatus();
  if (!f) {
    empty.textContent = coder.editor ? "Pick a file on the left, or ask Claude for a change on the right." : "Starting the editor…";
    return show(empty);
  }
  if (f.note || !f.model || !coder.editor) {
    empty.textContent = f.note || "Starting the editor…";
    return show(empty);
  }
  if (!coder.diff) {
    show(editor);
    if (coder.editor.getModel() !== f.model) {
      coder.editor.setModel(f.model);
      if (f.view) coder.editor.restoreViewState(f.view);
    }
    return;
  }
  let before = "";
  try {
    const got = await api("GET", coderAt(`/file?path=${encodeURIComponent(f.path)}&ref=HEAD`));
    before = got.missing ? "" : got.content;
  } catch (err) {
    toast(err.message);
  }
  if (activeFile() !== f || !coder.diff) return;
  coder.original?.dispose();
  coder.original = coder.monaco.editor.createModel(before, f.model.getLanguageId());
  coder.differ.setModel({ original: coder.original, modified: f.model });
  show(differ);
}

function showBanner() {
  const f = activeFile();
  const { banner } = coder.el;
  if (f?.conflict) {
    banner.hidden = false;
    fill(
      banner,
      h("span", {}, `${f.path} was changed on ${machineName(machine())} while you typed.`),
      h(
        "button",
        {
          onclick: () => {
            // Written over what is there, whatever it is.
            f.conflict = false;
            f.hash = "";
            f.dirty = true;
            saveFile(f, true);
          },
        },
        "Keep mine"
      ),
      h("button", { onclick: () => reloadFile(f, true) }, "Take theirs")
    );
  } else if (f?.gone && f.model) {
    banner.hidden = false;
    fill(banner, h("span", {}, `${f.path} was deleted in the folder. Type in it to bring it back, or close it.`));
  } else if (f?.failed) {
    banner.hidden = false;
    fill(banner, h("span", {}, `Not saved: ${f.failed}`), h("button", { onclick: () => saveFile(f, true) }, "Try again"));
  } else {
    banner.hidden = true;
  }
}

function drawTabs() {
  fill(
    coder.el.tabs,
    coder.files.map((f) =>
      h(
        "div",
        { class: `coder-tab-file${f.path === coder.active ? " current" : ""}`, title: f.path },
        h("button", { class: "coder-tab-name", onclick: () => openFile(f.path) }, f.path.split("/").pop()),
        h("span", { class: `coder-tab-dot${f.conflict || f.failed ? " failed" : f.dirty || f.saving ? " dirty" : ""}`, title: f.conflict ? "Changed on the machine too" : f.dirty || f.saving ? "Saving…" : "Saved" }),
        h("button", { class: "coder-tab-close", "aria-label": `Close ${f.path}`, onclick: () => closeFile(f.path) }, "✕")
      )
    )
  );
}

function drawStatus() {
  const f = activeFile();
  const status = coder.tree?.files.find((x) => x.path === f?.path)?.status;
  const at = coder.editor && f?.model && !coder.diff ? coder.editor.getPosition() : null;
  fill(
    coder.el.status,
    f && h("span", { class: "coder-status-path" }, f.path),
    f?.model && h("span", {}, f.conflict ? "Not saved: changed on the machine" : f.failed ? "Not saved" : f.dirty || f.saving ? "Saving…" : `Saved to ${machineName(machine())}`),
    at && h("span", {}, `Line ${at.lineNumber}, column ${at.column}`),
    f?.model && h("span", {}, f.model.getLanguageId()),
    f?.model &&
      status &&
      h(
        "button",
        {
          class: "coder-link",
          "aria-pressed": String(coder.diff),
          title: "Show the file beside what it was in the last commit",
          onclick: () => {
            coder.diff = !coder.diff;
            showActive();
          },
        },
        coder.diff ? "Back to the file" : "What changed"
      )
  );
}

// ---- The files ----

// folderOf builds the tree the flat list of paths makes.
function folderOf(files) {
  const root = { folders: new Map(), files: [] };
  for (const file of files) {
    const parts = file.path.split("/");
    let at = root;
    for (const name of parts.slice(0, -1)) {
      if (!at.folders.has(name)) at.folders.set(name, { folders: new Map(), files: [], changed: false });
      at = at.folders.get(name);
      if (file.status) at.changed = true;
    }
    at.files.push({ ...file, name: parts.at(-1) });
  }
  return root;
}

const STATUS_TITLE = { M: "Changed since the last commit", A: "New since the last commit", D: "Deleted since the last commit" };

function fileRow(file, depth, label) {
  return h(
    "div",
    { class: `coder-file${file.path === coder.active ? " current" : ""}${file.status === "D" ? " deleted" : ""}`, style: `padding-left: ${8 + depth * 14}px` },
    h("button", { class: "coder-file-name", title: file.path, onclick: () => file.status !== "D" && openFile(file.path) }, label || file.name),
    file.status && h("span", { class: `coder-file-status s-${file.status}`, title: STATUS_TITLE[file.status] }, file.status),
    file.status !== "D" && h("button", { class: "coder-file-act", title: `Rename or move ${file.path}`, onclick: () => askRename(file.path) }, "✎"),
    file.status !== "D" && h("button", { class: "coder-file-act", title: `Delete ${file.path}`, onclick: () => askDelete(file.path) }, "✕")
  );
}

function treeRows(folder, prefix, depth) {
  const rows = [];
  for (const [name, sub] of [...folder.folders].sort(([a], [b]) => a.localeCompare(b))) {
    const path = prefix + name;
    const open = coder.expanded.has(path);
    rows.push(
      h(
        "div",
        { class: "coder-folder", style: `padding-left: ${8 + depth * 14}px` },
        h(
          "button",
          {
            class: "coder-file-name",
            "aria-expanded": String(open),
            onclick: () => {
              if (open) coder.expanded.delete(path);
              else coder.expanded.add(path);
              save("sprintless.coder.expanded", [...coder.expanded].slice(-300));
              drawSide();
            },
          },
          h("span", { class: "coder-chevron", "aria-hidden": "true" }, open ? "▾" : "▸"),
          name
        ),
        sub.changed && h("span", { class: "coder-file-status s-M", title: "Holds changes" }, "•"),
        h("button", { class: "coder-file-act", title: `New file in ${path}`, onclick: () => askNew(`${path}/`) }, "+")
      )
    );
    if (open) rows.push(...treeRows(sub, `${path}/`, depth + 1));
  }
  for (const file of folder.files.sort((a, b) => a.name.localeCompare(b.name))) rows.push(fileRow(file, depth));
  return rows;
}

function drawSide() {
  const { side } = coder.el;
  if (!side) return;
  const files = coder.tree?.files ?? [];
  const changed = files.filter((f) => f.status);
  const tab = (id, label, count) =>
    h(
      "button",
      {
        "aria-current": String(coder.side === id),
        onclick: () => {
          coder.side = id;
          drawSide();
        },
      },
      label,
      count > 0 && h("span", { class: "coder-count" }, String(count))
    );
  const head = h("div", { class: "coder-side-tabs" }, tab("files", "Files"), tab("search", "Search"), tab("changes", "Changes", changed.length));
  let body;
  if (coder.side === "files") {
    const q = coder.filter.trim().toLowerCase();
    const list = h("div", { class: "coder-tree" });
    const draw = () => {
      const q = coder.filter.trim().toLowerCase();
      fill(
        list,
        coder.problem && h("p", { class: "coder-note" }, coder.problem),
        !coder.tree && !coder.problem && h("p", { class: "coder-note" }, "Reading the folder…"),
        q
          ? files
              .filter((f) => f.path.toLowerCase().includes(q))
              .slice(0, 200)
              .map((f) => fileRow(f, 0, f.path))
          : treeRows(folderOf(files), "", 0),
        coder.tree?.truncated && h("p", { class: "coder-note" }, "The folder holds more files than are listed.")
      );
    };
    draw();
    body = [
      h(
        "div",
        { class: "coder-side-tools" },
        h("input", {
          type: "search",
          class: "coder-filter",
          placeholder: "Go to file",
          "aria-label": "Go to file",
          value: q ? coder.filter : "",
          oninput: (e) => {
            coder.filter = e.target.value;
            draw();
          },
          onkeydown: (e) => {
            // Enter opens the first one found.
            if (e.key !== "Enter") return;
            const hit = files.find((f) => f.status !== "D" && f.path.toLowerCase().includes(coder.filter.trim().toLowerCase()));
            if (hit) openFile(hit.path);
          },
        }),
        h("button", { class: "switch", title: "New file", onclick: () => askNew("") }, "+ File")
      ),
      list,
    ];
  } else if (coder.side === "search") {
    const list = h("div", { class: "coder-tree" });
    const draw = () =>
      fill(
        list,
        coder.matches == null
          ? h("p", { class: "coder-note" }, "Searches every file of the project that git keeps.")
          : coder.matches.length === 0
            ? h("p", { class: "coder-note" }, "Nothing found.")
            : coder.matches.map((m) =>
                h(
                  "button",
                  { class: "coder-match", onclick: () => openFile(m.path, m.line) },
                  h("span", { class: "coder-match-at" }, `${m.path}:${m.line}`),
                  h("span", { class: "coder-match-text" }, m.text.trim().slice(0, 200))
                )
              )
      );
    draw();
    body = [
      h(
        "form",
        {
          class: "coder-side-tools",
          onsubmit: async (e) => {
            e.preventDefault();
            const q = e.target.elements.q.value.trim();
            if (!q) return;
            coder.query = q;
            try {
              coder.matches = await api("GET", coderAt(`/search?q=${encodeURIComponent(q)}`));
            } catch (err) {
              toast(err.message);
            }
            draw();
          },
        },
        h("input", { type: "search", name: "q", class: "coder-filter", placeholder: "Search in files", "aria-label": "Search in files", value: coder.query || "" }),
        h("button", { class: "switch" }, "Search")
      ),
      list,
    ];
  } else {
    const message = h("textarea", { class: "coder-commit-message", rows: "3", placeholder: "What this commit does", "aria-label": "Commit message" }, coder.message || "");
    message.addEventListener("input", () => (coder.message = message.value));
    body = [
      h(
        "div",
        { class: "coder-tree" },
        changed.length === 0 && h("p", { class: "coder-note" }, "Nothing has changed since the last commit."),
        changed.map((f) =>
          h(
            "div",
            { class: `coder-file${f.path === coder.active ? " current" : ""}${f.status === "D" ? " deleted" : ""}` },
            h(
              "button",
              {
                class: "coder-file-name",
                title: `${f.path}: show what changed`,
                onclick: async () => {
                  if (f.status === "D") return;
                  await openFile(f.path);
                  coder.diff = true;
                  showActive();
                },
              },
              f.path
            ),
            h("span", { class: `coder-file-status s-${f.status}`, title: STATUS_TITLE[f.status] }, f.status),
            h("button", { class: "coder-file-act", title: `Put ${f.path} back as it was in the last commit`, onclick: () => askDiscard(f.path) }, "↺")
          )
        )
      ),
      h(
        "form",
        {
          class: "coder-commit",
          onsubmit: async (e) => {
            e.preventDefault();
            if (!message.value.trim()) return message.focus();
            // Everything typed is in the folder before it is committed.
            await Promise.all(coder.files.filter((f) => f.dirty).map((f) => saveFile(f, true)));
            try {
              await api("POST", coderAt("/commit"), { message: message.value.trim() }, "Committing…");
              coder.message = "";
              toast("Committed. The sprintless tool pushes it and runs the checks.");
            } catch (err) {
              toast(err.message);
            }
            drawSide();
          },
        },
        message,
        h("button", { class: "new-change", disabled: changed.length === 0 }, `Commit ${changed.length || ""} ${changed.length === 1 ? "file" : "files"}`.replace("  ", " ")),
        coder.tree?.unsynced && h("p", { class: "coder-note" }, `Not committed yet: ${coder.tree.unsynced}.`)
      ),
    ];
  }
  // The field being typed in keeps its place.
  const focused = document.activeElement?.classList.contains("coder-filter") || document.activeElement?.classList.contains("coder-commit-message");
  if (focused && side.contains(document.activeElement)) {
    const tree = side.querySelector(".coder-tree");
    const next = body.find((x) => x.classList?.contains("coder-tree"));
    if (tree && next) return tree.replaceWith(next), side.querySelector(".coder-side-tabs").replaceWith(head);
  }
  fill(side, head, body);
}

// askName opens a small form for one name.
function askName(title, label, value, button, done) {
  const dialog = document.getElementById("dialog");
  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const input = h("input", { name: "name", value, autocomplete: "off", spellcheck: "false", required: true });
  dialog.classList.remove("wide");
  dialog.replaceChildren(
    h(
      "form",
      {
        onsubmit: async (e) => {
          e.preventDefault();
          try {
            await done(input.value.trim().replace(/^\/+/, ""));
            dialog.close();
          } catch (err) {
            error.textContent = err.message;
            error.hidden = false;
          }
        },
      },
      h("h2", {}, title),
      h("label", {}, h("span", {}, label), input),
      error,
      h("div", { class: "form-buttons" }, h("button", { type: "button", onclick: () => dialog.close() }, "Cancel"), h("button", { class: "primary" }, button))
    )
  );
  dialog.showModal();
  input.focus();
  input.setSelectionRange(value.length, value.length);
}

function askConfirm(title, text, button, done) {
  const dialog = document.getElementById("dialog");
  dialog.classList.remove("wide");
  dialog.replaceChildren(
    h(
      "form",
      {
        onsubmit: async (e) => {
          e.preventDefault();
          dialog.close();
          try {
            await done();
          } catch (err) {
            toast(err.message);
          }
        },
      },
      h("h2", {}, title),
      h("p", { class: "form-note" }, text),
      h("div", { class: "form-buttons" }, h("button", { type: "button", onclick: () => dialog.close() }, "Cancel"), h("button", { class: "primary" }, button))
    )
  );
  dialog.showModal();
}

const askNew = (folder) =>
  askName("New file", "Its path in the project", folder, "Create", async (path) => {
    if (!path || path.endsWith("/")) throw new Error("Give the file a name.");
    if (coder.tree?.files.some((f) => f.path === path)) throw new Error("There is a file with that name.");
    const res = await fetch(coderAt(`/file?path=${encodeURIComponent(path)}`), { method: "PUT", body: "" });
    if (!res.ok) throw new Error((await res.json().catch(() => ({}))).error || "The file could not be made.");
    const parts = path.split("/");
    for (let i = 1; i < parts.length; i++) coder.expanded.add(parts.slice(0, i).join("/"));
    await openFile(path);
  });

const askRename = (from) =>
  askName("Rename or move", "Its new path in the project", from, "Rename", async (to) => {
    if (!to || to === from) return;
    const open = coder.files.find((f) => f.path === from);
    if (open?.dirty) await saveFile(open, true);
    await api("POST", coderAt("/rename"), { from, to });
    if (open) {
      closeFile(from);
      await openFile(to);
    }
  });

const askDelete = (path) =>
  askConfirm(`Delete ${path}?`, "It is deleted from the folder on the machine. Until it is committed, Changes can bring it back.", "Delete", async () => {
    await api("DELETE", coderAt(`/file?path=${encodeURIComponent(path)}`));
    if (coder.files.some((f) => f.path === path)) {
      coder.files.find((f) => f.path === path).dirty = false;
      closeFile(path);
    }
  });

const askDiscard = (path) =>
  askConfirm(`Put ${path} back?`, "What has changed in it since the last commit is thrown away.", "Put it back", async () => {
    await api("POST", coderAt("/discard"), { path });
    const open = coder.files.find((f) => f.path === path);
    if (open) await reloadFile(open, true);
  });

// ---- What happens on the machine ----

function listen(key) {
  coder.events?.close();
  for (const f of coder.files) f.model?.dispose();
  Object.assign(coder, {
    key,
    events: null,
    connected: false,
    heard: false,
    tree: null,
    problem: "",
    files: [],
    active: null,
    diff: false,
    matches: null,
    chat: { running: false, turns: [] },
    preview: null,
    previewPath: "/",
  });
  coder.editor?.setModel(null);
  coder.el.frame.removeAttribute("src");
  if (!key) return;
  const events = (coder.events = new EventSource(coderAt("/events")));
  const on = (kind, fn) =>
    events.addEventListener(kind, (e) => {
      if (coder.events === events) fn(JSON.parse(e.data));
    });
  on("machine", (m) => {
    const was = coder.connected;
    Object.assign(coder, { heard: true, connected: m.connected, claude: Boolean(m.claude), claudeVersion: m.claudeVersion || "", managed: Boolean(m.managed) });
    if (was && !m.connected) coder.tree = null;
    renderCoder(project());
  });
  on("folder", (change) => {
    if (change.problem) {
      coder.problem = change.problem;
      coder.tree = null;
    } else {
      const first = !coder.tree;
      const branch = coder.tree?.branch;
      coder.problem = "";
      coder.tree = change.tree;
      const all = first || (branch && branch !== change.tree.branch);
      for (const f of coder.files) {
        if (all || change.changed?.includes(f.path) || change.removed?.includes(f.path)) reloadFile(f);
      }
      if (first || all) renderCoder(project());
    }
    drawSide();
    drawStatus();
  });
  on("chat", (chat) => {
    coder.chat = chat;
    drawChat();
  });
  on("said", said);
  loadPreview();
}

async function loadPreview() {
  const key = coder.key;
  try {
    const got = await api("GET", coderAt("/preview"), undefined, false);
    if (coder.key !== key) return;
    coder.preview = got;
  } catch (err) {
    coder.preview = { problem: err.message };
  }
  drawPreview(true);
}

// ---- The preview ----

function drawPreview(navigate) {
  const { previewBar, frame, previewNote } = coder.el;
  const url = coder.preview?.url;
  const at = url ? url.replace(/\/$/, "") + coder.previewPath : "";
  const path = h("input", {
    class: "coder-preview-path",
    "aria-label": "The page shown",
    value: coder.previewPath,
    spellcheck: "false",
    onkeydown: (e) => {
      if (e.key !== "Enter") return;
      coder.previewPath = `/${e.target.value.trim().replace(/^\/+/, "")}`;
      drawPreview(true);
    },
  });
  fill(
    previewBar,
    h("span", { class: "coder-pane-title" }, "Preview"),
    h("button", { class: "switch", title: "Load the page again", disabled: !url, onclick: () => drawPreview(true) }, "⟳"),
    path,
    url &&
      h(
        "button",
        {
          class: "switch",
          title: "Copy the address, to open it on a phone or pass it to someone",
          onclick: async () => {
            await navigator.clipboard.writeText(at).catch(() => {});
            toast("Copied. Anyone with the address sees your local server while it runs.");
          },
        },
        "Copy link"
      ),
    url && popOutButton("preview", "the preview")
  );
  previewNote.hidden = Boolean(url);
  frame.hidden = !url;
  previewNote.textContent = coder.preview?.problem || "Finding where the local server is shown…";
  if (url && navigate && coder.panes.preview && !coder.out.preview) frame.src = at;
}

// ---- The chat ----

const ENGINES = {
  "claude-code": "Claude Code on the machine",
  platform: "Claude through Sprintless",
};

// engines says which ways of asking Claude there are here, and for the ones
// that are not, why.
function engines() {
  const m = machineName(machine());
  return [
    {
      id: "claude-code",
      label: coder.managed ? "Claude Code" : `Claude Code on ${m}`,
      missing: coder.managed ? "An environment on the Sprintless server has no Claude Code of its own." : coder.claude ? "" : `Claude Code is not installed on ${m}.`,
      about: `Runs Claude Code on ${m}${coder.claudeVersion ? `, version ${coder.claudeVersion.split(" ")[0]}` : ""}, signed in as you are there.`,
    },
    {
      id: "platform",
      label: "Claude through Sprintless",
      missing: state.info?.coder?.claude ? "" : "No Anthropic key is set on this Sprintless server. An administrator sets one under Administration.",
      about: "Asked by the Sprintless server with its Anthropic key. It reads and writes the files on the machine.",
    },
  ];
}

function engine() {
  const all = engines();
  return all.find((e) => e.id === coder.engine && !e.missing) || all.find((e) => !e.missing) || null;
}

// said takes one thing that happened in the chat into what is shown.
function said(ev) {
  const turns = coder.chat.turns;
  const last = () => {
    if (turns.at(-1)?.role !== "assistant") turns.push({ role: "assistant", parts: [] });
    const t = turns.at(-1);
    t.parts ??= [];
    return t;
  };
  if (ev.kind === "user") {
    turns.push({ role: "user", text: ev.text }, { role: "assistant", parts: [] });
    coder.chat.running = true;
  } else if (ev.kind === "text") {
    const t = last();
    if (t.parts.at(-1)?.kind === "text") t.parts.at(-1).text += ev.text;
    else t.parts.push({ kind: "text", text: ev.text });
  } else if (ev.kind === "tool") {
    last().parts.push({ kind: "tool", name: ev.name, detail: ev.detail });
  } else if (ev.kind === "failed") {
    const tool = last().parts.findLast((p) => p.kind === "tool");
    if (tool) tool.failed = true;
  } else if (ev.kind === "done") {
    coder.chat.running = false;
    if (ev.error) last().error = ev.error;
  } else if (ev.kind === "reset") {
    coder.chat = { running: false, turns: [] };
  }
  drawChat();
}

// chatText shows what Claude said: paragraphs, lists and code.
function chatText(text) {
  const out = [];
  const pieces = text.split(/```/);
  pieces.forEach((piece, i) => {
    if (i % 2) {
      // The first line of a fence names the language.
      out.push(h("pre", { class: "coder-chat-code" }, piece.replace(/^[^\n]*\n/, "").replace(/\n$/, "")));
      return;
    }
    for (const block of piece.split(/\n{2,}/)) {
      if (!block.trim()) continue;
      const lines = block.split("\n");
      if (lines.every((l) => /^\s*[-*]\s+/.test(l))) out.push(h("ul", {}, lines.map((l) => h("li", {}, inline(l.replace(/^\s*[-*]\s+/, ""))))));
      else out.push(h("p", {}, inline(block.replace(/^#+\s+/, ""))));
    }
  });
  return out;
}

function drawChat() {
  const { chatHead, chatLog, chatForm } = coder.el;
  if (!chatLog) return;
  const using = engine();
  const all = engines();
  fill(
    chatHead,
    h("span", { class: "coder-pane-title" }, "Claude"),
    h(
      "select",
      {
        class: "coder-engine",
        "aria-label": "How Claude is asked",
        title: using?.about || "",
        disabled: coder.chat.running,
        onchange: (e) => {
          coder.engine = e.target.value;
          save("sprintless.coder.engine", coder.engine);
          drawChat();
        },
      },
      !using && h("option", { value: "", selected: true }, "Not available here"),
      all.map((e) => h("option", { value: e.id, disabled: Boolean(e.missing), selected: e.id === using?.id }, e.label))
    ),
    h(
      "button",
      {
        class: "switch",
        title: "Start over, with nothing said yet",
        disabled: coder.chat.running || coder.chat.turns.length === 0,
        onclick: async () => {
          try {
            await api("DELETE", coderAt("/chat"));
          } catch (err) {
            toast(err.message);
          }
        },
      },
      "New chat"
    ),
    !SOLO && popOutButton("chat", "the chat")
  );
  const near = chatLog.scrollHeight - chatLog.scrollTop - chatLog.clientHeight < 60;
  const turns = coder.chat.turns;
  fill(
    chatLog,
    turns.length === 0 &&
      h(
        "div",
        { class: "coder-chat-empty" },
        h("b", {}, "Ask Claude to change the project"),
        using ? h("p", {}, using.about) : null,
        all.filter((e) => e.missing).map((e) => h("p", { class: "coder-note" }, e.missing)),
        using && h("p", {}, "The files it changes show up in the editor as it writes them, and the preview follows.")
      ),
    turns.map((t, i) =>
      t.role === "user"
        ? h("div", { class: "coder-said user" }, t.text)
        : h(
            "div",
            { class: "coder-said" },
            (t.parts || []).map((p) => {
              if (p.kind === "text") return h("div", { class: "coder-said-text" }, chatText(p.text));
              // Claude Code names files from the top of the machine; here
              // they are named as the project has them.
              const file = p.detail && coder.tree?.files.find((f) => f.status !== "D" && (f.path === p.detail || p.detail.endsWith(`/${f.path}`)));
              return h(
                "button",
                {
                  class: `coder-did${p.failed ? " failed" : ""}`,
                  title: p.failed ? "This did not work" : file ? `Open ${file.path}` : null,
                  // From a window of its own, the file opens in the Coder.
                  onclick: () => file && (SOLO ? window.opener?.openFile?.(file.path) : openFile(file.path)),
                },
                h("b", {}, p.name),
                p.detail && h("span", {}, file?.path || p.detail)
              );
            }),
            t.error && h("p", { class: "coder-said-error" }, t.error),
            coder.chat.running && i === turns.length - 1 && h("span", { class: "coder-working" }, "Working…")
          )
    )
  );
  if (near) chatLog.scrollTop = chatLog.scrollHeight;
  const field = chatForm.elements.text;
  field.disabled = !using;
  field.placeholder = using ? "What should change?" : "Claude cannot be asked here yet";
  const send = chatForm.querySelector(".coder-send");
  send.textContent = coder.chat.running ? "■ Stop" : "Send";
  send.disabled = !using;
  const switching = using && coder.chat.engine && coder.chat.engine !== using.id && turns.length > 0;
  coder.el.chatNote.hidden = !switching;
  coder.el.chatNote.textContent = switching ? `Asking ${using.label} starts a new conversation.` : "";
}

async function sendChat() {
  const { chatForm } = coder.el;
  if (coder.chat.running) {
    return api("POST", coderAt("/chat/stop"), undefined, false).catch((err) => toast(err.message));
  }
  const field = chatForm.elements.text;
  const text = field.value.trim();
  const using = engine();
  if (!text || !using) return;
  // Claude reads the folder, so what was typed is written first.
  await Promise.all(coder.files.filter((f) => f.dirty).map((f) => saveFile(f, true)));
  try {
    await api("POST", coderAt("/chat"), { engine: using.id, text }, false);
    field.value = "";
  } catch (err) {
    toast(err.message);
  }
}

// ---- An environment on the Sprintless server ----

async function serverEnvironment(method) {
  // Asked now and then while the environment starts: only a click shows the loader.
  const got = await api(method, `/api/server-environment${asPerson()}`, undefined, method !== "GET" && "Working on it…");
  if (got.people) state.people = got.people;
  coder.box = got;
  return got;
}

// useServerEnvironment makes the environment the server keeps for the
// developer the one they work on, and starts it when it does not run.
async function useServerEnvironment() {
  try {
    const got = await serverEnvironment("POST");
    state.machines[state.user] = got.machine;
    save("sprintless.machines", state.machines);
  } catch (err) {
    toast(err.message);
  }
  render();
}

async function stopServerEnvironment() {
  try {
    await serverEnvironment("DELETE");
  } catch (err) {
    toast(err.message);
  }
  render();
}

// watchBox asks how the environment on the server is, while it is the
// machine and has no line to the server yet.
function watchBox(on) {
  if (!on) {
    clearInterval(coder.boxTimer);
    coder.boxTimer = null;
    return;
  }
  if (coder.boxTimer) return;
  const ask = async () => {
    const before = JSON.stringify(coder.box);
    try {
      await serverEnvironment("GET");
    } catch {
      return;
    }
    if (JSON.stringify(coder.box) !== before && state.tab === "coder") renderCoder(project());
  };
  ask();
  coder.boxTimer = setInterval(ask, 2500);
}

// ---- The page ----

function buildCoder() {
  const root = document.getElementById("view-coder");
  const el = coder.el;
  el.bar = h("div", { class: "coder-bar" });
  el.gate = h("div", { class: "coder-gate", hidden: true });
  el.side = h("aside", { class: "coder-side", "aria-label": "Files" });
  el.tabs = h("div", { class: "coder-tabs" });
  el.banner = h("div", { class: "coder-banner", role: "alert", hidden: true });
  el.editor = h("div", { class: "coder-editor", hidden: true });
  el.differ = h("div", { class: "coder-editor", hidden: true });
  el.empty = h("div", { class: "coder-empty" }, "Starting the editor…");
  el.status = h("div", { class: "coder-status" });
  el.previewBar = h("div", { class: "coder-pane-head" });
  el.frame = h("iframe", { class: "coder-frame", title: "The project's local server", hidden: true });
  el.previewNote = h("div", { class: "coder-empty" });
  el.preview = h("section", { class: "coder-preview", "aria-label": "Preview" }, el.previewBar, el.frame, el.previewNote);
  el.chatHead = h("div", { class: "coder-pane-head" });
  el.chatLog = h("div", { class: "coder-chat-log" });
  el.chatNote = h("p", { class: "coder-note", hidden: true });
  el.chatForm = h(
    "form",
    {
      class: "coder-chat-form",
      onsubmit: (e) => {
        e.preventDefault();
        sendChat();
      },
    },
    h("textarea", {
      name: "text",
      rows: "3",
      "aria-label": "Ask Claude",
      onkeydown: (e) => {
        // Enter sends; Shift+Enter makes a new line.
        if (e.key !== "Enter" || e.shiftKey || e.isComposing) return;
        e.preventDefault();
        if (!coder.chat.running) sendChat();
      },
    }),
    h("button", { class: "new-change coder-send" }, "Send")
  );
  el.chat = h("section", { class: "coder-chat", "aria-label": "Claude" }, el.chatHead, el.chatLog, el.chatNote, el.chatForm);
  el.main = h("section", { class: "coder-main" }, el.tabs, el.banner, el.editor, el.differ, el.empty, el.status);
  el.handles = ["main", "preview", "chat"].map((part) => {
    const handle = h("div", { class: "coder-handle", role: "separator", "aria-orientation": "vertical", title: "Drag to make room" });
    dragHandle(handle, part);
    return handle;
  });
  el.body = h("div", { class: "coder-body" }, el.side, el.handles[0], el.main, el.handles[1], el.preview, el.handles[2], el.chat);
  fill(root, h("div", { class: "coder" }, el.bar, el.gate, el.body));
  coder.built = true;
}

// The gate and environment the changes in development belong to, as the
// pipeline finds them.
function coderLocal(p) {
  const gate = p.steps.find((s) => s.kind === "gate" && s.local);
  const from = p.steps.find((s) => s.kind === "action" && s.from);
  const env = p.steps.find((s) => s.kind === "environment" && s.id === from?.from);
  const changes = gate ? p.items.filter((i) => i.gateId === gate.id) : [];
  return { gate, env, changes };
}

// paneToggle is the switch that shows or hides one part of the Coder. The
// last part that is shown cannot be hidden.
function paneToggle(id, label, ready) {
  const out = Boolean(coder.out[id]);
  const on = coder.panes[id] && !out;
  const last = on && ["editor", "preview", "chat"].filter((part) => coder.panes[part] && !coder.out[part]).length === 1;
  return h(
    "label",
    { class: `coder-toggle${ready && !last ? "" : " off"}` },
    h("span", { title: out ? "In a window of its own. Switch it on to take it back." : null }, out ? `${label} ↗` : label),
    h(
      "button",
      {
        type: "button",
        class: "ios-switch",
        role: "switch",
        "aria-checked": String(on),
        "aria-label": `Show ${label.toLowerCase()}`,
        disabled: !ready || last,
        onclick: () => {
          if (out) return dock(id);
          coder.panes[id] = !on;
          save("sprintless.coder.panes", coder.panes);
          renderCoder(project());
          if (id === "preview" && coder.panes.preview) drawPreview(true);
        },
      },
      h("span", { class: "ios-knob" })
    )
  );
}

// The parts beside each other, from the left. The files belong to the editor.
const PARTS = ["side", "main", "preview", "chat"];
const partShown = (part) => {
  const id = part === "side" || part === "main" ? "editor" : part;
  return coder.panes[id] && !coder.out[id];
};
// The part that takes the room the others leave.
const elastic = () => ["main", "preview", "chat"].find(partShown);

// layoutCoder gives every part its width and shows the delimiters between
// the ones that are shown.
function layoutCoder() {
  const el = coder.el;
  const flex = elastic();
  for (const part of PARTS) {
    el[part].hidden = !partShown(part);
    // In a narrow window the parts with a width of their own give way too,
    // so the one that takes the rest is never squeezed out.
    el[part].style.flex = part === flex ? "1 1 0" : `0 1 ${coder.sizes[part]}px`;
    el[part].style.minWidth = part === flex ? "300px" : "140px";
  }
  // A delimiter stands in front of a part, and is there when something is shown on both sides of it.
  PARTS.slice(1).forEach((part, i) => {
    el.handles[i].hidden = !partShown(part) || !PARTS.slice(0, i + 1).some(partShown);
  });
}

// dragHandle makes the delimiter in front of a part something to drag: the
// parts on either side of it trade room.
function dragHandle(handle, part) {
  handle.addEventListener("pointerdown", (e) => {
    const at = PARTS.indexOf(part);
    const left = PARTS.slice(0, at).findLast(partShown);
    const flex = elastic();
    // From the widths as they are drawn, which a narrow window makes smaller than asked for.
    const width = (name) => coder.el[name].getBoundingClientRect().width;
    const start = { x: e.clientX, left: width(left), right: width(part) };
    // Never so narrow that a part cannot be used, nor so wide that the one that gives way is gone.
    const room = width(flex) - 300;
    handle.setPointerCapture(e.pointerId);
    handle.classList.add("dragging");
    const move = (ev) => {
      let dx = ev.clientX - start.x;
      if (left !== flex && part !== flex) {
        // Two parts with a width of their own: what one gets, the other gives.
        dx = Math.max(160 - start.left, Math.min(start.right - 160, dx));
        coder.sizes[left] = start.left + dx;
        coder.sizes[part] = start.right - dx;
      } else if (left === flex) {
        dx = Math.max(-room, Math.min(start.right - 160, dx));
        coder.sizes[part] = start.right - dx;
      } else {
        dx = Math.max(160 - start.left, Math.min(room, dx));
        coder.sizes[left] = start.left + dx;
      }
      layoutCoder();
    };
    const done = () => {
      handle.classList.remove("dragging");
      handle.removeEventListener("pointermove", move);
      for (const name of Object.keys(coder.sizes)) coder.sizes[name] = Math.round(coder.sizes[name]);
      save("sprintless.coder.sizes", coder.sizes);
    };
    handle.addEventListener("pointermove", move);
    handle.addEventListener("pointerup", done, { once: true });
    handle.addEventListener("pointercancel", done, { once: true });
    e.preventDefault();
  });
}

// renderCoder draws the Coder for the project. It is called whenever
// something about the project changes, so it only replaces what is cheap to
// replace: the editor and what is typed in it stay.
function renderCoder(p) {
  if (!p || state.tab !== "coder") return;
  if (!coder.built) buildCoder();
  const el = coder.el;
  const m = machine();
  const { gate, env, changes } = coderLocal(p);
  const working = changes.find((i) => i.id === p.checkouts[m]);
  const onServer = Boolean(m) && m === serverMachine();
  const key = m && can.start() ? `${p.id}\n${m}` : null;
  if (key !== coder.key) listen(key);
  watchBox(onServer && !coder.connected);

  const mine = yourChanges(p, changes);
  const pickable = working && !mine.includes(working) ? [working, ...mine] : mine;
  // There is something to edit when a change is checked out on a machine that answers.
  const ready = can.start() && Boolean(gate) && Boolean(m) && coder.connected && Boolean(working);
  fill(
    el.bar,
    h("span", { class: "coder-name" }, coderIcon(), "Coder"),
    h("div", { class: "coder-bar-env" }, devEnvPicker()),
    m &&
      gate &&
      h(
        "select",
        {
          class: `coder-change${working ? "" : " none"}`,
          "aria-label": "The change being worked on",
          title: working ? `${machineName(m)} has ${working.title} checked out` : "Select the change to work on",
          disabled: !coder.connected,
          onchange: (e) => {
            const picked = e.target.value;
            if (picked === "+new") {
              // Not a change to switch to: the list goes back to what it showed.
              e.target.value = working?.id ?? "";
              return openChangeForm();
            }
            if (picked) workOn(p, picked, working);
          },
        },
        !working && h("option", { value: "", selected: true, disabled: true }, "Select change"),
        pickable.map((i) => h("option", { value: i.id, selected: i.id === working?.id }, i.title)),
        h("option", { disabled: true }, "──────────"),
        h("option", { value: "+new" }, "+ Create new change")
      ),
    h("span", { class: "coder-bar-space" }),
    ready && env && h("div", { class: "coder-bar-server" }, devServerEl(p, env)),
    onServer && coder.box?.state === "running" && h("button", { class: "switch", title: "Stop the environment on the Sprintless server. Your work there is kept.", onclick: stopServerEnvironment }, "Stop environment"),
    h("div", { class: "coder-toggles" }, paneToggle("editor", "Editor", ready), paneToggle("preview", "Preview", ready), paneToggle("chat", "Claude", ready))
  );

  // What has to be in place before there is something to edit.
  let need = null;
  if (!can.start()) {
    need = [h("b", {}, "The Coder is for developers"), h("p", {}, "An administrator gives you the developer role.")];
  } else if (!gate) {
    need = [h("b", {}, "This project has no local development in its pipeline")];
  } else if (!m) {
    need = [
      h("b", {}, "Choose your dev environment"),
      h("p", {}, "The Coder works on the project's folder on the environment you choose above. The pipeline uses the same one."),
      myMachines().length === 0 && h("button", { class: "new-change", onclick: openInstall }, "Get sprintless on your machine"),
      state.info?.coder?.server && !serverMachine() && h("button", { class: "switch", onclick: useServerEnvironment }, "Or develop on the Sprintless server"),
    ];
  } else if (!coder.connected) {
    const box = coder.box;
    if (onServer && box && box.state !== "running") {
      need =
        box.state === "starting"
          ? [h("b", {}, "Setting up your environment on the Sprintless server"), h("p", {}, "The first time takes a few minutes: the server builds what the environment is made from.")]
          : box.state === "failed"
            ? [h("b", {}, "The environment could not be started"), h("p", { class: "coder-said-error" }, box.problem), h("button", { class: "new-change", onclick: useServerEnvironment }, "Try again")]
            : [h("b", {}, "Your environment on the Sprintless server is stopped"), h("p", {}, "Your work there is kept."), h("button", { class: "new-change", onclick: useServerEnvironment }, "Start it")];
    } else if (onServer) {
      need = [h("b", {}, "Starting your environment on the Sprintless server…")];
    } else if (!coder.heard) {
      need = [h("b", {}, `Connecting to ${m}…`)];
    } else {
      need = [
        h("b", {}, `${m} is not connected`),
        h("p", {}, "Open a terminal on it and run ", h("code", {}, "sprintless"), ". The Coder opens as soon as it answers."),
        h("button", { class: "switch", onclick: openInstall }, "Get sprintless on your machine"),
      ];
    }
  } else if (!working) {
    need = [h("b", {}, "Select a change"), h("p", {}, `${machineName(m)} has no change checked out. Select the one to work on in the list above, or create a new one there.`)];
  }
  el.gate.hidden = !need;
  el.body.hidden = Boolean(need);
  if (need) return fill(el.gate, h("div", { class: "coder-gate-box" }, coderIcon(), need));

  layoutCoder();
  if (SOLO) {
    document.title = `Claude · ${p.name}`;
    return drawChat();
  }
  startEditor();
  drawSide();
  drawTabs();
  drawStatus();
  drawChat();
  if (!el.previewBar.firstChild) drawPreview(false);
  if (coder.panes.preview && coder.preview?.url && !el.frame.getAttribute("src")) drawPreview(true);
}

// What is typed is written before the page is left.
window.addEventListener("beforeunload", () => {
  // The windows of its parts go with the Coder.
  for (const win of Object.values(coder.out)) if (win && !win.closed) win.close();
  for (const f of coder.files) if (f.dirty && f.model && !f.conflict) saveFile(f, true);
});
