// The page is a chat that can also listen and speak. A message is typed, or
// spoken: Silero VAD (vad-web) decides when the user has finished talking and
// the clip goes to /api/turn as a WAV. Either way the reply streams back as
// NDJSON: text as it is written, and each sentence's audio in order.
"use strict";

const VAD_BASE = "https://cdn.jsdelivr.net/npm/@ricky0123/vad-web@0.0.31/dist/";
const ORT_BASE = "https://cdn.jsdelivr.net/npm/onnxruntime-web@1.22.0/dist/";

const $ = (id) => document.getElementById(id);
const el = {
  sidebar: $("sidebar"), scrim: $("scrim"), menu: $("menu"), list: $("conversations"),
  newChat: $("new-chat"), who: $("who"), avatar: $("avatar"), title: $("title"),
  status: $("status"), statusText: $("status-text"), scroll: $("scroll"), empty: $("empty"),
  log: $("log"), composer: $("composer"), input: $("input"), send: $("send"),
  voice: $("voice"), muteMic: $("mute-mic"), muteAgent: $("mute-agent"),
  settings: $("settings"), settingsMenu: $("settings-menu"),
  interrupt: $("interrupt"), showTimings: $("show-timings"),
  speed: $("speed"), speedOut: $("speed-out"), voicePick: $("voice-pick"),
  memory: $("memory"), openMemory: $("open-memory"), memoryCount: $("memory-count"),
  memoryList: $("memory-list"), memoryEmpty: $("memory-empty"), memoryAdd: $("memory-add"),
  memoryInput: $("memory-input"), memoryError: $("memory-error"),
};

// ---- state ----

let convId = "";          // the open conversation; "" until the first message makes one
let conversations = [];
let voiceOn = false, micMuted = false;
let agentMuted = localStorage.getItem("agentMuted") === "1";

let ctx = null;           // one AudioContext for the VAD and playback (Safari limits them)
let micVad = null;
let inflight = null;      // AbortController of the turn being answered
let sources = [];         // playing or scheduled audio
let playUntil = 0;        // ctx time when scheduled audio ends
let decodeChain = Promise.resolve();
let turnId = 0;

const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone || "";

// ---- helpers ----

function icon(name) {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  const use = document.createElementNS(ns, "use");
  use.setAttribute("href", "#i-" + name);
  svg.appendChild(use);
  return svg;
}

function setIcon(button, name) {
  button.querySelector("use").setAttribute("href", "#i-" + name);
}

function make(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text != null) e.textContent = text;
  return e;
}

function nearBottom() {
  const s = el.scroll;
  return s.scrollHeight - s.scrollTop - s.clientHeight < 120;
}

function scrollDown(force) {
  if (force || nearBottom()) el.scroll.scrollTop = el.scroll.scrollHeight;
}

// ---- status pill ----

function setStatus(kind, text) {
  el.status.hidden = !kind;
  el.status.className = "status " + (kind || "");
  el.statusText.textContent = text || "";
}

// idleStatus is what the pill says when nothing is happening.
function idleStatus() {
  if (inflight || speaking()) return;
  if (!voiceOn) setStatus(null);
  else if (micMuted) setStatus("muted", "Mic muted");
  else setStatus("listening", "Listening");
}

// ---- audio ----

function ensureAudio() {
  // Created and resumed inside a tap or key press: iOS only lets audio play
  // (and the mic open) from a user gesture.
  ctx = ctx || new AudioContext();
  if (ctx.state !== "running") ctx.resume();
}

function speaking() {
  return ctx && ctx.currentTime < playUntil;
}

// silence stops what is playing and drops what is queued, without stopping
// the reply's text.
function silence() {
  endReading();
  turnAudio++;
  for (const s of sources) { try { s.stop(); } catch (_) {} }
  sources = [];
  playUntil = 0;
  decodeChain = Promise.resolve();
}
let turnAudio = 0;

// stopReply cancels the turn in flight and silences anything playing. The
// server sees the aborted request and stops writing and synthesizing.
function stopReply() {
  turnId++;
  if (inflight) { inflight.abort(); inflight = null; }
  silence();
  updateSend();
}

