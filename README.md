# ⚓️ Kube-Palamar

[Türkçe](README_TR.md) | English

Small, local web UIs for day-to-day Kubernetes operations. Each tool is a single binary that serves a UI on
`127.0.0.1`. It uses the CLIs and logins you already have (`helm`, `helmfile`, `kubectl`, `az`), so there
is no agent, no database and no stored credentials.

A *palamar* is the mooring line that ties a ship to the dock. These tools keep your clusters tied down.

| Tool | What it does | Needs |
|------|--------------|-------|
| **hfm**: Helmfile Manager | Browse the releases of a helmfile across environments. Run `diff` and `apply` per release or in bulk with live logs, see live `helm list` status and drift, check for new chart versions (Helm repos and OCI registries), preview values changes and bump versions in the helmfile. | `helmfile`, `helm` (with the `helm-diff` plugin), kube contexts |
| **kvm**: Key Vault Manager | Browse Azure Key Vault secrets by the ESO naming convention. Create new versions, enable, disable, delete, recover and purge (also in bulk). Compare secret names across test/stage/prod, and find and force-sync the ExternalSecrets that read a secret. | `az login`, optionally `kubectl` |

Linux and macOS are supported. The tools are independent, so install only the ones you need.

---

## 📦 Install

### From GitHub Releases

Download the archive for your OS and CPU from [Releases](https://github.com/ruchany13/kube-palamar/releases).
Each archive holds the binary, the license, this README and an example config.

```bash
# example: hfm on Apple silicon; pick linux_amd64, linux_arm64, darwin_amd64 or darwin_arm64
VERSION=0.1.0
curl -LO "https://github.com/ruchany13/kube-palamar/releases/download/v${VERSION}/hfm_${VERSION}_darwin_arm64.tar.gz"
tar -xzf "hfm_${VERSION}_darwin_arm64.tar.gz"
sudo install "hfm_${VERSION}_darwin_arm64/hfm" /usr/local/bin/
```

`checksums.txt` on each release holds the SHA-256 sums (`shasum -a 256 -c checksums.txt --ignore-missing`).

On macOS a binary downloaded with a browser may be quarantined. Run
`xattr -d com.apple.quarantine /usr/local/bin/hfm` once.

### With Go (1.23+)

```bash
go install github.com/ruchany13/kube-palamar/cmd/hfm@latest
go install github.com/ruchany13/kube-palamar/cmd/kvm@latest
```

### From source

```bash
git clone https://github.com/ruchany13/kube-palamar.git
cd kube-palamar
make build        # -> bin/hfm, bin/kvm
```

---

## 🚀 Usage

Both tools share the same commands:

```text
<tool> [serve]           run in the foreground (default)
<tool> start [--open]    run in the background
<tool> stop | restart | status
<tool> logs [-F]         show (or follow) the background log
<tool> version
flags: --port N, --open (open the browser)
```

### hfm

```bash
cd ~/src/infra/helmfile && hfm --open      # uses ./helmfile.yaml(.gotmpl)
hfm -f ~/src/infra/helmfile/helmfile.yaml.gotmpl start --open
```

The UI runs at http://127.0.0.1:8766. On load hfm runs `helmfile build` for every environment, then scans
all releases with `helmfile diff` in the background.

### kvm

```bash
az login
kvm start --open
```

The UI runs at http://127.0.0.1:8765. Subscriptions and vaults are discovered from your `az` session.

---

## ⚙️ Configuration

Configs are optional and live in `~/.config/palamar/<tool>.yaml`. The folder can be changed with
`$XDG_CONFIG_HOME` or `$PALAMAR_CONFIG_DIR`. Commented templates:

- [examples/hfm.yaml](examples/hfm.yaml): helmfile path, port, concurrency, test environments
- [examples/kvm.yaml](examples/kvm.yaml): prod / non-prod vaults, kube contexts per vault, env comparison apps

```bash
mkdir -p ~/.config/palamar
cp examples/hfm.yaml ~/.config/palamar/hfm.yaml
```

Environment variables: `HFM_FILE`, `HFM_PORT`, `HFM_HOSTS`, `KVM_CONFIG`, `KVM_PORT`, `KVM_HOSTS`.
Background logs and pid files are in `~/.local/state/<tool>/` (`$XDG_STATE_HOME`).

### Production safety

- **hfm**: every environment counts as production unless its helmfile values set `tier: test` or it is
  listed under `test_envs:`. Applying to a production environment needs a typed `PROD` confirmation.
- **kvm**: writes to a production vault need the vault name typed. A vault counts as production when its
  name contains `prod`, it holds `<app>-prod--` secrets, or its name has no `dev`/`test`/`tst` part.
  `prod_vaults:` and `non_prod_vaults:` override the guess.

---

## 🔒 Security notes

- The servers listen on `127.0.0.1` only. Accepted `Host` names are `127.0.0.1`, `localhost`, `*.internal`
  and the ones you add with `hosts:`.
- Every API call needs a custom header and a same-origin request. Other web pages you visit cannot drive
  the tools (CSRF / DNS rebinding protection). Responses are `no-store` and cannot be framed.
- Nothing is stored. kvm caches secret *names and metadata* in memory. Values are fetched only when you
  click **Show value**, and they are hidden again after 30 seconds.
- The tools act with your own credentials (kube contexts, `az login`). They can do whatever you can do.

---

## 🛠 Development

```bash
make test     # go test -race ./...
make lint     # go vet + gofmt check
make build    # bin/
make notes    # preview release notes (needs git-cliff)
```

Layout: `cmd/<tool>` holds the entry points, `internal/<tool>` the logic and API, `internal/core` the
shared CLI, daemon, server hardening and config code, and `web/` the embedded UIs.

### Branches and releases

- Work on a feature branch, then open a PR to `dev`. Release by merging `dev` into `main`.
- Use [Conventional Commits](https://www.conventionalcommits.org/) (`feat:`, `fix:`, `docs:` …). Release notes
  are generated from them with [git-cliff](https://git-cliff.org/).
- To release, tag `main` and push:

  ```bash
  git checkout main && git pull
  git tag v0.1.0 && git push origin v0.1.0
  ```

  The `release` workflow runs the tests, builds linux/darwin × amd64/arm64 archives and publishes a GitHub
  Release with the git-cliff notes. Tags that are not on `main` are rejected.

---

## 📄 License

[MIT](LICENSE)

## 👨‍💻 Developer

**Ruchan Yalçın**
- GitHub: [@ruchany13](https://github.com/ruchany13)
- Website: [www.ruchan.dev](https://www.ruchan.dev)
- Email: ruchany13@gmail.com
