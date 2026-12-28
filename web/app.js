// The Sprintless website. Plain JavaScript, no build step: the server owns
// the pipeline and its rules, this file only draws it and sends changes back.

// load and save keep small choices in the browser between visits.
function load(key, fallback) {
  try {
    return JSON.parse(localStorage.getItem(key)) ?? fallback;
  } catch {
    return fallback;
  }
}
function save(key, value) {
  try {
    localStorage.setItem(key, JSON.stringify(value));
  } catch {
    // Without storage the choice just lasts until the page is closed.
  }
}

const state = {
  projects: [],
  readmes: null, // per project: the start of its README, once it is read
  readmesOf: "", // the projects the READMEs were asked for
  projectId: null, // from the address: /webshop
  tab: "pipeline", // which view is open, from the address: /webshop/requirements
  page: null, // a page that belongs to no project, from the address: /-/administration
  demo: false, // the projects are made up
  // Who is signed in, and what they may do: {login, org, name, admin, roles}.
  // On a server nobody signs in to (login is false) you are its first person
  // and may do everything.
  me: { login: false, admin: true, roles: [] },
  people: [], // everyone, with their machines
  user: null,
  machines: load("sprintless.machines", {}), // the machine each person is sitting at
  recent: load("sprintless.recent", {}), // per project: the changes picked to work on, the latest first
  open: load("sprintless.open", []), // the projects that have a tab in the top bar
  hidden: load("sprintless.hidden", []), // the projects taken off the front page, until they are opened again
  itemId: null, // the item whose results are shown on the pipeline
  drag: null, // what is being dragged: {id, kind}, kind being a requirement kind, "action" or "feature"
  requirementView: load("sprintless.requirementView", "epics"), // the requirements as a tree of epics, or as a board
  folded: load("sprintless.folded", []), // the epics that are folded in the epic view
};

// The icon of each kind of requirement: a flask for a test, sparkles for an
// AI review, a person with a tick for an approval. Drawn as lines, in the
// colour of the kind.
const KIND_ICON = {
  suite: [["path", { d: "M9 3h6" }], ["path", { d: "M10 3v6l-5.2 9.1A2 2 0 0 0 6.5 21h11a2 2 0 0 0 1.7-2.9L14 9V3" }], ["path", { d: "M7.2 15h9.6" }]],
  review: [["path", { d: "M11 3.5l1.9 5.1 5.1 1.9-5.1 1.9L11 17.5l-1.9-5.1-5.1-1.9 5.1-1.9z" }], ["path", { d: "M18.5 14.5l.8 2 2 .8-2 .8-.8 2-.8-2-2-.8 2-.8z" }]],
  approval: [["circle", { cx: "9", cy: "7", r: "3.5" }], ["path", { d: "M2.5 20c0-3.6 2.9-6.5 6.5-6.5 1.3 0 2.5.4 3.5 1" }], ["path", { d: "M14 17.5l3 3 5.5-6" }]],
  // Not a kind of requirement: the gear that opens a project's settings.
  gear: [
    ["path", { d: "M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z" }],
    ["circle", { cx: "12", cy: "12", r: "3" }],
  ],
};
function kindIcon(kind) {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("class", "kind-icon");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  for (const [tag, attrs] of KIND_ICON[kind] ?? []) {
    const el = document.createElementNS(ns, tag);
    for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
    svg.append(el);
  }
  return svg;
}
const KIND_TITLE = { suite: "Test suite", approval: "Approval by a person", review: "Review by an AI agent" };
const STATE_LABEL = { blocked: "Blocked", running: "Running", waiting: "Waiting", ready: "Ready to move on", done: "Live" };
const ROLES = { developer: "Developer", devops: "DevOps", owner: "Product owner" };
// What your roles allow. An administrator hands them out and may do it all.
const has = (...roles) => state.me.admin || roles.some((r) => state.me.roles.includes(r));
const can = {
  start: () => has("developer"), // start a change
  pipeline: () => has("devops"), // change the pipeline and where things run
  local: () => has("developer", "devops"), // choose which checks run before a pull request
  add: () => state.me.admin && !state.demo, // add a project
  remove: () => state.me.admin && !state.demo, // take a project out, archive it or delete it
};
// An approval is given by the person it names, or by anyone with the role it
// names. On a server nobody signs in to, anyone may.
const mayApprove = (c) => !state.me.login || (c.user ? c.user === state.user : has(c.role || "owner"));
// Secrets: whoever created the project decides who may see and change them,
// per environment; so does an administrator. Whoever may change may see.
const grantsMe = (grants) => (grants ?? []).some((g) => (g.user ? g.user === state.user : state.me.roles.includes(g.role)));
const mayGrantSecrets = (p) => !state.me.login || state.me.admin || p.creator === state.user;
// An administrator always may see and change secrets.
const maySecrets = (p, envId, edit) =>
  !state.me.login || state.me.admin || p.creator === state.user || grantsMe(p.secretAccess[envId]?.edit) || (!edit && grantsMe(p.secretAccess[envId]?.view));
// Who gives an approval, in words.
const approver = (r) => r.user || ROLES[r.role || "owner"];
// The make commands every project answers to.
const CONTRACT = [
  ["setup", "make setup", "Installs the pinned tools and the dependencies"],
  ["up", "make up", "Runs the project locally"],
  ["test-<name>", "make test-<name>", "Runs one test suite; there can be any number of them"],
  ["package", "make package", "Builds what gets deployed"],
];
// The topic a template repository carries on GitHub when it is made for Sprintless.
const TEMPLATE_TOPIC = "sprintless-template";
const TABS = { pipeline: "Pipeline", requirements: "Requirements" };
const STATUS_LABEL = { passed: "Passed", failed: "Failed", running: "Running", waiting: "Waiting" };

// h builds a DOM element: h("div", {class: "x", onclick: fn}, child, ...).
function h(tag, attrs, ...children) {
  const el = document.createElement(tag);
  for (const [key, value] of Object.entries(attrs || {})) {
    if (value == null || value === false) continue;
    if (key.startsWith("on")) el.addEventListener(key.slice(2), value);
    else el.setAttribute(key, value === true ? "" : value);
  }
  for (const child of children.flat(Infinity)) {
    if (child == null || child === false) continue;
    el.append(child);
  }
  return el;
}

// slug is a text as a name of small letters, digits and hyphens.
const slug = (text) =>
  text
    .toLowerCase()
    .replace(/[\s_]+/g, "-")
    .replace(/[^a-z0-9-]/g, "")
    .replace(/-{2,}/g, "-")
    .replace(/^-/, "");

// asSlug keeps a field to such a name while it is typed in: capitals become
// small, a space becomes a hyphen and what does not belong is left out. Use
// it on every field that takes nothing else.
function asSlug(input) {
  input.addEventListener("input", () => {
    // The caret stays after what was typed, also when the text gets shorter.
    const at = slug(input.value.slice(0, input.selectionStart)).length;
    input.value = slug(input.value);
    input.setSelectionRange(at, at);
  });
  return input;
}

// fill replaces what an element holds, skipping what is not there, as h does.
function fill(el, ...children) {
  el.replaceChildren(...children.flat(Infinity).filter((child) => child != null && child !== false));
}

// What a request for change is called everywhere: GitHub says pull request,
// and an administrator names it on the administration page.
const term = () => state.me.changeTerm || "change request";
// words says text that is written with pull request in it with the name
// the administrator has picked instead.
const words = (text) =>
  typeof text === "string" ? text.replace(/pull request/g, term()).replace(/Pull request/g, term()[0].toUpperCase() + term().slice(1)) : text;

// named puts the picked name into what Sprintless itself says in a project
// from the server: the steps it makes and the problems it tells of.
function named(data) {
  if (Array.isArray(data)) return data.forEach(named);
  if (!data || typeof data !== "object") return;
  for (const s of Array.isArray(data.steps) ? data.steps : []) {
    if (s.id === "do-open-pr" || s.id === "preview") Object.assign(s, { name: words(s.name), detail: words(s.detail) });
  }
  for (const i of Array.isArray(data.items) ? data.items : []) i.problem = words(i.problem);
}

// api asks the server one thing. When the answer takes more than a moment,
// the loader covers the page until it is here, saying what is waited for:
// wait is that text. Something asked in the background, which nobody
// clicked for, passes false and never shows it.
async function api(method, path, body, wait = method === "GET" ? "Fetching…" : "Working on it…") {
  let done;
  const slow = wait && setTimeout(() => (done = loading(wait)), 400);
  let res, data;
  try {
    res = await fetch(path, {
      method,
      headers: body ? { "Content-Type": "application/json" } : undefined,
      body: body ? JSON.stringify(body) : undefined,
    });
    data = await res.json().catch(() => ({}));
  } finally {
    clearTimeout(slow);
    done?.();
  }
  // Signed out since the page was opened, here or by the server.
  if (res.status === 401) showSignIn();
  if (!res.ok) throw new Error(words(data.error) || `The server answered ${res.status}`);
  named(data);
  return data;
}

let toastTimer;
// toast shows a line at the bottom of the screen for a few seconds. It is
// red, for something that went wrong, unless kind says otherwise: "good" is
// green, for something that went the way it was meant to, and "note" is
// neutral, for something that is only worth knowing.
function toast(message, kind = "bad") {
  const el = document.getElementById("toast");
  el.className = `toast ${kind}`;
  el.textContent = message;
  el.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (el.hidden = true), 4000);
}
const good = (message) => toast(message, "good");

// change sends one edit to the server and redraws with the project it returns.
async function change(method, path, body) {
  try {
    const updated = await api(method, `/api/projects/${state.projectId}${path}`, body);
    state.projects = state.projects.map((p) => (p.id === updated.id ? updated : p));
  } catch (err) {
    toast(err.message);
  }
  render();
}

const project = () => state.projects.find((p) => p.id === state.projectId);
// A developer can have several machines; machine() is the one they are at.
const myMachines = () => state.people.find((x) => x.name === state.user)?.machines ?? [];
// It is one the developer has chosen in the dev environment picker; until
// they have, there is none, and no change can be started.
const machine = () => (myMachines().includes(state.machines[state.user]) ? state.machines[state.user] : undefined);
// A machine is online while the sprintless tool on it keeps telling the server so.
const online = (m) => Boolean(state.people.find((x) => x.name === state.user)?.online?.includes(m));
// The environment the Sprintless server keeps for the developer, when they
// have one: a machine like the others, with a name that says what it is.
const serverMachine = () => state.people.find((x) => x.name === state.user)?.server || undefined;
const machineName = (m) => (m && m === serverMachine() ? "Sprintless server" : m);
const selectedItem = () => project().items.find((i) => i.id === state.itemId);

const gates = (p) => p.steps.filter((s) => s.kind === "gate");
// A runner that needs the developer can only be used by a step they are at.
// The checks done while developing happen only on the developer's machine.
const canRun = (step, runner) => (step.local ? Boolean(runner.developer) : step.developer || !runner.developer);
// Where a requirement in a gate can be met: an AI review only where an agent
// can run, an approval only on the Sprintless server.
const canPlace = (gate, runner, kind) =>
  canRun(gate, runner) && (kind !== "review" || runner.reviews) && (kind !== "approval" || runner.id === "sprintless");

function pill(kind, label) {
  return h("span", { class: `pill ${kind}` }, label);
}

// ---- Drag and drop ----

// isCheck says whether what is dragged is a check, which goes in a gate, and
// not a change or an action.
const isCheck = (drag) => ["suite", "review", "approval"].includes(drag.kind);

function startDrag(el, e, drag) {
  state.drag = drag;
  e.dataTransfer.effectAllowed = "move";
  e.dataTransfer.setData("text/plain", drag.id);
  // Let the browser take its drag image before the page changes.
  setTimeout(() => {
    if (state.drag !== drag) return; // already dropped
    el.classList.add("dragging");
    for (const zone of document.querySelectorAll("[data-drop]")) {
      if (zone.accepts(drag)) zone.classList.add("can-drop");
    }
  });
}

function endDrag(el) {
  state.drag = null;
  el.classList.remove("dragging");
  clearDropMarks();
}

function clearDropMarks() {
  document.querySelectorAll(".can-drop, .drop-active").forEach((el) => el.classList.remove("can-drop", "drop-active"));
}

// makeDropTarget lets things be dropped on zone. accepts says whether what is
// being dragged may land there; drop is called with it when it does.
function makeDropTarget(zone, accepts, drop) {
  zone.dataset.drop = "";
  zone.accepts = accepts;
  const allowed = () => state.drag && accepts(state.drag);
  zone.addEventListener("dragover", (e) => {
    if (!allowed()) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "move";
    zone.classList.add("drop-active");
  });
  zone.addEventListener("dragleave", (e) => {
    if (!zone.contains(e.relatedTarget)) zone.classList.remove("drop-active");
  });
  zone.addEventListener("drop", (e) => {
    if (!allowed()) return;
    e.preventDefault();
    const drag = state.drag;
    state.drag = null;
    clearDropMarks();
    drop(drag);
  });
}

// place puts what was dropped in a gate, on a runner there, or out of the
// pipeline with no gate. A suggested test is not the project's yet, so it is
// first added, which asks.
const place = (drag, gateId, runsOn) =>
  drag.suggested ? openAddTest(drag.suggested, gateId, runsOn) : change("POST", "/move", { requirementId: drag.id, gateId, runsOn });

// ---- Requirement cards ----

// runAgainButton is the play button on a test of local development: it runs
// the test again for the change the developer has checked out on the machine
// they are at. There is none without such a change.
function runAgainButton(req) {
  const p = project();
  const gate = p.steps.find((s) => s.kind === "gate" && s.local);
  if (req.kind !== "suite" || !gate?.requirements?.some((r) => r.id === req.id)) return null;
  const { working } = workingChange(p);
  if (!working) return null;
  const status = working.checks.find((c) => c.requirementId === req.id)?.status;
  const busy = status === "running" || status === "waiting";
  const on = machineName(machine());
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  const shape = document.createElementNS(svg.namespaceURI, "path");
  shape.setAttribute("d", "M8 5.5v13l11-6.5z");
  svg.append(shape);
  return h(
    "button",
    {
      class: "card-run",
      disabled: busy,
      title: busy
        ? status === "running"
          ? `Running for “${working.title}” on ${on}`
          : `Waiting for the sprintless tool on ${on} to run it for “${working.title}”`
        : `Run again for “${working.title}” on ${on}`,
      "aria-label": `Run ${req.name} again for ${working.title}`,
      onclick: async () => {
        // The change is shown, so how the run goes can be followed on the test.
        state.itemId = working.id;
        await change("POST", `/items/${working.id}/rerun`, { requirementId: req.id });
        if (!online(machine())) toast(`${req.name} runs for “${working.title}” when the sprintless tool on ${on} is started.`, "note");
      },
    },
    svg
  );
}

// card draws one requirement. where says what it is in: a "gate", the
// "local" checks or the "tray" of what is not in the pipeline. Developers
// may move things between the last two; gates are for those who own the pipeline.
function card(req, check, where = "gate") {
  const inTray = where === "tray";
  const movable = can.pipeline() || (where !== "gate" && can.local());
  const removable = inTray ? can.pipeline() : movable;
  const editable = req.kind === "approval" && can.pipeline();
  // Runs are kept of tests, and of the reviews Sprintless carries out itself.
  const kept = req.kind === "suite" || (req.kind === "review" && req.catalog);
  // A suite that a merged change added, and nobody has put in a gate yet.
  const addedBy = req.addedBy && project().items.find((i) => i.id === req.addedBy);
  const el = h(
    "div",
    {
      class: `card ${req.kind}${check ? ` st-${check.status}` : ""}`,
      draggable: movable ? "true" : null,
      "data-req": req.id,
      // A test opens on how it went the latest times it ran, an approval on
      // who gives it.
      title: kept ? "See the latest runs" : editable ? "Change who approves" : null,
      onclick: kept ? (e) => e.target.closest("button") || openRuns(req) : editable ? (e) => e.target.closest("button") || openForm("approval", req) : null,
      ondragstart: (e) => startDrag(el, e, { id: req.id, kind: req.kind }),
      ondragend: () => endDrag(el),
    },
    h(
      "div",
      { class: "card-top" },
      h("span", { class: "card-kind", title: KIND_TITLE[req.kind] }, kindIcon(req.kind)),
      h("span", { class: "card-name" }, req.name),
      addedBy && h("span", { class: "new-mark", title: `Added by the change “${addedBy.title}”, and in no gate yet` }, "New"),
      runAgainButton(req),
      removable &&
        h(
        "button",
        {
          class: "card-remove",
          title: inTray ? "Delete" : "Take out of the gate",
          "aria-label": `${inTray ? "Delete" : "Take out"} ${req.name}`,
          onclick: () =>
            inTray ? change("DELETE", `/requirements/${req.id}`) : change("POST", "/move", { requirementId: req.id, gateId: "" }),
        },
        "×"
      )
    )
  );
  if (req.kind === "suite") {
    // A test Sprintless comes with needs no target in the Makefile.
    const how = req.catalog ? h("span", { title: `Comes with Sprintless. A test-${req.name} target in the Makefile takes its place.` }, req.detail) : `make test-${req.name}`;
    el.append(h("div", { class: "card-detail" }, how, req.duration ? ` · ${req.duration}` : ""));
  } else if (req.kind === "approval") {
    el.append(h("div", { class: "card-detail", title: req.user ? `Only ${req.user} can give it` : `Anyone with the role ${approver(req)} can give it` }, `Approves: ${approver(req)}`));
  } else if (req.detail) {
    el.append(h("div", { class: "card-detail" }, req.detail));
  }
  if (check) {
    el.append(
      h(
        "div",
        { class: "card-status" },
        check.later
          ? pill("waiting", "After the tests")
          : check.status === "running"
            ? h("span", { class: "pill running turning" }, spinner(), "Running")
            : check.status === "waiting" && req.kind !== "approval"
              ? h("span", { class: "pill waiting queued", title: "It runs when what is in front of it is done" }, "Next in line")
              : pill(check.status, STATUS_LABEL[check.status]),
        // What an AI review found, in the line it gives.
        req.kind === "review" && check.summary && h("span", { class: "card-summary", title: check.summary }, check.summary),
        // A test the dev environment could not run says what it is missing.
        req.kind === "suite" && check.status === "failed" && /dev environment/.test(check.summary ?? "") && h("span", { class: "card-summary", title: check.summary }, check.summary),
        req.kind === "approval" &&
          check.status === "waiting" &&
          !check.later &&
          mayApprove(check) && [
            // What is approved can be looked at first, where it runs.
            shownItem() && previewButton(project(), shownItem(), check, "card-preview"),
            h(
              "button",
              { class: "approve", onclick: () => change("POST", `/items/${state.itemId}/approvals`, { requirementId: req.id }) },
              "Approve"
            ),
          ]
      )
    );
  }
  return el;
}

// ---- Pipeline ----
//
// Two bands. On top, where the software lives: the environments. Below, who
// does the work: one row per runner, with gates and actions as columns. A
// test or an action sits on the runner that carries it out. Arrows cross the
// divide: down from Local with the pull request, up from each deploy.

const ENV_ROW = 1;
const DIVIDE_ROW = 2;
const HEAD_ROW = 3; // gate names, approvals and reviews
const FIRST_RUNNER_ROW = 4;

const at = (column, row) => `grid-column: ${column}; grid-row: ${row}`;

// before walks back from a step and returns the first step that test accepts,
// stopping early when stop says so.
function before(p, step, test, stop = () => false) {
  for (let i = p.steps.indexOf(step) - 1; i >= 0; i--) {
    if (test(p.steps[i])) return p.steps[i];
    if (stop(p.steps[i])) return null;
  }
  return null;
}

// flowState says what the gate in front of an action is doing to its arrow.
function flowState(p, action) {
  const gate = before(p, action, (s) => s.kind === "gate");
  const states = p.items.filter((i) => gate && i.gateId === gate.id).map((i) => i.state);
  if (states.includes("blocked")) return "blocked";
  if (states.includes("ready")) return "ready";
  return "idle";
}

const FLOW_TITLE = { blocked: "The gate before this is stopping something", ready: "Something is ready to go through", idle: "" };

// secretsButton opens the secrets of an environment, for those who may see
// them or decide who may.
function secretsButton(step) {
  const p = project();
  if (!maySecrets(p, step.id, false) && !mayGrantSecrets(p)) return null;
  return h(
    "button",
    { class: "env-secrets", title: `The secrets ${step.name} runs with, such as API keys`, onclick: () => openSecrets(step) },
    p.secretVersions[step.id] ? "Secrets" : "+ Secrets"
  );
}

// deployEl says how the latest release to an environment is going: on its
// way, with what the host is doing, out, or failed.
function deployEl(step) {
  const d = step.deploy;
  if (!d) return null;
  const commit = d.commit.slice(0, 7);
  const more = d.url && h("a", { class: "env-deploy-link", href: d.url, target: "_blank", rel: "noopener", title: "See the deploy on Netlify" }, "↗");
  if (d.state === "deploying")
    return h(
      "span",
      { class: "env-deploy deploying", role: "status", title: `The branch ${step.branch} was moved to ${commit} ${ago(d.since)}. Netlify builds it and puts it out.` },
      spinner(),
      `Releasing ${commit} · ${DEPLOY_DOING[d.doing] || d.doing || "waiting for Netlify"}`,
      more
    );
  if (d.state === "failed") return h("span", { class: "env-deploy failed", title: d.problem }, `✗ ${commit} was not released: ${d.problem}`, more);
  if (d.state === "done") return h("span", { class: "env-deploy done", title: `It was out ${new Date(d.done).toLocaleString()}` }, `✓ ${commit} is out · ${ago(d.done)}`, more);
  return h(
    "span",
    { class: "env-deploy sent", title: `Sprintless moved the branch ${step.branch}. Whatever deploys from the branch takes it from there, and does not tell Sprintless when it is out.` },
    `${commit} sent to the branch · ${ago(d.since)}`
  );
}
// What Netlify calls the steps of a deploy, in plain words.
const DEPLOY_DOING = { new: "Netlify has it", enqueued: "in line at Netlify", building: "Netlify is building it", uploading: "Netlify is uploading it", processing: "Netlify is putting it out", prepared: "Netlify is putting it out" };

// toldDeploys says, once, when a release that was on its way is out or has
// failed, so nobody has to watch for it.
function toldDeploys(before, after) {
  for (const p of after) {
    const was = before.find((x) => x.id === p.id);
    for (const step of p.steps) {
      const old = was?.steps.find((s) => s.id === step.id)?.deploy;
      const d = step.deploy;
      if (!d || !old || old.state !== "deploying" || old.commit !== d.commit) continue;
      if (d.state === "done") good(`${d.commit.slice(0, 7)} is out on ${step.name} in ${p.name}.`);
      if (d.state === "failed") toast(`The release of ${d.commit.slice(0, 7)} to ${step.name} in ${p.name} failed: ${d.problem}`);
    }
  }
}

// releasesButton opens the release log of an environment that changes are
// released to: what went out there, when, whose it was and who approved it.
function releasesButton(step) {
  if (step.id === "preview" || !project().steps.some((s) => s.kind === "action" && s.to === step.id)) return null;
  return h("button", { class: "env-secrets", title: `What has gone out to ${step.name}, when and by whom`, onclick: () => openReleases(step) }, "Release log");
}

// openReleases shows what has gone out to an environment, the latest first.
async function openReleases(step) {
  const dialog = document.getElementById("dialog");
  let releases;
  try {
    releases = await api("GET", `/api/projects/${state.projectId}/environments/${encodeURIComponent(step.id)}/releases`);
  } catch (err) {
    return toast(err.message);
  }
  const deploy = (r) => r.url && [" · ", h("a", { href: r.url, target: "_blank", rel: "noopener" }, "the deploy on Netlify ↗")];
  // A requirement is an issue on GitHub, and leads there.
  const requirement = (text) => {
    const number = /^#(\d+) /.exec(text);
    return h("li", {}, number && !state.demo ? [h("a", { href: `https://github.com/${project().repo}/issues/${number[1]}`, target: "_blank", rel: "noopener" }, `#${number[1]}`), text.slice(number[1].length + 2)] : text);
  };
  const list = (lines) => (lines.length ? h("ul", { class: "release-list" }, lines) : null);
  const row = (r) =>
    h(
      "div",
      { class: "release-row" },
      h(
        "div",
        { class: "release-top" },
        h("span", { class: "release-title" }, r.title),
        r.already && h("span", { class: "pill waiting", title: "A change merged after it went out first, and took this one along. This is when it was let through itself." }, "Was out already"),
        r.state === "deploying" && h("span", { class: "pill running turning" }, spinner(), "On its way"),
        r.state === "failed" && h("span", { class: "pill failed", title: r.problem }, "Failed"),
        h("span", { class: "run-when", title: ago(r.at) }, new Date(r.at).toLocaleString())
      ),
      r.about && h("p", { class: "release-about" }, r.about),
      h(
        "dl",
        { class: "run-facts" },
        [
          [r.commit ? "Commit" : "Branch", h("span", { class: "release-ref", title: r.commit ? `The commit ${r.commit}` : null }, r.ref)],
          ["By", r.by],
          ["Requirements", list(r.covers.map(requirement))],
          ["Approved by", list(r.approved.map((a) => h("li", {}, a.by || "someone", h("span", { class: "muted" }, ` · ${[a.name, a.gate && a.gate.toLowerCase()].filter(Boolean).join(", ")}`))))],
          ["Out", r.state === "done" && r.out ? [new Date(r.out).toLocaleString(), deploy(r)] : null],
          ["Failed", r.state === "failed" ? [r.problem, deploy(r)] : null],
          ["Went out with it", list(r.with.map((w) => h("li", {}, w.title, h("span", { class: "muted" }, [w.ref, w.by && `by ${w.by}`].filter(Boolean).map((part) => ` · ${part}`).join("")))))],
        ]
          .filter(([, value]) => value)
          .map(([name, value]) => [h("dt", {}, name), h("dd", {}, value)])
      )
    );
  fill(
    dialog,
    h(
      "div",
      { class: "runs releases" },
      h("h2", {}, `Release log of ${step.name}`, h("span", { class: "step" }, releases.length ? `${releases.length === 1 ? "1 release" : `${releases.length} releases`}` : null)),
      releases.length
        ? h("div", { class: "run-list" }, releases.map(row))
        : h("p", { class: "form-note" }, `Nothing has gone out to ${step.name} since Sprintless began to write it down. The next change that is released here is the first in the log.`),
      h("div", { class: "form-buttons" }, h("button", { type: "button", onclick: () => dialog.close() }, "Close"))
    )
  );
  if (!dialog.open) dialog.showModal();
}

// link makes an address something to click. One without a scheme is on the
// web, unless it is this machine.
const link = (url) => (url.includes("://") ? url : `${/^(localhost|127\.|\[::1\])/.test(url) ? "http" : "https"}://${url}`);

// environmentEl draws an environment. One that holds drafts is yellow: they
// stay in it, to be looked at, until they are marked ready.
function environmentEl(step, column, drafts = []) {
  // Only an environment that was added here can be taken out again.
  const edit = step.branch &&
    can.pipeline() && [
      h("button", { class: "card-remove card-edit", title: "Change its name and settings", "aria-label": `Change ${step.name}`, onclick: () => openEnvironmentForm(step) }, "✎"),
      h("button", { class: "card-remove", title: "Take out of the pipeline", "aria-label": `Take ${step.name} out of the pipeline`, onclick: () => openRemoveEnvironment(step) }, "×"),
    ];
  return h(
    "div",
    // A note means there are several of it, so it is drawn as a stack.
    { class: `env${step.detail ? " many" : ""}${drafts.length ? " shows" : ""}`, style: at(column, ENV_ROW) },
    h("span", { class: "env-top" }, h("span", { class: "env-name" }, step.name), edit),
    step.detail && h("span", { class: "env-url" }, step.detail),
    step.access && h("span", { class: `env-access ${step.access}`, title: ACCESS.find((x) => x.id === step.access)?.text }, step.access === "offline" ? "Offline" : "Private"),
    h("span", { class: "env-buttons" }, secretsButton(step), releasesButton(step)),
    deployEl(step),
    step.version && h("span", { class: "env-version", title: step.branch ? `The commit the branch ${step.branch} is at` : null }, step.version),
    !drafts.length &&
      (step.branch || step.url) &&
      h(
        "span",
        { class: "env-url", title: step.subsite ? `A subsite of ${step.subsite.hostName} on Netlify, deployed from the branch ${step.branch}` : step.site ? `The site ${step.site.name} on Netlify, deployed from the branch ${step.branch}` : step.branch ? `Deployed from the branch ${step.branch}` : null },
        [step.branch && `Branch ${step.branch}`, step.url].filter(Boolean).join(" · ")
      ),
    drafts.map((i) =>
      h(
        "div",
        { class: "env-draft" },
        itemEl(i),
        previewLink(project(), i) ||
          (step.url
            ? h("a", { class: "env-link", href: link(step.url), target: "_blank", rel: "noopener", title: `Open the preview of ${i.title}` }, `${step.url} ↗`)
            : h("span", { class: "env-url" }, state.shown?.problem || "It has no address to open yet.")),
        mayReady(i) && readyButton(i)
      )
    )
  );
}

// A draft is marked ready by the developer whose change it is, or by an
// administrator.
const mayReady = (i) => i.draft && (i.owner === state.user ? can.start() : state.me.admin);
const readyButton = (i, then) =>
  h(
    "button",
    {
      type: "button",
      class: "switch ready",
      title: words("Make it a pull request on GitHub, and let it be merged"),
      onclick: async () => {
        await change("POST", `/items/${i.id}/ready`);
        then?.();
      },
    },
    "Mark ready"
  );

// errorIcon is a warning triangle with an exclamation mark, drawn as lines.
function errorIcon() {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("class", "err-icon");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  for (const d of ["M10.3 3.9 2.4 17.6A2 2 0 0 0 4.1 20.6h15.8a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z", "M12 9v4.5", "M12 17h.01"]) {
    const path = document.createElementNS(ns, "path");
    path.setAttribute("d", d);
    svg.append(path);
  }
  return svg;
}

// openDevServerError shows why the local server could not be started or
// stopped by itself, with the end of what make up printed.
function openDevServerError(p, m, d) {
  const dialog = document.getElementById("dialog");
  const el = h(
    "div",
    { class: "runs" },
    h("h2", {}, h("span", { class: "dev-server-err static" }, errorIcon(), "ERR"), `The local server of ${p.name} did not start`),
    // What is wrong and what to do about it comes first, in plain words.
    h("p", { class: "run-trouble" }, d.problem),
    h(
      "dl",
      { class: "run-facts" },
      [
        ["Dev environment", machineName(m)],
        ["Command", "make up, in the project's folder"],
      ].map(([name, value]) => [h("dt", {}, name), h("dd", {}, value)])
    ),
    h("div", { class: "form-label" }, "What make up printed"),
    d.log ? h("pre", { class: "run-log", tabindex: "0" }, d.log) : h("p", { class: "form-note" }, "It printed nothing."),
    h(
      "div",
      { class: "form-buttons" },
      h(
        "button",
        {
          type: "button",
          onclick: async () => {
            dialog.close();
            await change("PUT", `/dev-servers/${encodeURIComponent(m)}`, { run: true, person: state.user });
          },
        },
        "Try again"
      ),
      // The tool on the machine found the program that is in the way, and can stop it.
      d.port &&
        h(
          "button",
          {
            type: "button",
            class: "primary",
            title: `The sprintless tool on ${machineName(m)} stops ${d.holder || "the program"} that is on port ${d.port}, and runs make up again`,
            onclick: async () => {
              dialog.close();
              await change("POST", `/dev-servers/${encodeURIComponent(m)}/free`, { person: state.user });
            },
          },
          `Stop ${d.holder || "the other program"} on port ${d.port} and try again`
        ),
      h("button", { type: "button", class: d.port ? null : "primary", onclick: () => dialog.close() }, "Close")
    )
  );
  dialog.classList.add("wide");
  dialog.replaceChildren(el);
  dialog.showModal();
  // The end of the output is where the error is.
  const log = el.querySelector(".run-log");
  if (log) log.scrollTop = log.scrollHeight;
}

// previewOf is where a change that is submitted runs on the Sprintless
// server, for whoever is to look at it before it is merged, and how it is
// there. Nothing for a change that has no preview.
const previewOf = (p, i) => state.shown?.previews?.[p.id]?.[i.id] ?? null;
const PREVIEW_NOTE = {
  starting: "starting",
  asleep: "asleep, and wakes when you open it",
  failed: "could not be started",
};

// shownItem is the change the pipeline is drawn for: the one picked.
const shownItem = () => project()?.items.find((i) => i.id === state.itemId);

// previewLink opens a change where it runs. It says so when the website is
// not there yet; the page behind the link says more, and waits for it.
function previewLink(p, i, cls = "env-link") {
  const at = previewOf(p, i);
  if (!at) return null;
  const note = PREVIEW_NOTE[at.state];
  return h(
    "a",
    {
      class: `${cls} preview-link ${at.state}`,
      href: at.url,
      target: "_blank",
      rel: "noopener",
      title: [`“${i.title}” running on the Sprintless server`, at.commit && `on the commit ${at.commit.slice(0, 7)}`, at.problem || at.doing].filter(Boolean).join(" · "),
      onclick: (e) => e.stopPropagation(),
    },
    "See it running ↗",
    note && h("span", { class: "preview-note" }, ` · ${note}`)
  );
}

