"use strict";
// The language of the pages. The texts in the code are English and are the keys of the dictionaries in tr.js, which
// the pages load before this file. The choice is a cookie, because the server writes some texts as well.
const LANG = /(?:^|;\s*)palamar_lang=tr(?:;|$)/.test(document.cookie) ? "tr" : "en";
const LOCALE = LANG === "tr" ? "tr-TR" : "en-US";
const DATES = LANG === "tr" ? "tr-TR" : "en-GB";
const TR = Object.assign({}, ...(window.trTexts || []));

/** T("Save") or T`Loaded ${path}`: the text in the chosen language. A text without a translation stays English. */
function T(text, ...values) {
  const key = typeof text === "string" ? text : text.reduce((all, part, i) => `${all}{${i - 1}}${part}`);
  const out = (LANG === "tr" && TR[key]) || key;
  return typeof text === "string" ? out : out.replace(/\{(\d+)\}/g, (all, i) => (i < values.length ? values[i] : all));
}

/** M(message): a text from the server. Its key is the Go format, so the values are found again and put back. */
const M = (() => {
  let formats = null;
  const compile = () => Object.keys(TR).filter((k) => /%[sdqvw]/.test(k)).map((key) => {
    const parts = key.split(/%(?:\d*[sdqvw])/).map((p) => p.replace(/%%/g, "%"));
    return { key, quoted: key.match(/%\d*[sdqvw]/g).map((v) => v.endsWith("q")), length: parts.join("").length, re: new RegExp(`^${parts.map((p) => p.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("([\\s\\S]*?)")}$`) };
  }).filter((f) => f.length >= 10) // "%s to %s" would match, and spoil, half of what Azure says
    .sort((a, b) => b.length - a.length); // the most specific first
  // %q wrote the value in quotes; the translation has its own.
  const unquote = (v) => { try { return JSON.parse(v); } catch { return v.replace(/^"|"$/g, ""); } };
  return function message(text) {
    if (LANG !== "tr" || typeof text !== "string" || !text) return text;
    if (TR[text]) return TR[text];
    for (const f of formats ||= compile()) {
      const m = text.match(f.re);
      if (m) return TR[f.key].replace(/\{(\d+)\}/g, (all, i) => (m[+i + 1] === undefined ? all : f.quoted[i] ? unquote(m[+i + 1]) : message(m[+i + 1])));
    }
    return text;
  };
})();

(() => {
  // The texts that are in the page itself.
  const say = (text) => {
    const key = text.replace(/\s+/g, " ").trim();
    return key ? text.match(/^\s*/)[0] + M(key) + text.match(/\s*$/)[0] : text;
  };
  if (LANG === "tr") {
    document.documentElement.lang = "tr";
    document.title = say(document.title);
    const walk = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    while (walk.nextNode()) if (!walk.currentNode.parentElement.closest("script, style, code, pre")) walk.currentNode.data = say(walk.currentNode.data);
    for (const el of document.body.querySelectorAll("[title], [placeholder], [aria-label]")) {
      for (const a of ["title", "placeholder", "aria-label"]) if (el.hasAttribute(a)) el.setAttribute(a, say(el.getAttribute(a)));
    }
  }

  /** The switch. In palamar it is on the Shared settings page; a tool that runs alone has it in its top bar. */
  window.languageSwitch = () => {
    const box = document.createElement("span");
    box.className = "lang";
    box.setAttribute("role", "group");
    box.setAttribute("aria-label", T("Language"));
    for (const [code, name] of [["en", "English"], ["tr", "Türkçe"]]) {
      const b = document.createElement("button");
      b.type = "button";
      b.textContent = name;
      b.lang = code;
      b.setAttribute("aria-pressed", String(code === LANG));
      b.addEventListener("click", () => {
        if (code === LANG) return;
        document.cookie = `palamar_lang=${code}; path=/; max-age=31536000; samesite=strict`;
        location.reload();
      });
      box.append(b);
    }
    return box;
  };
  document.addEventListener("DOMContentLoaded", () => {
    if (!document.getElementById("palamar-bar")) document.querySelector(".topbar")?.append(window.languageSwitch());
  });
})();
