// Projects (ADR 0010): a board of tickets per project, a Leader to talk the
// work through with, decisions that wait on the user, and up to two workers
// (each its own Sprite) that take ready tickets and push code. The page
// polls the open project every 3 s while the panel is open; everything it
// shows comes from GET /api/projects/{id}.
"use strict";

const pj = {
  dlg: $("projects"), open: $("open-projects"), badge: $("projects-count"),
  pick: $("project-pick"), body: $("project-body"), create: $("project-create"),
  name: $("project-name"), brief: $("project-brief"), error: $("project-error"),
  workers: $("project-workers"), tabs: $("project-tabs"), board: $("project-board"),
  decisions: $("project-decisions"), leader: $("project-leader"), leaderLog: $("leader-log"),
  leaderForm: $("leader-form"), leaderInput: $("leader-input"), del: $("project-delete"),
};
const COLUMNS = [["backlog", "Backlog"], ["ready", "Ready"], ["in_progress", "In progress"],
  ["blocked", "Blocked"], ["review", "Review"], ["done", "Done"]];
let projectId = localStorage.getItem("project") || "";
let projectList = [];
let project = null;
let pollTimer = 0;
let openTicket = "";
let leaderBusy = false;
let tab = "board";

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

async function loadProjects() {
  try { projectList = await pjCall("/api/projects"); } catch (_) { return; }
  const waiting = projectList.reduce((n, p) => n + (p.waiting || 0), 0);
  pj.badge.textContent = waiting ? String(waiting) : "";
  pj.badge.classList.toggle("alert", waiting > 0);
  pj.badge.title = waiting ? `${waiting} decision${waiting > 1 ? "s" : ""} waiting on you` : "";
  pj.pick.replaceChildren();
  for (const p of projectList) {
    const o = make("option", "", p.name + (p.waiting ? ` (${p.waiting} waiting)` : ""));
    o.value = p.id;
    pj.pick.append(o);
  }
  const n = make("option", "", "New project…");
  n.value = "";
  pj.pick.append(n);
  if (!projectList.some((p) => p.id === projectId)) projectId = projectList[0]?.id || "";
  pj.pick.value = projectId;
}

async function loadProject() {
  if (!projectId) { project = null; render(); return; }
  try { project = await pjCall("/api/projects/" + projectId); pjError(""); }
  catch (e) { pjError(e.message); project = null; }
  render();
}

function render() {
  pj.create.hidden = !!project;
  pj.body.hidden = !project;
  pj.del.hidden = !project;
  if (!project) { pj.name.focus(); return; }
  renderWorkers();
  renderBoard();
  renderDecisions();
  renderLeader();
  const waiting = project.decisions.filter((d) => d.status === "open").length;
  pj.tabs.querySelector('[data-tab="decisions"] .count').textContent = waiting ? String(waiting) : "";
  for (const b of pj.tabs.querySelectorAll("button")) b.setAttribute("aria-selected", String(b.dataset.tab === tab));
  pj.board.hidden = tab !== "board";
  pj.decisions.hidden = tab !== "decisions";
  pj.leader.hidden = tab !== "leader";
}

