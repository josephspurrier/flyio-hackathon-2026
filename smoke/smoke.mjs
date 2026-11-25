// smoke.mjs loads the page in headless Chrome against a FAKE server and
// fails on any script error or a part of the page that did not load. It
// exists because a start-up error (127d1c3: init ran before projects.js)
// left the conversation list empty and nothing else noticed: the Go tests
// never run the page.
//
// It starts its own server (bin/voice, FAKE=1, a fresh data folder, a free
// port) and its own Chrome (a fresh profile, a free DevTools port), and
// stops both by their process handles when it ends. Run it with
// `make smoke`. CHROME overrides the browser's path.
//
// It also checks web/errors.js end to end: it throws an error on purpose
// and expects the server to log it as a page error.
import { spawn } from "node:child_process";
import { mkdtempSync, readFileSync, existsSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createServer } from "node:net";

const CHROME = process.env.CHROME || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const failures = [];
const fail = (what) => { failures.push(what); console.log("  FAIL " + what); };
const pass = (what) => console.log("  ok   " + what);
const children = [];
function stopAll() { for (const c of children) { try { c.kill("SIGINT"); } catch (_) {} } }
process.on("exit", stopAll);

function freePort() {
  return new Promise((res) => { const s = createServer(); s.listen(0, "127.0.0.1", () => { const p = s.address().port; s.close(() => res(p)); }); });
}

async function until(what, fn, ms = 10000) {
  const end = Date.now() + ms;
  while (Date.now() < end) { const v = await fn(); if (v) return v; await sleep(100); }
  throw new Error("timed out waiting for " + what);
}

// ---- the server ----
const port = await freePort();
const base = `http://127.0.0.1:${port}`;
let serverLog = "";
const server = spawn("./bin/voice", [], {
  env: { ...process.env, FAKE: "1", USERS: "judge:test", ADDR: `127.0.0.1:${port}`, DATA_DIR: mkdtempSync(join(tmpdir(), "smoke-data-")), MIRROR_URL: "" },
  stdio: ["ignore", "pipe", "pipe"],
});
children.push(server);
server.stdout.on("data", (b) => serverLog += b);
server.stderr.on("data", (b) => serverLog += b);
await until("the server", () => serverLog.includes("listening on"));

const login = await fetch(base + "/login", { method: "POST", body: new URLSearchParams({ name: "judge", password: "test" }), redirect: "manual" });
const cookie = (login.headers.get("set-cookie") || "").match(/session=([^;]+)/)?.[1];
if (!cookie) throw new Error("login gave no session cookie");
const call = (path, opts = {}) => fetch(base + path, { ...opts, headers: { Cookie: "session=" + cookie, ...(opts.headers || {}) } });
const turn = await (await call("/api/turn?speak=0", { method: "POST", headers: { "Content-Type": "text/plain" }, body: "hello smoke" })).text();
const convId = turn.match(/"id":"([0-9a-f]{16})"/)?.[1];
const proj = await (await call("/api/projects", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name: "Smoke project" }) })).json();
await call(`/api/projects/${proj.id}/leader`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ text: "Plan a ticket" }) });

// A worker (in FAKE mode a goroutine, not a Sprite) takes that ticket and
// finishes it, so its page has a whole conversation to show.
const json = { "Content-Type": "application/json" };
const loose = await call("/api/workers", { method: "POST", headers: json, body: "{}" });
const wkr = await (await call("/api/workers", { method: "POST", headers: json, body: JSON.stringify({ project: proj.id }) })).json();
await until("the worker to be ready", async () => (await (await call("/api/workers")).json()).find((w) => w.name === wkr.name)?.state === "ready");
const setMode = await call("/api/workers/" + wkr.name, { method: "POST", headers: json, body: JSON.stringify({ mode: "single", project: proj.id }) });
if (!setMode.ok) throw new Error("worker mode: " + await setMode.text());
await until("the worker to finish its ticket", async () => (await (await call("/api/workers/" + wkr.name)).json()).log.some((l) => l.kind === "done"), 20000);

// ---- Chrome ----
if (!existsSync(CHROME)) throw new Error("no Chrome at " + CHROME + " (set CHROME)");
const profile = mkdtempSync(join(tmpdir(), "smoke-chrome-"));
const chrome = spawn(CHROME, ["--headless=new", "--remote-debugging-port=0", `--user-data-dir=${profile}`, "--no-first-run", "about:blank"], { stdio: "ignore" });
children.push(chrome);
const activePort = join(profile, "DevToolsActivePort");
const [devPort] = (await until("Chrome", () => existsSync(activePort) && readFileSync(activePort, "utf8").trim().split("\n").length >= 2 && readFileSync(activePort, "utf8"))).split("\n");
const { webSocketDebuggerUrl } = await until("DevTools", async () => { try { return await (await fetch(`http://127.0.0.1:${devPort}/json/version`)).json(); } catch (_) { return null; } });

const sock = new WebSocket(webSocketDebuggerUrl);
await new Promise((r, j) => { sock.onopen = r; sock.onerror = j; });
let nextId = 0;
const pending = {};
let pageErrors = [];
sock.onmessage = (m) => {
  const d = JSON.parse(m.data);
  if (d.id && pending[d.id]) { pending[d.id](d); delete pending[d.id]; return; }
  if (d.method === "Runtime.exceptionThrown") {
    const x = d.params.exceptionDetails;
    pageErrors.push((x.exception?.description || x.text).split("\n")[0]);
  }
  if (d.method === "Runtime.consoleAPICalled" && d.params.type === "error") pageErrors.push("console.error: " + d.params.args.map((a) => a.value ?? a.description).join(" "));
};
const send = (method, params = {}, sessionId) => new Promise((r) => { const id = ++nextId; pending[id] = r; sock.send(JSON.stringify({ id, method, params, sessionId })); });
const { result: { targetId } } = await send("Target.createTarget", { url: "about:blank" });
const { result: { sessionId } } = await send("Target.attachToTarget", { targetId, flatten: true });
const cdp = (m, p) => send(m, p, sessionId);
await cdp("Runtime.enable");
await cdp("Network.enable");
await cdp("Network.setCookie", { name: "session", value: cookie, domain: "127.0.0.1", path: "/" });
const evaluate = async (js) => (await cdp("Runtime.evaluate", { expression: js, awaitPromise: true, returnByValue: true })).result?.result?.value;

// state is what a check needs to know about the page, read in one go.
const STATE = `(() => { const $ = (id) => document.getElementById(id); const shown = (id) => !!$(id) && !$(id).hidden && $(id).offsetParent !== null; return {
  avatar: $("avatar")?.textContent || "", list: $("conversations")?.innerText || "", projects: $("projects-list")?.innerText || "",
  title: $("title")?.textContent || "", msgs: $("log")?.childElementCount || 0, empty: shown("empty"),
  nav: shown("project-nav"), board: shown("project-board"), decisions: shown("project-decisions"), create: shown("project-create"),
  composer: shown("composer-wrap"), columns: document.querySelectorAll("#project-board .column").length, chips: document.querySelectorAll("#log .lacts .chip").length,
  placeholder: $("input")?.placeholder || "", hash: location.hash, leaderTab: document.querySelector("#project-nav [data-view=chat]")?.textContent || "",
  workersSection: !!$("workers-list"), padd: document.querySelectorAll("#projects-list .padd").length, wbar: shown("worker-menu-anchor"), nested: document.querySelectorAll("#projects-list .conv.sub").length,
  log: $("log")?.innerText || "", readable: document.querySelectorAll("#log .msg.bot .actions").length, tickets: document.querySelectorAll("#log .msg.wticket").length, tools: [...document.querySelectorAll("#log .wstep-tool")].map((e) => e.textContent),
  dones: document.querySelectorAll("#log .msg.wdone").length, steps: document.querySelectorAll("#log .wtools").length,
  wpicker: !!$("worker-project"), wmode: $("worker-mode")?.value || "", dotLinks: document.querySelectorAll("#project-dots a.wdot").length }; })()`;

