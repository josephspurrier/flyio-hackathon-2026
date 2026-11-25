// Projects (ADR 0010): a board of tickets per project, a Leader to talk the
// work through with, decisions that wait on the user, and up to two workers
// (each its own Sprite) that take ready tickets and push code.
//
// A project opens in the main view, like a conversation, at
// #/p/<id>/<chat|board|decisions>. Chat is the Leader's conversation in the
// same log and composer as a normal chat (typed or spoken: speech goes to
// /api/turn?transcribe=1 and the text to the Leader, whose reply is read
// aloud unless the agent is muted). Board and Decisions are full pages. The
// open project is polled every 3 s; everything shown comes from
// GET /api/projects/{id}.
"use strict";

const pj = {
  list: $("projects-list"), badge: $("projects-count"), add: $("new-project"),
  page: $("project-page"), empty: $("project-empty"), nav: $("project-nav"), dots: $("project-dots"),
  del: $("project-delete"), edit: $("project-edit"), create: $("project-create"), name: $("project-name"), brief: $("project-brief"),
  error: $("project-error"), board: $("project-board"),
  decisions: $("project-decisions"), composer: $("composer-wrap"),
};
const COLUMNS = [["backlog", "Backlog"], ["ready", "Ready"], ["in_progress", "In progress"],
  ["blocked", "Blocked"], ["review", "Review"], ["done", "Done"]];
const VIEWS = ["chat", "board", "decisions"];
let projectId = "";      // the open project; "" when a conversation is open
let view = "";           // chat, board, decisions, new (the create form), worker (workers.js) or settings (settings.js)
let projectList = [];
let workersOn = true;    // false when the server has no Sprites token (workers.js sets it)
let workerList = [];     // workers.js fills it; declared here because the sidebar's projects list their workers
let project = null;
let pollTimer = 0;
let openTicket = "";
let leaderBusy = false;
let shownPosts = -1;     // Leader posts in the log, so a poll redraws only on change

function pjError(text) {
  pj.error.hidden = !text;
  pj.error.textContent = text || "";
}

async function pjCall(path, opts) {
  const res = await api(path, opts);
  if (!res.ok) throw new Error((await res.text()).trim() || res.statusText);
  return res.status === 204 ? null : res.json();
}