function renderWorkers() {
  pj.workers.replaceChildren();
  if (!project.workers_on) {
    pj.workers.append(make("p", "hint", "Workers are not set up on this server, so tickets wait on the board."));
    return;
  }
  const bySlot = Object.fromEntries(project.workers.map((w) => [w.slot, w]));
  for (const slot of [1, 2]) {
    const w = bySlot[slot];
    const card = make("div", "worker");
    const head = make("div", "worker-head");
    head.append(make("strong", "", "Worker " + slot));
    card.append(head);
    if (!w) {
      const add = make("button", "btn", "Add");
      add.title = "Start a Sprite for this worker (takes about a minute)";
      add.addEventListener("click", async () => {
        add.disabled = true;
        try { await post("/api/workers", {}); } catch (e) { pjError(e.message); }
        loadProject();
      });
      card.append(make("span", "worker-state", "not added"), add);
      pj.workers.append(card);
      continue;
    }
    let state = w.state;
    if (w.state === "ready") {
      if (w.mode === "off") state = "off";
      else if (w.project !== project.id) state = w.mode + ", on another project";
      else state = w.ticket ? `${w.mode}: working on ${w.ticket}` : `${w.mode}: waiting for a ready ticket`;
    }
    const st = make("span", "worker-state " + (w.ticket && w.project === project.id ? "busy" : w.state), state);
    if (w.error) st.title = w.error;
    head.append(st);
    const row = make("div", "worker-row");
    const sel = make("select");
    sel.setAttribute("aria-label", `Worker ${slot} mode`);
    for (const [v, t] of [["off", "Off"], ["single", "One ticket, then off"], ["continuous", "Keep taking tickets"]]) {
      const o = make("option", "", t);
      o.value = v;
      sel.append(o);
    }
    sel.value = w.project === project.id || w.mode === "off" ? w.mode : "off";
    sel.disabled = w.state !== "ready";
    sel.addEventListener("change", async () => {
      try { await post("/api/workers/" + encodeURIComponent(w.name), { mode: sel.value, project: project.id }); }
      catch (e) { pjError(e.message); }
      loadProject();
    });
    const rm = make("button", "icon-btn");
    rm.title = "Remove this worker (deletes its Sprite)";
    rm.setAttribute("aria-label", rm.title);
    rm.append(icon("trash"));
    rm.addEventListener("click", async () => {
      if (!confirm(`Remove worker ${slot}? Its Sprite is deleted; a ticket it is on goes back to ready.`)) return;
      try { await pjCall("/api/workers/" + encodeURIComponent(w.name), { method: "DELETE" }); }
      catch (e) { pjError(e.message); }
      loadProject();
    });
    row.append(sel, rm);
    card.append(row);
    pj.workers.append(card);
  }
}

function renderBoard() {
  pj.board.replaceChildren();
  if (!project.tickets.length) {
    pj.board.append(make("p", "hint", "No tickets yet. Tell the Leader what to build and it plans the tickets."));
    return;
  }
  for (const [status, label] of COLUMNS) {
    const ts = project.tickets.filter((t) => t.status === status);
    const col = make("section", "column");
    const h = make("h3", "", label);
    h.append(make("span", "count", String(ts.length)));
    col.append(h);
    for (const t of ts) col.append(ticketCard(t));
    pj.board.append(col);
  }
}

