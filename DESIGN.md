# Design

How palamar's pages look and speak. Every tool follows it, and so does every new one. The values and the parts are in
[`web/kit/base.css`](web/kit/base.css), the helpers that build a page in [`web/kit/ui.js`](web/kit/ui.js).
`go test ./web` fails when a tool goes its own way.

## What it is for

- **Nothing to learn.** Someone who has never read the guides can use a page. It finds out what it can, asks one plain
  question where the answer is needed, and starts with the safe choice.
- **Production is marked, quietly.** One small badge next to the name, never shouted. What was not chosen counts as
  production.
- **Quiet otherwise.** Dark, dense, thin lines, one accent color. No shadows except under a menu, no decoration.

## Values

Use the variables, never a number or a color of your own.

| | |
|---|---|
| Surfaces | `--bg`, on it `--panel`, on that `--panel2`; `--bg-deep` for the top bar and logs; `--line`, `--line-soft` between rows |
| Text | `--text`, `--muted` for what explains |
| Accent | `--accent` for links, borders and the focus ring; `--accent-fill` under white text; `--accent-soft` for what is selected |
| Meaning | `--danger`, `--warn`, `--ok`, each with `-text`; `-soft` is the surface of a message; `--danger-fill` goes under white text |
| Kinds | `--kind-1` to `--kind-3` for things that are neither good nor bad |
| Charts | `--chart`, `--chart-more`, `--chart-less` |
| Text size | `--fs-xs` 11 in badges, `--fs-sm` 12 for explanations and code, `--fs-md` 13 for everything, `--fs-lg` 15 for a section, `--fs-xl` 17 for a page, `--fs-2xl` 22 for a big number or the title of a report |
| Distance | `--s1` 4, `--s2` 6, `--s3` 8, `--s4` 12, `--s5` 16, `--s6` 24; up to 3px may be written out |
| Corners | `--r-sm` 4 for badges, `--r` 6 for controls, `--r-lg` 8 for cards, `--r-full` for pills |

White goes only on a `-fill`. New pairs of text and surface belong into the list in `web/design_test.go`, which wants a
contrast of 4.5.

## Parts

| For | Use |
|---|---|
| The one thing to do next | `btn primary`, one per area |
| Any other action | `btn`; `btn sm` in a row or a card; `btn ghost` for closing and clearing |
| Deleting | `btn danger`; the last step of a change to production is `btn primary danger-fill` |
| Anything that does something, also inside a text | `btn sm`, never underlined blue text |
| Going somewhere: a guide, a page, the details of a name in a table | `link` or a plain `<a>` |
| Switching the view | `tabs` with `tab`, `active` on the open one |
| Picking one of a few values | `seg`; Test or Prod is a `seg` with `test` and `prod` |
| Narrowing a list | `chip`; `check` for yes or no |
| A choice in a bar that needs more than a `select` | `picker`: a `btn` that opens a `menu` |
| A setting | `field`: label, input, one sentence that explains |
| A state | `badge` with `ok`, `warn`, `err` or `run`; `k1` to `k3` for kinds; a name of an environment in `test` or `prod` |
| Production | `prodBadge()`, next to the name of the vault, cluster, environment or diff it is about, in dialogs too |
| The protection of production is off | `unprotected`, one thin line on every view, with the button that turns it on |
| Things that belong together | `card`; a card in a card is darker; `card ask` is a question to the user |
| A row that opens | `<details class="card">`; in a table `foldButton()`, and the rows it opens are `child` |
| Many of the same | `grid`; a picked row is `sel`, the open one `open`, less important columns are `opt` |
| Going to the details of a row | the whole row, and its name is an `<a class="link">` when the details have an address |
| A wide table | in a `scroll`; numbers are `n`, the line under a name `about`, the last row `total` |
| The big numbers of a page | `tiles` with `tile`; `up` and `down` for a change |
| Numbers as a picture | `bar` for a part of a whole, `spark` for the months in a row, `chart` for the same in large, `diff` for more or less; the amounts stand beside it or in its label |
| A list to pick from | `pick-list` on the left, the details beside it or in a `drawer` |
| Names and values | `kv`; values, diffs and logs in a `box` |
| Something to do with the picked rows | `bulk-bar` |
| Something to know | `note` for a warning, `note err`, `note info`; it stays where it is about something |
| It worked, or not | `toast()`, gone after a few seconds |
| A decision before a change | `modal`: what happens, what to type, Cancel and the action on the right |
| Nothing there | `placeholder`: say why, and what to do |

