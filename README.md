# ⚓️ Kube-Palamar

[Türkçe](README_TR.md) | English

Hello and welcome. A *palamar* is the thick rope used to tie a ship to the dock. It is a sailor's word that has been in
use since Ottoman times. The Palamar application ties the ships that carry our containers to the dock, too. Once they are
tied up, you can do any maintenance you like :)

The problems that led to this application: the commands I didn't want to type in the terminal again and again while
working in \*Ops, and the applications made for operations teams that did too little or didn't meet my needs, which I
couldn't use comfortably from a single interface with MCP support. About the MCP support: your agent can ask palamar
about the state of your releases and secrets. Making changes stays with you. The MCP support is still being developed.

The application runs on your own computer and listens only on `127.0.0.1`. You don't need to install anything in your
cluster or in Azure for palamar; it can work with every environment you can reach with your kubeconfig and the Azure CLI.
Behind it are the commands you already use, `helmfile`, `helm`, `kubectl` and `az`, and it runs them with your own login.
So whatever your permissions allow you to do, palamar can do as well.

There are 4 tools in palamar at the moment. You can use the ones you need and turn the others off, but I recommend having
a look at those, too.

**hfm, the Helmfile Manager.** You show it your helmfile, and the releases of all your environments come to one page. You
see what is installed in the cluster next to what the helmfile wants. You can run `diff` and `apply` for one release or
for several together and watch the output live. It also finds new chart versions and writes them into your helmfile when
you say so.

**kvm, the Key Vault Manager.** An easier way to work with Azure Key Vault. You pick a vault, then search, read and edit
the secrets, in bulk if you like. It asks you before it changes anything in a production vault. It can compare
environments, and if you use the External Secrets Operator, it finds the ExternalSecrets that read a secret and syncs
them right away.

**pgp, the PG Provision Manager.** This one is optional, and mostly useful for teams with many services. It creates the
PostgreSQL role and database of each service with the right grants, and prepares the connection string. If you turn Key
Vault on, it stores the connection strings there. If you don't, it shows them once in the page.

**bgm, the Budget Manager.** It shows what is in your Azure subscriptions, one by one or together, and what it costs. Each
kind of resource (AKS, PostgreSQL, PVC, Redis…) is one row with its number and its cost over the last one to six months,
and opens into the resources behind it. The report tells what was spent and what changed, as a PDF or in Excel. The
recommendations show what you could do to pay less: disks nobody uses, reservations that are paid for and idle, node
pools and PostgreSQL servers that are too large. Each one says how much it would save, how that was worked out and what
to check first. bgm only reads; making the change stays with you.

Designed by Ruchan, produced by Claude. \*This page was written by Ruchan.

## Requirements

palamar itself is a single binary with nothing to install around it. The tools do their work with commands
that must be on your `PATH`, so you only need the ones for the tools you use:

| Tool | Needs | Optional |
|---|---|---|
| **hfm** | `helmfile`, `helm`, the `helm-diff` plugin, a kubeconfig with your clusters | `kubectl`: skips clusters that do not answer instead of waiting for a timeout. Required for the CRDs in a `crds.yaml` |
| **kvm** | Azure CLI (`az`) and `az login` | `kubectl`: finds and syncs ExternalSecrets |
| **pgp** | network access to your PostgreSQL servers (16 or newer) | Azure CLI and `az login`: only with Key Vault turned on |
| **bgm** | Azure CLI (`az`) and `az login`, with the Reader and Cost Management Reader roles | `kubectl`: names the PVC of a disk that carries no tag |

```powershell
# Windows (PowerShell)
winget install Helm.Helm
winget install Kubernetes.kubectl
winget install Microsoft.AzureCLI
winget install Git.Git          # for the diff command, see below
scoop install helmfile          # https://scoop.sh
```

```bash
# macOS (Homebrew)
brew install helm helmfile kubernetes-cli
brew install --cask azure-cli
```

