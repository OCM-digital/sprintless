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
  open: load("sprintless.open", []), // the projects that have a tab in the top bar
  itemId: null, // the item whose results are shown on the pipeline
  drag: null, // what is being dragged: {id, kind}, kind being a requirement kind, "action" or "feature"
  requirementView: load("sprintless.requirementView", "epics"), // the requirements as a tree of epics, or as a board
  folded: load("sprintless.folded", []), // the epics that are folded in the epic view
};

const KIND_MARK = { suite: "T", approval: "A", review: "AI" };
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
};
// An approval is given by the person it names, or by anyone with the role it
// names. On a server nobody signs in to, anyone may.
const mayApprove = (c) => !state.me.login || (c.user ? c.user === state.user : has(c.role || "owner"));
// Secrets: whoever created the project decides who may see and change them,
// per environment; so does an administrator. Whoever may change may see.
const grantsMe = (grants) => (grants ?? []).some((g) => (g.user ? g.user === state.user : state.me.roles.includes(g.role)));
const mayGrantSecrets = (p) => !state.me.login || state.me.admin || p.creator === state.user;
const maySecrets = (p, envId, edit) =>
  !state.me.login || p.creator === state.user || grantsMe(p.secretAccess[envId]?.edit) || (!edit && grantsMe(p.secretAccess[envId]?.view));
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
const TABS = { pipeline: "Pipeline", requirements: "Requirements", tech: "Tech" };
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

async function api(method, path, body) {
  const res = await fetch(path, {
    method,
    headers: body ? { "Content-Type": "application/json" } : undefined,
    body: body ? JSON.stringify(body) : undefined,
  });
  const data = await res.json().catch(() => ({}));
  // Signed out since the page was opened, here or by the server.
  if (res.status === 401) showSignIn();
  if (!res.ok) throw new Error(data.error || `The server answered ${res.status}`);
  return data;
}

let toastTimer;
function toast(message) {
  const el = document.getElementById("toast");
  el.textContent = message;
  el.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (el.hidden = true), 4000);
}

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
const machine = () => (myMachines().includes(state.machines[state.user]) ? state.machines[state.user] : myMachines()[0]);
// A machine is online while the sprintless tool on it keeps telling the server so.
const online = (m) => Boolean(state.people.find((x) => x.name === state.user)?.online?.includes(m));
const selectedItem = () => project().items.find((i) => i.id === state.itemId);

const gates = (p) => p.steps.filter((s) => s.kind === "gate");
// A runner that needs the developer can only be used by a step they are at.
// The checks done while developing happen only on the developer's machine.
const canRun = (step, runner) => (step.local ? Boolean(runner.developer) : step.developer || !runner.developer);
// Where a requirement in a gate can be met: an AI review only where an agent
// can run, an approval never on the developer's own machine.
const canPlace = (gate, runner, kind) =>
  canRun(gate, runner) && (kind !== "review" || runner.reviews) && (kind !== "approval" || !runner.developer);

function pill(kind, label) {
  return h("span", { class: `pill ${kind}` }, label);
}

// ---- Drag and drop ----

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

// ---- Requirement cards ----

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
      h("span", { class: "card-kind", title: KIND_TITLE[req.kind] }, KIND_MARK[req.kind]),
      h("span", { class: "card-name" }, req.name),
      addedBy && h("span", { class: "new-mark", title: `Added by the change “${addedBy.title}”, and in no gate yet` }, "New"),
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
        pill(check.status, STATUS_LABEL[check.status]),
        // What an AI review found, in the line it gives.
        req.kind === "review" && check.summary && h("span", { class: "card-summary", title: check.summary }, check.summary),
        req.kind === "approval" &&
          check.status === "waiting" &&
          mayApprove(check) &&
          h(
            "button",
            { class: "approve", onclick: () => change("POST", `/items/${state.itemId}/approvals`, { requirementId: req.id }) },
            "Approve"
          )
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

// link makes an address something to click. One without a scheme is on the
// web, unless it is this machine.
const link = (url) => (url.includes("://") ? url : `${/^(localhost|127\.|\[::1\])/.test(url) ? "http" : "https"}://${url}`);

