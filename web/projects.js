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
let view = "";           // chat, board, decisions, new (the create form), or worker (workers.js)
let projectList = [];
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
  // Which workers are loose (under Workers) depends on the projects.
  if (typeof renderWorkerList === "function") renderWorkerList();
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
    // The chevron sits at the row's end, as Claude's sidebar does, so the
    // project's name lines up with the chats above it.
    row.append(fold);
    pj.list.append(row);
    if (!shut) for (const w of mine) pj.list.append(workerRow(w, true));
  }
}

// ---- entering and leaving ----

function openProjectFromHash() {
  const m = location.hash.match(/^#\/p\/([0-9a-f]+)(?:\/(\w+))?$/);
  if (m) openProject(m[1], VIEWS.includes(m[2]) ? m[2] : "chat");
  return !!m;
}

async function openProject(id, v) {
  if (view === "worker") leaveProject();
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
  }
  projectId = id;
  view = v;
  history.replaceState(null, "", `#/p/${id}/${v}`);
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
  history.replaceState(null, "", "#/p/new");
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
  el.scroll.hidden = page;
  pj.page.hidden = !page;
  pj.composer.hidden = view === "new";
  wk.anchor.hidden = wk.state.hidden = view !== "worker";
  if (view !== "worker") toggleWorkerMenu(false);
  pj.nav.hidden = pj.dots.hidden = pj.del.hidden = pj.edit.hidden = !inProject;
  pj.create.hidden = view !== "new";
  pj.board.hidden = view !== "board";
  pj.decisions.hidden = view !== "decisions";
  if (inProject || view === "new" || view === "worker") showEmpty(false);
  pj.empty.hidden = !(inProject && view === "chat" && project && !leaderPosts().length && !leaderBusy);
  for (const a of pj.nav.querySelectorAll("a")) {
    a.href = `#/p/${projectId}/${a.dataset.view}`;
    if (a.dataset.view === view) a.setAttribute("aria-current", "page"); else a.removeAttribute("aria-current");
  }
}

// ---- rendering the open project ----

function render() {
  if (!project) return;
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
  if (!project || !confirm(`Delete ${project.name}? Its tickets, decisions and Leader chat go; code already pushed stays in the repository.`)) return;
  try { await pjCall("/api/projects/" + project.id, { method: "DELETE" }); } catch (err) { pjError(err.message); return; }
  await loadProjects();
  newConversation();
});

// The description, edited in a sheet. Saving tells the Leader (an Update
// in its chat) and the project's workers (a line on their pages).
const brief = { sheet: $("brief-sheet"), form: $("brief-form"), text: $("brief-text"), error: $("brief-error") };
pj.edit.addEventListener("click", () => {
  if (!project) return;
  brief.text.value = project.brief || "";
  brief.error.hidden = true;
  brief.sheet.showModal();
  brief.text.focus();
});
for (const b of [$("brief-close"), $("brief-cancel")]) b.addEventListener("click", () => brief.sheet.close());
brief.form.addEventListener("submit", async (e) => {
  e.preventDefault();
  const id = project?.id;
  if (!id) return;
  try {
    const p = await post("/api/projects/" + encodeURIComponent(id), { brief: brief.text.value });
    if (projectId === id) { project = p; render(); }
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

function poll() {
  clearTimeout(pollTimer);
  if (!projectId) return;
  pollTimer = setTimeout(async () => {
    if (document.visibilityState === "visible") {
      await refresh();
      loadProjects();
    }
    poll();
  }, 3000);
}

// The sidebar badge counts decisions waiting on the user, checked each
// minute while no project is open (an open one is polled anyway).
loadProjects();
setInterval(() => { if (!projectId && document.visibilityState === "visible") loadProjects(); }, 60000);
