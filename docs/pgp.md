# pgp: PG Provision Manager

[Türkçe](pgp_TR.md) | English

pgp sets up PostgreSQL for services that each own a database. For every service it makes sure there is a
login role and a database of the same name, owned by that role and closed to everyone else, and it builds
the connection strings the service needs. Services split into *cells* get one role and database per
cell. Running it again is safe: what already exists is left as it is, and only what is missing is
created.

It can work in two ways:

- **With Azure Key Vault.** pgp reads the admin password from the environment's vault with your
  `az login` session, and stores each service's connection strings there as secrets that the External
  Secrets Operator can sync into the cluster.
- **Without it** (the default). pgp needs no Azure at all. You type the admin password, and the new
  connection strings are shown once in the page for you to copy where they belong.

This guide walks through both.

## Installation

pgp ships inside `palamar` (see the [README](../README.md)), where it runs under
http://127.0.0.1:8760/pgp/ next to the other tools. To install it on its own, take its archive from
the [Releases](https://github.com/ruchany13/kube-palamar/releases) page; this picks the latest one for
your machine:

```bash
VERSION=$(curl -fsSL https://api.github.com/repos/ruchany13/kube-palamar/releases/latest | sed -n 's/.*"tag_name": *"v\([^"]*\)".*/\1/p')
OS=$(uname -s | tr '[:upper:]' '[:lower:]'); ARCH=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
curl -fLO "https://github.com/ruchany13/kube-palamar/releases/download/v${VERSION}/pgp_${VERSION}_${OS}_${ARCH}.tar.gz"
tar -xzf "pgp_${VERSION}_${OS}_${ARCH}.tar.gz"
sudo install "pgp_${VERSION}_${OS}_${ARCH}/pgp" /usr/local/bin/
pgp version
```

Upgrading is the same snippet, followed by `pgp service restart` if it runs as a service. With Go,
`go install github.com/ruchany13/kube-palamar/cmd/pgp@latest` works too.

On its own, pgp has the same commands as palamar: `pgp [serve]`, `start | stop | restart`, `status`,
`logs [-F]`, `service install | uninstall | restart | status` and `version`. Its port is 8767. The
service remembers your `PATH` and the `PGP_*` variables.

## Before you start

You need:

- Network access to each PostgreSQL server from your machine (VPN, a tunnel or a private endpoint).
- PostgreSQL 16 or newer, and an admin user with `CREATEROLE` and `CREATEDB` (on Azure Database for
  PostgreSQL the server admin has both).
- For Key Vault mode only: the Azure CLI, `az login`, and permission to read and write secrets in the
  environments' vaults.

pgp talks to PostgreSQL directly; it does not need `psql` or any other tool.

## Setting it up

Open **⚙ Settings**. It edits `~/.config/palamar/pgp.yaml`, or pgp's part of the shared `palamar.yaml`
when that file exists. If you used the earlier Python tool, **Import** reads
`~/.config/ops/config.yaml` for you. Nothing is written until you press **Save**, and the previous file is
kept as `.bak`.

**Product.** The app name, which is also the `<app>` of the secret names pgp writes.

**Key Vault.** Off or on, see above. With it on, every environment needs a vault.

**Environments.** One block per environment:

| Field | What it is |
| --- | --- |
| `admin_host`, `admin_port` | where pgp connects as the admin (port 5432 by default) |
| `admin_user` | the admin user (default `pgadmin`) |
| `admin_secret` | the Key Vault secret *name* that holds the admin password (default `platform--postgresql--<env>--admin--Password`) |
| `admin_password_env` | for the *Local* mode: the name of an environment variable that holds the password |
| `app_host`, `app_port` | what the services connect to, usually a connection pooler in the cluster |
| `migration_host`, `migration_port` | what cell migrations connect to (the admin host by default) |
| `otel_name` | the name in `platform--otel--postgres--<otel_name>--password` (the environment by default) |
| `prod` | runs ask you to type the environment's name first |

**Services.** A role name per service (`orders`, `billing_api`: lowercase, digits and `_`). The
*scope* is the service's part of the secret names; it defaults to the role with `_` turned into `-`.
Tick **cells** for a service that has one database per cell; its roles are then `<role>_<cell>`
(`billing_api_pool01`). *Extra scopes* write the cell connection string under more scopes, for
companion services that read the same database.

**Cells.** The list of cell names (`root`, `pool-01`).

Instead of listing services and cells on the page, you can point pgp at files kept in another
repository: `services_file` (a YAML with a `services:` list in the same shape, and optionally `cells:`) and `cells_file` (a JSON
with `{"cells": [...]}`). pgp reads them again on every request.

## What pgp creates

For each service in an environment:

- A role with `LOGIN` and nothing else (no `CREATEDB`, no `CREATEROLE`) and a new password.
- A database of the same name, owned by the role, with all access revoked from `PUBLIC`. The `public`
  schema belongs to the role, and nobody else may create objects in it.
- `CONNECT` on the database for `otel_reader`, so the OpenTelemetry collector can read statistics.

Once per environment (scope *infra* or *all*) pgp also creates `otel_reader`, a monitoring role with
`pg_monitor` and short statement timeouts. Run that first: a *service* run checks that `otel_reader`
exists before it starts.

Passwords are 64 random hex characters. pgp hashes them as SCRAM-SHA-256 on your machine before sending
them, so the plain password never travels to the server or lands in its logs.

## Secret names

With Key Vault on, these are written to the environment's vault (`<app>` is the product, `<scope>` the
service's scope):

```text
<app>-<env>--<scope>--ConnectionStrings--DefaultConnection          a single-database service
<app>-<env>--<scope>--ConnectionStrings--Cells--<cell>              a cell, through app_host
<app>-<env>--<scope>--ConnectionStrings--CellMigrations--<cell>     a cell, through migration_host
platform--otel--postgres--<otel_name>--password                     otel_reader's password
```

`DefaultConnection` is an Npgsql connection string with `Ssl Mode=VerifyFull`; the cell ones use
`SSL Mode=Require` and `Maximum Pool Size` from `cell_pool_size` (20 by default). A secret is only
written when its value changes, so a rerun does not pile up versions.

## The Status tab

Pick an environment at the top. With Key Vault on, the table shows each service and cell with its
secrets: present, disabled or missing. **Only missing** hides what is done. Tick rows and **Fill the form
with the selected rows** to provision exactly those.

Without Key Vault, pgp cannot tell from secrets what exists. **Check database** asks for the admin
password, connects, and shows which roles and databases exist. It changes nothing.

## Provisioning

The **Provision** tab builds a run:

- **Scope.** *Service* for the services you tick, *infra* for `otel_reader` only, *all* for everything.
- **Cells.** For cell services, all cells or the ones you pick.
- **Admin password.** *Key Vault* reads `admin_secret` from the vault, *Type it* asks for it, *Local*
  takes it from the environment variable named by `admin_password_env` in pgp's own environment, and
  *Saved* uses the one saved on this computer (see below). Key Vault is the recommended source.
- **Rotate.** Roles that should get a new password even though they exist.

**Plan** shows what the run will do, in words and as the equivalent command line, without touching
anything. **Run** starts it. On a production environment you type the environment's name first.

## Saved admin passwords

If you type the admin password often, tick **Remember on this computer** next to it (on the Provision
form or in the **Check database** dialog). pgp saves it only after it has logged in, so a mistyped
password is never kept. Next time pick **Saved** as the admin password source.

Where it goes:

- **The OS keychain** (the default when there is one): the macOS Keychain, or on Linux the Secret
  Service of GNOME Keyring or KWallet. Each server is one item, service `palamar-pgp`, account
  `<env>/<admin user>@<host>:<port>`. You can see and delete them in Keychain Access (macOS) or Seahorse
  (GNOME) as well.
- **An encrypted file**, where no keychain can be reached (for example a Linux server without a desktop):
  `~/.local/state/pgp/passwords.enc` (or `$XDG_STATE_HOME/pgp/`), mode 0600. It is encrypted with
  XChaCha20-Poly1305, with a key derived from a master password with Argon2id (random salt; a changed
  file is detected and refused). The first time, pgp asks you to choose the master password; after a
  restart it asks for it once. pgp keeps only the derived key, in memory, and forgets it after 15 minutes
  without use or when you press **Lock now**. The master password cannot be recovered: if you forget it,
  press **Delete all** and save the passwords again.

`password_store` in `pgp.yaml` (or `$PGP_PASSWORD_STORE`) picks the store: `auto` (the default: the
keychain, else the file), `keychain` or `file`.

`~/.local/state/pgp/saved-keychain.json` and `saved-file.json` list what is saved (environment, user,
host, port and date) so the Settings page can show it; they never hold a password.

**Settings → Saved admin passwords** lists the saved servers by name, deletes one or all, and locks or
unlocks the file. A saved password is read only by pgp itself; it never travels back to the page. If the
keychain is locked or refuses access, pgp says so; unlock the keychain (on macOS, Keychain Access) and try
again.

To remove everything by hand: delete the `palamar-pgp` items in the keychain
(`security delete-generic-password -s palamar-pgp` on macOS, repeated until none are left), and delete
`~/.local/state/pgp/passwords.enc` and `~/.local/state/pgp/saved-*.json`.

## Runs

The **Runs** tab follows a run step by step with its log. Each service or cell is one step. A failing
step is marked with its error and the run stops there, so nothing after it happens on top of a problem.
**Stop** ends the run after the current step, so a role is never left half made. Starting the same run
again skips what is done and finishes what is missing.

What happens to passwords:

- **Key Vault on.** A new role gets a new password, stored in the vault. For an existing role pgp reads
  its connection string from the vault and checks that it still logs in. If the secret is missing or the
  password is wrong, the step fails and says so; tick the role under **Rotate** to give it a new one.
  If writing to the vault fails after a password was changed, the new connection strings are shown in
  the page instead, so they are never lost.
- **Key Vault off.** A new role gets a new password, and its connection strings appear in the run's
  **Credentials** box: **Show**, **Copy**, then **Clear** when you have stored them. They live only in
  pgp's memory and are cleared by themselves 15 minutes after the run. An existing role keeps its
  password (pgp cannot know it); rotate it to get a new one.

Run logs are kept in `~/.local/state/pgp/jobs/` and never contain a password.

## Security

- pgp listens only on `127.0.0.1` and accepts requests only from its own page.
- No password is written to disk in plain text or to a log. The settings hold only host names and the
  *name* of the admin password's secret or environment variable.
- The admin password you type is used for that run or check and then dropped, unless you tick
  **Remember**: then it is saved encrypted in the OS keychain or the encrypted file (see
  [Saved admin passwords](#saved-admin-passwords)), and never sent back to the page.
- pgp acts with your Azure permissions and with the admin user's rights in PostgreSQL.

## Troubleshooting

- **"the OS keychain is locked, refused access or is not available":** unlock the keychain (macOS:
  Keychain Access; GNOME: Seahorse) or allow pgp when the system asks. Over SSH on a Linux machine
  without a desktop session there is no Secret Service: set `password_store: file`.
- **"No admin password is saved for …":** the key holds the host and port, so a changed server address
  needs the password saved again. Type it once with **Remember** ticked.
- **"PostgreSQL 16 or newer is required":** pgp uses `GRANT … WITH INHERIT TRUE, SET TRUE` to manage the
  service roles as the admin; older servers don't have it.
- **"the admin user needs CREATEDB and CREATEROLE":** use the server admin, or grant both.
- **Connection timeouts:** the admin host isn't reachable from your machine. Check the VPN, the
  firewall rules of the server and `sslmode` in Settings (`require` by default; `disable` only for a
  local test server).
- **"password authentication failed" for a service:** the connection string in the vault does not match
  the role any more, usually because someone changed it by hand. Rotate the role.
- **Key Vault errors (403):** your account needs secret read and write access to the environment's vault.
  Run `az login` again if the session expired.
