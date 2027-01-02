import starlight from "@astrojs/starlight";
import { defineConfig } from "astro/config";
import linksValidator from "starlight-links-validator";

export default defineConfig({
  site: "https://palamar.ruchan.dev", // the only place with the address
  integrations: [
    starlight({
      title: "kube-palamar",
      description: "Simple web pages for everyday Helmfile, Azure Key Vault, PostgreSQL and Azure cost work, on your own computer.",
      locales: { root: { label: "English", lang: "en" }, tr: { label: "Türkçe", lang: "tr" } },
      social: [{ icon: "github", label: "GitHub", href: "https://github.com/ruchany13/kube-palamar" }],
      customCss: ["./src/styles/palamar.css"],
      plugins: [linksValidator({ errorOnLocalLinks: false })], // a broken link fails the build; 127.0.0.1 is palamar itself
      // The labels are in pages.mjs, in both languages.
      sidebar: [
        { label: "Start", translations: { tr: "Başlangıç" }, items: ["index", "requirements", "service"] },
        { label: "Tools", translations: { tr: "Araçlar" }, items: ["hfm", "kvm", "pgp", "bgm"] },
        { label: "More", translations: { tr: "Diğer" }, items: ["settings", "mcp", "security"] },
      ],
    }),
  ],
});