async function visit(name, hash, checks, width = 1400) {
  console.log(`${name} (${width}px)`);
  pageErrors = [];
  await cdp("Emulation.setDeviceMetricsOverride", { width, height: 860, deviceScaleFactor: 1, mobile: width < 600 });
  // about:blank first: a URL that differs only in its hash would not reload.
  await cdp("Page.navigate", { url: "about:blank" });
  await cdp("Page.navigate", { url: base + "/" + hash });
  await sleep(1500);
  const s = await evaluate(STATE);
  if (!s) { fail(`${name}: the page did not answer`); return; }
  for (const [label, ok] of Object.entries(checks(s))) ok ? pass(label) : fail(`${name}: ${label} (${JSON.stringify(s)})`);
  if (pageErrors.length) fail(`${name}: script errors: ${pageErrors.join("; ")}`); else pass("no script errors");
  // SHOTS=<folder> saves a screenshot of each page, to look at by eye.
  if (process.env.SHOTS) {
    const { result } = await cdp("Page.captureScreenshot", { format: "png" });
    writeFileSync(join(process.env.SHOTS, `${name.replace(/\W+/g, "-")}-${width}.png`), Buffer.from(result.data, "base64"));
  }
}

const always = (s) => ({ "avatar has the user's initial": s.avatar === "j", "conversation list loaded": s.list.includes("hello smoke"),
  "projects list loaded": s.projects.includes("Smoke project"), "worker nested under its project": s.nested === 1 && s.projects.includes("Worker 1"), "no Workers section": !s.workersSection, "a + on the project row": s.padd === 1,
  ...(s.hash.startsWith("#/w/") ? {} : { "no worker gear": !s.wbar }) });

for (const width of [1400, 390]) {
  await visit("home", "", (s) => ({ ...always(s), "empty state shown": s.empty, "title is New conversation": s.title === "New conversation", "no project switch": !s.nav }), width);
  await visit("conversation link", `#/c/${convId}`, (s) => ({ ...always(s), "messages loaded": s.msgs >= 2, "title is the conversation's": s.title === "hello smoke" }), width);
  await visit("project chat", `#/p/${proj.id}/chat`, (s) => ({ ...always(s), "title is the project's": s.title === "Smoke project", "project switch shown": s.nav, "the first tab is Leader": s.leaderTab === "Leader", "Leader chat loaded": s.msgs >= 2, "action chips shown": s.chips >= 1, "composer talks to the Leader": s.placeholder.includes("Leader") }), width);
  await visit("project board", `#/p/${proj.id}/board`, (s) => ({ ...always(s), "board shown": s.board, "six columns": s.columns === 6, "composer shown": s.composer, "worker dots link to pages": s.dotLinks === 1 }), width);
  await visit("worker page", `#/w/${wkr.name}`, (s) => ({ ...always(s), "title is Worker 1": s.title === "Worker 1", "worker gear shown": s.wbar, "composer shown": s.composer, "composer talks to the worker": s.placeholder === "Message Worker 1",
    "no project switch": !s.nav, "ticket shown": s.tickets >= 1, "steps shown": s.steps >= 1, "steps name their tool": s.tools.length >= 1 && !s.tools.includes("Tool"), "done card shown": s.dones === 1,
    "no project picker": !s.wpicker, "mode off after one ticket": s.wmode === "off" }), width);
  await visit("project decisions", `#/p/${proj.id}/decisions`, (s) => ({ ...always(s), "decisions shown": s.decisions }), width);
  await visit("new project", "#/p/new", (s) => ({ ...always(s), "create form shown": s.create, "composer hidden": !s.composer }), width);
}

// Leaving a project for a conversation from the sidebar.
console.log("project, then a conversation from the sidebar");
pageErrors = [];
await cdp("Emulation.setDeviceMetricsOverride", { width: 1400, height: 860, deviceScaleFactor: 1, mobile: false });
await cdp("Page.navigate", { url: base + `/#/p/${proj.id}/board` });
await sleep(1500);
await evaluate(`document.querySelector('#conversations a').click()`);
await sleep(800);
const left = await evaluate(STATE);
left.title === "hello smoke" && !left.nav && !left.board && left.msgs >= 2 ? pass("conversation open, project views gone") : fail("leaving a project: " + JSON.stringify(left));
pageErrors.length ? fail("script errors: " + pageErrors.join("; ")) : pass("no script errors");

// From a worker page to a project and back to a conversation: nothing of
// the worker page is left over.
console.log("worker page, then a project, then a conversation");
pageErrors = [];
await evaluate(`location.hash = "#/w/${wkr.name}"`);
await sleep(1200);
await evaluate(`document.querySelector('#projects-list a').click()`);
await sleep(1200);
let wp = await evaluate(STATE);
wp.title === "Smoke project" && !wp.wbar && wp.nav && wp.composer ? pass("project opens from a worker page") : fail("worker to project: " + JSON.stringify(wp));
await evaluate(`document.querySelector('#projects-list .conv.sub a').click()`);
await sleep(1200);
await evaluate(`document.querySelector('#conversations a').click()`);
await sleep(1200);
wp = await evaluate(STATE);
wp.title === "hello smoke" && !wp.wbar && wp.composer && wp.dones === 0 ? pass("conversation opens from a worker page") : fail("worker to conversation: " + JSON.stringify(wp));
pageErrors.length ? fail("script errors: " + pageErrors.join("; ")) : pass("no script errors");

// A message to the worker from its page: the fake answers from its
// checkout, the reply lands with a read-aloud button, and the worker goes
// back to off. The gear opens its settings.
// The Leader's reply streams into its bubble a piece at a time, like a
// conversation's, and ends as the saved post with its read-aloud button.
console.log("a conversation streams");
pageErrors = [];
await evaluate(`location.hash = ""`);
await sleep(1000);
// A short window, so the reply runs to the composer: its read-aloud row
// lands after the reply scrolled into view and must still clear it.
await cdp("Emulation.setDeviceMetricsOverride", { width: 1400, height: 330, deviceScaleFactor: 1, mobile: false });
await evaluate(`(() => {
  window.__cfade = false;
  new MutationObserver(() => { window.__cfade ||= !!document.querySelector("#log .msg.bot .text .fade-in"); })
    .observe(document.getElementById("log"), { childList: true, subtree: true });
  const i = document.getElementById("input"); i.value = "fade check"; i.dispatchEvent(new Event("input")); document.getElementById("composer").requestSubmit();
})()`);
try {
  await until("the conversation's reply", async () => await evaluate(`!inflight && !!document.querySelector("#log .msg.bot .actions button")`), 15000);
  (await evaluate(`window.__cfade`)) ? pass("the reply's text fades in") : fail("conversation reply did not fade in");
  await sleep(300);
  const clear = await evaluate(`(() => { const b = [...document.querySelectorAll("#log .msg.bot .actions button")].pop().getBoundingClientRect(); const c = document.getElementById("composer").getBoundingClientRect(); return { b: Math.round(b.bottom), c: Math.round(c.top) }; })()`);
  clear.b <= clear.c ? pass("the read-aloud button clears the composer") : fail("read-aloud button under the composer: " + JSON.stringify(clear));
} catch (e) { fail(e.message); }
await cdp("Emulation.setDeviceMetricsOverride", { width: 1400, height: 860, deviceScaleFactor: 1, mobile: false });
pageErrors.length ? fail("script errors: " + pageErrors.join("; ")) : pass("no script errors");

