// The Sprintless website. Plain JavaScript, no build step: the server owns
// the pipeline and its rules, this file only draws it and sends changes back.

const state = {
  projects: [],
  projectId: null,
  tab: "pipeline", // which view is open
  itemId: null, // the item whose results are shown on the pipeline
  drag: null, // what is being dragged: {id, kind}, kind being a requirement kind or "action"
};

const KIND_MARK = { suite: "T", approval: "A", review: "AI" };
const KIND_TITLE = { suite: "Test suite", approval: "Approval by a person", review: "Review by an AI agent" };
const ITEM_KIND = { branch: "Branch", pr: "Pull request", release: "Release" };
const STATE_LABEL = { blocked: "Blocked", running: "Running", waiting: "Waiting", ready: "Ready to move on", done: "Live" };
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
  for (const child of children.flat()) {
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
const selectedItem = () => project().items.find((i) => i.id === state.itemId);

const gates = (p) => p.steps.filter((s) => s.kind === "gate");
// A runner that needs the developer can only be used by a step they are at.
const canRun = (step, runner) => step.developer || !runner.developer;

function findRequirement(id) {
  const p = project();
  for (const g of gates(p)) {
    const r = (g.requirements || []).find((r) => r.id === id);
    if (r) return r;
  }
  return p.unassigned.find((r) => r.id === id);
}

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

function card(req, check) {
  const el = h(
    "div",
    {
      class: `card ${req.kind}${check ? ` st-${check.status}` : ""}`,
      draggable: "true",
      "data-req": req.id,
      ondragstart: (e) => startDrag(el, e, { id: req.id, kind: req.kind }),
      ondragend: () => endDrag(el),
    },
    h(
      "div",
      { class: "card-top" },
      h("span", { class: "card-kind", title: KIND_TITLE[req.kind] }, KIND_MARK[req.kind]),
      h("span", { class: "card-name" }, req.name),
      h(
        "button",
        {
          class: "card-remove",
          title: req.kind === "suite" ? "Take out of the pipeline" : "Remove",
          "aria-label": `Remove ${req.name}`,
          onclick: () => change("POST", "/move", { requirementId: req.id, gateId: "" }),
        },
        "×"
      )
    )
  );
  if (req.kind === "suite") {
    el.append(h("div", { class: "card-detail" }, `make test-${req.name}`, req.duration ? ` · ${req.duration}` : ""));
  } else if (req.detail) {
    el.append(h("div", { class: "card-detail" }, req.detail));
  }
  if (check) {
    el.append(h("div", { class: "card-status" }, pill(check.status, STATUS_LABEL[check.status])));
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
      class: `action${action.fixed ? " fixed" : ""}`,
      style: at(column, row),
      draggable: action.fixed ? null : "true",
      title: action.fixed ? null : "Drag to another runner",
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
  if (action.from || action.to) {
    const flow = flowState(p, action);
    parts.push(
      h("div", {
        class: `flow ${action.to ? "up" : "down"} ${flow}`,
        style: `grid-column: ${column}; grid-row: ${DIVIDE_ROW} / ${row}`,
        title: FLOW_TITLE[flow],
      })
    );
  }
  return parts;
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

  const head = h(
    "div",
    { class: "gate-head", style: at(column, HEAD_ROW) },
    h("div", { class: "step-label" }, "Gate"),
    h("div", { class: "gate-name" }, gate.name),
    against && h("div", { class: "gate-against" }, `Tests run against ${against.name}`),
    waiting.length > 0 &&
      h(
        "div",
        { class: "gate-waiting" },
        waiting.map((i) =>
          h(
            "button",
            {
              class: "chip",
              "aria-pressed": String(i.id === state.itemId),
              title: `${i.title}: ${STATE_LABEL[i.state]}`,
              onclick: () => select(i.id),
            },
            h("span", { class: `dot ${i.state}` }),
            i.ref
          )
        )
      ),
    h("div", { class: "gate-people" }, requirements.filter((r) => r.kind !== "suite").map((r) => card(r, checks[r.id]))),
    h(
      "div",
      { class: "gate-add" },
      h("button", { onclick: () => change("POST", "/requirements", { gateId: gate.id, kind: "approval" }) }, "+ Approval"),
      h("button", { onclick: () => change("POST", "/requirements", { gateId: gate.id, kind: "review" }) }, "+ AI review")
    )
  );
  makeDropTarget(
    head,
    (drag) => drag.kind === "approval" || drag.kind === "review",
    (drag) => change("POST", "/move", { requirementId: drag.id, gateId: gate.id })
  );

  // The gate reaches down to the last runner it can use, and no further.
  const last = p.runners.findLastIndex((runner) => canRun(gate, runner));
  const cells = p.runners.slice(0, last + 1).map((runner, i) => {
    const usable = canRun(gate, runner);
    const cell = h(
      "div",
      {
        class: `cell${usable ? "" : " off"}${i === last ? " last" : ""}`,
        style: at(column, i + FIRST_RUNNER_ROW),
        "data-gate": gate.id,
        "data-runner": runner.id,
        "aria-label": `${gate.name}, ${runner.name}`,
        "aria-disabled": usable ? null : "true",
      },
      requirements.filter((r) => r.kind === "suite" && r.runsOn === runner.id).map((r) => card(r, checks[r.id]))
    );
    if (usable) {
      makeDropTarget(
        cell,
        (drag) => drag.kind === "suite",
        (drag) => change("POST", "/move", { requirementId: drag.id, gateId: gate.id, runsOn: runner.id })
      );
    }
    return cell;
  });

  const frame = h("div", { class: `gate-frame${focused ? " focus" : ""}`, style: `grid-column: ${column}; grid-row: ${HEAD_ROW} / ${last + FIRST_RUNNER_ROW + 1}` });
  return [frame, head, ...cells];
}

function renderPipeline(p) {
  const pipeline = document.getElementById("pipeline");
  const scroll = pipeline.scrollLeft;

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
  const columns = p.steps.filter((s) => s.kind !== "environment");

  // Fixed widths, so nothing changes size between projects. An environment
  // is wider than its action and reaches out over the gates beside it. Only
  // where two actions with environments stand next to each other is a gap
  // put between them, so their environments do not overlap.
  const hasEnv = (step) => step && step.kind === "action" && Boolean(step.from || step.to);
  const tracks = [];
  const columnOf = columns.map((step, i) => {
    if (hasEnv(step) && hasEnv(columns[i - 1])) tracks.push("110px");
    tracks.push(step.kind === "gate" ? "264px" : "150px");
    return tracks.length + 1;
  });

  columns.forEach((step, i) => {
    const column = columnOf[i];
    const els = step.kind === "gate" ? gateEls(step, column, p) : actionEls(step, column, p);
    const env = p.steps.find((s) => s.kind === "environment" && (s.id === step.to || s.id === step.from));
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

  // A runner that a stretch of steps cannot use is closed in one piece.
  p.runners.forEach((runner, i) => {
    let start = null;
    columns.forEach((step, c) => {
      if (!canRun(step, runner) && start === null) start = c;
      const ends = start !== null && (c === columns.length - 1 || canRun(columns[c + 1], runner));
      if (ends) {
        // It begins where the step before it ends, covering any gap, and a
        // stretch that reaches the last step runs on to the edge.
        const from = start === 0 ? 2 : columnOf[start - 1] + 1;
        const to = c === columns.length - 1 ? -1 : columnOf[c] + 1;
        parts.push(h("div", { class: "closed", style: `grid-column: ${from} / ${to}; grid-row: ${i + FIRST_RUNNER_ROW}` }));
        start = null;
      }
    });
  });

  // The last track takes whatever room is left, and at least what the last
  // environment needs to reach past its action.
  pipeline.style.gridTemplateColumns = `190px ${tracks.join(" ")} minmax(64px, 1fr)`;
  pipeline.style.gridTemplateRows = `auto 34px auto repeat(${p.runners.length}, minmax(64px, auto))`;
  pipeline.replaceChildren(...parts, ...front);
  pipeline.scrollLeft = scroll;
  drawMinimap();

  const tray = document.getElementById("tray");
  tray.replaceChildren(
    ...(p.unassigned.length
      ? p.unassigned.map((r) => card(r))
      : [h("div", { class: "tray-empty" }, "Every test suite is in the pipeline. Drop one here to take it out.")])
  );
}

// ---- In flight ----

function whereText(item, p) {
  const gate = gates(p).find((g) => g.id === item.gateId);
  return gate ? `At the gate "${gate.name}"` : "Through every gate";
}

function why(item) {
  const failed = item.checks.filter((c) => c.status === "failed").map((c) => c.name);
  const open = item.checks.filter((c) => c.status === "waiting" || c.status === "running").map((c) => c.name);
  if (failed.length) return `Stopped because ${failed.join(" and ")} failed.`;
  if (open.length) return `Not through yet: still needs ${open.join(" and ")}.`;
  if (item.state === "ready") return "Every requirement on this gate is met.";
  return "This has passed every gate.";
}

function itemEl(item, p) {
  const open = item.id === state.itemId;
  return h(
    "div",
    { class: `item${open ? " open" : ""}` },
    h(
      "button",
      { class: "item-row", "aria-expanded": String(open), onclick: () => select(item.id) },
      h("span", { class: "item-kind" }, ITEM_KIND[item.kind]),
      h("span", {}, h("span", { class: "item-title" }, item.title), h("span", { class: "item-ref" }, item.ref)),
      h("span", { class: "item-where" }, whereText(item, p)),
      pill(item.state, STATE_LABEL[item.state])
    ),
    open &&
      h(
        "div",
        { class: "item-detail" },
        h("p", {}, why(item)),
        h(
          "div",
          { class: "checks" },
          item.checks.map((c) =>
            h(
              "div",
              { class: "check" },
              pill(c.status, STATUS_LABEL[c.status]),
              h(
                "div",
                {},
                h("span", { class: `check-name ${c.kind}` }, c.name),
                c.runsOn && h("span", { class: "check-meta" }, ` · runs on ${p.runners.find((r) => r.id === c.runsOn)?.name ?? c.runsOn}`),
                c.summary && h("div", { class: "check-meta" }, c.summary),
                c.log && h("pre", {}, c.log)
              )
            )
          )
        )
      )
  );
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
        h("span", {}, h("span", { class: "feature-title" }, f.title), h("span", { class: "item-ref" }, f.ref)),
        // Where the feature is in the pipeline, if anything is carrying it.
        item
          ? h(
              "button",
              {
                class: "chip",
                title: `${item.title}: ${STATE_LABEL[item.state]}. Show in the pipeline`,
                onclick: () => {
                  state.tab = "pipeline";
                  state.itemId = item.id;
                  render();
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

function render() {
  const p = project();
  if (!p) return;
  document.getElementById("projects").replaceChildren(
    ...state.projects.map((x) =>
      h(
        "button",
        {
          "aria-current": String(x.id === p.id),
          onclick: () => {
            state.projectId = x.id;
            state.itemId = null;
            render();
          },
        },
        x.name
      )
    )
  );
  document.getElementById("project-name").textContent = p.name;
  document.getElementById("project-repo").textContent = p.repo;
  document.getElementById("tabs").replaceChildren(
    ...Object.entries(TABS).map(([id, label]) =>
      h(
        "button",
        {
          "aria-current": String(id === state.tab),
          onclick: () => {
            state.tab = id;
            render();
          },
        },
        label
      )
    )
  );
  for (const id of Object.keys(TABS)) document.getElementById(`view-${id}`).hidden = id !== state.tab;
  if (state.tab === "requirements") {
    document.getElementById("epics").replaceChildren(...p.epics.map((e) => epicEl(e, p)));
    return;
  }
  renderPipeline(p);
  document.getElementById("items").replaceChildren(...p.items.map((i) => itemEl(i, p)));
}

async function start() {
  try {
    state.projects = await api("GET", "/api/projects");
    state.projectId = state.projects[0]?.id ?? null;
    render();
  } catch (err) {
    toast(err.message);
  }
}

makeDropTarget(
  document.getElementById("tray"),
  (drag) => drag.kind === "suite",
  (drag) => change("POST", "/move", { requirementId: drag.id, gateId: "" })
);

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
        el.dataset.step === "env" && el.dataset.name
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
