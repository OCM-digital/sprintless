// The Sprintless website. Plain JavaScript, no build step: the server owns
// the pipeline and its rules, this file only draws it and sends changes back.

const state = {
  projects: [],
  projectId: null,
  itemId: null, // the item whose results are shown on the pipeline
  dragId: null, // the requirement being dragged
};

const RUNS_ON = [["local", "Local"], ["server", "Server"], ["github", "GitHub"]];
const KIND_MARK = { suite: "T", approval: "A", review: "AI" };
const KIND_TITLE = { suite: "Test suite", approval: "Approval by a person", review: "Review by an AI agent" };
const ITEM_KIND = { branch: "Branch", pr: "Pull request", release: "Release" };
const STATE_LABEL = { blocked: "Blocked", running: "Running", waiting: "Waiting", ready: "Ready to move on", done: "Live" };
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

function findRequirement(id) {
  const p = project();
  for (const g of p.gates) {
    const r = g.requirements.find((r) => r.id === id);
    if (r) return r;
  }
  return p.unassigned.find((r) => r.id === id);
}

function pill(kind, label) {
  return h("span", { class: `pill ${kind}` }, label);
}

// ---- Requirement cards ----

function card(req, check) {
  const el = h(
    "div",
    {
      class: `card ${req.kind}${check ? ` st-${check.status}` : ""}`,
      draggable: "true",
      "data-req": req.id,
      ondragstart: (e) => {
        state.dragId = req.id;
        e.dataTransfer.effectAllowed = "move";
        e.dataTransfer.setData("text/plain", req.id);
        // Let the browser take its drag image before the card fades.
        setTimeout(() => el.classList.add("dragging"));
      },
      ondragend: () => {
        state.dragId = null;
        clearDropMarks();
        el.classList.remove("dragging");
      },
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
          onclick: () => change("POST", "/move", { requirementId: req.id, gateId: "", index: -1 }),
        },
        "×"
      )
    )
  );

  if (req.kind === "suite") {
    el.append(
      h("div", { class: "card-detail" }, `make test-${req.name}`, req.duration ? ` · ${req.duration}` : ""),
      h(
        "div",
        { class: "runs-on", role: "group", "aria-label": `Where ${req.name} runs` },
        RUNS_ON.map(([value, label]) =>
          h(
            "button",
            {
              "aria-pressed": String(req.runsOn === value),
              onclick: () => req.runsOn !== value && change("PATCH", `/requirements/${req.id}`, { runsOn: value }),
            },
            label
          )
        )
      )
    );
  } else if (req.detail) {
    el.append(h("div", { class: "card-detail" }, req.detail));
  }

  if (check) {
    el.append(h("div", { class: "card-status" }, pill(check.status, STATUS_LABEL[check.status])));
  }
  return el;
}

// ---- Drag and drop ----

function clearDropMarks() {
  document.querySelectorAll(".drop-line").forEach((el) => el.remove());
  document.querySelectorAll(".drop-active").forEach((el) => el.classList.remove("drop-active"));
}

// dropIndex is the position among the cards that are not being dragged.
function dropIndex(list, y) {
  const cards = [...list.querySelectorAll(".card:not(.dragging)")];
  const index = cards.findIndex((c) => {
    const box = c.getBoundingClientRect();
    return y < box.top + box.height / 2;
  });
  return { cards, index: index === -1 ? cards.length : index };
}

function makeDropTarget(zone, list, gateId) {
  zone.addEventListener("dragover", (e) => {
    if (!state.dragId) return;
    // Only test suites can sit outside the pipeline.
    if (!gateId && findRequirement(state.dragId)?.kind !== "suite") return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "move";
    clearDropMarks();
    zone.classList.add("drop-active");
    if (gateId) {
      const { cards, index } = dropIndex(list, e.clientY);
      const line = h("div", { class: "drop-line" });
      if (index < cards.length) list.insertBefore(line, cards[index]);
      else list.append(line);
    }
  });
  zone.addEventListener("dragleave", (e) => {
    if (!zone.contains(e.relatedTarget)) clearDropMarks();
  });
  zone.addEventListener("drop", (e) => {
    if (!state.dragId) return;
    e.preventDefault();
    const index = gateId ? dropIndex(list, e.clientY).index : -1;
    const requirementId = state.dragId;
    state.dragId = null;
    clearDropMarks();
    change("POST", "/move", { requirementId, gateId, index });
  });
}

