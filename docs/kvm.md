# kvm: Key Vault Manager

[Türkçe](kvm_TR.md) | English

kvm is a window onto Azure Key Vault for teams that feed Kubernetes from Key Vault with the
[External Secrets Operator](https://external-secrets.io). It works with your `az login` session, so it
sees exactly the subscriptions and vaults you can see in the portal, and it understands the naming
convention that tells which app, environment and service a secret belongs to.

This guide walks through what you can do with it.

## Installation

kvm ships inside `palamar` (see the [README](../README.md)), where it runs under
http://127.0.0.1:8760/kvm/ next to the other tools. To install it on its own, take its archive from
the [Releases](https://github.com/ruchany13/kube-palamar/releases) page; this picks the latest one for
your machine:

```bash
VERSION=$(curl -fsSL https://api.github.com/repos/ruchany13/kube-palamar/releases/latest | sed -n 's/.*"tag_name": *"v\([^"]*\)".*/\1/p')
OS=$(uname -s | tr '[:upper:]' '[:lower:]'); ARCH=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
curl -fLO "https://github.com/ruchany13/kube-palamar/releases/download/v${VERSION}/kvm_${VERSION}_${OS}_${ARCH}.tar.gz"
tar -xzf "kvm_${VERSION}_${OS}_${ARCH}.tar.gz"
sudo install "kvm_${VERSION}_${OS}_${ARCH}/kvm" /usr/local/bin/
kvm version
```

Upgrading is the same snippet, followed by `kvm service restart` if it runs as a service. With Go,
`go install github.com/ruchany13/kube-palamar/cmd/kvm@latest` works too.

On its own, kvm has the same commands as palamar: `kvm [serve]`, `start | stop | restart`,
`status`, `logs [-F]`, `service install | uninstall | restart | status` and `version`. Its port is 8765.
The service remembers your `PATH`, `KUBECONFIG` and the `KVM_*` variables; run `kvm service install` again
after moving a CLI it needs.

## Before you start

You need the Azure CLI and a login:

```bash
az login
```

`kubectl` with your kube contexts is optional; kvm only uses it to find and sync ExternalSecrets.

Start kvm for a quick look with `kvm --open`, or install it as a service for daily use:

```bash
kvm service install --open
```

Then bookmark http://127.0.0.1:8765. Pass `--port` to use another port.

## The naming convention

kvm reads meaning from secret names. A name has three parts separated by `--`:

```text
<app>-<env>--common--<config-path>      shared by every service of the app
<app>-<env>--<service>--<config-path>   one service; overrides the common value
platform--<component>--<secret-path>    infrastructure, not tied to an app
```

For example `shop-prod--common--ConnectionStrings--Default` is the `ConnectionStrings:Default` setting of
every service of *shop* in *prod*, and `shop-prod--api--ConnectionStrings--Default` overrides it for the
*api* service only. The app and the environment contain only lowercase letters and digits.

Names that don't follow the convention still work; kvm just shows them as "other".

## Browsing a vault

Pick a subscription at the top and a vault on the left. kvm lists secret *names and metadata* only;
values are read when you ask for one.

- The chips above the list filter by app-env prefix (`shop-test`, `shop-prod`, `platform`…).
- The search box matches part of a name; tick **regex** for a regular expression.
- The status filter shows enabled or disabled secrets.
- kvm keeps the list in memory. Changes made elsewhere (the portal, the CLI) show up after **↻ Refresh**.

Click a secret to open its details: the parsed name, its versions, its tags and content type, and the
secrets it overrides or is overridden by (common versus service scope). **👁 Show value** reads the
current value and hides it again after 30 seconds.

## Creating and updating secrets

**+ New secret** opens a form that builds the name for you: choose the app-env, a scope (`common`, an
existing service or a new one) and the config key. You can write the key the way your app reads it,
`ConnectionStrings:Default` or `ConnectionStrings__Default`; kvm turns it into
`ConnectionStrings--Default`. The preview shows the final name and warns about duplicates, names of
deleted secrets and values with leading or trailing spaces. Switch to **Enter the full name** for names
outside the convention.

**Several environments at once:** when the app is mapped in Settings (see below), the form lists all of
the app's environments. Tick the ones you want and give each its own value, or tick **Same value in all
selected environments**. kvm creates one secret per environment, each in its own vault.

To change a value, open the secret and set a new value; Key Vault keeps the old one as a previous
version. Content type and tags are kept unless you change them.

## Bulk actions

Tick secrets in the list (or **Select all listed**) and use the bar that appears to disable, enable or
delete them together, up to 500 at a time. The result shows which ones worked and which didn't.

Deleted secrets go to the **Deleted** tab, where you can **Recover** them, or **Purge** them for good when
the vault has no purge protection. Purging cannot be undone.

## Comparing environments

**⇄ Compare envs** answers "what does prod lack that test has?". Pick an app and a *base* environment.
kvm takes every secret of the base environment, strips the `<app>-<env>--` prefix and looks the rest up
in the other environments' vaults. Each cell shows whether the secret exists there, is disabled or is
missing. Only names are compared, never values.

- **Per scope** narrows the table to one service.
- **Only missing / disabled** hides the rows that are fine everywhere.
- Secrets that exist elsewhere but not in the base environment are listed separately.
- **Copy Markdown** copies the table, handy for a ticket or a review.

The comparison needs to know each environment's vault, which is what Settings is for.

## Settings

**⚙ Settings** edits `~/.config/palamar/kvm.yaml`, or kvm's part of the shared `palamar.yaml` when that
file exists (the page says which). Saving keeps the previous file as `.bak`, and kvm picks the change up
immediately. With the shared file, an app's environments and vaults are the products and environments
that palamar's **⚙ Shared settings** and pgp see too, and a vault of a `prod: true` environment counts
as production.

**Apps.** One card per app: its name (the secret prefix) and its environments with their vaults, in the
order you want the comparison columns. Two environments may share a vault, for example test and stage.
The vault fields suggest the vaults of the current subscription, but you can type any name.

```yaml
apps:
  shop:
    test: kv-shop-test-01
    stage: kv-shop-test-01
    prod: kv-shop-prod-01
```

**Production guard.** Writing to a production vault (create, update, enable, disable, delete, recover,
purge) asks you to type the vault's name. kvm guesses whether a vault is production: its name contains
`prod`, it holds `<app>-prod--` secrets, or its name has no `dev`, `test` or `tst`. The two lists on the
page settle any doubt: *Always production* and *Never production*.

**Kube contexts.** To find the ExternalSecrets that read a vault, kvm needs the cluster. Without an
entry it looks through your contexts for a ClusterSecretStore that points at the vault; an entry here
skips the search.

**Importing earlier settings.** If `~/.config/ops/config.yaml` from the earlier Python tools
(ops-portal / opskit) exists, the page offers to import it: products become apps, vaults of `prod: true`
environments become production vaults, and a vault read from a single context gets that context.
Nothing is written until you review the result and press **Save**.

## ExternalSecrets and force-sync

From a secret's details kvm can show the ExternalSecrets in your clusters that read it, with their
status and last sync time. After changing a value, **force-sync** asks those ExternalSecrets to refresh
now instead of waiting for their refresh interval, so the pods get the new value sooner. Your app still
has to read it again, usually after a restart.

## Security

- kvm only listens on `127.0.0.1` and accepts requests only from its own page.
- Secret values are never cached or written to disk; a shown value is hidden after 30 seconds.
- kvm acts with your Azure permissions. A vault you cannot read in the portal stays unreadable here.

## Troubleshooting

- **"Azure CLI (az) not found" or no subscriptions:** install the Azure CLI and run `az login`. As a
  service, kvm uses the `PATH` you had when you ran `kvm service install`; reinstall after moving `az`.
- **Compare envs shows "No apps are set up yet":** add the app in Settings.
- **The create form doesn't offer other environments:** the app-env you picked isn't in an app's
  mapping in Settings.
- **403 on a vault:** your account has no data access to it (RBAC role or access policy).
