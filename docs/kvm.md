# kvm: Key Vault Manager

[Türkçe](kvm_TR.md) | English

kvm is a clearer window onto Azure Key Vault. It works with your `az login` session, so it sees exactly the
subscriptions and vaults you can see in the portal. You choose how much of it you use:

1. **Your vaults** as a list you can search, with each value one click away. A new installation starts with this.
2. **Your own filters**, such as `abc-def*`, as buttons above the list.
3. **The name layout**, if your secret names say which app, environment and service they belong to.

Separately, kvm can sync the ExternalSecrets that read a secret, if you use the
[External Secrets Operator](https://external-secrets.io).

## Installation

kvm ships inside `palamar` (see the [README](../README.md)), where it runs under
http://127.0.0.1:8760/kvm/ next to the other tools.
Releases carry only palamar. To run kvm on its own, build it with Go 1.26 or newer:

```bash
go install github.com/ruchany13/kube-palamar/cmd/kvm@latest
kvm version
```

Upgrading is the same command, followed by `kvm service restart` if it runs as a service.

On its own, kvm has the same commands as palamar: `kvm [serve]`, `start | stop | restart`,
`status`, `logs [-F]`, `service install | uninstall | restart | status` and `version`. Its port is 8765.
The service remembers your `PATH`, `KUBECONFIG` and the `KVM_*` variables; run `kvm service install` again
after moving a CLI it needs.

## Before you start

You need the Azure CLI ([how to install it](../README.md#requirements)) and a login:

```bash
az login
```

`kubectl` with your kube contexts is optional; kvm only uses it to find and sync ExternalSecrets.

Start kvm for a quick look with `kvm --open`, or install it as a service for daily use:

```bash
kvm service install --open
```

Then bookmark http://127.0.0.1:8765. Pass `--port` to use another port.

## Browsing a vault

Pick a subscription at the top and a vault on the left. kvm lists secret *names and metadata* only;
values are read when you ask for one.

- The search box matches part of a name. With a `*` it matches the whole name: `abc-def*` finds the names that
  start with `abc-def`. Tick **regex** for a regular expression.
- The buttons above the list are your [filters](#filters).
- The status filter shows enabled or disabled secrets.
- kvm keeps the list in memory. Changes made elsewhere (the portal, the CLI) show up after **↻ Refresh**.

Click a secret to open its details: its versions, its tags and its content type. **👁 Show value** reads the
current value and hides it again after 30 seconds.

## Filters

A filter is a button above the list with the number of secrets it finds. Type a pattern such as `abc-def*` in the
search box and press **☆ Save as filter**, or add it under **Filters** in Settings. `*` stands for any text, and
upper and lower case do not matter.

You can give a filter a name: `platform--*` can be shown as *Infra*. Only the button gets that name; the secrets in
the vault keep theirs. A filter that finds nothing in a vault is not shown there.

```yaml
keyvault:
  filters:
    - {match: "platform--*", label: Infra}
    - {match: "abc-def*"}
```

## Creating and updating secrets

**+ New secret** asks for a name and a value. It warns about a name that exists already, the name of a deleted
secret, and a value with leading or trailing spaces.

To change a value, open the secret and set a new value; Key Vault keeps the old one as a previous
version. Content type and tags are kept unless you change them.

## Bulk actions

Tick secrets in the list (or **Select all listed**) and use the bar that appears to disable, enable or
delete them together, up to 500 at a time. The result shows which ones worked and which didn't.

Deleted secrets go to the **Deleted** tab, where you can **Recover** them, or **Purge** them for good when
the vault has no purge protection. Purging cannot be undone.

## ExternalSecrets and force-sync

From a secret's details kvm can show the ExternalSecrets in your clusters that read it, with their
status and last sync time. After changing a value, **force-sync** asks those ExternalSecrets to refresh
now instead of waiting for their refresh interval, so the pods get the new value sooner. Your app still
has to read it again, usually after a restart.

This part is hidden when kubectl is not installed or when it is turned off in Settings. When no cluster reads a vault,
kvm says so once and then hides it for that vault until **↻ Refresh**.

## The name layout

Many teams give their secrets names that say which app, environment and service they belong to. Tick **My secret
names follow a layout** in Settings and kvm reads those names. It then shows a filter per app and environment and a
scope column, builds names from their parts, compares environments, and tells which value overrides which.

Turned off, all of this is hidden and what you entered is kept. It changes only what kvm shows: the production guard
and the names pgp writes stay the same. In the file the setting is `use_naming`. A settings file without it has the
layout on, as before the setting existed; an installation without any file starts with it off.

kvm reads meaning from secret names. Unless you [set your own](#your-own-names), a name has three parts
separated by `--`:

```text
<app>-<env>--common--<config-path>      shared by every service of the app
<app>-<env>--<service>--<config-path>   one service; overrides the common value
platform--<component>--<secret-path>    infrastructure, not tied to an app
```

For example `shop-prod--common--ConnectionStrings--Default` is the `ConnectionStrings:Default` setting of
every service of *shop* in *prod*, and `shop-prod--api--ConnectionStrings--Default` overrides it for the
*api* service only. The app and the environment contain only lowercase letters and digits.

Names that don't follow the convention still work; kvm just shows them as "Non-standard".

### Building names

With the layout on, **+ New secret** opens a form that builds the name for you: choose the app-env, a scope (`common`, an
existing service or a new one) and the config key. You can write the key the way your app reads it,
`ConnectionStrings:Default` or `ConnectionStrings__Default`; kvm turns it into
`ConnectionStrings--Default`. The preview shows the final name and warns about duplicates, names of
deleted secrets and values with leading or trailing spaces. Switch to **Enter the full name** for names
outside the convention. kvm reads every name it builds back before it writes: a scope such as `Api_v2`,
which would not read back as the same app, environment, scope and key, is refused.

**Several environments at once:** when the app is mapped in Settings (see below), the form lists all of
the app's environments. Tick the ones you want and give each its own value, or tick **Same value in all
selected environments**. kvm creates one secret per environment, each in its own vault.

### Comparing environments

**⇄ Compare envs** answers "what does prod lack that test has?". Pick an app and a *base* environment.
kvm takes every secret of the base environment and looks its scope and key up in the other environments'
vaults. Each cell shows whether the secret exists there, is disabled or is
missing. Only names are compared, never values.

- **Per scope** narrows the table to one service.
- **Only missing / disabled** hides the rows that are fine everywhere.
- Secrets that exist elsewhere but not in the base environment are listed separately.
- **Copy Markdown** copies the table, handy for a ticket or a review.

The comparison needs to know each environment's vault, which is what Settings is for.

### Your own names

If your team names its secrets differently, say so under **Secret names** in Settings, or in the `naming:`
section of `palamar.yaml` (`kvm.yaml` when kvm runs without the shared file). Everything is optional, and
what you leave out keeps the value shown here:

```yaml
naming:
  template: "{app}-{env}--{scope}--{key}"
  regex: ""
  shared_scope: common
  groups:
    - {prefix: platform, label: Infra}
  k8s_secrets:
    shared: shared-secrets
    service: "{scope}-secrets"
```

- **`template`** is the layout of an app's secrets. New names are always built from it. It needs `{app}`,
  `{env}`, `{scope}` and `{key}`, each once and separated by at least a dash, for example
  `{env}-{app}--{scope}--{key}`. An app or environment may contain single dashes (`my-shop`) only when
  nothing but `--` stands next to it, as in `{app}--{env}--{scope}--{key}`.
- **`regex`** is for names the template alone cannot read. It needs the named groups `app`, `env`, `scope` and
  `key`, must match the whole name, and uses
  [Go's syntax](https://pkg.go.dev/regexp/syntax), which has no lookahead. It only changes how names are
  read: `(?P<app>shop|web)-(?P<env>test|prod)--(?P<scope>.+?)--(?P<key>.+)`.
- **`shared_scope`** is the scope whose values every service of the app gets.
- **`groups`** are the prefixes of secrets that belong to no app: `<prefix>--<component>--<path>`, in every
  layout. `groups: []` means you have none. The label is what the filter is called.
- **`k8s_secrets`** are the Kubernetes secrets your ExternalSecrets write to. kvm only shows these names; you can
  use `{app}`, `{env}` and `{scope}`.

Saving checks all of it: a template that cannot be read back, a regex that does not agree with the template
for your apps and environments, a name over Key Vault's 127 characters, a group listed twice, or a group such
as `shop-test` that looks like an app's prefix. If the file is edited by hand and is wrong, kvm shows the reason
instead of the secrets, and treats every vault that is not listed under *Never production* as production.

pgp cannot write to Key Vault yet when `template` or `regex` is set; it says so instead of using other names.

## Settings

**⚙ Settings** edits `~/.config/palamar/kvm.yaml`, or kvm's part of the shared `palamar.yaml` when that
file exists (the page says which). Saving keeps the previous file as `.bak`, and kvm picks the change up
immediately. With the shared file, an app's environments and vaults are the products and environments
that palamar's **⚙ Shared settings** and pgp see too, and a vault of a `prod: true` environment counts
as production.

**Filters.** The patterns and names of your [filters](#filters).

**Kubernetes.** Turns ExternalSecrets and force-sync on or off (`external_secrets`). To find the ExternalSecrets that
read a vault, kvm needs the cluster. Without an entry under *Kube contexts* it looks through your contexts for a
ClusterSecretStore that points at the vault; an entry skips the search.

**Name layout.** Turns [the name layout](#the-name-layout) on or off. Its apps and the [secret names](#your-own-names)
are shown while it is on.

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
`prod`, it holds `<app>-prod--` secrets, or its name has no `dev`, `test` or `tst`. With a template or regex of
your own, secrets whose environment is `prd` or starts with `prod` count too. The two lists on the
page settle any doubt: *Always production* and *Never production*.

```yaml
keyvault:                   # in kvm.yaml these keys stand at the top level
  use_naming: true
  external_secrets: true
```

**Importing earlier settings.** If `~/.config/ops/config.yaml` from the earlier Python tools
(ops-portal / opskit) exists, the page offers to import it: products become apps, vaults of `prod: true`
environments become production vaults, and a vault read from a single context gets that context.
Nothing is written until you review the result and press **Save**.

## Security

- kvm only listens on `127.0.0.1` and protects browser API requests against cross-site access; other
  local processes can still call the API.
- Secret values are never cached or written to disk; a shown value is hidden after 30 seconds.
- kvm acts with your Azure permissions. A vault you cannot read in the portal stays unreadable here.

## Troubleshooting

- **"Azure CLI (az) not found" or no subscriptions:** install the Azure CLI and run `az login`. As a
  service, kvm uses the `PATH` you had when you ran `kvm service install`; reinstall after moving `az`.
- **No Compare envs button and no scopes:** turn on the [name layout](#the-name-layout) in Settings.
- **Compare envs shows "No apps are set up yet":** add the app in Settings.
- **The create form doesn't offer other environments:** the app-env you picked isn't in an app's
  mapping in Settings.
- **403 on a vault:** your account has no data access to it (RBAC role or access policy).