// environmentEl draws an environment. The one the selected change can be
// seen in is yellow and says so, with its address as a link.
function environmentEl(step, column, shows) {
  // Only an environment that was added here can be taken out again.
  const edit = step.branch &&
    can.pipeline() && [
      h("button", { class: "card-remove card-edit", title: "Change its name and settings", "aria-label": `Change ${step.name}`, onclick: () => openEnvironmentForm(step) }, "✎"),
      h("button", { class: "card-remove", title: "Take out of the pipeline", "aria-label": `Take ${step.name} out of the pipeline`, onclick: () => openRemoveEnvironment(step) }, "×"),
    ];
  const version = step.version && h("span", { class: "env-version", title: step.branch ? `The commit the branch ${step.branch} is at` : null }, step.version);
  if (shows)
    return h(
      "div",
      { class: "env shows", style: at(column, ENV_ROW) },
      h("span", { class: "env-shows", title: shows.title }, shows.draft ? `Preview of ${shows.title}` : `${shows.title} is here`),
      h("span", { class: "env-top" }, h("span", { class: "env-name" }, step.name), version, secretsButton(step), edit),
      step.url
        ? h("a", { class: "env-link", href: link(step.url), target: "_blank", rel: "noopener", title: `Open ${step.url}` }, `${step.url} ↗`)
        : h("span", { class: "env-url" }, "It has no address to open.")
    );
  return h(
    "div",
    // A note means there are several of it, so it is drawn as a stack.
    { class: `env${step.detail ? " many" : ""}`, style: at(column, ENV_ROW) },
    h("span", { class: "env-top" }, h("span", { class: "env-name" }, step.name), edit),
    step.detail && h("span", { class: "env-url" }, step.detail),
    secretsButton(step),
    version,
    (step.branch || step.url) &&
      h(
        "span",
        { class: "env-url", title: step.subsite ? `A subsite of ${step.subsite.hostName} on Netlify, deployed from the branch ${step.branch}` : step.site ? `The site ${step.site.name} on Netlify, deployed from the branch ${step.branch}` : step.branch ? `Deployed from the branch ${step.branch}` : null },
        [step.branch && `Branch ${step.branch}`, step.url].filter(Boolean).join(" · ")
      )
  );
}

