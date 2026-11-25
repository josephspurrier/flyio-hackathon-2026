// The theme (system, light or dark) and the accent color from Settings,
// applied before the page draws so it never flashes purple or light first.
// Settings keeps a copy in localStorage; settings.js corrects it from the
// server once that answers (another device may have changed it). Loaded on
// the sign-in page too.
"use strict";

function applyAppearance(a) {
  const r = document.documentElement;
  if (a.theme === "light" || a.theme === "dark") r.dataset.theme = a.theme;
  else delete r.dataset.theme;
  if (a.accent) r.style.setProperty("--accent-base", a.accent);
  else r.style.removeProperty("--accent-base");
  // The browser's bar color: both media variants say the chosen theme's
  // background, or each its own when following the system.
  const bg = { light: "#ffffff", dark: "#0f1014" };
  for (const m of document.querySelectorAll('meta[name="theme-color"]')) {
    const own = /dark/.test(m.media) ? bg.dark : bg.light;
    m.content = bg[a.theme] || own;
  }
}

try { applyAppearance(JSON.parse(localStorage.getItem("appearance") || "{}")); } catch (_) {}