function ticketCard(t) {
  const card = make("article", "ticket" + (openTicket === t.id ? " open" : ""));
  const top = make("button", "ticket-top");
  top.append(make("span", "tid", t.id), make("span", "ttitle", t.title));
  if (t.assignee) top.append(make("span", "who", "W" + t.assignee.split("-").pop()));
  top.addEventListener("click", () => { openTicket = openTicket === t.id ? "" : t.id; renderBoard(); });
  card.append(top);
  if (openTicket !== t.id) return card;
  const more = make("div", "ticket-more");
  if (t.body) more.append(make("p", "tbody", t.body));
  if (t.notes) more.append(labelled("Review notes", t.notes));
  if (t.summary) more.append(labelled("Summary", t.summary));
  if (t.commit) {
    const p = make("p", "tline");
    p.append(make("strong", "", "Commit "));
    if (project.repo) {
      const a = make("a", "", t.commit.slice(0, 7));
      a.href = project.repo + "/commit/" + t.commit;
      a.target = "_blank";
      a.rel = "noopener";
      p.append(a);
    } else p.append(document.createTextNode(t.commit.slice(0, 7)));
    more.append(p);
  }
  if (t.log?.length) {
    const ul = make("ul", "tlog");
    for (const l of t.log.slice(-30)) {
      const li = make("li", l.kind);
      li.append(make("time", "", new Date(l.at).toLocaleTimeString([], { hour: "numeric", minute: "2-digit" })),
        document.createTextNode(" " + l.text));
      ul.append(li);
    }
    more.append(ul);
  }
  if (t.status !== "in_progress" && t.status !== "review") {
    const mv = make("select");
    mv.setAttribute("aria-label", "Move " + t.id);
    const first = make("option", "", "Move to…");
    first.value = "";
    mv.append(first);
    for (const [s, label] of COLUMNS) {
      if (s === t.status || s === "in_progress" || s === "review") continue;
      const o = make("option", "", label);
      o.value = s;
      mv.append(o);
    }
    mv.addEventListener("change", async () => {
      if (!mv.value) return;
      try { project = await post(`/api/projects/${project.id}/tickets/${t.id}`, { status: mv.value }); render(); }
      catch (e) { pjError(e.message); }
    });
    more.append(mv);
  }
  card.append(more);
  return card;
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
  if (!project.decisions.length) {
    pj.decisions.append(make("p", "hint", "No decisions yet. When a worker or the Leader needs you, the question shows here."));
    return;
  }
  const order = { open: 0, review: 1, resolved: 2 };
  const ds = [...project.decisions].sort((a, b) => order[a.status] - order[b.status] || b.id.localeCompare(a.id, undefined, { numeric: true }));
  for (const d of ds) {
    const card = make("article", "decision " + d.status);
    const h = make("header");
    h.append(make("strong", "", d.id + (d.ticket ? " · " + d.ticket : "")),
      make("span", "dstate", { open: "waiting on you", review: "with the Leader", resolved: "resolved" }[d.status]));
    card.append(h);
    for (const x of d.thread) {
      const p = make("p", "dpost " + x.from);
      p.append(make("span", "from", x.from), document.createTextNode(" " + x.text));
      card.append(p);
    }
    if (d.status === "open") {
      const f = make("form", "dreply");
      const ta = make("textarea");
      ta.rows = 2;
      ta.placeholder = "Your answer";
      ta.dataset.id = d.id;
      ta.value = drafts[d.id] || "";
      const b = make("button", "btn primary", "Answer");
      f.append(ta, b);
      f.addEventListener("submit", async (e) => {
        e.preventDefault();
        if (!ta.value.trim()) return;
        b.disabled = true;
        try { project = await post(`/api/projects/${project.id}/decisions/${d.id}`, { text: ta.value }); ta.value = ""; render(); loadProjects(); }
        catch (err) { pjError(err.message); b.disabled = false; }
      });
      card.append(f);
      if (focused === d.id) setTimeout(() => ta.focus(), 0);
    }
    pj.decisions.append(card);
  }
}