// previewButton opens a change for whoever is to approve it, beside the
// button that approves it: at the address the approval names, or else where
// Sprintless runs the change in a container of its own. There the page says
// that it is being spun up until the website answers.
function previewButton(p, i, check, cls = "") {
  const own = check?.previewUrl;
  const at = own ? null : previewOf(p, i);
  if (!own && !at) return null;
  const note = at && PREVIEW_NOTE[at.state];
  return h(
    "a",
    {
      class: `preview-button ${cls} ${at?.state ?? ""}`,
      href: own ? link(own) : at.url,
      target: "_blank",
      rel: "noopener",
      title: own
        ? `Look at “${i.title}” at ${own}, the address this approval names`
        : [`Look at “${i.title}” running on the Sprintless server`, at.commit && `on the commit ${at.commit.slice(0, 7)}`, at.problem || at.doing, note && `It is ${note}`].filter(Boolean).join(" · "),
      onclick: (e) => e.stopPropagation(),
    },
    h("span", { class: "preview-button-mark", "aria-hidden": "true" }, "▶"),
    "Preview"
  );
}

// throughSprintless is the address a project's local server on a machine is
// shown at through the Sprintless server, for any browser: the one the Coder
// previews. It is asked for once, and the page is drawn again when it is
// here. Nothing is returned while it is not known, or when the server has
// no domain to show local servers under.
function throughSprintless(p, m) {
  const key = `${p.id}\n${m}`;
  const known = (state.previews ??= {})[key];
  if (known) return known.url;
  state.previews[key] = {};
  api("GET", `/api/projects/${encodeURIComponent(p.id)}/coder/${encodeURIComponent(m)}/preview`, undefined, false)
    .then((got) => {
      state.previews[key] = got;
      if (got.url && state.projectId === p.id) render();
    })
    .catch(() => {});
  return undefined;
}

// devServerEl shows whether the project's local server, make up, runs on
// the machine the developer is at, with a button to start or stop it. Its
// address is only shown while it runs.
function devServerEl(p, env) {
  const m = machine();
  const d = (m && p.devServers?.[m]) || {};
  const starting = d.wanted && !d.running;
  const stopping = !d.wanted && d.running;
  const offline = m && !online(m);
  const [lampClass, status] = !m
    ? ["", "No machine chosen"]
    : offline
      ? ["", `${m} is not connected`]
      : starting
        ? ["busy", "Starting…"]
        : stopping
          ? ["busy", "Stopping…"]
          : d.running
            ? ["on", "Running"]
            : ["", "Not running"];
  // Starting it went wrong: a red ERR that opens what make up printed.
  const failed = m && !offline && !d.wanted && !d.running && d.problem;
  const shared = m && d.running ? throughSprintless(p, m) : undefined;
  const toggle = h(
    "button",
    {
      type: "button",
      class: `switch dev-server-toggle${d.wanted ? " stop" : ""}`,
      disabled: !m || offline || (!d.wanted && d.running),
      title: !m ? "Choose your machine first" : offline ? `Start the sprintless tool on ${m} first` : d.wanted ? `Stop make up on ${m}` : `Run make up for ${p.name} on ${m}`,
      onclick: () => change("PUT", `/dev-servers/${encodeURIComponent(m)}`, { run: !d.wanted, person: state.user }),
    },
    d.wanted ? "■ Stop" : "▶ Start"
  );
  return [
    h(
      "span",
      { class: "dev-env-prop" },
      h("span", { class: "dev-env-prop-name" }, "Server"),
      failed
        ? h(
            "span",
            { class: "dev-server-state" },
            h(
              "button",
              { type: "button", class: "dev-server-err", title: `${d.problem}. Click to see what make up printed.`, onclick: () => openDevServerError(p, m, d) },
              errorIcon(),
              "ERR"
            )
          )
        : h("span", { class: "dev-server-state" }, h("span", { class: `lamp ${lampClass}` }), status),
      toggle
    ),
    h(
      "span",
      { class: "dev-env-prop" },
      h("span", { class: "dev-env-prop-name" }, "Address"),
      d.running && env.url
        ? h(
            "span",
            { class: "dev-env-links" },
            h("a", { class: "env-link", href: link(env.url), target: "_blank", rel: "noopener", title: `Open ${env.url} on ${machineName(m)} itself` }, `${env.url} ↗`),
            shared &&
              h(
                "a",
                { class: "env-link", href: shared, target: "_blank", rel: "noopener", title: `${shared}\nThe same local server through Sprintless: it opens in any browser, on a phone or for a colleague, while the server runs` },
                "Through Sprintless ↗"
              )
          )
        : h("span", { class: "dev-env-hint" }, env.url ? "Start the local server to see its address" : "The environment has no address")
    ),
  ];
}

// workingChange is the change the developer has checked out on the machine
// they are at, and the local checks it has not passed yet.
function workingChange(p) {
  const gate = p.steps.find((s) => s.kind === "gate" && s.local);
  const working = gate && can.start() ? p.items.find((i) => i.gateId === gate.id && i.owner === state.user && i.id === p.checkouts[machine()]) : null;
  return { working, missing: working ? working.checks.filter((c) => c.status !== "passed").map((c) => c.name) : [] };
}

// ---- Submitting when the tests have passed ----
//
// A change can be submitted while its tests of local development still run:
// it is remembered here, in this browser, and submitted as soon as they have
// all passed. A test that fails takes it off again.
state.submits = load("sprintless.submits", {});
const submitKey = (id, projectId = state.projectId) => `${projectId}\n${id}`;
const queuedSubmit = (id) => state.submits[submitKey(id)];

// stillTesting says which of a change's checks are yet to pass and which have
// failed.
const stillTesting = (item) => ({
  pending: item.checks.filter((c) => c.status === "running" || c.status === "waiting").map((c) => c.name),
  failed: item.checks.filter((c) => c.status === "failed").map((c) => c.name),
});

// With a commit, it waits for the tests of that commit: the one that was
// made of what the developer had not committed. With pushed, it waits until
// the branch on GitHub has what the machine has.
function queueSubmit(item, draft, commit, pushed) {
  state.submits[submitKey(item.id)] = { draft, commit, pushed };
  save("sprintless.submits", state.submits);
  render();
}

function cancelSubmit(id, projectId = state.projectId) {
  delete state.submits[submitKey(id, projectId)];
  save("sprintless.submits", state.submits);
  render();
}

// submitQueued submits what was waiting for its tests, now that they are
// done. It is called whenever the server has told something new.
let submitting = false;
async function submitQueued() {
  if (submitting) return;
  submitting = true;
  try {
    for (const [key, { draft, commit, pushed }] of Object.entries(state.submits)) {
      const [projectId, id] = key.split("\n");
      const p = state.projects.find((x) => x.id === projectId);
      if (!p) continue; // not a project that is shown here now
      const item = p.items.find((i) => i.id === id);
      // Deleted, or submitted from somewhere else.
      if (!item || item.kind !== "branch") {
        cancelSubmit(id, projectId);
        continue;
      }
      const { pending, failed } = stillTesting(item);
      if (failed.length) {
        cancelSubmit(id, projectId);
        toast(words(`“${item.title}” was not submitted: ${failed.join(", ")} failed.`));
        continue;
      }
      if (pending.length) continue;
      // What was committed for it is yet to be pushed, or its tests have
      // only passed on the commit before.
      if ((commit || pushed) && item.unsynced) continue;
      if (commit && item.checks.some((c) => c.kind === "suite" && c.commit !== commit)) continue;
      delete state.submits[key];
      save("sprintless.submits", state.submits);
      try {
        const updated = await api("POST", `/api/projects/${projectId}/items/${id}/pull-request`, { draft }, false);
        state.projects = state.projects.map((x) => (x.id === updated.id ? updated : x));
        good(words(commit ? `Your work is committed, the tests passed, and “${item.title}” is submitted.` : `The tests passed, and “${item.title}” is submitted.`));
      } catch (err) {
        toast(words(`“${item.title}” was not submitted: ${err.message}`));
      }
      render();
    }
  } finally {
    submitting = false;
  }
}

// spinner turns while something runs.
const spinner = () => h("span", { class: "spinner", "aria-hidden": "true" });

// envAfter is the environment a change is put in right behind a gate, before
// the next one.
function envAfter(p, gate) {
  for (const s of p.steps.slice(p.steps.indexOf(gate) + 1)) {
    if (s.kind === "gate") return null;
    if (s.kind === "action" && s.to) return p.steps.find((e) => e.kind === "environment" && e.id === s.to) ?? null;
  }
  return null;
}

// placeOf says where a change is drawn. It moves along the gate it waits at,
// from check to check: it is at the first one, from the top, it has not
// passed. A draft that has passed them all stays in the environment behind
// the gate. Anything else is at the head of its gate.
function placeOf(p, item) {
  const gate = p.steps.find((s) => s.kind === "gate" && s.id === item.gateId);
  if (!gate || gate.local) return { gate };
  const status = Object.fromEntries(item.checks.map((c) => [c.requirementId, c]));
  const order = p.runners.flatMap((runner) => (gate.requirements || []).filter((r) => r.runsOn === runner.id));
  const at = order.find((r) => status[r.id] && status[r.id].status !== "passed");
  if (at) return { gate, check: status[at.id] };
  const env = item.draft ? envAfter(p, gate) : null;
  return { gate, env };
}

// actionEls returns an action on its runner's row, a cell on every runner it
// could move to, and its arrow across the divide.
function actionEls(action, column, p) {
  const row = p.runners.findIndex((r) => r.id === action.runsOn) + FIRST_RUNNER_ROW;
  // The action that takes a change off the developer's machine is theirs to
  // carry out: it is the button that opens the pull request.
  const opens = action.developer && action.from && can.start();
  const { working, missing } = opens ? workingChange(p) : { missing: [] };
  const blocked = !working || missing.length > 0;
  const box = opens
    ? h(
        "div",
        {
          class: `action press${blocked ? " blocked" : ""}`,
          style: at(column, row),
          title: !machine() ? "Choose the machine you are at under Dev environment first" : !working ? `No change is checked out on ${machine()}` : queuedSubmit(working.id) ? words(`${working.title} is submitted when these have passed: ${missing.join(", ")}`) : missing.length ? (stillTesting(working).failed.length ? `Failed: ${stillTesting(working).failed.join(", ")}` : words(`Still running: ${missing.join(", ")}. Drag ${working.title} here and it is submitted when they have passed`)) : words(`Drag ${working.title} here to submit it as a pull request`),
        },
        h("span", { class: "step-label" }, "Action"),
        h("span", { class: "action-name" }, action.name),
        h("span", { class: "action-detail" }, !machine() ? "Choose your machine" : !working ? "Nothing checked out" : queuedSubmit(working.id) ? "Submits when the tests pass" : !missing.length ? "Drag your change here" : stillTesting(working).failed.length ? "Checks not passed" : "Tests running: drag your change here")
      )
    : h(
        "div",
        {
          class: `action${action.fixed || !can.pipeline() ? " fixed" : ""}`,
          style: at(column, row),
          draggable: action.fixed || !can.pipeline() ? null : "true",
          title: action.fixed || !can.pipeline() ? null : "Drag to another runner",
          ondragstart: (e) => startDrag(box, e, { id: action.id, kind: "action" }),
          ondragend: () => endDrag(box),
        },
        h("div", { class: "step-label" }, "Action"),
        h("span", { class: "action-name" }, action.name),
        action.detail && h("span", { class: "action-detail" }, action.detail)
      );

  const cells = p.runners.map((runner, i) => {
    const usable = !action.fixed && canRun(action, runner);
    const cell = h("div", {
      class: `acell${canRun(action, runner) ? "" : " off"}`,
      style: at(column, i + FIRST_RUNNER_ROW),
      "data-action": action.id,
      "data-runner": runner.id,
    });
    if (usable) {
      makeDropTarget(
        cell,
        (drag) => drag.kind === "action" && drag.id === action.id,
        () => change("POST", `/actions/${action.id}`, { runsOn: runner.id })
      );
    }
    return cell;
  });

  // The change being worked on is submitted by dropping it on the action.
  if (opens) {
    makeDropTarget(
      box,
      (drag) => drag.kind === "change" && drag.id === working?.id,
      () => {
        // What failed has to be put right first. What still runs is waited for.
        const { failed } = stillTesting(working);
        if (failed.length) return toast(`Failed: ${failed.join(", ")}`);
        openPullRequestForm(working);
      }
    );
  }
  const parts = [box, ...cells];
  if (action.to) {
    const flow = flowState(p, action);
    parts.push(
      h("div", {
        class: `flow up ${flow}`,
        style: `grid-column: ${column}; grid-row: ${DIVIDE_ROW} / ${row}`,
        title: FLOW_TITLE[flow],
      })
    );
  }
  return parts;
}

// itemEl draws a change where it is waiting: its name, then what it is right
// now (branch, pull request or version), who owns it and what it covers.
const AT_CHECK = { failed: ["problem", "Failed here: click to see why, or drag it back to Working on"], running: ["running", "Running now"], waiting: ["waiting", "Waiting"] };
// dragOf says what dragging a change does, if anything: the one being worked
// on is submitted on the action, another of yours is worked on in its place
// when it is dropped on Working on, and one that is submitted and not merged is
// put back in development, by whoever owns it or an administrator.
function dragOf(i) {
  if (i.kind === "branch" && i.id === workingChange(project()).working?.id) return { kind: "change", id: i.id };
  if (i.kind === "branch" && i.owner === state.user && can.start() && machine()) return { kind: "local", id: i.id };
  if (i.kind === "pr" && (i.owner === state.user ? can.start() : state.me.admin)) return { kind: "submitted", id: i.id };
  return null;
}

// A test that failed can be run again on the same commit by a developer,
// wherever it runs.
const mayRerun = (check) => check?.kind === "suite" && check.status === "failed" && can.start();

function rerunButton(item, check, then) {
  return h(
    "button",
    {
      type: "button",
      class: "approve rerun",
      title: words(`Run ${check.name} again for “${item.title}”, on the same commit`),
      onclick: async () => {
        await change("POST", `/items/${item.id}/rerun`, { requirementId: check.requirementId });
        then?.();
      },
    },
    "▶ Run again"
  );
}

function itemEl(i, check) {
  const drag = dragOf(i);
  return h(
    "button",
    {
      class: "gate-item",
      draggable: drag ? "true" : null,
      ondragstart: drag && ((e) => startDrag(e.currentTarget, e, drag)),
      ondragend: drag && ((e) => endDrag(e.currentTarget)),
      "data-item": i.id,
      "aria-pressed": String(i.id === state.itemId),
      title: `${STATE_LABEL[i.state]}${i.about ? `\n${i.about}` : ""}${i.features.length ? `\n${i.features.map((f) => `${f.ref} ${f.title}`).join("\n")}` : ""}`,
      onclick: () => openChange(i.id),
    },
    check?.status === "failed" || (!check && i.state === "blocked")
      ? h("span", { class: "cross", "aria-label": "Failed" }, "✕")
      : h("span", { class: `dot ${check ? check.status : i.state}` }),
    h(
      "span",
      { class: "gate-item-text" },
      h("span", { class: "gate-item-title" }, i.title),
      h(
        "span",
        { class: "gate-item-meta" },
        h("span", { class: "gate-item-ref" }, i.ref),
        i.draft && h("span", { class: "draft-mark", title: words("A draft only exists in Sprintless. It is tested and gets a preview, and becomes a pull request on GitHub when it is marked ready") }, "Draft"),
        i.owner && ` · ${i.owner}`,
        i.features.length > 0 && ` · ${i.features.map((f) => f.ref).join(" ")}`
      ),
      check && AT_CHECK[check.status] && h("span", { class: `sync ${AT_CHECK[check.status][0]}` }, check.kind === "approval" && check.status === "waiting" ? "Waiting for approval" : AT_CHECK[check.status][1]),
      i.problem && h("span", { class: "sync problem", title: i.problem }, i.problem),
      // Tests this change adds to the Makefile. They exist only on its branch until it is merged.
      i.kind !== "release" &&
        project()
          .unassigned.filter((r) => r.addedBy === i.id)
          .map((r) =>
            h(
              "span",
              { class: "adds", title: `make test-${r.name} is new in this change. It can be put in a gate once the change is merged.` },
              `Adds test-${r.name}`
            )
          ),
      // A local change is clean when the machine has nothing the branch on GitHub lacks.
      i.kind === "branch" &&
        (i.unsynced
          ? h("span", { class: "sync dirty", title: "The machine has work the branch on GitHub does not" }, `Not clean · ${i.unsynced}`)
          : h("span", { class: "sync clean", title: "The machine matches the branch on GitHub" }, "Clean"))
    )
  );
}

// lamp is lit while the machine's sprintless tool answers.
const lamp = (m) =>
  h("span", {
    class: `lamp${online(m) ? " on" : ""}`,
    role: "img",
    "aria-label": online(m) ? "Online" : "Offline",
    title: online(m) ? `${m} is online` : `${m} is offline: sprintless is not running on it`,
  });

// localChange draws one of your changes in development, with an ✕ in its
// corner to delete it. Somebody else's change shows whose it is, and only
// its owner deletes it.
function localChange(i) {
  const mine = i.owner === state.user;
  return h(
    "div",
    { class: "local-change" },
    itemEl(i),
    mine
      ? h("button", { type: "button", class: "delete-x", title: `Delete ${i.title} and its branch`, "aria-label": `Delete ${i.title}`, onclick: () => openDeleteChange(i) }, "✕")
      : h("span", { class: "shared-with", title: `${i.owner}'s change. You work on its branch too.` }, i.owner)
  );
}

// How many of your changes are shown besides the one you are working on.
const SHOWN_CHANGES = 2;

// remember puts a change first among the ones you picked to work on.
function remember(p, id) {
  if (!id) return;
  state.recent[p.id] = [id, ...(state.recent[p.id] || []).filter((x) => x !== id)].slice(0, 30);
  save("sprintless.recent", state.recent);
}

// yourChanges is every change in local development that is yours to work
// on: the ones you picked, the latest first, then the rest of your own.
function yourChanges(p, changes) {
  const byId = new Map(changes.map((i) => [i.id, i]));
  const picked = (state.recent[p.id] || []).map((id) => byId.get(id)).filter(Boolean);
  return [...picked, ...changes.filter((i) => i.owner === state.user && !picked.includes(i))];
}

// workOn checks a change out on the machine you are at. The one that was
// there stays first among your other changes, so the oldest drops out of
// sight.
async function workOn(p, id, working) {
  if (working) remember(p, working.id);
  remember(p, id);
  await change("POST", "/checkouts", { machine: machine(), itemId: id });
}

// openPickChange lists every change in local development, yours and
// everybody else's, to pick one to work on. Several people can work on the
// same branch.
function openPickChange(p, changes, working) {
  const dialog = document.getElementById("dialog");
  const search = h("input", { type: "search", class: "change-search", placeholder: "Search changes", "aria-label": "Search changes", oninput: () => draw() });
  const list = h("div", { class: "pick-changes" });
  const row = (i) =>
    h(
      "button",
      {
        type: "button",
        class: `pick-change${working?.id === i.id ? " current" : ""}`,
        disabled: !online(machine()) || working?.id === i.id,
        title: working?.id === i.id ? `${machine()} is working on it` : online(machine()) ? `Work on ${i.title} on ${machine()}` : `${machine() || "Your machine"} is not connected`,
        onclick: async () => {
          dialog.close();
          await workOn(p, i.id, working);
        },
      },
      h("span", { class: "pick-change-title" }, i.title),
      h("span", { class: "pick-change-meta" }, [i.branch, i.owner, i.ref !== i.branch && i.ref].filter(Boolean).join(" · ")),
      working?.id === i.id && h("span", { class: "pick-change-now" }, "Working on")
    );
  const draw = () => {
    const q = search.value.trim().toLowerCase();
    const hit = changes.filter((i) => !q || [i.title, i.branch, i.owner, i.ref].some((x) => (x || "").toLowerCase().includes(q)));
    const mine = hit.filter((i) => i.owner === state.user);
    const others = hit.filter((i) => i.owner !== state.user);
    list.replaceChildren(
      ...[
        h("div", { class: "form-label" }, "Your changes"),
        mine.length ? mine.map(row) : h("p", { class: "form-note" }, q ? "None match." : "You have no changes in development."),
        h("div", { class: "form-label" }, "Other people's changes"),
        others.length ? others.map(row) : h("p", { class: "form-note" }, q ? "None match." : "Nobody else has a change in development."),
      ].flat()
    );
  };
  draw();
  dialog.classList.remove("wide");
  dialog.replaceChildren(
    h(
      "div",
      { class: "pick-change-form" },
      h("h2", {}, "Work on a change"),
      h(
        "p",
        { class: "form-note" },
        machine()
          ? `The one you pick is checked out on ${machine()}. Somebody else's change is worked on on its own branch, together with them.`
          : "Choose the machine you are at under Dev environment first."
      ),
      search,
      list,
      h(
        "div",
        { class: "form-buttons" },
        h("button", { type: "button", onclick: () => dialog.close() }, "Cancel"),
        // None of them is the one: start a new change from here.
        h(
          "button",
          {
            type: "button",
            class: "primary",
            disabled: !machine(),
            title: machine() ? `Start a change on ${machineName(machine())}` : "Choose the machine you are at under Dev environment first",
            onclick: () => {
              dialog.close();
              openChangeForm();
            },
          },
          "+ New change"
        )
      )
    )
  );
  dialog.showModal();
  search.focus();
}

// openDeleteChange asks before a change is thrown away for good. Its branch
// is deleted on GitHub with it, so the branch's name has to be written out.
function openDeleteChange(item) {
  const dialog = document.getElementById("dialog");
  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const submit = h("button", { type: "submit", class: "danger", disabled: true }, "Delete change");
  const field = h("input", {
    name: "confirm",
    autocomplete: "off",
    spellcheck: "false",
    placeholder: item.branch,
    "aria-label": `Write ${item.branch} to delete it`,
    oninput: (e) => (submit.disabled = e.target.value.trim() !== item.branch),
  });
  const el = h(
    "form",
    {
      class: "delete-form",
      onsubmit: async (e) => {
        e.preventDefault();
        if (field.value.trim() !== item.branch) return;
        submit.disabled = true;
        try {
          const updated = await api("DELETE", `/api/projects/${state.projectId}/items/${item.id}`);
          state.projects = state.projects.map((p) => (p.id === updated.id ? updated : p));
          dialog.close();
          render();
          good(`${item.title} is deleted.`);
        } catch (err) {
          error.textContent = err.message;
          error.hidden = false;
          submit.disabled = false;
        }
      },
    },
    h("h2", {}, "Delete change"),
    h("p", { class: "form-note" }, h("b", {}, item.title), ` · ${item.ref}`),
    h(
      "p",
      { class: "form-warning" },
      `This deletes the branch ${item.branch} on GitHub, with every commit on it, and takes the change out of Sprintless. It cannot be undone.`,
      item.features.length > 0 && ` ${item.features.map((f) => f.ref).join(" ")} can be taken up by another change afterwards.`
    ),
    item.unsynced && h("p", { class: "form-note" }, `${machine() || "The machine"} has work that was never pushed: ${item.unsynced}. It stays on the machine.`),
    h("label", { class: "form-label" }, "Write ", h("code", {}, item.branch), " to delete it"),
    field,
    error,
    h(
      "div",
      { class: "form-buttons" },
      h("button", { type: "button", onclick: () => dialog.close() }, "Cancel"),
      submit
    )
  );
  dialog.classList.remove("wide");
  dialog.replaceChildren(el);
  if (!dialog.open) dialog.showModal();
  field.focus();
}

// othersEl lists your latest changes that this machine is not working on,
// and a … for the rest. The one in Working on is dragged here to put it
// down, which leaves the machine on the main branch.
function othersEl(others, all, more) {
  const list = h(
    "div",
    { class: "gate-items others" },
    others.map(localChange),
    !all && h("div", { class: "local-empty" }, "Nothing yet. Start a change."),
    all > 0 && !others.length && h("div", { class: "local-empty" }, "No other changes."),
    more
  );
  makeDropTarget(
    list,
    (drag) => drag.kind === "change" && online(machine()),
    () => change("POST", "/checkouts", { machine: machine(), itemId: "" })
  );
  return list;
}

// workingEl is where the change this machine is on sits. Another of your
// changes is dragged in to work on that one instead, and the one that was
// there goes back among the others.
function workingEl(working) {
  const zone = h(
    "div",
    { class: `working-on${working ? "" : " idle"}${machine() && !online(machine()) ? " offline" : ""}`, title: machine() ? (online(machine()) ? `What ${machine()} has checked out` : `${machine()} is not connected`) : null },
    h("span", { class: "step-label" }, "Working on"),
    working
      ? [
          localChange(working),
          queuedSubmit(working.id) &&
            h(
              "div",
              { class: "submit-queued", role: "status" },
              spinner(),
              h("span", {}, (() => {
                const done = working.checks.filter((c) => c.status === "passed").length;
                const q = queuedSubmit(working.id);
                if ((q.commit || q.pushed) && working.unsynced) return words("Committing and pushing your work · it is submitted when the tests have passed on it");
                return words(`Submits when the tests pass · ${done} of ${working.checks.length} passed`);
              })()),
              h("button", { type: "button", title: "Do not submit it after all", onclick: () => cancelSubmit(working.id) }, "Cancel")
            ),
        ]
      : h(
          "div",
          { class: "local-empty" },
          !machine()
            ? "Choose the machine you are at under Dev environment first"
            : online(machine())
              ? "Drag a change here to start working on it"
              : machine() === serverMachine()
                ? `${machine()} is stopped. Start it under Dev environment to work on a change.`
                : `${machine()} is not connected. Start sprintless on it to work on a change.`
        )
  );
  // A submitted change dropped here is taken back to development and
  // checked out, to be worked on right away.
  makeDropTarget(
    zone,
    (drag) => (drag.kind === "local" || drag.kind === "submitted") && online(machine()),
    async (drag) => {
      if (drag.kind === "submitted") {
        await change("POST", `/items/${drag.id}/back`);
        // It stays where it was when it could not be taken back.
        if (project().items.find((i) => i.id === drag.id)?.kind !== "branch") return;
      }
      await workOn(project(), drag.id, working);
    }
  );
  return zone;
}

// devEnvPicker chooses the machine the developer is at. Each one has a lamp,
// which a plain select cannot show.
let devEnvOpen = false;
function devEnvPicker() {
  const pick = (m) => {
    devEnvOpen = false;
    state.machines[state.user] = m;
    save("sprintless.machines", state.machines);
    // The environment on the server is started when it is picked.
    if (m === serverMachine() && !online(m)) return useServerEnvironment();
    render();
  };
  return h(
    "div",
    {
      class: "dev-env-pick",
      onkeydown: (e) => {
        if (e.key !== "Escape" || !devEnvOpen) return;
        devEnvOpen = false;
        render();
        document.querySelector(".dev-env-button")?.focus();
      },
    },
    h(
      "button",
      {
        class: "dev-env-button",
        "aria-haspopup": "listbox",
        "aria-expanded": String(devEnvOpen),
        "aria-labelledby": "dev-env-label",
        onclick: () => {
          devEnvOpen = !devEnvOpen;
          render();
        },
      },
      machine()
        ? [lamp(machine()), h("span", { class: "dev-env-name" }, machineName(machine()))]
        : h("span", { class: "dev-env-name none" }, myMachines().length || state.info?.coder?.server ? "Choose your machine" : "No machine connected yet"),
      h("span", { class: "dev-env-chevron", "aria-hidden": "true" }, "▾")
    ),
    devEnvOpen &&
      h(
        "div",
        { class: "dev-env-menu", role: "listbox", "aria-labelledby": "dev-env-label" },
        myMachines().map((m) =>
          h(
            "button",
            { class: "dev-env-option", role: "option", "aria-selected": String(m === machine()), onclick: () => pick(m) },
            lamp(m),
            h("span", { class: "dev-env-name" }, machineName(m)),
            h("span", { class: "dev-env-state" }, online(m) ? "Online" : m === serverMachine() ? "Stopped" : "Offline")
          )
        ),
        // Developing without a machine of your own: the server keeps an
        // environment for you, in a container.
        state.info?.coder?.server &&
          !serverMachine() &&
          h(
            "button",
            {
              class: "dev-env-option",
              role: "option",
              "aria-selected": "false",
              title: "Develop in an environment the Sprintless server keeps for you",
              onclick: () => {
                devEnvOpen = false;
                useServerEnvironment();
              },
            },
            h("span", { class: "lamp", role: "img", "aria-label": "Not made yet" }),
            h("span", { class: "dev-env-name" }, "Sprintless server"),
            h("span", { class: "dev-env-state" }, "Create")
          )
      )
  );
}
// A click anywhere else closes the list of machines.
document.addEventListener("click", (e) => {
  if (!devEnvOpen || e.target.closest(".dev-env-pick")) return;
  devEnvOpen = false;
  render();
});

// localEl draws local development as one box in front of the pipeline. There,
// where the software lives and who does the work are the same place: the
// developer's machine. It holds the changes being worked on and the checks
// they must pass before a pull request is opened.
function localEl(p, gate, runner, env) {
  const selected = selectedItem();
  const focused = selected && selected.gateId === gate.id;
  const changes = p.items.filter((i) => i.gateId === gate.id);
  // Only a developer has a machine of their own here. Everyone else sees
  // what is being worked on, by whom.
  const developer = can.start();
  // The change checked out on this machine. A machine that is not connected
  // is working on nothing as far as anyone can tell, so its change is shown
  // among the others until the sprintless tool on it is heard from again.
  const here = online(machine()) ? p.checkouts[machine()] : undefined;
  // Yours, and other people's you picked to work on with them.
  const mine = yourChanges(p, changes);
  const working = developer ? changes.find((i) => i.id === here) : null;
  const rest = mine.filter((i) => i.id !== here);
  // The checks show how the selected change is doing; with none selected,
  // the one being worked on.
  const item = focused ? selected : working;
  const checks = item ? Object.fromEntries(item.checks.map((c) => [c.requirementId, c])) : {};
  const list = h(
    "div",
    { class: "local-checks" },
    (gate.requirements || []).map((r) => card(r, checks[r.id], "local"))
  );
  makeDropTarget(
    list,
    (drag) => can.local() && isCheck(drag) && canPlace(gate, runner, drag.kind),
    (drag) => place(drag, gate.id, runner.id)
  );
  const el = h(
    "div",
    { class: `local${focused ? " focus" : ""}`, style: `grid-column: 2; grid-row: ${ENV_ROW} / -1` },
    developer
      ? [
          h(
            "div",
            { class: "local-head" },
            h("h3", { class: "local-title" }, "Development"),
            h(
              "button",
              {
                class: "new-change",
                disabled: !machine(),
                title: machine() ? `Start a change on ${machine()}` : myMachines().length ? "Choose the machine you are at under Dev environment first" : "Connect a machine with the sprintless tool first",
                onclick: openChangeForm,
              },
              "+ New change"
            )
          ),
          // The machine the developer sits at, and whether its agent answers.
          h(
            "div",
            { class: "dev-env" },
            h("span", { class: "step-label", id: "dev-env-label" }, "Dev environment"),
            devEnvPicker(),
            h("button", { class: "get-cli", onclick: openInstall }, "Get sprintless on your machine"),
            // What the chosen environment has: its address and its secrets.
            env &&
              h(
                "div",
                { class: "dev-env-props" },
                devServerEl(p, env),
                h("span", { class: "dev-env-prop" }, h("span", { class: "dev-env-prop-name" }, "Secrets"), secretsButton(env))
              )
          ),
          h(
            "div",
            { class: "your-changes-head" },
            h("span", { class: "step-label" }, "Your changes"),
            h(
              "button",
              { type: "button", class: "add-change", title: "Work on another change: one of yours or somebody else's", onclick: () => openPickChange(p, changes, working) },
              "+ Add"
            )
          ),
          workingEl(working),
          othersEl(
            rest.slice(0, SHOWN_CHANGES),
            mine.length + (working && !mine.includes(working) ? 1 : 0),
            rest.length > SHOWN_CHANGES &&
              h(
                "button",
                { type: "button", class: "more-changes", title: `${rest.length - SHOWN_CHANGES} more of your changes`, onclick: () => openPickChange(p, changes, working) },
                "…"
              )
          ),
        ]
      : [
          h("div", { class: "local-head" }, h("div", {}, h("div", { class: "step-label" }, "In development"), h("div", { class: "gate-name" }, "Changes being worked on")), env && secretsButton(env)),
          h("div", { class: "gate-items" }, changes.length ? changes.map(itemEl) : h("div", { class: "local-empty" }, "Nobody is working on a change right now.")),
        ],
    // The checks are shown to those who run them and those who set them up.
    can.local() && [h("div", { class: "step-label" }, words("Checks before a pull request")), list],
    developer && h("div", { class: "local-next" }, words("When the checks have passed, drag the change onto Submit pull request →"))
  );
  // A submitted change is put back here to be worked on before it is submitted again.
  makeDropTarget(
    el,
    (drag) => drag.kind === "submitted",
    (drag) => change("POST", `/items/${drag.id}/back`)
  );
  el.dataset.step = "local";
  el.dataset.name = developer ? "Development" : "In development";
  return el;
}

