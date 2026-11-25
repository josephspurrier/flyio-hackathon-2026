// Settings: a page in the main view at #/settings/<tab>, opened from the
// name at the bottom of the sidebar. Profile (display name, time zone),
// Appearance (theme and color), Voice (voice, speed, talking over), Model
// (conversations' model and effort), Prompts (the four system prompts) and
// Usage (turns, tokens, estimated cost, daily limits). All but Usage's
// numbers are one JSON object on the server (settings.go), always sent
// whole: GET and POST /api/settings. Memory (#/memory, opened from the
// sidebar) uses the same page without the tabs; app.js fills its list.
"use strict";

const st = {
  page: $("settings-page"), nav: $("settings-nav"), error: $("settings-error"), me: $("open-settings"),
  name: $("st-name"), tz: $("st-tz"), theme: document.querySelector(".st-theme"),
  swatches: $("st-swatches"), prompts: $("st-prompt-list"),
};
const ST_TABS = ["profile", "appearance", "voice", "model", "prompts", "usage"];
const MODELS = [
  ["claude-haiku-5-5", "Haiku 5.5", "Fastest: about 2 s to the first word spoken. The cheapest."],
  ["claude-sonnet-5-5", "Sonnet 5.5", "The balance of speed and care."],
  ["claude-opus-5-5", "Opus 5.5", "The most capable, and the slowest: about 5 s to the first word at low effort."],
];
const ACCENTS = [["#6d4aff", "Purple"], ["#2563eb", "Blue"], ["#0891b2", "Cyan"], ["#0d9488", "Teal"],
  ["#16a34a", "Green"], ["#ca8a04", "Gold"], ["#ea580c", "Orange"], ["#dc2626", "Red"],
  ["#db2777", "Pink"], ["#475569", "Slate"]];
const PROMPTS = [
  ["chat", "Conversations", "The home screen's chats, typed or spoken. Each turn also gets the time where you are, your name and your memories."],
  ["leader", "Leader", "Each project's Leader. Each round also gets the project's board as it is then. Its tools (tickets, decisions, starting workers) stay the same."],
  ["ticket", "Worker on a ticket", "A worker doing a ticket. Its first message is the ticket itself, with the project's description and any review notes."],
  ["worker_chat", "Worker chat", "Talking to a worker on its page. Each message also says the worker's project and folder."],
];
let stData = null;      // {settings, login, defaults}
let stTab = "";

// loadSettings runs at start (app.js init) for the name and the theme, so
// a change made on another device shows here.
async function loadSettings() {
  try { stData = await (await api("/api/settings")).json(); } catch (_) { return; }
  showName();
  rememberAppearance();
  moveVoiceFromDevice();
  showPick();
  if (view === "settings") renderSettings();
}

function stSettings() { return stData.settings; }

function showName() {
  const n = stSettings().name || stData.login;
  el.who.textContent = n;
  el.avatar.textContent = (n || "?").slice(0, 1);
}

function rememberAppearance() {
  const a = { theme: stSettings().theme || "", accent: stSettings().accent || "" };
  localStorage.setItem("appearance", JSON.stringify(a));
  applyAppearance(a);
}

// saveSettings sends the whole object with change applied, and shows
// "Saved" (or the error) in where.
async function saveSettings(change, where) {
  const next = structuredClone(stSettings());
  change(next);
  next.prompts ||= {};
  const say = (t, bad) => { if (where) { where.textContent = t; where.style.color = bad ? "var(--err)" : ""; } };
  say("Saving...");
  const res = await api("/api/settings", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(next) });
  if (!res.ok) { say((await res.text()).trim() || "Couldn't save.", true); return false; }
  stData.settings = await res.json();
  say("Saved.");
  return true;
}

// ---- entering and leaving ----

