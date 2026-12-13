# ⚓️ Kube-Palamar

[Türkçe](README_TR.md) | English

A *palamar* is the thick rope that ties a ship to the dock. This repo is a small set of tools that do the
same for the clusters I look after: simple web UIs I keep open next to the terminal for the everyday
Kubernetes chores that are tedious on the command line.

Each tool is one binary. It starts a web page on your own machine (`127.0.0.1`) and does its work with the
CLIs and logins you already have: `helmfile`, `helm`, `kubectl`, `az`. There is no agent to install in the
cluster, no database and no stored credentials. What you can do on the command line is exactly what you
can do in the UI.

Right now there are two tools:

**hfm, the Helmfile Manager.** Point it at a helmfile and you get every release across all environments
on one page. You can run `diff` and `apply` for one release or many at once and watch the output live. It
shows what is actually deployed (`helm list`) next to what the helmfile wants, so drift stands out. It also
checks Helm repos and OCI registries for newer chart versions, shows how the default values change between
two versions, and writes the new version into your helmfile when you are happy with it.

**kvm, the Key Vault Manager.** A friendlier window onto Azure Key Vault secrets that follow the External
Secrets Operator naming convention. Search and filter, create new versions, enable, disable, delete,
recover and purge (one by one or in bulk), and compare which secrets exist in test, stage and prod. It can
also find the ExternalSecrets that read a secret and force them to sync.

Both run on macOS and Linux. They don't depend on each other, so install just the one you need.

## Installation