// richText shows `code` spans and links in Leader and worker text, built
// as nodes (never innerHTML: the text comes from the model). A GitHub
// commit link reads as "commit abc1234" instead of a 40-character hash.
function richText(text) {
  const p = make("p");
  for (const part of String(text).split(/(`[^`\n]+`|https?:\/\/[^\s<>"')]+)/)) {
    if (!part) continue;
    if (part.length > 2 && part.startsWith("`") && part.endsWith("`")) {
      p.append(make("code", "", part.slice(1, -1)));
    } else if (/^https?:\/\//.test(part)) {
      const url = part.replace(/[.,;:]+$/, "");
      const a = make("a", "", url);
      a.href = url; a.target = "_blank"; a.rel = "noopener";
      const c = url.match(/\/commit\/([0-9a-f]{7})[0-9a-f]*$/);
      if (c) a.textContent = "commit " + c[1];
      p.append(a, part.slice(url.length));
    } else {
      p.append(part);
    }
  }
  return p;
}

function renderLeader() {
  const atBottom = pj.leaderLog.scrollHeight - pj.leaderLog.scrollTop - pj.leaderLog.clientHeight < 40;
  pj.leaderLog.replaceChildren();
  if (!project.leader?.length) {
    pj.leaderLog.append(make("p", "hint", "Tell the Leader what you want built. It writes the tickets, hands them to workers, asks you when it needs a decision, and reviews the finished work."));
  }
  for (const x of project.leader || []) {
    const m = make("div", "lmsg " + x.from);
    if (x.from === "event") m.append(make("span", "from", "Update"));
    if (x.from === "leader") m.append(make("span", "from", "Leader"));
    m.append(richText(x.text));
    if (x.actions?.length) {
      const row = make("div", "lacts");
      for (const a of x.actions) row.append(make("span", "chip", a));
      m.append(row);
    }
    pj.leaderLog.append(m);
  }
  if (leaderBusy) pj.leaderLog.append(document.getElementById("tpl-thinking").content.cloneNode(true));
  if (atBottom || leaderBusy) pj.leaderLog.scrollTop = pj.leaderLog.scrollHeight;
}

pj.leaderForm.addEventListener("submit", async (e) => {
  e.preventDefault();
  const text = pj.leaderInput.value.trim();
  if (!text || leaderBusy) return;
  leaderBusy = true;
  pj.leaderInput.value = "";
  growLeaderInput();
  project.leader = [...(project.leader || []), { from: "user", text }];
  renderLeader();
  try { project = await post(`/api/projects/${project.id}/leader`, { text }); }
  catch (err) { pjError(err.message); }
  leaderBusy = false;
  render();
  loadProjects();
});
// The input grows with what is typed, up to the CSS max-height.
function growLeaderInput() {
  pj.leaderInput.style.height = "auto";
  pj.leaderInput.style.height = pj.leaderInput.scrollHeight + "px";
}
pj.leaderInput.addEventListener("input", growLeaderInput);

pj.leaderInput.addEventListener("keydown", (e) => {
  if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); pj.leaderForm.requestSubmit(); }
});

pj.tabs.addEventListener("click", (e) => {
  const b = e.target.closest("button[data-tab]");
  if (!b) return;
  tab = b.dataset.tab;
  render();
  if (tab === "leader") pj.leaderInput.focus();
});

pj.pick.addEventListener("change", () => {
  projectId = pj.pick.value;
  localStorage.setItem("project", projectId);
  openTicket = "";
  loadProject();
});

pj.create.addEventListener("submit", async (e) => {
  e.preventDefault();
  try {
    const p = await post("/api/projects", { name: pj.name.value, brief: pj.brief.value });
    projectId = p.id;
    localStorage.setItem("project", projectId);
    pj.name.value = pj.brief.value = "";
    tab = "leader";
    await loadProjects();
    project = p;
    render();
    pj.leaderInput.focus();
  } catch (err) { pjError(err.message); }
});

pj.del.addEventListener("click", async () => {
  if (!project || !confirm(`Delete ${project.name}? Its tickets, decisions and Leader chat go; code already pushed stays in the repository.`)) return;
  try { await pjCall("/api/projects/" + project.id, { method: "DELETE" }); } catch (err) { pjError(err.message); return; }
  projectId = "";
  await loadProjects();
  loadProject();
});

function poll() {
  clearTimeout(pollTimer);
  if (!pj.dlg.open) return;
  pollTimer = setTimeout(async () => {
    if (!leaderBusy && projectId) await loadProject();
    loadProjects();
    poll();
  }, 3000);
}

pj.open.addEventListener("click", async () => {
  closeDrawer();
  pjError("");
  await loadProjects();
  await loadProject();
  pj.dlg.showModal();
  poll();
});
$("projects-close").addEventListener("click", () => pj.dlg.close());
pj.dlg.addEventListener("close", () => clearTimeout(pollTimer));

// The sidebar badge counts decisions waiting on the user, checked each
// minute with the panel closed.
loadProjects();
setInterval(() => { if (!pj.dlg.open && document.visibilityState === "visible") loadProjects(); }, 60000);
