// The page is the microphone and the speaker. Silero VAD (vad-web) decides
// when the user has finished speaking; the clip goes to /api/turn as a WAV,
// and the reply streams back as NDJSON, one sentence and its audio per line.
"use strict";

const VAD_BASE = "https://cdn.jsdelivr.net/npm/@ricky0123/vad-web@0.0.31/dist/";
const ORT_BASE = "https://cdn.jsdelivr.net/npm/onnxruntime-web@1.22.0/dist/";

const $ = (id) => document.getElementById(id);
const logEl = $("log"), statusEl = $("status"), startBtn = $("start"),
  resetBtn = $("reset"), interruptBox = $("interrupt"), timingsEl = $("timings");

let ctx = null;          // one AudioContext for the VAD and playback (Safari limits them)
let micVad = null;
let listening = false;
let inflight = null;     // AbortController of the turn being answered
let sources = [];        // playing or scheduled audio
let playUntil = 0;       // ctx time when scheduled audio ends
let decodeChain = Promise.resolve();
let turnId = 0;

function setStatus(text, cls) {
  statusEl.textContent = text;
  statusEl.className = "status " + cls;
}

function bubble(who, text) {
  const el = document.createElement("div");
  el.className = "bubble " + who;
  el.textContent = text;
  logEl.appendChild(el);
  el.scrollIntoView({ block: "end", behavior: "smooth" });
  return el;
}

function speaking() {
  return ctx && ctx.currentTime < playUntil;
}

// stopReply cancels the turn in flight and silences anything playing. The
// server sees the aborted request and stops writing and synthesizing.
function stopReply() {
  turnId++;
  if (inflight) { inflight.abort(); inflight = null; }
  for (const s of sources) { try { s.stop(); } catch (_) {} }
  sources = [];
  playUntil = 0;
  decodeChain = Promise.resolve();
}

function play(b64, mime, id) {
  const bytes = Uint8Array.from(atob(b64), (c) => c.charCodeAt(0));
  // Decode in order, so sentence two cannot start before sentence one.
  decodeChain = decodeChain.then(async () => {
    if (id !== turnId) return;
    const buf = await ctx.decodeAudioData(bytes.buffer);
    if (id !== turnId) return;
    const src = ctx.createBufferSource();
    src.buffer = buf;
    src.connect(ctx.destination);
    const at = Math.max(ctx.currentTime + 0.02, playUntil);
    src.start(at);
    playUntil = at + buf.duration;
    sources.push(src);
    src.onended = () => {
      sources = sources.filter((s) => s !== src);
      if (!speaking() && !inflight && listening) setStatus("Listening", "listening");
    };
    setStatus("Speaking", "speaking");
  }).catch((e) => console.warn("decode", e));
}

async function sendTurn(samples) {
  stopReply();
  const id = turnId;
  const wav = vad.utils.encodeWAV(samples, 1, 16000, 1, 16);
  const ctl = new AbortController();
  inflight = ctl;
  setStatus("Thinking", "thinking");
  const userBubble = bubble("user", "…");
  let botBubble = null;
  const sentAt = performance.now();
  let firstAudioAt = 0;

  try {
    const res = await fetch("/api/turn", {
      method: "POST",
      // The time zone lets "what time is it" and "weather today" mean here.
      headers: { "Content-Type": "audio/wav", "X-Timezone": Intl.DateTimeFormat().resolvedOptions().timeZone || "" },
      body: wav,
      signal: ctl.signal,
    });
    if (res.status === 401) { location.href = "/login"; return; }
    if (!res.ok) {
      userBubble.remove();
      bubble("error", res.status === 429 ? "Daily limit reached. Come back tomorrow." : "Server error " + res.status);
      return;
    }
    const reader = res.body.getReader();
    const dec = new TextDecoder();
    let buf = "";
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      buf += dec.decode(value, { stream: true });
      let nl;
      while ((nl = buf.indexOf("\n")) >= 0) {
        const line = buf.slice(0, nl);
        buf = buf.slice(nl + 1);
        if (!line.trim()) continue;
        const ev = JSON.parse(line);
        if (id !== turnId) return;
        switch (ev.type) {
          case "transcript":
            userBubble.textContent = ev.text;
            break;
          case "empty":
            userBubble.remove();
            break;
          case "sentence":
            if (!botBubble) botBubble = bubble("bot", ev.text);
            else botBubble.textContent += " " + ev.text;
            if (ev.audio) {
              if (!firstAudioAt) firstAudioAt = performance.now();
              play(ev.audio, ev.mime, id);
            }
            break;
          case "error":
            bubble("error", ev.text);
            break;
          case "done": {
            const t = ev.timings || {};
            const client = firstAudioAt ? Math.round(firstAudioAt - sentAt) : "-";
            timingsEl.textContent =
              `stt ${t.stt} ms, first text ${t.llm_first_text ?? "-"} ms, first audio ${t.first_audio ?? "-"} ms (server), ${client} ms (here)`;
            break;
          }
        }
      }
    }
  } catch (e) {
    if (e.name !== "AbortError") bubble("error", "Connection lost: " + e.message);
  } finally {
    if (inflight === ctl) inflight = null;
    if (id === turnId && !speaking() && listening) setStatus("Listening", "listening");
  }
}

async function start() {
  // Browsers hide the microphone API on plain http (except localhost).
  if (!window.isSecureContext || !navigator.mediaDevices) {
    setStatus("The microphone needs HTTPS. Open this page over https:// (or on localhost).", "error");
    return;
  }
  startBtn.disabled = true;
  setStatus("Starting the microphone…", "thinking");
  try {
    // Created inside the tap: iOS only lets audio play and the mic open
    // from a user gesture.
    ctx = ctx || new AudioContext();
    await ctx.resume();
    micVad = await vad.MicVAD.new({
      model: "v5",
      baseAssetPath: VAD_BASE,
      onnxWASMBasePath: ORT_BASE,
      audioContext: ctx,
      // Echo cancellation keeps the reply out of the mic when it can; the
      // "talk over it" switch below covers what it misses.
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
        if (speaking() || inflight) {
          if (!interruptBox.checked) return;
          stopReply();
        }
        setStatus("Hearing you", "hearing");
      },
      onSpeechEnd: (samples) => {
        // Without "talk over it", speech during a reply is most likely the
        // reply itself coming back through the mic (the echo loop).
        if ((speaking() || inflight) && !interruptBox.checked) return;
        sendTurn(samples);
      },
      onVADMisfire: () => {
        if (!speaking() && !inflight) setStatus("Listening", "listening");
      },
    });
    micVad.start();
    listening = true;
    setStatus("Listening", "listening");
    startBtn.textContent = "Stop";
  } catch (e) {
    console.error(e);
    setStatus("Microphone failed: " + e.message, "error");
  } finally {
    startBtn.disabled = false;
  }
}

async function stop() {
  stopReply();
  listening = false;
  if (micVad) { await micVad.destroy(); micVad = null; }
  startBtn.textContent = "Start";
  setStatus("Stopped. Tap Start to talk again.", "idle");
}

startBtn.addEventListener("click", () => (listening ? stop() : start()));
resetBtn.addEventListener("click", async () => {
  stopReply();
  await fetch("/api/reset", { method: "POST" });
  logEl.textContent = "";
  timingsEl.textContent = "";
});
interruptBox.checked = localStorage.getItem("interrupt") === "1";
interruptBox.addEventListener("change", () => localStorage.setItem("interrupt", interruptBox.checked ? "1" : "0"));
