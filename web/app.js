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
  // Development mode: there is no login yet, so who you are and which roles
  // you have are picked in the top bar.
  people: [], // everyone, with their machines
  user: load("sprintless.user", null),
  machines: load("sprintless.machines", {}), // the machine each person is sitting at
  roles: new Set(load("sprintless.roles", ["admin"])),
  itemId: null, // the item whose results are shown on the pipeline
  drag: null, // what is being dragged: {id, kind}, kind being a requirement kind or "action"
};

const KIND_MARK = { suite: "T", approval: "A", review: "AI" };
const KIND_TITLE = { suite: "Test suite", approval: "Approval by a person", review: "Review by an AI agent" };
const STATE_LABEL = { blocked: "Blocked", running: "Running", waiting: "Waiting", ready: "Ready to move on", done: "Live" };
const ROLES = { developer: "Developer", devops: "DevOps", owner: "Product owner", admin: "Administrator" };
// What the roles that are switched on allow. An administrator may do it all.
const has = (...roles) => roles.some((r) => state.roles.has(r));
const can = {
  start: () => has("developer", "admin"), // start a change
  pipeline: () => has("devops", "admin"), // change the pipeline and where things run
  local: () => has("developer", "devops", "admin"), // choose which checks run before a pull request
  approve: () => has("owner", "admin"), // approve what waits at a gate
};
const TABS = { pipeline: "Pipeline", requirements: "Requirements" };
const FEATURE_STATUS = { todo: ["waiting", "To do"], doing: ["running", "In progress"], done: ["passed", "Done"] };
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