console.log("the Leader streams");
pageErrors = [];
await evaluate(`location.hash = "#/p/${proj.id}/chat"`);
await sleep(1200);
await evaluate(`(() => {
  window.__lens = new Set();
  new MutationObserver(() => { const b = [...document.querySelectorAll("#log .msg.bot")].pop(); if (b) { window.__lens.add(b.textContent.length); window.__fade ||= !!b.querySelector(".text .fade-in"); } })
    .observe(document.getElementById("log"), { childList: true, subtree: true, characterData: true });
  const i = document.getElementById("input"); i.value = "Add a ticket for the readme"; i.dispatchEvent(new Event("input")); document.getElementById("composer").requestSubmit();
})()`);
try {
  await until("the Leader's reply", async () => await evaluate(`!leaderBusy && [...document.querySelectorAll("#log .msg.bot")].pop()?.querySelector(".actions button") != null`), 15000);
  const l = await evaluate(`({ sizes: window.__lens.size, chips: [...document.querySelectorAll("#log .msg.bot")].pop().querySelectorAll(".lacts .chip").length, voiceText: document.getElementById("voice").textContent.trim(), fade: !!window.__fade })`);
  l.sizes >= 4 ? pass(`the reply arrived in pieces (${l.sizes} sizes)`) : fail("Leader reply not streamed: " + JSON.stringify(l));
  l.fade ? pass("the streamed text fades in") : fail("no fade-in spans while streaming");
  l.chips >= 1 ? pass("its actions shown as chips") : fail("no Leader chips: " + JSON.stringify(l));
  l.voiceText === "" ? pass("the voice button is an icon only") : fail("voice button has words: " + l.voiceText);
} catch (e) { fail(e.message); }
pageErrors.length ? fail("script errors: " + pageErrors.join("; ")) : pass("no script errors");

console.log("chat with a worker");
pageErrors = [];
await evaluate(`location.hash = "#/w/${wkr.name}"`);
await until("the worker's log", async () => await evaluate(`document.querySelectorAll("#log .msg.wdone").length > 0`), 10000);
await sleep(300);
// The log is rebuilt on each change: a line already on screen must not
// replay its entrance (the page flashed). Only the newest may animate.
await evaluate(`window.__replay = 0; window.__sent = false; new MutationObserver((recs) => { const last = document.getElementById("log").lastElementChild; for (const r of recs) for (const m of r.addedNodes) { if (!window.__sent || m === last || !m.classList?.contains("msg")) continue; if (getComputedStyle(m).animationName === "rise") { window.__replay++; (window.__rw ||= []).push(m.className + ":" + m.textContent.slice(0, 30)); } } window.__sent = true; }).observe(document.getElementById("log"), { childList: true })`);
await evaluate(`(() => { const i = document.getElementById("input"); i.value = "what is in the repo"; i.dispatchEvent(new Event("input")); document.getElementById("composer").requestSubmit(); })()`);
try {
  await until("the worker's reply", async () => ((await evaluate(STATE))?.log || "").includes("You said: what is in the repo"), 15000);
  pass("the worker answered the message");
} catch (e) { fail(e.message + ": " + JSON.stringify(await evaluate(STATE))); }
await sleep(1500);
let c = await evaluate(STATE);
c.log.includes("what is in the repo") && c.readable >= 1 && c.wmode === "off" ? pass("message, reply and read-aloud shown") : fail("worker chat: " + JSON.stringify(c));
const steps = await evaluate(`(() => { const b = document.querySelector("#log .wstep.ok"); if (!b) return null; b.click(); const r = { green: getComputedStyle(b.querySelector("svg")).color, out: !!b.querySelector(".wstep-out"), dialog: document.getElementById("step").open, cmd: document.getElementById("step-cmd").textContent }; document.getElementById("step").close(); return r; })()`);
steps && steps.out && steps.dialog && steps.cmd.length > 0 && steps.green === "rgb(22, 163, 74)" ? pass("a step shows a wrench, its output, and opens in a dialog") : fail("steps: " + JSON.stringify(steps));
const wide = await evaluate(`(() => { const t = addTools(); addStep(t, "$ " + "cd somewhere && ".repeat(60)); const s = document.getElementById("scroll"); const r = s.scrollWidth - s.clientWidth; t.list.closest(".msg").remove(); return r; })()`);
wide <= 0 ? pass("a long command does not widen the page") : fail("a long command widens the page by " + wide + "px");
const replays = await evaluate(`window.__replay`);
replays === 0 ? pass("a redraw does not replay the lines on screen") : fail(replays + " lines replayed their entrance on a redraw: " + JSON.stringify(await evaluate(`window.__rw`)));
await evaluate(`document.getElementById("worker-settings").click()`);
await sleep(300);
(await evaluate(`!document.getElementById("worker-menu").hidden`)) ? pass("the gear opens the worker's settings") : fail("worker gear");
const help = await evaluate(`document.getElementById("worker-help").textContent`);
/takes no tickets/.test(help) ? pass("the gear explains the state: " + help) : fail("worker help: " + JSON.stringify(help));
if (process.env.SHOTS) {
  const { result } = await cdp("Page.captureScreenshot", { format: "png" });
  writeFileSync(join(process.env.SHOTS, "worker-chat-1400.png"), Buffer.from(result.data, "base64"));
}
await evaluate(`document.body.click()`);
pageErrors.length ? fail("script errors: " + pageErrors.join("; ")) : pass("no script errors");

// /clear: the command menu, then a fresh session on a worker and a Leader.
console.log("slash commands");
pageErrors = [];
const TYPE = (t) => `(() => { const i = document.getElementById("input"); i.focus(); i.value = ${JSON.stringify(t)}; i.dispatchEvent(new Event("input")); })()`;
// Enter, as typed: the send button stops the read-aloud instead while
// the worker's reply is still being spoken.
const SUBMIT = `document.getElementById("input").dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }))`;
await evaluate(TYPE("/"));
const menu = await evaluate(`(() => { const s = document.getElementById("slash"); return s.hidden ? null : s.textContent; })()`);
menu && menu.includes("/clear") && menu.includes("/help") ? pass("typing / shows the commands") : fail("slash menu: " + JSON.stringify(menu));
const top = await evaluate(`document.querySelector("#slash .slash-item")?.classList.contains("on")`);
top ? pass("the top match is highlighted") : fail("no highlighted command");
await evaluate(TYPE("/he"));
await evaluate(SUBMIT);
const filled = await evaluate(`({ v: document.getElementById("input").value, hidden: document.getElementById("slash").hidden })`);
filled.v === "/help" && filled.hidden ? pass("Enter fills in the command") : fail("fill: " + JSON.stringify(filled));
await evaluate(SUBMIT);
const helped = await evaluate(`({ v: document.getElementById("input").value, log: [...document.querySelectorAll("#log .msg.event")].pop()?.textContent || "" })`);
helped.v === "" && helped.log.includes("/clear") ? pass("Enter again runs it: /help lists the commands") : fail("help: " + JSON.stringify(helped));
await evaluate(TYPE("/clear"));
await evaluate(SUBMIT);
try {
  await until("the worker cleared", async () => !(await evaluate(`document.getElementById("log").textContent.includes("what is in the repo")`)), 8000);
  const wh = await call(`/api/workers/${wkr.name}`).then((r) => r.json());
  wh.log.length === 0 ? pass("/clear empties the worker's page and history") : fail("worker log after clear: " + wh.log.length);
} catch (e) { fail(e.message); }
await evaluate(`location.hash = "#/p/${proj.id}/chat"`);
await until("the Leader chat", async () => await evaluate(`document.querySelectorAll("#log .msg").length > 0`), 8000).catch(() => {});
await evaluate(TYPE("/clear"));
await evaluate(SUBMIT);
try {
  await until("the Leader cleared", async () => await evaluate(`document.querySelectorAll("#log .msg").length === 0 && leaderPosts().length === 0`), 8000);
  const pr = await call(`/api/projects/${proj.id}`).then((r) => r.json());
  pr.leader.at(-1)?.from === "clear" ? pass("/clear starts a new Leader session, old posts kept") : fail("leader after clear: " + JSON.stringify(pr.leader.at(-1)));
} catch (e) { fail(e.message); }
const kept = await evaluate(`document.getElementById("input").value`);
kept === "" ? pass("the command is not sent as a message") : fail("input after /clear: " + kept);
pageErrors.length ? fail("script errors: " + pageErrors.join("; ")) : pass("no script errors");

