// Settings: a page in the main view at #/settings/<tab>, opened from the
// name at the bottom of the sidebar. Profile (display name, time zone),
// Appearance (theme and color), Prompts (the four system prompts) and
// Memory (what used to be the Memory dialog; app.js fills its list).
// Everything but Memory is one JSON object on the server (settings.go),
// always sent whole: GET and POST /api/settings.
"use strict";

const st = {
  page: $("settings-page"), nav: $("settings-nav"), error: $("settings-error"), me: $("open-settings"),
  name: $("st-name"), tz: $("st-tz"), theme: document.querySelector(".st-theme"),
  swatches: $("st-swatches"), prompts: $("st-prompt-list"),
};
const ST_TABS = ["profile", "appearance", "prompts", "memory"];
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
  go("#/settings/" + tab);
  showView();
  el.title.textContent = "Settings";
  document.title = "Settings · Sprite Agent";
  st.me.setAttribute("aria-current", "page");
  for (const a of st.nav.querySelectorAll("a")) {
    if (a.dataset.tab === tab) a.setAttribute("aria-current", "page"); else a.removeAttribute("aria-current");
  }
  for (const t of ST_TABS) $("st-" + t).hidden = t !== tab;
  st.error.hidden = true;
  if (tab === "memory") { el.memoryError.hidden = true; loadMemory(); }
  if (stData) renderSettings();
  else loadSettings();
}

// leaveSettings is called by leaveProject, like leaveWorker.
function leaveSettings() {
  stTab = "";
  st.me.removeAttribute("aria-current");
}

function renderSettings() {
  if (stTab === "profile") renderProfile();
  if (stTab === "appearance") renderAppearance();
  if (stTab === "prompts") renderPrompts();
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

// The memory count on the tab follows the sidebar's (app.js sets that).
new MutationObserver(() => { $("memory-count-tab").textContent = el.memoryCount.textContent; })
  .observe(el.memoryCount, { childList: true, characterData: true, subtree: true });