// gateEls returns the parts of one gate: a frame down its whole column, its
// head and one cell per runner.
function gateEls(gate, column, p) {
  const item = selectedItem();
  const focused = item && item.gateId === gate.id;
  const checks = focused ? Object.fromEntries(item.checks.map((c) => [c.requirementId, c])) : {};
  const requirements = gate.requirements || [];
  const waiting = p.items.filter((i) => i.gateId === gate.id);
  // Tests run against the environment the code is in when it reaches the gate.
  const against = before(
    p,
    gate,
    (s) => s.kind === "environment",
    (s) => s.from
  );

  // The gate covers the runners it can use, from the first to the last. One
  // that does not start at the top keeps its head in its first cell.
  const first = p.runners.findIndex((runner) => canRun(gate, runner));
  const last = p.runners.findLastIndex((runner) => canRun(gate, runner));
  const lowered = first > 0;

  // A change is drawn at the check it has got to. The head only holds what
  // is at none: one that has passed them all and has not moved on.
  const places = waiting.map((i) => ({ i, ...placeOf(p, i) }));
  const head = h(
    "div",
    { class: "gate-head", style: lowered ? null : at(column, HEAD_ROW) },
    h("div", { class: "step-label" }, gate.local ? "Local checks" : "Gate"),
    h("div", { class: "gate-name" }, gate.name),
    against && h("div", { class: "gate-against" }, `Tests run against ${against.name}`),
    h(
      "div",
      { class: "gate-items" },
      places.filter((x) => !x.check && !x.env).map((x) => (mayReady(x.i) ? h("div", { class: "env-draft" }, itemEl(x.i), readyButton(x.i)) : itemEl(x.i)))
    )
  );

  const cells = p.runners.slice(first, last + 1).map((runner, n) => {
    const i = first + n;
    const usable = canRun(gate, runner);
    const cell = h(
      "div",
      {
        class: `cell${usable ? "" : " off"}${i === last ? " last" : ""}${lowered && i === first ? " with-head" : ""}`,
        style: at(column, i + FIRST_RUNNER_ROW),
        "data-gate": gate.id,
        "data-runner": runner.id,
        "aria-label": `${gate.name}, ${runner.name}`,
        "aria-disabled": usable ? null : "true",
      },
      lowered && i === first && head,
      requirements
        .filter((r) => r.runsOn === runner.id)
        .map((r) => [card(r, checks[r.id]), places.filter((x) => x.check?.requirementId === r.id).map((x) => h("div", { class: "at-check" }, itemEl(x.i, x.check), mayRerun(x.check) && rerunButton(x.i, x.check)))])
    );
    if (usable) {
      makeDropTarget(
        cell,
        (drag) => can.pipeline() && isCheck(drag) && canPlace(gate, runner, drag.kind),
        (drag) => place(drag, gate.id, runner.id)
      );
    }
    return cell;
  });

  const top = lowered ? first + FIRST_RUNNER_ROW : HEAD_ROW;
  const frame = h("div", { class: `gate-frame${focused ? " focus" : ""}`, style: `grid-column: ${column}; grid-row: ${top} / ${last + FIRST_RUNNER_ROW + 1}` });
  return lowered ? [frame, ...cells] : [frame, head, ...cells];
}

// travel slides everything that waits at a gate from where it was drawn
// before to where it is now, so you see it pass the gate and the actions.
function travel(pipeline, was) {
  if (matchMedia("(prefers-reduced-motion: reduce)").matches) return;
  for (const el of pipeline.querySelectorAll("[data-item]")) {
    const old = was.get(el.dataset.item);
    if (!old) continue;
    const now = el.getBoundingClientRect();
    const dx = old.left - now.left;
    const dy = old.top - now.top;
    if (Math.abs(dx) < 2 && Math.abs(dy) < 2) continue;
    el.classList.add("travelling");
    el.animate([{ transform: `translate(${dx}px, ${dy}px)` }, { transform: "none" }], {
      duration: Math.min(2600, 900 + Math.abs(dx) * 1.5),
      easing: "ease-in-out",
    }).finished.then(() => el.classList.remove("travelling"));
    // Follow it when it ends up outside what is on screen.
    const view = pipeline.getBoundingClientRect();
    if (now.right > view.right || now.left < view.left + 190) el.scrollIntoView({ behavior: "smooth", inline: "center", block: "nearest" });
  }
}

function renderPipeline(whole) {
  // Local development is not a layer. Its environment, its machine and its
  // checks are drawn as one box, so the layers are only the runners the rest
  // of the pipeline uses.
  const machine = whole.runners.find((r) => r.developer);
  const localGate = machine && whole.steps.find((s) => s.kind === "gate" && s.local);
  const p = localGate ? { ...whole, runners: whole.runners.filter((r) => !r.developer) } : whole;
  const pipeline = document.getElementById("pipeline");
  const scroll = pipeline.scrollLeft;
  const was = new Map([...pipeline.querySelectorAll("[data-item]")].map((el) => [el.dataset.item, el.getBoundingClientRect()]));

  const parts = [h("div", { class: "divide", style: `grid-column: 1 / -1; grid-row: ${DIVIDE_ROW}` })];
  const front = [
    h("div", { class: "band", style: at(1, ENV_ROW) }, "Where it lives"),
    h("div", { class: "band", style: at(1, HEAD_ROW) }, "Who does the work"),
    // Keeps arrows from showing through the divide when they slide under the names.
    h("div", { class: "divide-cap", style: at(1, DIVIDE_ROW) }),
  ];
  p.runners.forEach((runner, i) => {
    const row = i + FIRST_RUNNER_ROW;
    parts.push(h("div", { class: "runner-stripe", style: `grid-column: 1 / -1; grid-row: ${row}` }));
    front.push(
      h(
        "div",
        { class: "runner", style: at(1, row) },
        h("div", { class: "runner-name" }, runner.name),
        runner.detail && h("div", { class: "runner-detail" }, runner.detail)
      )
    );
  });

  // Gates and actions are the columns. An environment has no column of its
  // own: it stands over the action that takes code from it or delivers to it.
  const columns = p.steps.filter((s) => s.kind !== "environment" && s !== localGate);

  // Fixed widths, so nothing changes size between projects. An environment
  // is wider than its action and reaches out over the gates beside it. Only
  // where two actions with environments stand next to each other is a gap
  // put between them, so their environments do not overlap.
  const hasEnv = (step) => step && step.kind === "action" && Boolean(step.to);
  const tracks = [];
  if (localGate) {
    tracks.push("380px");
    const from = p.steps.find((s) => s.kind === "action" && s.from);
    parts.push(localEl(p, localGate, machine, p.steps.find((s) => s.kind === "environment" && s.id === from?.from)));
  }
  const columnOf = columns.map((step, i) => {
    if (hasEnv(step) && hasEnv(columns[i - 1])) tracks.push("110px");
    tracks.push(step.kind === "gate" ? "264px" : "150px");
    return tracks.length + 1;
  });

  // The drafts that stay in an environment until they are marked ready.
  const staying = p.items.map((it) => ({ it, ...placeOf(p, it) })).filter((x) => x.env);

  columns.forEach((step, i) => {
    const column = columnOf[i];
    const els = step.kind === "gate" ? gateEls(step, column, p) : actionEls(step, column, p);
    const env = step.to && p.steps.find((s) => s.kind === "environment" && s.id === step.to);
    if (env) els.push(environmentEl(env, column, staying.filter((x) => x.env === env).map((x) => x.it)));
    // The scroll bar draws a small copy of every step from these.
    for (const el of els) {
      if (el.matches(".gate-frame, .action, .env")) {
        el.dataset.step = el.classList[0];
        el.dataset.name = el.querySelector(".env-name")?.textContent ?? "";
      }
    }
    parts.push(...els);
  });

  // Those who own the pipeline can put another environment at its end.
  if (can.pipeline()) {
    tracks.push("64px", "264px");
    parts.push(
      h(
        "button",
        { class: "env new-env", style: at(tracks.length + 1, ENV_ROW), onclick: () => openEnvironmentForm() },
        h("span", { class: "env-name" }, "+ New environment"),
        h("span", { class: "env-url" }, "A place to release to, behind a gate")
      )
    );
  }

  // The last track takes whatever room is left, and at least what the last
  // environment needs to reach past its action.
  pipeline.style.gridTemplateColumns = `190px ${tracks.join(" ")} minmax(64px, 1fr)`;
  pipeline.style.gridTemplateRows = `max-content 34px auto repeat(${p.runners.length}, auto)`;
  pipeline.replaceChildren(...parts, ...front);
  pipeline.scrollLeft = scroll;
  drawMinimap();
  travel(pipeline, was);

  const tray = document.getElementById("tray");
  // A suite added on a change that is not merged yet only exists on its
  // branch, so it is shown on that change and not here.
  const merged = (r) => !r.addedBy || p.items.find((i) => i.id === r.addedBy)?.kind === "release";
  const loose = p.unassigned.filter(merged);
  tray.replaceChildren(
    ...(loose.length
      ? loose.map((r) => card(r, null, "tray"))
      : [h("div", { class: "tray-empty" }, "Everything is in a gate. Drop something here to take it out.")])
  );
  renderSuggested(whole);
}

// ---- Suggested tests ----
//
// Under the tests that are in no gate: the tests Sprintless comes with for
// what the project is made of, and the ones for any project, that it does
// not have yet. One is dragged up among the project's tests or straight to a
// gate, and a dialog says what it takes before it is added.

// suggestedFor is the tests Sprintless comes with that fit a project and
// that it does not have, under that name or as a test of its own.
const suggestedFor = (p) => (state.catalog?.tests ?? []).filter((t) => (!t.tech || p.tech.includes(t.tech)) && !whereIs(p, t));

function renderSuggested(p) {
  const wrap = document.getElementById("suggested-wrap");
  document.getElementById("more-tests").onclick = openTestShop;
  if (!state.catalog) {
    wrap.hidden = true;
    // The pipeline is there without it.
    loadCatalog()
      .then(() => project() && state.tab === "pipeline" && !state.page && renderSuggested(project()))
      .catch(() => {});
    return;
  }
  wrap.hidden = false;
  // Only those who may add a test are offered any; the rest can look in the shop.
  const tests = can.local() ? suggestedFor(p) : [];
  document.querySelector("#suggested-wrap .tray-hint").hidden = !can.local();
  document.getElementById("suggested").replaceChildren(
    ...(tests.length
      ? tests.map((t) => suggestedCard(p, t))
      : [h("div", { class: "tray-empty" }, can.local() ? "The project has every test suggested for it." : "The tests Sprintless comes with are in the test webshop.")])
  );
}

// suggestedCard draws one of them like a test of the project, but dashed:
// it is not there yet. Clicking it adds it without a gate.
function suggestedCard(p, test) {
  const tech = test.tech && state.catalog.techs.find((t) => t.id === test.tech)?.name;
  const el = h(
    "div",
    {
      class: `card ${test.kind} suggested`,
      draggable: "true",
      title: `${test.about}\nDrag it to “Tests not in pipeline” or to a gate, or click to add it.`,
      onclick: () => openAddTest(test, ""),
      ondragstart: (e) => startDrag(el, e, { id: `suggested:${test.id}`, kind: test.kind, suggested: test }),
      ondragend: () => endDrag(el),
    },
    h(
      "div",
      { class: "card-top" },
      h("span", { class: "card-kind", title: KIND_TITLE[test.kind] }, kindIcon(test.kind)),
      h("span", { class: "card-name" }, test.name),
      h("button", { class: "card-add", title: "Add it to the project", "aria-label": `Add ${test.name}` }, "+")
    ),
    h("div", { class: "card-detail" }, [tech ?? "Any project", test.duration].filter(Boolean).join(" · "))
  );
  return el;
}

// openAddTest asks before a test Sprintless comes with is added: what it
// does, what has to be in place for it, and where it goes. Adding it puts it
// among the project's tests, and in the gate it was dropped on.
function openAddTest(test, gateId, runsOn, then) {
  const dialog = document.getElementById("dialog");
  const p = project();
  const gate = gateId && gates(p).find((g) => g.id === gateId);
  const runner = runsOn && p.runners.find((r) => r.id === runsOn);
  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const submit = h("button", { type: "submit", class: "primary" }, "Add test");
  // An AI review cannot run before there is a key to pay for it with.
  const noKey = test.kind === "review" && state.info?.coder && !state.info.coder.claude;
  const el = h(
    "form",
    {
      class: "add-test",
      onsubmit: async (e) => {
        e.preventDefault();
        submit.disabled = true;
        error.hidden = true;
        try {
          let updated = await api("POST", `/api/projects/${p.id}/catalog`, { id: test.id });
          state.projects = state.projects.map((x) => (x.id === updated.id ? updated : x));
          const made = updated.unassigned.find((r) => r.catalog === test.id);
          if (gate && made) {
            // Added it is, wherever it ends up: it stays among the tests
            // that are in no gate when the gate will not have it.
            try {
              updated = await api("POST", `/api/projects/${p.id}/move`, { requirementId: made.id, gateId, runsOn });
              state.projects = state.projects.map((x) => (x.id === updated.id ? updated : x));
              good(`“${test.name}” is in the gate “${gate.name}”.`);
            } catch (err) {
              toast(`“${test.name}” was added, but not put in the gate “${gate.name}”: ${err.message}`);
            }
          } else {
            good(`“${test.name}” is under “Tests not in pipeline”.`);
          }
          dialog.close();
          render();
          then?.();
        } catch (err) {
          error.textContent = err.message;
          error.hidden = false;
          submit.disabled = false;
        }
      },
    },
    h("h2", {}, test.kind === "review" ? `Add the AI review “${test.name}”` : `Add the test “${test.name}”`),
    h("p", { class: "form-note" }, test.about),
    test.command && [
      h("h3", {}, "What it runs"),
      h("p", { class: "form-note" }, h("code", { class: "catalog-command" }, test.command), test.duration && ` · about ${test.duration}`),
      h("p", { class: "form-note" }, "It is run in the project's folder and comes with Sprintless, so the Makefile needs nothing for it. A ", h("code", {}, `test-${test.name}`), " target in the Makefile takes its place when there is one."),
    ],
    h("h3", {}, "Setup"),
    test.setup?.length
      ? [h("p", { class: "form-note" }, "For it to pass, the project needs:"), h("ul", { class: "setup-list" }, test.setup.map((s) => h("li", {}, s)))]
      : h("p", { class: "form-note" }, "Nothing to set up: it runs with what the project already has."),
    noKey && h("p", { class: "form-warning" }, "No Anthropic key is set on this server yet, so the review cannot run until an administrator has set one."),
    h("h3", {}, "Where it goes"),
    h(
      "p",
      { class: "form-note" },
      gate
        ? [`In the gate “${gate.name}”`, runner && `, run on ${runner.name}`, `. Every ${term()} then has to pass it there.`]
        : "Under “Tests not in pipeline”. It can be run by hand, and is asked of nothing until it is dragged to a gate."
    ),
    error,
    // From the shop, both ways lead back to it.
    h("div", { class: "form-buttons" }, h("button", { type: "button", onclick: () => (then ? then() : dialog.close()) }, then ? "Back" : "Cancel"), submit)
  );
  dialog.classList.remove("wide");
  dialog.replaceChildren(el);
  if (!dialog.open) dialog.showModal();
  submit.focus();
}

// ---- The test webshop ----
//
// What the project is made of, and the tests Sprintless comes with for that.
// One that is added lands under “Tests not in pipeline” on the pipeline page.

// whereIs says where in the project a test Sprintless comes with is, or
// nothing when the project does not have it.
function whereIs(p, test) {
  const own = (r) => r.catalog === test.id || (test.kind === "suite" && r.kind === "suite" && r.name === test.name);
  const loose = p.unassigned.find(own);
  if (loose) return { req: loose, text: "Not in the pipeline yet" };
  for (const g of gates(p)) {
    const req = (g.requirements ?? []).find(own);
    if (req) return { req, text: `In the gate “${g.name}”` };
  }
  return null;
}

function catalogRow(p, test) {
  const there = whereIs(p, test);
  // A test of the same name that the project wrote itself.
  const theirs = there && there.req.catalog !== test.id;
  return h(
    "div",
    { class: "catalog-row" },
    h("b", { class: `card-kind ${test.kind}`, title: KIND_TITLE[test.kind] }, kindIcon(test.kind)),
    h(
      "div",
      { class: "catalog-what" },
      h("span", { class: "catalog-name" }, test.name),
      h("span", { class: "catalog-about" }, test.about),
      test.command && h("code", { class: "catalog-command", title: `Run in the project's folder. A test-${test.name} target in the Makefile takes its place.` }, test.command),
      test.kind === "review" && h("span", { class: "catalog-command" }, "Runs on the Sprintless server, with the Anthropic key an administrator has set")
    ),
    there
      ? h("span", { class: "catalog-there" }, theirs ? `The project has its own test-${test.name}` : there.text)
      : // What it takes is said first, and then the shop is back.
        can.local() && h("button", { class: "catalog-add", onclick: () => openAddTest(test, "", undefined, openTestShop) }, "Add to project")
  );
}

// loadCatalog asks for the tests Sprintless comes with, once.
const loadCatalog = () =>
  (state.catalogAsked ??= api("GET", "/api/catalog", undefined, false)
    .then((catalog) => (state.catalog = catalog))
    .catch((err) => {
      state.catalogAsked = null; // asked again the next time
      throw err;
    }));

// openTestShop opens the test webshop: what the project is made of, and
// every test Sprintless comes with for that and for any project, each with
// where the project has it or the way to add it.
async function openTestShop() {
  const dialog = document.getElementById("dialog");
  const projectId = state.projectId;
  try {
    await loadCatalog();
  } catch (err) {
    return toast(err.message);
  }
  // Someone may have gone elsewhere while it was fetched.
  const p = project();
  if (!p || p.id !== projectId) return;
  const { techs, tests } = state.catalog;
  const chosen = techs.filter((t) => p.tech.includes(t.id));
  // What the repository shows stays; what someone added can be taken away.
  const found = (t) => p.techFound.includes(t.id);
  const remove = async (t) => {
    await change("PUT", "/tech", { tech: p.tech.filter((id) => id !== t.id) });
    openTestShop();
  };
  const group = (title, hint, list) =>
    h("section", { class: "catalog" }, h("h3", {}, title), hint && h("p", { class: "hint" }, hint), h("div", { class: "catalog-list" }, list.map((t) => catalogRow(p, t))));
  const el = h(
    "div",
    { class: "test-shop" },
    h("h2", {}, "Test webshop", h("button", { class: "shop-close", title: "Close", "aria-label": "Close", onclick: () => dialog.close() }, "×")),
    h(
      "section",
      { class: "catalog" },
      h("h3", {}, "Made of"),
      h("p", { class: "hint" }, "What this project is built with, going by the files in its repository. Only the tests for that are offered below."),
      h(
        "div",
        { class: "tech-list" },
        chosen.map((t) =>
          h(
            "div",
            { class: "tech-pick", "aria-pressed": "true", title: found(t) ? "Found in the repository" : "Added by hand" },
            h("span", { class: "tech-name" }, t.name, !found(t) && can.local() && h("button", { class: "tech-remove", title: `${t.name} is not what it is made of`, "aria-label": `Take ${t.name} away`, onclick: () => remove(t) }, "×")),
            h("span", { class: "tech-about" }, t.about)
          )
        )
      ),
      !chosen.length && h("p", { class: "muted tech-none" }, "Nothing in the repository says what the project is made of, so only the tests for any project are offered.")
    ),
    chosen.map((t) =>
      group(`Tests for ${t.name}`, "They come with Sprintless, so the Makefile needs nothing for them. Add one and it is on the pipeline page, ready to be dragged to a gate.", tests.filter((x) => x.tech === t.id))
    ),
    group("Tests for any project", "These do not depend on what the project is made of.", tests.filter((x) => !x.tech))
  );
  dialog.classList.add("wide");
  dialog.replaceChildren(el);
  if (!dialog.open) dialog.showModal();
}

function whereText(item, p) {
  const gate = gates(p).find((g) => g.id === item.gateId);
  if (gate?.local) return "Being worked on locally";
  return gate ? `At the gate "${gate.name}"` : "Through every gate";
}

// ---- Requirements ----

// The board always has these columns. Where a requirement is follows from
// the pipeline: in progress while its change is developed locally, in review
// from the pull request on, done when its issue is closed. The backlog takes
// everything else.
const BOARD = { backlog: ["waiting", "Backlog"], progress: ["running", "In progress"], review: ["review", "In review"], done: ["passed", "Done"] };

function boardColumn(f, p) {
  if (f.status === "done") return "done";
  const item = p.items.find((i) => i.id === f.itemId);
  if (!item) return "backlog";
  return gates(p).find((g) => g.id === item.gateId)?.local ? "progress" : "review";
}

// A label that only says what the type says already is not shown beside it.
const TYPE_LABELS = { bug: ["bug"], feature: ["feature", "enhancement"] };
const otherLabels = (f) => (f.labels || []).filter((l) => !(TYPE_LABELS[(f.type || "").toLowerCase()] || []).includes(l.name.toLowerCase()));
const featureTags = (f) =>
  (f.type || f.priority || otherLabels(f).length > 0) &&
  h(
    "span",
    { class: "feature-tags" },
    f.type && h("span", { class: `tag type-${f.type.toLowerCase().replace(/[^a-z]/g, "")}`, title: "Type" }, f.type),
    f.priority && h("span", { class: "tag", title: "Priority" }, `Priority: ${f.priority}`),
    otherLabels(f).map(labelEl)
  );

// ---- Purpose ----
//
// What the project is there for, written out in words, each with a picture.
// It is kept in Sprintless, and every requirement is held against it by
// Claude: 10 is squarely within the purpose, 1 is scope creep.
const PURPOSE_ICON = {
  leaf: [["path", { d: "M11 20A7 7 0 0 1 9.8 6.1C15.5 5 17 4.48 19 2c1 2 2 4.18 2 8 0 5.5-4.78 10-10 10Z" }], ["path", { d: "M2 21c0-3 1.85-5.36 5.08-6C9.5 14.52 12 13 13 12" }]],
  heart: [["path", { d: "M19 14c1.49-1.46 3-3.21 3-5.5A5.5 5.5 0 0 0 16.5 3c-1.76 0-3 .5-4.5 2-1.5-1.5-2.74-2-4.5-2A5.5 5.5 0 0 0 2 8.5c0 2.3 1.5 4.05 3 5.5l7 7Z" }]],
  sun: [["circle", { cx: "12", cy: "12", r: "4" }], ["path", { d: "M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41" }]],
  moon: [["path", { d: "M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z" }]],
  star: [["path", { d: "M12 2l3.09 6.26L22 9.27l-5 4.87 1.18 6.88L12 17.77l-6.18 3.25L7 14.14 2 9.27l6.91-1.01L12 2z" }]],
  compass: [["circle", { cx: "12", cy: "12", r: "10" }], ["path", { d: "M16.24 7.76l-2.12 6.36-6.36 2.12 2.12-6.36 6.36-2.12z" }]],
  anchor: [["circle", { cx: "12", cy: "5", r: "3" }], ["path", { d: "M12 22V8" }], ["path", { d: "M5 12H2a10 10 0 0 0 20 0h-3" }]],
  mountain: [["path", { d: "M8 3l4 8 5-5 5 15H2L8 3z" }]],
  wave: [
    ["path", { d: "M2 6c.6.5 1.2 1 2.5 1C7 7 7 5 9.5 5c2.6 0 2.4 2 5 2 2.5 0 2.5-2 5-2 1.3 0 1.9.5 2.5 1" }],
    ["path", { d: "M2 12c.6.5 1.2 1 2.5 1 2.5 0 2.5-2 5-2 2.6 0 2.4 2 5 2 2.5 0 2.5-2 5-2 1.3 0 1.9.5 2.5 1" }],
    ["path", { d: "M2 18c.6.5 1.2 1 2.5 1 2.5 0 2.5-2 5-2 2.6 0 2.4 2 5 2 2.5 0 2.5-2 5-2 1.3 0 1.9.5 2.5 1" }],
  ],
  flame: [["path", { d: "M8.5 14.5A2.5 2.5 0 0 0 11 12c0-1.38-.5-2-1-3-1.072-2.143-.224-4.054 2-6 .5 2.5 2 4.9 4 6.5 2 1.6 3 3.5 3 5.5a7 7 0 1 1-14 0c0-1.153.433-2.294 1-3a2.5 2.5 0 0 0 2.5 2.5z" }]],
  feather: [["path", { d: "M20.24 12.24a6 6 0 0 0-8.49-8.49L5 10.5V19h8.5z" }], ["path", { d: "M16 8L2 22" }], ["path", { d: "M17.5 15H9" }]],
  home: [["path", { d: "M3 9l9-7 9 7v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" }], ["path", { d: "M9 22V12h6v10" }]],
};
function purposeIcon(name) {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("class", "purpose-icon");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  for (const [tag, attrs] of PURPOSE_ICON[name] ?? PURPOSE_ICON.leaf) {
    const el = document.createElementNS(ns, tag);
    for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
    svg.append(el);
  }
  return svg;
}

// How well a requirement serves the purpose, in a word.
const fitLevel = (score) => (score >= 7 ? "high" : score >= 4 ? "mid" : "low");
const FIT_WORD = { high: "serves the purpose", mid: "beside the purpose", low: "scope creep" };

// fitEl is the bar under which a requirement's number stands: how well it
// serves the purpose, from 1 to 10. While Claude has yet to say, it waits.
// A project without a purpose has nothing to hold a requirement against.
function fitEl(f, p) {
  if (!p.purposes?.length) return null;
  const fit = p.fits?.[f.ref];
  if (!fit) {
    if (f.status === "done" || !state.info?.coder?.claude) return null;
    return h("span", { class: "fit pending", title: "Claude is holding it against the purpose" }, h("span", { class: "fit-bar" }, h("span", {})), h("span", { class: "fit-score" }, "…"));
  }
  const level = fitLevel(fit.score);
  return h(
    "span",
    { class: `fit ${level}`, title: `Purpose: ${fit.score} of 10, ${FIT_WORD[level]}.${fit.why ? ` ${fit.why}` : ""}`, role: "img", "aria-label": `Purpose: ${fit.score} of 10, ${FIT_WORD[level]}` },
    h("span", { class: "fit-bar" }, h("span", { style: `width: ${fit.score * 10}%` })),
    h("span", { class: "fit-score" }, String(fit.score))
  );
}

// purposesEl is the purpose of the project, above its requirements.
function purposesEl(p) {
  const list = p.purposes ?? [];
  return h(
    "section",
    { class: "purposes" },
    h(
      "div",
      { class: "purposes-head" },
      h("h2", {}, "Purpose"),
      h(
        "span",
        { class: "hint" },
        list.length
          ? state.info?.coder?.claude
            ? "What the project is there for. Claude holds every requirement against it: 10 is squarely within it, 1 is scope creep."
            : "What the project is there for. With an Anthropic key, set under Administration, every requirement is held against it."
          : "Say what the project is there for, and every requirement is held against it, so scope creep shows."
      ),
      list.length < 3 && h("button", { type: "button", class: "purpose-add", onclick: () => openPurposeForm() }, "+ Purpose")
    ),
    list.length > 0 &&
      h(
        "div",
        { class: "purpose-cards" },
        list.map((u) => h("button", { type: "button", class: "purpose", title: "Click to change it", onclick: () => openPurposeForm(u) }, purposeIcon(u.icon), h("span", {}, u.text)))
      )
  );
}

// openPurposeForm writes a purpose, or changes or removes the one it is given.
function openPurposeForm(purpose) {
  const dialog = document.getElementById("dialog");
  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const send = async (purposes) => {
    try {
      const updated = await api("PUT", `/api/projects/${state.projectId}/purposes`, { purposes });
      state.projects = state.projects.map((p) => (p.id === updated.id ? updated : p));
      dialog.close();
      render();
    } catch (err) {
      error.textContent = err.message;
      error.hidden = false;
    }
  };
  const all = () => project().purposes ?? [];
  const el = h(
    "form",
    {
      class: "purpose-form",
      onsubmit: (e) => {
        e.preventDefault();
        const data = new FormData(el);
        const now = { id: purpose?.id ?? "", text: data.get("text"), icon: data.get("icon") };
        send(purpose ? all().map((u) => (u.id === purpose.id ? now : u)) : [...all(), now]);
      },
    },
    h("h2", {}, purpose ? "Purpose" : "New purpose"),
    h(
      "label",
      {},
      h("span", {}, "What the project is there for"),
      h("textarea", { name: "text", rows: "4", maxlength: "600", required: true, placeholder: "Customers can buy what the shop sells, and know where their order is." }, purpose?.text)
    ),
    h("div", { class: "form-label" }, "Icon"),
    h(
      "div",
      { class: "icon-picks" },
      Object.keys(PURPOSE_ICON).map((name, i) =>
        h("label", { class: "icon-pick", title: name }, h("input", { type: "radio", name: "icon", value: name, checked: purpose ? (purpose.icon || "leaf") === name : i === all().length % 12, "aria-label": name }), purposeIcon(name))
      )
    ),
    h("p", { class: "form-note" }, "It is kept in Sprintless. One purpose says one thing; add another for the next."),
    error,
    h(
      "div",
      { class: "form-buttons" },
      purpose && h("button", { type: "button", class: "danger-quiet", onclick: () => send(all().filter((u) => u.id !== purpose.id)) }, "Remove"),
      h("button", { type: "button", onclick: () => dialog.close() }, "Cancel"),
      h("button", { type: "submit", class: "primary" }, purpose ? "Save" : "Add")
    )
  );
  dialog.classList.remove("wide");
  dialog.replaceChildren(el);
  if (!dialog.open) dialog.showModal();
  el.elements.text.focus();
}

// Where the feature is in the pipeline, if anything is carrying it.
function itemChip(f, p) {
  const item = p.items.find((i) => i.id === f.itemId);
  return (
    item &&
    h(
      "button",
      {
        class: "chip",
        title: `${item.title}: ${STATE_LABEL[item.state]}. Show in the pipeline`,
        onclick: (e) => {
          e.stopPropagation();
          go(p.id, "pipeline", item.id);
        },
      },
      h("span", { class: `dot ${item.state}` }),
      `${item.ref} · ${whereText(item, p)}`
    )
  );
}

// opens makes el open the requirement when it is clicked, or Enter is pressed on it.
function opens(el, f) {
  el.addEventListener("click", () => openRequirementForm(f));
  el.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && e.target === el) openRequirementForm(f);
  });
  return el;
}

const clearDropSides = () => document.querySelectorAll(".drop-before, .drop-after").forEach((el) => el.classList.remove("drop-before", "drop-after"));
const sorting = (group, id) => state.drag?.kind === "feature" && state.drag.group === group && state.drag.id !== id;

// sortable lets a requirement be dragged up and down among the others of its
// group, an epic or a column of the board: dropped on the upper half of
// another it goes before that one, on the lower half after it.
function sortable(el, f, group) {
  el.setAttribute("draggable", "true");
  const side = (e) => {
    const box = el.getBoundingClientRect();
    return e.clientY < box.top + box.height / 2 ? "before" : "after";
  };
  el.addEventListener("dragstart", (e) => startDrag(el, e, { id: f.id, kind: "feature", group }));
  el.addEventListener("dragend", () => {
    endDrag(el);
    clearDropSides();
  });
  el.addEventListener("dragover", (e) => {
    if (!sorting(group, f.id)) return;
    e.preventDefault();
    e.stopPropagation();
    e.dataTransfer.dropEffect = "move";
    const at = `drop-${side(e)}`;
    if (el.classList.contains(at)) return;
    clearDropSides();
    el.classList.add(at);
  });
  el.addEventListener("drop", (e) => {
    if (!sorting(group, f.id)) return;
    e.preventDefault();
    e.stopPropagation();
    const drag = state.drag;
    state.drag = null;
    const where = side(e);
    clearDropSides();
    change("POST", `/issues/${drag.id}/move`, { [where]: f.id });
  });
  return el;
}

// sortableList takes what is dropped below the last of a group: it goes last.
function sortableList(list, features, group) {
  const last = features.at(-1);
  if (!last) return list;
  list.addEventListener("dragover", (e) => {
    if (!sorting(group, last.id)) return;
    e.preventDefault();
    clearDropSides();
    list.lastElementChild.classList.add("drop-after");
  });
  list.addEventListener("drop", (e) => {
    if (!sorting(group, last.id)) return;
    e.preventDefault();
    const drag = state.drag;
    state.drag = null;
    clearDropSides();
    change("POST", `/issues/${drag.id}/move`, { after: last.id });
  });
  return list;
}

const SORT_TITLE = "Click to open it. Drag it up or down to say how pressing it is";

// The epic view is a tree: every epic can be folded, and holds its features.
function epicEl(epic, p) {
  const done = epic.features.filter((f) => f.status === "done").length;
  const open = !state.folded.includes(epic.id);
  return h(
    "div",
    { class: "epic" },
    h(
      "button",
      {
        class: "epic-head",
        "aria-expanded": String(open),
        onclick: () => {
          state.folded = open ? [...state.folded, epic.id] : state.folded.filter((id) => id !== epic.id);
          save("sprintless.folded", state.folded);
          render();
        },
      },
      h("span", { class: "twisty", "aria-hidden": "true" }),
      h("span", { class: "step-label" }, "Epic"),
      h("span", { class: "epic-title" }, epic.title),
      h("span", { class: "item-ref" }, epic.ref),
      h("span", { class: "epic-progress" }, `${done} of ${epic.features.length} done`)
    ),
    h(
      "button",
      {
        type: "button",
        class: "board-add epic-add",
        title: epic.id === "e-none" ? "Add a requirement that is part of no epic" : `Add a requirement to ${epic.title}`,
        "aria-label": epic.id === "e-none" ? "Add a requirement that is part of no epic" : `Add a requirement to ${epic.title}`,
        onclick: () => openRequirementForm(null, epic.id === "e-none" ? {} : { epic }),
      },
      "+"
    ),
    open &&
      sortableList(
        h(
          "div",
          { class: "epic-features", role: "group" },
          epic.features.map((f) => {
            const [kind, label] = BOARD[boardColumn(f, p)];
            return sortable(
              opens(
                h(
                  "div",
                  { class: "feature", role: "button", tabindex: "0", title: SORT_TITLE },
                  h(
                    "span",
                    {},
                    h("span", { class: "feature-title" }, f.title),
                    h("span", { class: "item-ref" }, f.ref),
                    assignees(f).length > 0 && h("span", { class: "muted" }, ` · ${assignees(f).join(", ")}`),
                    featureTags(f)
                  ),
                  itemChip(f, p) || h("span", {}),
                  fitEl(f, p) || h("span", {}),
                  pill(kind, label)
                ),
                f
              ),
              f,
              epic.id
            );
          })
        ),
        epic.features,
        epic.id
      )
  );
}