// ---- Pipeline ----

function stageEl(stage, p) {
  const here = p.items.filter((i) => i.stage === stage.id);
  return h(
    "div",
    { class: "stage" },
    h("span", { class: "stage-name" }, stage.name),
    stage.version && h("span", { class: "stage-version" }, stage.version),
    stage.url && h("span", { class: "stage-url" }, stage.url),
    here.length > 0 &&
      h(
        "div",
        { class: "stage-items" },
        here.map((i) =>
          h(
            "button",
            {
              class: "chip",
              "aria-pressed": String(i.id === state.itemId),
              title: `${i.title}: ${STATE_LABEL[i.state]}`,
              onclick: () => select(i.id),
            },
            i.ref,
            h("span", { class: `dot ${i.state}` })
          )
        )
      )
  );
}

function gateEl(gate) {
  const item = selectedItem();
  const focused = item && item.gateId === gate.id;
  const checks = focused ? Object.fromEntries(item.checks.map((c) => [c.requirementId, c])) : {};

  const list = h(
    "div",
    { class: "gate-list" },
    gate.requirements.length === 0 && h("div", { class: "gate-empty" }, "Nothing required. Drop a test here."),
    gate.requirements.map((r) => card(r, checks[r.id]))
  );
  const el = h(
    "div",
    { class: `gate${focused ? " focus" : ""}` },
    h(
      "div",
      { class: "gate-head" },
      h("div", { class: "gate-label" }, "Gate"),
      h("div", { class: "gate-name" }, gate.name),
      focused && h("div", { class: "gate-state" }, pill(item.state, `${item.ref}: ${STATE_LABEL[item.state]}`))
    ),
    list,
    h(
      "div",
      { class: "gate-add" },
      h("button", { onclick: () => change("POST", "/requirements", { gateId: gate.id, kind: "approval" }) }, "+ Approval"),
      h("button", { onclick: () => change("POST", "/requirements", { gateId: gate.id, kind: "review" }) }, "+ AI review")
    )
  );
  makeDropTarget(el, list, gate.id);
  return el;
}

function renderPipeline(p) {
  const pipeline = document.getElementById("pipeline");
  const scroll = pipeline.scrollLeft;
  const parts = [];
  for (const stage of p.stages) {
    if (parts.length) parts.push(h("div", { class: "link" }));
    parts.push(stageEl(stage, p));
    const gate = p.gates.find((g) => g.from === stage.id);
    if (gate) parts.push(h("div", { class: "link" }), gateEl(gate));
  }
  pipeline.replaceChildren(...parts);
  pipeline.scrollLeft = scroll;

  const tray = document.getElementById("tray");
  tray.replaceChildren(
    ...(p.unassigned.length
      ? p.unassigned.map((r) => card(r))
      : [h("div", { class: "tray-empty" }, "Every test suite is in the pipeline. Drop one here to take it out.")])
  );
}

// ---- In flight ----

function whereText(item, p) {
  const stage = p.stages.find((s) => s.id === item.stage);
  const gate = p.gates.find((g) => g.id === item.gateId);
  if (!gate) return `In ${stage.name}`;
  return `${stage.name} → gate "${gate.name}"`;
}

function why(item) {
  const failed = item.checks.filter((c) => c.status === "failed").map((c) => c.name);
  const open = item.checks.filter((c) => c.status === "waiting" || c.status === "running").map((c) => c.name);
  if (failed.length) return `Stopped because ${failed.join(" and ")} failed.`;
  if (open.length) return `Not through yet: still needs ${open.join(" and ")}.`;
  if (item.state === "ready") return "Every requirement on this gate is met.";
  return "This is the last stage.";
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
                c.runsOn && h("span", { class: "check-meta" }, ` · runs on ${c.runsOn}`),
                c.summary && h("div", { class: "check-meta" }, c.summary),
                c.log && h("pre", {}, c.log)
              )
            )
          )
        )
      )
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

makeDropTarget(document.getElementById("tray"), null, "");
start();