// play queues one clip. force plays it even with the agent muted: the user
// asked for it (read aloud, voice preview).
function play(b64, force) {
  if ((agentMuted && !force) || !ctx) return;
  const bytes = Uint8Array.from(atob(b64), (c) => c.charCodeAt(0));
  const gen = turnAudio;
  // Decode in order, so sentence two cannot start before sentence one.
  decodeChain = decodeChain.then(async () => {
    if (gen !== turnAudio) return;
    const buf = await ctx.decodeAudioData(bytes.buffer);
    if (gen !== turnAudio) return;
    const src = ctx.createBufferSource();
    src.buffer = buf;
    src.connect(ctx.destination);
    const at = Math.max(ctx.currentTime + 0.02, playUntil);
    src.start(at);
    playUntil = at + buf.duration;
    sources.push(src);
    src.onended = () => {
      sources = sources.filter((s) => s !== src);
      if (!speaking()) idleStatus();
      updateSend();
    };
    setStatus("speaking", "Speaking");
    updateSend();
  }).catch((e) => console.warn("decode", e));
}

// ---- messages ----

function showEmpty(on) {
  el.empty.hidden = !on;
}

function addMessage(role, text) {
  showEmpty(false);
  const msg = make("div", "msg " + role);
  if (role === "bot") {
    const logo = make("span", "logo");
    logo.appendChild(icon("wave"));
    msg.appendChild(logo);
  }
  const body = make("div", "body");
  const textEl = make("div", "text", text || "");
  body.appendChild(textEl);
  msg.appendChild(body);
  el.log.appendChild(msg);
  return { msg, body, textEl };
}

// addActions puts the read-aloud button under a finished reply.
function addActions(m) {
  const row = make("div", "actions");
  const b = make("button", "icon-btn");
  b.type = "button";
  b.title = "Read aloud";
  b.setAttribute("aria-label", "Read aloud");
  b.setAttribute("aria-pressed", "false");
  b.appendChild(icon("play"));
  b.addEventListener("click", () => {
    if (readingBtn === b) { silence(); idleStatus(); return; }
    const text = [...m.body.querySelectorAll(".text")].map((t) => t.innerText || t.textContent).join("\n");
    readAloud(text, b);
  });
  row.appendChild(b);
  // The row lands after the reply was scrolled into view, so follow it
  // down, or it sits half under the composer (only when the reader was at
  // the bottom: one scrolled up to read stays where they are).
  const follow = nearBottom();
  m.body.appendChild(row);
  if (follow) scrollDown(true);
}

// ---- read aloud ----

let reading = null, readingBtn = null;

function endReading() {
  if (reading) { reading.abort(); reading = null; }
  if (readingBtn) {
    readingBtn.setAttribute("aria-pressed", "false");
    setIcon(readingBtn, "play");
    readingBtn.title = "Read aloud";
    readingBtn = null;
  }
}

// readAloud speaks text in the chosen voice and speed through /api/speak.
// It stops whatever is playing first. btn, if given, becomes a stop button
// until the speech ends.
async function readAloud(text, btn, voice) {
  if (!text.trim()) return;
  ensureAudio();
  silence();
  const ctl = new AbortController();
  reading = ctl;
  const gen = turnAudio;
  if (btn) {
    readingBtn = btn;
    btn.setAttribute("aria-pressed", "true");
    setIcon(btn, "stop");
    btn.title = "Stop reading";
  }
  setStatus("speaking", "Speaking");
  try {
    const res = await api("/api/speak?" + voiceQuery(voice), {
      method: "POST", headers: { "Content-Type": "text/plain; charset=utf-8" }, body: text, signal: ctl.signal,
    });
    if (!res.ok) throw new Error("server " + res.status);
    const reader = res.body.getReader();
    const dec = new TextDecoder();
    let buf = "";
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      buf += dec.decode(value, { stream: true });
      let nl;
      while ((nl = buf.indexOf("\n")) >= 0) {
        const ev = JSON.parse(buf.slice(0, nl));
        buf = buf.slice(nl + 1);
        if (gen !== turnAudio) return;
        if (ev.type === "audio") play(ev.audio, true);
        if (ev.type === "error") addError(ev.text);
      }
    }
  } catch (e) {
    if (e.name !== "AbortError") addError("Couldn't read that aloud: " + e.message);
  } finally {
    if (reading === ctl) reading = null;
    // The button stays a stop button until the last clip finishes.
    if (btn && readingBtn === btn) whenQuiet(() => { if (readingBtn === btn && !reading) endReading(); });
    if (!speaking()) idleStatus();
  }
}

// whenQuiet runs f once nothing is playing.
function whenQuiet(f) {
  const tick = () => (sources.length ? setTimeout(tick, 150) : f());
  tick();
}