function openSettingsFromHash() {
  if (location.hash === "#/memory") { openSettings("memory"); return true; }
  const m = location.hash.match(/^#\/settings(?:\/(\w+))?$/);
  if (m) openSettings(ST_TABS.includes(m[1]) ? m[1] : "profile");
  return !!m;
}

function openSettings(tab) {
  if (view !== "settings") {
    leaveProject();
    stopReply();
    convId = "";
    renderList();
    el.log.textContent = "";
  }
  closeDrawer();
  view = "settings";
  stTab = tab;
  const memory = tab === "memory";
  go(memory ? "#/memory" : "#/settings/" + tab);
  showView();
  el.title.textContent = memory ? "Memory" : "Settings";
  document.title = (memory ? "Memory" : "Settings") + " · Sprite Agent";
  (memory ? el.openMemory : st.me).setAttribute("aria-current", "page");
  (memory ? st.me : el.openMemory).removeAttribute("aria-current");
  for (const a of st.nav.querySelectorAll("a")) {
    if (a.dataset.tab === tab) a.setAttribute("aria-current", "page"); else a.removeAttribute("aria-current");
  }
  for (const t of [...ST_TABS, "memory"]) $("st-" + t).hidden = t !== tab;
  st.error.hidden = true;
  if (memory) { el.memoryError.hidden = true; loadMemory(); }
  if (tab === "usage") loadUsage();
  if (stData) renderSettings();
  else loadSettings();
}

// leaveSettings is called by leaveProject, like leaveWorker.
function leaveSettings() {
  stTab = "";
  st.me.removeAttribute("aria-current");
  el.openMemory.removeAttribute("aria-current");
}

function renderSettings() {
  if (stTab === "profile") renderProfile();
  if (stTab === "appearance") renderAppearance();
  if (stTab === "voice") renderVoiceTab();
  if (stTab === "model") renderModel();
  if (stTab === "prompts") renderPrompts();
  if (stTab === "usage") renderLimits();
}

// ---- Profile ----

let zones = null;
function renderProfile() {
  const s = stSettings();
  if (document.activeElement !== st.name) st.name.value = s.name || "";
  st.name.placeholder = stData.login;
  if (!zones) {
    zones = Intl.supportedValuesOf ? Intl.supportedValuesOf("timeZone") : [];
    const auto = make("option", "", "Automatic (this browser: " + (timezone || "unknown") + ")");
    auto.value = "";
    st.tz.append(auto, ...zones.map((z) => { const o = make("option", "", z.replace(/_/g, " ")); o.value = z; return o; }));
  }
  // A zone saved from a browser that lists it under another name still shows.
  if (s.timezone && !zones.includes(s.timezone)) {
    const o = make("option", "", s.timezone);
    o.value = s.timezone;
    st.tz.append(o);
    zones.push(s.timezone);
  }
  st.tz.value = s.timezone || "";
}

const profileSaved = $("st-profile").querySelector(".st-saved");
st.name.addEventListener("change", async () => {
  if (await saveSettings((s) => { s.name = st.name.value.trim(); }, profileSaved)) showName();
});
st.name.addEventListener("keydown", (e) => { if (e.key === "Enter") st.name.blur(); });
st.tz.addEventListener("change", () => saveSettings((s) => { s.timezone = st.tz.value; }, profileSaved));

// ---- Appearance ----

function renderAppearance() {
  const s = stSettings();
  for (const b of st.theme.querySelectorAll("button")) b.setAttribute("aria-checked", String(b.dataset.theme === (s.theme || "")));
  const accent = s.accent || ACCENTS[0][0];
  st.swatches.replaceChildren();
  let matched = false;
  for (const [c, label] of ACCENTS) {
    const b = make("button", "swatch");
    b.type = "button";
    b.setAttribute("role", "radio");
    b.title = label;
    b.setAttribute("aria-label", label);
    b.style.setProperty("--c", c);
    const on = c === accent;
    matched ||= on;
    b.setAttribute("aria-checked", String(on));
    b.addEventListener("click", () => setAccent(c === ACCENTS[0][0] ? "" : c));
    st.swatches.append(b);
  }
  // Any other color, from the system picker.
  const custom = make("label", "swatch custom");
  custom.title = "Another color";
  custom.setAttribute("aria-checked", String(!matched));
  if (!matched) custom.style.background = accent;
  const pick = make("input");
  pick.type = "color";
  pick.value = accent;
  pick.setAttribute("aria-label", "Another color");
  // input previews as the picker moves; change saves once it closes.
  pick.addEventListener("input", () => applyAppearance({ theme: s.theme || "", accent: pick.value }));
  pick.addEventListener("change", () => setAccent(pick.value));
  custom.append(pick);
  st.swatches.append(custom);
}

const appearanceSaved = $("st-appearance").querySelector(".st-saved");
async function setAccent(c) {
  applyAppearance({ theme: stSettings().theme || "", accent: c });
  await saveSettings((s) => { s.accent = c; }, appearanceSaved);
  rememberAppearance();
  renderAppearance();
}
for (const b of st.theme.querySelectorAll("button")) {
  b.addEventListener("click", async () => {
    applyAppearance({ theme: b.dataset.theme, accent: stSettings().accent || "" });
    await saveSettings((s) => { s.theme = b.dataset.theme; }, appearanceSaved);
    rememberAppearance();
    renderAppearance();
  });
}

// ---- Prompts ----

// Built once per visit to the tab, so a half-written edit survives a
// loadSettings in the background.
function renderPrompts() {
  if (st.prompts.childElementCount) return;
  for (const [key, title, about] of PROMPTS) {
    const box = make("section", "st-prompt");
    const head = make("header");
    const tag = make("span", "tag");
    head.append(make("h3", "", title), tag);
    const ta = make("textarea");
    ta.id = "st-prompt-" + key;
    ta.spellcheck = false;
    ta.setAttribute("aria-label", title + " system prompt");
    const save = make("button", "btn primary", "Save");
    save.type = "button";
    const reset = make("button", "btn", "Reset to built-in");
    reset.type = "button";
    const saved = make("p", "st-saved");
    saved.setAttribute("aria-live", "polite");
    const foot = make("footer");
    foot.append(save, reset, saved);
    box.append(head, make("p", "", about), ta, foot);
    st.prompts.append(box);

    const def = stData.defaults[key].trim();
    const show = () => {
      const mine = stSettings().prompts?.[key] || "";
      ta.value = mine || def;
      tag.textContent = mine ? "Edited" : "Built-in";
      tag.classList.toggle("edited", !!mine);
      sync();
    };
    const sync = () => {
      const now = ta.value.trim();
      save.disabled = now === ((stSettings().prompts?.[key]) || def);
      reset.disabled = !stSettings().prompts?.[key] && now === def;
    };
    ta.addEventListener("input", sync);
    save.addEventListener("click", async () => {
      if (await saveSettings((s) => { s.prompts[key] = ta.value; }, saved)) show();
    });
    reset.addEventListener("click", async () => {
      if (!confirm("Put the built-in " + title + " prompt back? Your version is lost.")) return;
      if (await saveSettings((s) => { s.prompts[key] = ""; }, saved)) show();
    });
    show();
  }
}

// ---- Voice ----

const vc = { pick: $("voice-pick"), speed: $("speed"), out: $("speed-out"), saved: $("st-voice").querySelector(".st-saved") };

// moveVoiceFromDevice: the voice and speed used to be kept per browser.
// The first load after that saves them to the account, once.
async function moveVoiceFromDevice() {
  const v = localStorage.getItem("voice"), sp = localStorage.getItem("speed");
  if (!v && !sp) return;
  const s = stSettings();
  if (!s.voice && !s.speed) await saveSettings((n) => { if (v) n.voice = v; if (sp) n.speed = sp; });
  localStorage.removeItem("voice");
  localStorage.removeItem("speed");
}

function showSpeed() { vc.out.textContent = Number(vc.speed.value).toFixed(2) + "×"; }

function renderVoiceTab() {
  const s = stSettings();
  if (!vc.pick.childElementCount) {
    for (const v of stData.voices || []) {
      const o = make("option", "", `${v.name} · ${v.accent}, ${v.about}`);
      o.value = v.id;
      vc.pick.append(o);
    }
  }
  vc.pick.value = s.voice || stData.voice;
  vc.speed.value = s.speed || stData.speed || "1";
  showSpeed();
}

// Changes save without playing anything; the Play button reads a sample
// with what is saved, so it waits for a save still in flight.
vc.saving = Promise.resolve();
vc.pick.addEventListener("change", () => {
  const id = vc.pick.value;
  vc.saving = saveSettings((s) => { s.voice = id === stData.voice ? "" : id; }, vc.saved);
});
vc.speed.addEventListener("input", showSpeed);
vc.speed.addEventListener("change", () => {
  const v = vc.speed.value;
  vc.saving = saveSettings((s) => { s.speed = Number(v) === Number(stData.speed) ? "" : v; }, vc.saved);
});
vc.play = $("voice-play");
vc.play.addEventListener("click", async () => {
  // readAloud turns the button into a stop button until the sample ends.
  if (readingBtn === vc.play) { silence(); idleStatus(); return; }
  await vc.saving;
  const name = vc.pick.selectedOptions[0]?.textContent.split(" · ")[0] || "your voice";
  readAloud(`Hi, I'm ${name}. This is how I'll sound, and how fast I'll talk.`, vc.play);
});

// ---- Model ----

const md = { list: $("st-models"), effort: document.querySelector(".st-effort"), saved: $("st-model").querySelector(".st-saved") };

function modelName(id) { return (MODELS.find((m) => m[0] === id) || [id, id])[1]; }

function choice(cls, on, title, about, click) {
  const b = make("button", cls);
  b.type = "button";
  b.setAttribute("role", "radio");
  b.setAttribute("aria-checked", String(on));
  b.append(make("strong", "", title));
  if (about) b.append(make("small", "", about));
  b.addEventListener("click", click);
  return b;
}

function renderModel() {
  const s = stSettings();
  md.list.replaceChildren(
    choice("st-choice", !s.model, "Hub default: " + modelName(stData.model), "Whatever the hub runs, now and later.", () => setModel({ model: "" })),
    ...MODELS.map(([id, name, about]) => choice("st-choice", s.model === id, name, about, () => setModel({ model: id }))));
  md.effort.replaceChildren(
    ...[["", "Default (" + stData.effort + ")"], ["low", "Low"], ["medium", "Medium"], ["high", "High"]].map(([e, label]) => {
      const b = make("button", "", label);
      b.type = "button";
      b.setAttribute("role", "radio");
      b.setAttribute("aria-checked", String((s.effort || "") === e));
      b.addEventListener("click", () => setModel({ effort: e }));
      return b;
    }));
}

async function setModel(change) {
  await saveSettings((s) => Object.assign(s, change), md.saved);
  renderModel();
}

// ---- Usage ----

const us = {
  turns: $("us-turns"), turnsOf: $("us-turns-of"), turnsBar: $("us-turns-bar"),
  cost: $("us-cost"), costOf: $("us-cost-of"), costBar: $("us-cost-bar"), resets: $("us-resets"),
  today: $("us-today"), days: $("us-days"), dailyTurns: $("st-daily-turns"), dailyCost: $("st-daily-cost"),
  turnsHelp: $("st-daily-turns-help"), saved: $("st-usage").querySelector(".st-saved"),
};
const SOURCES = { chat: "Conversations", leader: "Leaders", worker: "Workers" };
const n0 = new Intl.NumberFormat();
const dollars = (c) => "$" + (c < 0.01 && c > 0 ? c.toFixed(4) : c.toFixed(2));

async function loadUsage() {
  let u;
  try { u = await (await api("/api/usage")).json(); } catch (_) { return; }
  if (view !== "settings" || stTab !== "usage") return;
  const d = u.days[0];
  const bar = (i, part, whole) => {
    const f = whole > 0 ? Math.min(1, part / whole) : 0;
    i.style.width = (f * 100).toFixed(1) + "%";
    i.classList.toggle("full", f >= 1);
  };
  us.turns.textContent = n0.format(d.turns);
  us.turnsOf.textContent = "of " + n0.format(u.turn_limit) + (u.turn_limit < u.hub_turn_limit ? " (your limit)" : "");
  bar(us.turnsBar, d.turns, u.turn_limit);
  us.cost.textContent = dollars(d.cost);
  us.costOf.textContent = u.cost_limit ? "of " + dollars(u.cost_limit) + " (your limit)" : "No spend limit";
  us.costBar.parentElement.hidden = !u.cost_limit;
  bar(us.costBar, d.cost, u.cost_limit);
  const at = new Date(u.resets);
  us.resets.textContent = "Counts reset at midnight UTC: " + at.toLocaleString([], { weekday: "short", hour: "numeric", minute: "2-digit" }) + " where you are.";

  const head = (cols) => { const tr = make("tr"); for (const [c, l] of cols) { const th = make("th", l ? "l" : "", c); th.scope = "col"; tr.append(th); } return make("thead").appendChild(tr).parentElement; };
  const row = (cells) => { const tr = make("tr"); for (const [c, l] of cells) tr.append(make("td", l ? "l" : "", c)); return tr; };
  const body = make("tbody");
  for (const r of d.rows) {
    body.append(row([[SOURCES[r.source] || r.source, true], [modelName(r.model), true], [n0.format(r.in + r.cache_read + r.cache_write)],
      [n0.format(r.out)], [r.searches ? n0.format(r.searches) : ""], [r.priced ? dollars(r.cost) : "not priced"]]));
  }
  if (!d.rows.length) { const tr = make("tr"); const td = make("td", "none", "Nothing yet today."); td.colSpan = 6; tr.append(td); body.append(tr); }
  us.today.replaceChildren(head([["Where", true], ["Model", true], ["Input"], ["Output"], ["Searches"], ["Cost"]]), body);

  const days = make("tbody");
  for (const x of u.days) {
    const label = new Date(x.day + "T12:00:00Z").toLocaleDateString([], { weekday: "short", month: "short", day: "numeric", timeZone: "UTC" });
    const tokens = x.rows.reduce((t, r) => t + r.in + r.cache_read + r.cache_write + r.out, 0);
    days.append(row([[label, true], [n0.format(x.turns)], [n0.format(tokens)], [dollars(x.cost)]]));
  }
  us.days.replaceChildren(head([["Day (UTC)", true], ["Turns"], ["Tokens"], ["Cost"]]), days);
}

function renderLimits() {
  const s = stSettings();
  us.dailyTurns.max = stData.turn_limit;
  us.dailyTurns.placeholder = "The hub's: " + stData.turn_limit;
  us.turnsHelp.textContent = "A turn is a message you send: a conversation, a Leader message or a worker chat. Up to the hub's limit of " + stData.turn_limit + "; empty is that.";
  if (document.activeElement !== us.dailyTurns) us.dailyTurns.value = s.daily_turns || "";
  if (document.activeElement !== us.dailyCost) us.dailyCost.value = s.daily_cost || "";
}

us.dailyTurns.addEventListener("change", async () => {
  const n = Math.floor(Number(us.dailyTurns.value) || 0);
  if (await saveSettings((s) => { s.daily_turns = n >= stData.turn_limit ? 0 : Math.max(0, n); }, us.saved)) { renderLimits(); loadUsage(); }
});
us.dailyCost.addEventListener("change", async () => {
  const c = Math.max(0, Number(us.dailyCost.value) || 0);
  if (await saveSettings((s) => { s.daily_cost = c; }, us.saved)) { renderLimits(); loadUsage(); }
});

// ---- The composer's model picker ----
// One chip under every chat box: a conversation's own model and effort
// (default: Settings, Model), a project's Leader's, or a worker's (default:
// the hub's). Saved on that conversation, project or worker; a new chat
// keeps its pick in convPick and sends it with its first message.

const pk = { btn: $("pick"), label: $("pick-label"), menu: $("pick-menu"), title: $("pick-title"),
  models: $("pick-models"), effort: $("pick-effort"), help: $("pick-help"), error: $("pick-error") };

// pickTarget: what the composer talks to now, its pick, its defaults and
// how to save a new pick.
function pickTarget() {
  const hubModel = stData?.model || "", hubEffort = stData?.effort || "";
  if (view === "worker" && workerName) {
    const w = workerList.find((x) => x.name === workerName) || {};
    return { what: "this worker", cur: w, model: hubModel, effort: hubEffort, from: "the hub's",
      save: async (p) => { const r = await post(`/api/workers/${encodeURIComponent(workerName)}`, p); Object.assign(w, { model: r.model || "", effort: r.effort || "" }); } };
  }
  if (projectId && project) {
    return { what: "this project's Leader", cur: project, model: hubModel, effort: hubEffort, from: "the hub's",
      save: async (p) => { const r = await post(`/api/projects/${project.id}`, p); project.model = r.model || ""; project.effort = r.effort || ""; } };
  }
  const s = stData?.settings || {};
  return { what: "this chat", cur: convPick, model: s.model || hubModel, effort: s.effort || hubEffort, from: "your Settings'",
    save: async (p) => {
      if (convId) await post(`/api/conversations/${convId}`, { ...convPick, ...p });
      Object.assign(convPick, p);
    } };
}

function showPick() {
  if (!stData) return;
  const t = pickTarget();
  const m = t.cur.model || t.model, e = t.cur.effort || t.effort;
  pk.label.textContent = modelName(m).replace(/ 5\.5$/, "") + (e ? " · " + e : "");
  pk.btn.classList.toggle("set", !!(t.cur.model || t.cur.effort));
  if (pk.menu.hidden) return;
  pk.title.textContent = "Model for " + t.what;
  pk.models.replaceChildren(
    choice("st-choice", !t.cur.model, "Default: " + modelName(t.model), t.from + " model", () => setPick({ model: "" })),
    ...MODELS.map(([id, name, about]) => choice("st-choice", t.cur.model === id, name, about, () => setPick({ model: id }))));
  pk.effort.replaceChildren(
    ...[["", "Default (" + t.effort + ")"], ["low", "Low"], ["medium", "Medium"], ["high", "High"]].map(([v, label]) => {
      const b = make("button", "", label);
      b.type = "button";
      b.setAttribute("role", "radio");
      b.setAttribute("aria-checked", String((t.cur.effort || "") === v));
      b.addEventListener("click", () => setPick({ effort: v }));
      return b;
    }));
  pk.help.textContent = "Only " + t.what + ". The default for everything else is in Settings, Model.";
}

async function setPick(p) {
  pk.error.hidden = true;
  try { await pickTarget().save(p); } catch (e) { pk.error.textContent = "Couldn't save: " + e.message; pk.error.hidden = false; }
  showPick();
}

function togglePick(open) {
  const on = open ?? pk.menu.hidden;
  pk.menu.hidden = !on;
  pk.btn.setAttribute("aria-expanded", String(on));
  if (on) showPick();
}

pk.btn.addEventListener("click", (e) => { e.stopPropagation(); toggleSettings(false); togglePick(); });
pk.menu.addEventListener("click", (e) => e.stopPropagation());
document.addEventListener("click", () => togglePick(false));
document.addEventListener("keydown", (e) => { if (e.key === "Escape") togglePick(false); });