// Editing the description tells the Leader and the project's workers.
console.log("edit the project description");
pageErrors = [];
await evaluate(`location.hash = "#/p/${proj.id}/chat"`);
await sleep(800);
await evaluate(`(() => { document.getElementById("project-edit").click(); document.getElementById("brief-text").value = "A tiny smoke game, now in color"; document.getElementById("brief-form").requestSubmit(); })()`);
try {
  await until("the Leader's update", async () => await evaluate(`[...document.querySelectorAll("#log .msg")].some((m) => m.textContent.includes("now in color"))`), 8000);
  const open = await evaluate(`document.getElementById("brief-sheet").open`);
  const pr = await call(`/api/projects/${proj.id}`).then((r) => r.json());
  pr.brief === "A tiny smoke game, now in color" && !open ? pass("the description is saved and the Leader's chat shows the change") : fail("brief: " + JSON.stringify({ brief: pr.brief, open }));
  const wh = await call(`/api/workers/${wkr.name}`).then((r) => r.json());
  wh.log.some((l) => l.kind === "brief" && l.text.includes("now in color")) ? pass("the project's worker is told") : fail("worker log: " + JSON.stringify(wh.log.map((l) => l.kind)));
} catch (e) { fail(e.message); }
if (process.env.SHOTS) {
  await evaluate(`document.getElementById("project-edit").click()`);
  await sleep(300);
  const { result } = await cdp("Page.captureScreenshot", { format: "png" });
  writeFileSync(join(process.env.SHOTS, "project-brief-1400.png"), Buffer.from(result.data, "base64"));
  await evaluate(`document.getElementById("brief-sheet").close()`);
}
pageErrors.length ? fail("script errors: " + pageErrors.join("; ")) : pass("no script errors");

// A decision with choices: a button per option, Other, and a way to talk
// it over with the Leader. The fake Leader asks on "ask me".
console.log("decision choices");
pageErrors = [];
await call(`/api/projects/${proj.id}/leader`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ text: "ask me about the color" }) });
await evaluate(`location.hash = "#/p/${proj.id}/decisions"`);
try {
  await until("the choices", async () => (await evaluate(`document.querySelectorAll("#project-decisions .decision.open .dopt").length`)) === 2, 8000);
  pass("an open decision shows its options as buttons");
  const other = await evaluate(`document.querySelector("#project-decisions .decision.open textarea").placeholder`);
  other.startsWith("Other") ? pass("Other takes a written answer") : fail("placeholder: " + other);
  if (process.env.SHOTS) {
    const { result } = await cdp("Page.captureScreenshot", { format: "png" });
    writeFileSync(join(process.env.SHOTS, "decision-options-1400.png"), Buffer.from(result.data, "base64"));
  }
  const did = await evaluate(`(() => { const c = [...document.querySelectorAll("#project-decisions .decision.open")].find((c) => c.querySelector(".dopt")); c.querySelector(".dtalk").click(); return c.querySelector("header strong").textContent.split(" ")[0]; })()`);
  await until("the chat message", async () => await evaluate(`location.hash.endsWith("/chat") && [...document.querySelectorAll("#log .msg.user")].some((m) => m.textContent.includes("talk through ${did}"))`), 8000);
  pass("Chat with the Leader opens the chat and tells the Leader which decision");
  await until("the Leader's turn", async () => !(await evaluate(`leaderBusy`)), 15000);
  await evaluate(`location.hash = "#/p/${proj.id}/decisions"`);
  await until("the decision again", async () => await evaluate(`!!document.querySelector("#project-decisions .decision.open .dopt")`), 8000);
  await evaluate(`[...document.querySelectorAll("#project-decisions .decision.open")].find((c) => c.querySelector("header strong").textContent.split(" ")[0] === "${did}").querySelector(".dopt").click()`);
  await until("the answer", async () => {
    const pr = await call(`/api/projects/${proj.id}`).then((r) => r.json());
    const d = pr.decisions.find((x) => x.id === did);
    return d && d.status !== "open" && d.thread.some((x) => x.from === "user" && x.text === "Red");
  }, 15000);
  pass("an option button answers with that option");
} catch (e) { fail(e.message); }
pageErrors.length ? fail("script errors: " + pageErrors.join("; ")) : pass("no script errors");

// The Leader hears when a worker is added, and starts one when asked.
console.log("the Leader and workers");
{
  const pr = await call(`/api/projects/${proj.id}`).then((r) => r.json());
  const told = pr.leader.some((x) => x.from === "event" && x.text.includes("set up and ready"));
  const offered = pr.leader.some((x) => x.from === "leader" && x.text.includes("Shall I start it"));
  told && offered ? pass("a new worker is announced to the Leader, which offers to start it") : fail("leader posts: " + JSON.stringify(pr.leader.map((x) => x.from + ": " + x.text.slice(0, 60))));
  await call(`/api/projects/${proj.id}/leader`, { method: "POST", headers: json, body: JSON.stringify({ text: "Yes, start worker 1" }) });
  const ws = await call("/api/workers").then((r) => r.json());
  const w1 = ws.find((w) => w.name === wkr.name);
  w1?.mode === "continuous" && w1.project === proj.id ? pass("start_worker turns the worker on for the project") : fail("worker after start: " + JSON.stringify(w1));
  await call("/api/workers/" + wkr.name, { method: "POST", headers: json, body: JSON.stringify({ mode: "off", project: proj.id }) });
}

// Markdown in replies: the block and inline forms Claude writes.
console.log("markdown");
const SAMPLE = "Intro with **bold**, *it*, `code` and [a link](https://example.com).\n\n- **Ready:** one\n- two\n  - nested\n1. first\n2. second\n\n## Head\n\n```\ngo run .\n```\n> quoted";
const md = await evaluate(`richText(${JSON.stringify(SAMPLE)}).innerHTML`);
const want = ["<strong>bold</strong>", "<em>it</em>", "<code>code</code>", 'href="https://example.com"', "<ul><li><strong>Ready:</strong> one</li><li>two<ul><li>nested</li></ul></li></ul>", "<ol><li>first</li><li>second</li></ol>", "<h4>Head</h4>", "<pre><code>go run .</code></pre>", "<blockquote>quoted</blockquote>"];
const missing = want.filter((w) => !md.includes(w));
!missing.length && !md.includes("**") ? pass("Markdown renders: lists, nesting, bold, code, links, headings") : fail("markdown missing " + JSON.stringify(missing) + " in " + md);
const xss = await evaluate(`richText("<img src=x onerror=alert(1)> **<b>x</b>**").querySelector("img, b") === null`);
if (process.env.SHOTS) {
  await evaluate(`(() => { const m = addMessage("bot", ""); m.textEl.replaceWith(richText(${JSON.stringify(SAMPLE)})); scrollDown(true); })()`);
  await sleep(300);
  const { result } = await cdp("Page.captureScreenshot", { format: "png" });
  writeFileSync(join(process.env.SHOTS, "markdown-1400.png"), Buffer.from(result.data, "base64"));
}
xss ? pass("Markdown never makes HTML from the text") : fail("richText made an element from raw HTML");