// voiceQuery is the voice and speed picked in Settings; nothing picked means
// the server's defaults.
function voiceQuery(voice) {
  const q = new URLSearchParams();
  const v = voice || localStorage.getItem("voice");
  if (v) q.set("voice", v);
  if (localStorage.getItem("speed")) q.set("speed", localStorage.getItem("speed"));
  return q;
}

function addMeta(m, iconName, text, cls) {
  let meta = m.body.querySelector(".meta");
  if (!meta) { meta = make("div", "meta"); m.body.appendChild(meta); }
  const span = make("span", cls || "");
  if (iconName) span.appendChild(icon(iconName));
  span.appendChild(document.createTextNode(text));
  meta.appendChild(span);
}

function addError(text) {
  addMessage("error", text);
  scrollDown(true);
}

function renderConversation(c) {
  el.log.textContent = "";
  for (const m of c.messages || []) {
    const shown = addMessage(m.role === "user" ? "user" : "bot", m.text);
    if (m.role !== "user") shown.textEl.replaceWith(shown.textEl = richText(m.text));
    for (const n of m.notes || []) shown.body.append(memoryChip(n));
    if (m.role !== "user") addActions(shown);
  }
  showEmpty(!(c.messages || []).length);
  scrollDown(true);
}

// ---- conversations ----

// appendFade adds streamed text as its own span, which fades in (see
// .fade-in), so a reply flows onto the screen instead of jumping a word
// at a time. Saved replies are drawn whole, without it.
function appendFade(el, text) {
  const s = make("span", "fade-in");
  s.textContent = text;
  el.append(s);
}

// trimTail drops what re matches (trailing space or newlines) from the end
// of streamed text, span by span, without flattening the spans still
// fading in.
function trimTail(el, re) {
  for (let n = el.lastChild; n; n = el.lastChild) {
    n.textContent = n.textContent.replace(re, "");
    if (n.textContent) return;
    n.remove();
  }
}

// readEvents reads an NDJSON stream (a turn, the Leader's reply), calling
// fn with each event as it arrives. fn returns false to stop reading.
async function readEvents(res, fn) {
  const reader = res.body.getReader();
  const dec = new TextDecoder();
  let buf = "";
  for (;;) {
    const { value, done } = await reader.read();
    if (done) return;
    buf += dec.decode(value, { stream: true });
    let nl;
    while ((nl = buf.indexOf("\n")) >= 0) {
      const line = buf.slice(0, nl);
      buf = buf.slice(nl + 1);
      if (!line.trim()) continue;
      if (fn(JSON.parse(line)) === false) { reader.cancel(); return; }
    }
  }
}

async function api(path, opts) {
  const res = await fetch(path, opts);
  if (res.status === 401) { location.href = "/login"; throw new Error("signed out"); }
  if (opts?.method && opts.method !== "GET") markActive();
  return res;
}

// The hub's Sprite pauses about 30 s after its last request, and every
// poll is a request: a page that polled on a timer kept it up (and billed)
// for as long as it was open. So the page polls only while something is
// happening: a worker holds a ticket or a chat or is setting up, or for
// a short grace after the user (or the Leader) did something, long enough
// for the hub to hand out a ticket. Otherwise it stays quiet, and catches
// up when the tab is shown again.
let activeUntil = 0;
const ACTIVE_GRACE = 20000;
const wakers = [];
function onWake(f) { wakers.push(f); }
function markActive() {
  activeUntil = Date.now() + ACTIVE_GRACE;
  for (const f of wakers) f();
}
function busyNow() {
  return Date.now() < activeUntil ||
    (typeof workerList !== "undefined" && workerList.some((w) => w.ticket || w.chat || w.state === "setting up"));
}
document.addEventListener("visibilitychange", () => {
  if (document.visibilityState === "visible") markActive();
});

function group(updated) {
  const d = new Date(updated), now = new Date();
  const day = (x) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const diff = (day(now) - day(d)) / 86400000;
  if (diff < 1) return "Today";
  if (diff < 2) return "Yesterday";
  if (diff < 7) return "Previous 7 days";
  if (diff < 30) return "Previous 30 days";
  return "Older";
}

