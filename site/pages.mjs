// Writes the pages of the site from ../README.md and ../docs/, so that every text has one home and GitHub shows it too.
// A page is a guide or some sections of the README. Links between them become links between pages.
import { cpSync, existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join, normalize } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const repo = join(here, "..");
const out = join(here, "src/content/docs");
const github = "https://github.com/ruchany13/kube-palamar/blob/HEAD/";

// Each pair is [English, Turkish]. `intro` also takes what stands before the README's first section.
const PAGES = {
  index: { label: ["Getting started", "İlk adımlar"], intro: true, sections: [["Installation", "Getting started"], ["Kurulum", "İlk çalıştırma"]] },
  requirements: { sections: [["Requirements"], ["Gereksinimler"]] },
  service: { sections: [["Keeping it running"], ["Sürekli açık tutmak"]] },
  hfm: { guide: "hfm" },
  kvm: { guide: "kvm" },
  pgp: { label: ["pgp: PG Provision (optional)", "pgp: PG Provision (isteğe bağlı)"], guide: "pgp" },
  bgm: { guide: "bgm" },
  settings: { label: ["Settings file", "Ayar dosyası"], sections: [["Shared settings"], ["Ortak ayarlar"]] },
  mcp: { label: ["AI assistants (MCP)", "Yapay zekâ asistanı (MCP)"], guide: "mcp" },
  security: { sections: [["Security"], ["Güvenlik"]] },
};

const SUFFIX = ["", "_TR"];
const BASE = ["/", "/tr/"];
const url = (slug, lang) => BASE[lang] + (slug === "index" ? "" : `${slug}/`);
// The id GitHub and Starlight give a heading.
const anchor = (heading) => heading.toLowerCase().replace(/[^\p{L}\p{M}\p{N}\s_-]/gu, "").trim().replace(/\s/g, "-");

/** Calls change() on the lines outside of code blocks. */
function prose(text, change) {
  return text.split(/(^```[\s\S]*?^```$)/m).map((part, i) => (i % 2 ? part : change(part))).join("");
}

/** The title, what follows it and the sections of a file, by heading. */
function read(file) {
  let title = "";
  const sections = new Map([["", ""]]);
  let current = "", code = false;
  for (const line of readFileSync(join(repo, file), "utf8").split("\n")) {
    if (line.startsWith("```")) code = !code;
    if (!code && !title && line.startsWith("# ")) { title = line.slice(2); continue; }
    if (!code && line.startsWith("## ")) { sections.set((current = line.slice(3).trim()), ""); continue; }
    // The link to the other language: the site has a switch.
    if (!current && /^(\[Türkçe\]\(.*\) \| English|Türkçe \| \[English\]\(.*\))$/.test(line)) continue;
    sections.set(current, `${sections.get(current)}${line}\n`);
  }
  return { title, sections };
}

/** Where a link in `from` goes on the site; what is not a page of the site is on GitHub. */
function target(link, from) {
  if (/^[a-z]+:/.test(link)) return link;
  const [path, hash = ""] = link.split("#");
  const file = path ? normalize(join(dirname(from), path)) : from;
  if (!existsSync(join(repo, file))) throw new Error(`${from}: ${link} does not exist`);
  const [, name, tr] = file.match(/^(?:docs\/)?(\w+?)(_TR)?\.md$/) || [];
  const lang = tr ? 1 : 0;
  if (name === "README") {
    if (!hash) return url("index", lang);
    for (const [slug, page] of Object.entries(PAGES)) {
      const section = page.sections?.[lang].find((s) => anchor(s) === hash);
      if (section) return url(slug, lang) + (slug === "index" ? `#${hash}` : "");
    }
  }
  const slug = Object.keys(PAGES).find((s) => PAGES[s].guide && PAGES[s].guide === name);
  if (slug) return url(slug, lang) + (hash && `#${hash}`);
  return github + file + (hash && `#${hash}`);
}

function links(text, from, lang) {
  return prose(text, (part) => part.replace(/(!?)\[((?:[^\[\]]|\[[^\]]*\])*)\]\(([^)\s]+)\)/g, (all, image, label, link) =>
    image ? `![${label}](${lang ? "../" : "./"}${link.replace(/^docs\//, "")})` : `[${label}](${target(link, from)})`));
}

rmSync(out, { recursive: true, force: true });
for (const lang of [0, 1]) {
  const readme = `README${SUFFIX[lang]}.md`;
  const { sections: parts } = read(readme);
  mkdirSync(join(out, BASE[lang]), { recursive: true });
  for (const [slug, page] of Object.entries(PAGES)) {
    let title, body, from = readme;
    if (page.guide) {
      from = `docs/${page.guide}${SUFFIX[lang]}.md`;
      const guide = read(from);
      title = guide.title;
      body = [...guide.sections].map(([h, text]) => (h ? `## ${h}\n${text}` : text)).join("");
    } else {
      const names = page.sections[lang];
      for (const s of names) if (!parts.has(s)) throw new Error(`${readme} has no section "${s}"; see PAGES in site/pages.mjs`);
      title = page.intro ? "kube-palamar" : names[0];
      body = page.intro ? parts.get("") + names.map((s) => `## ${s}\n${parts.get(s)}`).join("") : parts.get(names[0]);
    }
    const sidebar = { label: page.label?.[lang] };
    writeFileSync(join(out, BASE[lang], `${slug}.md`), `---\n${JSON.stringify({ title, sidebar })}\n---\n${links(body, from, lang)}`);
  }
}
if (existsSync(join(repo, "docs/images"))) cpSync(join(repo, "docs/images"), join(out, "images"), { recursive: true });