// The board: the filter, the worker pill, and the ticket panel, where the
// user assigns and unassigns. The fake Leader makes the ticket for worker
// 1, which is turned off first so the ticket stays ready.
console.log("board: assign, filter, panel");
pageErrors = [];
await call("/api/workers/" + wkr.name, { method: "POST", headers: json, body: JSON.stringify({ mode: "off" }) });
await call(`/api/projects/${proj.id}/leader`, { method: "POST", headers: json, body: JSON.stringify({ text: "One more ticket" }) });
let mine;
await until("the new ticket", async () => (mine = (await (await call(`/api/projects/${proj.id}`)).json()).tickets.find((t) => t.title === "One more ticket")));
const TN = mine.id;
await evaluate(`location.hash = "#/p/${proj.id}/board"`);
await until("the new ticket on the board", async () => await evaluate(`!!document.querySelector('#project-board .ticket[data-id="${TN}"]')`), 15000);
const BOARD = `(() => ({
  cards: [...document.querySelectorAll("#project-board .ticket")].map((c) => c.dataset.id),
  pills: [...document.querySelectorAll("#project-board .ticket .wpill")].map((p) => p.textContent),
  filters: [...document.querySelectorAll(".board-filter button")].map((b) => b.textContent),
  panel: !document.querySelector(".tpanel").hidden, ptitle: document.querySelector(".tpanel-title")?.textContent || "",
  assignee: document.querySelector('.tpanel select[aria-label^="Assignee"]')?.value ?? null,
  panelW: document.querySelector(".tpanel").getBoundingClientRect().width,
}))()`;
let bs = await evaluate(BOARD);
bs.cards.includes(TN) && bs.pills.length === bs.cards.length && bs.pills.every((p) => p === "Worker 1") ? pass("each assigned ticket has a worker pill") : fail("pills: " + JSON.stringify(bs));
bs.filters.join(",") === "All tickets,Worker 1,Unassigned" ? pass("filter: all, each worker, unassigned") : fail("filters: " + JSON.stringify(bs.filters));
await evaluate(`document.querySelector('#project-board .ticket[data-id="${TN}"]').click()`);
await sleep(300);
bs = await evaluate(BOARD);
bs.panel && bs.ptitle && bs.assignee === wkr.name && bs.panelW > 380 ? pass("a ticket opens in the right-hand panel, assignee shown") : fail("panel: " + JSON.stringify(bs));
if (process.env.SHOTS) {
  const { result } = await cdp("Page.captureScreenshot", { format: "png" });
  writeFileSync(join(process.env.SHOTS, "board-panel-1400.png"), Buffer.from(result.data, "base64"));
}
await evaluate(`(() => { const s = document.querySelector('.tpanel select[aria-label^="Assignee"]'); s.value = ""; s.dispatchEvent(new Event("change")); })()`);
await sleep(800);
let t2 = (await (await call(`/api/projects/${proj.id}`)).json()).tickets.find((t) => t.id === TN);
!t2.assignee && t2.log.some((l) => l.text === "Unassigned by the user.") ? pass("unassign from the panel") : fail("unassign: " + JSON.stringify(t2));
await evaluate(`document.querySelector('.board-filter button[data-filter="none"]').click()`);
await sleep(300);
bs = await evaluate(BOARD);
bs.cards.join() === TN && bs.pills.length === 0 ? pass("Unassigned filter shows only the unassigned ticket") : fail("unassigned filter: " + JSON.stringify(bs));
await evaluate(`document.querySelector('.board-filter button[data-filter="${wkr.name}"]').click()`);
await sleep(300);
bs = await evaluate(BOARD);
bs.cards.length >= 1 && !bs.cards.includes(TN) ? pass("worker filter shows only its tickets") : fail("worker filter: " + JSON.stringify(bs));
await evaluate(`document.querySelector('.board-filter button[data-filter="all"]').click()`);
await sleep(300);
await evaluate(`(() => { const s = document.querySelector('.tpanel select[aria-label^="Assignee"]'); s.value = ${JSON.stringify(wkr.name)}; s.dispatchEvent(new Event("change")); })()`);
await sleep(800);
t2 = (await (await call(`/api/projects/${proj.id}`)).json()).tickets.find((t) => t.id === TN);
t2.assignee === wkr.name && t2.status === "ready" ? pass("assign from the panel; still ready") : fail("assign: " + JSON.stringify(t2));
const bad = await call(`/api/projects/${proj.id}/tickets/${TN}`, { method: "POST", headers: json, body: JSON.stringify({ assignee: "worker-0000000000000000-1" }) });
bad.status >= 400 ? pass("another user's worker is refused") : fail("assign to a stranger: " + bad.status);
await cdp("Emulation.setDeviceMetricsOverride", { width: 1000, height: 860, deviceScaleFactor: 1, mobile: false });
await sleep(300);
if (process.env.SHOTS) {
  const { result } = await cdp("Page.captureScreenshot", { format: "png" });
  writeFileSync(join(process.env.SHOTS, "board-panel-1000.png"), Buffer.from(result.data, "base64"));
}
await evaluate(`(() => { const b = document.querySelector(".board-body"), r = b.getBoundingClientRect(); b.dispatchEvent(new MouseEvent("click", { bubbles: true, clientX: r.left + 20, clientY: r.top + 20 })); })()`);
await sleep(300);
bs = await evaluate(BOARD);
!bs.panel ? pass("a click on the dimmed board closes the drawer") : fail("drawer stayed open");
await cdp("Emulation.setDeviceMetricsOverride", { width: 1400, height: 860, deviceScaleFactor: 1, mobile: false });

// Workers belong to their project: one with no project, or a move, is refused.
loose.status >= 400 ? pass("a worker with no project is refused") : fail("a loose worker was added: " + loose.status);
const proj2 = await (await call("/api/projects", { method: "POST", headers: json, body: JSON.stringify({ name: "Other project" }) })).json();
const wMoved = await call("/api/workers/" + wkr.name, { method: "POST", headers: json, body: JSON.stringify({ mode: "off", project: proj2.id }) });
wMoved.status >= 400 ? pass("a worker cannot move to another project") : fail("worker moved: " + wMoved.status);
await call("/api/projects/" + proj2.id, { method: "DELETE" });

