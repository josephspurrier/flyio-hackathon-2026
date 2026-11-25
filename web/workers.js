// Workers (ADR 0010): each one is its own Sprite running the coding loop.
// In the sidebar a worker sits under its project, or under Workers when it
// has none. Each has a page at #/w/<name> that reads like a chat: the
// tickets sent to it, what it said and ran, its questions, your answers,
// the summary and commit, and your own messages to it, typed or spoken in
// the same composer as a conversation. A gear in the header holds its
// project, its mode and Remove.
//
// A message goes to POST /api/workers/{name}/chat and is answered by the
// worker on its Sprite, in its checkout, maybe minutes later (after the
// ticket it is on). So the reply is not streamed: the page polls the
// worker (every second while a message waits, else every 3 s) and reads
// the reply aloud, unless the agent is muted, when it lands.
//
// A worker page is a mode of the main view like a project: projects.js's
// `view` is "worker" and `projectId` is empty. The sidebar is polled every
// 10 s; GET /api/workers/{name} and GET /api/workers are all it reads.
"use strict";

const wk = {
  head: $("workers-head"), list: $("workers-list"), add: $("new-worker"),
  anchor: $("worker-menu-anchor"), gear: $("worker-settings"), menu: $("worker-menu"),
  state: $("worker-state"), project: $("worker-project"), mode: $("worker-mode"),
  remove: $("worker-remove"), error: $("worker-error"), help: $("worker-help"),
};
let workerName = "";     // the open worker; "" when none
let wkSent = "";         // the chat id sent from this page and not yet read aloud
let workersOn = true;    // false when the server has no Sprites token
let workerLines = 0;     // messages in the log at the last redraw: newer ones fade in
let workerShown = "";    // what the log shows, so a poll redraws only on change
// The run in hand, for the "Working" line: when it began, the tokens it
// has spent (from the server's poll) and the line itself, which a timer
// redraws every second between polls.
const wkRun = { start: 0, tokens: 0, el: null };
let workerTimer = 0;
let wkChosen = "";       // a project picked while the worker is off, kept until a mode is set

// wState is a worker's state in words, without a project to compare to.
// wState is the short label beside a worker's dot. "off" read as if the
// worker itself were off; it only means it takes no tickets, and it still
// answers messages, so it says "chat only".
function wState(w) {
  if (w.state !== "ready") return w.state;
  if (w.chat) return "answering you";
  if (w.ticket) return "working on " + w.ticket;
  return w.mode === "off" ? "chat only" : `waiting · ${readyCount(w)} ready`;
}

// readyCount is how many of the worker's project's tickets are ready, from
// the sidebar's project list (polled with the workers): a green dot with
// nothing happening is explained by a 0 here.
function readyCount(w) {
  return projectList.find((p) => p.id === w.project)?.counts?.ready || 0;
}

// wHelp is the dot's tooltip: what the state means and what to do.
function wHelp(w) {
  if (w.error) return w.error;
  if (w.state === "error") return "Something went wrong setting it up. Remove it and add it again.";
  if (w.state !== "ready") return "Its Sprite is starting. This takes about a minute.";
  if (w.chat) return "It is working on your message.";
  if (w.ticket) return "It is working on ticket " + w.ticket + ".";
  return w.mode === "off"
    ? "It answers your messages but takes no tickets. Change Tickets in its settings to give it work from the board."
    : readyCount(w)
      ? "It takes the next ready ticket from its project in a few seconds."
      : `No ticket in ${projectName(w.project) || "its project"} is ready. Ask the project's Leader for one, or move one to Ready on the board.`;
}

// wClass colours the dot: purple and blinking while it works (a ticket or
// your message), green while it waits for tickets, hollow when chat only,
// amber while starting, red on an error.
function wClass(w) {
  if (w.state === "error") return "error";
  if (w.state !== "ready") return "setting";
  if (w.ticket || w.chat) return "busy";
  return w.mode === "off" ? "off" : "idle";
}

function projectName(id) {
  return projectList.find((p) => p.id === id)?.name || "";
}

// ---- sidebar ----

async function loadWorkers() {
  const res = await api("/api/workers").catch(() => null);
  if (!res) return;
  if (res.status === 503) { workersOn = false; wk.head.hidden = wk.list.hidden = true; return; }
  if (!res.ok) return;
  workersOn = true;
  wk.head.hidden = false;
  workerList = (await res.json()).sort((a, b) => a.slot - b.slot);
  renderWorkerList();
  renderProjectList();
}