// The board view: every requirement of the project in the column it is in,
// the most pressing at the top.
function boardEl(p) {
  const all = p.epics.flatMap((e) => e.features.map((f) => ({ f, epic: e }))).sort((a, b) => (a.f.rank || 1e9) - (b.f.rank || 1e9));
  return Object.entries(BOARD).map(([id, [, label]]) => {
    const here = all.filter(({ f }) => boardColumn(f, p) === id);
    return h(
      "section",
      { class: "board-column" },
      h(
        "h2",
        {},
        label,
        h("span", { class: "board-count" }, String(here.length)),
        id === "backlog" && h("button", { type: "button", class: "board-add", title: "Add a requirement to the backlog", "aria-label": "Add a requirement to the backlog", onclick: () => openRequirementForm() }, "+")
      ),
      sortableList(
        h(
          "div",
          { class: "board-cards" },
          here.length
            ? here.map(({ f, epic }) =>
                sortable(
                  opens(
                    h(
                      "div",
                      { class: "board-card", role: "button", tabindex: "0", title: SORT_TITLE },
                      h("div", { class: "feature-title" }, f.title),
                      h(
                        "div",
                        { class: "board-card-meta" },
                        h("span", { class: "item-ref" }, f.ref),
                        epic.id !== "e-none" && h("span", {}, epic.title),
                        assignees(f).length > 0 && h("span", {}, assignees(f).join(", "))
                      ),
                      featureTags(f),
                      fitEl(f, p),
                      itemChip(f, p)
                    ),
                    f
                  ),
                  f,
                  id
                )
              )
            : h("p", { class: "muted board-empty" }, "Nothing here.")
        ),
        here.map(({ f }) => f),
        id
      )
    );
  });
}

const REQUIREMENT_VIEWS = { epics: "Epic view", board: "Board view" };

function renderRequirements(p) {
  const board = state.requirementView === "board";
  fill(
    document.getElementById("requirement-views"),
    Object.entries(REQUIREMENT_VIEWS).map(([id, label]) =>
      h(
        "button",
        {
          "aria-current": String(id === state.requirementView),
          onclick: () => {
            state.requirementView = id;
            save("sprintless.requirementView", id);
            render();
          },
        },
        label
      )
    )
  );
  document.getElementById("requirements-hint").textContent = board
    ? words("In progress while a change is developed, in review from the pull request on, done when the issue is closed. Drag up or down to put the most pressing first.")
    : "Epics and their features: the issues and sub-issues of the project's repository on GitHub.";
  fill(document.getElementById("purposes"), purposesEl(p));
  const withClaude = document.getElementById("intake-open");
  fill(withClaude, kindIcon("review"), "New with Claude");
  withClaude.onclick = () => openIntake();
  const epics = document.getElementById("epics");
  const boardBox = document.getElementById("board");
  epics.hidden = board;
  boardBox.hidden = !board;
  if (board) return fill(boardBox, boardEl(p));
  fill(
    epics,
    h(
      "div",
      { class: "epics-add" },
      h("button", { type: "button", class: "primary", title: "An epic is an issue that requirements are written under", onclick: () => openRequirementForm(null, { asEpic: true }) }, "+ Epic"),
      h("button", { type: "button", title: "A requirement that is part of no epic", onclick: () => openRequirementForm() }, "+ Requirement")
    ),
    p.epics.length ? p.epics.map((e) => epicEl(e, p)) : h("p", { class: "muted" }, "No requirements yet. Write the first one.")
  );
}

// Who an issue is assigned to. One read before there could be several only
// names the first.
const assignees = (f) => (f.assignees?.length ? f.assignees : f.assignee ? [f.assignee] : []);

// labelEl draws a label with the colour it has on GitHub.
function labelEl(label) {
  return h("span", { class: "tag label" }, /^[0-9a-f]{6}$/i.test(label.color || "") && h("span", { class: "dot", style: `background: #${label.color}` }), label.name);
}

// openRequirementForm writes a requirement, or changes the one it is given.
// It is an issue in the project's repository on GitHub, with what GitHub lets
// an issue carry there: assignees and labels, and the organization's types
// and priorities.
// With { epic } a new one is written under that epic, and with { asEpic }
// it is an epic itself.
async function openRequirementForm(feature, { epic, asEpic } = {}) {
  const dialog = document.getElementById("dialog");
  const projectId = state.projectId;
  let options;
  try {
    options = await api("GET", `/api/projects/${projectId}/issue-options`);
  } catch (err) {
    return toast(err.message);
  }
  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  // Several can be picked, each by ticking it.
  const had = { assignees: feature ? assignees(feature) : [], labels: (feature?.labels || []).map((l) => l.name), type: feature?.type, priority: feature?.priority };
  const picks = (name, label, items, draw, none) =>
    h(
      "div",
      { class: "picks-field" },
      h("div", { class: "form-label" }, label),
      items.length
        ? h("div", { class: "picks" }, items.map((item) => h("label", { class: "pick" }, h("input", { type: "checkbox", name, value: item.name ?? item, checked: had[name].includes(item.name ?? item) }), draw(item))))
        : h("small", {}, none)
    );
  // One or none can be picked. Where there is nothing to pick, nothing is asked.
  const one = (name, label, items) =>
    items.length > 0 &&
    h("label", {}, h("span", {}, label), h("select", { name }, h("option", { value: "" }, "None"), items.map((item) => h("option", { value: item, selected: item === had[name] }, item))));
  const submit = h("button", { type: "submit", class: "primary" }, feature ? "Save" : "Create");
  const el = h(
    "form",
    {
      class: "requirement-form",
      onsubmit: async (e) => {
        e.preventDefault();
        const data = new FormData(el);
        const body = {
          title: data.get("title"),
          body: data.get("body"),
          assignees: data.getAll("assignees"),
          labels: data.getAll("labels"),
          // What cannot be picked here stays as it is.
          type: data.has("type") ? data.get("type") : had.type || "",
          priority: data.has("priority") ? data.get("priority") : had.priority || "",
          done: data.has("done"),
          epic: epic?.id ?? "",
          asEpic: Boolean(asEpic),
        };
        submit.disabled = true;
        try {
          const at = `/api/projects/${projectId}/issues`;
          const updated = feature ? await api("PATCH", `${at}/${feature.id}`, body) : await api("POST", at, body);
          state.projects = state.projects.map((p) => (p.id === updated.id ? updated : p));
          dialog.close();
          render();
        } catch (err) {
          error.textContent = err.message;
          error.hidden = false;
        }
        submit.disabled = false;
      },
    },
    h("h2", {}, feature ? ["Requirement", h("span", { class: "item-ref" }, feature.ref)] : asEpic ? "New epic" : epic ? ["New requirement in ", epic.title, h("span", { class: "item-ref" }, epic.ref)] : "New requirement"),
    h("label", {}, h("span", {}, "Title"), h("input", { name: "title", value: feature?.title, placeholder: asEpic ? "Gift cards" : "Pay with a gift card at checkout", required: true, autocomplete: "off" })),
    // How well it serves the purpose, as Claude last said. It is said again
    // when the requirement is changed.
    feature && fitEl(feature, project()) &&
      h(
        "p",
        { class: "fit-note" },
        fitEl(feature, project()),
        (() => {
          const fit = project().fits?.[feature.ref];
          return fit ? h("span", {}, h("b", {}, `Purpose: ${fit.score} of 10, ${FIT_WORD[fitLevel(fit.score)]}. `), fit.why) : h("span", {}, "Claude is holding it against the purpose.");
        })()
      ),
    h("label", {}, h("span", {}, "Description"), h("textarea", { name: "body", rows: feature ? "8" : "5", placeholder: "What is needed, and how to tell that it is done." }, feature?.body)),
    picks("assignees", "Assignees", options.assignees, (name) => name, "Nobody can be assigned to it."),
    picks("labels", "Labels", options.labels, labelEl, "The repository has no labels."),
    h("div", { class: "form-pair" }, one("type", "Type", options.types), one("priority", "Priority", options.priorities)),
    feature &&
      h("label", { class: "pick done-pick" }, h("input", { type: "checkbox", name: "done", checked: feature.status === "done" }), h("span", {}, "Done: the issue is closed")),
    h(
      "p",
      { class: "form-note" },
      `It ${feature ? "is" : "becomes"} an issue in ${project().repo}${state.demo ? "" : " on GitHub"}`,
      asEpic ? ", and the requirements written under it become its sub-issues." : epic ? `, as a sub-issue of ${epic.ref}.` : "."
    ),
    error,
    h("div", { class: "form-buttons" }, h("button", { type: "button", onclick: () => dialog.close() }, "Cancel"), submit)
  );
  dialog.classList.add("wide");
  dialog.replaceChildren(el);
  dialog.showModal();
  el.elements.title.focus();
}

// openIntake takes a requirement in through a dialogue with Claude, who knows
// the project's purpose, its documents and its backlog. It ends in a ticket
// that is read, changed and added here.
async function openIntake() {
  const dialog = document.getElementById("dialog");
  const projectId = state.projectId;
  let options;
  try {
    options = await api("GET", `/api/projects/${projectId}/issue-options`);
  } catch (err) {
    return toast(err.message);
  }
  const refs = (p) => new Set(p.epics.flatMap((e) => [e.ref, ...e.features.map((f) => f.ref)]));
  const chat = sprintlessIntake({
    types: options.types,
    name: (state.user || "").split(/[\s-]/)[0],
    onClose: () => dialog.close(),
    ask: (turns, edited) => api("POST", `/api/projects/${projectId}/intake`, { turns, edited }, false),
    create: async (ticket) => {
      const before = refs(state.projects.find((p) => p.id === projectId));
      const updated = await api("POST", `/api/projects/${projectId}/issues`, { title: ticket.title, body: ticket.body, type: ticket.type, assignees: [], labels: [], priority: "", epic: "", asEpic: false }, false);
      state.projects = state.projects.map((p) => (p.id === updated.id ? updated : p));
      render();
      return { ref: [...refs(updated)].find((ref) => ref && !before.has(ref)) };
    },
  });
  dialog.classList.remove("wide");
  dialog.replaceChildren(
    h(
      "div",
      { class: "intake-dialog" },
      h(
        "h2",
        {},
        "New requirement, with Claude",
        h(
          "span",
          { class: "intake-dialog-links" },
          h("button", { type: "button", title: "Fill in the form yourself, without Claude", onclick: () => openRequirementForm() }, "Write it yourself"),
          h("button", { type: "button", onclick: () => dialog.close() }, "Close")
        )
      ),
      chat
    )
  );
  dialog.showModal();
  chat.querySelector("textarea").focus();
}

// ---- The widget ----

// The key of a project's widget, right after it was made: it is shown this
// once, until the page is left.
let widgetKey = null;
// The portal's key, right after it was made, in the same way.
let portalKey = null;

// widgetEl is how another website takes requirements for the project from
// its own users: which websites, whether it is on, and its key.
function widgetEl(p) {
  const w = p.widget ?? { open: false, origins: [] };
  const admin = state.me.admin;
  const head = h("h2", {}, "Widget", h("span", { class: `widget-state ${w.open ? "open" : "closed"}` }, w.open ? "On" : "Off"));
  const about = h(
    "p",
    { class: "hint" },
    "Lets the users of another website, such as a customer portal, describe a bug or a wish to Claude and add it to this project's backlog, in a frame on that website. Nobody signs in to Sprintless for it: the website's server holds a key, and asks Sprintless for a session for each person."
  );
  if (!admin) {
    return h("section", { class: "widget-settings" }, head, about, h("p", { class: "muted" }, w.open ? `It is shown on ${w.origins.join(", ")}. Only an administrator can change it.` : "Only an administrator can turn it on."));
  }
  const origins = h("textarea", { rows: String(Math.max(2, w.origins.length + 1)), placeholder: "https://my.example.com", spellcheck: "false" }, w.origins.join("\n"));
  const send = async (change, done) => {
    try {
      const got = await api("PUT", `/api/projects/${p.id}/widget`, { open: w.open, renew: false, ...change, origins: origins.value.split(/[\s,]+/).filter(Boolean) });
      if (got.key) widgetKey = { projectId: p.id, key: got.key };
      state.projects = state.projects.map((x) => (x.id === got.project.id ? got.project : x));
      render();
      good(done);
    } catch (err) {
      toast(err.message);
    }
  };
  const key = widgetKey?.projectId === p.id ? widgetKey.key : null;
  return h(
    "section",
    { class: "widget-settings" },
    head,
    about,
    h("label", {}, h("span", {}, "Websites that may show it, one on each line"), origins),
    h(
      "p",
      { class: "form-note" },
      "Claude answers from the project's purpose, its README and what is under docs/, and the titles and first lines of its requirements. It is told to keep them to itself, but take it that what Claude is given can come out in a conversation. Claude is paid for with the server's Anthropic key: a project's widget gives at most 600 answers and takes at most 100 requirements a day."
    ),
    h(
      "div",
      { class: "form-buttons" },
      w.open
        ? [
            h("button", { type: "button", class: "primary", onclick: () => send({}, "The widget's websites are saved.") }, "Save"),
            h("button", { type: "button", onclick: () => send({ open: false }, "The widget is off. Nobody gets in through it.") }, "Turn the widget off"),
          ]
        : h("button", { type: "button", class: "primary", onclick: () => send({ open: true }, w.keyEnd ? "The widget is on." : "The widget is on, and its key is made.") }, w.keyEnd ? "Turn the widget on" : "Create the widget key"),
      w.keyEnd &&
        h(
          "button",
          {
            type: "button",
            title: "The key there is stops working, and so does every session made with it",
            onclick: () => confirm("Make a new key? The one there is stops working at once, and the website that shows the widget needs the new one.") && send({ renew: true }, "A new key is made."),
          },
          "New key"
        )
    ),
    key
      ? h(
          "div",
          { class: "widget-key" },
          h("div", {}, h("b", {}, "The key. "), "It is shown this once: put it where the website's server keeps its secrets, and nowhere a browser can read it."),
          h("code", {}, key),
          h("button", { type: "button", onclick: () => navigator.clipboard.writeText(key).then(() => good("The key is copied.")) }, "Copy")
        )
      : w.keyEnd && h("p", { class: "muted" }, `Its key ends in …${w.keyEnd}. It cannot be read again; make a new one if it is lost.`),
    w.keyEnd &&
      h(
        "details",
        {},
        h("summary", {}, "How a website shows it"),
        h("p", { class: "form-note" }, "The website's server asks for a session for the person who is signed in there, and puts the address it gets back in a frame. A session holds for two hours."),
        h(
          "pre",
          { class: "widget-how" },
          `POST ${location.origin}/api/widget/sessions
Authorization: Bearer <the key>
Content-Type: application/json

{"user": {"id": "42", "name": "Ada Lovelace", "email": "ada@example.com"}, "lang": "en"}

→ {"url": "${location.origin}/widget?project=${p.id}#…", "expires": "…"}

<iframe src="<the url>" title="Tell us what you found"></iframe>`
        )
      )
  );
}

function select(id) {
  state.itemId = state.itemId === id ? null : id;
  render();
}

// ---- Addresses ----
//
// A project has its own address: /webshop, and /webshop/requirements for its
// other view.

const address = (projectId, tab) => (projectId ? `/${projectId}${tab === "pipeline" ? "" : `/${tab}`}` : "/");

function readAddress() {
  const [first, second] = location.pathname.split("/").filter(Boolean);
  // No repository is called "-", so pages of Sprintless itself live under it.
  state.page = first === "-" ? second : null;
  state.projectId = first && first !== "-" ? first : null;
  state.tab = second in TABS || second === "coder" || second === "settings" ? second : "pipeline";
}

// go opens a project, or the front page when there is none to open.
function go(projectId, tab = "pipeline", itemId = null) {
  state.page = null;
  state.projectId = projectId;
  state.tab = tab;
  state.itemId = itemId;
  history.pushState(null, "", address(projectId, tab));
  render();
}

function goPage(page) {
  state.page = page;
  state.projectId = null;
  history.pushState(null, "", `/-/${page}`);
  render();
}

// A project is only shown to people with access to its repository.
const visible = () => state.projects.filter((p) => p.members.includes(state.user));

// ---- Who you are ----

// showSignIn replaces the page with the way in.
function showSignIn() {
  for (const el of document.querySelectorAll("main, .top-right, .project-tabs")) el.hidden = true;
  document.getElementById("signin-note").textContent = `For members of ${state.me.org} on GitHub.`;
  document.getElementById("signin").hidden = false;
}

// closeTab takes a project out of the top bar. Closing the one you are in
// opens the tab next to it, or the front page when it was the last.
function closeTab(id) {
  const at = state.open.indexOf(id);
  state.open = state.open.filter((x) => x !== id);
  save("sprintless.open", state.open);
  if (id === state.projectId) go(state.open[Math.min(at, state.open.length - 1)] ?? null);
  else renderTop();
}

// The top bar: the front page and the projects you have open, each as a tab,
// the way to open another, and who you are.
function renderTop() {
  const known = visible();
  const open = state.open.filter((id) => known.some((p) => p.id === id));
  if (known.some((p) => p.id === state.projectId) && !open.includes(state.projectId)) open.push(state.projectId);
  // Before the projects are read there is nothing to hold the list up against.
  if (state.projects.length) {
    state.open = open;
    save("sprintless.open", open);
  }
  // The front page always has the first tab, and it cannot be closed.
  const home = !state.page && !state.projectId;
  fill(
    document.getElementById("projects"),
    h(
      "div",
      { class: "project-tab project-tab-home", "aria-current": String(home) },
      h("button", { class: "project-tab-name", title: "Your tasks and all projects", onclick: () => home || go(null) }, "Home")
    ),
    open.map((id) => {
      const p = known.find((x) => x.id === id);
      const current = id === state.projectId;
      return h(
        "div",
        { class: "project-tab", "aria-current": String(current) },
        h("button", { class: "project-tab-name", title: p.name, onclick: () => current || go(id) }, p.name),
        h("button", { class: "project-tab-close", title: `Close ${p.name}`, "aria-label": `Close ${p.name}`, onclick: () => closeTab(id) }, "×")
      );
    }),
    h("button", { class: "project-tab-add", title: "Open or add a project", "aria-label": "Open or add a project", onclick: openAddProject }, "+")
  );
  fill(
    document.getElementById("me"),
    state.me.login && state.me.admin && h("button", { "aria-current": String(state.page === "administration"), onclick: () => goPage("administration") }, "Administration"),
    state.me.login && h("span", { class: "me-name" }, state.me.name),
    state.me.login &&
      h(
        "button",
        {
          onclick: async () => {
            await fetch("/auth/logout", { method: "POST" });
            location.href = "/";
          },
        },
        "Sign out"
      )
  );
}

// myTasks is what waits for you: every approval you can give, in the projects
// you can open, with the change it is for.
const myTasks = () =>
  visible().flatMap((p) =>
    p.items.flatMap((i) => i.checks.filter((c) => c.kind === "approval" && c.status !== "passed" && !c.later && mayApprove(c)).map((c) => ({ p, i, c })))
  );

// taskEl draws one of them: the change, where it waits and the way to approve it.
function taskEl({ p, i, c }) {
  const gate = gates(p).find((g) => g.id === i.gateId);
  // An approval can be given before the rest of the gate is met.
  const rest = i.checks.filter((x) => x.requirementId !== c.requirementId && x.status !== "passed");
  const approve = h(
    "button",
    {
      class: "primary",
      onclick: async () => {
        approve.disabled = true;
        try {
          const updated = await api("POST", `/api/projects/${p.id}/items/${i.id}/approvals`, { requirementId: c.requirementId });
          state.projects = state.projects.map((x) => (x.id === updated.id ? updated : x));
          good(`You approved “${i.title}”.`);
        } catch (err) {
          toast(err.message);
        }
        render();
      },
    },
    "Approve"
  );
  return h(
    "div",
    { class: "my-task" },
    h(
      "button",
      { class: "my-task-open", title: "Show it in the pipeline", onclick: () => go(p.id, "pipeline", i.id) },
      h("span", { class: "my-task-title" }, h("b", { class: "card-kind approval" }, kindIcon("approval")), i.title, h("span", { class: "item-ref" }, i.ref)),
      h("span", { class: "muted" }, [p.name, gate?.name, i.owner && `by ${i.owner}`].filter(Boolean).join(" · ")),
      i.about && h("span", { class: "my-task-about" }, i.about),
      h(
        "span",
        { class: "my-task-rest" },
        `${c.name}: asked of ${c.user === state.user ? "you" : approver(c)}`,
        rest.length > 0 ? ` · Not met yet: ${rest.map((x) => x.name).join(", ")}` : i.draft ? " · A draft, so it waits until it is marked ready" : " · Everything else is met"
      )
    ),
    previewButton(p, i, c, "my-task-preview"),
    approve
  );
}

// readReadmes asks for the start of each project's README, once for the
// projects there are, and draws the front page again when they are here.
async function readReadmes(projects) {
  const key = projects.map((p) => p.id).join("\n");
  if (!key || key === state.readmesOf) return;
  state.readmesOf = key;
  try {
    state.readmes = await api("GET", "/api/readmes", undefined, false);
  } catch {
    // The projects can be opened without their pictures.
    return;
  }
  if (!state.page && !state.projectId) renderFront();
}

// shotEl is the picture on a project's card: its website as a preview of
// one of its changes last showed it. Until there has been a preview, it is
// the start of its README, drawn small like a page seen from a distance, and
// a project without one gets its first letter. It is only to look at, so
// nothing in it can be reached.
function shotEl(p) {
  const taken = state.shown?.shots?.[p.id];
  if (taken) {
    return h(
      "span",
      { class: "project-shot taken", "aria-hidden": "true" },
      h("img", { src: `/api/projects/${encodeURIComponent(p.id)}/shot?v=${taken}`, alt: "", loading: "lazy", width: 1280, height: 800 })
    );
  }
  const text = (state.readmes?.[p.id] ?? "")
    // A line that is only HTML, as badges and centred logos are, draws as noise.
    .replace(/<!--[\s\S]*?-->/g, "")
    .replace(/^[ \t]*(?:<[^>\n]+>[ \t]*)+$/gm, "");
  return h(
    "span",
    { class: "project-shot", "aria-hidden": "true", inert: true },
    text.trim()
      ? h("div", { class: "readme project-shot-page" }, markdown(text))
      : h("span", { class: "project-shot-none" }, state.readmes ? p.name.trim().slice(0, 1).toUpperCase() : "")
  );
}

// The front page: what waits for you, then the projects you can open and
// the way to add one.
// hide takes a project off the front page, in this browser only. It is
// still a project, and comes back the next time it is opened.
function hide(id, hidden = true) {
  state.hidden = state.hidden.filter((x) => x !== id);
  if (hidden) state.hidden.push(id);
  save("sprintless.hidden", state.hidden);
}

function renderFront() {
  const all = visible();
  const projects = all.filter((p) => !state.hidden.includes(p.id));
  const hidden = all.length - projects.length;
  readReadmes(all);
  const tasks = myTasks();
  const add = can.add() && h("button", { class: "primary", onclick: openAddProject }, "Add a project");
  // Only what is there is put on the page: replaceChildren writes false out.
  const parts = [
    h(
      "div",
      { class: "hero" },
      h("img", { class: "hero-slogan", src: "/slogan.webp", width: 684, height: 444, alt: "Gates over sprints. Human judgment where it matters, over rituals on a calendar." }),
      h("img", { class: "hero-track", src: "/track.webp", width: 1500, height: 681, alt: "" })
    ),
    h("div", { class: "section-head" }, h("h1", {}, "Your tasks"), tasks.length > 0 && h("span", { class: "task-count" }, String(tasks.length))),
    tasks.length
      ? h("div", { class: "my-tasks" }, tasks.map(taskEl))
      : h("p", { class: "no-tasks" }, "Nothing is waiting for you. A change that needs your approval shows up here."),
    h("div", { class: "section-head projects-head" }, h("h1", {}, "Projects"), all.length > 0 && add),
    projects.length
      ? h(
          "div",
          { class: "project-cards" },
          projects.map((p) =>
            h(
              "div",
              { class: "project-card-wrap" },
              h(
                "button",
                { class: "project-card", onclick: () => go(p.id) },
                shotEl(p),
                h(
                  "span",
                  { class: "project-card-text" },
                  h("span", { class: "project-card-name" }, p.name),
                  h("span", { class: "muted" }, p.repo),
                  p.missing.length > 0 && h("span", { class: "not-ready-mark" }, "Not ready for Sprintless yet")
                )
              ),
              h(
                "button",
                {
                  class: "project-card-hide",
                  title: `Take ${p.name} off this list. It comes back when you open it again`,
                  "aria-label": `Take ${p.name} off this list`,
                  onclick: () => {
                    hide(p.id);
                    renderFront();
                  },
                },
                "×"
              )
            )
          )
        )
      : hidden
        ? null
        : h(
          "div",
          { class: "empty" },
          h("p", {}, "No project has been added to Sprintless yet."),
          can.add()
            ? h("p", { class: "muted" }, "Add a repository the organization already has, or start a new one from a template.")
            : h("p", { class: "muted" }, "An administrator adds them. You see the ones whose repository you have access to on GitHub."),
          add
        ),
    hidden > 0 &&
      h(
        "p",
        { class: "hidden-projects muted" },
        hidden === 1 ? "1 project is off this list. " : `${hidden} projects are off this list. `,
        h(
          "button",
          {
            class: "linklike",
            onclick: () => {
              state.hidden = [];
              save("sprintless.hidden", []);
              renderFront();
            },
          },
          hidden === 1 ? "Show it" : "Show them"
        ),
        ", or open one with the + in the top bar."
      )
  ].filter(Boolean);
  document.getElementById("front").replaceChildren(...parts);
}

// A project whose Makefile lacks one of the commands cannot be worked on yet.
function renderNotReady(p) {
  fill(
    document.getElementById("not-ready"),
    h("h2", {}, `${p.name} is not ready for Sprintless yet`),
    h(
      "p",
      {},
      "Every project answers to the same make commands, so a developer's machine, this server and GitHub all run it the same way. The Makefile on the main branch of ",
      h("b", {}, p.repo),
      " lacks some of them:"
    ),
    h(
      "ul",
      { class: "contract" },
      CONTRACT.map(([id, command, what]) =>
        h(
          "li",
          { class: p.missing.includes(id) ? "lacking" : "there" },
          h("span", { class: "contract-mark" }, p.missing.includes(id) ? "Missing" : "There"),
          h("code", {}, command),
          h("span", { class: "muted" }, what)
        )
      )
    ),
    h("p", { class: "muted" }, "Add them to the Makefile and merge it. Sprintless looks again by itself and opens the project when they are all there."),
    compatibilityEl(p)
  );
}

// ---- Making a project ready, with Claude ----
//
// Claude reads the repository and suggests the files to add or change. Whoever
// may work on the project reads the suggestion, and approving it commits it.

// What is suggested for the project that is open. The box is kept between
// redraws of the page, so what is typed in it stays.
const compat = { projectId: null, job: null, drawn: null, timer: null, box: null, note: "", asked: 0 };
const mayMakeReady = () => !state.demo && has("developer", "devops");

function compatibilityEl(p) {
  if (!mayMakeReady()) return null;
  compat.box ??= h("section", { class: "compat" });
  if (compat.projectId !== p.id) {
    Object.assign(compat, { projectId: p.id, job: null, drawn: null, note: "" });
    askCompatibility(p.id);
  } else if (compat.job?.state !== "working" && Date.now() - compat.asked > 5000) {
    // Someone else may have asked in the meantime.
    askCompatibility(p.id);
  }
  drawCompatibility();
  return compat.box;
}

// askCompatibility fetches what is suggested, and again in a while as long
// as Claude is at it and the project is still the one looked at.
async function askCompatibility(id) {
  clearTimeout(compat.timer);
  compat.asked = Date.now();
  try {
    const job = await api("GET", `/api/projects/${id}/compatibility`, undefined, false);
    if (compat.projectId !== id) return;
    compat.job = job;
  } catch {
    // The next round will tell.
  }
  if (compat.projectId !== id) return;
  drawCompatibility();
  const open = state.projectId === id && project()?.missing.length > 0;
  if (open && compat.job?.state === "working") compat.timer = setTimeout(() => askCompatibility(id), 1500);
  else if (!open) compat.projectId = null;
}

// lineDiff tells what became of each line of a file: kept, added or removed.
function lineDiff(before, after) {
  const a = before === "" ? [] : before.replace(/\n$/, "").split("\n");
  const b = after === "" ? [] : after.replace(/\n$/, "").split("\n");
  // Two long files are shown as one taken out and one put in.
  if (a.length * b.length > 4_000_000) return [...a.map((text) => ["-", text]), ...b.map((text) => ["+", text])];
  const w = b.length + 1;
  const lcs = new Uint32Array((a.length + 1) * w);
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      lcs[i * w + j] = a[i] === b[j] ? lcs[(i + 1) * w + j + 1] + 1 : Math.max(lcs[(i + 1) * w + j], lcs[i * w + j + 1]);
    }
  }
  const out = [];
  let i = 0;
  let j = 0;
  while (i < a.length || j < b.length) {
    if (i < a.length && j < b.length && a[i] === b[j]) {
      out.push([" ", a[i++]]);
      j++;
    } else if (i < a.length && (j === b.length || lcs[(i + 1) * w + j] >= lcs[i * w + j + 1])) out.push(["-", a[i++]]);
    else out.push(["+", b[j++]]);
  }
  return out;
}

// diffEl shows a file as it would be: what is added and removed, with a few
// lines around it. A new file is shown whole.
function diffEl(file) {
  const lines = lineDiff(file.before, file.after);
  const near = 3;
  const shown = lines.map(() => file.new);
  lines.forEach(([kind], at) => {
    if (kind === " ") return;
    for (let k = Math.max(0, at - near); k <= Math.min(lines.length - 1, at + near); k++) shown[k] = true;
  });
  const rows = [];
  let skipped = 0;
  const gap = () => {
    if (skipped) rows.push(h("span", { class: "diff-gap" }, `${skipped} ${skipped === 1 ? "line" : "lines"} as before\n`));
    skipped = 0;
  };
  lines.forEach(([kind, text], at) => {
    if (!shown[at]) return skipped++;
    gap();
    rows.push(h("span", { class: kind === "+" ? "diff-add" : kind === "-" ? "diff-del" : "diff-same" }, `${kind} ${text}\n`));
  });
  gap();
  return h("pre", { class: "diff" }, rows);
}

function drawCompatibility() {
  const p = state.projects.find((x) => x.id === compat.projectId);
  if (!p || !compat.box) return;
  const job = compat.job ?? { state: "none" };
  const hasKey = Boolean(state.info?.coder?.claude);
  // Only redrawn when something is different, so nothing typed is lost.
  const drawn = JSON.stringify([p.id, job, hasKey]);
  if (drawn === compat.drawn) return;
  compat.drawn = drawn;

  const send = async (method, path, body, wait) => {
    const done = wait && loading(wait);
    try {
      return await api(method, `/api/projects/${p.id}/compatibility${path}`, body, false);
    } catch (err) {
      toast(err.message);
      return null;
    } finally {
      done?.();
    }
  };
  const ask = async () => {
    const job = await send("POST", "", { note: compat.note });
    if (!job) return;
    compat.job = job;
    drawCompatibility();
    askCompatibility(p.id);
  };
  const note = (label) =>
    h(
      "label",
      { class: "compat-note" },
      h("span", {}, label),
      h("textarea", { rows: "2", placeholder: "Such as: it is deployed as a Docker image, or the tests need a database", oninput: (e) => (compat.note = e.target.value) }, compat.note)
    );
  const head = h("h3", {}, "Let Claude add what is missing");

  if (job.state === "working") {
    return fill(
      compat.box,
      head,
      h("p", { class: "compat-working", role: "status" }, h("span", { class: "compat-spinner", "aria-hidden": "true" }), `${job.step || "Claude is at it"}…`),
      h("p", { class: "muted" }, `${job.by ? `${job.by} asked. ` : ""}This takes a minute or two. Nothing is changed in the repository until someone approves what Claude suggests.`),
      h("div", { class: "form-buttons" }, h("button", { type: "button", onclick: async () => (await send("DELETE", "")) && askCompatibility(p.id) }, "Stop"))
    );
  }

  if (job.state === "ready") {
    const s = job.suggestion;
    const approve = h(
      "button",
      {
        type: "button",
        class: "primary",
        onclick: async () => {
          approve.disabled = true;
          const updated = await send("POST", "/approve", { commit: s.commit }, "Committing to the main branch…");
          approve.disabled = false;
          if (!updated) return;
          state.projects = state.projects.map((x) => (x.id === updated.id ? updated : x));
          compat.projectId = null;
          render();
          if (updated.missing.length === 0) good(`${updated.name} is ready for Sprintless.`);
          else toast(`It is committed, but ${updated.name} still lacks: ${updated.missing.join(", ")}.`);
        },
      },
      "Approve and commit to main"
    );
    return fill(
      compat.box,
      h("h3", {}, "What Claude suggests"),
      h("p", {}, s.summary),
      s.notes.length > 0 && h("div", { class: "compat-notes" }, h("b", {}, "Before you approve"), h("ul", {}, s.notes.map((n) => h("li", {}, n)))),
      s.files.map((f) =>
        h(
          "details",
          { class: "compat-file", open: "" },
          h("summary", {}, pill(f.new ? "passed" : "waiting", f.new ? "New" : "Changed"), h("code", {}, f.path), h("span", { class: "muted" }, f.why)),
          diffEl(f)
        )
      ),
      h(
        "p",
        { class: "muted" },
        `Approving makes one commit with ${s.files.length === 1 ? "this file" : `these ${s.files.length} files`} on the main branch of ${p.repo}. Nothing has been run: the project's own checks run from then on, starting with whether it works from zero.`
      ),
      note("Not quite right? Say what to do differently and ask again"),
      h(
        "div",
        { class: "form-buttons" },
        h("button", { type: "button", onclick: async () => (await send("DELETE", "")) && askCompatibility(p.id) }, "Discard"),
        h("button", { type: "button", onclick: ask }, "Ask again"),
        approve
      )
    );
  }

  fill(
    compat.box,
    head,
    h("p", {}, "Claude reads the repository and suggests a Makefile, and what else is needed, that wraps what the project already has. You read the suggestion, and nothing is committed until you approve it."),
    job.state === "failed" && h("p", { class: "form-error", role: "alert" }, `It did not work out: ${job.error}`),
    hasKey ? note("Anything Claude should know? (optional)") : h("p", { class: "muted" }, "For this, an administrator sets an Anthropic key under Administration."),
    hasKey && h("div", { class: "form-buttons" }, h("button", { type: "button", class: "primary", onclick: ask }, job.state === "failed" ? "Try again" : "Suggest what is needed"))
  );
}