function renderList() {
  el.list.textContent = "";
  if (!conversations.length) {
    el.list.appendChild(make("div", "conv-empty", "No conversations yet."));
    return;
  }
  let last = "", shut = false;
  for (const c of conversations) {
    const g = group(c.updated);
    if (g !== last) {
      // Each day group folds on a click; the open conversation's never hides.
      shut = folded("group:" + g);
      const h = make("div", "group" + (shut ? " shut" : ""));
      h.append(g, icon("chevron"));
      h.setAttribute("role", "button");
      h.tabIndex = 0;
      h.setAttribute("aria-expanded", String(!shut));
      const k = "group:" + g;
      const flip = () => { setFolded(k, !folded(k)); renderList(); };
      h.addEventListener("click", flip);
      h.addEventListener("keydown", (e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); flip(); } });
      el.list.appendChild(h);
      last = g;
    }
    if (shut && c.id !== convId) continue;
    const row = make("div", "conv" + (c.id === convId ? " active" : ""));
    const a = make("a", "", c.title);
    a.href = "#/c/" + c.id;
    a.title = c.title;
    a.addEventListener("click", (e) => { e.preventDefault(); openConversation(c.id); });
    const del = make("button", "icon-btn del");
    del.title = "Delete conversation";
    del.setAttribute("aria-label", "Delete " + c.title);
    del.appendChild(icon("trash"));
    del.addEventListener("click", () => deleteConversation(c));
    row.append(a, del);
    el.list.appendChild(row);
  }
}

// folded and setFolded remember which sidebar lists are folded (a heading,
// a day group, a project's workers), per browser.
function folded(key) { return localStorage.getItem("fold:" + key) === "1"; }
function setFolded(key, on) { if (on) localStorage.setItem("fold:" + key, "1"); else localStorage.removeItem("fold:" + key); }

function renderFolds() {
  for (const b of document.querySelectorAll(".side-fold")) {
    const shut = folded(b.dataset.fold);
    b.setAttribute("aria-expanded", String(!shut));
    $(b.getAttribute("aria-controls")).classList.toggle("folded", shut);
  }
}
for (const b of document.querySelectorAll(".side-fold")) {
  b.addEventListener("click", () => { setFolded(b.dataset.fold, !folded(b.dataset.fold)); renderFolds(); });
}
renderFolds();

async function loadList() {
  try {
    const res = await api("/api/conversations");
    if (res.ok) conversations = await res.json();
  } catch (_) {}
  renderList();
  if (projectId || view) return; // a project's name is the title
  const cur = conversations.find((c) => c.id === convId);
  el.title.textContent = cur ? cur.title : "New conversation";
  document.title = (cur ? cur.title + " · " : "") + "Sprite Agent";
}

// go records a move to another place (a conversation, a project's tab, a
// worker) as a history entry, so Back and Forward step through them; the
// hashchange they fire runs route, which opens the place again and calls
// go with the address already there, a no-op. "" is a new conversation.
// replace is for a correction (an address that names nothing), which
// must not leave an entry that Back would land on and be corrected again.
function go(hash, replace) {
  if (location.hash === hash) return;
  history[replace ? "replaceState" : "pushState"](null, "", hash || location.pathname);
}

async function openConversation(id) {
  leaveProject();
  closeDrawer();
  if (id === convId && el.log.childElementCount) return;
  stopReply();
  convId = id;
  renderPlaceholder();
  go("#/c/" + id);
  renderList();
  el.log.textContent = "";
  try {
    const res = await api("/api/conversations/" + id);
    if (!res.ok) { newConversation(true); return; }
    const c = await res.json();
    if (convId !== id) return;
    el.title.textContent = c.title;
    document.title = c.title + " · Sprite Agent";
    renderConversation(c);
  } catch (e) {
    addError("Couldn't load that conversation.");
  }
}

function newConversation(replace) {
  leaveProject();
  closeDrawer();
  stopReply();
  convId = "";
  renderPlaceholder();
  go("", replace);
  el.log.textContent = "";
  showEmpty(true);
  el.title.textContent = "New conversation";
  document.title = "Sprite Agent";
  renderList();
  el.input.focus();
}

async function deleteConversation(c) {
  if (!confirm(`Delete "${c.title}"? This can't be undone.`)) return;
  await api("/api/conversations/" + c.id, { method: "DELETE" });
  if (c.id === convId) newConversation(true); // the deleted one leaves no entry to go back to
  loadList();
}

// ---- a turn ----