// Search on Board and Decisions filters as you type.
console.log("search");
pageErrors = [];
await evaluate(`location.hash = "#/p/${proj.id}/board"`);
await sleep(800);
const typeIn = (sel, text) => evaluate(`(() => { const i = document.querySelector(${JSON.stringify(sel)}); i.value = ${JSON.stringify(text)}; i.dispatchEvent(new Event("input")); })()`);
await typeIn(".board-bar .search, #project-board .search", "one more");
await sleep(200);
bs = await evaluate(BOARD);
bs.cards.join() === TN ? pass("board search narrows as you type") : fail("board search: " + JSON.stringify(bs.cards));
await typeIn(".board-bar .search, #project-board .search", "zzqx nothing");
await sleep(200);
bs = await evaluate(BOARD);
bs.cards.length === 0 ? pass("board search with no match shows none") : fail("board no-match: " + JSON.stringify(bs.cards));
await evaluate(`(() => { const i = document.querySelector("#project-board .search"); i.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })); })()`);
await sleep(200);
bs = await evaluate(BOARD);
bs.cards.length >= 2 ? pass("Escape clears the board search") : fail("escape: " + JSON.stringify(bs.cards));
await evaluate(`location.hash = "#/p/${proj.id}/decisions"`);
await sleep(800);
const dshown = await evaluate(`({ bar: !document.getElementById("decisions-bar").hidden, n: document.querySelectorAll("#project-decisions .decision").length })`);
if (dshown.n) {
  await typeIn("#decisions-bar .search", "zzqx nothing");
  await sleep(200);
  const after = await evaluate(`document.querySelectorAll("#project-decisions .decision").length`);
  dshown.bar && after === 0 ? pass("decision search narrows as you type") : fail("decision search: " + JSON.stringify({ ...dshown, after }));
} else pass("no decisions to search (bar hidden: " + !dshown.bar + ")");
pageErrors.length ? fail("script errors: " + pageErrors.join("; ")) : pass("no script errors");

// Settings: opened from the name, saves a theme, a color and a prompt.
console.log("settings");
pageErrors = [];
await evaluate(`document.getElementById("open-settings").click()`);
await sleep(800);
const so = await evaluate(`({ hash: location.hash, page: !document.getElementById("settings-page").hidden, title: document.getElementById("title").textContent, composer: !document.getElementById("composer-wrap").hidden })`);
so.hash === "#/settings/profile" && so.page && so.title === "Settings" && !so.composer ? pass("the name opens Settings") : fail("settings: " + JSON.stringify(so));
await evaluate(`location.hash = "#/settings/appearance"`);
await sleep(500);
await evaluate(`document.querySelector('.st-theme button[data-theme="dark"]').click()`);
await sleep(500);
await evaluate(`document.querySelectorAll("#st-swatches .swatch")[1].click()`);
await sleep(500);
const look = await evaluate(`({ theme: document.documentElement.dataset.theme, accent: getComputedStyle(document.documentElement).getPropertyValue("--accent-base").trim() })`);
let saved = (await (await call("/api/settings")).json()).settings;
look.theme === "dark" && look.accent === "#2563eb" && saved.theme === "dark" && saved.accent === "#2563eb" ? pass("theme and color apply and save") : fail("appearance: " + JSON.stringify({ look, saved }));
if (process.env.SHOTS) {
  const { result } = await cdp("Page.captureScreenshot", { format: "png" });
  writeFileSync(join(process.env.SHOTS, "settings-appearance-1400.png"), Buffer.from(result.data, "base64"));
}
await evaluate(`location.hash = "#/settings/prompts"`);
await sleep(500);
await evaluate(`(() => { const t = document.getElementById("st-prompt-chat"); t.value = "Be terse."; t.dispatchEvent(new Event("input")); t.closest(".st-prompt").querySelector(".btn.primary").click(); })()`);
await sleep(500);
saved = (await (await call("/api/settings")).json()).settings;
saved.prompts?.chat === "Be terse." ? pass("a prompt saves") : fail("prompt: " + JSON.stringify(saved));
// Voice: the voice and speed save to the account, not the browser.
await evaluate(`location.hash = "#/settings/voice"`);
await sleep(500);
const vopts = await evaluate(`[...document.querySelectorAll("#voice-pick option")].map((o) => o.value)`);
await evaluate(`(() => { const p = document.getElementById("voice-pick"); p.value = ${JSON.stringify(vopts.at(-1))}; p.dispatchEvent(new Event("change")); })()`);
await sleep(500);
await evaluate(`(() => { const r = document.getElementById("speed"); r.value = "0.9"; r.dispatchEvent(new Event("change")); })()`);
await sleep(500);
saved = (await (await call("/api/settings")).json()).settings;
const vmenu = await evaluate(`({ link: document.querySelector("#settings-menu #voice-link")?.getAttribute("href"), pick: !!document.querySelector("#settings-menu #voice-pick"), talk: !!document.querySelector("#st-voice #interrupt"), local: localStorage.getItem("voice") })`);
saved.voice === vopts.at(-1) && saved.speed === "0.9" && vmenu.link === "#/settings/voice" && !vmenu.pick && vmenu.talk && !vmenu.local ? pass("voice and speed save to the account, in the Voice tab") : fail("voice: " + JSON.stringify({ saved, vmenu }));
const vquiet = await evaluate(`document.getElementById("voice-play").getAttribute("aria-pressed")`);
// The sample may finish at once in FAKE mode, so record every state the
// button passed through rather than looking once.
await evaluate(`(() => { const b = document.getElementById("voice-play"); window.__play = []; new MutationObserver(() => window.__play.push(b.getAttribute("aria-pressed") + ":" + b.innerText.trim())).observe(b, { attributes: true, attributeFilter: ["aria-pressed"] }); b.click(); })()`);
await sleep(400);
const playing = await evaluate(`({ pressed: window.__play.includes("true:Stop") ? "true" : "false", label: window.__play.includes("true:Stop") ? "Stop" : JSON.stringify(window.__play), statusFirst: !!(document.getElementById("status").compareDocumentPosition(document.getElementById("settings-nav")) & Node.DOCUMENT_POSITION_FOLLOWING) })`);
await evaluate(`(() => { const b = document.getElementById("voice-play"); if (b.getAttribute("aria-pressed") === "true") b.click(); })()`);
await sleep(300);
const stopped = await evaluate(`document.getElementById("voice-play").getAttribute("aria-pressed")`);
vquiet === "false" && playing.pressed === "true" && playing.label === "Stop" && stopped === "false" && playing.statusFirst
  ? pass("changing the voice plays nothing; Play and Stop control the sample; the status sits left of the tabs") : fail("play: " + JSON.stringify({ vquiet, playing, stopped }));
// Model: conversations' model and effort.
await evaluate(`location.hash = "#/settings/model"`);
await sleep(500);
await evaluate(`[...document.querySelectorAll("#st-models .st-choice")].find((b) => b.textContent.startsWith("Haiku")).click()`);
await sleep(400);
await evaluate(`[...document.querySelectorAll(".st-effort button")].find((b) => b.textContent === "High").click()`);
await sleep(400);
saved = (await (await call("/api/settings")).json()).settings;
saved.model === "claude-haiku-5-5" && saved.effort === "high" ? pass("the conversations' model and effort save") : fail("model: " + JSON.stringify(saved));

// The composer's model picker: a conversation's, the Leader's and a
// worker's own model and effort, each saved on that thing.
console.log("model picker: chat, Leader, worker");
const pickIn = async (hash, model, effort) => {
  await evaluate(`location.hash = ${JSON.stringify(hash)}`);
  await sleep(1300);
  await evaluate(`document.getElementById("pick").click()`);
  await sleep(300);
  const title = await evaluate(`document.getElementById("pick-title").textContent`);
  const def = await evaluate(`document.querySelector("#pick-models .st-choice")?.textContent || ""`);
  await evaluate(`[...document.querySelectorAll("#pick-models .st-choice")].find((b) => b.textContent.startsWith(${JSON.stringify(model)})).click()`);
  await sleep(400);
  await evaluate(`[...document.querySelectorAll("#pick-effort button")].find((b) => b.textContent === ${JSON.stringify(effort)}).click()`);
  await sleep(400);
  const label = await evaluate(`document.getElementById("pick-label").textContent`);
  await evaluate(`document.body.click()`);
  return { title, def, label };
};
const convs = await (await call("/api/conversations")).json();
const pc = await pickIn("#/c/" + convs[0].id, "Opus", "Low");
const pcSaved = await (await call("/api/conversations/" + convs[0].id)).json();
pc.title === "Model for this chat" && pc.def.startsWith("Default: Haiku") && pc.label === "Opus · low" && pcSaved.model === "claude-opus-5-5" && pcSaved.effort === "low"
  ? pass("a chat's own model and effort save; its default is Settings'") : fail("chat pick: " + JSON.stringify({ pc, m: pcSaved.model, e: pcSaved.effort }));