function render() {
  renderTop();
  const p = project();
  const front = !state.page && !state.projectId;
  const admin = state.page === "administration" && state.me.login && state.me.admin;
  const allowed = Boolean(p) && p.members.includes(state.user);
  const ready = allowed && p.missing.length === 0;
  // A project's settings are there whether it is ready or not.
  const settings = allowed && state.tab === "settings";
  // Opening a project puts it back on the front page.
  if (allowed && state.hidden.includes(p.id)) hide(p.id, false);

  document.getElementById("front").hidden = !front;
  document.getElementById("administration").hidden = !admin;
  document.getElementById("project-head").hidden = !allowed;
  document.getElementById("not-ready").hidden = !allowed || ready || settings;
  document.getElementById("tabs").hidden = !ready;
  document.getElementById("view-settings").hidden = !settings;
  for (const id of [...Object.keys(TABS), "coder"]) document.getElementById(`view-${id}`).hidden = !ready || id !== state.tab;
  // The Coder fills the window, and listens to one project at a time.
  document.body.classList.toggle("in-coder", ready && state.tab === "coder");
  if (coder.key && coder.key.split("\n")[0] !== (ready ? p.id : null)) listen(null);
  const denied = document.getElementById("denied");
  denied.hidden = front || admin || allowed;
  if (front) return renderFront();
  if (admin) return renderAdministration();
  if (!allowed) {
    denied.textContent = state.page ? "There is no page at this address." : "There is no project at this address, or you have no access to its repository on GitHub.";
    return;
  }

  document.getElementById("project-name").textContent = p.name;
  document.getElementById("project-repo").textContent = p.repo;
  const updated = document.getElementById("template-updated");
  updated.hidden = !p.templateUpdated;
  updated.textContent = "The template has been updated since this project got it";
  updated.onclick = () => openTemplateUpdate(p);
  // The gear opens the settings, and from there it leads back.
  const gear = document.getElementById("project-settings");
  gear.replaceChildren(kindIcon("gear"));
  gear.setAttribute("aria-current", String(settings));
  gear.onclick = () => go(p.id, settings ? "pipeline" : "settings");
  if (!ready) return settings ? renderProjectSettings(p) : renderNotReady(p);
  document.getElementById("tabs").replaceChildren(
    ...Object.entries(TABS).map(([id, label]) => h("button", { "aria-current": String(id === state.tab), onclick: () => go(p.id, id) }, label)),
    // The Coder stands apart from the views: it is where the project is worked on.
    can.start() &&
      h("button", { class: "coder-tab", "aria-current": String(state.tab === "coder"), title: "Edit the project's code, with a preview and Claude", onclick: () => go(p.id, "coder") }, coderIcon(), "Coder")
  );
  if (settings) return renderProjectSettings(p);
  if (state.tab === "coder") return renderCoder(p);
  if (state.tab === "requirements") return renderRequirements(p);
  // Only those who may change the pipeline get the tools for it.
  for (const el of document.querySelectorAll("[data-add]")) el.hidden = !can.pipeline();
  document.querySelector(".tray-hint").hidden = !can.local();
  renderPipeline(p);
}

async function start() {
  try {
    state.me = await api("GET", "/api/me");
    if (state.me.login && !state.me.name) return showSignIn();
    let info;
    [state.projects, state.people, info] = await Promise.all([api("GET", "/api/projects"), api("GET", "/api/people"), api("GET", "/api/info")]);
    // Where the changes that are submitted run. The page is there without it.
    state.shown = await api("GET", "/api/previews", undefined, false).catch(() => ({}));
    // On a real GitHub organization nothing is made up.
    state.demo = info.demo;
    state.copiesSecrets = info.copiesSecrets;
    state.info = info;
    document.querySelector(".demo").hidden = !info.demo;
    state.user = state.me.login ? state.me.name : (state.people[0]?.name ?? null);
    // You always arrive at the front page, unless the address names a project.
    readAddress();
    render();
  } catch (err) {
    toast(err.message);
  }
}

// ---- A project's settings ----

// The ways a project is taken out of Sprintless, the mildest first: what the
// button says, what it does, and what whoever asks is told before and after.
const REMOVALS = [
  {
    how: "remove",
    button: "Remove from Sprintless",
    about: "Takes the project out of Sprintless and nothing else. The repository on GitHub is left exactly as it is.",
    title: (p) => `Remove ${p.name} from Sprintless?`,
    does: (p) => [
      h("p", { class: "form-note" }, "Nothing is changed in ", h("b", {}, p.repo), " on GitHub: its code, its Makefile and workflows, its branches, pull requests and issues all stay as they are."),
      h(
        "p",
        { class: "form-warning" },
        "Sprintless stops working on it. The tests, AI reviews and approvals of its pipeline no longer run, nothing is released to its environments, and its changes are no longer shown in a preview."
      ),
      h(
        "p",
        { class: "form-note" },
        "What only Sprintless holds goes with it: the pipeline, the changes in it and their results, the release log and the secrets of its environments. The project can be added again, and then starts with a new pipeline."
      ),
    ],
    send: (p) => api("DELETE", `/api/projects/${encodeURIComponent(p.id)}`),
    done: (p) => `${p.name} is out of Sprintless. Its repository is as it was.`,
  },
  {
    how: "archive",
    button: "Archive",
    about: "Archives the repository on GitHub, where it is kept but can no longer be changed, and takes the project out of Sprintless.",
    title: (p) => `Archive ${p.name}?`,
    does: (p) => [
      h("p", { class: "form-note" }, h("b", {}, p.repo), " is archived on GitHub: everything in it is kept and can be read, and nothing can be pushed, merged or written until someone unarchives it there."),
      h("p", { class: "form-warning" }, "The project goes out of Sprintless, with its pipeline, the changes in it and their results, the release log and the secrets of its environments. Nothing runs for it any more."),
    ],
    send: (p) => api("POST", `/api/projects/${encodeURIComponent(p.id)}/archive`),
    done: (p) => `${p.name} is archived on GitHub and out of Sprintless.`,
  },
  {
    how: "delete",
    button: "Delete",
    about: "Deletes the repository on GitHub with everything in it, and takes the project out of Sprintless. It cannot be undone.",
    title: (p) => `Delete ${p.name}?`,
    typed: true,
    does: (p) => [
      h(
        "p",
        { class: "form-warning" },
        h("b", {}, p.repo),
        " is deleted on GitHub: its code and history, its branches, pull requests and issues. Sprintless cannot bring it back, and neither can anyone else once GitHub has let go of it."
      ),
      h("p", { class: "form-note" }, "The project goes out of Sprintless too, with its pipeline, the changes in it, the release log and the secrets of its environments."),
    ],
    send: (p, name) => api("POST", `/api/projects/${encodeURIComponent(p.id)}/delete`, { name }),
    done: (p) => `${p.name} is deleted on GitHub and out of Sprintless.`,
  },
];

const environmentsOf = (p) => p.steps.filter((s) => s.kind === "environment" && (s.branch || s.site || s.subsite));

// openRemoveProject asks before a project is removed, archived or deleted,
// and says what goes and what stays. Deleting takes typing the name.
function openRemoveProject(p, removal) {
  const dialog = document.getElementById("dialog");
  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const typed = removal.typed && h("input", { name: "name", autocomplete: "off", spellcheck: "false", required: true });
  const submit = h("button", { type: "submit", class: "danger", disabled: Boolean(typed) }, removal.button);
  typed?.addEventListener("input", () => (submit.disabled = typed.value !== p.id));
  const hosted = environmentsOf(p).filter((s) => s.site || s.subsite);
  const el = h(
    "form",
    {
      class: "delete-form",
      onsubmit: async (e) => {
        e.preventDefault();
        submit.disabled = true;
        error.hidden = true;
        try {
          await removal.send(p, typed?.value);
        } catch (err) {
          error.textContent = err.message;
          error.hidden = false;
          submit.disabled = false;
          return;
        }
        state.projects = state.projects.filter((x) => x.id !== p.id);
        state.open = state.open.filter((id) => id !== p.id);
        save("sprintless.open", state.open);
        dialog.close();
        good(removal.done(p));
        // From its own settings there is nowhere to stay.
        go(null);
      },
    },
    h("h2", {}, removal.title(p)),
    removal.does(p),
    hosted.length > 0 &&
      h("p", { class: "form-note" }, `On Netlify, ${hosted.map((s) => s.site?.name ?? s.name).join(", ")} ${hosted.length > 1 ? "are" : "is"} left as ${hosted.length > 1 ? "they are" : "it is"}.`),
    typed && h("label", {}, h("span", {}, "Type ", h("b", {}, p.id), " to delete it"), typed),
    error,
    h("div", { class: "form-buttons" }, h("button", { type: "button", onclick: () => dialog.close() }, "Cancel"), submit)
  );
  dialog.classList.remove("wide");
  dialog.replaceChildren(el);
  dialog.showModal();
  (typed || el.querySelector("button[type=button]")).focus();
}

const repoLink = (p) => (state.demo ? p.repo : h("a", { href: `https://github.com/${p.repo}`, target: "_blank", rel: "noopener" }, p.repo));

// renderProjectSettings draws what there is to know about a project, and the
// ways to take it out of Sprintless.
function renderProjectSettings(p) {
  const environments = environmentsOf(p);
  const local = p.steps.find((s) => s.kind === "environment" && s.id === "local");
  const checks = gates(p).flatMap((g) => g.requirements ?? []);
  const row = (name, value) => value != null && value !== false && value !== "" && [h("dt", {}, name), h("dd", {}, value)];
  fill(
    document.getElementById("view-settings"),
    h("h2", {}, "Settings"),
    h(
      "dl",
      { class: "facts" },
      row("Repository", repoLink(p)),
      row("State", p.missing.length ? "Not ready for Sprintless yet: its Makefile lacks some of the commands" : "Ready"),
      row("Added by", p.creator),
      row("Started from", p.template && [p.template, p.templateUpdated && h("span", { class: "muted" }, " · the template has been updated since")]),
      row("People with access", p.members.length ? p.members.join(", ") : "Nobody"),
      row(
        "Environments",
        environments.length
          ? h(
              "ul",
              { class: "fact-list" },
              environments.map((s) =>
                h("li", {}, s.name, s.branch && h("span", { class: "muted" }, ` · branch ${s.branch}`), s.url && [" · ", h("a", { href: link(s.url), target: "_blank", rel: "noopener" }, s.url)])
              )
            )
          : "None but the ones every project has"
      ),
      row("On a developer's machine", local?.url),
      row("Pipeline", `${gates(p).length} ${gates(p).length === 1 ? "gate" : "gates"} asking for ${checks.length} ${checks.length === 1 ? "thing" : "things"}, and ${p.items.length} ${p.items.length === 1 ? term() : `${term()}s`} in it`),
      row("Made of", p.tech?.length > 0 && p.tech.join(", "))
    ),
    widgetEl(p),
    h("h2", {}, "Taking the project out"),
    can.remove()
      ? h(
          "div",
          { class: "removals" },
          REMOVALS.map((r) =>
            h("div", { class: "removal" }, h("div", {}, h("b", {}, r.button), h("p", { class: "muted" }, r.about)), h("button", { class: "danger-quiet", onclick: () => openRemoveProject(p, r) }, r.button))
          )
        )
      : h("p", { class: "muted" }, state.demo ? "These projects are made up, so none can be removed." : "Only an administrator can remove, archive or delete a project.")
  );
}

// ---- Adding a project ----

// ---- A README, shown ----