async function sendTurn(body, contentType, typed) {
  ensureAudio();
  stopReply();
  const id = turnId;
  const gen = turnAudio;
  const ctl = new AbortController();
  inflight = ctl;
  updateSend();
  setStatus("thinking", "Thinking");

  const user = addMessage("user", typed || "…");
  if (!typed) addMeta(user, "mic", "Spoken");
  const bot = addMessage("bot", "");
  const thinking = $("tpl-thinking").content.firstElementChild.cloneNode(true);
  bot.body.insertBefore(thinking, bot.textEl);
  scrollDown(true);

  let textEl = bot.textEl, chip = null, gotText = false;
  const sentAt = performance.now();
  let firstAudioAt = 0;

  const q = voiceQuery();
  q.set("c", convId);
  q.set("speak", agentMuted ? "0" : "1");
  try {
    const res = await api("/api/turn?" + q, {
      method: "POST",
      // The time zone lets "what time is it" and "weather today" mean here.
      headers: { "Content-Type": contentType, "X-Timezone": timezone },
      body,
      signal: ctl.signal,
    });
    if (!res.ok) {
      user.msg.remove(); bot.msg.remove();
      addError(res.status === 429 ? "Daily limit reached. Come back tomorrow." : "Server error " + res.status + ".");
      return;
    }
    await readEvents(res, (ev) => {
        if (id !== turnId) return false;
        switch (ev.type) {
          case "conversation":
            convId = ev.id;
            history.replaceState(null, "", "#/c/" + ev.id);
            if (typed) el.title.textContent = typed;
            renderPlaceholder();
            loadList();
            break;
          case "transcript":
            user.textEl.textContent = ev.text;
            break;
          case "empty":
            user.msg.remove(); bot.msg.remove();
            if (!el.log.childElementCount) showEmpty(true);
            return false;
          case "searching":
            thinking.remove();
            trimTail(textEl, /\s+$/);
            chip = make("div", "chip live");
            chip.append(icon("search"), document.createTextNode("Searching the web"));
            bot.body.insertBefore(chip, bot.body.querySelector(".meta"));
            // Text after the search goes below the chip.
            textEl = make("div", "text");
            bot.body.insertBefore(textEl, bot.body.querySelector(".meta"));
            setStatus("searching", "Searching");
            break;
          case "memory":
            bot.body.insertBefore(memoryChip(ev.text), bot.body.querySelector(".meta"));
            loadMemory();
            break;
          case "delta": {
            thinking.remove();
            if (chip) { chip.classList.remove("live"); chip.lastChild.textContent = "Searched the web"; }
            // A block starts after a search with a newline; it is not shown.
            const t = textEl.textContent === "" ? ev.text.replace(/^\s+/, "") : ev.text;
            if (t) appendFade(textEl, t);
            gotText = true;
            if (!speaking()) setStatus("thinking", "Writing");
            scrollDown();
            break;
          }
          case "audio":
            if (!firstAudioAt) firstAudioAt = performance.now();
            if (gen === turnAudio) play(ev.audio);
            break;
          case "error":
            addError(ev.text);
            break;
          case "done": {
            const t = ev.timings || {};
            const sec = (ms) => (ms / 1000).toFixed(2) + " s";
            const parts = [];
            if (t.stt != null) parts.push("speech to text " + sec(t.stt));
            if (t.llm_first_text != null) parts.push("first text " + sec(t.llm_first_text));
            if (firstAudioAt) parts.push("first audio " + sec(firstAudioAt - sentAt));
            if (parts.length) addMeta(bot, null, parts.join(" · "), "timings");
            addActions(bot);
            loadList();
            break;
          }
        }
    });
  } catch (e) {
    if (e.name !== "AbortError") addError("Connection lost: " + e.message);
  } finally {
    thinking.remove();
    for (const t of bot.body.querySelectorAll(".text")) trimTail(t, /\n+$/);
    // Streamed as plain text (Markdown arrives in pieces); drawn as
    // Markdown once whole.
    for (const t of bot.body.querySelectorAll(":scope > .text")) if (t.textContent) t.replaceWith(richText(t.textContent));
    if (id !== turnId) {
      // Interrupted: what was written stays on screen, marked, but is not
      // saved, so it will not come back when the conversation is reopened.
      if (!gotText) bot.msg.remove();
      else addMeta(bot, null, "Stopped");
      if (user.textEl.textContent === "…") user.msg.remove();
    }
    if (inflight === ctl) inflight = null;
    updateSend();
    if (id === turnId && !speaking()) idleStatus();
  }
}

// ---- composer ----

function autosize() {
  el.input.style.height = "auto";
  el.input.style.height = Math.min(el.input.scrollHeight, 200) + "px";
}

function updateSend() {
  // Stop while a reply is streaming or still being spoken: the text can be
  // done well before the voice is.
  const busy = !!inflight || sources.length > 0;
  setIcon(el.send, busy ? "stop" : "send");
  el.send.setAttribute("aria-label", busy ? "Stop" : "Send");
  el.send.title = busy ? "Stop the reply (Esc)" : "Send";
  el.send.disabled = !busy && !el.input.value.trim();
}