// renderWorkerList is the Workers list: only the workers with no project
// (or one since deleted). The others are under their project.
function renderWorkerList() {
  wk.list.replaceChildren();
  wk.add.hidden = workerList.length >= 2;
  const loose = workerList.filter((w) => !projectList.some((p) => p.id === w.project));
  if (!workerList.length) wk.list.append(make("div", "conv-empty", "No workers yet. Add one with +."));
  else if (!loose.length) wk.list.append(make("div", "conv-empty", "Every worker is on a project."));
  for (const w of loose) wk.list.append(workerRow(w, false));
}

// workerRow is one worker in the sidebar; nested under a project it is
// indented and its state reads without the project's name.
function workerRow(w, nested) {
  const row = make("div", "conv worker-item" + (nested ? " sub" : "") + (w.name === workerName ? " active" : ""));
  const a = make("a");
  a.href = "#/w/" + w.name;
  a.title = `Worker ${w.slot}: ${wHelp(w)}`;
  a.append(make("span", "wdot " + wClass(w)), make("span", "wname", "Worker " + w.slot), make("span", "wsub", wState(w)));
  a.addEventListener("click", (e) => { e.preventDefault(); openWorker(w.name); });
  row.append(a);
  return row;
}

wk.add.addEventListener("click", async () => {
  wk.add.disabled = true;
  try {
    // From an open project, the worker joins it (off until started).
    const w = await post("/api/workers", projectId ? { project: projectId } : {});
    await loadWorkers();
    openWorker(w.name);
  } catch (e) { alert(e.message); }
  wk.add.disabled = false;
});

// ---- the page ----