Look here first. When nothing fits, add the part to `web/kit/base.css` and to this table, so the next page has it too.
A tool's `style.css` is only for its layout.

## Icons

Icons come from one set, GitHub's Octicons (MIT), in one color and ordinary: no emoji, no decoration. They are in `ui.js`;
`icon("gear")` in a script, `data-icon="gear"` in a page's HTML.

| Icon | Stands for |
|---|---|
| `gear` | settings |
| `sync` | read again, try again |
| `plus` | add, new |
| `pencil` | change |
| `trash` | delete |
| `copy`, `download` | copy, save as a file |
| `eye` | show a secret value |
| `git-compare` | compare |
| `arrow-left`, `arrow-up` | back, move up |
| `chevron-right` | opens more below it; turned down while it is open, and in a `picker` |
| `x` | close or take out, without a text: `xButton()` |
| `check`, `alert`, `x-circle`, `circle-slash` | a state: fine, changed, failed, cannot be reached |
| `key` in a badge | values that were generated |
| `icon("hfm")`, `kvm`, `pgp`, `bgm` | the tools, in the bar, on their card and in their heading |

- The word comes first. An action that is not in the list has no icon; the same action always has the same one.
- An icon stands before the text, 6px away (`--s2`), is 1.1em big, just above the text, and has its color and its middle line.
  Whatever holds an icon is a flex row by itself and centers both. Never move one with a margin or `vertical-align`: the right
  number for one font is wrong for the next.
- The text is not repeated for a screen reader. An icon that stands alone has a label: `icon("alert", T("out of sync"))`, and
  an icon-only button has an `aria-label`.
- The environments in hfm's list: the color says test or production, the icon after the name what the diff found.
- No symbols in the texts, so that a translation is only words. Arrows, ✓ and ✗ may stay inside a sentence.

## Keyboard and small screens

- Everything that can be clicked can be reached with Tab and shows the focus ring. `h()` does it for rows with an
  `onclick`; for other elements that are neither button nor link use `pressable()`.
- Never remove an outline without putting a better one in its place.
- At 480px nothing sticks out of the page. Below 760px bars wrap and columns go below each other; a wide table scrolls
  inside its own box.

## Words

- Short, everyday sentences. Say what happens, not how it works: "Everything else counts as production."
- Every text in English and Turkish, in the same commit. How to write the Turkish one is in [`CLAUDE.md`](CLAUDE.md).
- Buttons say what they do: "Turn protection on", not "OK". Two buttons side by side never have the same name, in Turkish either:
  "Keep editing" and "Discard changes".
- No rules, templates or regular expressions on the main path. Show real names and let people pick.
- An error says what to do next.

## Settings

A setting lives in the tool that uses it, and that tool saves it. If one is ever really shared by several tools, it goes
on the shared settings page and is shown only while those tools are on.

## Do not

- add a color, a text size, a corner or a second accent color;
- use red for anything but production, errors and deleting;
- fill a surface with red, except the button that deletes or changes production in the last step;
- write a label in capitals, except a word the user has to type;
- say the same thing twice on one screen: not in the bar and in the title, not with a badge and in a sentence;
- treat what is unknown or not chosen as a test environment;
- say something with color alone: a badge has a word in it;
- load fonts, scripts or styles from elsewhere, add a framework or a build step, or loosen the Content-Security-Policy.