function post(path, body) {
  return pjCall(path, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
}

// ---- sidebar ----

async function loadProjects() {
  try { projectList = await pjCall("/api/projects"); } catch (_) { return; }
  const waiting = projectList.reduce((n, p) => n + (p.waiting || 0), 0);
  pj.badge.textContent = waiting ? String(waiting) : "";
  pj.badge.title = waiting ? `${waiting} decision${waiting > 1 ? "s" : ""} waiting on you` : "";
  renderProjectList();
}

function renderProjectList() {
  pj.list.replaceChildren();
  if (!projectList.length) {
    pj.list.append(make("div", "conv-empty", "No projects yet."));
    return;
  }
  for (const p of projectList) {
    // A project's workers sit under it, folded with its chevron.
    const mine = workerList.filter((w) => w.project === p.id);
    const shut = folded("project:" + p.id) && !mine.some((w) => w.name === workerName);
    const row = make("div", "conv project-item" + (p.id === projectId ? " active" : ""));
    const fold = make("button", "pfold" + (mine.length ? "" : " none"));
    fold.type = "button";
    fold.append(icon("chevron"));
    fold.setAttribute("aria-expanded", String(!shut));
    fold.setAttribute("aria-label", (shut ? "Show" : "Hide") + " the workers of " + p.name);
    fold.addEventListener("click", () => { setFolded("project:" + p.id, !shut); renderProjectList(); });
    const a = make("a", "", p.name);
    a.href = `#/p/${p.id}/chat`;
    a.title = p.name;
    a.addEventListener("click", (e) => { e.preventDefault(); openProject(p.id, "chat"); });
    row.append(a);
    if (p.waiting) {
      const n = make("span", "count alert", String(p.waiting));
      n.title = `${p.waiting} waiting on you`;
      n.addEventListener("click", () => openProject(p.id, "decisions"));
      row.append(n);
    }
    // + adds a worker to this project (two at most, across projects). A
    // worker never moves: it belongs to the project it was added from.
    if (workersOn && workerList.length < 2) {
      const add = make("button", "padd");
      add.type = "button";
      add.append(icon("plus"));
      add.title = "Add a worker to " + p.name + " (starts a Sprite, about a minute)";
      add.setAttribute("aria-label", "Add a worker to " + p.name);
      add.addEventListener("click", () => addWorker(p.id, add));
      row.append(add);
    }
    // The chevron sits at the row's end, as Claude's sidebar does, so the
    // project's name lines up with the chats above it.
    row.append(fold);
    pj.list.append(row);
    if (!shut) for (const w of mine) pj.list.append(workerRow(w, true));
  }
  // A worker whose project is gone (made before workers belonged to one, or
  // still being removed with its project) shows last, so it can be removed.
  for (const w of workerList.filter((w) => !projectList.some((p) => p.id === w.project))) pj.list.append(workerRow(w, false));
}

// ---- entering and leaving ----

function openProjectFromHash() {
  const m = location.hash.match(/^#\/p\/([0-9a-f]+)(?:\/(\w+))?$/);
  if (m) openProject(m[1], VIEWS.includes(m[2]) ? m[2] : "chat");
  return !!m;
}

async function openProject(id, v) {
  if (view === "worker" || view === "settings") leaveProject();
  closeDrawer();
  const same = id === projectId;
  if (!same) {
    stopReply();
    convId = "";
    renderList();
    project = null;
    openTicket = "";
    shownPosts = -1;
    el.log.textContent = "";
    // A search belongs to the project it was typed in.
    ds.search.value = "";
    if (bd.search) bd.search.value = "";
  }
  projectId = id;
  view = v;
  go(`#/p/${id}/${v}`);
  pjError("");
  renderProjectList();
  renderPlaceholder();
  showView();
  if (!same || !project) {
    try { project = await pjCall("/api/projects/" + id); }
    catch (e) { if (projectId === id) pjError("Couldn't open that project: " + e.message); return; }
    if (projectId !== id) return;
  }
  render();
  poll();
  if (v === "chat" && matchMedia("(min-width: 821px)").matches) el.input.focus();
}

function newProject() {
  leaveProject();
  closeDrawer();
  stopReply();
  convId = "";
  renderList();
  el.log.textContent = "";
  view = "new";
  go("#/p/new");
  pjError("");
  showView();
  el.title.textContent = "New project";
  document.title = "New project · Sprite Agent";
  pj.name.focus();
}

// leaveProject puts the main view back to conversations; app.js calls it
// before opening one.
function leaveProject() {
  if (!projectId && !view) return;
  if (view === "worker") leaveWorker();
  if (view === "settings") leaveSettings();
  clearTimeout(pollTimer);
  projectId = "";
  view = "";
  project = null;
  shownPosts = -1;
  el.log.textContent = "";
  showView();
  renderProjectList();
  renderPlaceholder();
}

// showView shows the parts of the main view the current mode needs: the
// chat log and composer for Chat (and for conversations), the page for
// Board, Decisions and New project. The composer stays under Board and
// Decisions too, so the Leader can be talked to while watching the board.
function showView() {
  const inProject = !!projectId;
  const page = view === "board" || view === "decisions" || view === "new";
  const settings = view === "settings";
  el.scroll.hidden = page || settings;
  pj.page.hidden = !page;
  st.page.hidden = !settings;
  st.nav.hidden = !settings || stTab === "memory";
  pj.composer.hidden = view === "new" || settings;
  wk.anchor.hidden = wk.state.hidden = view !== "worker";
  if (view !== "worker") toggleWorkerMenu(false);
  pj.nav.hidden = pj.dots.hidden = pj.del.hidden = pj.edit.hidden = !inProject;
  pj.create.hidden = view !== "new";
  pj.board.hidden = view !== "board";
  pj.decisions.hidden = view !== "decisions";
  if (view !== "decisions") ds.bar.hidden = true;
  if (inProject || view === "new" || view === "worker" || settings) showEmpty(false);
  pj.empty.hidden = !(inProject && view === "chat" && project && !leaderPosts().length && !leaderBusy);
  for (const a of pj.nav.querySelectorAll("a")) {
    a.href = `#/p/${projectId}/${a.dataset.view}`;
    if (a.dataset.view === view) a.setAttribute("aria-current", "page"); else a.removeAttribute("aria-current");
  }
  if (typeof showPick === "function") showPick();
}

// ---- rendering the open project ----

function render() {
  if (!project) return;
  if (typeof showPick === "function") showPick();
  el.title.textContent = project.name;
  document.title = project.name + " · Sprite Agent";
  const waiting = project.decisions.filter((d) => d.status === "open").length;
  pj.nav.querySelector('[data-view="decisions"] .count').textContent = waiting ? String(waiting) : "";
  renderDots();
  if (view === "chat") renderChat();
  if (view === "board") renderBoard();
  if (view === "decisions") renderDecisions();
  showView();
}

// workerState is a worker's state in words, as seen from this project.
function workerState(w) {
  if (w.state !== "ready") return w.state;
  if (w.mode === "off") return "off";
  if (w.project !== project.id) return "on another project";
  return w.ticket ? "working on " + w.ticket : "waiting for a ready ticket";
}

function workerClass(w) {
  if (w.state === "error") return "error";
  if (w.state !== "ready") return "setting";
  if (w.ticket && w.project === project.id) return "busy";
  return w.mode === "off" || w.project !== project.id ? "off" : "idle";
}

// renderDots is the header's one dot per worker, coloured by what it is doing.
function renderDots() {
  pj.dots.replaceChildren();
  if (!project.workers_on) return;
  for (const w of [...project.workers].sort((a, b) => a.slot - b.slot)) {
    const d = make("a", "wdot " + workerClass(w));
    d.href = "#/w/" + w.name;
    d.title = `Worker ${w.slot}: ${workerState(w)}. Open its page`;
    d.setAttribute("aria-label", d.title);
    d.addEventListener("click", (e) => { e.preventDefault(); openWorker(w.name); });
    pj.dots.append(d);
  }
}

// ---- the board ----
//
// A toolbar (filter by worker), the columns, and the open ticket in a panel
// on the right (docked beside the columns on a wide screen, over them on a
// narrow one), the way Linear and Jira show an issue. The parts are made
// once and filled on each poll, so the panel keeps its scroll and a menu
// that is open in it stays open.

let boardFilter = localStorage.getItem("boardFilter") || "all"; // all, none, or a worker's name
let shownTicket = "";   // what the panel last drew, to redraw only on change
const bd = {};

// searchBox is the search on Board and Decisions: it filters as you type
// (no Enter), and Escape clears it.
function searchBox(label, render) {
  const i = make("input", "search");
  i.type = "search";
  i.placeholder = label;
  i.setAttribute("aria-label", label);
  i.autocomplete = "off";
  i.addEventListener("input", () => { if (project) render(); });
  i.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && i.value) { e.stopPropagation(); i.value = ""; if (project) render(); }
  });
  return i;
}

function plural(n, word) { return n + " " + word + (n === 1 ? "" : "s"); }

// matches is true when every word typed appears in one of texts, in any
// case and any order: "login bug" finds "Fix the bug in the login form".
function matches(q, ...texts) {
  const words = (q || "").toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return true;
  const hay = texts.filter(Boolean).join("\n").toLowerCase();
  return words.every((w) => hay.includes(w));
}

const ds = { bar: $("decisions-bar"), count: $("decisions-count"), search: null };
ds.search = searchBox("Search decisions", () => renderDecisions());
$("decisions-search").replaceWith(ds.search);

function boardParts() {
  if (bd.root) return bd;
  bd.root = pj.board;
  bd.bar = make("div", "board-bar");
  bd.filter = make("div", "seg board-filter");
  bd.filter.setAttribute("role", "group");
  bd.filter.setAttribute("aria-label", "Show tickets");
  bd.count = make("span", "board-count");
  bd.search = searchBox("Search tickets", renderBoard);
  bd.bar.append(bd.filter, bd.search, bd.count);
  bd.body = make("div", "board-body");
  bd.cols = make("div", "board");
  bd.panel = make("aside", "tpanel");
  bd.panel.setAttribute("aria-label", "Ticket");
  bd.panel.tabIndex = -1;
  bd.panel.hidden = true;
  bd.body.append(bd.cols, bd.panel);
  bd.root.append(bd.bar, bd.body);
  // The dimmed board behind the drawer is the body's ::after: a click on it
  // lands on the body itself.
  bd.body.addEventListener("click", (e) => { if (e.target === bd.body && openTicket) closeTicket(); });
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && dnd.active) { e.preventDefault(); dragEnd(null); return; }
    if (e.key === "Escape" && openTicket && view === "board" && !e.target.closest?.("select")) closeTicket();
  });
  return bd;
}