const pl = await pickIn(`#/p/${proj.id}/chat`, "Sonnet", "Medium");
const plSaved = await (await call("/api/projects/" + proj.id)).json();
pl.title === "Model for this project's Leader" && pl.label === "Sonnet · medium" && plSaved.model === "claude-sonnet-5-5" && plSaved.effort === "medium"
  ? pass("the Leader's own model and effort save") : fail("leader pick: " + JSON.stringify({ pl, m: plSaved.model, e: plSaved.effort }));
const pw = await pickIn(`#/w/${wkr.name}`, "Haiku", "High");
const pwSaved = (await (await call("/api/workers")).json()).find((x) => x.name === wkr.name) || {};
pw.title === "Model for this worker" && pw.label === "Haiku · high" && pwSaved.model === "claude-haiku-5-5" && pwSaved.effort === "high" && pwSaved.mode
  ? pass("a worker's own model and effort save, its mode kept") : fail("worker pick: " + JSON.stringify({ pw, pwSaved }));
const badPick = await call("/api/conversations/" + convs[0].id, { method: "POST", headers: json, body: JSON.stringify({ model: "gpt" }) });
badPick.status === 400 ? pass("an unknown model is refused") : fail("bad pick: " + badPick.status);
// Usage: today's turns and tokens, and a daily limit that refuses a turn.
await evaluate(`location.hash = "#/settings/usage"`);
await until("the usage table", async () => await evaluate(`document.querySelectorAll("#us-today tbody tr").length > 0 && document.getElementById("us-turns").textContent !== "0"`));
const use = await evaluate(`({ turns: document.getElementById("us-turns").textContent, of: document.getElementById("us-turns-of").textContent, rows: document.getElementById("us-today").textContent, days: document.querySelectorAll("#us-days tbody tr").length })`);
use.rows.includes("Conversations") && use.days === 7 && /^of /.test(use.of) ? pass("Usage shows today's turns, tokens by where they went and 7 days") : fail("usage: " + JSON.stringify(use));
const usedNow = (await (await call("/api/usage")).json()).days[0].turns;
await evaluate(`(() => { const i = document.getElementById("st-daily-turns"); i.value = "${usedNow}"; i.dispatchEvent(new Event("change")); })()`);
await sleep(500);
const capped = await call("/api/turn", { method: "POST", headers: { "Content-Type": "text/plain" }, body: "hello" });
const cappedText = (await capped.text()).trim();
capped.status === 429 && cappedText.includes(`${usedNow} turns`) ? pass("a daily turn limit refuses the next turn") : fail("limit: " + capped.status + " " + cappedText);
if (process.env.SHOTS) {
  const { result } = await cdp("Page.captureScreenshot", { format: "png" });
  writeFileSync(join(process.env.SHOTS, "settings-usage-1400.png"), Buffer.from(result.data, "base64"));
}
// Memory: its own page from the sidebar, not a Settings tab.
await evaluate(`document.getElementById("open-memory").click()`);
await sleep(500);
const mem = await evaluate(`({ hash: location.hash, shown: !document.getElementById("st-memory").hidden, tabs: !document.getElementById("settings-nav").hidden, tab: !!document.querySelector('#settings-nav [data-tab="memory"]'), title: document.getElementById("title").textContent })`);
mem.hash === "#/memory" && mem.shown && !mem.tabs && !mem.tab && mem.title === "Memory" ? pass("Memory is its own page, not a Settings tab") : fail("memory: " + JSON.stringify(mem));
await call("/api/settings", { method: "POST", headers: json, body: JSON.stringify({ prompts: {} }) });
await evaluate(`localStorage.removeItem("appearance")`);
pageErrors.length ? fail("script errors: " + pageErrors.join("; ")) : pass("no script errors");
await evaluate(`location.hash = "#/p/${proj.id}/board"`);
await until("the board again", async () => await evaluate(`!!document.querySelector('#project-board .ticket[data-id="${TN}"]')`));
await evaluate(`document.querySelector('#project-board .ticket[data-id="${TN}"]').click()`);
await sleep(300);
await evaluate(`document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }))`);
await sleep(300);
bs = await evaluate(BOARD);
!bs.panel ? pass("Escape closes the panel") : fail("Escape left the panel open");
// Drag and drop: reorder in a column, move to another column, and a
// column that will not take it. Real mouse events, through CDP.
await evaluate(`document.querySelector(".tpanel-close")?.click()`);
await call(`/api/projects/${proj.id}/leader`, { method: "POST", headers: json, body: JSON.stringify({ text: "Second ready ticket" }) });
let second;
await until("the second ticket", async () => (second = (await (await call(`/api/projects/${proj.id}`)).json()).tickets.find((t) => t.title === "Second ready ticket")));
await until("it on the board", async () => await evaluate(`!!document.querySelector('#project-board .ticket[data-id="${second.id}"]')`), 15000);
const rect = (sel) => evaluate(`(() => { const r = document.querySelector(${JSON.stringify(sel)})?.getBoundingClientRect(); return r && { x: r.left + r.width / 2, y: r.top + r.height / 2, top: r.top, h: r.height }; })()`);
const mouse = (type, x, y) => cdp("Input.dispatchMouseEvent", { type, x, y, button: "left", buttons: type === "mouseReleased" ? 0 : 1, clickCount: 1 });
async function drag(fromSel, to, shot) {
  const f = await rect(fromSel);
  await mouse("mousePressed", f.x, f.y);
  for (let i = 1; i <= 12; i++) { await mouse("mouseMoved", f.x + (to.x - f.x) * i / 12, f.y + (to.y - f.y) * i / 12); await sleep(16); }
  await sleep(250);
  const mid = await evaluate(`({ ghost: !!document.querySelector(".drag-ghost"), slot: !!document.querySelector("#project-board .drop-slot"), source: !!document.querySelector(".ticket.drag-source"), nodrop: document.querySelectorAll(".column.no-drop").length })`);
  if (shot && process.env.SHOTS) {
    const { result } = await cdp("Page.captureScreenshot", { format: "png" });
    writeFileSync(join(process.env.SHOTS, shot), Buffer.from(result.data, "base64"));
  }
  await mouse("mouseReleased", to.x, to.y);
  await sleep(900);
  return mid;
}
const order = async () => (await (await call(`/api/projects/${proj.id}`)).json()).tickets.filter((t) => t.status === "ready").map((t) => t.id);
const before = await order();
const topCard = await rect(`#project-board .ticket[data-id="${before[0]}"]`);
let mid = await drag(`#project-board .ticket[data-id="${second.id}"]`, { x: topCard.x, y: topCard.top + 4 }, "board-drag-1400.png");
mid.ghost && mid.slot && mid.source && mid.nodrop === 2 ? pass("mid-drag: ghost, slot, faded source, two columns refuse") : fail("mid-drag: " + JSON.stringify(mid));
let after = await order();
after[0] === second.id && after.length === before.length ? pass("dragged to the top of Ready: saved as first") : fail("reorder: " + JSON.stringify({ before, after }));
const done = await evaluate(`[...document.querySelectorAll('#project-board .column.ready .ticket')].map((c) => c.dataset.id)`);
done[0] === second.id ? pass("the board shows the new order") : fail("board order: " + JSON.stringify(done));
const inprog = await rect("#project-board .column.in_progress .column-list");
mid = await drag(`#project-board .ticket[data-id="${second.id}"]`, { x: inprog.x, y: inprog.top + 20 });
after = await order();
!mid.slot && after[0] === second.id ? pass("In progress refuses a drop; the ticket stays") : fail("refused drop: " + JSON.stringify({ mid, after }));
const backlog = await rect("#project-board .column.backlog .column-list");
await drag(`#project-board .ticket[data-id="${second.id}"]`, { x: backlog.x, y: backlog.top + 20 });
const moved = (await (await call(`/api/projects/${proj.id}`)).json()).tickets.find((t) => t.id === second.id);
moved.status === "backlog" && moved.assignee === wkr.name ? pass("dragged to Backlog: status saved, assignee kept") : fail("cross-column: " + JSON.stringify(moved));
const clickOpen = await evaluate(`!document.querySelector(".tpanel").hidden`);
!clickOpen ? pass("a drag does not open the panel") : fail("the drop opened the panel");