The easiest way is to grab a build from the [Releases](https://github.com/ruchany13/kube-palamar/releases)
page. There is an archive per tool for Linux and macOS, on both Intel/AMD and ARM. Each one contains the
binary, this README and an example config. The snippet below picks the latest release and the right
archive for your machine.

**hfm:**

```bash
VERSION=$(curl -fsSL https://api.github.com/repos/ruchany13/kube-palamar/releases/latest | sed -n 's/.*"tag_name": *"v\([^"]*\)".*/\1/p')
OS=$(uname -s | tr '[:upper:]' '[:lower:]'); ARCH=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
curl -fLO "https://github.com/ruchany13/kube-palamar/releases/download/v${VERSION}/hfm_${VERSION}_${OS}_${ARCH}.tar.gz"
tar -xzf "hfm_${VERSION}_${OS}_${ARCH}.tar.gz"
sudo install "hfm_${VERSION}_${OS}_${ARCH}/hfm" /usr/local/bin/
hfm version
```

**kvm** is the same, with `kvm` in place of `hfm`:

```bash
VERSION=$(curl -fsSL https://api.github.com/repos/ruchany13/kube-palamar/releases/latest | sed -n 's/.*"tag_name": *"v\([^"]*\)".*/\1/p')
OS=$(uname -s | tr '[:upper:]' '[:lower:]'); ARCH=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
curl -fLO "https://github.com/ruchany13/kube-palamar/releases/download/v${VERSION}/kvm_${VERSION}_${OS}_${ARCH}.tar.gz"
tar -xzf "kvm_${VERSION}_${OS}_${ARCH}.tar.gz"
sudo install "kvm_${VERSION}_${OS}_${ARCH}/kvm" /usr/local/bin/
kvm version
```

Run it from a scratch directory such as `~/Downloads`; the archive and the unpacked folder can be deleted
afterwards. Upgrading is the same command; if the tool runs as a service, follow it with
`hfm service restart` (or `kvm service restart`).

Every release also has a `checksums.txt` if you want to verify the download
(`shasum -a 256 -c checksums.txt --ignore-missing`). If you download with a browser instead of `curl`,
macOS may quarantine the file; `xattr -d com.apple.quarantine /usr/local/bin/hfm` fixes that once.

If `hfm version` prints an unknown-command error, an older install of the same name comes first in your
`PATH`. `type -a hfm` shows which one runs; remove the old one.

If you have Go 1.23 or newer, `go install` works as well:

```bash
go install github.com/ruchany13/kube-palamar/cmd/hfm@latest
go install github.com/ruchany13/kube-palamar/cmd/kvm@latest
```

Or build from source with `make build`, which puts the binaries in `bin/`.

## Getting started

hfm needs `helmfile`, `helm` and the `helm-diff` plugin. Go to the directory of your helmfile and start
it:

```bash
cd ~/src/infra/helmfile
hfm --open
```

The page opens at http://127.0.0.1:8766. hfm renders every environment first, then runs a `diff` for all
releases in the background, so the first results take a moment.

kvm only needs an Azure CLI login. `kubectl` is optional and only used for the ExternalSecret features:

```bash
az login
kvm --open
```

It opens at http://127.0.0.1:8765 and finds your subscriptions and vaults on its own. To compare an
app's secrets across environments, or to create a secret in all of them at once, tell kvm which vault
belongs to which environment under **⚙ Settings**.

The [hfm guide](docs/hfm.md) and the [kvm guide](docs/kvm.md) walk through everything each tool does.

## Keeping it running

Running a tool in a terminal is fine for a quick look, but it stops when the terminal closes. For daily use
install it as a service. It then starts when you log in, restarts if it ever crashes, and you only need a
bookmark:

```bash
hfm service install -f ~/src/infra/helmfile/helmfile.yaml.gotmpl
kvm service install
```

By default the usual port is used (hfm 8766, kvm 8765). Pick another one with `--port`:

```bash
hfm service install --port 9000
```

On macOS this creates a launchd agent in `~/Library/LaunchAgents`, and on Linux a systemd user unit in
`~/.config/systemd/user`. A few things worth knowing:

- The service remembers your current `PATH`, `KUBECONFIG` and the tool's own `HFM_*`/`KVM_*` variables,
  because launchd and systemd start programs with an almost empty environment. If you later install
  `helmfile` or `az` somewhere else, just run `service install` again.
- After upgrading a binary, `hfm service restart` picks up the new version.
- `hfm service status` tells you whether it runs, and `hfm logs -F` follows its log.
- `hfm service uninstall` stops it and removes it.
- On a Linux server without a desktop login, run `loginctl enable-linger $USER` once so that user services
  run without an open session.

If you only want it in the background until the next reboot, `hfm start` / `hfm stop` still work.

All commands at a glance:

```text
hfm [serve]                    run in the foreground (default)
hfm start | stop | restart     run in the background until reboot
hfm status | logs [-F]         check it, read the log
hfm service install [--port N] run at login as a service
hfm service uninstall | restart | status
hfm version
```

kvm has the same commands. `--open` opens the browser after starting.

## Configuration

Nothing has to be configured. When you want defaults, put a config file in `~/.config/palamar/`
(`$XDG_CONFIG_HOME` and `$PALAMAR_CONFIG_DIR` are honored). The [examples](examples) folder has commented
templates to start from:

```bash
mkdir -p ~/.config/palamar
cp examples/hfm.yaml ~/.config/palamar/hfm.yaml
```

For hfm, the most useful setting is `file:`, the path of your helmfile, so you can start it from anywhere.

kvm has a **Settings** page for its file, so you rarely need to edit it by hand. There you map each app's
environments to their vaults (`apps:`), settle which vaults count as production and which cluster reads a
vault. Saving keeps the previous file as `kvm.yaml.bak`. If you used the earlier Python tools, the page
offers to import their settings from `~/.config/ops/config.yaml`. kvm reads its file again on every
change, so no restart is needed.

A few environment variables do the same job: `HFM_FILE`, `HFM_PORT`, `HFM_HOSTS`, `KVM_CONFIG`,
`KVM_PORT` and `KVM_HOSTS`. Logs and pid files are kept in `~/.local/state/<tool>/`.

### Which cluster does hfm talk to?

Exactly the one helmfile would use: the release's `kubeContext`, or `helmDefaults.kubeContext`. If your
helmfile sets neither, every environment goes to your *current* kube context, which is rarely what you
want when you manage several clusters. The usual fix is one line per release that takes the context from
an environment value:

```yaml
environments:
  prod:
    values:
      - cluster: prod-cluster

releases:
  - name: my-app
    kubeContext: "{{ .Values.cluster }}"
```

### Guard rails for production

Both tools assume production unless told otherwise, and ask you to type a confirmation first.

In hfm every environment counts as production unless its values contain `tier: test` or it is listed under
`test_envs:` in the config. Applying to production asks you to type `PROD`.

In kvm, writing to a production vault asks you to type the vault name. A vault is treated as production
if its name contains `prod`, if it holds `<app>-prod--` secrets, or if its name has no `dev`, `test` or
`tst` in it. `prod_vaults:` and `non_prod_vaults:` in the config settle any doubt.

## Security

The tools are built to be safe on a laptop that also browses the web:

- They listen only on `127.0.0.1`. The only accepted host names are `127.0.0.1`, `localhost`,
  `*.internal` and any you add with `hosts:`.
- Every API call needs a custom header and has to come from the page itself, so another website you have
  open cannot send requests to them (no CSRF, no DNS rebinding). Responses are never cached and the page
  cannot be embedded in a frame.
- No secret is ever written to disk. kvm keeps secret *names and metadata* in memory; a value is only fetched
  when you click **Show value**, and it is hidden again after 30 seconds.
- They act with your credentials, so they can do whatever you can do. Treat them like your terminal.

## Development

```bash
make test     # go test -race ./...
make lint     # go vet and a gofmt check
make build    # binaries in bin/
make notes    # preview the release notes (needs git-cliff)
```

The code is laid out simply: `cmd/<tool>` holds the entry points, `internal/<tool>` the logic and API,
`internal/core` the parts every tool shares (command line, background service, hardened HTTP server,
config), and `web/` the embedded pages. A new tool gets `serve`, `start`, `service` and the rest for free by
using `internal/core/cli`.

Work happens on feature branches that are merged into `dev`; `dev` is merged into `main` for a release.
Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/) (`feat:`, `fix:`,
`docs:` …), because the release notes are generated from them with [git-cliff](https://git-cliff.org/).

To publish a release, tag `main` and push the tag:

```bash
git checkout main && git pull
git tag v0.2.0 && git push origin v0.2.0
```

GitHub Actions then runs the tests, builds the archives for Linux and macOS and publishes the release
with its notes. A tag that is not on `main` is rejected.

## License

[MIT](LICENSE)

## Author

**Ruchan Yalçın**
- GitHub: [@ruchany13](https://github.com/ruchany13)
- Website: [www.ruchan.dev](https://www.ruchan.dev)
- Email: ruchany13@gmail.com