function openWorkerFromHash() {
  const m = location.hash.match(/^#\/w\/([\w-]+)$/);
  if (m) openWorker(m[1]);
  return !!m;
}

async function openWorker(name) {
  const same = name === workerName && view === "worker";
  if (!same) {
    leaveProject();
    wkChosen = "";
    wkSent = "";
    stopReply();
    convId = "";
    renderList();
    el.log.textContent = "";
    workerShown = "";
  }
  closeDrawer();
  workerName = name;
  view = "worker";
  go("#/w/" + name);
  showView();
  renderWorkerList();
  renderProjectList();
  const w = workerList.find((x) => x.name === name);
  el.title.textContent = w ? "Worker " + w.slot : "Worker";
  document.title = el.title.textContent + " · Sprite Agent";
  renderPlaceholder();
  if (matchMedia("(min-width: 821px)").matches) el.input.focus();
  await refreshWorker();
  pollWorker();
}

// leaveWorker is called by leaveProject, so anything that opens a
// conversation or a project closes the worker page first.
function leaveWorker() {
  clearTimeout(workerTimer);
  workerName = "";
  workerShown = "";
  wkChosen = "";
  wkSent = "";
  toggleWorkerMenu(false);
  wk.anchor.hidden = wk.state.hidden = true;
  renderWorkerList();
  renderProjectList();
}

function toggleWorkerMenu(open) {
  const on = open ?? wk.menu.hidden;
  wk.menu.hidden = !on;
  wk.gear.setAttribute("aria-expanded", String(on));
}
wk.gear.addEventListener("click", (e) => { e.stopPropagation(); toggleSettings(false); toggleWorkerMenu(); });
wk.menu.addEventListener("click", (e) => e.stopPropagation());
document.addEventListener("click", () => toggleWorkerMenu(false));
document.addEventListener("keydown", (e) => { if (e.key === "Escape") toggleWorkerMenu(false); });

async function refreshWorker() {
  const name = workerName;
  if (!name) return;
  let pg;
  try { pg = await pjCall("/api/workers/" + encodeURIComponent(name)); }
  catch (e) {
    if (workerName !== name) return;
    wkError(/no such worker/.test(e.message) ? "That worker is gone." : "Couldn't load the worker: " + e.message);
    return;
  }
  if (workerName !== name) return;
  wkError("");
  renderWorker(pg);
}

function wkError(text) {
  wk.error.hidden = !text;
  wk.error.textContent = text || "";
}

function renderWorker(pg) {
  const w = pg.worker;
  el.title.textContent = "Worker " + w.slot;
  document.title = el.title.textContent + " · Sprite Agent";
  renderPlaceholder();
  wk.state.replaceChildren(make("span", "wdot " + wClass(w)), make("span", "", wState(w)));
  wk.state.title = wHelp(w);
  // The same words in the gear menu, under Tickets, so the dot's meaning
  // does not depend on hovering (there is no hover on a phone).
  wk.help.replaceChildren(make("span", "wdot " + wClass(w)), make("span", "", wHelp(w)));
  if (w.error) wk.state.append(make("span", "werr", w.error));

  // The project choice and the mode. A worker works one project at a time.
  wk.project.replaceChildren();
  const none = make("option", "", "Choose a project");
  none.value = "";
  wk.project.append(none);
  for (const p of projectList) {
    const o = make("option", "", p.name);
    o.value = p.id;
    wk.project.append(o);
  }
  const pick = w.mode === "off" && wkChosen ? wkChosen : w.project;
  if (document.activeElement !== wk.project) wk.project.value = projectList.some((p) => p.id === pick) ? pick : "";
  if (document.activeElement !== wk.mode) wk.mode.value = w.mode;
  wk.project.disabled = wk.mode.disabled = w.state !== "ready";
  wk.mode.disabled ||= !wk.project.value;

  wkRun.tokens = w.tokens || 0;
  tickWork();
  // The log, redrawn only when it changed.
  const key = [pg.log.length, pg.log.at(-1)?.at || "", w.chat || "", w.ticket || "", w.state].join("|");
  if (key === workerShown) return;
  const stick = !workerShown || nearBottom();
  el.log.textContent = "";
  if (!pg.log.length && !w.chat) {
    const m = addMessage("event", "");
    m.textEl.textContent = w.state === "ready"
      ? "Nothing yet. Message this worker below, by typing or by voice: it answers from its own checkout of the repository. Or give it a project and turn on tickets with the gear above, and its work shows here as it happens."
      : "Starting this worker's Sprite. It takes about a minute.";
  }
  let tools = null, last = null;
  for (const l of pg.log) {
    if (l.kind !== "tool" && l.kind !== "result") tools = null;
    const m = addWorkerLine(l, () => tools || (tools = addTools()));
    if (m && l.kind === "text") last = m;
    if (l.kind === "replied" && last) { addActions(last); last = null; }
    if (l.kind !== "text" && l.kind !== "tool" && l.kind !== "result" && l.kind !== "replied") last = null;
  }
  // A worker's lines arrive whole (by poll), so the new ones fade in as a
  // block, the way streamed text does elsewhere. Not on the first draw.
  // The log is rebuilt on every change, so the lines already on screen are
  // marked still: without it each one replays its entrance and the whole
  // page flashes.
  const n = el.log.childElementCount;
  if (workerShown) [...el.log.children].forEach((m, i) => m.classList.add(i < workerLines ? "still" : "fade-in"));
  workerLines = n;
  // A message waiting behind a ticket.
  if (w.chat && w.ticket) {
    const m = addMessage("bot", "");
    m.body.insertBefore($("tpl-thinking").content.firstElementChild.cloneNode(true), m.textEl);
    m.msg.classList.add("wpending");
    m.textEl.textContent = `Queued: it will answer after ${w.ticket}.`;
  }
  // The run in hand, the way Claude Code shows it: a step still running
  // says so, and a line under the work counts the time and the tokens.
  const run = workerRun(pg);
  wkRun.el = null;
  if (run) {
    if (tools?.last && tools.last.dataset.out == null) tools.last.append(make("span", "wstep-running", "Running…"));
    const m = make("div", "msg wworking");
    m.setAttribute("role", "status");
    // Any Stop pressed since the run began (steps may still come in after it).
    const stopping = pg.log.some((l) => l.kind === "stopping" && Date.parse(l.at) >= run - 1000);
    const stop = make("button", "wworking-stop", stopping ? "Stopping…" : "Stop");
    stop.type = "button";
    stop.title = "Stop this run: what it is running ends now";
    stop.disabled = stopping;
    stop.addEventListener("click", () => stopWorker(stop));
    m.append(make("span", "wworking-spin", "✻"), make("span", "wworking-label", stopping ? "Stopping…" : "Working…"), make("span", "wworking-meta", ""), stop);
    el.log.append(m);
    wkRun.start = run;
    wkRun.el = m;
  }
  workerShown = key;
  if (stick) scrollDown(true);
  speakReply(pg);
}

// workerRun is when the run in hand began (ms), or 0 when the worker is
// not working: a ticket it holds whose last line is not its end, or a
// message it is answering (not one queued behind a ticket).
function workerRun(pg) {
  const w = pg.worker;
  const ends = ["question", "done", "error", "replied", "stopped"];
  let lines = [];
  if (w.ticket) lines = pg.log.filter((l) => l.ticket === w.ticket);
  else if (w.chat) lines = pg.log.filter((l) => l.chat === w.chat);
  else return 0;
  if (!lines.length || ends.includes(lines.at(-1).kind)) return w.chat && !w.ticket ? Date.now() : 0;
  const from = lines.findLast((l) => l.kind === "ticket" || l.kind === "answer" || l.kind === "say") || lines[0];
  return Date.parse(from.at) || Date.now();
}

// stopWorker stops the run in hand. A ticket stops blocked and the worker
// off; a hung worker is restarted by the server after a short wait.
async function stopWorker(btn) {
  btn.disabled = true;
  btn.textContent = "Stopping…";
  try {
    await post(`/api/workers/${encodeURIComponent(workerName)}/stop`, {});
    refreshWorker();
  } catch (e) {
    btn.disabled = false;
    btn.textContent = "Stop";
    addMessage("error", "Couldn't stop it: " + e.message);
  }
}

// spent is "1m 12s" and the like.
function spent(ms) {
  const s = Math.max(0, Math.round(ms / 1000));
  return s < 60 ? `${s}s` : s < 3600 ? `${Math.floor(s / 60)}m ${s % 60}s` : `${Math.floor(s / 3600)}h ${Math.floor(s / 60) % 60}m`;
}

function tokenCount(n) {
  return n < 1000 ? `${n}` : `${(n / 1000).toFixed(n < 10000 ? 1 : 0)}k`;
}

function tickWork() {
  const m = wkRun.el;
  if (!m?.isConnected) return;
  const parts = [spent(Date.now() - wkRun.start)];
  if (wkRun.tokens) parts.push(`↓ ${tokenCount(wkRun.tokens)} tokens`);
  m.querySelector(".wworking-meta").textContent = `(${parts.join(" · ")})`;
}
setInterval(tickWork, 1000);

// speakReply reads aloud the answer to the message sent from this page,
// once, when its replied line lands.
function speakReply(pg) {
  if (!wkSent) return;
  const id = wkSent;
  const lines = pg.log.filter((l) => l.chat === id);
  const end = lines.find((l) => l.kind === "replied" || l.kind === "error");
  if (!end) return;
  wkSent = "";
  const text = lines.filter((l) => l.kind === "text").map((l) => l.text).join("\n");
  if (end.kind === "replied" && text && !agentMuted) readAloud(text);
  else idleStatus();
}

// workerSay sends a typed message (from the composer).
async function workerSay(text, user) {
  const name = workerName;
  if (!name) return;
  user ||= addMessage("user", text);
  scrollDown(true);
  try {
    const r = await post(`/api/workers/${encodeURIComponent(name)}/chat`, { text });
    if (workerName !== name) return;
    wkSent = r.chat;
  } catch (e) {
    if (workerName !== name) return;
    user.msg.remove();
    addError(/limit/.test(e.message) ? "Daily limit reached. Come back tomorrow." : "Couldn't send that: " + e.message);
    return;
  }
  // No chat id: it went to the ticket stopped on this worker, which carries
  // on where it was (its Working line shows that), so nothing is read aloud.
  if (wkSent) setStatus("thinking", "Worker is working");
  else idleStatus();
  // The message just typed is on screen already: count it as shown so the
  // redraw keeps it still. The redraw comes anyway (the chat changes the
  // log's key), so workerShown is left alone: clearing it made the redraw
  // a first draw, which animates every line.
  workerLines = el.log.childElementCount;
  await loadWorkers();
  await refreshWorker();
  pollWorker();
}

// workerVoice is a spoken one: transcribed alone, then sent as text.
async function workerVoice(wav) {
  const name = workerName;
  if (wkSent) return; // one message at a time, as with the Leader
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
    addError("Couldn't transcribe that: " + e.message);
    idleStatus();
    return;
  }
  if (!text || workerName !== name) { user.msg.remove(); idleStatus(); return; }
  user.textEl.textContent = text;
  workerSay(text, user);
}