function workerLabel(name) {
  const w = (project?.workers || []).find((x) => x.name === name);
  return "Worker " + (w ? w.slot : name.split("-").pop());
}

// workerPill is a ticket's assignee: a dot that shows what the worker is
// doing, and its name.
function workerPill(name) {
  const pill = make("span", "wpill");
  const w = (project?.workers || []).find((x) => x.name === name);
  pill.append(make("span", "wdot " + (w ? workerClass(w) : "off")), document.createTextNode(workerLabel(name)));
  if (w) pill.title = workerLabel(name) + ": " + workerState(w);
  else pill.title = "This worker was removed";
  return pill;
}

function renderBoard() {
  const b = boardParts();
  // Not under a drag, nor before the server has the drop: the drop redraws.
  if (dnd.active || dnd.saving) return;
  const workers = [...(project.workers || [])].sort((a, c) => a.slot - c.slot);
  if (boardFilter !== "all" && boardFilter !== "none" && !workers.some((w) => w.name === boardFilter)) boardFilter = "all";
  // The filter: everything, each worker's, and nobody's.
  b.filter.replaceChildren();
  const opts = [["all", "All tickets"], ...workers.map((w) => [w.name, "Worker " + w.slot]), ["none", "Unassigned"]];
  for (const [v, label] of opts) {
    const a = make("button", "", label);
    a.type = "button";
    a.dataset.filter = v;
    if (v === boardFilter) a.setAttribute("aria-pressed", "true");
    a.addEventListener("click", () => { boardFilter = v; localStorage.setItem("boardFilter", v); renderBoard(); });
    b.filter.append(a);
  }
  const q = b.search.value;
  const shown = project.tickets.filter((t) => (boardFilter === "all" || (boardFilter === "none" ? !t.assignee : t.assignee === boardFilter)) &&
    matches(q, t.id, t.title, t.body, t.notes, t.decision, t.assignee && workerLabel(t.assignee)));
  b.count.textContent = project.tickets.length
    ? (shown.length === project.tickets.length ? plural(shown.length, "ticket") : `${shown.length} of ${plural(project.tickets.length, "ticket")}`) : "";
  b.bar.hidden = !project.tickets.length;
  b.cols.replaceChildren();
  if (!project.tickets.length) {
    b.cols.append(make("p", "hint", "No tickets yet. Tell the Leader what to build and it plans the tickets."));
  } else {
    for (const [status, label] of COLUMNS) {
      const ts = shown.filter((t) => t.status === status);
      const col = make("section", "column " + status);
      col.dataset.status = status;
      const h = make("h3");
      h.append(make("span", "sdot " + status), make("span", "", label), make("span", "count", String(ts.length)));
      const list = make("div", "column-list");
      for (const t of ts) list.append(ticketCard(t));
      if (!ts.length) list.append(make("p", "column-empty", "None"));
      col.append(h, list);
      b.cols.append(col);
    }
  }
  renderTicketPanel();
}

function ticketCard(t) {
  const card = make("button", "ticket" + (openTicket === t.id ? " open" : ""));
  card.type = "button";
  card.dataset.id = t.id;
  card.append(make("span", "ttitle", t.title));
  const meta = make("span", "tmeta");
  meta.append(make("span", "tid", t.id));
  if (t.decision) meta.append(make("span", "tflag", "Waits on " + t.decision));
  else if (t.notes && t.status !== "done") meta.append(make("span", "tflag", "Sent back"));
  if (t.assignee) meta.append(workerPill(t.assignee));
  card.append(meta);
  card.addEventListener("click", () => {
    if (dnd.justDropped) return;
    openTicketPanel(openTicket === t.id ? "" : t.id);
  });
  card.addEventListener("pointerdown", (e) => dragPress(e, t, card));
  // Alt+Up and Alt+Down move a ticket within its column, for the keyboard.
  card.addEventListener("keydown", (e) => {
    if (!e.altKey || (e.key !== "ArrowUp" && e.key !== "ArrowDown")) return;
    e.preventDefault();
    const sib = e.key === "ArrowUp" ? card.previousElementSibling : card.nextElementSibling;
    if (!sib?.classList.contains("ticket")) return;
    ticketChange(t.id, e.key === "ArrowUp" ? { before: sib.dataset.id } : { after: sib.dataset.id })
      .then(() => bd.cols.querySelector(`.ticket[data-id="${t.id}"]`)?.focus());
  });
  return card;
}

function openTicketPanel(id) {
  openTicket = id;
  shownTicket = "";
  renderBoard();
  if (id) bd.panel.focus({ preventScroll: true });
}

function closeTicket() {
  const id = openTicket;
  openTicketPanel("");
  bd.cols.querySelector(`.ticket[data-id="${id}"]`)?.focus();
}