// actionEls returns an action on its runner's row, a cell on every runner it
// could move to, and its arrow across the divide.
function actionEls(action, column, p) {
  const row = p.runners.findIndex((r) => r.id === action.runsOn) + FIRST_RUNNER_ROW;
  const box = h(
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
function itemEl(i) {
  return h(
    "button",
    {
      class: "gate-item",
      "data-item": i.id,
      "aria-pressed": String(i.id === state.itemId),
      title: `${STATE_LABEL[i.state]}${i.about ? `\n${i.about}` : ""}${i.features.length ? `\n${i.features.map((f) => `${f.ref} ${f.title}`).join("\n")}` : ""}`,
      onclick: () => select(i.id),
    },
    h("span", { class: `dot ${i.state}` }),
    h(
      "span",
      { class: "gate-item-text" },
      h("span", { class: "gate-item-title" }, i.title),
      h(
        "span",
        { class: "gate-item-meta" },
        h("span", { class: "gate-item-ref" }, i.ref),
        i.draft && h("span", { class: "draft-mark", title: "A draft only exists in Sprintless. It is tested and gets a preview, and becomes a pull request on GitHub when it is marked ready" }, "Draft"),
        i.owner && ` · ${i.owner}`,
        i.features.length > 0 && ` · ${i.features.map((f) => f.ref).join(" ")}`
      ),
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

// devEnvPicker chooses the machine the developer is at. Each one has a lamp,
// which a plain select cannot show.
let devEnvOpen = false;
function devEnvPicker() {
  const pick = (m) => {
    devEnvOpen = false;
    state.machines[state.user] = m;
    save("sprintless.machines", state.machines);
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
      machine() ? [lamp(machine()), h("span", { class: "dev-env-name" }, machine())] : h("span", { class: "dev-env-name none" }, "No machine connected yet"),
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
            h("span", { class: "dev-env-name" }, m),
            h("span", { class: "dev-env-state" }, online(m) ? "Online" : "Offline")
          )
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
  const mine = changes.filter((i) => i.owner === state.user);
  const here = p.checkouts[machine()]; // the change checked out on this machine
  const working = developer ? mine.find((i) => i.id === here) : null;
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
    (drag) => can.local() && drag.kind !== "action" && canPlace(gate, runner, drag.kind),
    (drag) => change("POST", "/move", { requirementId: drag.id, gateId: gate.id, runsOn: runner.id })
  );
  const missing = working ? working.checks.filter((c) => c.status !== "passed").map((c) => c.name) : [];
  const el = h(
    "div",
    { class: `local${focused ? " focus" : ""}`, style: `grid-column: 2; grid-row: ${ENV_ROW} / -1` },
    developer
      ? [
          h(
            "div",
            { class: "local-head" },
            h("h3", { class: "local-title" }, "Development"),
            h("button", { class: "new-change", onclick: openChangeForm }, "+ New change")
          ),
          // The machine the developer sits at, and whether its agent answers.
          h(
            "div",
            { class: "dev-env" },
            h("span", { class: "step-label", id: "dev-env-label" }, "Dev environment"),
            devEnvPicker(),
            env?.url && h("span", { class: "env-url" }, env.url),
            env && secretsButton(env)
          ),
          h("div", { class: "step-label" }, "Your changes"),
          h(
            "div",
            { class: "gate-items" },
            mine.length
              ? mine.map((i) =>
                  h(
                    "div",
                    { class: `change-row${i.id === here ? " here" : ""}` },
                    itemEl(i),
                    i.id === here
                      ? h("span", { class: "checked-out", title: `Checked out on ${machine()}` }, "Working on")
                      : h(
                          "button",
                          { class: "switch", title: `Check it out on ${machine()}`, onclick: () => change("POST", "/checkouts", { machine: machine(), itemId: i.id }) },
                          "Switch to"
                        )
                  )
                )
              : h("div", { class: "local-empty" }, "Nothing yet. Start a change.")
          ),
        ]
      : [
          h("div", { class: "local-head" }, h("div", {}, h("div", { class: "step-label" }, "In development"), h("div", { class: "gate-name" }, "Changes being worked on")), env && secretsButton(env)),
          h("div", { class: "gate-items" }, changes.length ? changes.map(itemEl) : h("div", { class: "local-empty" }, "Nobody is working on a change right now.")),
        ],
    // The checks are shown to those who run them and those who set them up.
    can.local() && [h("div", { class: "step-label" }, "Checks before a pull request"), list],
    developer && [
      h(
        "button",
        {
          class: "open-pr",
          disabled: !working || missing.length > 0,
          title: !working
            ? `No change is checked out on ${machine()}`
            : missing.length
              ? `Not passed yet: ${missing.join(", ")}`
              : `Open a pull request for ${working.title}`,
          onclick: () => openPullRequestForm(working),
        },
        "Open pull request"
      ),
      h("button", { class: "get-cli", onclick: openInstall }, "Get sprintless on your machine"),
    ]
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

  // The head holds what is waiting at the gate right now.
  const head = h(
    "div",
    { class: "gate-head", style: lowered ? null : at(column, HEAD_ROW) },
    h("div", { class: "step-label" }, gate.local ? "Local checks" : "Gate"),
    h("div", { class: "gate-name" }, gate.name),
    against && h("div", { class: "gate-against" }, `Tests run against ${against.name}`),
    h(
      "div",
      { class: "gate-items" },
      waiting.map((i) =>
        i.draft && (i.owner === state.user ? can.start() : state.me.admin)
          ? h(
              "div",
              { class: "change-ready" },
              itemEl(i),
              // Under the change, since what happens next is further down: the
              // gate's checks. The change is selected so they show how it does.
              h(
                "button",
                {
                  class: "switch",
                  title: "Make it a pull request on GitHub, and let it be merged when the gate is met",
                  onclick: () => {
                    state.itemId = i.id;
                    change("POST", `/items/${i.id}/ready`);
                  },
                },
                "Mark ready ↓"
              )
            )
          : itemEl(i)
      )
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
      requirements.filter((r) => r.runsOn === runner.id).map((r) => card(r, checks[r.id]))
    );
    if (usable) {
      makeDropTarget(
        cell,
        (drag) => can.pipeline() && drag.kind !== "action" && canPlace(gate, runner, drag.kind),
        (drag) => change("POST", "/move", { requirementId: drag.id, gateId: gate.id, runsOn: runner.id })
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

  // Where the selected change can be seen: the environment the gate it waits
  // at tests against. A gate with nothing deployed before it says so.
  const chosen = p.items.find((it) => it.id === state.itemId);
  const chosenGate = chosen && columns.find((s) => s.kind === "gate" && s.id === chosen.gateId);
  const chosenEnv =
    chosenGate &&
    before(
      p,
      chosenGate,
      (s) => s.kind === "environment",
      (s) => s.from
    );

  columns.forEach((step, i) => {
    const column = columnOf[i];
    const els = step.kind === "gate" ? gateEls(step, column, p) : actionEls(step, column, p);
    const env = step.to && p.steps.find((s) => s.kind === "environment" && s.id === step.to);
    if (env) els.push(environmentEl(env, column, env === chosenEnv && chosen));
    if (step === chosenGate && !chosenEnv)
      els.push(
        h(
          "div",
          { class: "env shows env-note", style: at(column, ENV_ROW) },
          h("span", { class: "env-shows" }, `No preview of ${chosen.title}`),
          h("span", { class: "env-url" }, "Nothing deploys a change before this gate, so there is nowhere to open it yet.")
        )
      );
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
  pipeline.style.gridTemplateRows = `auto 34px auto repeat(${p.runners.length}, auto)`;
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
}

// ---- Tech ----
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
    h("b", { class: `card-kind ${test.kind}`, title: KIND_TITLE[test.kind] }, KIND_MARK[test.kind]),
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
      : can.local() && h("button", { class: "catalog-add", onclick: () => addFromCatalog(test) }, "Add to project")
  );
}

async function addFromCatalog(test) {
  try {
    const updated = await api("POST", `/api/projects/${state.projectId}/catalog`, { id: test.id });
    state.projects = state.projects.map((p) => (p.id === updated.id ? updated : p));
    toast(`“${test.name}” is under “Tests not in pipeline” on the pipeline page.`);
  } catch (err) {
    toast(err.message);
  }
  render();
}

async function renderTech(p) {
  const view = document.getElementById("view-tech");
  if (!state.catalog) {
    try {
      state.catalog = await api("GET", "/api/catalog");
    } catch (err) {
      return toast(err.message);
    }
    // Someone may have gone elsewhere while it was fetched.
    if (state.tab !== "tech" || project() !== p) return;
  }
  const { techs, tests } = state.catalog;
  const chosen = techs.filter((t) => p.tech.includes(t.id));
  const toggle = (t) => change("PUT", "/tech", { tech: p.tech.includes(t.id) ? p.tech.filter((id) => id !== t.id) : [...p.tech, t.id] });
  const group = (title, hint, list) =>
    h("section", { class: "catalog" }, h("h2", {}, title), hint && h("p", { class: "hint" }, hint), h("div", { class: "catalog-list" }, list.map((t) => catalogRow(p, t))));
  fill(
    view,
    h(
      "section",
      { class: "catalog" },
      h("h2", {}, "Made of"),
      h("p", { class: "hint" }, "What this project is built with. It decides which tests Sprintless has to offer below."),
      h(
        "div",
        { class: "tech-list" },
        techs.map((t) =>
          h(
            "button",
            { class: "tech-pick", "aria-pressed": String(p.tech.includes(t.id)), disabled: can.local() ? null : "", onclick: () => toggle(t) },
            h("span", { class: "tech-name" }, t.name),
            h("span", { class: "tech-about" }, t.about)
          )
        )
      )
    ),
    chosen.map((t) =>
      group(`Tests for ${t.name}`, "They come with Sprintless, so the Makefile needs nothing for them. Add one and it is on the pipeline page, ready to be dragged to a gate.", tests.filter((x) => x.tech === t.id))
    ),
    !chosen.length && h("p", { class: "muted tech-none" }, "Pick what the project is made of to see the tests Sprintless comes with for it."),
    group("Tests for any project", "These do not depend on what the project is made of.", tests.filter((x) => !x.tech))
  );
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

const featureTags = (f) =>
  (f.type || f.priority || f.labels?.length > 0) &&
  h(
    "span",
    { class: "feature-tags" },
    f.type && h("span", { class: "tag", title: "Type" }, f.type),
    f.priority && h("span", { class: "tag", title: "Priority" }, `Priority: ${f.priority}`),
    (f.labels || []).map(labelEl)
  );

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
      h("h2", {}, label, h("span", { class: "board-count" }, String(here.length))),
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
  document.getElementById("new-requirement").onclick = () => openRequirementForm();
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
    ? "In progress while a change is developed, in review from the pull request on, done when the issue is closed. Drag up or down to put the most pressing first."
    : "Epics and their features: the issues and sub-issues of the project's repository on GitHub.";
  const epics = document.getElementById("epics");
  const boardBox = document.getElementById("board");
  epics.hidden = board;
  boardBox.hidden = !board;
  if (board) return fill(boardBox, boardEl(p));
  fill(epics, p.epics.length ? p.epics.map((e) => epicEl(e, p)) : h("p", { class: "muted" }, "No requirements yet. Write the first one."));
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
async function openRequirementForm(feature) {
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
    h("h2", {}, feature ? ["Requirement", h("span", { class: "item-ref" }, feature.ref)] : "New requirement"),
    h("label", {}, h("span", {}, "Title"), h("input", { name: "title", value: feature?.title, placeholder: "Pay with a gift card at checkout", required: true, autocomplete: "off" })),
    h("label", {}, h("span", {}, "Description"), h("textarea", { name: "body", rows: feature ? "8" : "5", placeholder: "What is needed, and how to tell that it is done." }, feature?.body)),
    picks("assignees", "Assignees", options.assignees, (name) => name, "Nobody can be assigned to it."),
    picks("labels", "Labels", options.labels, labelEl, "The repository has no labels."),
    h("div", { class: "form-pair" }, one("type", "Type", options.types), one("priority", "Priority", options.priorities)),
    feature &&
      h("label", { class: "pick done-pick" }, h("input", { type: "checkbox", name: "done", checked: feature.status === "done" }), h("span", {}, "Done: the issue is closed")),
    h("p", { class: "form-note" }, `It ${feature ? "is" : "becomes"} an issue in ${project().repo}${state.demo ? "" : " on GitHub"}.`),
    error,
    h("div", { class: "form-buttons" }, h("button", { type: "button", onclick: () => dialog.close() }, "Cancel"), submit)
  );
  dialog.classList.add("wide");
  dialog.replaceChildren(el);
  dialog.showModal();
  el.elements.title.focus();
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
  state.tab = second in TABS ? second : "pipeline";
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

// The top bar: the projects you have open, each as a tab, the way to open
// another, and who you are.
function renderTop() {
  const known = visible();
  const open = state.open.filter((id) => known.some((p) => p.id === id));
  if (known.some((p) => p.id === state.projectId) && !open.includes(state.projectId)) open.push(state.projectId);
  // Before the projects are read there is nothing to hold the list up against.
  if (state.projects.length) {
    state.open = open;
    save("sprintless.open", open);
  }
  fill(
    document.getElementById("projects"),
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
    p.items.flatMap((i) => i.checks.filter((c) => c.kind === "approval" && c.status !== "passed" && mayApprove(c)).map((c) => ({ p, i, c })))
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
          toast(`You approved “${i.title}”.`);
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
      h("span", { class: "my-task-title" }, h("b", { class: "card-kind approval" }, KIND_MARK.approval), i.title, h("span", { class: "item-ref" }, i.ref)),
      h("span", { class: "muted" }, [p.name, gate?.name, i.owner && `by ${i.owner}`].filter(Boolean).join(" · ")),
      i.about && h("span", { class: "my-task-about" }, i.about),
      h(
        "span",
        { class: "my-task-rest" },
        `${c.name}: asked of ${c.user === state.user ? "you" : approver(c)}`,
        rest.length > 0 ? ` · Not met yet: ${rest.map((x) => x.name).join(", ")}` : i.draft ? " · A draft, so it waits until it is marked ready" : " · Everything else is met"
      )
    ),
    approve
  );
}

// The front page: what waits for you, then the projects you can open and
// the way to add one.
function renderFront() {
  const projects = visible();
  const tasks = myTasks();
  const add = can.add() && h("button", { class: "primary", onclick: openAddProject }, "Add a project");
  document.getElementById("front").replaceChildren(
    h("div", { class: "section-head" }, h("h1", {}, "Your tasks"), tasks.length > 0 && h("span", { class: "task-count" }, String(tasks.length))),
    tasks.length
      ? h("div", { class: "my-tasks" }, tasks.map(taskEl))
      : h("p", { class: "no-tasks" }, "Nothing is waiting for you. A change that needs your approval shows up here."),
    h("div", { class: "section-head projects-head" }, h("h1", {}, "Projects"), projects.length > 0 && add),
    projects.length
      ? h(
          "div",
          { class: "project-cards" },
          projects.map((p) =>
            h(
              "button",
              { class: "project-card", onclick: () => go(p.id) },
              h("span", { class: "project-card-name" }, p.name),
              h("span", { class: "muted" }, p.repo),
              p.missing.length > 0 && h("span", { class: "not-ready-mark" }, "Not ready for Sprintless yet")
            )
          )
        )
      : h(
          "div",
          { class: "empty" },
          h("p", {}, "No project has been added to Sprintless yet."),
          can.add()
            ? h("p", { class: "muted" }, "Add a repository the organization already has, or start a new one from a template.")
            : h("p", { class: "muted" }, "An administrator adds them. You see the ones whose repository you have access to on GitHub."),
          add
        )
  );
}

// A project whose Makefile lacks one of the commands cannot be worked on yet.
function renderNotReady(p) {
  document.getElementById("not-ready").replaceChildren(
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
    h("p", { class: "muted" }, "Add them to the Makefile and merge it. Sprintless looks again by itself and opens the project when they are all there.")
  );
}

function render() {
  renderTop();
  const p = project();
  const front = !state.page && !state.projectId;
  const admin = state.page === "administration" && state.me.login && state.me.admin;
  const allowed = Boolean(p) && p.members.includes(state.user);
  const ready = allowed && p.missing.length === 0;

  document.getElementById("front").hidden = !front;
  document.getElementById("administration").hidden = !admin;
  document.getElementById("project-head").hidden = !allowed;
  document.getElementById("not-ready").hidden = !allowed || ready;
  document.getElementById("tabs").hidden = !ready;
  for (const id of Object.keys(TABS)) document.getElementById(`view-${id}`).hidden = !ready || id !== state.tab;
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
  if (!ready) return renderNotReady(p);
  document.getElementById("tabs").replaceChildren(
    ...Object.entries(TABS).map(([id, label]) => h("button", { "aria-current": String(id === state.tab), onclick: () => go(p.id, id) }, label))
  );
  if (state.tab === "requirements") return renderRequirements(p);
  if (state.tab === "tech") return renderTech(p);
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
    // On a real GitHub organization nothing is made up.
    state.demo = info.demo;
    document.querySelector(".demo").hidden = !info.demo;
    state.user = state.me.login ? state.me.name : (state.people[0]?.name ?? null);
    // You always arrive at the front page, unless the address names a project.
    readAddress();
    render();
  } catch (err) {
    toast(err.message);
  }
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
  const asked = can.add() ? api("GET", "/api/repositories") : null;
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
        h("p", { class: "form-note" }, `${org} has no template repositories. Mark a repository as a template in its settings on GitHub, and give it the topic ${TEMPLATE_TOPIC} when it has the make commands Sprintless calls.`),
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
let backupTimer; // asks again while a backup is being made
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
    } catch (err) {
      toast(err.message);
    }
    render();
  };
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
        backups = await api("GET", "/api/backups");
      } catch {
        return;
      }
      if (state.page === "administration" && !document.getElementById("dialog").open) render();
    }, 2000);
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
  const saveKey = async (value) => {
    try {
      settings = await api("PUT", "/api/settings/anthropic-key", { key: value });
    } catch (err) {
      toast(err.message);
    }
    render();
  };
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
          h("th", { title: "Starts changes and opens pull requests" }, "Developer"),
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
    h("h2", {}, "Netlify"),
    h(
      "p",
      { class: "hint" },
      "An account on Netlify, for environments that are a site there: a site of its own at an address under one of the domains you add below, or a subsite, which Sprintless makes a site for and has another site hand a path over to. The token is made on Netlify under User settings, Applications, Personal access tokens. It is kept on the server and never shown again."
    ),
    ...(settings.netlify ?? []).map((a) => {
      const at = `/${encodeURIComponent(a.id)}`;
      const domain = h("input", { name: "domain", placeholder: "example.com", autocomplete: "off", required: true, "aria-label": `A domain in ${a.name}` });
      return h(
        "div",
        { class: "netlify-account" },
        h(
          "div",
          { class: "key-form" },
          h("span", { class: "key-state set" }, `${a.name}, with a token ending in ${a.ending || "…"}`),
          h("button", { type: "button", onclick: () => setNetlify("DELETE", at) }, "Remove")
        ),
        h(
          "div",
          { class: "netlify-domains" },
          h("div", { class: "form-label" }, "Domains for sites of their own"),
          h(
            "p",
            { class: "hint" },
            a.domains.length
              ? "A new Netlify site can get an address under one of these, such as shop.example.com."
              : "None yet, so nobody can add a Netlify site in this account. Add the domains that sites may get an address under, such as shop.example.com."
          ),
          a.domains.map((d) =>
            h(
              "div",
              { class: "key-form" },
              h("span", { class: "key-state" }, d),
              h("button", { type: "button", title: "Sites that have an address under it keep it", onclick: () => setNetlify("DELETE", `${at}/domains/${encodeURIComponent(d)}`) }, "Remove")
            )
          ),
          h(
            "form",
            {
              class: "key-form",
              onsubmit: (e) => {
                e.preventDefault();
                setNetlify("POST", `${at}/domains`, { domain: domain.value });
              },
            },
            domain,
            h("button", { type: "submit" }, "Add domain")
          )
        )
      );
    }),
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
  (drag) => drag.kind !== "action",
  (drag) => change("POST", "/move", { requirementId: drag.id, gateId: "" })
);

// ---- The template has moved on ----

// openTemplateUpdate shows what the template a project was started from has
// changed since, and starts a change that brings it over.
async function openTemplateUpdate(p) {
  const dialog = document.getElementById("dialog");
  let update;
  try {
    update = await api("GET", `/api/projects/${p.id}/template-update`);
  } catch (err) {
    return toast(err.message);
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
        try {
          const updated = await api("POST", `/api/projects/${p.id}/template-update`, { owner: state.user });
          state.projects = state.projects.map((x) => (x.id === updated.id ? updated : x));
          dialog.close();
          render();
          toast(count("take") ? "The change “Update from the template” is started. It goes through the pipeline like any other." : "The project counts as up to date with its template.");
        } catch (err) {
          error.textContent = err.message;
          error.hidden = false;
          submit.disabled = false;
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
      h("p", { class: "form-note" }, "The change gets a branch with one commit that brings over the files that can be. It then goes through the pipeline like any other change: check it out, let the tests run and open the pull request."),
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
  const heading = (...more) => h("h2", {}, h("b", { class: `card-kind ${req.kind}` }, KIND_MARK[req.kind]), req.kind === "suite" && !req.catalog ? `make test-${req.name}` : req.name, more);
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
  const el = h(
    "form",
    {
      onsubmit: async (e) => {
        e.preventDefault();
        try {
          const at = `/api/projects/${state.projectId}/requirements`;
          const updated = existing
            ? await api("PUT", `${at}/${encodeURIComponent(existing.id)}/approver`, who.read())
            : await api("POST", at, { kind, ...Object.fromEntries(new FormData(el)), ...(who ? who.read() : {}) });
          state.projects = state.projects.map((p) => (p.id === updated.id ? updated : p));
          dialog.close();
          render();
        } catch (err) {
          error.textContent = err.message;
          error.hidden = false;
        }
      },
    },
    h("h2", {}, h("b", { class: `card-kind ${kind}` }, KIND_MARK[kind]), existing ? existing.name : form.title),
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
    text: "A site of its own on Netlify, at an address of its own under a domain an administrator has added, such as shop.example.com. Sprintless makes the site and points the address at it. Other environments can be subsites of it.",
  },
  {
    id: "netlify-subsite",
    title: "Netlify subsite",
    text: "A site of its own, served under a path of another site on Netlify, such as /podcast. Sprintless makes its site on Netlify and has the other site hand the path over; that site is not deployed again.",
  },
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
  const branch = h("input", {
    name: "branch",
    value: step?.branch,
    disabled: editing,
    placeholder: "release",
    required: true,
    autocomplete: "off",
    maxlength: 100,
    pattern: "[A-Za-z0-9][A-Za-z0-9._\\-]*",
  });
  const branchHelp = h("small", {});
  const url = h("input", { name: "url", value: step && !step.subsite && !step.site ? step.url : null, placeholder: "webshop.netlify.app", autocomplete: "off" });
  const account = h("select", { name: "netlify" }, accounts.map((a) => h("option", { value: a.id }, a.name)));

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
  const checkHost = () => {
    const host = hosts.find((x) => x.id === site.value);
    const wait = kind === "netlify-subsite" && Boolean(host) && !host.ready;
    waits.hidden = !wait;
    waits.textContent = wait ? `${host.name} needs to be deployed first. Release a change to it, and add the subsite when it is live.` : "";
    if (page === 2) submit.disabled = wait;
  };
  if (!editing) site.addEventListener("change", checkHost);
  // A site of its own: the first part of its address, and the domain it is under.
  const subdomain = h("input", { name: "subdomain", placeholder: "shop", required: true, autocomplete: "off", maxlength: 60, pattern: "[a-z0-9]([a-z0-9\\-]*[a-z0-9])?(\\.[a-z0-9]([a-z0-9\\-]*[a-z0-9])?)*" });
  const domain = h("select", { name: "domain", required: true });
  const taken = h("small", { class: "form-error", hidden: true });
  let domains = [];
  const noDomains = h("small", { class: "form-error", hidden: true }, "An administrator adds the domains that sites can get an address under, on the administration page under Netlify.");
  const checkTaken = () => {
    const address = `${subdomain.value}.${domain.value}`;
    const used = Boolean(subdomain.value) && domains.some((d) => d.name === domain.value && d.taken.includes(address));
    taken.hidden = !used;
    taken.textContent = used ? `${address} is in use already.` : "";
  };
  subdomain.addEventListener("input", checkTaken);
  domain.addEventListener("change", checkTaken);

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
        // The ones that can host a subsite now, then the sites of our own
        // environments that are yet to be deployed, then the rest.
        const rank = (x) => (x.ready ? 0 : x.ours ? 1 : 2);
        sites.sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
        hosts = sites;
        fill(
          site,
          !sites.some((x) => x.ready || x.ours) && h("option", { value: "" }, "No site here is ready for subsites"),
          sites.map((x) =>
            h(
              "option",
              { value: x.id, disabled: !x.ready && !x.ours },
              `${x.name} · ${x.ready ? x.url.replace(/^https?:\/\//, "") : x.ours ? "needs to be deployed first" : "not ready"}`
            )
          )
        );
        checkHost();
      });
    }
    if (kind === "netlify-site") {
      ask(domain, "domains", (found) => {
        domains = found;
        fill(domain, found.length ? found.map((d) => h("option", { value: d.name }, d.name)) : h("option", { value: "" }, "No domain is added for sites here"));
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
        h("label", {}, h("span", {}, "Site"), site, waits, h("small", {}, "The site it is served under a path of.")),
        h("label", {}, h("span", {}, "Path"), path, h("small", {}, "One word after a slash. The site must have no page there."))
      ),
      !editing && h("div", { class: "form-note" }, subsitesHelp())
    ),
    "netlify-site": group(
      editing
        ? h("label", {}, h("span", {}, "Address"), h("input", { value: step.site?.address, disabled: true }))
        : h(
            "label",
            {},
            h("span", {}, "Address"),
            h("span", { class: "address-pick" }, subdomain, h("b", { "aria-hidden": "true" }, "."), domain),
            taken,
            noDomains,
            h("small", {}, "A name of your choice under one of the domains an administrator has added. It can have dots in it, as test1.staging. Sprintless makes the site there, points the address at it and asks for its certificate.")
          ),
      !editing &&
        h(
          "div",
          { class: "form-note" },
          h("small", {}, "Other environments can be subsites of it once it is deployed. If its repository lacks the edge function for that, Sprintless starts a change that adds it.")
        )
    ),
  };
  const accountField = h("label", { hidden: true }, h("span", {}, "Netlify account"), account);
  const locked = h("p", { class: "form-note" }, "The kind, the branch and what it is on Netlify were settled when it was added. For another of those, add a new environment.");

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
    branchHelp.textContent = editing
      ? "The branch it is deployed from."
      : "Made on GitHub from the main branch, unless it is there already. " +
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
        if (kind === "netlify-site") Object.assign(body, { netlify: account.value, domain: domain.value, subdomain: subdomain.value });
        error.hidden = true;
        submit.disabled = true;
        submit.textContent = editing ? "Saving…" : onNetlify() ? "Setting it up on Netlify…" : "Adding…";
        const changes = p.items.length;
        try {
          const at = `/api/projects/${p.id}/environments`;
          const updated = editing ? await api("PATCH", `${at}/${step.id}`, body) : await api("POST", at, body);
          state.projects = state.projects.map((x) => (x.id === updated.id ? updated : x));
          dialog.close();
          render();
          if (editing) return;
          // It lands at the far end of the pipeline, so go there.
          document.querySelector(".new-env")?.scrollIntoView({ behavior: "smooth", inline: "end", block: "nearest" });
          toast(
            kind === "netlify-subsite"
              ? `${body.name} is in the pipeline. Its site is being built on Netlify, and ${body.path} is handed over within a minute.`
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
function grantPicker(p, label, chosen) {
  const people = state.people.map((x) => x.name).filter((name) => p.members.includes(name) && name !== p.creator);
  const has = (g) => chosen.some((c) => (c.role ?? "") === (g.role ?? "") && (c.user ?? "") === (g.user ?? ""));
  const box = (g, text) => h("label", { class: "grant" }, h("input", { type: "checkbox", checked: has(g) ? "" : null, "data-grant": JSON.stringify(g) }), text);
  const el = h(
    "fieldset",
    { class: "grants" },
    h("legend", {}, label),
    Object.entries(ROLES).map(([id, name]) => box({ role: id }, `Everyone who is ${name}`)),
    people.map((name) => box({ user: name }, name))
  );
  el.read = () => [...el.querySelectorAll("input:checked")].map((i) => JSON.parse(i.dataset.grant));
  return el;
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
    const el = h(
      "div",
      { class: "secret-row" },
      h("input", {
        class: "secret-name", value: name, placeholder: "NAME", "aria-label": "Name", autocomplete: "off", spellcheck: "false", disabled: edit ? null : "",
        // Lines pasted from a .env file become a row each.
        onpaste: (e) => {
          const lines = e.clipboardData.getData("text").split(/\r?\n/).filter((l) => /^\s*(export\s+)?[A-Za-z_][A-Za-z0-9_]*\s*=/.test(l));
          if (!lines.length) return;
          e.preventDefault();
          for (const line of lines) {
            const [, key, raw] = line.match(/^\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*)$/);
            const quoted = raw.match(/^(["'])(.*)\1$/);
            rows.append(row(key, quoted ? quoted[2] : raw));
          }
          if (!el.querySelector(".secret-name").value) el.remove();
        },
      }),
      h("input", { class: "secret-value", type: shown.checked ? "text" : "password", value, placeholder: "value", "aria-label": "Value", autocomplete: "off", spellcheck: "false", disabled: edit ? null : "" }),
      edit && h("button", { type: "button", class: "card-remove", title: "Remove", "aria-label": `Remove ${name || "this secret"}`, onclick: () => el.remove() }, "×")
    );
    return el;
  };
  const names = Object.keys(values).sort();
  rows.append(...names.map((n) => row(n, values[n])));
  if (edit && !names.length) rows.append(row());
  const access = p.secretAccess[step.id] ?? { view: [], edit: [] };
  const viewers = grant && grantPicker(p, "May see them", access.view);
  const editors = grant && grantPicker(p, "May see and change them", access.edit);
  // GitHub can be given a copy, for what runs there. Not of local development.
  const github = grant && !local && !state.demo && h("input", { type: "checkbox", checked: access.github ? "" : null });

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
            const next = {};
            for (const r of rows.querySelectorAll(".secret-row")) {
              const name = r.querySelector(".secret-name").value.trim();
              if (!name) continue;
              if (name in next) throw new Error(`${name} is there twice.`);
              next[name] = r.querySelector(".secret-value").value;
            }
            updated = await api("PUT", `${base}/secrets`, { values: next });
          }
          if (grant) updated = await api("PUT", `${base}/secret-access`, { view: viewers.read(), edit: editors.read(), github: github ? github.checked : Boolean(access.github) });
          if (updated) state.projects = state.projects.map((x) => (x.id === updated.id ? updated : x));
          dialog.close();
          render();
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
          h(
            "div",
            { class: "secret-tools" },
            edit && h("button", { type: "button", onclick: () => rows.append(row()) }, "+ Add secret"),
            h("label", { class: "grant" }, shown, "Show values"),
            names.length > 0 && h("a", { href: `${base}/env`, download: `${step.id}.env`, title: "What is saved, as a .env file" }, "Download .env")
          ),
          !edit && h("p", { class: "form-note" }, "You may see these, not change them."),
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

// openPullRequestForm asks the one thing there is to decide when a change
// leaves the machine: may it be merged, or is it only there to be looked at.
function openPullRequestForm(item) {
  const dialog = document.getElementById("dialog");
  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const choice = (value, title, text, checked) =>
    h("label", { class: "choice" }, h("input", { type: "radio", name: "draft", value, checked }), h("span", {}, title), h("small", {}, text));
  const el = h(
    "form",
    {
      onsubmit: async (e) => {
        e.preventDefault();
        try {
          const updated = await api("POST", `/api/projects/${state.projectId}/items/${item.id}/pull-request`, { draft: new FormData(el).get("draft") === "yes" });
          state.projects = state.projects.map((p) => (p.id === updated.id ? updated : p));
          dialog.close();
          render();
        } catch (err) {
          error.textContent = err.message;
          error.hidden = false;
        }
      },
    },
    h("h2", {}, "Open pull request"),
    h("p", { class: "form-note" }, h("b", {}, item.title), ` · ${item.ref}`, item.features.length > 0 && ` · closes ${item.features.map((f) => f.ref).join(" ")}`),
    choice("no", "Ready to merge", "It is merged by itself as soon as everything in the next gate is met.", true),
    choice("yes", "Draft", "It stays in Sprintless: it gets a preview and is tested, and becomes a pull request on GitHub when you mark it ready."),
    item.unsynced && h("p", { class: "form-note" }, `${machine()} is not clean: ${item.unsynced}. Only what is committed goes into the pull request.`),
    error,
    h(
      "div",
      { class: "form-buttons" },
      h("button", { type: "button", onclick: () => dialog.close() }, "Cancel"),
      h("button", { type: "submit", class: "primary" }, "Open pull request")
    )
  );
  dialog.classList.remove("wide");
  dialog.replaceChildren(el);
  dialog.showModal();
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
        "Run this in a terminal on the machine you develop on. Linux only.",
        state.me.login && " The line is yours alone: it lets a machine act as you, so do not pass it on."
      ),
      h("pre", { class: "command" }, command),
      h(
        "p",
        { class: "form-note" },
        "It installs the sprintless tool and its agent. The agent keeps the project folders, switches branches, runs the checks and tells this server how it goes. Run ",
        h("code", {}, "sprintless"),
        " to start changes and open pull requests from the terminal."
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
    const [projects, people] = await Promise.all([api("GET", "/api/projects"), api("GET", "/api/people")]);
    if (busy() || JSON.stringify([projects, people]) === JSON.stringify([state.projects, state.people])) return;
    [state.projects, state.people] = [projects, people];
    render();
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