// addTools starts a block of the commands and file edits in a row, shown
// folded under how many there were.
function addTools() {
  const m = addMessage("bot", "");
  m.msg.classList.add("wtools");
  const d = make("details");
  const s = make("summary");
  d.append(s, make("div", "wtool-list"));
  m.textEl.replaceWith(d);
  d.open = true;
  return { count: 0, summary: s, list: d.lastChild, last: null };
}

// A step is a wrench and its command on one line, then the first lines of
// what it printed (the way Claude Code shows a tool): grey while it runs,
// green when it worked, red when it failed. Clicking it shows the whole
// command and output in a dialog.
const STEP_LINES = 5;

// stepTool names the tool a step used, from the line the worker logged
// for it ("$ go build", "read_file main.go"), as Claude Code names its own.
const STEP_TOOLS = [["$ ", "Bash"], ["read_file ", "Read"], ["write_file ", "Write"], ["edit_file ", "Edit"],
  ["grep ", "Grep"], ["glob ", "Glob"], ["git push: ", "Git push"]];
function stepTool(text) {
  for (const [p, name] of STEP_TOOLS) if (text.startsWith(p)) return [name, text.slice(p.length)];
  return ["Tool", text];
}

function addStep(t, text) {
  const b = make("button", "wstep");
  b.type = "button";
  b.title = "Show the whole step";
  const head = make("span", "wstep-head");
  const [tool, rest] = stepTool(text);
  head.append(icon("wrench"), make("span", "wstep-tool", tool), make("code", "", rest));
  b.append(head);
  b.addEventListener("click", () => showStep(b));
  b.dataset.cmd = text;
  t.list.append(b);
  t.last = b;
}