function submitText() {
  const text = el.input.value.trim();
  if (!text) return;
  el.input.value = "";
  autosize();
  if (runSlash(text)) { updateSend(); return; }
  if (projectId) { updateSend(); projectSay(text); return; }
  if (view === "worker") { updateSend(); workerSay(text); return; }
  sendTurn(text, "text/plain; charset=utf-8", text);
}

el.composer.addEventListener("submit", (e) => {
  e.preventDefault();
  if (inflight || sources.length) { stopReply(); idleStatus(); return; }
  submitText();
});
el.input.addEventListener("input", () => { autosize(); updateSend(); showSlash(true); });
el.input.addEventListener("keydown", (e) => {
  if (slashKey(e)) return;
  if (e.key === "Enter" && !e.shiftKey && !e.isComposing) {
    e.preventDefault();
    submitText();
  }
});
for (const b of document.querySelectorAll(".suggestion")) {
  b.addEventListener("click", () => sendTurn(b.textContent, "text/plain; charset=utf-8", b.textContent));
}

// ---- voice ----

async function startVoice() {
  // Browsers hide the microphone API on plain http (except localhost).
  if (!window.isSecureContext || !navigator.mediaDevices) {
    addError("The microphone needs HTTPS. Open this page over https:// (or on localhost).");
    return;
  }
  if (!window.vad) { addError("The voice library has not loaded yet. Try again in a moment."); return; }
  el.voice.classList.add("busy");
  setStatus("thinking", "Starting the mic");
  try {
    ensureAudio();
    micVad = await vad.MicVAD.new({
      model: "v5",
      baseAssetPath: VAD_BASE,
      onnxWASMBasePath: ORT_BASE,
      audioContext: ctx,
      // Echo cancellation keeps the reply out of the mic when it can; "talk
      // over it" in settings covers what it misses.
      getStream: () => navigator.mediaDevices.getUserMedia({
        audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true, autoGainControl: true },
      }),
      positiveSpeechThreshold: 0.5,
      negativeSpeechThreshold: 0.35,
      // How long a pause ends the turn. Shorter answers sooner but cuts off
      // people who pause mid-thought; vad-web's default is 1400 ms.
      redemptionMs: 800,
      preSpeechPadMs: 300,
      minSpeechMs: 250,
      onSpeechRealStart: () => {
        if (micMuted) return;
        if (speaking() || inflight) {
          if (!el.interrupt.checked) return;
          stopReply();
        }
        setStatus("hearing", "Hearing you");
      },
      onSpeechEnd: (samples) => {
        if (micMuted) return;
        // Without "talk over it", speech during a reply is most likely the
        // reply itself coming back through the mic (the echo loop).
        if ((speaking() || inflight) && !el.interrupt.checked) return;
        // In a project, speech goes to its Leader (projects.js).
        if (projectId) { projectVoice(vad.utils.encodeWAV(samples, 1, 16000, 1, 16)); return; }
        // On a worker's page, to that worker (workers.js).
        if (view === "worker") { workerVoice(vad.utils.encodeWAV(samples, 1, 16000, 1, 16)); return; }
        sendTurn(vad.utils.encodeWAV(samples, 1, 16000, 1, 16), "audio/wav");
      },
      onVADMisfire: () => idleStatus(),
    });
    micVad.start();
    voiceOn = true;
    micMuted = false;
  } catch (e) {
    console.error(e);
    addError("Microphone failed: " + e.message);
    micVad = null;
  } finally {
    el.voice.classList.remove("busy");
    renderVoice();
    idleStatus();
  }
}

async function stopVoice() {
  voiceOn = false;
  micMuted = false;
  if (micVad) { const v = micVad; micVad = null; await v.destroy(); }
  renderVoice();
  idleStatus();
}

function toggleMicMute() {
  if (!micVad) return;
  micMuted = !micMuted;
  // pause() stops the VAD hearing anything; the stream stays open so
  // unmuting is instant.
  if (micMuted) micVad.pause(); else micVad.start();
  renderVoice();
  idleStatus();
}

function toggleAgentMute() {
  agentMuted = !agentMuted;
  localStorage.setItem("agentMuted", agentMuted ? "1" : "0");
  if (agentMuted) silence();
  renderVoice();
  idleStatus();
}

