// Slash commands typed in the composer. A message that is exactly a
// known command ("/clear") runs it instead of being sent; anything else
// starting with "/" (a path, say) is sent as typed. Typing "/" opens a
// menu of the commands that match, the first highlighted: Enter or Tab
// fills in the rest, and Enter on a whole command runs it.

const slashCommands = [
  { name: "clear", help: "Clear the screen and start a new session", run: slashClear },
  { name: "help", help: "List the commands", run: slashHelp },
];

const slashEl = $("slash");
let slashPick = 0;

function slashMatches() {
  const m = el.input.value.match(/^\/(\w*)$/);
  return m ? slashCommands.filter((c) => c.name.startsWith(m[1].toLowerCase())) : [];
}

// showSlash redraws the menu; reset (on typing) highlights the top match.
function showSlash(reset) {
  if (reset) slashPick = 0;
  const list = slashMatches();
  slashEl.hidden = !list.length;
  slashPick = Math.min(slashPick, Math.max(0, list.length - 1));
  slashEl.replaceChildren();
  list.forEach((c, i) => {
    const row = make("button", "slash-item" + (i === slashPick ? " on" : ""));
    row.type = "button";
    row.setAttribute("role", "option");
    row.append(make("span", "slash-name", "/" + c.name), make("span", "slash-help", c.help));
    row.addEventListener("mousedown", (e) => { e.preventDefault(); slashPick = i; slashFill(); });
    slashEl.append(row);
  });
}

// slashFill completes the highlighted command in the box, without
// running it: Enter again runs it.
function slashFill() {
  const c = slashMatches()[slashPick];
  if (!c) return;
  el.input.value = "/" + c.name;
  slashEl.hidden = true;
  el.input.focus();
  updateSend();
}

// slashKey handles the menu's keys; true when it used the key.
function slashKey(e) {
  if (slashEl.hidden) return false;
  const n = slashMatches().length;
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    slashPick = (slashPick + (e.key === "ArrowDown" ? 1 : n - 1)) % n;
    showSlash();
  } else if ((e.key === "Enter" && !e.shiftKey) || e.key === "Tab") {
    // Enter on a command already typed in full runs it, like any message.
    const c = slashMatches()[slashPick];
    if (e.key === "Enter" && c && el.input.value.toLowerCase() === "/" + c.name) return false;
    slashFill();
  } else if (e.key === "Escape") {
    slashEl.hidden = true;
  } else return false;
  e.preventDefault();
  return true;
}
el.input.addEventListener("blur", () => { slashEl.hidden = true; });

// runSlash runs a typed command; false when the text is not one.
function runSlash(text) {
  const m = text.match(/^\/(\w+)$/);
  const c = m && slashCommands.find((x) => x.name === m[1].toLowerCase());
  if (!c) return false;
  slashEl.hidden = true;
  c.run();
  return true;
}

// /help lists the commands in the log; nothing is sent.
function slashHelp() {
  if (projectId) pj.empty.hidden = true; else if (view !== "worker") showEmpty(false);
  const m = addMessage("event", "");
  m.textEl.replaceChildren(make("div", "", "Commands. Type / to pick one; Enter or Tab fills it in, Enter again runs it."));
  for (const c of slashCommands) {
    const row = make("div", "slash-row");
    row.append(make("code", "", "/" + c.name), make("span", "", " " + c.help));
    m.textEl.append(row);
  }
  scrollDown(true);
}

// /clear: an empty screen and a fresh context. A plain conversation
// becomes a new one; a project's Leader and a worker start a new session
// (the server keeps the old one behind a marker, for a later history view).
async function slashClear() {
  if (view === "worker") return clearWorker();
  if (projectId) return clearLeader();
  newConversation();
}

async function clearLeader() {
  const id = projectId;
  if (leaderBusy) { addError("The Leader is answering. Clear when it is done."); return; }
  stopReply();
  try {
    const p = await post(`/api/projects/${encodeURIComponent(id)}/leader/clear`, {});
    if (projectId !== id) return;
    project = p;
  } catch (e) {
    addError("Couldn't clear: " + e.message);
    return;
  }
  if (view !== "chat") await openProject(id, "chat");
  shownPosts = -1;
  render();
  renderChat(true);
}

async function clearWorker() {
  const name = workerName;
  if (wkSent) { addError("The worker is answering. Clear when it is done."); return; }
  stopReply();
  try {
    await post(`/api/workers/${encodeURIComponent(name)}/clear`, {});
  } catch (e) {
    if (workerName === name) addError("Couldn't clear: " + e.message);
    return;
  }
  if (workerName !== name) return;
  workerShown = "";
  el.log.textContent = "";
  await refreshWorker();
}