// renderTicketPanel draws the open ticket: its properties (status and
// assignee, both editable while no worker holds it), the description, the
// review notes and summary, and its activity.
function renderTicketPanel() {
  const t = openTicket && project.tickets.find((x) => x.id === openTicket);
  bd.body.classList.toggle("with-panel", !!t);
  bd.panel.hidden = !t;
  if (!t) { openTicket = ""; shownTicket = ""; return; }
  const key = JSON.stringify([t, project.workers?.map((w) => [w.name, w.state, w.mode, w.ticket, w.project])]);
  if (key === shownTicket) return;
  // A menu that is open would close under the user: redraw on the next poll.
  if (bd.panel.contains(document.activeElement) && document.activeElement.tagName === "SELECT") return;
  shownTicket = key;
  const scroll = bd.panel.scrollTop;
  const p = bd.panel;
  p.replaceChildren();

  const head = make("header", "tpanel-head");
  head.append(make("span", "tid", t.id));
  const close = make("button", "icon-btn tpanel-close", "×");
  close.type = "button";
  close.title = "Close (Esc)";
  close.setAttribute("aria-label", "Close the ticket");
  close.addEventListener("click", closeTicket);
  head.append(close);
  p.append(head, make("h2", "tpanel-title", t.title));

  const held = t.status === "in_progress" || t.status === "review" || (t.status === "blocked" && t.decision);
  const props = make("dl", "tprops");
  const prop = (label, value) => { props.append(make("dt", "", label)); const dd = make("dd"); dd.append(value); props.append(dd); };

  // Status: a menu while no worker holds it.
  const label = Object.fromEntries(COLUMNS);
  if (held) {
    const s = make("span", "spill " + t.status);
    s.append(make("span", "sdot " + t.status), document.createTextNode(label[t.status]));
    prop("Status", s);
  } else {
    const mv = make("select", "tselect");
    mv.setAttribute("aria-label", "Status of " + t.id);
    for (const [st, l] of COLUMNS) {
      if (st === "in_progress" || st === "review") continue;
      const o = make("option", "", l);
      o.value = st;
      if (st === t.status) o.selected = true;
      mv.append(o);
    }
    mv.addEventListener("change", () => ticketChange(t.id, { status: mv.value }));
    prop("Status", mv);
  }

  // Assignee: a menu of the workers while no worker holds it.
  const workers = [...(project.workers || [])].sort((a, c) => a.slot - c.slot);
  if (held || !workers.length) {
    const v = t.assignee ? workerPill(t.assignee) : make("span", "muted", workers.length ? "Unassigned" : "Unassigned (add a worker with + under Workers)");
    prop("Assignee", v);
  } else {
    const as = make("select", "tselect");
    as.setAttribute("aria-label", "Assignee of " + t.id);
    const none = make("option", "", "Unassigned");
    none.value = "";
    as.append(none);
    for (const w of workers) {
      const o = make("option", "", `Worker ${w.slot}` + (w.mode === "off" ? " (off)" : ""));
      o.value = w.name;
      if (w.name === t.assignee) o.selected = true;
      as.append(o);
    }
    if (t.assignee && !workers.some((w) => w.name === t.assignee)) {
      const o = make("option", "", workerLabel(t.assignee) + " (removed)");
      o.value = t.assignee;
      o.selected = true;
      as.append(o);
    }
    as.addEventListener("change", () => ticketChange(t.id, { assignee: as.value }));
    prop("Assignee", as);
  }
  if (t.assignee && t.status === "ready") {
    const w = workers.find((x) => x.name === t.assignee);
    if (w && (w.mode === "off" || w.project !== project.id)) {
      props.append(make("dd", "tprop-note", `Worker ${w.slot} is off: it takes this ticket once it is started (on its page, or ask the Leader).`));
    }
  }
  if (t.decision) {
    const a = make("a", "", t.decision);
    a.href = `#/p/${project.id}/decisions`;
    prop("Waits on", a);
  }
  if (t.commit) {
    let c = document.createTextNode(t.commit.slice(0, 7));
    if (project.repo) {
      c = make("a", "", t.commit.slice(0, 7));
      c.href = project.repo + "/commit/" + t.commit;
      c.target = "_blank";
      c.rel = "noopener";
    }
    prop("Commit", c);
  }
  prop("Updated", document.createTextNode(new Date(t.updated).toLocaleString([], { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" })));
  p.append(props);

  const section = (title, body) => {
    const s = make("section", "tsection");
    s.append(make("h3", "", title), body);
    p.append(s);
  };
  section("Description", t.body ? richText(t.body) : make("p", "muted", "No description."));
  if (t.notes) section("Review notes", richText(t.notes));
  if (t.summary) section("Summary", richText(t.summary));
  if (t.log?.length) {
    const ul = make("ol", "tlog");
    for (const l of t.log.slice(-50)) {
      const li = make("li", l.kind);
      li.append(make("time", "", new Date(l.at).toLocaleTimeString([], { hour: "numeric", minute: "2-digit" })),
        make("span", "", l.text));
      ul.append(li);
    }
    section("Activity", ul);
  }
  p.scrollTop = scroll;
}

async function ticketChange(id, body) {
  try {
    project = await post(`/api/projects/${project.id}/tickets/${id}`, body);
    pjError("");
  } catch (e) { pjError(e.message); }
  dnd.saving = false;
  shownTicket = "";
  render();
  loadProjects();
}

// ---- drag and drop ----
//
// A card is dragged with pointer events rather than HTML5 drag and drop:
// that one draws its own translucent snapshot, cannot animate the other
// cards, and does nothing on a phone. Here the card lifts into a ghost that
// follows the pointer, its place stays as a faded outline (where it was), a
// slot opens where it would land (where it goes), and the cards around the
// slot slide to make room (what moves). A column that will not take it
// (in progress and review are the workers'; a ticket a worker holds only
// reorders in its own column) dims. On a phone a drag starts after a short
// hold, so a swipe still scrolls. The drop moves the card into the slot,
// then saves its place (before or after its new neighbour) and, across
// columns, its status.

const dnd = { active: false, saving: false, justDropped: false };
const EASE = "cubic-bezier(.2, .8, .2, 1)";

function isHeld(t) {
  return t.status === "in_progress" || t.status === "review" || (t.status === "blocked" && !!t.decision);
}

function canDrop(t, status) {
  if (status === t.status) return true;
  return !isHeld(t) && status !== "in_progress" && status !== "review";
}

function dragPress(e, t, card) {
  if (e.button !== 0 || dnd.active || dnd.saving) return;
  const touch = e.pointerType === "touch";
  const p = { t, card, x: e.clientX, y: e.clientY, id: e.pointerId, timer: 0 };
  const move = (ev) => {
    if (ev.pointerId !== p.id) return;
    if (dnd.active) return dragMove(ev);
    const far = Math.hypot(ev.clientX - p.x, ev.clientY - p.y) > 6;
    if (touch && far) return stop(); // a swipe: let it scroll
    if (!touch && far) dragStart(p, ev);
  };
  const up = (ev) => {
    if (ev.pointerId !== p.id) return;
    const was = dnd.active;
    stop();
    if (was) dragEnd(ev.type === "pointercancel" ? null : ev);
  };
  // On a phone, once the drag starts the page must not scroll under it.
  const block = (ev) => { if (dnd.active) ev.preventDefault(); };
  function stop() {
    clearTimeout(p.timer);
    removeEventListener("pointermove", move);
    removeEventListener("pointerup", up);
    removeEventListener("pointercancel", up);
    removeEventListener("touchmove", block);
  }
  addEventListener("pointermove", move);
  addEventListener("pointerup", up);
  addEventListener("pointercancel", up);
  addEventListener("touchmove", block, { passive: false });
  if (touch) p.timer = setTimeout(() => { dragStart(p, { clientX: p.x, clientY: p.y }); navigator.vibrate?.(10); }, 220);
}

function dragStart(p, ev) {
  const r = p.card.getBoundingClientRect();
  Object.assign(dnd, {
    active: true, t: p.t, card: p.card, w: r.width, h: r.height,
    dx: ev.clientX - r.left, dy: ev.clientY - r.top, px: ev.clientX, py: ev.clientY,
    home: p.card.parentElement, list: null, before: null, raf: 0,
  });
  const g = p.card.cloneNode(true);
  g.className = "ticket drag-ghost";
  g.removeAttribute("data-id");
  Object.assign(g.style, { width: r.width + "px", height: r.height + "px", left: "0px", top: "0px" });
  document.body.append(g);
  dnd.ghost = g;
  placeGhost();
  requestAnimationFrame(() => g.classList.add("lifted"));
  dnd.slot = make("div", "drop-slot");
  dnd.slot.style.height = r.height + "px";
  p.card.classList.add("drag-source");
  document.body.classList.add("is-dragging");
  bd.cols.classList.add("dragging");
  for (const c of bd.cols.querySelectorAll(".column")) c.classList.toggle("no-drop", !canDrop(p.t, c.dataset.status));
  dnd.raf = requestAnimationFrame(autoScroll);
  dragMove(ev);
}

function placeGhost() {
  dnd.ghost.style.transform = `translate3d(${dnd.px - dnd.dx}px, ${dnd.py - dnd.dy}px, 0)`;
}

function dragMove(ev) {
  dnd.px = ev.clientX;
  dnd.py = ev.clientY;
  placeGhost();
  const under = document.elementFromPoint(dnd.px, dnd.py);
  const col = under?.closest?.("#project-board .column");
  for (const c of bd.cols.querySelectorAll(".column.drop-over")) if (c !== col) c.classList.remove("drop-over");
  if (!col || !canDrop(dnd.t, col.dataset.status)) return moveSlot(null, null);
  col.classList.add("drop-over");
  const list = col.querySelector(".column-list");
  // The card the pointer is above (by its middle) is the one to go before.
  let before = null;
  for (const c of list.querySelectorAll(".ticket")) {
    if (c === dnd.card) continue;
    const r = c.getBoundingClientRect();
    if (dnd.py < r.top + r.height / 2) { before = c; break; }
  }
  // Its own place: show the outline it left as the target, no slot.
  const home = list === dnd.home && before === nextCard(dnd.card);
  if (home) return moveSlot(null, null);
  moveSlot(list, before);
}

function nextCard(c) {
  let n = c.nextElementSibling;
  while (n && !n.classList.contains("ticket")) n = n.nextElementSibling;
  return n;
}

// moveSlot opens the slot at its new place and slides the cards around it
// there (FLIP: measure, move, then play each card from where it was).
function moveSlot(list, before) {
  if (dnd.list === list && dnd.before === before) return;
  dnd.card.classList.toggle("drag-home", !list);
  const lists = new Set([dnd.list, list].filter(Boolean));
  const first = new Map();
  for (const l of lists) for (const c of l.querySelectorAll(".ticket, .column-empty")) first.set(c, c.getBoundingClientRect().top);
  if (list) {
    const fresh = !dnd.slot.isConnected || dnd.list !== list;
    list.insertBefore(dnd.slot, before);
    if (fresh) dnd.slot.animate([{ height: "0px", opacity: 0 }, { height: dnd.h + "px", opacity: 1 }], { duration: 160, easing: EASE });
  } else {
    dnd.slot.remove();
  }
  dnd.list = list;
  dnd.before = before;
  for (const [c, top] of first) {
    const d = top - c.getBoundingClientRect().top;
    if (d) c.animate([{ transform: `translateY(${d}px)` }, { transform: "none" }], { duration: 180, easing: EASE });
  }
}

// autoScroll moves the columns sideways, or a column down or up, while the
// pointer is near their edge.
function autoScroll() {
  if (!dnd.active) return;
  const edge = 56, step = (d) => Math.round(Math.max(-1, Math.min(1, d)) * 14);
  const r = bd.cols.getBoundingClientRect();
  if (dnd.px < r.left + edge) bd.cols.scrollLeft += step((dnd.px - r.left - edge) / edge);
  else if (dnd.px > r.right - edge) bd.cols.scrollLeft += step((dnd.px - r.right + edge) / edge);
  const l = dnd.list || document.elementFromPoint(dnd.px, dnd.py)?.closest?.(".column")?.querySelector(".column-list");
  if (l) {
    const lr = l.getBoundingClientRect();
    if (dnd.py < lr.top + edge) l.scrollTop += step((dnd.py - lr.top - edge) / edge);
    else if (dnd.py > lr.bottom - edge) l.scrollTop += step((dnd.py - lr.bottom + edge) / edge);
  }
  dnd.raf = requestAnimationFrame(autoScroll);
}

// dragEnd drops (ev) or cancels (null): the ghost settles into the slot, or
// flies back to where the card was.
function dragEnd(ev) {
  cancelAnimationFrame(dnd.raf);
  const drop = ev && dnd.list;
  const target = (drop ? dnd.slot : dnd.card).getBoundingClientRect();
  const g = dnd.ghost;
  g.classList.remove("lifted");
  const anim = g.animate([{ transform: g.style.transform }, { transform: `translate3d(${target.left}px, ${target.top}px, 0)` }],
    { duration: 170, easing: EASE, fill: "forwards" });
  const { t, card, list, slot } = dnd;
  dnd.active = false;
  dnd.saving = !!drop;
  dnd.justDropped = true;
  setTimeout(() => { dnd.justDropped = false; }, 0);
  anim.finished.catch(() => {}).then(() => {
    g.remove();
    document.body.classList.remove("is-dragging");
    bd.cols.classList.remove("dragging");
    for (const c of bd.cols.querySelectorAll(".column")) c.classList.remove("no-drop", "drop-over");
    card.classList.remove("drag-source", "drag-home");
    if (!drop) { slot.remove(); return; }
    list.replaceChild(card, slot);
    card.animate([{ boxShadow: "0 0 0 2px var(--accent)" }, { boxShadow: "0 0 0 0 transparent" }], { duration: 600, easing: "ease-out" });
    const status = list.closest(".column").dataset.status;
    const body = {};
    const next = nextCard(card);
    let prev = card.previousElementSibling;
    while (prev && !prev.classList.contains("ticket")) prev = prev.previousElementSibling;
    if (next) body.before = next.dataset.id;
    else if (prev) body.after = prev.dataset.id;
    else {
      // Alone in its column: after the last ticket of that status, if any
      // is hidden by the filter, else at the end.
      const same = project.tickets.filter((x) => x.status === status && x.id !== t.id);
      if (same.length) body.after = same[same.length - 1].id;
    }
    if (status !== t.status) body.status = status;
    if (!body.before && !body.after && !body.status) { dnd.saving = false; renderBoard(); return; }
    ticketChange(t.id, body);
  });
}

function labelled(label, text) {
  const p = make("p", "tline");
  p.append(make("strong", "", label + " "), document.createTextNode(text));
  return p;
}

function renderDecisions() {
  // Keep a half-written answer across polls.
  const drafts = {};
  for (const ta of pj.decisions.querySelectorAll("textarea")) drafts[ta.dataset.id] = ta.value;
  const focused = document.activeElement?.dataset?.id;
  pj.decisions.replaceChildren();
  ds.bar.hidden = !project.decisions.length;
  if (!project.decisions.length) {
    pj.decisions.append(make("p", "hint", "No decisions yet. When a worker or the Leader needs you, the question shows here."));
    return;
  }
  const order = { open: 0, review: 1, resolved: 2 };
  const q = ds.search.value;
  const all = project.decisions;
  const shown = all.filter((d) => matches(q, d.id, d.ticket, d.question, ...(d.options || []),
    ...d.thread.map((x) => x.text)));
  ds.count.textContent = shown.length === all.length ? plural(all.length, "decision") : `${shown.length} of ${plural(all.length, "decision")}`;
  if (!shown.length) pj.decisions.append(make("p", "hint", "No decision matches that search."));
  const sorted = shown.sort((a, b) => order[a.status] - order[b.status] || b.id.localeCompare(a.id, undefined, { numeric: true }));
  for (const d of sorted) {
    const card = make("article", "decision " + d.status);
    const h = make("header");
    h.append(make("strong", "", d.id + (d.ticket ? " · " + d.ticket : "")),
      make("span", "dstate", { open: "waiting on you", review: "with the Leader", resolved: "resolved" }[d.status]));
    card.append(h);
    for (const x of d.thread) {
      const p = make("div", "dpost " + x.from);
      p.append(make("span", "from", x.from), richText(x.text));
      card.append(p);
    }
    if (d.status === "open") {
      // The choices as buttons, then a free answer (Other), then a way to
      // talk it over with the Leader in the project's chat.
      const send = async (text, btn) => {
        for (const x of card.querySelectorAll("button")) x.disabled = true;
        try { project = await post(`/api/projects/${project.id}/decisions/${d.id}`, { text }); render(); loadProjects(); }
        catch (err) { pjError(err.message); for (const x of card.querySelectorAll("button")) x.disabled = false; btn?.focus(); }
      };
      if (d.options?.length) {
        const opts = make("div", "dopts");
        d.options.forEach((o, i) => {
          const b = make("button", "dopt");
          b.type = "button";
          b.append(make("span", "dkey", String.fromCharCode(65 + i)), richText(o));
          b.addEventListener("click", () => send(o, b));
          opts.append(b);
        });
        card.append(opts);
      }
      const f = make("form", "dreply");
      const ta = make("textarea");
      ta.rows = 2;
      ta.placeholder = d.options?.length ? "Other: write your own answer" : "Your answer";
      ta.dataset.id = d.id;
      ta.value = drafts[d.id] || "";
      const b = make("button", "btn primary", "Answer");
      f.append(ta, b);
      f.addEventListener("submit", (e) => {
        e.preventDefault();
        if (ta.value.trim()) send(ta.value);
      });
      ta.addEventListener("keydown", (e) => {
        if (e.key === "Enter" && !e.shiftKey && !e.isComposing) { e.preventDefault(); f.requestSubmit(); }
      });
      const talk = make("button", "btn dtalk", "Chat with the Leader about this");
      talk.type = "button";
      talk.addEventListener("click", () => {
        if (leaderBusy) { pjError("The Leader is still answering. Try again in a moment."); return; }
        projectSay(`I'd like to talk through ${d.id} before I answer it.\n\n> ${d.question.replace(/\n/g, "\n> ")}`);
      });
      card.append(f, talk);
      if (focused === d.id) setTimeout(() => ta.focus(), 0);
    }
    pj.decisions.append(card);
  }
}

// richText renders the Markdown that Claude writes (headings, lists,
// numbered lists, code blocks, quotes, **bold**, *italic*, `code`,
// [links](url) and bare URLs) in every reply: conversations, the Leader,
// workers and decisions. Built as nodes, never innerHTML: the text comes
// from the model. A GitHub commit link reads as "commit abc1234".
function richText(text) {
  const root = make("div", "text md");
  const lines = String(text ?? "").replace(/\r/g, "").split("\n");
  let para = null;      // the open paragraph
  let lists = [];       // open lists, innermost last: { el, indent, ordered }
  const endPara = () => { para = null; };
  const endLists = () => { lists = []; };
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const fence = line.match(/^\s*```/);
    if (fence) {
      endPara(); endLists();
      const code = [];
      for (i++; i < lines.length && !/^\s*```/.test(lines[i]); i++) code.push(lines[i]);
      const pre = make("pre");
      pre.append(make("code", "", code.join("\n")));
      root.append(pre);
      continue;
    }
    if (!line.trim()) { endPara(); if (!/^\s*([-*+]|\d+[.)])\s/.test(lines[i + 1] || "")) endLists(); continue; }
    const h = line.match(/^(#{1,6})\s+(.*)$/);
    if (h) {
      endPara(); endLists();
      const el = make("h" + Math.min(6, h[1].length + 2));
      inline(el, h[2]);
      root.append(el);
      continue;
    }
    if (/^\s*([-*_])(\s*\1){2,}\s*$/.test(line)) { endPara(); endLists(); root.append(make("hr")); continue; }
    const q = line.match(/^\s*>\s?(.*)$/);
    if (q) {
      endPara(); endLists();
      let bq = root.lastElementChild;
      if (bq?.tagName !== "BLOCKQUOTE") { bq = make("blockquote"); root.append(bq); } else bq.append(make("br"));
      inline(bq, q[1]);
      continue;
    }
    const li = line.match(/^(\s*)([-*+]|\d+[.)])\s+(.*)$/);
    if (li) {
      endPara();
      const indent = li[1].replace(/\t/g, "  ").length, ordered = /\d/.test(li[2]);
      while (lists.length && lists.at(-1).indent > indent) lists.pop();
      let top = lists.at(-1);
      if (!top || top.indent < indent || top.ordered !== ordered) {
        if (top && top.indent === indent) lists.pop();
        const el = make(ordered ? "ol" : "ul");
        if (ordered && parseInt(li[2]) > 1) el.start = parseInt(li[2]);
        const parent = lists.at(-1)?.el.lastElementChild || root;
        parent.append(el);
        top = { el, indent, ordered };
        lists.push(top);
      }
      const item = make("li");
      inline(item, li[3]);
      top.el.append(item);
      continue;
    }
    // A line under a list item, indented: more of that item.
    if (lists.length && /^\s+/.test(line)) {
      const item = lists.at(-1).el.lastElementChild;
      item.append(make("br"));
      inline(item, line.trim());
      continue;
    }
    endLists();
    if (!para) { para = make("p"); root.append(para); } else para.append(make("br"));
    inline(para, line);
  }
  return root;
}

// inline appends one line's inline Markdown to el.
function inline(el, text) {
  const re = /(`[^`\n]+`|\*\*[^*\n]+\*\*|__[^_\n]+__|\[[^\]\n]+\]\(https?:\/\/[^\s)]+\)|https?:\/\/[^\s<>"')\]]+|(?<![\w*])\*[^*\s][^*\n]*\*(?!\w)|(?<!\w)_[^_\s][^_\n]*_(?!\w))/;
  for (const part of String(text).split(re)) {
    if (!part) continue;
    let m;
    if (part.length > 2 && part[0] === "`" && part.at(-1) === "`") {
      el.append(make("code", "", part.slice(1, -1)));
    } else if ((m = part.match(/^(\*\*|__)(.+)\1$/))) {
      const b = make("strong"); inline(b, m[2]); el.append(b);
    } else if ((m = part.match(/^\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)$/))) {
      el.append(link(m[2], m[1]));
    } else if (/^https?:\/\//.test(part)) {
      const url = part.replace(/[.,;:]+$/, "");
      el.append(link(url), part.slice(url.length));
    } else if ((m = part.match(/^([*_])(.+)\1$/))) {
      const e = make("em"); inline(e, m[2]); el.append(e);
    } else {
      el.append(part);
    }
  }
}

function link(url, label) {
  const a = make("a", "", label || url);
  a.href = url; a.target = "_blank"; a.rel = "noopener";
  const c = !label && url.match(/\/commit\/([0-9a-f]{7})[0-9a-f]*$/);
  if (c) a.textContent = "commit " + c[1];
  return a;
}

// ---- the Leader's chat, in the main log ----

// addPost shows one saved post: the user's as a user message, the Leader's
// as a reply (with what its tools did as chips, and read aloud), and a
// worker's news as an update card.
function addPost(x) {
  if (x.from === "user") return addMessage("user", x.text);
  const m = addMessage(x.from === "leader" ? "bot" : "event", "");
  if (x.from === "event") m.body.prepend(make("span", "from", "Update"));
  m.textEl.replaceWith(richText(x.text));
  if (x.actions?.length) {
    const row = make("div", "lacts");
    for (const a of x.actions) row.append(make("span", "chip", a));
    m.body.append(row);
  }
  if (x.from === "leader") addActions(m);
  return m;
}

// leaderPosts is the Leader conversation since the last /clear (the
// server keeps the older posts behind a "clear" post).
function leaderPosts(p = project) {
  const all = p?.leader || [];
  const i = all.findLastIndex((x) => x.from === "clear");
  return all.slice(i + 1);
}

function renderChat(force) {
  const posts = leaderPosts();
  if (!force && posts.length === shownPosts) return;
  const stick = shownPosts < 0 || nearBottom();
  el.log.textContent = "";
  for (const x of posts) addPost(x);
  shownPosts = posts.length;
  if (stick) scrollDown(true);
}

// projectSay is a typed message to the Leader (from the composer).
function projectSay(text) {
  if (view !== "chat") openProject(projectId, "chat");
  leaderSend(text, addMessage("user", text));
}

// projectVoice is a spoken one: transcribed alone, then sent as text.
async function projectVoice(wav) {
  if (leaderBusy) return;
  const id = projectId;
  ensureAudio();
  silence();
  const user = addMessage("user", "…");
  addMeta(user, "mic", "Spoken");
  scrollDown(true);
  setStatus("thinking", "Transcribing");
  let text = "";
  try {
    const res = await api("/api/turn?transcribe=1", { method: "POST", headers: { "Content-Type": "audio/wav" }, body: wav });
    if (!res.ok) throw new Error((await res.text()).trim() || "server " + res.status);
    text = (await res.json()).text || "";
  } catch (e) {
    user.msg.remove();
    leaderError("Couldn't transcribe that: " + e.message);
    idleStatus();
    return;
  }
  if (!text || projectId !== id) { user.msg.remove(); idleStatus(); return; }
  user.textEl.textContent = text;
  leaderSend(text, user);
}

function leaderError(text) {
  if (view === "chat") addError(text); else pjError(text);
}

// leaderSend streams the Leader's answer the way a conversation's turn
// streams: text as it is written, a chip as each tool runs, and each
// sentence's speech as soon as it is made (unless the agent is muted). The
// board is redrawn from the project that ends the stream. Stop cuts off the
// stream and the voice; the Leader still finishes and saves, and the poll
// picks the reply up.
async function leaderSend(text, user) {
  if (leaderBusy || !projectId) return;
  ensureAudio();
  stopReply();
  const id = projectId, tid = turnId, gen = turnAudio;
  const ctl = new AbortController();
  inflight = ctl;
  leaderBusy = true;
  updateSend();
  pj.empty.hidden = true;
  const bot = addMessage("bot", "");
  const thinking = $("tpl-thinking").content.firstElementChild.cloneNode(true);
  bot.body.insertBefore(thinking, bot.textEl);
  scrollDown(true);
  setStatus("thinking", "Leader is working");
  let acts = null, said = "", saved = null;
  const sentAt = performance.now();
  let firstAudioAt = 0;
  const q = voiceQuery();
  q.set("stream", "1");
  q.set("speak", agentMuted ? "0" : "1");
  try {
    const res = await api(`/api/projects/${id}/leader?` + q, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ text }),
      signal: ctl.signal,
    });
    if (!res.ok) {
      const msg = (await res.text()).trim();
      bot.msg.remove();
      leaderError(res.status === 429 ? "Daily limit reached. Come back tomorrow." : "The Leader couldn't answer: " + (msg || res.status));
      return;
    }
    await readEvents(res, (ev) => {
      if (tid !== turnId || projectId !== id) return false;
      switch (ev.type) {
        case "delta":
          thinking.remove();
          said += ev.text;
          appendFade(bot.textEl, ev.text);
          if (!speaking()) setStatus("thinking", "Writing");
          scrollDown();
          break;
        case "action":
          thinking.remove();
          if (!acts) { acts = make("div", "lacts"); bot.body.append(acts); }
          acts.append(make("span", "chip", ev.text));
          scrollDown();
          break;
        case "audio":
          if (!firstAudioAt) firstAudioAt = performance.now();
          if (gen === turnAudio) play(ev.audio);
          break;
        case "error":
          leaderError(ev.text);
          break;
        case "project":
          saved = ev.project;
          break;
        case "done": {
          const t = ev.timings || {};
          const sec = (ms) => (ms / 1000).toFixed(2) + " s";
          const parts = [];
          if (t.llm_first_text != null) parts.push("first text " + sec(t.llm_first_text));
          if (firstAudioAt) parts.push("first audio " + sec(firstAudioAt - sentAt));
          if (parts.length) addMeta(bot, null, parts.join(" · "), "timings");
          break;
        }
      }
    });
  } catch (e) {
    if (e.name !== "AbortError") {
      bot.msg.remove();
      if (projectId === id) leaderError("Connection lost: " + e.message);
    }
  } finally {
    thinking.remove();
    leaderBusy = false;
    markActive(); // its tools may have started a worker or readied a ticket
    if (inflight === ctl) inflight = null;
    updateSend();
  }
  if (projectId !== id) return;
  if (saved) {
    project = saved;
    // The streamed bubble becomes the saved post, with links and the
    // read-aloud button, without redrawing the log under the voice.
    bot.textEl.replaceWith(richText(said.trim()));
    addActions(bot);
    shownPosts = leaderPosts().length;
    render();
  } else if (tid !== turnId) {
    if (!said && !acts) bot.msg.remove();
    else addMeta(bot, null, "Stopped");
  }
  loadProjects();
  if (tid === turnId && !speaking()) idleStatus();
}

// ---- actions ----

pj.nav.addEventListener("click", (e) => {
  const a = e.target.closest("a[data-view]");
  if (!a) return;
  e.preventDefault();
  openProject(projectId, a.dataset.view);
});

pj.add.addEventListener("click", newProject);

pj.create.addEventListener("submit", async (e) => {
  e.preventDefault();
  try {
    const p = await post("/api/projects", { name: pj.name.value, brief: pj.brief.value });
    pj.name.value = pj.brief.value = "";
    await loadProjects();
    openProject(p.id, "chat");
  } catch (err) { pjError(err.message); }
});

pj.del.addEventListener("click", async () => {
  if (!project || !confirm(`Delete ${project.name}? Its tickets, decisions, Leader chat and workers (their Sprites) go; code already pushed stays in the repository.`)) return;
  try { await pjCall("/api/projects/" + project.id, { method: "DELETE" }); } catch (err) { pjError(err.message); return; }
  await loadProjects();
  newConversation(true);
});

// The description, edited in a sheet. Saving tells the Leader (an Update
// in its chat) and the project's workers (a line on their pages).
const brief = { sheet: $("brief-sheet"), form: $("brief-form"), name: $("brief-name"), text: $("brief-text"), error: $("brief-error") };
pj.edit.addEventListener("click", () => {
  if (!project) return;
  brief.name.value = project.name;
  brief.text.value = project.brief || "";
  brief.error.hidden = true;
  brief.sheet.showModal();
  brief.name.focus();
});
for (const b of [$("brief-close"), $("brief-cancel")]) b.addEventListener("click", () => brief.sheet.close());
brief.form.addEventListener("submit", async (e) => {
  e.preventDefault();
  const id = project?.id;
  if (!id) return;
  try {
    const p = await post("/api/projects/" + encodeURIComponent(id), { name: brief.name.value, brief: brief.text.value });
    if (projectId === id) { project = p; render(); }
    loadProjects();
    brief.sheet.close();
  } catch (err) {
    brief.error.textContent = "Couldn't save: " + err.message;
    brief.error.hidden = false;
  }
});

async function refresh() {
  if (!projectId || leaderBusy) return;
  const id = projectId;
  try {
    const p = await pjCall("/api/projects/" + id);
    if (projectId !== id || leaderBusy) return;
    project = p;
    pjError("");
  } catch (e) { if (projectId === id) pjError(e.message); return; }
  render();
}

// poll refreshes an open board every 3 s while there is work to watch
// (busyNow, or a ticket in progress), and stops when there is none:
// markActive starts it again.
function poll() {
  clearTimeout(pollTimer);
  if (!projectId) return;
  pollTimer = setTimeout(async () => {
    if (document.visibilityState === "visible") {
      await Promise.all([refresh(), loadProjects(), loadWorkers()]);
    }
    if (busyNow() || project?.tickets?.some((t) => t.status === "in_progress")) poll();
  }, 3000);
}
onWake(() => { if (projectId) poll(); });

// The sidebar badge counts decisions waiting on the user. Decisions come
// from workers, so it is checked while one is busy (with the worker dots,
// in workers.js) and whenever the tab is shown.
loadProjects();
onWake(() => { if (!projectId && document.visibilityState === "visible") loadProjects(); });