await cdp("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
await evaluate(`document.querySelector('#project-board .ticket[data-id="T-1"]').click()`);
await sleep(400);
bs = await evaluate(BOARD);
bs.panel && Math.abs(bs.panelW - 390) < 2 ? pass("on a phone the panel fills the screen") : fail("phone panel: " + JSON.stringify(bs));
if (process.env.SHOTS) {
  const { result } = await cdp("Page.captureScreenshot", { format: "png" });
  writeFileSync(join(process.env.SHOTS, "board-panel-390.png"), Buffer.from(result.data, "base64"));
}
await evaluate(`document.querySelector(".tpanel-close").click()`);
await cdp("Emulation.setDeviceMetricsOverride", { width: 1400, height: 860, deviceScaleFactor: 1, mobile: false });
pageErrors.length ? fail("board script errors: " + pageErrors.join("; ")) : pass("no script errors on the board");

// Rename: the sheet sends name and description; the Leader gets an Update.
console.log("rename and back/forward");
await evaluate(`location.hash = "#/p/${proj.id}/chat"`);
await sleep(1000);
await evaluate(`(() => { document.getElementById("project-edit").click(); const n = document.getElementById("brief-name"); n.value = "Renamed smoke"; document.getElementById("brief-form").requestSubmit(); })()`);
await sleep(900);
let rn = await (await call(`/api/projects/${proj.id}`)).json();
const rt = await evaluate(`document.getElementById("title").textContent`);
rn.name === "Renamed smoke" && rt === "Renamed smoke" && rn.leader.some((p) => p.from === "event" && /renamed the project/.test(p.text)) ? pass("rename: saved, shown, the Leader told") : fail("rename: " + JSON.stringify({ name: rn.name, rt }));
const empty = await call(`/api/projects/${proj.id}`, { method: "POST", headers: json, body: JSON.stringify({ name: "  " }) });
empty.status === 400 ? pass("an empty name is refused") : fail("empty name: " + empty.status);
await evaluate(`(() => { document.getElementById("project-edit").click(); document.getElementById("brief-name").value = "Smoke project"; document.getElementById("brief-form").requestSubmit(); })()`);
await sleep(900);
// Back and Forward step through the tabs.
for (const v of ["board", "decisions"]) { await evaluate(`document.querySelector('[data-view="${v}"]').click()`); await sleep(500); }
const hashes = [await evaluate("location.hash")];
await evaluate("history.back()"); await sleep(700);
hashes.push(await evaluate("location.hash + '|' + !document.getElementById('project-board').hidden"));
await evaluate("history.back()"); await sleep(700);
hashes.push(await evaluate("location.hash + '|' + document.getElementById('project-board').hidden"));
await evaluate("history.forward()"); await sleep(700);
hashes.push(await evaluate("location.hash + '|' + !document.getElementById('project-board').hidden"));
const P = `#/p/${proj.id}/`;
hashes.join() === [P + "decisions", P + "board|true", P + "chat|true", P + "board|true"].join() ? pass("Back and Forward move between tabs") : fail("history: " + JSON.stringify(hashes));

// The back button and an edited address change only the hash.
console.log("hash changes in the same page");
pageErrors = [];
await evaluate(`location.hash = "#/p/${proj.id}/board"`);
await sleep(1200);
let h = await evaluate(STATE);
h.board && h.title === "Smoke project" ? pass("hash to a project board opens it") : fail("hash to board: " + JSON.stringify(h));
await evaluate(`location.hash = "#/c/${convId}"`);
await sleep(1200);
h = await evaluate(STATE);
h.title === "hello smoke" && !h.nav && h.msgs >= 2 ? pass("hash to a conversation opens it") : fail("hash to conversation: " + JSON.stringify(h));
await evaluate(`location.hash = ""`);
await sleep(800);
h = await evaluate(STATE);
h.title === "New conversation" && h.empty ? pass("empty hash is a new conversation") : fail("empty hash: " + JSON.stringify(h));

// An idle page must stop asking: every request keeps the hub's Sprite
// awake (busyNow in app.js). With the grace ended and no worker busy, no
// fetch goes out for longer than the sidebar's 10 s check; showing the
// tab again makes one.
console.log("an idle page goes quiet");
// The smoke's own worker may still be busy: the list is set idle here
// (nothing refetches it while idle, which is the point).
await evaluate(`(() => { activeUntil = 0; workerList = workerList.map((w) => ({ ...w, ticket: "", chat: "", state: "ready" })); window.__fetches = 0; const f = window.fetch; window.fetch = (...a) => { window.__fetches++; return f(...a); }; })()`);
const busy = await evaluate(`busyNow()`);
await sleep(11000);
const quiet = await evaluate(`window.__fetches`);
!busy && quiet === 0 ? pass("an idle page sends nothing for 11 s") : fail("idle page fetched " + quiet + " times");
await evaluate(`document.dispatchEvent(new Event("visibilitychange"))`);
await sleep(800);
const woke = await evaluate(`window.__fetches`);
woke > quiet ? pass("showing the tab again refreshes") : fail("no refresh on visibilitychange");
pageErrors.length ? fail("script errors: " + pageErrors.join("; ")) : pass("no script errors");

// errors.js: an error thrown on purpose must reach the server's log.
console.log("page errors reach the server log");
// Both from a timer: an error in the evaluated expression itself would go
// back to DevTools instead of the page's handlers.
await evaluate(`setTimeout(() => { throw new Error("smoke probe " + 1) }, 0); setTimeout(() => { Promise.reject(new Error("smoke rejection")) }, 0); 1`);
try {
  await until("the probe in the log", () => serverLog.includes("page error: Uncaught Error: smoke probe 1") || serverLog.includes("page error: Error: smoke probe 1"), 5000);
  pass("thrown error logged");
  await until("the rejection in the log", () => serverLog.includes("page error: Error: smoke rejection"), 5000);
  pass("unhandled rejection logged");
} catch (e) { fail(e.message + "\n" + serverLog.split("\n").filter((l) => l.includes("page error")).join("\n")); }
const stray = serverLog.split("\n").filter((l) => l.includes("page error") && !l.includes("smoke "));
stray.length ? fail("unexpected page errors in the server log:\n" + stray.join("\n")) : pass("no other page errors logged");

sock.close();
stopAll();
console.log(failures.length ? `\n${failures.length} failed` : "\nsmoke: all passed");
process.exit(failures.length ? 1 : 0);
