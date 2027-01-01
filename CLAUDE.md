# kube-palamar

## Pages

Read [`DESIGN.md`](DESIGN.md) before you change anything a user sees in `web/`: it says which shared value and part to
use. `go test ./web` guards it. New parts go into `web/kit/`, not into one tool.

## Two languages, always

Everything a user reads exists in English and in Turkish: pages, messages from the server, reports, the README and
the guides in `docs/`. A change that adds or edits a text does both in the same commit.

- **In the code** texts are English. A page writes them as `T("Save")` or ``T`Loaded ${path}` ``, and passes text that
  comes from the server through `M(...)`. Plain text in `index.html` needs no mark.
- **The Turkish text** goes into `web/<tool>/tr.js`, or into `web/kit/tr.js` when several tools use it. The key is the
  English text, with `{0}`, `{1}`… for values. For a server message it is the Go format string (`%s`, `%d`, `%q`).
- `go test ./web` fails when a text has no Turkish.
- **Guides and README** are pairs: `docs/x.md` with `docs/x_TR.md`, `README.md` with `README_TR.md`.
- English is the default. The language is changed on the ⚙ Shared settings page, for all tools. A tool that runs alone
  has the switch in its own top bar.

## Turkish wording

Write what a Turkish engineer would say, in full and simple sentences. Do not translate word by word.

- Keep the technical terms people use in English: cluster, namespace, node, node pool, autoscaler, release, chart, diff,
  secret, vault, scope, layout, instance, context, deploy, rollout, PVC, tag, regex. Names from Azure, Kubernetes, Helm
  and PostgreSQL stay as they are, and so do states such as `Unattached` or `Bound`.
- Join suffixes with an apostrophe: cluster'lar, Helmfile'ı, Key Vault'ta.
- Use these words: subscription = abonelik, environment = ortam, cost = maliyet, settings = ayarlar, password = parola,
  user = kullanıcı, server = sunucu, service = servis, database = veritabanı, apply = uygula, out of sync = senkron
  değil, job = iş, run = çalıştırma, reservation = rezervasyon, average = ortalama, peak = en yüksek.
- Address the reader as "siz" (seçin, kaydedin). Buttons are short commands: Kaydet, Vazgeç, Sil.
- Numbers and dates follow the language: 5.506 and Kas 2026 in Turkish, 5,506 and Nov 2026 in English.