function renderVoice() {
  el.voice.setAttribute("aria-pressed", String(voiceOn));
  // Icon only: filled (accent) while the microphone is on.
  el.voice.title = voiceOn ? "Turn off the microphone" : "Talk instead of typing";
  el.voice.setAttribute("aria-label", el.voice.title);
  el.muteMic.hidden = !voiceOn;
  el.muteMic.setAttribute("aria-pressed", String(micMuted));
  setIcon(el.muteMic, micMuted ? "mic-off" : "mic");
  el.muteMic.title = micMuted ? "Unmute my microphone" : "Mute my microphone";
  el.muteAgent.setAttribute("aria-pressed", String(agentMuted));
  setIcon(el.muteAgent, agentMuted ? "speaker-off" : "speaker");
  el.muteAgent.title = agentMuted ? "Unmute the agent (replies are spoken)" : "Mute the agent (replies are text only)";
  renderPlaceholder();
}

function renderPlaceholder() {
  el.input.placeholder = projectId ? "Tell the Leader what to build"
    : view === "worker" ? "Message " + (el.title.textContent || "the worker") : convId ? "Write a message..." : "How can I help?";
}

el.voice.addEventListener("click", () => (voiceOn ? stopVoice() : startVoice()));
el.muteMic.addEventListener("click", toggleMicMute);
el.muteAgent.addEventListener("click", toggleAgentMute);

// ---- settings, drawer ----

function toggleSettings(open) {
  const on = open ?? el.settingsMenu.hidden;
  el.settingsMenu.hidden = !on;
  el.settings.setAttribute("aria-expanded", String(on));
  if (on) loadBackup();
}

// The Tigris backup's state, read each time Settings opens. Hidden when the
// server has no bucket (local runs).
async function loadBackup() {
  const box = $("backup"), text = $("backup-text");
  let st;
  try {
    const r = await fetch("/api/mirror");
    if (!r.ok) return;
    st = await r.json();
  } catch { return; }
  box.hidden = !st.on;
  if (!st.on) return;
  const ago = (t) => {
    const s = Math.max(0, Math.round((Date.now() - Date.parse(t)) / 1000));
    if (s < 60) return s <= 1 ? "just now" : s + " seconds ago";
    if (s < 3600) return Math.round(s / 60) + " min ago";
    return Math.round(s / 3600) + " h ago";
  };
  if (st.failing) text.textContent = `Can't reach Tigris right now; ${st.pending} waiting, retrying. Everything is safe on the server.`;
  else if (st.pending) text.textContent = `Saving ${st.pending} to Tigris…`;
  else if (st.synced) text.textContent = `Conversations and memory copied to Tigris object storage, ${ago(st.synced)}.`;
  else text.textContent = "Conversations and memory are copied to Tigris object storage.";
}
el.settings.addEventListener("click", (e) => { e.stopPropagation(); toggleSettings(); });
el.settingsMenu.addEventListener("click", (e) => e.stopPropagation());
document.addEventListener("click", () => toggleSettings(false));
document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  toggleSettings(false); closeDrawer();
  if (inflight || sources.length) { stopReply(); idleStatus(); }
});

function bindSwitch(box, key, apply) {
  box.checked = localStorage.getItem(key) === "1";
  apply && apply(box.checked);
  box.addEventListener("change", () => { localStorage.setItem(key, box.checked ? "1" : "0"); apply && apply(box.checked); });
}
bindSwitch(el.interrupt, "interrupt");
bindSwitch(el.showTimings, "showTimings", (on) => document.body.classList.toggle("timings-on", on));

// Voice speed: the slider starts at what was picked here, or at the
// server's default once /api/me says what that is.
function showSpeed() { el.speedOut.textContent = Number(el.speed.value).toFixed(2) + "×"; }
function initSpeed(serverDefault) {
  el.speed.value = localStorage.getItem("speed") || serverDefault || "1";
  showSpeed();
}
el.speed.addEventListener("input", showSpeed);
el.speed.addEventListener("change", () => localStorage.setItem("speed", el.speed.value));
initSpeed();

// Voice picker: filled from /api/me. Picking one saves it and plays a
// sample in it, at the chosen speed.
function initVoices(list, serverDefault) {
  el.voicePick.textContent = "";
  for (const v of list || []) {
    const o = make("option", "", `${v.name} · ${v.accent}, ${v.about}`);
    o.value = v.id;
    el.voicePick.appendChild(o);
  }
  el.voicePick.value = localStorage.getItem("voice") || serverDefault || "";
}
el.voicePick.addEventListener("change", () => {
  localStorage.setItem("voice", el.voicePick.value);
  const name = el.voicePick.selectedOptions[0].textContent.split(" · ")[0];
  readAloud(`Hi, I'm ${name}. This is how I'll sound.`);
});
el.speed.addEventListener("change", () => {
  readAloud("This is how fast I'll talk.");
});

