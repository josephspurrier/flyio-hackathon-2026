// errors.js reports the page's uncaught errors to the server, which logs
// them (POST /api/clienterror, see clienterror.go), so a page that breaks
// for a judge shows up in `make logs`. It loads first and is not deferred,
// so it hears errors from every script after it, including an async
// function's rejection (init in app.js is one). Each distinct message is
// sent once per page load, ten at most.
"use strict";
(() => {
  const sent = new Set();
  function report(message, source, line, column, stack) {
    const key = message + "@" + source + ":" + line;
    if (sent.has(key) || sent.size >= 10) return;
    sent.add(key);
    try {
      fetch("/api/clienterror", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ message: String(message), source: source || "", line: line || 0, column: column || 0,
          stack: String(stack || ""), page: location.hash }),
        keepalive: true,
      }).catch(() => {});
    } catch (_) {}
  }
  addEventListener("error", (e) => {
    // A failed <img> or <script> load also fires "error", without a message.
    if (!e.message) return;
    report(e.message, e.filename, e.lineno, e.colno, e.error && e.error.stack);
  });
  addEventListener("unhandledrejection", (e) => {
    const r = e.reason;
    report(r && r.message ? r.name + ": " + r.message : String(r), "", 0, 0, r && r.stack);
  });
})();
