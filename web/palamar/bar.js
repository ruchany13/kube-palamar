"use strict";
// palamar's top bar: the portal, each tool with a health dot, and Settings. Alt+1..9 opens a tool.
(() => {
  const here = location.pathname.split("/")[1] || "";
  const bar = document.createElement("nav");
  bar.id = "palamar-bar";
  const tools = h("span", { style: "display: contents" });
  const settings = h("a", { class: "btn sm", href: "/#settings" }, icon("gear"), h("span", {}, T("Shared settings")));
  bar.append(h("a", { class: "home", href: "/" }, "palamar"), tools, h("span", { class: "sp" }), settings);
  const mark = () => settings.classList.toggle("cur", !here && location.hash === "#settings");
  window.addEventListener("hashchange", mark);
  mark();
  let list = [];
  let timer = 0;

  function draw() {
    fill(tools, list.map((t, i) => h("a", { href: `/${t.name}/`, class: t.name === here ? "cur" : "",
      title: `${t.title} — ${M(t.state)}${t.error ? ": " + M(t.error) : ""} (Alt+${i + 1})` },
      h("span", { class: "dot " + t.state }), icon(t.name), t.name)));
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