function closeDrawer() {
  document.body.classList.remove("drawer-open");
  el.scrim.hidden = true;
  el.menu.setAttribute("aria-expanded", "false");
}
el.menu.addEventListener("click", () => {
  document.body.classList.add("drawer-open");
  el.scrim.hidden = false;
  el.menu.setAttribute("aria-expanded", "true");
});
el.scrim.addEventListener("click", closeDrawer);
el.newChat.addEventListener("click", () => newConversation());

// ---- memory ----

// memoryChip shows a fact the agent saved or forgot under its reply. A click
// opens the Memory panel.
function memoryChip(text) {
  const m = make("button", "chip memory");
  m.type = "button";
  m.title = "Open Memory";
  m.append(icon("memory"), document.createTextNode(text));
  m.addEventListener("click", openMemory);
  return m;
}

async function loadMemory() {
  let ms = [];
  try { ms = await (await api("/api/memory")).json(); } catch (_) { return; }
  el.memoryCount.textContent = ms.length ? String(ms.length) : "";
  el.memoryList.replaceChildren();
  // Newest first.
  for (const m of ms.slice().reverse()) {
    const li = make("li");
    const fact = make("div", "fact", m.text);
    const when = make("time", "", new Date(m.created).toLocaleDateString(undefined, { month: "short", day: "numeric", year: "numeric" }));
    fact.append(when);
    const del = make("button", "icon-btn");
    del.type = "button";
    del.title = "Forget this";
    del.setAttribute("aria-label", "Forget: " + m.text);
    del.append(icon("trash"));
    del.addEventListener("click", async () => {
      await api("/api/memory/" + encodeURIComponent(m.id), { method: "DELETE" });
      loadMemory();
    });
    li.append(fact, del);
    el.memoryList.append(li);
  }
  el.memoryEmpty.hidden = ms.length > 0;
}

function openMemory() {
  closeDrawer();
  el.memoryError.hidden = true;
  loadMemory();
  el.memory.showModal();
}

el.openMemory.addEventListener("click", openMemory);
$("memory-close").addEventListener("click", () => el.memory.close());
// A click on the backdrop (outside the panel) closes it.
el.memory.addEventListener("click", (e) => { if (e.target === el.memory) el.memory.close(); });
el.memoryAdd.addEventListener("submit", async (e) => {
  e.preventDefault();
  const text = el.memoryInput.value.trim();
  if (!text) return;
  const res = await api("/api/memory", { method: "POST", headers: { "Content-Type": "text/plain" }, body: text });
  el.memoryError.hidden = res.ok;
  if (!res.ok) { el.memoryError.textContent = (await res.text()).trim(); return; }
  el.memoryInput.value = "";
  loadMemory();
});
$("memory-clear").addEventListener("click", async () => {
  if (!confirm("Forget everything I remember about you?")) return;
  await api("/api/memory", { method: "DELETE" });
  loadMemory();
});

// ---- start ----

// init waits for DOMContentLoaded, which comes after every deferred script
// has run: projects.js (loaded after this file) declares projectId and the
// functions init and renderPlaceholder call, so running earlier throws.
async function init() {
  renderVoice();
  updateSend();
  try {
    const me = await (await api("/api/me")).json();
    el.who.textContent = me.name;
    el.avatar.textContent = (me.name || "?").slice(0, 1);
    initSpeed(me.speed);
    initVoices(me.voices, me.voice);
  } catch (_) {}
  await loadList();
  loadMemory();
  route();
  // The page's own moves push history entries (go), which fire nothing;
  // this is for Back and Forward, a pasted link and an edited address.
  addEventListener("hashchange", route);
  if (matchMedia("(min-width: 821px)").matches) el.input.focus();
}

// route opens what the address names: #/c/<id> a conversation, #/p/...
// a project (projects.js), anything else a new conversation.
function route() {
  const m = location.hash.match(/^#\/c\/([0-9a-f]{16})$/);
  if (location.hash === "#/p/new") newProject();
  else if (openProjectFromHash()) {}
  else if (openWorkerFromHash()) {}
  else if (m && conversations.some((c) => c.id === m[1])) openConversation(m[1]);
  else if (convId || projectId || view) newConversation(true);
  else showEmpty(true);
}
document.addEventListener("DOMContentLoaded", init);
