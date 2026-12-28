"use strict";
// palamar's top bar: the portal, each tool with a health dot, and Settings. Alt+1..9 opens a tool.
(() => {
  const here = location.pathname.split("/")[1] || "";
  const bar = document.createElement("nav");
  bar.id = "palamar-bar";
  const link = (href, text, cls) => {
    const a = document.createElement("a");
    a.href = href;
    a.className = cls || "";
    a.textContent = text;
    return a;
  };
  bar.append(link("/", "palamar", "home"));
  const tools = document.createElement("span");
  tools.style.display = "contents";
  bar.append(tools, Object.assign(document.createElement("span"), { className: "sp" }), link("/#settings", T("⚙ Shared settings")));
  let list = [];
  let timer = 0;

  function draw() {
    tools.replaceChildren(...list.map((t, i) => {
      const a = link("/" + t.name + "/", "", t.name === here ? "cur" : "");
      const dot = document.createElement("span");
      dot.className = "dot " + t.state;
      a.title = `${t.title} — ${M(t.state)}${t.error ? ": " + M(t.error) : ""} (Alt+${i + 1})`;
      a.append(dot, `${t.icon} ${t.name}`);
      return a;
    }));
  }

  async function poll() {
    clearTimeout(timer);
    try {
      const res = await fetch("/_palamar/api/health", { headers: { "X-Palamar": "1" } });
      if (res.ok) { list = await res.json(); draw(); }
    } catch { /* palamar is restarting */ }
    timer = setTimeout(poll, list.some((t) => t.state === "loading") ? 2000 : 15000);
  }
  // The portal fires this after setup or Settings changed which tools are on.
  window.addEventListener("palamar:tools", poll);

  document.addEventListener("keydown", (e) => {
    if (!e.altKey || e.ctrlKey || e.metaKey) return;
    const n = Number(e.code.replace(/^Digit/, ""));
    if (n >= 1 && n <= list.length) { e.preventDefault(); location.href = "/" + list[n - 1].name + "/"; }
  });

  const start = () => { document.body.prepend(bar); poll(); };
  if (document.body) start(); else document.addEventListener("DOMContentLoaded", start);
})();