async function api(method, path, body) {
  const res = await fetch(path, {
    method,
    headers: body ? { "Content-Type": "application/json" } : undefined,
    body: body ? JSON.stringify(body) : undefined,
  });
  const data = await res.json().catch(() => ({}));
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
  // A suite that a merged change added, and nobody has put in a gate yet.
  const addedBy = req.addedBy && project().items.find((i) => i.id === req.addedBy);
  const el = h(
    "div",
    {
      class: `card ${req.kind}${check ? ` st-${check.status}` : ""}`,
      draggable: movable ? "true" : null,
      "data-req": req.id,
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
    el.append(h("div", { class: "card-detail" }, `make test-${req.name}`, req.duration ? ` · ${req.duration}` : ""));
    if (req.detail) el.title = req.detail;
  } else if (req.detail) {
    el.append(h("div", { class: "card-detail" }, req.detail));
  }
  if (check) {
    el.append(
      h(
        "div",
        { class: "card-status" },
        pill(check.status, STATUS_LABEL[check.status]),
        req.kind === "approval" &&
          check.status === "waiting" &&
          can.approve() &&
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

function environmentEl(step, column) {
  return h(
    "div",
    // A note means there are several of it, so it is drawn as a stack.
    { class: `env${step.detail ? " many" : ""}`, style: at(column, ENV_ROW) },
    h("span", { class: "env-name" }, step.name),
    step.detail && h("span", { class: "env-url" }, step.detail),
    step.version && h("span", { class: "env-version" }, step.version),
    step.url && h("span", { class: "env-url" }, step.url)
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
            h(
              "div",
              {},
              h("div", { class: "step-label" }, "Local development"),
              h(
                "select",
                {
                  class: "machine",
                  "aria-label": "Your machine",
                  onchange: (e) => {
                    state.machines[state.user] = e.target.value;
                    save("sprintless.machines", state.machines);
                    render();
                  },
                },
                myMachines().map((m) => h("option", { value: m, selected: m === machine() }, m))
              ),
              env?.url && h("div", { class: "env-url" }, env.url)
            ),
            h("button", { class: "new-change", onclick: openChangeForm }, "+ New change")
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
          h("div", { class: "local-head" }, h("div", {}, h("div", { class: "step-label" }, "In development"), h("div", { class: "gate-name" }, "Changes being worked on"))),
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
  el.dataset.name = developer ? "Local" : "In development";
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
        i.draft && (i.owner === state.user ? can.start() : has("admin"))
          ? h(
              "div",
              { class: "change-row" },
              itemEl(i),
              h("button", { class: "switch", title: "Let it be merged when the gate is met", onclick: () => change("POST", `/items/${i.id}/ready`) }, "Mark ready")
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
    tracks.push("340px");
    const from = p.steps.find((s) => s.kind === "action" && s.from);
    parts.push(localEl(p, localGate, machine, p.steps.find((s) => s.kind === "environment" && s.id === from?.from)));
  }
  const columnOf = columns.map((step, i) => {
    if (hasEnv(step) && hasEnv(columns[i - 1])) tracks.push("110px");
    tracks.push(step.kind === "gate" ? "264px" : "150px");
    return tracks.length + 1;
  });

  columns.forEach((step, i) => {
    const column = columnOf[i];
    const els = step.kind === "gate" ? gateEls(step, column, p) : actionEls(step, column, p);
    const env = step.to && p.steps.find((s) => s.kind === "environment" && s.id === step.to);
    if (env) els.push(environmentEl(env, column));
    // The scroll bar draws a small copy of every step from these.
    for (const el of els) {
      if (el.matches(".gate-frame, .action, .env")) {
        el.dataset.step = el.classList[0];
        el.dataset.name = el.querySelector(".env-name")?.textContent ?? "";
      }
    }
    parts.push(...els);
  });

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

function whereText(item, p) {
  const gate = gates(p).find((g) => g.id === item.gateId);
  if (gate?.local) return "Being worked on locally";
  return gate ? `At the gate "${gate.name}"` : "Through every gate";
}

// ---- Requirements ----

function epicEl(epic, p) {
  const done = epic.features.filter((f) => f.status === "done").length;
  return h(
    "div",
    { class: "epic" },
    h(
      "div",
      { class: "epic-head" },
      h("span", { class: "step-label" }, "Epic"),
      h("span", { class: "epic-title" }, epic.title),
      h("span", { class: "item-ref" }, epic.ref),
      h("span", { class: "epic-progress" }, `${done} of ${epic.features.length} done`)
    ),
    epic.features.map((f) => {
      const item = p.items.find((i) => i.id === f.itemId);
      const [kind, label] = FEATURE_STATUS[f.status];
      return h(
        "div",
        { class: "feature" },
        h("span", {}, h("span", { class: "feature-title" }, f.title), h("span", { class: "item-ref" }, f.ref), f.assignee && h("span", { class: "muted" }, ` · ${f.assignee}`)),
        // Where the feature is in the pipeline, if anything is carrying it.
        item
          ? h(
              "button",
              {
                class: "chip",
                title: `${item.title}: ${STATE_LABEL[item.state]}. Show in the pipeline`,
                onclick: () => {
                  go(p.id, "pipeline", item.id);
                },
              },
              h("span", { class: `dot ${item.state}` }),
              `${item.ref} · ${whereText(item, p)}`
            )
          : h("span", {}),
        pill(kind, label)
      );
    })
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

const address = (projectId, tab) => `/${projectId}${tab === "pipeline" ? "" : `/${tab}`}`;

function readAddress() {
  const [projectId, tab] = location.pathname.split("/").filter(Boolean);
  state.projectId = projectId ?? null;
  state.tab = tab in TABS ? tab : "pipeline";
}

function go(projectId, tab, itemId = null) {
  state.projectId = projectId;
  state.tab = tab;
  state.itemId = itemId;
  history.pushState(null, "", address(projectId, tab));
  render();
}

// A project is only shown to people with access to its repository.
const visible = () => state.projects.filter((p) => p.members.includes(state.user));

// ---- Development mode ----

function renderDevbar() {
  const users = state.people.map((x) => x.name);
  document.getElementById("devbar").replaceChildren(
    h("span", { class: "devbar-label", title: "There is no login yet, so you pick who you are and which roles you have" }, "Development mode"),
    h(
      "label",
      {},
      "Viewing as ",
      h(
        "select",
        {
          onchange: (e) => {
            state.user = e.target.value;
            save("sprintless.user", state.user);
            render();
          },
        },
        users.map((u) => h("option", { value: u, selected: u === state.user }, u))
      )
    ),
    h(
      "span",
      { class: "roles", role: "group", "aria-label": "Roles" },
      Object.entries(ROLES).map(([id, label]) =>
        h(
          "button",
          {
            "aria-pressed": String(state.roles.has(id)),
            onclick: () => {
              if (!state.roles.delete(id)) state.roles.add(id);
              save("sprintless.roles", [...state.roles]);
              render();
            },
          },
          label
        )
      )
    )
  );
}

function render() {
  renderDevbar();
  document.getElementById("projects").replaceChildren(
    ...visible().map((x) => h("button", { "aria-current": String(x.id === state.projectId), onclick: () => go(x.id, "pipeline") }, x.name))
  );

  const p = project();
  const allowed = Boolean(p) && p.members.includes(state.user);
  const denied = document.getElementById("denied");
  denied.hidden = allowed;
  document.getElementById("project-head").hidden = !allowed;
  for (const id of Object.keys(TABS)) document.getElementById(`view-${id}`).hidden = !allowed || id !== state.tab;
  if (!allowed) {
    denied.textContent = p
      ? `${state.user} has no access to ${p.repo} on GitHub, so ${p.name} is not shown to them.`
      : "There is no project at this address.";
    return;
  }

  document.getElementById("project-name").textContent = p.name;
  document.getElementById("project-repo").textContent = p.repo;
  document.getElementById("tabs").replaceChildren(
    ...Object.entries(TABS).map(([id, label]) => h("button", { "aria-current": String(id === state.tab), onclick: () => go(p.id, id) }, label))
  );
  if (state.tab === "requirements") {
    document.getElementById("epics").replaceChildren(...p.epics.map((e) => epicEl(e, p)));
    return;
  }
  // Only those who may change the pipeline get the tools for it.
  for (const el of document.querySelectorAll("[data-add]")) el.hidden = !can.pipeline();
  document.querySelector(".tray-hint").hidden = !can.local();
  renderPipeline(p);
}

async function start() {
  try {
    [state.projects, state.people] = await Promise.all([api("GET", "/api/projects"), api("GET", "/api/people")]);
    // On a real GitHub organization nothing is made up.
    api("GET", "/api/info").then((info) => (document.querySelector(".demo").hidden = !info.demo));
    const users = state.people.map((x) => x.name);
    if (!users.includes(state.user)) state.user = users[0] ?? null;
    readAddress();
    // The bare address leads to the first project you have access to.
    if (!state.projectId && visible().length) {
      state.projectId = visible()[0].id;
      history.replaceState(null, "", address(state.projectId, state.tab));
    }
    render();
  } catch (err) {
    toast(err.message);
  }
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

// ---- Adding a test, an AI review or an approval ----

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
    fields: [
      { name: "name", label: "Name", placeholder: "Approval", required: true },
      { name: "detail", label: "Who approves", placeholder: "Any maintainer" },
    ],
  },
};

function openForm(kind) {
  const dialog = document.getElementById("dialog");
  const form = FORMS[kind];
  const error = h("p", { class: "form-error", role: "alert", hidden: true });
  const el = h(
    "form",
    {
      onsubmit: async (e) => {
        e.preventDefault();
        const body = { kind, ...Object.fromEntries(new FormData(el)) };
        try {
          const updated = await api("POST", `/api/projects/${state.projectId}/requirements`, body);
          state.projects = state.projects.map((p) => (p.id === updated.id ? updated : p));
          dialog.close();
          render();
        } catch (err) {
          error.textContent = err.message;
          error.hidden = false;
        }
      },
    },
    h("h2", {}, h("b", { class: `card-kind ${kind}` }, KIND_MARK[kind]), form.title),
    form.fields.map((f) =>
      h(
        "label",
        {},
        h("span", {}, f.label),
        h("input", { name: f.name, placeholder: f.placeholder, required: f.required, autocomplete: "off" }),
        f.note && h("small", {}, f.note)
      )
    ),
    h("p", { class: "form-note" }, "It lands under “Not in a gate”. Drag it to a gate from there."),
    error,
    h(
      "div",
      { class: "form-buttons" },
      h("button", { type: "button", onclick: () => dialog.close() }, "Cancel"),
      h("button", { type: "submit", class: "primary" }, "Add")
    )
  );
  dialog.classList.remove("wide");
  dialog.replaceChildren(el);
  dialog.showModal();
}

// openChangeForm starts a change. The developer sees the tasks assigned to
// them, moves the ones this change covers into its box, and gives it a name
// and a description. It becomes a branch on the machine they are at.
function openChangeForm() {
  const dialog = document.getElementById("dialog");
  const tasks = project().epics.flatMap((e) =>
    e.features.filter((f) => f.assignee === state.user && !f.itemId && f.status !== "done").map((f) => ({ ...f, epic: e.title }))
  );
  const included = new Set();
  const error = h("p", { class: "form-error", role: "alert", hidden: true });

  const assigned = h("div", { class: "task-box" });
  const chosen = h("div", { class: "task-box chosen" });
  const move = (id, into) => {
    if (into) included.add(id);
    else included.delete(id);
    draw();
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
      h("small", {}, f.epic)
    );
  function draw() {
    const out = tasks.filter((f) => !included.has(f.id));
    const inside = tasks.filter((f) => included.has(f.id));
    assigned.replaceChildren(...(out.length ? out.map(task) : [h("small", {}, tasks.length ? "All of them are in the change." : "No tasks are assigned to you.")]));
    chosen.replaceChildren(...(inside.length ? inside.map(task) : [h("small", {}, "Click a task, or drag it here.")]));
  }
  for (const [box, into] of [
    [assigned, false],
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
      onsubmit: async (e) => {
        e.preventDefault();
        const data = new FormData(el);
        const body = { name: data.get("name"), about: data.get("about"), owner: state.user, machine: machine(), features: [...included] };
        try {
          const updated = await api("POST", `/api/projects/${state.projectId}/changes`, body);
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
      h("div", {}, h("div", { class: "form-label" }, "Assigned to you"), assigned),
      h("div", {}, h("div", { class: "form-label" }, "In this change"), chosen)
    ),
    h(
      "label",
      {},
      h("span", {}, "Name"),
      h("input", { name: "name", placeholder: "Gift card balance", required: true, autocomplete: "off" }),
      h("small", {}, `It keeps this name all the way to production, and becomes a branch on ${machine()}.`)
    ),
    h("label", {}, h("span", {}, "Description"), h("textarea", { name: "about", rows: "3", placeholder: "What this change does, in a sentence or two." })),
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
function openInstall() {
  const dialog = document.getElementById("dialog");
  const command = `curl -fsSL ${location.origin}/install.sh | sh`;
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
      h("p", { class: "form-note" }, "Run this in a terminal on the machine you develop on. Linux only."),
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
  if (busy() || !state.projects.length) return;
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
