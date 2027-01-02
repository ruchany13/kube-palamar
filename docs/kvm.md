# kvm: Key Vault Manager

[Türkçe](kvm_TR.md) | English

kvm is a clearer window onto Azure Key Vault. Run `az login`, open kvm, pick a vault: you can search, read and edit your
secrets. There is nothing to set up first.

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

- The search box matches part of a name. Tick **regex** for a regular expression.
- The buttons above the list are [filters](#filter-buttons).
- The status filter shows enabled or disabled secrets.
- kvm keeps the list in memory. Changes made elsewhere (the portal, the CLI) show up after **Refresh**.

Click a secret to open its details: its versions, its tags and its content type. **Show value** reads the
current value and hides it again after 30 seconds.

## Test or production?

The first time you open a vault, kvm asks whether it is for testing or production. It suggests an answer; press **Save**.
Until you do, and whenever you are not sure, the vault counts as production.

In a production vault kvm asks you to type the vault's name before it changes anything. Click **Test** or **Prod** next
to the vault's name to change your answer, or go through all your vaults in Settings. A vault whose environment is
marked `prod` in `palamar.yaml` starts as production. If pgp goes by the same mark, kvm says so and asks you to type the
vault's name before it becomes a test vault. Choosing **Prod** marks every environment that uses the vault as `prod` in
`palamar.yaml`, so pgp asks there as well, and a wrong click on **Test** is undone completely.

You can turn the question off under **Your vaults** in Settings. kvm then shows a red bar until you turn it on again, and
still asks before it deletes a secret for good. Only kvm is affected.

## Filter buttons

kvm looks at the beginnings many of your secret names share (at least 5 secrets and 5% of the vault) and makes up to
eight buttons, such as **mail** for `mail-host` and
`mail-port`. Press the pencil on a button to give it another name or to hide it. The secrets in the vault keep their names.

For a button of your own, search for something and press **Save as filter**. In Settings you can add one by
the text the names start with.

**Hide filters** next to the buttons turns all of them off; **Show filters** brings them back with your names.

## Creating and updating secrets

**New secret** asks for a name and a value. It warns about a name that exists already, the name of a deleted
secret, and a value with leading or trailing spaces.

To change a value, open the secret and set a new value; Key Vault keeps the old one as a previous
version. Content type and tags are kept unless you change them.

## Bulk actions

Tick secrets in the list (or **Select all listed**) and use the bar that appears to disable, enable or
delete them together, up to 500 at a time. The result shows which ones worked and which didn't.

Deleted secrets go to the **Deleted** tab, where you can **Recover** them, or **Purge** them for good when
the vault has no purge protection. Purging cannot be undone.

## Kubernetes

If your cluster reads secrets from Key Vault with the [External Secrets Operator](https://external-secrets.io), open a
secret and press **Find in cluster**. kvm shows the ExternalSecrets that read it, the Kubernetes secret they write to, and
their state. **Force-sync** refreshes one now instead of at its next interval; your app may still need a restart.

kvm connects to a cluster only when you press a button. If several clusters read the vault it asks once which one to
use; **Look in another cluster** changes that. Without kubectl this part is not shown.

**Settings > Kubernetes** lists which cluster reads each vault. **Find clusters** looks for it in every context of your
kubeconfig. Check the list, choose where there are several, and press **Save**; nothing is written before that. A cluster
that is already in your settings stays, and the list says when the vault was found in another one. kvm saves a new choice
only after it has seen that the cluster reads the vault.

- kvm looks for `ClusterSecretStore` and `SecretStore`. A `SecretStore` serves only its own namespace, so kvm shows only the
  ExternalSecrets there that use it. A secret of the same name from another vault is not shown. If kvm does not find the
  store in the cluster from your settings, it goes by the secret's name alone.
- Clusters that could not be reached are named; the VPN may be off. So are those where you may not list all stores.
  What was found is still used.
- It only runs `kubectl get` with your own permissions: `list` on `clustersecretstores`, `secretstores` and
  `externalsecrets`. Only **Force-sync** changes something.

## Apps and environments

If your secret names look like `shop-test--api--ConnectionStrings--Default`, turn on **Apps and environments** in Settings.
kvm then reads the names as:

```text
<app>-<env>--common--<key>      shared by every service of the app
<app>-<env>--<service>--<key>   one service; overrides the common value
```

Names that do not fit keep their ordinary filter buttons. You get a button for each app and environment, a column for the service, and a note on which value overrides which.
**New secret** builds the name from its parts and can create it in several environments at once, each with its own
value. It refuses a name it could not read back. **Outside environments and scopes** at the top of the form is for any other name.

For several environments and for the comparison, tell kvm which vault each environment uses, on the same page.

### Comparing environments

**Compare envs** answers "what does prod lack that test has?". Pick an app and a *base* environment.
kvm takes every secret of the base environment and looks its scope and key up in the other environments'
vaults. Each cell shows whether the secret exists there, is disabled or is
missing. Only names are compared, never values.

- **Per scope** narrows the table to one service.
- **Only missing / disabled** hides the rows that are fine everywhere.
- Secrets that exist elsewhere but not in the base environment are listed separately.
- **Copy Markdown** copies the table, handy for a ticket or a review.

The comparison needs to know each environment's vault, which is what Settings is for.

### Your own names

If the names of an app are built differently, press **Change…** next to the app in Settings. kvm takes a name from the
open vault and asks what each part is: app, environment, service or key. You can pick or type another name. Below it
you see how kvm would then read names of that vault.

The environment and the service may be missing, as in `shop--Key`. Without an environment in the names, kvm takes it from
the vault, so two environments of an app cannot share one. If a choice is not clear, kvm says why and does not save it.

Each app can have names of its own: choose **Only** that app or every app. kvm asks
by itself when you add an app whose names it cannot read yet. Until you answer, the
app gets a filter button for the names that start with its name.

kvm keeps the answer in the `naming:` section of `palamar.yaml` (or `kvm.yaml`), which you can also write by hand:

```yaml
naming:
  template: "{app}-{env}--{scope}--{key}"
  regex: ""
  apps:                          # apps with names of their own
    blog: "{app}--{scope}--{key}"
    crm: "{app}-{scope}-{key}"
  shared_scope: common
  groups: []                     # e.g. [{prefix: platform, label: Infra}]
```

- **`template`** is the layout of an app's secrets. New names are always built from it. It needs `{app}`
  and `{key}`, and may have `{env}` and `{scope}` (the service), each once and separated by at least a dash, for example
  `{env}-{app}--{scope}--{key}`. An app or environment may contain single dashes (`my-shop`) only when
  nothing but `--` stands next to it, as in `{app}--{env}--{scope}--{key}`.
- **`regex`** is for names the template alone cannot read. It needs a named group for each part of the
  template, must match the whole name, and uses
  [Go's syntax](https://pkg.go.dev/regexp/syntax), which has no lookahead. It only changes how names are
  read: `(?P<app>shop|web)-(?P<env>test|prod)--(?P<scope>.+?)--(?P<key>.+)`.
- **`shared_scope`** is the scope whose values every service of the app gets.
- **`groups`** are the prefixes of secrets that belong to no app: `<prefix>--<component>--<path>`, in every
  layout. The label is what the filter is called. Settings files from before this setting have the group `platform`,
  called Infra; kvm writes it into the file the next time it saves.

Saving checks all of it: a template that cannot be read back, a regex that does not agree with the template
for your apps and environments, a name over Key Vault's 127 characters, a group listed twice, or a group such
as `shop-test` that looks like an app's prefix. If the section is wrong, kvm shows the reason instead of the
secrets.

pgp cannot write to Key Vault yet for a product whose names are not built the usual way; it says so instead of using
other names.

## Settings file

What you choose is saved in `~/.config/palamar/palamar.yaml` if that file exists, otherwise in `kvm.yaml` next to it. You do
not have to edit it. The previous version is kept as `.bak`.

```yaml
keyvault:                        # in kvm.yaml these keys stand at the top level
  prod_vaults: [kv-shop-prod-01]
  non_prod_vaults: [kv-shop-test-01]
  prod_confirmation: true        # false: no question before a change to production
  show_filters: true
  filters:
    - {match: mail-, label: Mail server}   # names that start with mail-
    - {match: "*url*"}                     # names that contain url
    - {match: tmp-, hidden: true}
  use_naming: false              # apps and environments
  external_secrets: true         # Find in cluster
  kube_contexts: {kv-shop-prod-01: shop-prod}   # the cluster to look in
```

If the file cannot be read, every vault counts as production and the question is on. A file from before `use_naming`
existed has apps and environments turned on.

If kvm finds `~/.config/ops/config.yaml` from the earlier Python tools and there is no settings file yet, Settings offers
to import it.

## Security

- kvm only listens on `127.0.0.1` and protects browser API requests against cross-site access; other
  local processes can still call the API.
- Secret values are never cached or written to disk; a shown value is hidden after 30 seconds.
- kvm acts with your Azure permissions. A vault you cannot read in the portal stays unreadable here.

## Troubleshooting

- **"Azure CLI (az) not found" or no subscriptions:** install the Azure CLI and run `az login`. As a
  service, kvm uses the `PATH` you had when you ran `kvm service install`; reinstall after moving `az`.
- **No Compare envs button:** turn on [Apps and environments](#apps-and-environments) in Settings.
- **Compare envs shows "No apps are set up yet":** add the app in Settings.
- **The create form doesn't offer other environments:** the app-env you picked isn't in an app's
  mapping in Settings.
- **403 on a vault:** your account has no data access to it (RBAC role or access policy).