On Linux, follow the official pages: [helm](https://helm.sh/docs/intro/install/),
[helmfile](https://github.com/helmfile/helmfile#installation),
[kubectl](https://kubernetes.io/docs/tasks/tools/),
[Azure CLI](https://learn.microsoft.com/cli/azure/install-azure-cli-linux).

For hfm, then add the [helm-diff](https://github.com/databus23/helm-diff#install) plugin:

```bash
helm plugin install https://github.com/databus23/helm-diff --verify=false
```

Helm 4 refuses to install a plugin from a git address without `--verify=false`, which skips the signature
check; the helm-diff page shows how to install a verified copy. Helm 3 does not know the flag, so leave it out.

On Windows, comparing CRDs also needs a `diff` command. Git for Windows has one; add
`C:\Program Files\Git\usr\bin` to your `PATH`.

Open a new terminal and check what you installed:

```bash
helmfile --version
helm version
helm plugin list      # lists diff
kubectl version --client
az version
```

palamar's setup page shows the same at a glance. If you install a command while palamar runs, open a new
terminal and run `palamar restart`; if it runs as a service, run `palamar service install` again.

## Installation

palamar is a single file. On macOS and Linux you can paste the commands below as they are. They find the latest version
and the right archive for your machine:

```bash
VERSION=$(curl -fsSL https://api.github.com/repos/ruchany13/kube-palamar/releases/latest | sed -n 's/.*"tag_name": *"v\([^"]*\)".*/\1/p')
OS=$(uname -s | tr '[:upper:]' '[:lower:]'); ARCH=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
curl -fLO "https://github.com/ruchany13/kube-palamar/releases/download/v${VERSION}/palamar_${VERSION}_${OS}_${ARCH}.tar.gz"
tar -xzf "palamar_${VERSION}_${OS}_${ARCH}.tar.gz"
sudo install "palamar_${VERSION}_${OS}_${ARCH}/palamar" /usr/local/bin/
palamar version
```

I suggest running this in a folder like `~/Downloads`, because you can delete the archive and the unpacked folder
afterwards. To upgrade, run the same commands again and then `palamar service restart`.

If you are on Windows, run this in PowerShell and then open a new terminal, so that it finds the `palamar` command. If
you are upgrading, run `palamar stop` first, because Windows doesn't overwrite a program that is running:

```powershell
$Version = (Invoke-RestMethod https://api.github.com/repos/ruchany13/kube-palamar/releases/latest).tag_name.TrimStart('v')
$Arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$Name = "palamar_${Version}_windows_${Arch}"
Invoke-WebRequest "https://github.com/ruchany13/kube-palamar/releases/download/v$Version/$Name.zip" -OutFile "$Name.zip"
Expand-Archive "$Name.zip" -DestinationPath .
$Bin = "$env:LOCALAPPDATA\Programs\palamar"
New-Item -ItemType Directory -Force $Bin | Out-Null
Copy-Item "$Name\palamar.exe" $Bin -Force
$UserPath = [Environment]::GetEnvironmentVariable('Path', 'User')
if ($UserPath -notlike "*$Bin*") { [Environment]::SetEnvironmentVariable('Path', "$UserPath;$Bin", 'User') }
```

If you don't want to deal with commands, you can download the archive yourself from the
[Releases](https://github.com/ruchany13/kube-palamar/releases) page. It has builds for Linux, macOS and Windows, for
Intel/AMD and ARM.

If you get stuck somewhere:

- If `palamar version` gives an error, you probably have an older install with the same name in your `PATH`.
  `type -a palamar` shows which one runs.
- If you downloaded the file with a browser, macOS may have put it in quarantine. Run
  `xattr -d com.apple.quarantine /usr/local/bin/palamar` once and it is fine.
- The Windows build is not signed, so SmartScreen may warn you. Choose **More info → Run anyway**.
- If you want to verify the download, get `checksums.txt` from the same release into the same folder and run
  `shasum -a 256 -c checksums.txt --ignore-missing`.

If you have Go 1.26 or newer, `go install github.com/ruchany13/kube-palamar/cmd/palamar@latest` works too. If you want to
run one of the tools on its own, without palamar, its guide shows how to build it: [hfm](docs/hfm.md),
[kvm](docs/kvm.md), [pgp](docs/pgp.md), [bgm](docs/bgm.md).

## Getting started

If it is installed, let's start it:

```bash
palamar --open
```

The **Set up palamar** page will open in your browser. Here you tick the tools you want to use. Next to each tool you can
see if the commands it needs (like `helmfile` or `az`) are installed. If something is missing, the
[Requirements](#requirements) show how to install it.

If you used the tools on their own before, palamar finds their settings and tells you on the same page, in one line, what
it takes over. Then click **Start**, and that's all. palamar writes `~/.config/palamar/palamar.yaml` itself. If you
already have a `palamar.yaml`, it doesn't touch it.

After that you will see a card for each tool at http://127.0.0.1:8760. hfm may need a moment, because it first renders
all the environments in your helmfile. If a tool can't start, its card says why. Fix the problem and click **Retry**, you
don't have to restart palamar.

Now you can open a tool. It will ask you for what it needs; hfm, for example, asks where your helmfile is if it doesn't
know. To turn tools on or off later, go to **Tools** on the **Shared settings** page.

Each tool also has a detailed guide: [hfm](docs/hfm.md), [kvm](docs/kvm.md), [pgp](docs/pgp.md), [bgm](docs/bgm.md).

## Keeping it running

A terminal is fine for a quick look, but palamar stops when it closes. For daily use install it as a
service. It then starts when you log in, restarts if it ever crashes, and you only need a bookmark:

```bash
palamar service install --open
```

Pass `--port` to use another port than 8760. On macOS this creates a launchd agent in
`~/Library/LaunchAgents`, and on Linux a systemd user unit in `~/.config/systemd/user`.

- The service remembers your current `PATH`, `KUBECONFIG` and the `PALAMAR_*`, `HFM_*`, `KVM_*`,
  `PGP_*` and `BGM_*` variables, because launchd and systemd start programs with an almost empty environment. If you
  later install `helmfile` or `az` somewhere else, run `palamar service install` again.
- `palamar service status` tells you whether it runs, `palamar logs -F` follows its log, and
  `palamar service uninstall` removes it.
- On Windows there is no `palamar service` yet. `palamar start` keeps running after the terminal closes, until
  you sign out. To start it at login, press Win+R, open `shell:startup` and put a shortcut to
  `palamar.exe start` there.
- On a Linux server without a desktop login, run `loginctl enable-linger $USER` once so that user
  services run without an open session.

All commands at a glance (every tool has the same ones):

```text
palamar [serve]                    run in the foreground (default)
palamar start | stop | restart     run in the background until reboot
palamar status | logs [-F]         check it, read the log
palamar service install [--port N] run at login as a service
palamar service uninstall | restart | status
palamar mcp                        read-only MCP server for an AI assistant (palamar only)
palamar version
```

## Shared settings

palamar keeps one settings file, `~/.config/palamar/palamar.yaml` (`$PALAMAR_CONFIG` points elsewhere;
`$PALAMAR_CONFIG_DIR` or `$XDG_CONFIG_HOME` can change the default directory).
It describes your products and their environments once:

```yaml
products:
  shop:
    environments:
      test:
        vault: kv-shop-test-01
        kube_context: shop-test
        postgres: shop-test     # a server under pgp.servers
      prod:
        vault: kv-shop-prod-01
        kube_context: shop-prod
        prod: true
helmfile:
  file: ~/src/infra/helmfile/helmfile.yaml.gotmpl
pgp:
  servers:
    shop-test: {admin_host: pg-shop-test.example.internal, app_host: shop-test-pooler.db.svc.cluster.local, app_port: 5432}
```

The vault you enter for an environment is what kvm compares and writes to, and where pgp stores the
connection strings. `prod: true` makes both ask for confirmation before writing. You rarely edit the
file by hand, because each tool edits its part under **Settings**: hfm the helmfile, kvm the products with their
environments and which vaults are production, and pgp the PostgreSQL servers and the service list. **Shared settings**
has what belongs to all of them: the language, which tools are on, and where the file is. `kube_context` is read by kvm
and bgm and is written in the file. All of them write the same file, keep the previous one as `palamar.yaml.bak`, and
refuse to save if someone else changed it in the meantime. kvm and pgp pick changes up right away, hfm on
**Reload**.

The pages are in English and in Turkish: pick one under **Language** on the **Shared settings** page. It changes
every tool at once and is remembered by the browser. Logs, the command line and what Azure, Helm or kubectl say stay
in English. A tool that runs on its own has the switch in its top bar.

`naming:` is for teams whose Key Vault secrets are not called `<app>-<env>--<scope>--<key>`: it sets the template
of the names and the prefixes of infrastructure secrets. Without it nothing changes; see
[kvm's guide](docs/kvm.md#your-own-names).

`tools:` lists the tools palamar shows; without it all of them are on, except pgp, which is on only when it has
settings. Turn it on under **Tools** on the **Shared settings** page. A tool that is off is not started
and leaves the portal and the top bar, and its settings stay in the file.

If you don't have the file yet, palamar writes it when you finish the setup. If it finds the tools' own files
(`kvm.yaml`, `pgp.yaml`, `hfm.yaml`) or `~/.config/ops/config.yaml` from the earlier Python tools, it takes over the
settings in them. [examples/palamar.yaml](examples/palamar.yaml) is a commented example (named `palamar.yaml` at the
root of the release archive).

palamar itself always works with `palamar.yaml`. If you run hfm, kvm or pgp on its own, without palamar, and the file
doesn't exist, the tool uses its own file in `~/.config/palamar/`. Once `palamar.yaml` exists, it reads that one.
Logs and pid files are kept in `~/.local/state/<tool>/` (or `$XDG_STATE_HOME/<tool>/`).

## AI assistants (MCP)

An AI assistant on your computer can ask palamar what has drifted, what a diff would change or which secrets
an environment lacks. It is read-only and never sees secret values from the vault:

```bash
claude mcp add palamar -- palamar mcp
```

The [MCP guide](docs/mcp.md) covers other clients, the tools and what is and is not protected.

## Security

The tools are built to be safe on a laptop that also browses the web:

- They listen only on `127.0.0.1`. The only accepted host names are `127.0.0.1`, `localhost`,
  `*.internal` and any you add with `hosts:`.
- API requests require a custom header and reject a foreign browser Origin, helping protect against
  cross-site requests; the host allow-list also limits DNS rebinding. These are not authentication:
  other local processes can call the API. Responses are not cached and the page cannot be embedded.
- Writes to production ask you to type a confirmation first.
- Settings hold names and addresses, not secret values. kvm reads a value when you click **Show value**
  and hides it after 30 seconds; pgp keeps generated connection strings in memory only. If you choose
  **Remember**, pgp saves the admin password in the OS keychain or an encrypted file; see the
  [pgp guide](docs/pgp.md#saved-admin-passwords). bgm keeps the monthly cost of your resources on this computer;
  see the [bgm guide](docs/bgm.md#what-is-stored).
- They act with your credentials, so they can do whatever you can do. Treat them like your terminal.

## Development

```bash
make test     # go test -race ./...
make lint     # go vet and a gofmt check
make e2e      # browser tests on the demo data (needs Node.js)
make build    # binaries in bin/
make notes    # preview the release notes (needs git-cliff)
```

To try the pages without a cluster or an Azure login, run the demo server:

```bash
make demo                                  # http://127.0.0.1:8770
go run ./cmd/palamar-demo --dir ./tmp-demo # keep and edit the demo files in a directory of your own
```

It is hfm, kvm and bgm on a made-up helmfile, clusters, Key Vaults and costs from `internal/demo/data`. It never runs
`helmfile`, `helm`, `kubectl` or `az`, so it cannot reach a real cluster or vault. Diff, apply, version
updates and secret changes work and are forgotten when it stops. `cluster.yaml` (deployed releases, chart
versions), `azure.yaml` (vaults, secrets) and `budget.yaml` (resources, costs) set the cases to show. Files you edit with `--dir` are read at
the next start. Never put real names or values into `internal/demo/data`. pgp is not in the demo.

The documentation website is in `site/`. Its pages are made from this README and `docs/`, so change the texts there.
`make site` builds it and fails on a broken link; `make screenshots` takes the pictures in `docs/images` again from the
demo data. Both need Node.js 24.

`cmd/<tool>` holds the entry points, `internal/<tool>` the logic and API of each tool, `internal/palamar`
the combined server, `internal/core` the parts every tool shares (command line, background service,
hardened HTTP server, settings files, Key Vault client) and `web/` the embedded pages. A new tool gets
`serve`, `start`, `service` and the rest for free by using `internal/core/cli`. To add it to palamar,
add one entry to the tool list in `cmd/palamar/main.go` with its name, title, a one-line description
and the commands it needs. The portal, the top bar, Alt+N, setup and the Tools list are built from that
list.
How the pages look and speak is in [DESIGN.md](DESIGN.md); `go test ./web` guards it.

Work happens on feature branches that are merged into `dev`; `dev` is merged into `main` for a release.
Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/) (`feat:`, `fix:`,
`docs:` …), because the release notes are generated from them with [git-cliff](https://git-cliff.org/).

To publish a release, replace `vX.Y.Z` with a new version, then tag `main` and push the tag:

```bash
git checkout main && git pull
git tag vX.Y.Z && git push origin vX.Y.Z
```

GitHub Actions then runs the tests, builds the palamar archives for Linux, macOS and Windows and publishes
the release with its notes. Stable tags must be on `main`; `vX.Y.Z-dev.N` tags on `dev` publish
pre-releases that are not marked as latest.

## License

[MIT](LICENSE)

## Author

**Ruchan Yalçın**
- GitHub: [@ruchany13](https://github.com/ruchany13)
- Website: [www.ruchan.dev](https://www.ruchan.dev)
- Email: ruchany13@gmail.com
