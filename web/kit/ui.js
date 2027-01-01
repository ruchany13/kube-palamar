"use strict";
// What the pages of every tool are built with. Loaded after i18n.js and before the tool's app.js.

/** h("button", { class: "btn", onclick: save }, T("Save")): an element. null, undefined and false are left out. */
function h(tag, attrs, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === null || v === undefined || v === false) continue;
    if (k === "class") el.className = v;
    else if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k === "style") el.style.cssText = v; // the page's CSP blocks a style attribute
    else if (k === "value" || (typeof v !== "string" && k in el)) el[k] = v;
    else el.setAttribute(k, v === true ? "" : v);
  }
  el.append(...present(kids));
  // A clickable row works from the keyboard too, unless it has a link of its own.
  if (attrs?.onclick && /^(tr|li|div)$/.test(tag) && !el.querySelector(".link")) pressable(el);
  return el;
}
const present = (kids) => kids.flat(Infinity).filter((k) => k !== null && k !== undefined && k !== false);
/** replaceChildren that leaves out the null and false of conditional children. */
const fill = (el, ...kids) => el.replaceChildren(...present(kids));

/** The one mark of production, next to the name it is about. */
const prodBadge = () => h("span", { class: "badge prod" }, T("Prod"));

/** Gives an element that only listens to clicks a place in the tab order, and Enter and Space. */
function pressable(el) {
  el.tabIndex = 0;
  el.addEventListener("keydown", (e) => {
    if (e.target !== el || (e.key !== "Enter" && e.key !== " ")) return;
    e.preventDefault();
    el.click();
  });
}

function toast(msg, err = false) {
  const t = h("div", { class: "toast" + (err ? " err" : "") }, msg);
  document.getElementById("toasts").append(t);
  setTimeout(() => t.remove(), err ? 9000 : 4000);
}
