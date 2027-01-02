# hfm: Helmfile Manager

[Türkçe](hfm_TR.md) | English

hfm puts a web page on top of a helmfile you already have. It doesn't replace helmfile: every action you
take in the UI runs the same `helmfile` and `helm` commands you would type, with your own kube contexts.
The page just saves you from typing selectors, scrolling through diff output and keeping track of what
runs where.

This guide walks through a normal day with hfm.

![The Releases tab of hfm: one row per release, with the environments it is installed in](images/hfm.png)

## Installation

hfm ships inside `palamar` (see the [README](../README.md)), where it runs under
http://127.0.0.1:8760/hfm/ next to the other tools.
Releases carry only palamar. To run hfm on its own, build it with Go 1.26 or newer:

```bash
go install github.com/ruchany13/kube-palamar/cmd/hfm@latest
hfm version
```

Upgrading is the same command, followed by `hfm service restart` if it runs as a service.

On its own, hfm has the same commands as palamar: `hfm [serve]`, `start | stop | restart`,
`status`, `logs [-F]`, `service install | uninstall | restart | status` and `version`. Its port is 8766.
The service remembers your `PATH`, `KUBECONFIG` and the `HFM_*` variables; run `hfm service install` again
after moving a CLI it needs.

## Before you start

You need `helmfile`, `helm` and the [helm-diff](https://github.com/databus23/helm-diff) plugin,
plus kube contexts for your clusters. [Requirements](../README.md#requirements) shows how to install them.

hfm sends each release to the cluster helmfile would use, and the Helmfile has to name it. The first of these
that is set counts:

| Order | Where | Applies to |
|-------|-------|------------|
| 1 | `HELMFILE_KUBE_CONTEXT` in hfm's environment (helmfile's `--kube-context`) | everything, rarely what you want |
| 2 | `kubeContext` of the release | that release |
| 3 | `environments.<env>.kubeContext` | the releases of that environment |
| 4 | `helmDefaults.kubeContext` | all other releases |

**hfm never uses the context that kubectl has selected at the moment.** An environment with an installed release
that has no context is an error, "kube context not found": hfm names the releases, hides the environment and
runs nothing there, while the others keep working. If no environment has one, hfm shows the error
instead of the releases.

Often the context comes from an environment value. The value's name (`cluster` here) is up to you:

```yaml
environments:
  shop-test:
    values:
      - cluster: shop-test   # the kube context's name
  shop-prod:
    values:
      - cluster: shop-prod

releases:
  - name: api
    kubeContext: "{{ .Values.cluster }}"
```

### What the helmfile can look like

hfm reads the environments from the helmfile, or from the files under its `bases:`. That part must not contain
templates. A helmfile without environments has helmfile's own one, `default`, and it counts as production.

Releases can be written in any indentation, and `{{ if }}` may leave some of them out of an environment. When
hfm cannot tell which block of the file a release comes from, as with `{{ range }}`, everything works except
**Write to Helmfile**: change those versions by hand.

These are not supported:

- a `helmfile.d` directory as the file, and releases of nested `helmfiles:` (they are not listed): open those
  helmfiles one at a time,
- `condition:`: hfm shows such a release as installed even where its condition is off. Use `installed:` instead.

## Starting hfm

For a quick look, start it in the helmfile's directory:

```bash
cd ~/src/infra/helmfile
hfm --open
```

For daily use, install it as a service so it runs in the background and starts at login:

```bash
hfm service install -f ~/src/infra/helmfile/helmfile.yaml.gotmpl --open
```

Then bookmark http://127.0.0.1:8766. Pass `--port` to use another port.

At startup hfm runs `helmfile build` for every environment to learn which releases exist where. If one
environment doesn't render (a typo in a values file, a broken kustomize patch), hfm skips it, shows a
yellow box with the error at the top of the page and carries on with the others. Fix the file and press
**Reload**.

The first time, hfm lists your environments and asks which ones are for testing. Mark them, press **Save**, and
you are ready.

## The Releases tab

Each row is one release block of your helmfile. A release usually exists in several environments, so
the row lists every *installation*: a cluster and namespace pair, with the environments that land
there. Two environments that share a cluster and namespace are one installation, and hfm runs them
once.

The status column tells you how each installation compares with the helmfile:

| Status | Meaning |
|--------|---------|
| in sync | `helmfile diff` found nothing to change |
| out of sync | the diff found changes: someone changed the cluster, or the helmfile moved on |
| missing on cluster | helm doesn't know this release on that cluster |
| helm failed | the last helm operation on the release failed |
| unreachable | the cluster didn't answer with that context within 5 seconds |
| status error | the cluster answered, but `helm list` failed there (for example, no permission) |

Under **Installed in** the color of a name says test or production. An icon next to it says that its own diff
found changes or failed, or that its cluster cannot be reached; point at it for the details.

**Rescan clusters** runs a read-only diff for every installation and refreshes the deployed versions.
Use **Out of sync only** to see just what needs attention, and the search box to filter by release,
chart, namespace or cluster. **Show not installed** also lists releases that are `installed: false`
everywhere.

Click a row to open the details on the right: the chart, the version, which environments install it,
the `installed:` expression from the file, `needs`, and each installation's state.

## Diff and apply

1. Tick the releases you want to work on, or use **Diff → Apply** on an out-of-sync row.
2. Pick the environments in the panel that opens. hfm only offers environments where the releases are
   installed. Each box is a kube context, that is, one cluster, with the environments installed there. An
   environment whose releases go to several clusters has a box that names all of them.
3. Press **Diff**. Each installation runs `helmfile diff` with a selector that matches exactly that
   release (hfm checks the selector with `helmfile list` first). Output streams into the **Jobs** tab.
4. When the diffs are done, hfm shows one card per installation with the number of added, changed and
   removed lines. Identical diffs from several environments are grouped ("same diff").
5. Select the cards you want to apply and press **Apply**. Applying to production asks you to type
   `PROD`.

A few things hfm does for you:

- Diff and rescan use cached Helm repository indexes, adding missing repositories and refreshing only
  when a requested chart or version is absent. Apply does not refresh them; if a repo or chart is
  missing, run the diff again. Version checks refresh repositories. Unpinned versions and version
  ranges can resolve to cached versions until a refresh; pin versions for reproducible diffs.
- Jobs use `--skip-deps`: local chart dependencies must already be built. OCI charts do not use Helm
  repository indexes. A locally configured repository with a different URL is rejected.
- If two environments produce *different* diffs for the same installation, you have to pick one; it
  won't apply both to the same release.
- Diffs run up to eight at a time (`concurrency:` in the settings). Applies run one at a time, in
  dependency order (`needs`).
- Before a job starts, hfm asks each kube context once (`kubectl version`, 5 s timeout). Installations
  on a cluster that does not answer fail at once with "cluster unreachable" instead of waiting a minute
  for helmfile to time out; the rest of the job still runs. The cluster status shows them as
  *unreachable*.
- At the start of a diff, and again right before each release is applied, hfm renders the environment once more.
  If the release no longer goes to the kube context and namespace on the page, or the environment changed between
  test and production, it does not run: press **Reload** and run the diff again. A change in the moment between
  this check and helmfile's own start is not noticed.
- **Stop remaining** in a running job lets the current release finish and skips the rest.

## CRDs that Helm does not own

Helm installs a chart's `crds/` directory only on the first install and never upgrades it, and a CRD that a
release owns is deleted (together with every object of that kind) when the release is uninstalled or an
atomic first install is rolled back. Many teams therefore apply CRDs themselves with `kubectl`, before the
release. hfm can do that step for you.

Put a `crds.yaml` next to your helmfile. Each top-level key is a release name; hfm reads the file on every
diff, so there is nothing to reload:

```yaml
# crds.yaml, next to helmfile.yaml(.gotmpl)
gateway:                          # release name in the helmfile
  ref: v2.9.2                     # replaces {ref} in sources; keep it equal to the chart version
  sources:                        # URLs or paths (relative to this file), one kubectl -f each
    - https://raw.githubusercontent.com/acme/gateway/{ref}/deploy/crds.yaml
  extra:                          # other sets the release needs; applied first, in name order
    gateway-api:
      ref: v1.7.0                 # each set has its own ref
      sources:
        - https://github.com/kubernetes-sigs/gateway-api/releases/download/{ref}/standard-install.yaml
  force_conflicts: false          # optional, see below

db-operator:                      # a kustomize release: keep ref equal to the tag in its kustomization
  ref: 4f1c2e7
  sources:
    - https://raw.githubusercontent.com/acme/db-operator/{ref}/config/crd/bases/acme.io_databases.yaml
    - crds/acme.io_backups.yaml
```

When you diff a release that the file lists, hfm adds a **CRDs** card (badge *CRD · kubectl*) next to the
release's cards:

- CRDs are cluster-scoped, so there is one card per kube context, not per environment: two environments on
  one cluster share it. The card is marked **Prod** when any of those environments is production.
- The card runs `kubectl --context <ctx> diff --server-side -f <source> …` and shows the changed and added
  objects. Server-side apply is used because large CRDs do not fit the annotation that client-side apply
  writes.
- On **Apply**, selected CRD cards run first, `kubectl … apply --server-side` with exactly the sources the
  diff compared (a `crds.yaml` edited in between does not change what is applied). If the CRDs fail, the
  releases after them are skipped.
- Sync scans (**Rescan clusters**) compare releases only; CRDs are checked when you diff.

`force_conflicts: true` adds `--force-conflicts` to diff and apply. Without it, a field owned by another
field manager stops the card with `Error from server (Conflict)`. That is what you see on CRDs that were
first applied client-side (owner `kubectl-client-side-apply`): if nothing but your own kubectl manages
them, set the flag for that release; otherwise find out who owns the field first
(`kubectl get crd <name> --show-managed-fields -o yaml`). One kubectl call covers all sources of a
release, so the flag on an `extra` set applies to the whole release.

A broken `crds.yaml` fails the diff with its parse error; a missing one turns the feature off, and so does a
`crds.yaml` that is a Kubernetes manifest instead of this list. hfm needs
`kubectl` on the `PATH` for CRD cards. On Windows `kubectl diff` also needs a `diff` program on the `PATH`;
Git for Windows has one in `C:\Program Files\Git\usr\bin`. [`examples/crds.yaml`](../examples/crds.yaml) has the same example.

## Updates: new chart versions

The **Updates** tab checks whether newer chart versions exist. hfm asks Helm repositories directly and
reads the tag list of OCI registries (public registries only).

- **Helmfile** is the version in your file, **Clusters** whether every installation actually runs it,
  and **Latest** the newest version available.
- Choose a **Target version**, then open the values comparison. It sorts the chart's default values into
  what matters to you:
  - *your values that stop working*: keys you set that the new chart removed,
  - *defaults that will change*: values you don't set whose default changes,
  - *your values whose default changed*: your setting stays, but check whether you still need it.
- **Write to Helmfile** changes only the `version:` line of each selected release block, nothing else in
  the file. hfm then offers to start a diff so you can roll the new version out.

## Jobs

Every diff and apply is a job with its full output. The tab keeps the jobs of the current session, so
you can go back to a diff while you decide. Jobs are kept in memory only; a restart clears them.

## Production safety

Every environment counts as production until you mark it as **Test** in the list that the **Environments** button
opens. Before an apply to production hfm asks you to type `PROD`; diffs never ask, because they change nothing.
Your choice belongs to the environment and its cluster: a new environment, or one that moves to another cluster,
is production until you choose again. `tier: test` in the helmfile, and `test_envs` in the settings of earlier
versions, are only suggestions in that list.

You can turn the question off at the bottom of the same list. hfm then shows a red bar until you turn it on again.

## Configuration

Press **Settings** at the top of hfm to enter the path of your Helmfile and how many diffs run at once. When hfm does
not know your Helmfile yet, it asks for the path when you open it.

Everything is optional. `~/.config/palamar/hfm.yaml`:

```yaml
file: ~/src/infra/helmfile/helmfile.yaml.gotmpl   # so hfm can start from anywhere
port: 8766
concurrency: 8                                    # parallel diff runs
hosts: [hfm.mybox.internal]                       # extra host names for the UI
```

`file` and `concurrency` can also be written under `helmfile:` in the shared `palamar.yaml`; it comes before `hfm.yaml`. `--concurrency` wins over both files. What you
choose on hfm's page is saved under `helmfile:` in `palamar.yaml`, or in `hfm.yaml` when there is no
`palamar.yaml`. Only that one file counts, and if it cannot be read, everything is production. If you installed the hfm service with an earlier version, run `hfm service install` again: the old one
was started with a fixed `--concurrency`.

The helmfile is found in this order: `--file`, `$HFM_FILE`, `helmfile.file` in the shared
`palamar.yaml` (when that file exists), `file:` in the config, then
`helmfile.yaml.gotmpl`, `helmfile.yaml`, `helmfile.yml`, then `helmfile.yaml.tmpl` in the current
directory. **Reload** re-resolves a path from settings, so you can switch helmfiles without restarting.
A path passed with
`--file` or `$HFM_FILE` stays; restart hfm to change it.

## Troubleshooting

- **The page doesn't load and the log keeps repeating an error:** run `hfm logs`. If no environment
  renders at all, hfm shows no releases; run `helmfile -e <env> build` in a terminal to see the full error.
- **"cluster unreachable: <context>":** the cluster's API server didn't answer within 5 seconds: a VPN
  is off, the cluster is stopped, or the address in your kubeconfig is wrong. `kubectl --context <name>
  get ns` shows the error. A context that doesn't exist on this machine, or that you aren't logged in
  to, fails with helmfile's own error instead.
- **Every diff fails at once:** helmfile checks `needs` across all releases, so one wrong `needs` entry
  (often after renaming a release or changing its context) breaks every diff. The error names the
  missing release.
- **Port in use:** another hfm (or something else) is on 8766. `lsof -nP -iTCP:8766 -sTCP:LISTEN` shows
  what.