function stepResult(b, l) {
  if (!b || b.dataset.out != null) return;
  b.dataset.out = l.text || "";
  b.classList.add(l.failed ? "fail" : "ok");
  const lines = (l.text || "").split("\n");
  if (!l.text) return;
  const out = make("pre", "wstep-out", lines.slice(0, STEP_LINES).join("\n"));
  b.append(out);
  if (lines.length > STEP_LINES) b.append(make("span", "wstep-more", `+${lines.length - STEP_LINES} lines`));
}

function showStep(b) {
  $("step-title").textContent = b.classList.contains("fail") ? "Step failed" : "Step";
  $("step-cmd").textContent = b.dataset.cmd;
  $("step-out").textContent = b.dataset.out ?? "Still running.";
  $("step-out").hidden = b.dataset.out === "";
  $("step").showModal();
}
$("step-close").addEventListener("click", () => $("step").close());
$("step").addEventListener("click", (e) => { if (e.target === $("step")) $("step").close(); });

function addWorkerLine(l, tools) {
  const where = [l.ticket, projectName(l.project)].filter(Boolean).join(" · ");
  switch (l.kind) {
    case "ticket": {
      // The hub handing the worker a ticket from the board: an event on the
      // worker's side, not something the user typed.
      const m = addMessage("event", "");
      m.msg.classList.add("wticket");
      m.body.prepend(make("span", "from", "Assigned · " + where));
      const body = make("div", "wticket-body");
      body.append(make("strong", "", l.title || ""));
      if (l.text && l.text !== l.title) body.append(richText(l.text));
      m.textEl.replaceWith(body);
      break;
    }
    case "answer": {
      const m = addMessage("user", l.text);
      m.body.prepend(make("span", "from", "Your answer · " + l.ticket));
      break;
    }
    case "say":
      return addMessage("user", l.text);
    case "brief": {
      const m = addMessage("event", "");
      m.body.prepend(make("span", "from", "Project description changed · " + projectName(l.project)));
      m.textEl.replaceWith(richText(l.text || "(no description)"));
      break;
    }
    case "replied":
      break; // renderWorker puts the read-aloud button on the reply
    case "started":
      break; // the ticket above says it
    case "text": {
      const m = addMessage("bot", "");
      const t = richText(l.text);
      m.textEl.replaceWith(t);
      m.textEl = t;
      return m;
    }
    case "tool": {
      const t = tools();
      t.count++;
      t.summary.textContent = `Ran ${t.count} step${t.count > 1 ? "s" : ""}`;
      addStep(t, l.text);
      break;
    }
    case "result":
      stepResult(tools().last, l);
      break;
    case "question": {
      const m = addMessage("event", "");
      m.msg.classList.add("wquestion");
      m.body.prepend(make("span", "from", "Question · " + l.ticket));
      m.textEl.replaceWith(richText(l.text));
      if (l.project) {
        const a = make("a", "btn", "Answer in Decisions");
        a.href = `#/p/${l.project}/decisions`;
        a.addEventListener("click", (e) => { e.preventDefault(); openProject(l.project, "decisions"); });
        m.body.append(a);
      }
      break;
    }
    case "done": {
      const m = addMessage("event", "");
      m.msg.classList.add("wdone");
      m.body.prepend(make("span", "from", "Done · " + where + (l.tokens ? ` · ${tokenCount(l.tokens)} tokens` : "")));
      // A link when the server knows the repository's web address (richText
      // shortens it to "commit abc1234"), else the short hash.
      const c = !l.commit ? "" : /^https?:/.test(l.commit) ? l.commit : "commit " + l.commit.slice(0, 7);
      m.textEl.replaceWith(richText(l.text + (c ? "\n" + c : "")));
      break;
    }
    case "error":
      addMessage("error", l.chat ? "Couldn't answer: " + l.text : `${l.ticket}: ${l.text}`);
      break;
    case "stopping":
      break; // the Working line says it
    case "stopped": {
      const m = addMessage("event", "");
      m.msg.classList.add("wstopped");
      m.body.prepend(make("span", "from", "Stopped · " + (where || "message")));
      m.textEl.textContent = l.ticket
        ? "You stopped it. It kept its work: say what to do here (\"continue\" will do) and it carries on where it stopped, or set the ticket ready on the board."
        : "You stopped it.";
      break;
    }
  }
}

