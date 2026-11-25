// Workers (ADR 0010): each one is its own Sprite running the coding loop.
// They are listed in the sidebar and each has a page at #/w/<name>: its
// conversation (the tickets sent to it, what it said and ran, its
// questions, your answers, the summary and commit) in the main log, and a
// bar above it to give it a project, turn it on or off, or remove it.
//
// A worker page is a mode of the main view like a project: projects.js's
// `view` is "worker" and `projectId` is empty. The open page is polled
// every 3 s and the sidebar every 10 s; GET /api/workers/{name} and
// GET /api/workers are all it reads.
"use strict";

const wk = {
  head: $("workers-head"), list: $("workers-list"), add: $("new-worker"),
  bar: $("worker-bar"), state: $("worker-state"), project: $("worker-project"), mode: $("worker-mode"),
  remove: $("worker-remove"), error: $("worker-error"),
};
let workerName = "";     // the open worker; "" when none
let workerList = [];
let workersOn = true;    // false when the server has no Sprites token
let workerShown = "";    // what the log shows, so a poll redraws only on change
let workerTimer = 0;
let wkChosen = "";       // a project picked while the worker is off, kept until a mode is set

// wState is a worker's state in words, without a project to compare to.
function wState(w) {
  if (w.state !== "ready") return w.state;
  if (w.mode === "off") return "off";
  return w.ticket ? "working on " + w.ticket : "waiting for a ready ticket";
}

function wClass(w) {
  if (w.state === "error") return "error";
  if (w.state !== "ready") return "setting";
  if (w.ticket) return "busy";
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
  wk.head.hidden = wk.list.hidden = false;
  workerList = (await res.json()).sort((a, b) => a.slot - b.slot);
  renderWorkerList();
}

function renderWorkerList() {
  wk.list.replaceChildren();
  wk.add.hidden = workerList.length >= 2;
  if (!workerList.length) {
    wk.list.append(make("div", "conv-empty", "No workers yet. Add one with +."));
    return;
  }
  for (const w of workerList) {
    const row = make("div", "conv worker-item" + (w.name === workerName ? " active" : ""));
    const a = make("a");
    a.href = "#/w/" + w.name;
    a.title = `Worker ${w.slot}: ${wState(w)}`;
    a.append(make("span", "wdot " + wClass(w)), make("span", "wname", "Worker " + w.slot), make("span", "wsub", wState(w)));
    a.addEventListener("click", (e) => { e.preventDefault(); openWorker(w.name); });
    row.append(a);
    wk.list.append(row);
  }
}

wk.add.addEventListener("click", async () => {
  wk.add.disabled = true;
  try {
    const w = await post("/api/workers", {});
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
    stopReply();
    convId = "";
    renderList();
    el.log.textContent = "";
    workerShown = "";
  }
  closeDrawer();
  workerName = name;
  view = "worker";
  history.replaceState(null, "", "#/w/" + name);
  showView();
  renderWorkerList();
  const w = workerList.find((x) => x.name === name);
  el.title.textContent = w ? "Worker " + w.slot : "Worker";
  document.title = el.title.textContent + " · Sprite Agent";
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
  wk.bar.hidden = true;
  renderWorkerList();
}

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
  wk.state.replaceChildren(make("span", "wdot " + wClass(w)), make("span", "", wState(w)));
  wk.state.title = w.error || "";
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

  // The log, redrawn only when it changed.
  const key = pg.log.length + "|" + (pg.log.at(-1)?.at || "");
  if (key === workerShown) return;
  const stick = !workerShown || nearBottom();
  el.log.textContent = "";
  if (!pg.log.length) {
    const m = addMessage("event", "");
    m.textEl.textContent = w.state === "ready"
      ? "Nothing yet. Choose a project and a mode above, and this worker takes the project's next ready ticket. Its work shows here as it happens."
      : "Starting this worker's Sprite. It takes about a minute.";
  }
  let tools = null;
  for (const l of pg.log) {
    if (l.kind !== "tool") tools = null;
    addWorkerLine(l, () => tools || (tools = addTools()));
  }
  workerShown = key;
  if (stick) scrollDown(true);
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
  return { count: 0, summary: s, list: d.lastChild };
}

function addWorkerLine(l, tools) {
  const where = [l.ticket, projectName(l.project)].filter(Boolean).join(" · ");
  switch (l.kind) {
    case "ticket": {
      const m = addMessage("user", "");
      m.body.prepend(make("span", "from", "Ticket " + where));
      m.textEl.replaceWith(make("div", "text", l.text && l.text !== l.title ? l.title + "\n\n" + l.text : l.title || l.text));
      break;
    }
    case "answer": {
      const m = addMessage("user", l.text);
      m.body.prepend(make("span", "from", "Your answer · " + l.ticket));
      break;
    }
    case "started":
      break; // the ticket above says it
    case "text": {
      const m = addMessage("bot", "");
      m.textEl.replaceWith(richText(l.text));
      break;
    }
    case "tool": {
      const t = tools();
      t.count++;
      t.summary.textContent = `Ran ${t.count} step${t.count > 1 ? "s" : ""}`;
      t.list.append(make("code", "", l.text));
      break;
    }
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
      m.body.prepend(make("span", "from", "Done · " + where));
      // A link when the server knows the repository's web address (richText
      // shortens it to "commit abc1234"), else the short hash.
      const c = !l.commit ? "" : /^https?:/.test(l.commit) ? l.commit : "commit " + l.commit.slice(0, 7);
      m.textEl.replaceWith(richText(l.text + (c ? "\n" + c : "")));
      break;
    }
    case "error":
      addMessage("error", `${l.ticket}: ${l.text}`);
      break;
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
  if (!w || !confirm(`Remove worker ${w.slot}? Its Sprite is deleted; a ticket it is on goes back to ready.`)) return;
  try { await pjCall("/api/workers/" + encodeURIComponent(w.name), { method: "DELETE" }); }
  catch (e) { wkError(e.message); return; }
  await loadWorkers();
  newConversation();
});

function pollWorker() {
  clearTimeout(workerTimer);
  if (!workerName) return;
  workerTimer = setTimeout(async () => {
    if (document.visibilityState === "visible") {
      await loadWorkers();
      await refreshWorker();
    }
    pollWorker();
  }, 3000);
}

// The sidebar's dots, checked every 10 s while no worker page is open (an
// open one is polled anyway).
loadWorkers();
setInterval(() => { if (!workerName && workersOn && document.visibilityState === "visible") loadWorkers(); }, 10000);