// inline turns the `code`, **bold** and [links](…) in a line of Markdown into
// nodes. Everything is put in as text, so nothing a README holds is run.
function inline(text) {
  const out = [];
  let at = 0;
  for (const m of text.matchAll(/`([^`]+)`|\*\*([^*]+)\*\*|(!?)\[([^\]]*)\]\(([^)\s]+)[^)]*\)/g)) {
    out.push(text.slice(at, m.index));
    if (m[1] != null) out.push(h("code", {}, m[1]));
    else if (m[2] != null) out.push(h("strong", {}, m[2]));
    // A picture, or a link to somewhere in the repository, is only its words.
    else if (m[3] || !/^https?:\/\//.test(m[5])) out.push(m[4]);
    else out.push(h("a", { href: m[5], target: "_blank", rel: "noopener noreferrer" }, m[4]));
    at = m.index + m[0].length;
  }
  out.push(text.slice(at));
  return out;
}

// markdown shows the Markdown a README is usually written in: headings,
// paragraphs, lists, tables and code. What it does not know is shown as written.
function markdown(text) {
  const lines = text.replace(/\r/g, "").split("\n");
  const out = [];
  const cells = (line) => line.trim().replace(/^\||\|$/g, "").split("|").map((c) => c.trim());
  const listItem = /^\s*(?:[-*+]|\d+[.)])\s+(.*)$/;
  const indented = /^( {4}|\t)/;
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    let m;
    if (!line.trim()) {
      i++;
    } else if ((m = line.match(/^(```|~~~)/))) {
      const code = [];
      for (i++; i < lines.length && !lines[i].startsWith(m[1]); i++) code.push(lines[i]);
      i++;
      out.push(h("pre", {}, code.join("\n")));
    } else if ((m = line.match(/^(#{1,6})\s+(.*?)\s*#*$/))) {
      // The window has its own heading, so a README's start two steps down.
      out.push(h(`h${Math.min(6, m[1].length + 2)}`, {}, inline(m[2])));
      i++;
    } else if (/^\s*\|/.test(line) && /^\s*\|?[\s:|-]*-[\s:|-]*$/.test(lines[i + 1] ?? "")) {
      const head = cells(line);
      const rows = [];
      for (i += 2; i < lines.length && /^\s*\|/.test(lines[i]); i++) rows.push(cells(lines[i]));
      out.push(
        h(
          "table",
          {},
          h("thead", {}, h("tr", {}, head.map((c) => h("th", {}, inline(c))))),
          h("tbody", {}, rows.map((r) => h("tr", {}, r.map((c) => h("td", {}, inline(c))))))
        )
      );
    } else if (listItem.test(line)) {
      const items = [];
      for (; i < lines.length; i++) {
        const item = lines[i].match(listItem);
        if (item) items.push(item[1]);
        // A line set in under an item goes on with it.
        else if (lines[i].trim() && /^\s/.test(lines[i])) items[items.length - 1] += " " + lines[i].trim();
        else break;
      }
      out.push(h(/^\s*\d/.test(line) ? "ol" : "ul", {}, items.map((t) => h("li", {}, inline(t)))));
    } else if (indented.test(line)) {
      const code = [];
      for (; i < lines.length && (indented.test(lines[i]) || !lines[i].trim()); i++) code.push(lines[i].replace(indented, ""));
      out.push(h("pre", {}, code.join("\n").trimEnd()));
    } else {
      const words = [line.trim()];
      for (i++; i < lines.length && lines[i].trim() && !/^(#{1,6}\s|```|~~~|\s*\||\s*(?:[-*+]|\d+[.)])\s)/.test(lines[i]); i++) words.push(lines[i].trim());
      out.push(h("p", {}, inline(words.join(" "))));
    }
  }
  return out;
}

// headingOf is what a README calls its repository: its first heading.
function headingOf(readme) {
  const m = (readme ?? "").match(/^#\s+(.+?)\s*#*$/m);
  return m ? m[1].replace(/[`*]/g, "") : undefined;
}

// pickList is a list to choose one thing from, with a field that narrows it
// down. Each group is { label, items }, an item { name, title, about }: it is
// shown by its title when it has one. It tells onpick what is chosen, or null
// when the search has hidden it.
function pickList({ groups, chosen, placeholder, onpick, onenter }) {
  const list = h("div", { class: "pick-list", role: "listbox" });
  const search = h("input", { type: "search", class: "pick-search", placeholder, "aria-label": placeholder, autocomplete: "off", autofocus: true });
  let rows = []; // what is shown, in order, as [item, element]
  const choose = (item, scroll) => {
    chosen = item?.name;
    for (const [r, el] of rows) el.setAttribute("aria-selected", r.name === chosen ? "true" : "false");
    if (scroll) rows.find(([r]) => r.name === chosen)?.[1].scrollIntoView({ block: "nearest" });
    onpick(item ?? null);
  };
  const draw = () => {
    const words = search.value.toLowerCase().split(/\s+/).filter(Boolean);
    const matches = (r) => words.every((w) => `${r.name} ${r.title ?? ""} ${r.about ?? ""}`.toLowerCase().includes(w));
    rows = [];
    const shown = groups.map((g) => ({ ...g, items: g.items.filter(matches) })).filter((g) => g.items.length);
    fill(
      list,
      shown.length
        ? shown.map((g) => [
            g.label && h("div", { class: "pick-group" }, g.label),
            g.items.map((r) => {
              const el = h(
                "button",
                // The whole text is there for the pointer when a long one is cut short.
                { type: "button", class: "pick-row", role: "option", title: [r.title, r.name, r.about].filter(Boolean).join("\n"), onclick: () => choose(r), ondblclick: onenter },
                h("span", { class: "pick-name" }, r.title ?? r.name),
                r.about && h("span", { class: "pick-about" }, r.about)
              );
              rows.push([r, el]);
              return el;
            }),
          ])
        : h("p", { class: "pick-none" }, `Nothing matches “${search.value.trim()}”.`)
    );
    // What the search has hidden is no longer chosen.
    choose(rows.find(([r]) => r.name === chosen)?.[0]);
  };
  search.addEventListener("input", draw);
  search.addEventListener("keydown", (e) => {
    const at = rows.findIndex(([r]) => r.name === chosen);
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const next = rows[Math.max(0, Math.min(rows.length - 1, at + (e.key === "ArrowDown" ? 1 : -1)))];
      if (next) choose(next[0], true);
    } else if (e.key === "Enter" && at < 0) {
      // The first Enter takes the first one found; the next goes on with it.
      e.preventDefault();
      if (rows.length) choose(rows[0][0], true);
    }
  });
  draw();
  return h("div", { class: "pick-box" }, search, list);
}

// openAddProject opens a project that is there already, or makes a
// repository a project: one the organization already has, or a new one made
// from a template. Adding asks one thing on each page.
function openAddProject() {
  const dialog = document.getElementById("dialog");
  // The repositories are asked for right away and waited for when adding starts.
  let repos, templates;
  const asked = can.add() ? api("GET", "/api/repositories", undefined, false) : null;
  asked?.catch(() => {});
  const org = state.me.org ?? "the organization";
  // What has been answered so far; going back keeps it.
  const answer = { repository: null, template: null, name: "" };
  const cancel = () => h("button", { type: "button", onclick: () => dialog.close() }, "Cancel");
  const back = (page) => h("button", { type: "button", class: "back", onclick: () => show(page) }, "‹ Back");
  // A page has a heading, says how far along it is, and ends in its buttons.
  const page = (title, step, onsubmit, body, buttons) => {
    const error = h("p", { class: "form-error", role: "alert", hidden: true });
    const el = h(
      "form",
      {
        class: "add-project",
        onsubmit: async (e) => {
          e.preventDefault();
          error.hidden = true;
          try {
            await onsubmit();
          } catch (err) {
            error.textContent = err.message;
            error.hidden = false;
          }
        },
      },
      h("h2", {}, title, step && h("span", { class: "step" }, step)),
      body,
      error,
      h("div", { class: "form-buttons" }, buttons)
    );
    return el;
  };
  const show = (make) => {
    const el = make();
    dialog.replaceChildren(el);
    el.querySelector("[autofocus]")?.focus();
  };
  // add asks the server for the project and opens it.
  const add = async (button, busy, body) => {
    const label = button.textContent;
    button.disabled = true;
    button.textContent = busy;
    try {
      const added = await api("POST", "/api/projects", body);
      state.projects = [...state.projects, added];
      dialog.close();
      go(added.id);
    } catch (err) {
      button.disabled = false;
      button.textContent = label;
      throw err;
    }
  };

  const start = () => {
    const error = h("p", { class: "form-error", role: "alert", hidden: true });
    const way = (title, text, to) =>
      h(
        "button",
        {
          type: "button",
          class: "way",
          onclick: async () => {
            error.hidden = true;
            try {
              repos ??= await asked;
              // A template goes by what its README calls it, which says more
              // than the name of its repository.
              templates ??= repos.templates.map((r) => ({ ...r, title: headingOf(r.readme) }));
              show(to);
            } catch (err) {
              error.textContent = err.message;
              error.hidden = false;
            }
          },
        },
        h("span", {}, title),
        h("small", {}, text),
        h("span", { class: "way-arrow", "aria-hidden": "true" }, "›")
      );
    // The ones that are open have a tab already, so they are left out here.
    const projects = visible().filter((p) => !state.open.includes(p.id));
    return page("Projects", null, () => {}, [
      projects.length
        ? h(
            "div",
            { class: "project-rows" },
            projects.map((p) =>
              h(
                "button",
                {
                  type: "button",
                  class: "pick-row",
                  "aria-current": String(p.id === state.projectId),
                  onclick: () => {
                    dialog.close();
                    go(p.id);
                  },
                },
                h("span", { class: "pick-name" }, p.name),
                h("span", { class: "pick-about" }, p.repo)
              )
            )
          )
        : h("p", { class: "form-note" }, visible().length ? "No unopened projects." : "No projects yet."),
      can.add() && [
        h("div", { class: "form-label add-label" }, "Add a project"),
        way("A repository you already have", `Bring one of ${org}'s repositories under Sprintless.`, existing),
        way("A new one from a template", "Sprintless makes the repository on GitHub.", template),
        error,
      ],
    ], h("button", { type: "button", onclick: () => dialog.close() }, "Close"));
  };

  const existing = () => {
    if (!repos.available.length) {
      return page("Pick the repository", "Step 2 of 2", () => {}, h("p", { class: "form-note" }, `Every repository in ${org} is a project already.`), [back(start), cancel()]);
    }
    const submit = h("button", { type: "submit", class: "primary", disabled: !answer.repository }, "Add project");
    return page(
      "Pick the repository",
      "Step 2 of 2",
      () => answer.repository && add(submit, "Adding…", { name: answer.repository }),
      [
        pickList({
          groups: [{ items: repos.available }],
          chosen: answer.repository,
          placeholder: `Search ${repos.available.length} repositories`,
          onpick: (r) => {
            answer.repository = r?.name ?? null;
            submit.disabled = !r;
          },
          onenter: () => submit.click(),
        }),
        h("p", { class: "form-note" }, "The repository stays as it is. If its Makefile lacks the commands Sprintless calls, the project says which before it can be worked on."),
      ],
      [back(start), cancel(), submit]
    );
  };

  // A template made for Sprintless carries a topic on GitHub that says so.
  // The others can be started from too, but the project then waits for its
  // make commands.
  const template = () => {
    if (!templates.length) {
      return page(
        "Pick a template",
        "Step 2 of 3",
        () => {},
        h(
          "p",
          { class: "form-note" },
          repos.sprintlessTemplatesOnly
            ? `${org} has no template made for Sprintless, and an administrator has said only those can be started from. Mark a repository as a template in its settings on GitHub, and give it the topic ${TEMPLATE_TOPIC} when it has the make commands Sprintless calls.`
            : `${org} has no template repositories. Mark a repository as a template in its settings on GitHub, and give it the topic ${TEMPLATE_TOPIC} when it has the make commands Sprintless calls.`
        ),
        [back(start), cancel()]
      );
    }
    const next = h("button", { type: "submit", class: "primary", disabled: !answer.template }, "Next");
    const made = templates.filter((r) => r.sprintless);
    const other = templates.filter((r) => !r.sprintless);
    // The first one is shown from the start, so there is something to read.
    answer.template ??= templates[0].name;
    const preview = h("div", { class: "readme" });
    const read = (r) =>
      fill(
        preview,
        r
          ? [
              h("div", { class: "readme-head" }, h("code", {}, r.name), r.sprintless && h("span", {}, "Made for Sprintless")),
              r.readme
                ? markdown(r.readme)
                : [r.about && h("p", {}, r.about), h("p", { class: "form-note" }, "This template has no README to tell more about it.")],
            ]
          : h("p", { class: "pick-none" }, "Pick a template to read what it says about itself.")
      );
    return page(
      "Pick a template",
      "Step 2 of 3",
      () => answer.template && show(name),
      h(
        "div",
        { class: "pick-with-preview" },
        pickList({
          groups: made.length && other.length ? [{ label: "Made for Sprintless", items: made }, { label: "Other templates", items: other }] : [{ items: templates }],
          chosen: answer.template,
          placeholder: templates.length === 1 ? "Search the templates" : `Search ${templates.length} templates`,
          onpick: (r) => {
            answer.template = r?.name ?? null;
            next.disabled = !r;
            read(r);
          },
          onenter: () => next.click(),
        }),
        preview
      ),
      [back(start), cancel(), next]
    );
  };

  const name = () => {
    const from = templates.find((r) => r.name === answer.template);
    const submit = h("button", { type: "submit", class: "primary" }, "Create project");
    const input = asSlug(h("input", { name: "name", value: answer.name, placeholder: "customer-portal", required: true, maxlength: 63, autocomplete: "off", autofocus: true }));
    input.addEventListener("input", () => (answer.name = input.value));
    return page(
      "Name the project",
      "Step 3 of 3",
      () => add(submit, "Creating…", { name: input.value.trim(), template: from.name }),
      [
        h(
          "div",
          { class: "picked", title: from.name },
          h("span", { class: "pick-name" }, `From the template ${from.title ?? from.name}`),
          h(
            "span",
            { class: "pick-about" },
            from.sprintless
              ? "Made for Sprintless: the project can be worked on right away."
              : `Not marked as made for Sprintless, so the project may have to get its make commands first. A template is marked with the topic ${TEMPLATE_TOPIC} on GitHub.`
          )
        ),
        h("label", {}, h("span", {}, "Name"), input, h("small", {}, `Small letters, digits and hyphens; a space you type becomes a hyphen. It becomes a private repository in ${org} on GitHub.`)),
      ],
      [back(template), cancel(), submit]
    );
  };

  dialog.classList.remove("wide");
  show(start);
  dialog.showModal();
}

// ---- Administration ----

// The administration page: what each person may do, and the server's keys.
let settings = null; // what the server says is set, asked for when the page opens
let backups = null; // the backups of the repositories, asked for when the page opens
let setupPassphrase = ""; // the passphrase of the setup's backups, shown from when it is made until it is put away
let backupTimer; // asks again while a backup is being made
let expansion = null; // the expansion machines and the token for Hetzner, asked for when the page opens
let expansionOffers = null; // what a machine can be made as: sizes and places
let expansionTimer; // asks again while a machine is being made or has not connected
let netlifyDomains = {}; // the domains of each account on Netlify, asked for when the page shows the account
const openBackups = new Set(); // the days whose repositories are shown

// size is a number of bytes in words: 3.4 MB.
function size(bytes) {
  const units = ["bytes", "kB", "MB", "GB", "TB"];
  let i = 0;
  for (; bytes >= 1000 && i < units.length - 1; i++) bytes /= 1000;
  return `${i && bytes < 100 ? bytes.toFixed(1) : Math.round(bytes)} ${units[i]}`;
}

// backupsEl draws the backups of the repositories: how long they are kept,
// making one now, and every day there is, with its zip files to download.
function backupsEl() {
  if (!backups.enabled) return h("p", { class: "hint" }, "Made-up projects have no repositories to back up.");
  const act = async (method, path, body) => {
    try {
      backups = await api(method, `/api/backups${path}`, body);
      if (backups.passphrase) setupPassphrase = backups.passphrase;
    } catch (err) {
      toast(err.message);
    }
    render();
  };
  // The server's own setup, which is kept somewhere else than the server:
  // where to, set here, and how the last backup went.
  const setup = backups.offsite || {};
  const set = backups.setup || { files: [] };
  const field = (name, label, attrs, hint) =>
    h("label", {}, h("span", {}, label), h("input", { name, autocomplete: "off", spellcheck: "false", ...attrs }), hint && h("small", {}, hint));
  const setupForm = h(
    "form",
    {
      class: "backup-setup-form",
      onsubmit: (e) => {
        e.preventDefault();
        const f = new FormData(e.target);
        act("PUT", "/setup", {
          endpoint: f.get("endpoint"),
          region: f.get("region"),
          bucket: f.get("bucket"),
          accessKey: f.get("accessKey"),
          secretKey: f.get("secretKey"),
          days: Number(f.get("days")) || 0,
          files: String(f.get("files")).split("\n"),
        });
      },
    },
    field("endpoint", "Address of the object store", { type: "url", value: set.endpoint || "", placeholder: "https://fsn1.your-objectstorage.com", required: true }, "Any store that speaks S3."),
    field("bucket", "Bucket", { value: set.bucket || "", required: true }),
    field("region", "Region", { value: set.region || "", placeholder: "Only if the store wants one" }),
    field("accessKey", "Access key", { value: set.accessKey || "", required: true }),
    field(
      "secretKey",
      "Secret key",
      { type: "password", autocomplete: "new-password", required: !set.secretKeySet, placeholder: set.secretKeySet ? "Set. Type a new one to replace it" : "" },
      "Kept on the server and never shown again."
    ),
    field("days", "Days a backup is kept", { type: "number", min: "1", max: "3650", value: String(set.days || 30), required: true }, "The ten newest are kept however old."),
    h(
      "label",
      { class: "wide" },
      h("span", {}, "More files of the server to take along"),
      h("textarea", { name: "files", rows: "2", spellcheck: "false", placeholder: "/etc/systemd/system/sprintless.service" }, (set.files || []).join("\n")),
      h("small", {}, "One whole path on each line: the unit the service is started by, the settings of the proxy in front of it. The server's own files are always taken.")
    ),
    h(
      "div",
      { class: "form-buttons wide" },
      set.ready && h("button", { type: "button", onclick: () => act("POST", "/setup") }, "Back up now"),
      set.ready &&
        h(
          "button",
          {
            type: "button",
            title: "For when the passphrase is lost or someone else has seen it. The backups that are there stay locked with the one they were made with.",
            onclick: () => act("POST", "/setup/passphrase"),
          },
          "Make a new passphrase"
        ),
      set.bucket &&
        h(
          "button",
          {
            type: "button",
            class: "danger-quiet",
            title: "The server forgets where the backups go, the keys and the passphrase. The backups that are there stay.",
            onclick: () => confirm("Stop backing up the server's setup? The server forgets where the backups go, the keys and the passphrase. The backups that are there stay, locked with the passphrase you kept.") && act("PUT", "/setup", {}),
          },
          "Stop backing up"
        ),
      h("button", { type: "submit", class: "primary" }, set.bucket ? "Save and back up" : "Save and make the first backup")
    )
  );
  const setupEl = h(
    "div",
    { class: "backup-setup" },
    h("h3", {}, "The server's setup"),
    h(
      "p",
      { class: "hint" },
      "What is nowhere else than on this server: the pipelines, the changes and release logs, the roles, the tokens set on this page, the vault with the secrets of the environments, the settings and the key of the GitHub App. A copy is kept in a bucket of an object store, as one file locked with a passphrase, and a new one is made whenever something has changed. With it, sprintless restore sets a new server up where this one was."
    ),
    // Told once, when it was just made.
    setupPassphrase &&
      h(
        "div",
        { class: "backup-passphrase", role: "alert" },
        h("b", {}, "The passphrase the backups are locked with"),
        h("code", {}, setupPassphrase),
        h("button", { type: "button", onclick: () => navigator.clipboard.writeText(setupPassphrase).then(() => good("Copied the passphrase")) }, "Copy"),
        h(
          "p",
          {},
          "Keep it somewhere else than this server now, such as a password manager, with the address, the bucket and the two keys. It is not shown again, and without it no backup can be opened."
        ),
        h(
          "button",
          {
            type: "button",
            class: "wide",
            onclick: () => {
              setupPassphrase = "";
              render();
            },
          },
          "I have kept it. Put it away"
        )
      ),
    setup.on &&
      h(
        "p",
        { class: setup.problem ? "form-error" : "backup-setup-state", role: setup.problem ? "alert" : null },
        setup.problem
          ? `The last backup to ${setup.where} could not be made: ${setup.problem}`
          : setup.name
            ? `The last backup was made ${ago(setup.last)}, to ${setup.where} (${size(setup.size)}).`
            : `No backup has been made to ${setup.where} yet.`
      ),
    setupForm
  );
  const days = h("input", { type: "number", name: "days", min: "1", max: "3650", value: String(backups.keep), required: true, "aria-label": "Days backups are kept" });
  const repoRow = (day, r) =>
    h(
      "div",
      { class: "backup-repo" },
      h("span", { class: "backup-name" }, r.name),
      h(
        "span",
        { class: r.error ? "backup-note failed" : "backup-note" },
        r.error
          ? `Could not be fetched: ${r.error}${r.from ? `. This is the copy from ${r.from}` : ""}`
          : r.gone
            ? `No longer on GitHub. This is the last copy, from ${r.from}`
            : r.from === day.date
              ? "Fetched this day"
              : `Unchanged since ${r.from}`
      ),
      h("span", { class: "muted" }, r.from ? size(r.size) : ""),
      r.from ? h("a", { class: "backup-get", href: `/api/backups/${day.date}/${encodeURIComponent(r.name)}.zip`, download: "" }, "Download") : h("span", {})
    );
  return [
    setupEl,
    h(
      "form",
      {
        class: "key-form",
        onsubmit: (e) => {
          e.preventDefault();
          act("PUT", "/days", { days: Number(days.value) });
        },
      },
      h("span", {}, "Keep backups for"),
      days,
      h("span", {}, "days"),
      h("button", { type: "submit", class: "primary" }, "Save"),
      h("button", { type: "button", disabled: backups.running, onclick: () => act("POST", "") }, backups.running ? "Backing up…" : "Back up now"),
      backups.running && h("span", { class: "muted", role: "status" }, backups.total ? `${backups.repo} (${backups.done + 1} of ${backups.total})` : "Asking GitHub which repositories there are")
    ),
    backups.error && h("p", { class: "form-error", role: "alert" }, `The last backup could not be made: ${backups.error}`),
    backups.days.length
      ? h(
          "div",
          { class: "backup-days" },
          backups.days.map((day) => {
            const failed = day.repos.filter((r) => r.error).length;
            return h(
              "details",
              {
                class: "backup-day",
                open: openBackups.has(day.date),
                ontoggle: (e) => (e.target.open ? openBackups.add(day.date) : openBackups.delete(day.date)),
              },
              h(
                "summary",
                {},
                h("span", { class: "backup-name" }, day.date),
                h("span", { class: failed ? "backup-note failed" : "backup-note" }, `${day.repos.length} ${day.repos.length === 1 ? "repository" : "repositories"}${failed ? `, ${failed} could not be fetched` : ""}`),
                h("span", { class: "muted" }, size(day.size)),
                h("a", { class: "backup-get", href: `/api/backups/${day.date}.zip`, download: "" }, "Download all")
              ),
              day.repos.map((r) => repoRow(day, r))
            );
          })
        )
      : h("p", { class: "hint" }, backups.running ? "The first backup is being made." : "No backup has been made yet."),
  ];
}
// expansionEl is the part of the administration page about expansion
// machines: the token for Hetzner, the machines there are, and the form
// that makes one.
function expansionEl() {
  const act = async (method, path, body, done) => {
    try {
      expansion = await api(method, `/api/expansion${path}`, body);
      // Another token may offer other sizes and places.
      if (path === "/token") expansionOffers = null;
      if (done) good(done);
    } catch (err) {
      toast(err.message);
    }
    render();
  };
  const token = h("input", { type: "password", name: "token", placeholder: "API token, with read and write", autocomplete: "off", required: true, "aria-label": "API token for Hetzner" });
  // How a machine is, in a few words: Hetzner's part first, then the tool's.
  const how = (m) => {
    if (m.problem) return `Hetzner could not be asked: ${m.problem}`;
    if (m.state === "gone") return "Gone at Hetzner. Remove it here too";
    if (m.state === "off") return "Switched off at Hetzner";
    if (m.online) return "Connected";
    return m.state === "starting" ? "Being made" : "Setting itself up. This takes a few minutes";
  };
  const offers = expansionOffers ?? { sizes: [], places: [] };
  const projects = state.projects.filter((p) => !p.missing?.length);
  const project = h("select", { name: "project", required: true, "aria-label": "Project" }, projects.map((p) => h("option", { value: p.id }, p.name)));
  const person = h("select", { name: "person", required: true, "aria-label": "Developer" });
  const place = h("select", { name: "place", required: true, "aria-label": "Place" }, offers.places.map((l) => h("option", { value: l.id }, l.name)));
  const size = h("select", { name: "size", required: true, "aria-label": "Size" });
  // Only the developers who can fetch the project, and only the sizes the place has.
  const fill = () => {
    const members = state.projects.find((p) => p.id === project.value)?.members ?? [];
    const taken = expansion.machines.filter((m) => m.project === project.value).map((m) => m.person);
    person.replaceChildren(
      ...state.people
        .filter((x) => members.includes(x.name) && (x.admin || x.roles?.includes("developer")) && !taken.includes(x.name))
        .map((x) => h("option", { value: x.name, selected: x.name === state.user }, x.name))
    );
    const was = size.value;
    size.replaceChildren(
      ...offers.sizes
        .filter((t) => t.monthly[place.value])
        .map((t) => h("option", { value: t.id, selected: t.id === was }, `${t.id}: ${t.cores} cores, ${t.memory} GB memory, ${t.disk} GB disk, about € ${Number(t.monthly[place.value]).toFixed(2)} a month`))
    );
    add.disabled = !person.value || !size.value;
  };
  const add = h("button", { type: "submit", class: "primary" }, "Make the machine");
  project.onchange = place.onchange = fill;
  fill();
  return h(
    "div",
    { class: "expansion" },
    h("h2", {}, "Expansion machines"),
    h(
      "p",
      { class: "hint" },
      "A project that is too much for this server, or needs what its containers do not have, such as Docker, is developed and tested on a machine of its own. Sprintless makes it at Hetzner, for one developer and one project, and the developer then finds it among their machines. Nothing on it listens for connections: it dials this server. A machine costs money at Hetzner from the moment it is made until it is removed here."
    ),
    expansion.problem && h("p", { class: "hint" }, expansion.problem),
    h(
      "form",
      {
        class: "key-form",
        onsubmit: (e) => {
          e.preventDefault();
          act("PUT", "/token", { token: token.value }, "Hetzner takes the token.");
        },
      },
      h("span", { class: expansion.token.set ? "key-state set" : "key-state" }, expansion.token.set ? `A token for Hetzner is set, ending in ${expansion.token.ending || "…"}` : "No token for Hetzner is set"),
      token,
      h("button", { type: "submit", class: "primary" }, expansion.token.set ? "Replace" : "Save"),
      expansion.token.set && !expansion.machines.length && h("button", { type: "button", onclick: () => act("PUT", "/token", { token: "" }) }, "Remove")
    ),
    h("p", { class: "hint" }, "The token is made in the Hetzner Cloud Console, in the project the machines are to be in, under Security, API tokens. It is kept on the server and never shown again."),
    expansion.machines.length > 0 &&
      h(
        "table",
        { class: "people expansion-machines" },
        h("thead", {}, h("tr", {}, h("th", {}, "Machine"), h("th", {}, "Project"), h("th", {}, "Developer"), h("th", {}, "Size"), h("th", {}, "Place"), h("th", {}, "How it is"), h("th", {}, ""))),
        h(
          "tbody",
          {},
          expansion.machines.map((m) =>
            h(
              "tr",
              {},
              h("td", {}, m.machine),
              h("td", {}, m.projectName),
              h("td", {}, m.person),
              h("td", {}, m.size),
              h("td", {}, m.place),
              h("td", {}, how(m)),
              h(
                "td",
                {},
                h(
                  "button",
                  {
                    type: "button",
                    "aria-label": `Remove ${m.machine}`,
                    onclick: () =>
                      confirm(`Remove ${m.machine}? The machine is deleted at Hetzner with everything on it. What ${m.person} has not pushed from it is lost.`) &&
                      act("DELETE", `/machines/${encodeURIComponent(m.machine)}`, undefined, `${m.machine} is removed.`),
                  },
                  "Remove"
                )
              )
            )
          )
        )
      ),
    expansion.token.set &&
      !expansion.problem &&
      (offers.problem
        ? h("p", { class: "hint" }, `Hetzner could not be asked what a machine can be: ${offers.problem}`)
        : h(
            "form",
            {
              class: "key-form",
              onsubmit: (e) => {
                e.preventDefault();
                add.disabled = true;
                act("POST", "/machines", { project: project.value, person: person.value, size: size.value, place: place.value }, "The machine is being made. It connects by itself in a few minutes.");
              },
            },
            project,
            person,
            place,
            size,
            add
          ))
  );
}

async function renderAdministration() {
  const page = document.getElementById("administration");
  if (!settings) {
    try {
      settings = await api("GET", "/api/settings");
    } catch (err) {
      return toast(err.message);
    }
  }
  if (!backups) {
    try {
      backups = await api("GET", "/api/backups");
    } catch (err) {
      return toast(err.message);
    }
  }
  // While a backup is being made, ask how far it is.
  clearTimeout(backupTimer);
  if (backups.running) {
    backupTimer = setTimeout(async () => {
      try {
        backups = await api("GET", "/api/backups", undefined, false);
      } catch {
        return;
      }
      if (state.page === "administration" && !document.getElementById("dialog").open) render();
    }, 2000);
  }
  if (!expansion) {
    try {
      expansion = await api("GET", "/api/expansion");
    } catch (err) {
      return toast(err.message);
    }
  }
  if (expansion.token.set && !expansion.problem && !expansionOffers) {
    try {
      expansionOffers = await api("GET", "/api/expansion/offers");
    } catch (err) {
      // Shown where the sizes would be, so the rest of the page is still there.
      expansionOffers = { sizes: [], places: [], problem: err.message };
    }
  }
  // While a machine is on its way, ask how far it is.
  clearTimeout(expansionTimer);
  if (expansion.machines.some((m) => !m.online && m.state !== "gone")) {
    expansionTimer = setTimeout(async () => {
      try {
        expansion = await api("GET", "/api/expansion", undefined, false);
      } catch {
        return;
      }
      if (state.page === "administration" && !document.getElementById("dialog").open && !document.activeElement?.closest?.(".expansion")) render();
    }, 5000);
  }
  const setRoles = async (person, roles, admin) => {
    try {
      state.people = await api("PUT", `/api/people/${encodeURIComponent(person.name)}/roles`, { roles, admin });
      if (person.name === state.me.name) state.me = await api("GET", "/api/me");
    } catch (err) {
      toast(err.message);
    }
    render();
  };
  const box = (person, id) => {
    const roles = person.roles ?? [];
    const on = id === "admin" ? Boolean(person.admin) : roles.includes(id);
    return h(
      "td",
      {},
      h("input", {
        type: "checkbox",
        checked: on,
        "aria-label": `${person.name}: ${id === "admin" ? "Administrator" : ROLES[id]}`,
        onchange: () => (id === "admin" ? setRoles(person, roles, !on) : setRoles(person, on ? roles.filter((r) => r !== id) : [...roles, id], Boolean(person.admin))),
      })
    );
  };
  const key = settings.anthropicKey;
  const input = h("input", { type: "password", name: "key", placeholder: "sk-ant-…", autocomplete: "off", required: true });
  // The portal: one website that works with every project.
  const portal = settings.portal ?? { on: false, origins: [] };
  const portalOrigins = h("textarea", { rows: 2, placeholder: "https://my.example.com", spellcheck: false, "aria-label": "The websites the key is for" }, portal.origins.join("\n"));
  const setPortal = async (method, change, done) => {
    try {
      const got = await api(method, "/api/settings/portal", method === "PUT" ? { renew: false, ...change, origins: portalOrigins.value.split(/[\s,]+/).filter(Boolean) } : undefined);
      portalKey = got.key || null;
      settings = { ...settings, portal: got.portal };
      render();
      good(done);
    } catch (err) {
      toast(err.message);
    }
  };
  const saveKey = async (value) => {
    try {
      settings = await api("PUT", "/api/settings/anthropic-key", { key: value });
      // What Claude is asked for elsewhere on the page shows up with the key.
      if (state.info?.coder) state.info.coder.claude = Boolean(settings.anthropicKey);
    } catch (err) {
      toast(err.message);
    }
    render();
  };
  // What a request for change is called. Saved, it is asked for again with
  // the projects, so what is on the page says the new name.
  const termInput = h("input", { name: "term", value: settings.changeTerm ?? term(), placeholder: "change request", autocomplete: "off", "aria-label": "What a request for change is called" });
  const saveTerm = async (value) => {
    try {
      settings = await api("PUT", "/api/settings/change-term", { term: value });
      state.me = await api("GET", "/api/me");
      state.projects = await api("GET", "/api/projects");
    } catch (err) {
      toast(err.message);
    }
    render();
  };
  // How many changes are shown running on the server at a time.
  const maxInput = h("input", { type: "number", name: "max", min: 1, max: 100, value: settings.previews.max, required: true });
  const saveMax = async () => {
    try {
      settings = await api("PUT", "/api/settings/preview-max", { max: Number(maxInput.value) });
      good(`Up to ${settings.previews.max} changes are shown running at a time.`);
    } catch (err) {
      toast(err.message);
    }
    render();
  };
  // Whether a new project can only be started from a template made for Sprintless.
  const onlyBox = h("input", {
    type: "checkbox",
    id: "sprintless-templates-only",
    checked: settings.sprintlessTemplatesOnly,
    onchange: async () => {
      onlyBox.disabled = true;
      try {
        settings = await api("PUT", "/api/settings/sprintless-templates-only", { only: onlyBox.checked });
      } catch (err) {
        toast(err.message);
      }
      render();
    },
  });
  const netlifyName = h("input", { name: "name", placeholder: "Name, such as Acme", autocomplete: "off", required: true });
  const netlifyToken = h("input", { type: "password", name: "token", placeholder: "Personal access token", autocomplete: "off", required: true });
  const netlifyAdd = h("button", { type: "submit", class: "primary" }, "Add");
  const setNetlify = async (method, path, body) => {
    netlifyAdd.disabled = true;
    try {
      settings = await api(method, `/api/settings/netlify${path}`, body);
    } catch (err) {
      toast(err.message);
    }
    render();
  };
  // The domains of an account on Netlify, each with a switch for whether
  // sites of their own may get an address under it, below one for all of them.
  const toggle = (label, on, change, off) =>
    h("label", { class: "toggle" }, h("input", { type: "checkbox", role: "switch", checked: on, disabled: off, onchange: (e) => change(e.target.checked) }), h("span", {}, label));
  const askDomains = async (a) => {
    netlifyDomains[a.id] = { asking: true };
    try {
      netlifyDomains[a.id] = { list: await api("GET", `/api/settings/netlify/${encodeURIComponent(a.id)}/domains`) };
    } catch (err) {
      netlifyDomains[a.id] = { error: err.message };
    }
    if (state.page === "administration" && !document.getElementById("dialog").open) render();
  };
  const domainsEl = (a) => {
    const at = `/${encodeURIComponent(a.id)}`;
    const got = netlifyDomains[a.id];
    if (!got) askDomains(a);
    return h(
      "div",
      { class: "netlify-domains" },
      h("div", { class: "form-label" }, "Domains for sites of their own"),
      h("p", { class: "hint" }, "A new Netlify site can get an address under the domains that are switched on, such as shop.example.com. Sites that have an address under one that is switched off keep it."),
      toggle("All domains on this Netlify", a.allDomains, (on) => setNetlify("PUT", `${at}/all-domains`, { all: on })),
      got?.error && h("p", { class: "form-error" }, got.error, " ", h("button", { type: "button", class: "switch", onclick: () => askDomains(a) }, "Try again")),
      got?.list &&
        (got.list.length
          ? h(
              "div",
              { class: "domain-list" },
              got.list.map((d) =>
                toggle(d.name, a.allDomains || a.domains.includes(d.name), (on) => setNetlify("PUT", `${at}/domains/${encodeURIComponent(d.name)}`, { allowed: on }), a.allDomains)
              )
            )
          : h("p", { class: "hint" }, "No domain has its DNS on Netlify in this account.")),
      (!got || got.asking) && h("p", { class: "hint" }, "Asking Netlify for the domains…")
    );
  };
  page.replaceChildren(
    h("div", { class: "section-head" }, h("h1", {}, "Administration")),
    h("h2", {}, "People and roles"),
    h("p", { class: "hint" }, `Everyone in ${state.me.org} on GitHub. A role says what someone may do in the projects they have access to; an administrator may do everything.`),
    h(
      "table",
      { class: "people" },
      h(
        "thead",
        {},
        h(
          "tr",
          {},
          h("th", {}, "Person"),
          h("th", { title: words("Starts changes and opens pull requests") }, "Developer"),
          h("th", { title: "Changes the pipeline and where things run" }, "DevOps"),
          h("th", { title: "Approves what waits at a gate" }, "Product owner"),
          h("th", { title: "Adds projects, hands out roles, sets keys" }, "Administrator")
        )
      ),
      h(
        "tbody",
        {},
        state.people.map((person) => h("tr", {}, h("td", {}, person.name), Object.keys(ROLES).map((id) => box(person, id)), box(person, "admin")))
      )
    ),
    h("h2", {}, "Templates"),
    h("p", { class: "hint" }, `A new project can be started from any template repository in ${state.me.org || "the organization"}. One made for Sprintless carries the topic ${TEMPLATE_TOPIC} on GitHub, and its projects can be worked on right away.`),
    h("label", { class: "setting-check", for: "sprintless-templates-only" }, onlyBox, "Only let new projects be started from templates made for Sprintless"),
    h("h2", {}, "Previews"),
    h("p", { class: "hint" }, words("A change that is submitted runs on this server, in a container of its own, for whoever is to approve it. When more are open than run at a time, the ones looked at longest ago sleep, and wake when someone opens them.")),
    !settings.previews.can && h("p", { class: "hint" }, "This server cannot show changes running yet: it has no Docker to run them in."),
    h(
      "form",
      {
        class: "key-form",
        onsubmit: (e) => {
          e.preventDefault();
          saveMax();
        },
      },
      h("label", { for: "preview-max" }, "How many changes run at a time?"),
      Object.assign(maxInput, { id: "preview-max" }),
      h("button", { type: "submit", class: "primary" }, "Save")
    ),
    h("p", { class: "hint" }, "Each takes memory while it runs, so the number depends on the server and on what the projects are."),
    h("h2", {}, "Semantics"),
    h("p", { class: "hint" }, "The words Sprintless uses, on these pages and in the sprintless tool in the terminal."),
    h(
      "form",
      {
        class: "key-form",
        onsubmit: (e) => {
          e.preventDefault();
          saveTerm(termInput.value);
        },
      },
      h("label", { for: "change-term" }, "What should we call a request for change?"),
      Object.assign(termInput, { id: "change-term" }),
      h("button", { type: "submit", class: "primary" }, "Save"),
      settings.changeTerm !== "change request" && h("button", { type: "button", onclick: () => saveTerm("") }, "Back to change request")
    ),
    h("p", { class: "hint" }, "GitHub calls it a pull request. Write it in small letters as it reads in a sentence, such as change request or merge request."),
    h("h2", {}, "Anthropic API key"),
    h("p", { class: "hint" }, "For AI reviews and agents that run on this server. Nothing uses it yet. It is kept on the server and never shown again."),
    h(
      "form",
      {
        class: "key-form",
        onsubmit: (e) => {
          e.preventDefault();
          saveKey(input.value);
        },
      },
      h("span", { class: key.set ? "key-state set" : "key-state" }, key.set ? `A key is set, ending in ${key.ending || "…"}` : "No key is set"),
      input,
      h("button", { type: "submit", class: "primary" }, key.set ? "Replace" : "Save"),
      key.set && h("button", { type: "button", onclick: () => saveKey("") }, "Remove")
    ),
    h("h2", {}, "Portal", h("span", { class: `widget-state ${portal.on ? "open" : "closed"}` }, portal.on ? "On" : "Off")),
    h(
      "p",
      { class: "hint" },
      "One website, such as a customer portal, that works with every project here and names a project by its repository on GitHub. With its key the website's server asks whether a repository is a project, where the project is, and for a session of the project's widget for one of its own users. A project needs no widget key of its own for it."
    ),
    h(
      "section",
      { class: "widget-settings" },
      h("label", {}, h("span", {}, "Websites the key is for, one on each line"), portalOrigins),
      h(
        "div",
        { class: "form-buttons" },
        h("button", { type: "button", class: "primary", onclick: () => setPortal("PUT", {}, portal.on ? "The portal's websites are saved." : "The portal is on, and its key is made.") }, portal.on ? "Save" : "Create the portal key"),
        portal.on &&
          h(
            "button",
            {
              type: "button",
              title: "The key there is stops working, and so does every session made with it",
              onclick: () => confirm("Make a new key? The one there is stops working at once, and the website needs the new one.") && setPortal("PUT", { renew: true }, "A new key is made."),
            },
            "New key"
          ),
        portal.on &&
          h(
            "button",
            { type: "button", onclick: () => confirm("Take the key away? The website gets nothing more from here until it has a new one.") && setPortal("DELETE", {}, "The portal is off. Nobody gets in through it.") },
            "Turn the portal off"
          )
      ),
      portalKey
        ? h(
            "div",
            { class: "widget-key" },
            h("div", {}, h("b", {}, "The key. "), "It is shown this once: put it where the website's server keeps its secrets, and nowhere a browser can read it."),
            h("code", {}, portalKey),
            h("button", { type: "button", onclick: () => navigator.clipboard.writeText(portalKey).then(() => good("The key is copied.")) }, "Copy")
          )
        : portal.on && h("p", { class: "muted" }, `Its key ends in …${portal.keyEnd}. It cannot be read again; make a new one if it is lost.`),
      portal.on &&
        h(
          "details",
          {},
          h("summary", {}, "How a website uses it"),
          h(
            "pre",
            { class: "widget-how" },
            `GET ${location.origin}/api/portal/project?repo=owner/name
Authorization: Bearer <the key>

→ {"id": "…", "name": "…", "repo": "owner/name", "url": "${location.origin}/…"}   (404 when it is no project)

POST ${location.origin}/api/portal/sessions
Authorization: Bearer <the key>
Content-Type: application/json

{"repo": "owner/name", "user": {"id": "42", "name": "Ada Lovelace", "email": "ada@example.com"}, "lang": "en"}

→ {"url": "${location.origin}/widget?project=…#…", "expires": "…"}

<iframe src="<the url>" title="Tell us what you found"></iframe>`
          )
        )
    ),
    h("h2", {}, "Netlify"),
    h(
      "p",
      { class: "hint" },
      "An account on Netlify, for environments that are a site there: a site of its own at an address under one of the domains you switch on below, or a subsite, which Sprintless makes a site for and has another site hand a path over to. The token is made on Netlify under User settings, Applications, Personal access tokens. It is kept on the server and never shown again."
    ),
    ...(settings.netlify ?? []).map((a) =>
      h(
        "div",
        { class: "netlify-account" },
        h(
          "div",
          { class: "key-form" },
          h("span", { class: "key-state set" }, `${a.name}, with a token ending in ${a.ending || "…"}`),
          h("button", { type: "button", onclick: () => setNetlify("DELETE", `/${encodeURIComponent(a.id)}`) }, "Remove")
        ),
        domainsEl(a)
      )
    ),
    state.demo
      ? h("p", { class: "hint" }, "Made-up projects are not hosted anywhere, so there is nothing to add here.")
      : h(
          "form",
          {
            class: "key-form",
            onsubmit: (e) => {
              e.preventDefault();
              setNetlify("POST", "", { name: netlifyName.value, token: netlifyToken.value });
            },
          },
          netlifyName,
          netlifyToken,
          netlifyAdd
        ),
    h("p", { class: "hint" }, subsitesHelp()),
    expansionEl(),
    h("h2", {}, "Backups"),
    h(
      "p",
      { class: "hint" },
      `Every repository of ${state.me.org || "the organization"} is backed up once a day, as a failsafe for the day it is gone from GitHub. Each day has a zip file per repository with a full clone of it: every branch and tag. A repository that has not changed since the day before is not fetched again, and one that is deleted on GitHub keeps its last copy.`
    ),
    ...[backupsEl()].flat().filter(Boolean)
  );
}

addEventListener("popstate", () => {
  readAddress();
  state.itemId = null;
  render();
});

makeDropTarget(
  document.getElementById("tray-wrap"),
  (drag) => isCheck(drag),
  (drag) => place(drag, "")
);

// ---- The template has moved on ----

// The oval the Sprintless S runs round while something takes its time.
const LAP = "M55 15 H145 A40 40 0 0 1 145 95 H55 A40 40 0 0 1 55 15 Z";

// loading covers the page with the S sprinting round a track, and says what
// is being waited for. It returns what takes it away again. Several things
// can be waited for at once: there is one loader, saying the latest, until
// the last of them is done. api shows it by itself for an answer that is slow.
const waits = [];
let loader = null;
function loading(message) {
  const wait = { message };
  waits.push(wait);
  if (!loader) {
    const ns = "http://www.w3.org/2000/svg";
    const track = document.createElementNS(ns, "svg");
    track.setAttribute("viewBox", "0 0 200 110");
    track.setAttribute("aria-hidden", "true");
    for (const cls of ["lap-track", "lap-lane"]) {
      const path = document.createElementNS(ns, "path");
      path.setAttribute("d", LAP);
      path.setAttribute("class", cls);
      track.append(path);
    }
    loader = h(
      "dialog",
      { class: "loading" },
      h("div", { class: "lap" }, track, h("img", { class: "lap-runner", src: "/mark.png", alt: "", style: `offset-path: path("${LAP}")` })),
      h("p", { role: "status" })
    );
    // Nothing behind it can be clicked, and Escape does not take it away.
    loader.addEventListener("cancel", (e) => e.preventDefault());
    document.body.append(loader);
    loader.showModal();
  }
  loader.querySelector("p").textContent = message;
  return () => {
    const at = waits.indexOf(wait);
    if (at < 0) return;
    waits.splice(at, 1);
    if (waits.length) return void (loader.querySelector("p").textContent = waits.at(-1).message);
    loader.remove();
    loader = null;
  };
}

// openTemplateUpdate shows what the template a project was started from has
// changed since, and starts a change that brings it over.
async function openTemplateUpdate(p) {
  const dialog = document.getElementById("dialog");
  let update;
  // Three whole repositories are compared on GitHub, which takes a while.
  let done = loading("Comparing the project with its template…");
  try {
    update = await api("GET", `/api/projects/${p.id}/template-update`, undefined, false);
  } catch (err) {
    return toast(err.message);
  } finally {
    done();
  }
  const WHAT = { added: "Added", changed: "Changed", removed: "Removed" };
  const STATE = {
    take: ["passed", "Can be brought over"],
    same: ["waiting", "You have it already"],
    yours: ["failed", "You changed it too"],
  };
  const count = (state) => update.files.filter((f) => f.state === state).length;
  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const submit = h("button", { type: "submit", class: "primary" }, count("take") ? "Start a change with these updates" : "Mark as up to date");
  const el = h(
    "form",
    {
      class: "runs",
      onsubmit: async (e) => {
        e.preventDefault();
        submit.disabled = true;
        done = loading(count("take") ? "Starting a change with the updates…" : "Marking the project as up to date…");
        try {
          const updated = await api("POST", `/api/projects/${p.id}/template-update`, { owner: state.user }, false);
          state.projects = state.projects.map((x) => (x.id === updated.id ? updated : x));
          dialog.close();
          render();
          good(count("take") ? "The change “Update from the template” is started. It goes through the pipeline like any other." : "The project counts as up to date with its template.");
        } catch (err) {
          error.textContent = err.message;
          error.hidden = false;
          submit.disabled = false;
        } finally {
          done();
        }
      },
    },
    h("h2", {}, "The template has been updated"),
    h("p", { class: "form-note" }, `${update.template} has changed since ${p.name} last got everything from it. These are the files it changed.`),
    update.files.length
      ? h(
          "div",
          { class: "run-list" },
          update.files.map((f) =>
            h(
              "div",
              { class: "run-row file-row", title: f.path },
              pill(STATE[f.state][0], STATE[f.state][1]),
              h("code", { class: "pick-name" }, f.path),
              h("span", { class: "run-when" }, WHAT[f.what])
            )
          )
        )
      : h("p", { class: "form-note" }, "None of its files hold anything new."),
    count("take") > 0 &&
      h("p", { class: "form-note" }, words("The change gets a branch with one commit that brings over the files that can be. It then goes through the pipeline like any other change: check it out, let the tests run and open the pull request.")),
    count("yours") > 0 &&
      h("p", { class: "form-note" }, `${count("yours") === 1 ? "One file is" : `${count("yours")} files are`} left as you have ${count("yours") === 1 ? "it" : "them"}, because this project has changed ${count("yours") === 1 ? "it" : "them"} too. Bring ${count("yours") === 1 ? "that" : "those"} over by hand if you want ${count("yours") === 1 ? "it" : "them"}.`),
    error,
    h("div", { class: "form-buttons" }, h("button", { type: "button", onclick: () => dialog.close() }, "Not now"), can.start() && submit)
  );
  dialog.classList.add("wide");
  dialog.replaceChildren(el);
  dialog.showModal();
}

// ---- How a test went ----

// ago says how long ago a moment was, roughly, the way people do.
function ago(at) {
  const minutes = Math.round((Date.now() - new Date(at)) / 60000);
  if (minutes < 1) return "just now";
  if (minutes < 60) return `${minutes} min ago`;
  if (minutes < 60 * 24) return `${Math.round(minutes / 60)} h ago`;
  if (minutes < 60 * 24 * 14) return `${Math.round(minutes / 60 / 24)} d ago`;
  return new Date(at).toLocaleDateString();
}

// where says what a run ran on and for whom.
const ranOn = (run) => [run.commit && run.commit.slice(0, 7), run.machine || run.runsOn, run.by].filter(Boolean).join(" · ");

// openRuns shows the latest runs of a test, passed or failed. Each opens on
// what it printed.
async function openRuns(req) {
  const dialog = document.getElementById("dialog");
  const projectId = state.projectId;
  const heading = (...more) => h("h2", {}, h("b", { class: `card-kind ${req.kind}` }, kindIcon(req.kind)), req.kind === "suite" && !req.catalog ? `make test-${req.name}` : req.name, more);
  const close = () => h("button", { type: "button", onclick: () => dialog.close() }, "Close");

  const list = async () => {
    let runs;
    try {
      runs = await api("GET", `/api/projects/${projectId}/requirements/${encodeURIComponent(req.id)}/runs`);
    } catch (err) {
      return toast(err.message);
    }
    fill(
      dialog,
      h(
        "div",
        { class: "runs" },
        heading(h("span", { class: "step" }, runs.length ? `The latest ${runs.length === 1 ? "run" : `${runs.length} runs`}` : null)),
        runs.length
          ? h(
              "div",
              { class: "run-list" },
              runs.map((run) =>
                h(
                  "button",
                  { type: "button", class: "run-row", onclick: () => one(run.id) },
                  pill(run.status, STATUS_LABEL[run.status]),
                  h("span", { class: "pick-name" }, run.change),
                  h("span", { class: "run-when", title: new Date(run.at).toLocaleString() }, ago(run.at)),
                  h("span", { class: "pick-about" }, [run.summary, ranOn(run)].filter(Boolean).join(" · "))
                )
              )
            )
          : h("p", { class: "form-note" }, req.kind === "review" ? "It has not reviewed a change yet. It does when a change waits at the gate it is in." : "No run of this test has been kept yet. A run is kept when the test has run for a change on a developer's machine or on the Sprintless server. Runs on GitHub are kept by GitHub."),
        h("div", { class: "form-buttons" }, close())
      )
    );
    if (!dialog.open) dialog.showModal();
  };

  const one = async (id) => {
    let run;
    try {
      run = await api("GET", `/api/projects/${projectId}/runs/${id}`);
    } catch (err) {
      return toast(err.message);
    }
    fill(
      dialog,
      h(
        "div",
        { class: "runs" },
        heading(pill(run.status, STATUS_LABEL[run.status])),
        h(
          "dl",
          { class: "run-facts" },
          [
            ["Change", `${run.change} (${run.ref})`],
            ["How it went", run.summary],
            ["Commit", run.commit],
            ["Ran on", [run.machine, run.runsOn].filter(Boolean).join(", ")],
            ["Started by", run.by],
            ["When", new Date(run.at).toLocaleString()],
          ]
            .filter(([, value]) => value)
            .map(([name, value]) => [h("dt", {}, name), h("dd", {}, value)])
        ),
        run.log ? h("pre", { class: "run-log", tabindex: "0" }, run.log) : h("p", { class: "form-note" }, "It printed nothing."),
        h("div", { class: "form-buttons" }, h("button", { type: "button", class: "back", onclick: list }, "‹ All runs"), close())
      )
    );
  };

  dialog.classList.add("wide");
  await list();
}

// ---- Adding an AI review or an approval ----

const FORMS = {
  review: {
    title: "Add an AI review",
    fields: [
      { name: "name", label: "Name", placeholder: "Security review", required: true },
      { name: "detail", label: "Agent and model", placeholder: "Claude, external" },
    ],
  },
  approval: {
    title: "Add an approval",
    fields: [{ name: "name", label: "Name", placeholder: "Approval", required: true }],
  },
};

// whoApproves is the choice of who gives an approval: anyone with a role, or
// one person with access to the project. read() returns it as {role} or {user}.
function whoApproves(p, chosen = {}) {
  const now = chosen.user ? `user:${chosen.user}` : `role:${chosen.role || "owner"}`;
  const people = state.people.map((x) => x.name).filter((name) => p.members.includes(name));
  // Someone who lost access since is still shown, so the choice says what is kept.
  if (chosen.user && !people.includes(chosen.user)) people.push(chosen.user);
  const option = (value, label) => h("option", { value, selected: value === now }, label);
  const select = h(
    "select",
    { class: "who", "aria-label": "Who approves" },
    h("optgroup", { label: "Anyone with the role" }, Object.entries(ROLES).map(([id, label]) => option(`role:${id}`, label))),
    people.length > 0 && h("optgroup", { label: "One person" }, people.map((name) => option(`user:${name}`, name)))
  );
  select.read = () => {
    const [kind, ...rest] = select.value.split(":");
    return { [kind]: rest.join(":") };
  };
  return select;
}

// openForm adds an AI review or an approval. With an approval that is there
// already, it changes who gives it.
function openForm(kind, existing) {
  const dialog = document.getElementById("dialog");
  const form = FORMS[kind];
  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const who = kind === "approval" && whoApproves(project(), existing);
  // Where whoever approves looks at the change first: where Sprintless runs
  // it, or at an address of one's own.
  const ownAddress = h("input", {
    type: "text",
    name: "previewUrl",
    value: existing?.previewUrl ?? "",
    placeholder: "https://staging.example.com",
    autocomplete: "off",
    spellcheck: "false",
    "aria-label": "The address to preview at",
  });
  const previewKind = (value, title, text) =>
    h(
      "label",
      { class: "preview-kind" },
      h("input", {
        type: "radio",
        name: "previewKind",
        value,
        checked: value === (existing?.previewUrl ? "own" : "sprintless"),
        onchange: () => {
          ownAddress.hidden = value !== "own";
          ownAddress.required = value === "own";
          if (value === "own") ownAddress.focus();
        },
      }),
      h("span", {}, h("b", {}, title), h("small", {}, text))
    );
  ownAddress.hidden = !existing?.previewUrl;
  ownAddress.required = Boolean(existing?.previewUrl);
  const preview =
    kind === "approval" &&
    h(
      "fieldset",
      { class: "preview-kinds" },
      h("legend", {}, "What the Preview button opens"),
      previewKind("sprintless", "The change, run by Sprintless", "Sprintless spins the change up in a container of its own on this server and shows it. It sleeps again when the change is approved, or when nobody has looked at it for a while."),
      previewKind("own", "An address of your own", "A website that is there already, such as a staging one. {branch} and {number} in the address become the change’s branch and its pull request’s number."),
      ownAddress
    );
  const read = () => ({ ...(who ? who.read() : {}), ...(preview ? { previewUrl: el.elements.previewKind.value === "own" ? ownAddress.value : "" } : {}) });
  const el = h(
    "form",
    {
      onsubmit: async (e) => {
        e.preventDefault();
        try {
          const at = `/api/projects/${state.projectId}/requirements`;
          const updated = existing
            ? await api("PUT", `${at}/${encodeURIComponent(existing.id)}/approver`, read())
            : await api("POST", at, { kind, name: el.elements.name.value, detail: el.elements.detail?.value, ...read() });
          state.projects = state.projects.map((p) => (p.id === updated.id ? updated : p));
          dialog.close();
          render();
        } catch (err) {
          error.textContent = err.message;
          error.hidden = false;
        }
      },
    },
    h("h2", {}, h("b", { class: `card-kind ${kind}` }, kindIcon(kind)), existing ? existing.name : form.title),
    !existing &&
      form.fields.map((f) =>
        h(
          "label",
          {},
          h("span", {}, f.label),
          h("input", { name: f.name, placeholder: f.placeholder, required: f.required, autocomplete: "off" }),
          f.note && h("small", {}, f.note)
        )
      ),
    who &&
      h(
        "label",
        {},
        h("span", {}, "Who approves"),
        who,
        h("small", {}, "Anyone with the role, or the one person you pick. Whoever it is sees the change under “Your tasks” when it waits for them.")
      ),
    preview,
    !existing && h("p", { class: "form-note" }, "It lands under “Tests not in pipeline”. Drag it to a gate from there."),
    error,
    h(
      "div",
      { class: "form-buttons" },
      h("button", { type: "button", onclick: () => dialog.close() }, "Cancel"),
      h("button", { type: "submit", class: "primary" }, existing ? "Save" : "Add")
    )
  );
  dialog.classList.remove("wide");
  dialog.replaceChildren(el);
  dialog.showModal();
}

// ---- Adding an environment ----

// The kinds of environment a pipeline can get. Each says what it is for.
const ENVIRONMENT_KINDS = [
  {
    id: "branch",
    title: "Deployed from a branch",
    text: "For Netlify, Vercel and others that publish what a branch holds. Sprintless makes the branch, and moves it forward when a change is released.",
  },
  {
    id: "netlify-site",
    title: "Netlify site",
    text: "A site of its own on Netlify: one that is there already and is built from this repository, or a new one at an address under a domain an administrator has switched on, such as shop.example.com, which Sprintless makes and points the address at. Other environments can be subsites of it.",
  },
  {
    id: "netlify-subsite",
    title: "Netlify subsite",
    text: "A site of its own, served under a path of another site on Netlify, such as /podcast. Sprintless makes its site on Netlify and has the other site hand the path over; that site is not deployed again.",
  },
];

// Who can see an environment that is a site on Netlify.
const ACCESS = [
  { id: "", title: "Public: everyone", text: "Everyone can see it." },
  { id: "private", title: "Private: only people on its Netlify", text: "Netlify asks a visitor to log in, and shows it only to the people in the account and the ones invited to the site there." },
  { id: "offline", title: "Offline: nobody", text: "The site is disabled on Netlify and answers nobody. What it is set up with is kept, and it is put back by choosing one of the others." },
];

// What a site on Netlify needs before it can host subsites.
const subsitesHelp = () =>
  h(
    "small",
    {},
    "A site is ready when it runs the edge function from Sprintless. To make one ready, run npm install @netlify/blobs in its repository, add ",
    h("a", { href: "/netlify/sprintless-subsites.js" }, "sprintless-subsites.js"),
    " as netlify/edge-functions/sprintless-subsites.js and deploy it. That is done once."
  );

// openEnvironmentForm adds an environment at the end of the pipeline, or
// changes the one it is given. It has two pages: what kind of environment it
// is, then what that kind needs to know. The kind, the branch and what the
// environment is on Netlify are settled when it is added; changing one of
// them takes a new environment.
async function openEnvironmentForm(step) {
  const dialog = document.getElementById("dialog");
  const p = project();
  const editing = Boolean(step);
  // The accounts on Netlify a site can be put on. Made-up projects have none.
  let accounts = [];
  if (!state.demo && !editing) {
    try {
      accounts = await api("GET", "/api/netlify");
    } catch {
      // Without them a site on Netlify just cannot be picked.
    }
  }
  let kind = step?.subsite ? "netlify-subsite" : step?.site ? "netlify-site" : "branch";
  const onNetlify = () => kind !== "branch";
  const kindOf = () => ENVIRONMENT_KINDS.find((k) => k.id === kind);

  const name = h("input", { name: "name", value: step?.name, placeholder: "Production", required: true, autocomplete: "off" });
  // The branch it is deployed from: one the repository has, or a new one
  // made from the main branch. Once it is added, it stays.
  const branch = editing ? h("input", { name: "branch", value: step.branch, disabled: true }) : h("select", { name: "branch", required: true });
  const branchHelp = h("small", {});
  const NEW_BRANCH = "\u0000new";
  let chosenBranch = "";
  let branchesAsked = false;
  const drawBranches = (found, pick = chosenBranch) => {
    fill(
      branch,
      h("option", { value: "" }, found.branches.length ? "Choose a branch" : "The repository has only its main branch"),
      found.branches.map((n) => h("option", { value: n, disabled: Boolean(found.taken[n]) }, found.taken[n] ? `${n} · used by ${found.taken[n]}` : n)),
      h("option", { value: NEW_BRANCH }, "+ Create new branch…")
    );
    branch.value = found.branches.includes(pick) && !found.taken[pick] ? pick : "";
    chosenBranch = branch.value;
    branch.disabled = false;
  };
  const askBranches = async () => {
    if (editing || branchesAsked) return;
    branchesAsked = true;
    fill(branch, h("option", { value: "" }, "Reading the branches…"));
    branch.disabled = true;
    try {
      drawBranches(await api("GET", `/api/projects/${p.id}/branches`));
      checkExisting();
    } catch (err) {
      branchesAsked = false;
      // A new one can still be made.
      fill(branch, h("option", { value: "" }, err.message), h("option", { value: NEW_BRANCH }, "+ Create new branch…"));
      branch.disabled = false;
    }
  };
  if (!editing)
    branch.addEventListener("change", () => {
      if (branch.value !== NEW_BRANCH) {
        chosenBranch = branch.value;
        return;
      }
      branch.value = chosenBranch;
      openNewBranch(p, (found, made) => drawBranches(found, made));
    });
  const url = h("input", { name: "url", value: step && !step.subsite && !step.site ? step.url : null, placeholder: "webshop.netlify.app", autocomplete: "off" });
  const account = h("select", { name: "netlify" }, accounts.map((a) => h("option", { value: a.id }, a.name)));

  // Who can see a site on Netlify. It can be changed at any time.
  const access = h("select", { name: "access" }, ACCESS.map((x) => h("option", { value: x.id, selected: x.id === (step?.access ?? "") }, x.title)));
  const accessHelp = h("small", {});
  const explainAccess = () => {
    const sub = kind === "netlify-subsite";
    accessHelp.textContent =
      ACCESS.find((x) => x.id === access.value).text +
      (sub && access.value === "private" ? " Someone who logs in sees the subsite at its own address on Netlify, not under the path." : "") +
      (sub && access.value === "offline" ? " The site it is served under takes the path back meanwhile." : "");
  };
  access.addEventListener("change", explainAccess);
  const accessField = h("label", { hidden: true }, h("span", {}, "Who can see it"), access, accessHelp);

  // A subsite: the site it is served under a path of, and the path.
  const site = editing ? h("input", { value: step.subsite?.hostName, disabled: true }) : h("select", { name: "site", required: true });
  const path = h("input", {
    name: "path",
    value: step?.subsite?.path,
    disabled: editing,
    placeholder: "/podcast",
    required: true,
    autocomplete: "off",
    maxlength: 41,
    pattern: "/?[a-z0-9][a-z0-9\\-]*",
  });
  // One of our own sites can be picked before it is deployed, but a subsite
  // of it has to wait until it is.
  let hosts = [];
  const waits = h("small", { class: "form-error", hidden: true });
  // A site that is not ready, but whose code is in the organization, is
  // made ready here: Sprintless commits the edge function to its
  // repository, and Netlify deploys the site with it.
  const makeReady = h("button", { type: "button", class: "make-host", hidden: true });
  const hostLabel = (x) =>
    `${x.name} · ${x.ready ? x.url.replace(/^https?:\/\//, "") : x.ours ? "needs to be deployed first" : x.enable ? "can be made ready" : `not ready: ${x.why || "it cannot be made ready here"}`}`;
  const drawHosts = (keep) => {
    // The ones that can host a subsite now, then the sites of our own
    // environments that are yet to be deployed, then the ones Sprintless
    // can make ready, then the rest.
    const rank = (x) => (x.ready ? 0 : x.ours ? 1 : x.enable ? 2 : 3);
    hosts.sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
    fill(
      site,
      !hosts.some((x) => x.ready || x.ours || x.enable) && h("option", { value: "" }, "No site here is ready for subsites"),
      hosts.map((x) => h("option", { value: x.id, disabled: !x.ready && !x.ours && !x.enable, title: x.why || null }, hostLabel(x)))
    );
    if (keep) site.value = keep;
  };
  const checkHost = () => {
    const host = hosts.find((x) => x.id === site.value);
    const wait = kind === "netlify-subsite" && Boolean(host) && !host.ready;
    const can = wait && host.enable;
    waits.hidden = !wait;
    waits.textContent = !wait
      ? ""
      : can
        ? `${host.name} cannot host subsites yet. Its code is in ${host.source}, so Sprintless can make it ready: it commits one file, the edge function, to the main branch there, and Netlify deploys the site with it. The site answers as before.`
        : `${host.name} needs to be deployed first. Release a change to it, and add the subsite when it is live.`;
    makeReady.hidden = !can;
    makeReady.textContent = can ? `Make ${host.name} ready for subsites` : "";
    if (page === 2) submit.disabled = wait;
  };
  makeReady.addEventListener("click", async () => {
    const host = hosts.find((x) => x.id === site.value);
    if (!host) return;
    const at = `/api/netlify/${encodeURIComponent(account.value)}/sites/${encodeURIComponent(host.id)}`;
    error.hidden = true;
    let done = loading(`Putting the edge function in ${host.source}…`);
    try {
      let now = await api("POST", `${at}/host-subsites`, undefined, false);
      done();
      done = loading(`Waiting for Netlify to deploy ${host.name}…`);
      // Netlify builds the site by itself; it is asked until it answers.
      for (const until = Date.now() + 8 * 60_000; !now.ready && Date.now() < until; ) {
        await new Promise((r) => setTimeout(r, 5000));
        now = await api("GET", at, undefined, false).catch(() => now);
      }
      if (!now.ready) throw new Error(`The edge function is in ${host.source}, but Netlify has not deployed ${host.name} with it yet. Look at its deploys on Netlify, and pick the site here again when it is live.`);
      Object.assign(host, now);
      drawHosts(host.id);
      checkHost();
      good(`${host.name} is ready for subsites`);
    } catch (err) {
      error.textContent = err.message;
      error.hidden = false;
    } finally {
      done();
    }
  });
  if (!editing) site.addEventListener("change", checkHost);
  // A site of its own: the first part of its address, and the domain it is under.
  const subdomain = h("input", { name: "subdomain", placeholder: "shop", required: true, autocomplete: "off", maxlength: 60, pattern: "[a-z0-9]([a-z0-9\\-]*[a-z0-9])?(\\.[a-z0-9]([a-z0-9\\-]*[a-z0-9])?)*" });
  const domain = h("select", { name: "domain", required: true });
  const taken = h("small", { class: "form-error", hidden: true });
  let domains = [];
  const noDomains = h("small", { class: "form-error", hidden: true }, "An administrator switches on the domains that sites can get an address under, on the administration page under Netlify.");
  const checkTaken = () => {
    const address = `${subdomain.value}.${domain.value}`;
    const used = Boolean(subdomain.value) && domains.some((d) => d.name === domain.value && d.taken.includes(address));
    taken.hidden = !used;
    taken.textContent = used ? `${address} is in use already.` : "";
  };
  subdomain.addEventListener("input", checkTaken);
  domain.addEventListener("change", checkTaken);

  // A site of its own is a new one, or one that is on Netlify already and
  // is built from this repository.
  const NEW_SITE = "";
  const existing = h("select", { name: "existing" }, h("option", { value: NEW_SITE }, "A new site"));
  const existingHelp = h("small", {});
  let existingSites = [];
  const newSiteFields = h("fieldset", { class: "env-fields" });
  const pickedSite = () => existingSites.find((x) => x.id === existing.value);
  const checkExisting = () => {
    const picked = pickedSite();
    newSiteFields.hidden = newSiteFields.disabled = Boolean(picked);
    existingHelp.textContent = !picked
      ? existingSites.length
        ? "Or pick a site that is on Netlify already and is built from this repository."
        : "No site in this account is built from this repository yet, so a new one is made."
      : picked.main
        ? `${picked.name} is deployed from the main branch now, which every merged change is on. As an environment it is deployed from the branch you pick above: Sprintless sets that on Netlify, and the site holds what it held until a change is released to it.`
        : `${picked.name} is deployed from the branch ${picked.branch}. Pick that branch above to leave the site as it is; with another one, Sprintless sets the site on Netlify to be deployed from it.`;
    // The branch it is deployed from already is the one to keep.
    if (picked && !picked.main && [...branch.options].some((o) => o.value === picked.branch && !o.disabled)) chosenBranch = branch.value = picked.branch;
  };
  existing.addEventListener("change", checkExisting);
  fill(
    newSiteFields,
    h(
      "label",
      {},
      h("span", {}, "Address"),
      h("span", { class: "address-pick" }, subdomain, h("b", { "aria-hidden": "true" }, "."), domain),
      taken,
      noDomains,
      h("small", {}, "A name of your choice under one of the domains an administrator has switched on. It can have dots in it, as test1.staging. Sprintless makes the site there, points the address at it and asks for its certificate.")
    )
  );

  // What Netlify has in the account that is picked, asked for when it is needed.
  const asked = {};
  const ask = async (select, what, draw) => {
    if (editing || asked[what] === account.value) return;
    asked[what] = account.value;
    fill(select, h("option", { value: "" }, "Asking Netlify…"));
    select.disabled = true;
    try {
      draw(await api("GET", `/api/netlify/${encodeURIComponent(account.value)}/${what}`));
      select.disabled = false;
    } catch (err) {
      asked[what] = null;
      fill(select, h("option", { value: "" }, err.message));
    }
  };
  const askNetlify = () => {
    if (kind === "netlify-subsite") {
      ask(site, "sites", (sites) => {
        hosts = sites;
        drawHosts();
        checkHost();
      });
    }
    if (kind === "netlify-site" && !editing && asked.existing !== account.value) {
      asked.existing = account.value;
      api("GET", `/api/projects/${p.id}/netlify/${encodeURIComponent(account.value)}/sites`, undefined, false)
        .then((found) => {
          existingSites = found;
          fill(existing, h("option", { value: NEW_SITE }, "A new site"), found.map((x) => h("option", { value: x.id }, `${x.name} · ${x.url.replace(/^https?:\/\//, "")}`)));
          checkExisting();
        })
        .catch(() => (asked.existing = null));
    }
    if (kind === "netlify-site") {
      ask(domain, "domains", (found) => {
        domains = found;
        fill(domain, found.length ? found.map((d) => h("option", { value: d.name }, d.name)) : h("option", { value: "" }, "No domain is switched on for sites here"));
        noDomains.hidden = found.length > 0;
        checkTaken();
      });
    }
  };
  account.addEventListener("change", askNetlify);

  // Each kind has its own fields. The ones that are not shown are switched
  // off, so they are neither asked for nor sent.
  const group = (...children) => h("fieldset", { class: "env-fields", hidden: true, disabled: true }, children);
  const fields = {
    branch: group(h("label", {}, h("span", {}, "Address"), url, h("small", {}, "Where it can be seen. Leave it out if you do not know yet."))),
    "netlify-subsite": group(
      h(
        "div",
        { class: "task-columns" },
        h("label", {}, h("span", {}, "Site"), site, waits, makeReady, h("small", {}, "The site it is served under a path of.")),
        h("label", {}, h("span", {}, "Path"), path, h("small", {}, "One word after a slash. The site must have no page there."))
      ),
      !editing && h("div", { class: "form-note" }, subsitesHelp())
    ),
    "netlify-site": group(
      editing
        ? h("label", {}, h("span", {}, "Address"), h("input", { value: step.site?.address, disabled: true }))
        : [h("label", {}, h("span", {}, "Site"), existing, existingHelp), newSiteFields],
      !editing &&
        h(
          "div",
          { class: "form-note" },
          h("small", {}, "Other environments can be subsites of it once it is deployed. If its repository lacks the edge function for that, Sprintless starts a change that adds it.")
        )
    ),
  };
  const accountField = h("label", { hidden: true }, h("span", {}, "Netlify account"), account);
  const locked = h("p", { class: "form-note" }, "The kind, the branch and what it is on Netlify were settled when it was added. For another of those, add a new environment." + (step?.subsite || step?.site ? " Who can see it can be changed at any time." : ""));

  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const heading = h("h2", {});
  const kinds = h(
    "fieldset",
    { class: "env-page" },
    h("div", { class: "form-label" }, "What kind of environment is it?"),
    ENVIRONMENT_KINDS.map((k) => {
      // A site on Netlify needs an account there to be put on.
      const off = !editing && k.id !== "branch" && !accounts.length;
      return h(
        "label",
        { class: "choice" },
        h("input", { type: "radio", name: "kind", value: k.id, checked: k.id === kind, disabled: off || editing, onchange: () => (kind = k.id) }),
        h("span", {}, k.title),
        h("small", {}, k.text, off && (state.demo ? " Not for made-up projects." : " An administrator adds an account on Netlify on the administration page first."))
      );
    }),
    editing && h("p", { class: "form-note" }, "The kind of an environment cannot be changed. Add a new environment for another kind.")
  );
  const settings = h(
    "fieldset",
    { class: "env-page", hidden: true, disabled: true },
    h(
      "div",
      { class: "task-columns" },
      h("label", {}, h("span", {}, "Name"), name, h("small", {}, "What it is called in the pipeline.")),
      h("label", {}, h("span", {}, "Branch"), branch, branchHelp)
    ),
    accountField,
    Object.values(fields),
    accessField,
    editing
      ? locked
      : h("p", { class: "form-note" }, "It gets a gate of its own in the pipeline. Add approvals and drag tests into that gate once the environment is there; until then a merged change is released right away.")
  );
  const backButton = h("button", { type: "button", class: "back", onclick: () => show(1) }, "‹ Back");
  const submit = h("button", { type: "submit", class: "primary" });
  let page = 1;
  function show(n) {
    page = n;
    error.hidden = true;
    kinds.hidden = n !== 1;
    // The kinds are only switched off while they are out of sight: when an
    // environment is changed, each of them is switched off by itself.
    kinds.disabled = n !== 1;
    settings.hidden = settings.disabled = n !== 2;
    backButton.hidden = n !== 2;
    fill(heading, n === 1 ? (editing ? step.name : "New environment") : kindOf().title, h("span", { class: "step" }, `Step ${n} of 2`));
    submit.textContent = n === 1 ? "Next" : editing ? "Save" : "Add environment";
    submit.disabled = false;
    if (n !== 2) return;
    checkHost();
    for (const [id, el] of Object.entries(fields)) el.hidden = el.disabled = id !== kind;
    accountField.hidden = !onNetlify() || accounts.length < 2;
    accessField.hidden = access.disabled = !onNetlify();
    explainAccess();
    askBranches();
    branchHelp.textContent = editing
      ? "The branch it is deployed from."
      : "One the repository has, or a new one made from the main branch. " +
        (kind === "branch" ? "Set it as the branch to deploy where the site is hosted." : kind === "netlify-subsite" ? "The subsite is deployed from it." : "The site is deployed from it.");
    askNetlify();
    name.focus();
  }
  const el = h(
    "form",
    {
      class: "environment-form add-project",
      onsubmit: async (e) => {
        e.preventDefault();
        if (page === 1) return show(2);
        const body = { kind, name: name.value, branch: branch.value, url: "" };
        if (kind === "branch") body.url = url.value;
        if (kind === "netlify-subsite") Object.assign(body, { netlify: account.value, site: site.value, path: path.value });
        const taking = kind === "netlify-site" && !editing && pickedSite();
        if (kind === "netlify-site") Object.assign(body, taking ? { netlify: account.value, existing: taking.id } : { netlify: account.value, domain: domain.value, subdomain: subdomain.value });
        error.hidden = true;
        submit.disabled = true;
        submit.textContent = editing ? "Saving…" : onNetlify() ? "Setting it up on Netlify…" : "Adding…";
        const changes = p.items.length;
        try {
          const at = `/api/projects/${p.id}/environments`;
          let updated = editing ? await api("PATCH", `${at}/${step.id}`, body) : await api("POST", at, body);
          // Who can see it is set on Netlify once the site is there. If
          // Netlify will not have it, the environment is as it was otherwise.
          const env = editing ? step : updated.steps.findLast((s) => s.kind === "environment");
          let refused = "";
          if (onNetlify() && access.value !== (env.access ?? "")) {
            submit.textContent = "Telling Netlify who can see it…";
            try {
              updated = await api("PUT", `${at}/${env.id}/access`, { access: access.value });
            } catch (err) {
              refused = err.message;
            }
          }
          state.projects = state.projects.map((x) => (x.id === updated.id ? updated : x));
          dialog.close();
          render();
          if (refused) return toast(`${body.name} is ${editing ? "saved" : "in the pipeline"}, but it is ${env.access || "public"} still. ${refused}`);
          if (editing) return;
          // It lands at the far end of the pipeline, so go there.
          document.querySelector(".new-env")?.scrollIntoView({ behavior: "smooth", inline: "end", block: "nearest" });
          good(
            kind === "netlify-subsite"
              ? `${body.name} is in the pipeline. Its site is being built on Netlify, and ${body.path} is handed over within a minute.`
              : taking
                ? `${body.name} is in the pipeline. It is the site ${taking.name} on Netlify, deployed from the branch ${body.branch}.` + (updated.items.length > changes ? " A change that lets it host subsites waits in the pipeline." : "")
              : kind === "netlify-site"
                ? `${body.name} is in the pipeline. Its site is being built on Netlify at ${body.subdomain}.${body.domain}; the certificate can take a few minutes.` +
                  (updated.items.length > changes ? " A change that lets it host subsites waits in the pipeline." : "")
                : state.demo
                  ? `${body.name} is in the pipeline.`
                  : `${body.name} is in the pipeline, and the branch ${body.branch} is on GitHub.`
          );
        } catch (err) {
          error.textContent = err.message;
          error.hidden = false;
          submit.disabled = false;
          submit.textContent = editing ? "Save" : "Add environment";
        }
      },
    },
    heading,
    kinds,
    settings,
    error,
    h("div", { class: "form-buttons" }, backButton, h("button", { type: "button", onclick: () => dialog.close() }, "Cancel"), submit)
  );
  dialog.classList.remove("wide");
  dialog.replaceChildren(el);
  dialog.showModal();
  // Someone who changes an environment has come for its settings.
  show(editing ? 2 : 1);
}

// openRemoveEnvironment asks before an environment is taken out again.
// ---- Secrets ----

// grantPicker is the roles and the people of a project as boxes to tick.
// Administrators always may, so they are ticked and cannot be taken off.
function grantPicker(p, label, chosen) {
  const admins = new Set(state.people.filter((x) => x.admin).map((x) => x.name));
  const people = state.people.map((x) => x.name).filter((name) => p.members.includes(name) && name !== p.creator && !admins.has(name));
  const has = (g) => chosen.some((c) => (c.role ?? "") === (g.role ?? "") && (c.user ?? "") === (g.user ?? ""));
  const box = (g, text) => h("label", { class: "grant" }, h("input", { type: "checkbox", checked: has(g) ? "" : null, "data-grant": JSON.stringify(g) }), text);
  const el = h(
    "fieldset",
    { class: "grants" },
    h("legend", {}, label),
    h(
      "label",
      { class: "grant always", title: "An administrator always may see and change the secrets" },
      h("input", { type: "checkbox", checked: "", disabled: "" }),
      admins.size ? `Administrators: ${[...admins].join(", ")}` : "Administrators"
    ),
    Object.entries(ROLES).map(([id, name]) => box({ role: id }, `Everyone who is ${name}`)),
    people.map((name) => box({ user: name }, name))
  );
  el.read = () => [...el.querySelectorAll("input:checked:not(:disabled)")].map((i) => JSON.parse(i.dataset.grant));
  return el;
}

// parseEnv reads the text of a .env file as pairs of a name and a value, in
// the order they stand. Empty lines and comments are passed over, and so is
// an export in front of a name. A value in quotes can run over several lines.
function parseEnv(text) {
  const src = text.replace(/\r\n?/g, "\n");
  const blank = /^[ \t]*(#.*)?$/;
  const pairs = [];
  let line = 1;
  for (let i = 0; i < src.length; ) {
    let end = src.indexOf("\n", i);
    if (end < 0) end = src.length;
    const rest = src.slice(i, end);
    if (!blank.test(rest)) {
      const m = rest.match(/^[ \t]*(?:export[ \t]+)?([A-Za-z_][A-Za-z0-9_]*)[ \t]*=[ \t]*/);
      if (!m) throw new Error(`Line ${line} is not a NAME=value. A name has letters, digits and underscores, and does not start with a digit.`);
      const start = i + m[0].length;
      const quote = src[start];
      let value = "";
      if (quote === '"' || quote === "'") {
        let k = start + 1;
        for (; src[k] !== quote; k++) {
          if (k >= src.length) throw new Error(`The quote that opens on line ${line} is never closed.`);
          // Between double quotes a backslash writes a new line, or keeps
          // the sign after it as it is. Between single ones nothing does.
          if (quote === '"' && src[k] === "\\" && k + 1 < src.length) {
            const next = src[++k];
            value += next === "n" ? "\n" : next === "r" ? "\r" : '\\"$'.includes(next) ? next : "\\" + next;
          } else value += src[k];
        }
        end = src.indexOf("\n", k);
        if (end < 0) end = src.length;
        line += src.slice(i, k).split("\n").length - 1;
        if (!blank.test(src.slice(k + 1, end))) throw new Error(`Line ${line} goes on after the quote is closed.`);
      } else {
        // Without quotes, a # after a space starts a comment.
        value = src.slice(start, end).replace(/(^|[ \t])#.*$/, "").trim();
      }
      pairs.push([m[1], value]);
    }
    i = end + 1;
    line++;
  }
  return pairs;
}

// formatEnv writes pairs of a name and a value as the text of a .env file,
// with quotes where a value needs them, the way the server writes the file.
function formatEnv(pairs) {
  return pairs
    .map(([name, value]) => {
      if (/^[A-Za-z0-9_./:@%+=,-]*$/.test(value)) return `${name}=${value}\n`;
      // Single quotes keep everything as it is, a $ included.
      if (!/['\n\r]/.test(value)) return `${name}='${value}'\n`;
      const escaped = value.replace(/[\\"$\n\r]/g, (c) => (c === "\n" ? "\\n" : c === "\r" ? "\\r" : "\\" + c));
      return `${name}="${escaped}"\n`;
    })
    .join("");
}

// openSecrets shows the secrets of an environment to those who may see
// them, and who may see them to whoever decides that.
async function openSecrets(step) {
  const dialog = document.getElementById("dialog");
  const p = project();
  const base = `/api/projects/${p.id}/environments/${encodeURIComponent(step.id)}`;
  const view = maySecrets(p, step.id, false);
  const edit = maySecrets(p, step.id, true);
  const grant = mayGrantSecrets(p);
  let values = {};
  let log = [];
  if (view) {
    try {
      ({ values, log } = await api("GET", `${base}/secrets`));
    } catch (err) {
      return toast(err.message);
    }
  }
  const local = p.steps.find((s) => s.kind === "environment") === step;
  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const rows = h("div", { class: "secret-rows" });
  const shown = h("input", { type: "checkbox", onchange: () => rows.querySelectorAll(".secret-value").forEach((i) => (i.type = shown.checked ? "text" : "password")) });
  const row = (name = "", value = "") => {
    // A box of one line cannot hold a value of several, so such a value is
    // kept beside its box, which shows the first line and is not typed in.
    const several = /[\n\r]/.test(value);
    const box = h("input", {
      class: "secret-value", type: shown.checked ? "text" : "password", value: several ? `${value.split(/[\n\r]/)[0]} …` : value, placeholder: "value", "aria-label": "Value", autocomplete: "off", spellcheck: "false",
      disabled: edit ? null : "", readonly: several, title: several ? "This value has several lines. Choose Edit as .env to change it." : null,
    });
    if (several) box.kept = value;
    const el = h(
      "div",
      { class: "secret-row" },
      h("input", {
        class: "secret-name", value: name, placeholder: "NAME", "aria-label": "Name", autocomplete: "off", spellcheck: "false", disabled: edit ? null : "",
        // Lines pasted from a .env file become a row each.
        onpaste: (e) => {
          let pairs;
          try {
            pairs = parseEnv(e.clipboardData.getData("text"));
          } catch {
            return;
          }
          if (!pairs.length) return;
          e.preventDefault();
          rows.append(...pairs.map(([key, value]) => row(key, value)));
          if (!el.querySelector(".secret-name").value) el.remove();
        },
      }),
      box,
      edit && h("button", { type: "button", class: "card-remove", title: "Remove", "aria-label": `Remove ${name || "this secret"}`, onclick: () => el.remove() }, "×")
    );
    return el;
  };
  const names = Object.keys(values).sort();
  rows.append(...names.map((n) => row(n, values[n])));
  if (edit && !names.length) rows.append(row());
  // The same secrets as the text of a .env file, to paste a whole file into
  // and to change the way a file is. Only one of the two is shown, and that
  // one is what is saved.
  const text = h("textarea", {
    class: "secret-text", hidden: true, rows: "12", wrap: "off", spellcheck: "false", autocomplete: "off", autocapitalize: "off",
    "aria-label": "The secrets as a .env file", placeholder: "NAME=value\nANOTHER='a value with spaces'", readonly: edit ? null : "",
  });
  // read returns what is shown, as pairs of a name and a value.
  const read = () => {
    const pairs = text.hidden
      ? [...rows.querySelectorAll(".secret-row")].map((r) => [r.querySelector(".secret-name").value.trim(), r.querySelector(".secret-value").kept ?? r.querySelector(".secret-value").value]).filter(([name]) => name)
      : parseEnv(text.value);
    const seen = new Set();
    for (const [name] of pairs) {
      if (seen.has(name)) throw new Error(`${name} is there twice.`);
      seen.add(name);
    }
    return pairs;
  };
  const addButton = edit && h("button", { type: "button", onclick: () => rows.append(row()) }, "+ Add secret");
  const shownLabel = h("label", { class: "grant" }, shown, "Show values");
  const asText = h(
    "button",
    {
      type: "button",
      title: "The values are shown as they are",
      onclick: () => {
        error.hidden = true;
        let pairs;
        try {
          pairs = read();
        } catch (err) {
          error.textContent = err.message;
          error.hidden = false;
          return;
        }
        const toText = text.hidden;
        if (toText) text.value = formatEnv(pairs);
        else {
          rows.replaceChildren(...pairs.map(([name, value]) => row(name, value)));
          if (edit && !pairs.length) rows.append(row());
        }
        text.hidden = !toText;
        rows.hidden = toText;
        shownLabel.hidden = toText;
        if (addButton) addButton.hidden = toText;
        asText.textContent = toText ? (edit ? "Edit as rows" : "Show as rows") : edit ? "Edit as .env" : "Show as .env";
        asText.title = toText ? "" : "The values are shown as they are";
        if (toText) text.focus();
      },
    },
    edit ? "Edit as .env" : "Show as .env"
  );
  const access = p.secretAccess[step.id] ?? { view: [], edit: [] };
  const viewers = grant && grantPicker(p, "May see them", access.view);
  const editors = grant && grantPicker(p, "May see and change them", access.edit);
  // GitHub can be given a copy, for what runs there. Not of local development.
  // Where a Gitea stands in for GitHub, there is nowhere to copy them to.
  const github = grant && !local && state.copiesSecrets && h("input", { type: "checkbox", checked: access.github ? "" : null });

  const el = h(
    "form",
    {
      class: "secrets-form",
      onsubmit: async (e) => {
        e.preventDefault();
        error.hidden = true;
        try {
          let updated;
          if (edit) {
            const next = Object.fromEntries(read());
            updated = await api("PUT", `${base}/secrets`, { values: next });
          }
          if (grant) updated = await api("PUT", `${base}/secret-access`, { view: viewers.read(), edit: editors.read(), github: github ? github.checked : Boolean(access.github) });
          if (updated) state.projects = state.projects.map((x) => (x.id === updated.id ? updated : x));
          dialog.close();
          render();
          // Whoever may now add secrets, and has none to look at yet, goes
          // straight on to adding them.
          const now = project();
          if (now && maySecrets(now, step.id, true) && (!edit || !now.secretVersions[step.id])) {
            await openSecrets(step);
            dialog.querySelector(".secret-name:not([disabled])")?.focus();
          }
        } catch (err) {
          error.textContent = err.message;
          error.hidden = false;
        }
      },
    },
    h("h2", {}, `Secrets of ${step.name}`),
    h(
      "p",
      { class: "form-note" },
      "What the software needs to run here and nobody else should read, such as API keys. They are kept encrypted in Sprintless's vault, not in the repository. ",
      local
        ? "The sprintless tool writes them to .env in the project's folder, on the machines of the developers who may see them."
        : "Whoever may see them can fetch them as a .env file."
    ),
    view
      ? [
          rows,
          text,
          h(
            "div",
            { class: "secret-tools" },
            addButton,
            asText,
            shownLabel,
            names.length > 0 && h("a", { href: `${base}/env`, download: `${step.id}.env`, title: "What is saved, as a .env file" }, "Download .env")
          ),
          !edit && h("p", { class: "form-note" }, "You may see these, not change them."),
          edit && !names.length && h("p", { class: "form-note" }, "There are none yet. Add the first one above, or choose Edit as .env and paste a whole .env file. Comments in it are not kept."),
        ]
      : h("p", { class: "form-note" }, "You decide who may see these, but are not one of them yourself. Tick yourself below to see them."),
    grant && [
      h("p", { class: "form-label" }, "Who may"),
      h("div", { class: "form-pair" }, viewers, editors),
      github &&
        h(
          "label",
          { class: "grant", title: "GitHub keeps them and never shows them again. Anyone who can write a workflow in the repository can use them there." },
          github,
          `Give GitHub a copy, for what runs in GitHub Actions as the environment ${step.id}`
        ),
      h(
        "p",
        { class: "form-note" },
        p.creator ? `${p.creator} created the project and always may.` : "Nobody is recorded as having created this project, so an administrator decides.",
        " Taking someone off does not make them forget a value they have seen: replace it where it comes from."
      ),
    ],
    log.length > 0 &&
      h(
        "details",
        { class: "secret-log" },
        h("summary", {}, "What has happened lately"),
        log.map((entry) =>
          h(
            "div",
            {},
            h("b", {}, entry.by || "Someone"),
            ` ${{ viewed: "looked at them", fetched: "had them written to a machine", copied: "had them copied to GitHub", changed: `changed ${(entry.names ?? []).join(", ")}` }[entry.what] ?? entry.what} `,
            h("span", { class: "muted", title: new Date(entry.at).toLocaleString() }, ago(entry.at))
          )
        )
      ),
    error,
    h(
      "div",
      { class: "form-buttons" },
      h("button", { type: "button", onclick: () => dialog.close() }, edit || grant ? "Cancel" : "Close"),
      (edit || grant) && h("button", { type: "submit", class: "primary" }, "Save")
    )
  );
  dialog.classList.add("wide");
  dialog.addEventListener("close", () => dialog.classList.remove("wide"), { once: true });
  fill(dialog, el);
  dialog.showModal();
}

function openRemoveEnvironment(step) {
  const dialog = document.getElementById("dialog");
  const projectId = state.projectId;
  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const el = h(
    "form",
    {
      onsubmit: async (e) => {
        e.preventDefault();
        try {
          const updated = await api("DELETE", `/api/projects/${projectId}/environments/${encodeURIComponent(step.id)}`);
          state.projects = state.projects.map((x) => (x.id === updated.id ? updated : x));
          dialog.close();
          render();
        } catch (err) {
          error.textContent = err.message;
          error.hidden = false;
        }
      },
    },
    h("h2", {}, `Take ${step.name} out of the pipeline?`),
    h(
      "p",
      { class: "form-note" },
      "Its gate and its release go with it. What the gate asked for is kept under “Tests not in pipeline”, and a change that waited there goes on. ",
      `The branch ${step.branch} is left as it is on GitHub.`,
      step.subsite && ` ${step.subsite.hostName} takes ${step.subsite.path} back within a minute; the subsite's own site is left as it is on Netlify.`,
      step.site && ` The site ${step.site.name} and its address ${step.site.address} are left as they are on Netlify.`
    ),
    error,
    h("div", { class: "form-buttons" }, h("button", { type: "button", onclick: () => dialog.close() }, "Cancel"), h("button", { type: "submit", class: "primary" }, "Take it out"))
  );
  dialog.classList.remove("wide");
  dialog.replaceChildren(el);
  dialog.showModal();
}

// openChangeForm starts a change. The developer sees the project's open
// requirements in the order they are to be done in, their own or everyone's,
// and moves the ones this change covers into its box. Claude then suggests a
// name and a description from them. It becomes a branch on the machine they
// are at.
function openChangeForm() {
  const dialog = document.getElementById("dialog");
  const projectId = state.projectId;
  const tasks = project()
    .epics.flatMap((e) => e.features.filter((f) => !f.itemId && f.status !== "done").map((f) => ({ ...f, epic: e.title, mine: assignees(f).includes(state.user) })))
    .sort((a, b) => (a.rank || 1e9) - (b.rank || 1e9));
  const included = new Set();
  let everyone = !tasks.some((f) => f.mine);
  const error = h("p", { class: "form-error", role: "alert", hidden: true });

  const open = h("div", { class: "task-box" });
  const chosen = h("div", { class: "task-box chosen" });
  const search = h("input", {
    type: "search",
    placeholder: "Search by title, number or epic",
    "aria-label": "Search the requirements",
    autocomplete: "off",
    oninput: () => draw(),
    // Enter in the search field is not Start.
    onkeydown: (e) => e.key === "Enter" && e.preventDefault(),
  });
  const scope = (label, all) =>
    h(
      "button",
      {
        type: "button",
        "aria-pressed": String(everyone === all),
        onclick: () => {
          everyone = all;
          for (const b of whose.children) b.setAttribute("aria-pressed", String(b === whose.children[all ? 1 : 0]));
          draw();
        },
      },
      label
    );
  const whose = h("div", { class: "scope", role: "group", "aria-label": "Whose requirements" }, scope("Mine", false), scope("Everyone's", true));

  const name = h("input", { name: "name", placeholder: "Gift card balance", required: true, autocomplete: "off" });
  const about = h("textarea", { name: "about", rows: "4", placeholder: "What this change does, in a sentence or two." });
  const drafting = h("small", { class: "drafting", role: "status" });
  const branchNote = `It keeps this name all the way to production, and becomes a branch on ${machine()}.`;
  drafting.textContent = branchNote;

  // The name and the description follow the requirements in the change until
  // the developer writes their own: a field is only filled while it is empty
  // or still holds what was last suggested.
  const suggested = { name: "", about: "" };
  const fill = (field, key, text) => {
    if (field.value.trim() !== "" && field.value !== suggested[key]) return;
    field.value = suggested[key] = text;
  };
  let asked = 0;
  async function draft() {
    const turn = ++asked;
    if (included.size === 0) {
      fill(name, "name", "");
      fill(about, "about", "");
      drafting.textContent = branchNote;
      return;
    }
    drafting.textContent = "Writing a name and a description from the requirements…";
    try {
      const got = await api("POST", `/api/projects/${projectId}/changes/draft`, { features: [...included] });
      if (turn !== asked) return;
      fill(name, "name", got.name || "");
      fill(about, "about", got.about || "");
      drafting.textContent = got.note ? `${got.note} ${branchNote}` : got.by ? `${got.by} suggested the name and the description. ${branchNote}` : branchNote;
    } catch (err) {
      if (turn === asked) drafting.textContent = branchNote;
    }
  }

  const move = (id, into) => {
    if (into === included.has(id)) return;
    if (into) included.add(id);
    else included.delete(id);
    draw();
    draft();
  };
  const task = (f) =>
    h(
      "button",
      {
        type: "button",
        class: "task",
        draggable: "true",
        title: included.has(f.id) ? "Take it out of the change" : "Include it in the change",
        onclick: () => move(f.id, !included.has(f.id)),
        ondragstart: (e) => e.dataTransfer.setData("text/plain", f.id),
      },
      h("span", { class: "item-ref" }, f.ref),
      h("span", { class: "task-title" }, f.title),
      h("small", {}, [f.epic, f.priority && `Priority: ${f.priority}`, assignees(f).length ? assignees(f).join(", ") : "Nobody's yet"].filter(Boolean).join(" · "))
    );
  function draw() {
    const words = search.value.toLowerCase().split(/\s+/).filter(Boolean);
    const out = tasks.filter((f) => !included.has(f.id));
    const shown = out.filter((f) => (everyone || f.mine) && words.every((w) => `${f.ref} ${f.title} ${f.epic}`.toLowerCase().includes(w)));
    const none = words.length
      ? "Nothing matches the search."
      : !out.length && tasks.length
        ? "All of them are in the change."
        : everyone
          ? "The project has no open requirements."
          : "No open requirements are assigned to you. Everyone's shows the rest.";
    open.replaceChildren(...(shown.length ? shown.map(task) : [h("small", {}, none)]));
    const inside = tasks.filter((f) => included.has(f.id));
    chosen.replaceChildren(...(inside.length ? inside.map(task) : [h("small", {}, "Click a requirement, or drag it here.")]));
  }
  for (const [box, into] of [
    [open, false],
    [chosen, true],
  ]) {
    box.addEventListener("dragover", (e) => e.preventDefault());
    box.addEventListener("drop", (e) => {
      e.preventDefault();
      const id = e.dataTransfer.getData("text/plain");
      if (tasks.some((f) => f.id === id)) move(id, into);
    });
  }
  draw();

  const el = h(
    "form",
    {
      class: "change-form",
      onsubmit: async (e) => {
        e.preventDefault();
        const body = { name: name.value, about: about.value, owner: state.user, machine: machine(), features: [...included] };
        try {
          const updated = await api("POST", `/api/projects/${projectId}/changes`, body);
          state.projects = state.projects.map((p) => (p.id === updated.id ? updated : p));
          dialog.close();
          render();
        } catch (err) {
          error.textContent = err.message;
          error.hidden = false;
        }
      },
    },
    h("h2", {}, "New change"),
    h(
      "div",
      { class: "task-columns" },
      h("div", {}, h("div", { class: "task-head" }, h("div", { class: "form-label" }, "Requirements"), whose), search, open),
      h("div", {}, h("div", { class: "task-head" }, h("div", { class: "form-label" }, "In this change")), chosen)
    ),
    h("label", {}, h("span", {}, "Name of change"), name, drafting),
    h("label", {}, h("span", {}, "Description"), about),
    error,
    h(
      "div",
      { class: "form-buttons" },
      h("button", { type: "button", onclick: () => dialog.close() }, "Cancel"),
      h("button", { type: "submit", class: "primary" }, "Start")
    )
  );
  dialog.classList.add("wide");
  dialog.replaceChildren(el);
  dialog.showModal();
}

// openNewBranch asks what a new branch is to be called, makes it in the
// repository from the main branch, and hands the branches there are, with
// the new one, to made. It opens on top of the window that asked for it.
function openNewBranch(p, made) {
  const sub = h("dialog", { class: "dialog sub-dialog" });
  const name = h("input", { name: "name", placeholder: "release", required: true, autocomplete: "off", maxlength: 100, pattern: "[A-Za-z0-9][A-Za-z0-9._\\-]*" });
  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const submit = h("button", { type: "submit", class: "primary" }, "Create branch");
  const form = h(
    "form",
    {
      onsubmit: async (e) => {
        e.preventDefault();
        e.stopPropagation();
        submit.disabled = true;
        submit.textContent = "Creating…";
        error.hidden = true;
        try {
          const found = await api("POST", `/api/projects/${p.id}/branches`, { name: name.value.trim() });
          made(found, name.value.trim());
          sub.close();
        } catch (err) {
          error.textContent = err.message;
          error.hidden = false;
          submit.disabled = false;
          submit.textContent = "Create branch";
        }
      },
    },
    h("h2", {}, "New branch"),
    h(
      "label",
      {},
      h("span", {}, "Name"),
      name,
      h("small", {}, `Made in ${p.repo} from the main branch, as it is now. Letters, digits, dots, hyphens and underscores.`)
    ),
    error,
    h("div", { class: "form-buttons" }, h("button", { type: "button", onclick: () => sub.close() }, "Cancel"), submit)
  );
  sub.append(form);
  sub.addEventListener("close", () => sub.remove());
  document.body.append(sub);
  sub.showModal();
  name.focus();
}

// openChange shows one change as it is: what it is, where it has got to, and
// its journey: every gate it has been through and the one it is at, with how
// each check went. A check opens on what it printed.
async function openChange(id) {
  const dialog = document.getElementById("dialog");
  const projectId = state.projectId;
  const p = project();
  const item = p.items.find((i) => i.id === id);
  if (!item) return;
  state.itemId = id;
  render();
  // The runs that are kept of it, the newest of each check first.
  const latest = new Map();
  try {
    for (const run of await api("GET", `/api/projects/${projectId}/items/${encodeURIComponent(id)}/runs`, undefined, false)) {
      if (!latest.has(run.requirementId)) latest.set(run.requirementId, run);
    }
  } catch (err) {
    // The journey is still worth showing without them.
  }
  const close = () => dialog.close();
  // A change of yours still in development can be submitted or deleted from here.
  const local = item.kind === "branch" && item.owner === state.user;
  const unpassed = (item.checks || []).filter((c) => c.status !== "passed").map((c) => c.name);

  const checkRow = (c, live) => {
    const run = latest.get(c.requirementId);
    const more = h("div", { class: "journey-more", hidden: true });
    let loaded = false;
    const open = async () => {
      more.hidden = !more.hidden;
      row.setAttribute("aria-expanded", String(!more.hidden));
      if (loaded || more.hidden) return;
      loaded = true;
      let full = null;
      if (run) {
        try {
          full = await api("GET", `/api/projects/${projectId}/runs/${run.id}`);
        } catch (err) {
          full = null;
        }
      }
      const facts = full
        ? [
            ["How it went", full.summary],
            ["Commit", full.commit],
            ["Ran on", [full.machine, full.runsOn].filter(Boolean).join(", ")],
            ["Started by", full.by],
            ["When", new Date(full.at).toLocaleString()],
          ]
        : [["How it went", c.summary]];
      const log = full?.log || c.log;
      fill(
        more,
        h(
          "dl",
          { class: "run-facts" },
          facts.filter(([, value]) => value).map(([name, value]) => [h("dt", {}, name), h("dd", {}, value)])
        ),
        log
          ? h("pre", { class: "run-log", tabindex: "0" }, log)
          : h(
              "p",
              { class: "form-note" },
              c.kind === "approval"
                ? c.status === "passed"
                  ? "It was approved."
                  : `It waits for ${c.user || ROLES[c.role] || "an approval"}.`
                : c.status === "waiting"
                  ? "It has not run yet."
                  : c.status === "running"
                    ? "It is running now."
                    : "Nothing it printed has been kept. Runs on GitHub are kept by GitHub."
            )
      );
    };
    const row = h(
      "button",
      { type: "button", class: "run-row journey-row", "aria-expanded": "false", onclick: open },
      pill(c.status, STATUS_LABEL[c.status]),
      h("span", { class: "pick-name" }, h("b", { class: `card-kind ${c.kind}` }, kindIcon(c.kind)), " ", c.name),
      h("span", { class: "run-when", title: run ? new Date(run.at).toLocaleString() : null }, run ? ago(run.at) : ""),
      h("span", { class: "pick-about" }, c.summary || (run ? ranOn(run) : ""))
    );
    // What went wrong is what there is to see when a check failed.
    if (live && c.status === "failed") open();
    return [
      row,
      // A test that failed can be run again as it is, without a new
      // commit: after a secret was put right, say.
      live && mayRerun(c) && h("div", { class: "journey-act" }, rerunButton(item, c, () => openChange(id))),
      live &&
        c.kind === "approval" &&
        c.status === "waiting" &&
        !c.later &&
        mayApprove(c) &&
        h(
          "div",
          { class: "journey-act" },
          previewButton(project(), item, c),
          h(
            "button",
            {
              type: "button",
              class: "approve",
              onclick: async () => {
                await change("POST", `/items/${id}/approvals`, { requirementId: c.requirementId });
                openChange(id);
              },
            },
            "Approve"
          )
        ),
      more,
    ];
  };
  const stage = (title, when, checks, live) =>
    h(
      "section",
      { class: `journey-stage${live ? " now" : ""}` },
      h("h3", {}, title, when && h("span", { class: "run-when", title: new Date(when).toLocaleString() }, ago(when))),
      checks.length ? h("div", { class: "run-list" }, checks.map((c) => checkRow(c, live))) : h("p", { class: "form-note" }, "This gate asks for nothing.")
    );

  const where = placeOf(p, item);
  const now = !where.gate
    ? "Through the whole pipeline."
    : where.gate.local
      ? `On ${item.owner}'s machine, in development.`
      : where.env
        ? [`In ${where.env.name}, until it is marked ready. `, where.env.url ? h("a", { href: link(where.env.url), target: "_blank", rel: "noopener" }, `${where.env.url} ↗`) : "It has no address to open yet."]
        : where.check
          ? `At ${where.gate.name}: ${where.check.status === "failed" ? "failed" : where.check.status === "running" ? "running" : "waiting for"} ${where.check.name}.`
          : `At ${where.gate.name}.`;

  const el = h(
    "div",
    { class: "runs change-view" },
    h("h2", {}, item.title, h("span", { class: "item-ref" }, item.ref), item.draft && h("span", { class: "draft-mark" }, "Draft"), pill(item.state, STATE_LABEL[item.state])),
    h(
      "dl",
      { class: "run-facts" },
      [
        ["Where it is", now],
        ["Running at", previewLink(p, item, "fact-link")],
        ["What it does", item.about],
        ["Covers", item.features.map((f) => `${f.ref} ${f.title}`).join(", ")],
        ["By", item.owner],
        ["Branch", item.branch],
        ["Merged as", item.commit],
        ["Problem", item.problem],
      ]
        .filter(([, value]) => value)
        .map(([name, value]) => [h("dt", {}, name), h("dd", {}, value)])
    ),
    h("div", { class: "form-label" }, "Its journey"),
    h(
      "div",
      { class: "journey" },
      (item.journey || []).map((g) => stage(`Passed ${g.name}`, g.at, g.checks || [], false)),
      where.gate ? stage(`Now at ${where.gate.name}`, null, item.checks, true) : h("p", { class: "form-note" }, "It has been through every gate.")
    ),
    h(
      "div",
      { class: "form-buttons" },
      dragOf(item)?.kind === "submitted" &&
        h(
          "button",
          {
            type: "button",
            title: words("Back to Your changes, to be changed and submitted again. Its pull request on GitHub is closed; the branch stays."),
            onclick: async () => {
              await change("POST", `/items/${id}/back`);
              close();
            },
          },
          "Move back to development"
        ),
      local &&
        h(
          "button",
          { type: "button", class: "danger-quiet", title: `Delete ${item.title} and its branch`, onclick: () => (dialog.classList.remove("wide"), openDeleteChange(item)) },
          "Delete change"
        ),
      mayReady(item) && readyButton(item, close),
      h("button", { type: "button", onclick: close }, "Close"),
      local &&
        h(
          "button",
          {
            type: "button",
            class: "primary",
            disabled: stillTesting(item).failed.length > 0,
            title: stillTesting(item).failed.length ? `Failed: ${stillTesting(item).failed.join(", ")}` : unpassed.length ? words(`Still running: ${unpassed.join(", ")}. It is submitted when they have passed`) : words("Submit it as a pull request"),
            onclick: () => (dialog.classList.remove("wide"), openPullRequestForm(item)),
          },
          words("Submit pull request")
        )
    )
  );
  dialog.classList.add("wide");
  dialog.replaceChildren(el);
  dialog.addEventListener(
    "close",
    () => {
      // Another window may have taken its place by then.
      if (state.itemId === id && !dialog.open) {
        state.itemId = null;
        render();
      }
    },
    { once: true }
  );
  if (!dialog.open) dialog.showModal();
}

// openCommitFirst asks before a change that is not clean is submitted: the
// work on the machine that GitHub does not have is committed and pushed
// along with it. Claude writes the commit message where the server has a
// key, and the commit is named after the change where it has none. A machine
// that is not connected cannot commit, so there the change stays.
function openCommitFirst(item) {
  const dialog = document.getElementById("dialog");
  const has = Object.keys(project().checkouts).find((m) => project().checkouts[m] === item.id);
  const on = Object.keys(project().checkouts).find((m) => project().checkouts[m] === item.id && myMachines().includes(m));
  const can = on && online(on);
  const el = h(
    "form",
    {
      onsubmit: (e) => {
        e.preventDefault();
        openPullRequestForm(item, true);
      },
    },
    h("h2", {}, words(`“${item.title}” is not clean`)),
    h("p", { class: "form-note" }, h("b", {}, item.title), ` · ${item.ref}`),
    h("p", {}, words(`${on || has || "The machine"} has work that is not on GitHub yet: ${item.unsynced}.`)),
    can
      ? h(
          "p",
          {},
          words("If you submit the change, your local changes are committed and pushed to GitHub. "),
          state.info?.coder?.claude ? "Claude writes the commit message from what you changed. " : words(`The commit is called “${item.title}”. `),
          "Do you want that?"
        )
      : h("p", { class: "form-warning" }, words(`Open sprintless on ${on || has || "the machine it is on"}, and it can be committed, pushed and submitted from here.`)),
    h(
      "div",
      { class: "form-buttons" },
      h("button", { type: "button", onclick: () => dialog.close() }, can ? "Cancel" : "Close"),
      can && h("button", { type: "submit", class: "primary" }, "Yes, commit and push")
    )
  );
  dialog.classList.remove("wide");
  dialog.replaceChildren(el);
  if (!dialog.open) dialog.showModal();
}

// openPullRequestForm asks the one thing there is to decide when a change
// leaves the machine: may it be merged, or is it only there to be looked at.
function openPullRequestForm(item, agreed = false) {
  const dialog = document.getElementById("dialog");
  // A change that is not clean is asked about first: submitting it commits
  // and pushes what the machine has that GitHub does not.
  const fresh = project().items.find((i) => i.id === item.id) ?? item;
  if (fresh.unsynced && !agreed) return openCommitFirst(fresh);
  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const choice = (value, title, text, checked) =>
    h("label", { class: "choice" }, h("input", { type: "radio", name: "draft", value, checked }), h("span", {}, title), h("small", {}, text));
  const el = h(
    "form",
    {
      onsubmit: async (e) => {
        e.preventDefault();
        const draft = new FormData(el).get("draft") === "yes";
        const now = project().items.find((i) => i.id === item.id) ?? item;
        // What the machine has that GitHub does not goes along: what is
        // not committed is committed, under the name of the change, and the
        // sprintless tool there pushes it and runs the tests on it. It is
        // submitted when they have passed.
        if (now.unsynced) {
          const on = Object.keys(project().checkouts).find((m) => project().checkouts[m] === item.id && myMachines().includes(m));
          if (!on || !online(on)) {
            error.textContent = words(`“${item.title}” has work that is not on GitHub yet: ${now.unsynced}. Open sprintless on ${on || "the machine it is on"}, and it can be committed and submitted from here.`);
            error.hidden = false;
            return;
          }
          let commit;
          try {
            // Claude writes the message from what has changed; the name
            // of the change is what the server falls back on.
            const made = await api("POST", `/api/projects/${state.projectId}/coder/${encodeURIComponent(on)}/commit`, { message: item.title, write: true }, state.info?.coder?.claude ? "Claude is writing the commit message…" : "Committing…");
            commit = made.commit;
            if (made.message) toast(words(`Committed as “${made.message.split("\n")[0]}”. It is pushed now.`), "note");
          } catch (err) {
            // Everything is committed already, and only yet to be pushed.
            if (!/nothing has changed/.test(err.message)) {
              error.textContent = words(`What is not committed on ${on} could not be committed: ${err.message}`);
              error.hidden = false;
              return;
            }
          }
          dialog.close();
          state.itemId = item.id;
          return queueSubmit(item, draft, commit, true);
        }
        // With tests still running, it is submitted when they have passed.
        if (stillTesting(now).pending.length && !stillTesting(now).failed.length) {
          dialog.close();
          state.itemId = item.id; // so the tests show how this change is doing
          return queueSubmit(item, draft);
        }
        try {
          const updated = await api("POST", `/api/projects/${state.projectId}/items/${item.id}/pull-request`, { draft });
          state.projects = state.projects.map((p) => (p.id === updated.id ? updated : p));
          dialog.close();
          render();
        } catch (err) {
          error.textContent = err.message;
          error.hidden = false;
        }
      },
    },
    h("h2", {}, words("Submit pull request")),
    h("p", { class: "form-note" }, h("b", {}, item.title), ` · ${item.ref}`, item.features.length > 0 && ` · closes ${item.features.map((f) => f.ref).join(" ")}`),
    choice("no", "Ready to merge", "It is merged by itself as soon as everything in the next gate is met.", true),
    choice("yes", "Draft", words("It stays in Sprintless: it gets a preview and is tested, and becomes a pull request on GitHub when you mark it ready.")),
    stillTesting(item).pending.length > 0 &&
      h("p", { class: "form-note testing-note" }, spinner(), words(` Still running: ${stillTesting(item).pending.join(", ")}. It is submitted as soon as they have passed, and not at all if one fails. Keep this page open.`)),
    item.unsynced &&
      h("p", { class: "form-note" }, words(`${Object.keys(project().checkouts).find((m) => project().checkouts[m] === item.id) || "The machine"} has work that is not on GitHub yet: ${item.unsynced}. It is committed${state.info?.coder?.claude ? ", with a message Claude writes," : ` as “${item.title}”`} and pushed, and the pull request is submitted when the tests have passed on it. Keep this page open.`)),
    error,
    h(
      "div",
      { class: "form-buttons" },
      h("button", { type: "button", onclick: () => dialog.close() }, "Cancel"),
      h("button", { type: "submit", class: "primary" }, stillTesting(item).pending.length ? "Submit when the tests pass" : words("Submit pull request"))
    )
  );
  dialog.classList.remove("wide");
  dialog.replaceChildren(el);
  if (!dialog.open) dialog.showModal();
}

// openInstall shows the one line that puts the sprintless tool on a machine.
async function openInstall() {
  const dialog = document.getElementById("dialog");
  let command = `curl -fsSL ${location.origin}/install.sh | sh`;
  // Signed in, the line carries a token that says the machine is yours.
  if (state.me.login) {
    try {
      const { token } = await api("POST", "/api/me/machine-token");
      command = `curl -fsSL ${location.origin}/install.sh | SPRINTLESS_TOKEN=${token} sh`;
    } catch (err) {
      return toast(err.message);
    }
  }
  const copy = h(
    "button",
    {
      type: "button",
      class: "primary",
      onclick: async () => {
        await navigator.clipboard.writeText(command);
        copy.textContent = "Copied";
      },
    },
    "Copy"
  );
  dialog.classList.remove("wide");
  dialog.replaceChildren(
    h(
      "div",
      {},
      h("h2", {}, "Get sprintless on your machine"),
      h(
        "p",
        { class: "form-note" },
        "Run this in a terminal on the machine you develop on, Linux or a Mac.",
        state.me.login && " The line is yours alone: it lets a machine act as you, so do not pass it on."
      ),
      h("pre", { class: "command" }, command),
      h(
        "p",
        { class: "form-note" },
        "It installs the sprintless tool. While ",
        h("code", {}, "sprintless"),
        " is open in a terminal, it keeps the project folders, switches branches, runs the checks and tells this server how it goes, and it keeps itself up to date with this server."
      ),
      h("div", { class: "form-buttons" }, h("button", { type: "button", onclick: () => dialog.close() }, "Close"), copy)
    )
  );
  dialog.showModal();
}

// The tool on the developers' machines reports while you look, so ask the
// server now and then and redraw when something is different.
setInterval(async () => {
  const busy = () => state.drag || document.hidden || document.getElementById("dialog").open;
  if (busy() || !state.me.name && state.me.login) return;
  try {
    const [projects, people, shown] = await Promise.all([
      api("GET", "/api/projects", undefined, false),
      api("GET", "/api/people", undefined, false),
      api("GET", "/api/previews", undefined, false).catch(() => state.shown),
    ]);
    if (busy()) return;
    if (JSON.stringify([projects, people, shown]) !== JSON.stringify([state.projects, state.people, state.shown])) {
      toldDeploys(state.projects, projects);
      [state.projects, state.people, state.shown] = [projects, people, shown];
      render();
    }
    // What waited for its tests is submitted once they have passed.
    submitQueued();
  } catch {
    // The next round will tell.
  }
}, 3000);

for (const button of document.querySelectorAll("[data-add]")) {
  button.addEventListener("click", () => openForm(button.dataset.add));
}

// ---- Scroll bar ----
//
// The bar under the pipeline is a small map of it: every step is drawn to
// scale and the thumb is the part you can see. Drag the thumb or click the map.

const minimap = document.getElementById("minimap");
const thumb = h("div", { class: "minimap-thumb" });

function drawMinimap() {
  const pipeline = document.getElementById("pipeline");
  const full = pipeline.scrollWidth;
  minimap.hidden = full <= pipeline.clientWidth + 1;
  if (minimap.hidden) return;
  const percent = (px) => `${(px / full) * 100}%`;
  minimap.replaceChildren(
    ...[...pipeline.querySelectorAll("[data-step]")].map((el) =>
      h(
        "div",
        { class: `mini mini-${el.dataset.step}`, style: `left: ${percent(el.offsetLeft)}; width: ${percent(el.offsetWidth)}` },
        (el.dataset.step === "env" || el.dataset.step === "local") && el.dataset.name
      )
    ),
    thumb
  );
  moveThumb();
}

function moveThumb() {
  const pipeline = document.getElementById("pipeline");
  thumb.style.left = `${(pipeline.scrollLeft / pipeline.scrollWidth) * 100}%`;
  thumb.style.width = `${(pipeline.clientWidth / pipeline.scrollWidth) * 100}%`;
}

{
  const pipeline = document.getElementById("pipeline");
  pipeline.addEventListener("scroll", moveThumb);
  new ResizeObserver(drawMinimap).observe(pipeline);

  let grip = null; // where on the thumb it is held, in pixels from its left edge
  const follow = (e) => {
    const track = minimap.getBoundingClientRect();
    pipeline.scrollLeft = ((e.clientX - track.left - grip) / track.width) * pipeline.scrollWidth;
  };
  minimap.addEventListener("pointerdown", (e) => {
    if (e.button !== 0) return;
    const box = thumb.getBoundingClientRect();
    // A click outside the thumb centres the thumb there first.
    grip = e.target === thumb ? e.clientX - box.left : box.width / 2;
    minimap.setPointerCapture(e.pointerId);
    minimap.classList.add("holding");
    follow(e);
  });
  minimap.addEventListener("pointermove", (e) => grip !== null && follow(e));
  const release = () => {
    grip = null;
    minimap.classList.remove("holding");
  };
  minimap.addEventListener("pointerup", release);
  minimap.addEventListener("pointercancel", release);
}

// Slide the pipeline sideways by dragging its background.
{
  const pipeline = document.getElementById("pipeline");
  let from = null; // where the slide started: pointer x and scroll position
  pipeline.addEventListener("pointerdown", (e) => {
    if (e.button !== 0 || e.target.closest('[draggable="true"], button, a')) return;
    from = { x: e.clientX, scroll: pipeline.scrollLeft };
    pipeline.setPointerCapture(e.pointerId);
    pipeline.classList.add("sliding");
  });
  pipeline.addEventListener("pointermove", (e) => {
    if (from) pipeline.scrollLeft = from.scroll - (e.clientX - from.x);
  });
  const stop = () => {
    from = null;
    pipeline.classList.remove("sliding");
  };
  pipeline.addEventListener("pointerup", stop);
  pipeline.addEventListener("pointercancel", stop);
}
start();