async function setWorker() {
  const name = workerName;
  try { await post("/api/workers/" + encodeURIComponent(name), { mode: wk.mode.value, project: wk.project.value }); }
  catch (e) { wkError(e.message); }
  await loadWorkers();
  if (workerName === name) refreshWorker();
}

wk.project.addEventListener("change", () => {
  wkChosen = wk.project.value;
  if (!wk.project.value) { wk.mode.value = "off"; wk.mode.disabled = true; }
  else wk.mode.disabled = false;
  // A new project with the mode left on moves the worker now.
  if (wk.mode.value !== "off" || !wk.project.value) setWorker();
});
wk.mode.addEventListener("change", setWorker);

wk.remove.addEventListener("click", async () => {
  const w = workerList.find((x) => x.name === workerName);
  if (!w || !confirm(`Remove worker ${w.slot}? Its Sprite is deleted; its tickets become unassigned, and one it is on goes back to ready.`)) return;
  try { await pjCall("/api/workers/" + encodeURIComponent(w.name), { method: "DELETE" }); }
  catch (e) { wkError(e.message); return; }
  await loadWorkers();
  newConversation(true);
});

// pollWorker refreshes the worker page while something is happening
// (busyNow, a message sent from here awaiting its reply) and stops when
// nothing is: markActive starts it again (busyNow in app.js says why).
function pollWorker() {
  clearTimeout(workerTimer);
  if (!workerName) return;
  workerTimer = setTimeout(async () => {
    if (document.visibilityState === "visible") {
      await Promise.all([loadWorkers(), loadProjects()]);
      await refreshWorker();
    }
    if (wkSent || busyNow()) pollWorker();
  }, wkSent || workerList.find((w) => w.name === workerName)?.chat ? 1000 : 3000);
}
onWake(() => { if (workerName) pollWorker(); });

// The sidebar's dots (and the decisions badge), checked every 10 s while
// a worker is busy and no worker page or board is open (those poll
// anyway); nothing is fetched while all is idle.
loadWorkers();
setInterval(() => {
  if (!workerName && !projectId && workersOn && document.visibilityState === "visible" && busyNow()) {
    loadWorkers();
    loadProjects();
  }
}, 10000);
onWake(() => { if (!workerName && workersOn && document.visibilityState === "visible") loadWorkers(); });
