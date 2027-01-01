# pgp: PG Provision Manager

[Türkçe](pgp_TR.md) | English

pgp sets up PostgreSQL for services that each own a database, across several products and servers. For every service it makes sure there is a
login role and a database of the same name, and it builds the connection strings the service needs.
New databases are owned by the service role; existing database ownership and explicit grants are not
replaced. A service can also have one role and database per instance (cells, tenants, shards), and
each server can get its own roles for monitoring, CDC or reporting. A rerun creates missing objects and reapplies role attributes, schema ownership and grants;
existing passwords are kept unless rotation is selected. Review the effects before running it on
existing databases.

It can work in two ways:

- **With Azure Key Vault.** pgp reads the admin password from the environment's vault with your
  `az login` session, and stores each service's connection strings there as secrets that the External
  Secrets Operator can sync into the cluster.
- **Without it** (the default). pgp needs no Azure at all. You type the admin password, and the new
  connection strings are shown once in the page for you to copy where they belong.

This guide walks through both.

## Installation

pgp ships inside `palamar` (see the [README](../README.md)), where it runs under
http://127.0.0.1:8760/pgp/ next to the other tools. It is optional: on a new installation turn it on during setup or under **Tools** on the
**⚙ Shared settings** page.
Releases carry only palamar. To run pgp on its own, build it with Go 1.26 or newer:

```bash
go install github.com/ruchany13/kube-palamar/cmd/pgp@latest
pgp version
```

Upgrading is the same command, followed by `pgp service restart` if it runs as a service.

On its own, pgp has the same commands as palamar: `pgp [serve]`, `start | stop | restart`, `status`,
`logs [-F]`, `service install | uninstall | restart | status` and `version`. Its port is 8767. The
service remembers your `PATH` and the `PGP_*` variables.

## Before you start

You need:

- Network access to each PostgreSQL server from your machine (VPN, a tunnel or a private endpoint).
- PostgreSQL 16 or newer, and an admin user with `CREATEROLE` and `CREATEDB` (on Azure Database for
  PostgreSQL the server admin has both).
- For Key Vault mode only: the Azure CLI ([how to install it](../README.md#requirements)), `az login`, and permission to read and write secrets in the
  environments' vaults.

pgp talks to PostgreSQL directly; it does not need `psql` or any other tool.

## Setting it up

Open **⚙ Settings**. It edits `~/.config/palamar/pgp.yaml`, or pgp's part of the shared `palamar.yaml`
when that file exists. If you used the earlier Python tool, **Import** reads
`~/.config/ops/config.yaml` for you. Nothing is written until you press **Save**, and the previous file is
kept as `.bak`. [examples/pgp.yaml](../examples/pgp.yaml) shows every field. A file in the earlier format
(`product:`, `services:`, an environment's `postgres: {…}`) is still read and upgraded with the same
secret names. The Settings page saves it in the new format.

The settings have four parts: **servers**, **server roles**, **layouts** and **products**.

**Key Vault.** Off or on, see above. With it on, every environment needs a vault.

### Servers

One entry per PostgreSQL instance. Several products and environments can share one server.

| Field | What it is |
| --- | --- |
| `vault` | where the admin password and the server roles' passwords are kept (the vault of the environment using the server by default; required when environments with different vaults share the server) |
| `admin_host`, `admin_port` | where pgp connects as the admin (port 5432 by default) |
| `admin_user` | the admin user (default `pgadmin`) |
| `admin_secret` | the Key Vault secret *name* that holds the admin password (default `platform--postgresql--<server>--admin--Password`) |
| `admin_password_env` | for the *Local* mode: the name of an environment variable that holds the password |
| `app_host`, `app_port` | what the services connect to, usually a connection pooler in the cluster |
| `migration_host`, `migration_port` | what `host: migration` secrets connect to (the admin host by default) |
| `roles` | the server roles made on this server, each optionally with its own `secret` or `databases` |

### Server roles

Roles that exist once per server, apart from the services, for example a monitoring user for the
OpenTelemetry collector, a CDC user for Debezium or a read-only reporting user. A server lists the
ones it gets under `roles`.

| Field | What it is |
| --- | --- |
| `role` | the PostgreSQL role (`otel_reader`) |
| `secret` | the secret name of its password, with `{server}` and `{role}` (`platform--otel--postgres--{server}--password`) |
| `server_grants` | built-in roles it is a member of: `pg_monitor`, `pg_read_all_stats`, `pg_read_all_settings`, `pg_read_all_data`, `pg_stat_scan_tables` |
| `attributes` | `replication` (CDC: also needs `wal_level=logical`; pgp warns when it is not) |
| `settings` | role settings: `statement_timeout`, `idle_in_transaction_session_timeout`, `lock_timeout`, `idle_session_timeout`, `work_mem` |
| `databases` | `"*"` for every service database on the server, or service roles |
| `db_privileges` | what it gets in those databases: `connect`, `usage_schema`, `select_tables`, `select_sequences` (tables and sequences made later by the service are covered too) |

### Layouts

A layout says how a service maps to databases and connection strings. The built-in `single` layout
(the default) makes one database named after the role and one `ConnectionStrings--DefaultConnection`
secret. A layout with `instances` (cells, tenants, shards) makes one role and database per instance:

| Field | What it is |
| --- | --- |
| `instances` | the instance names (`root`, `pool-01`) |
| `db` | the role and database name, with `{role}`, `{instance}` and `{instance:nodash}` (`{role}_{instance:nodash}`) |
| `secrets` | one entry per connection string: `key` (with `{instance}`), `host` (`app` or `migration`), `format` (`npgsql` or `npgsql-pool`) and `primary` for the one that `extra_scopes` copies (exactly one) |

### Products

The product is the `<app>` of the secret names. Its environments come from the shared settings. Here
each one names its server under `postgres`, plus more servers under `postgres_servers`
(`{reports: reports-test}`) for services that live elsewhere.

**Services.** Each one has a role name (`orders`, `billing_api`: lowercase, digits and `_`), a `kv_scope`
(the service's part of the secret names; by default the role with `_` turned into `-`), a `layout`, the
logical `server` it lives on (the environment's `postgres` by default), and `extra_scopes`, which write
the primary connection string under more scopes for companion services that read the same database.
`role_prefix` (for example `shop_`) is put in front of every role of the product, for products that
share a server with others. pgp refuses names that would clash on a server.

**Import services from files…** reads a `services.yaml` (a `services:` list with `role`, `kv_scope`,
`cells`, `cell_extra_scopes` and optionally `cells:`) and a JSON like `{"cells": ["billing_api"]}` once,
and puts the services in the product. Cell services get the layout you name.

## What pgp creates

For each service in an environment:

- A role with `LOGIN` and without `CREATEDB` or `CREATEROLE`. New roles receive a new password;
  pgp does not remove other existing privileges or memberships.
- A new database of the same name, owned by the role, with all access revoked from `PUBLIC`. For an
  existing database pgp does not change its owner, but reapplies database grants. It changes the
  `public` schema owner to the role and revokes `PUBLIC`'s create privilege; explicit grants to other
  roles are not removed.
- The `db_privileges` of each server role that covers the database.

For each server role of the server (scope *infra* or *all*), pgp makes the role with its attributes,
settings and grants, and gives it its privileges in the databases that already exist. Run that first:
a *service* run checks that the server roles covering its databases exist before it starts.

Generated passwords are 64 random hex characters. pgp creates a SCRAM-SHA-256 verifier locally before
sending role-management SQL, so that SQL does not contain the plaintext password. Database login and
transport security still depend on the PostgreSQL server and the configured `sslmode`.

## Secret names

With Key Vault on, the services' secrets are written to the environment's vault (`<app>` is the
product, `<scope>` the service's scope, the key comes from the layout):

```text
<app>-<env>--<scope>--ConnectionStrings--DefaultConnection          a single-database service
<app>-<env>--<scope>--ConnectionStrings--Cells--<cell>              e.g. a cells layout, through app_host
<app>-<env>--<scope>--ConnectionStrings--CellMigrations--<cell>     e.g. a cells layout, through migration_host
platform--otel--postgres--<server>--password                        a server role, in the server's vault
```

The `npgsql` format is an Npgsql (.NET) connection string with `Ssl Mode=VerifyFull`; `npgsql-pool`
uses `SSL Mode=Require` and `Maximum Pool Size` from `pool_size` (20 by default). A secret is only
written when its value changes, so a rerun does not pile up versions.

## The Status tab

Pick a product, an environment and, when the environment has more than one, a server at the top. With
Key Vault on, the table shows the server roles and each service and instance with its secrets: present,
disabled or missing. **Only missing** hides what is done. Tick rows and **Fill the form with the selected
rows** to provision exactly those.

Without Key Vault, pgp cannot tell from secrets what exists. **Check database** asks for the admin
password of the picked server, connects, and shows which roles and databases exist. It changes nothing.

## Provisioning

The **Provision** tab builds a run for one product, environment and server:

- **Scope.** *Service* for the services you tick, *infra* for the server roles only, *all* for the
  server roles and then every service of the product on that server.
- **Server roles.** For *infra* and *all*, all of them or the ones you pick.
- **Instances.** For services with instances, all of them or the ones you pick.
- **Admin password.** *Key Vault* reads `admin_secret` from the server's vault, *Type it* asks for it,
  *Local* takes it from the environment variable named by `admin_password_env` in pgp's own environment
  (or `PGPASSWORD` / `~/.pgpass` if no variable is configured), and
  *Saved* uses the one saved on this computer (see below). Key Vault is the recommended source.
- **Rotate.** Roles that should get a new password even though they exist.

**Plan** shows what the run will do without changing anything. Its command-line-style summary describes
the selection; it is not a runnable pgp command. **Run** starts it. On a production environment you type
the environment's name first.

The login service captures `PGP_*` variables, `PATH` and selected configuration variables at installation.
If `admin_password_env` names another variable (including `PGPASSWORD`), configure it in the service's
environment; installing the service does not capture it automatically.

## Saved admin passwords

If you type the admin password often, tick **Remember on this computer** next to it (on the Provision
form or in the **Check database** dialog). pgp saves it only after it has logged in, so a mistyped
password is never kept. Next time pick **Saved** as the admin password source.

Where it goes:

- **The OS keychain** (the default when there is one): the macOS Keychain, the Windows Credential
  Manager, or on Linux the Secret Service of GNOME Keyring or KWallet. Each server is one item, service `palamar-pgp`, account
  `<env>/<admin user>@<host>:<port>`. You can see and delete them in Keychain Access (macOS) or Seahorse
  (GNOME) as well.
- **An encrypted file**, where no keychain can be reached (for example a Linux server without a desktop):
  `~/.local/state/pgp/passwords.enc` (or `$XDG_STATE_HOME/pgp/`), mode 0600 (on
  Windows the permissions of your user folder protect it). It is encrypted with
  XChaCha20-Poly1305, with a key derived from a master password with Argon2id (random salt; a changed
  file is detected and refused). The first time, pgp asks you to choose the master password; after a
  restart it asks for it once. The derived key and decrypted passwords stay in memory until 15 minutes
  without use or **Lock now**. The master password cannot be recovered: if you forget it,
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

The **Runs** tab follows a run step by step with its log. Each server role, service or instance is one step. A failing
step is marked with its error and the run stops there, so nothing after it happens on top of a problem.
**Stop** requests a stop after the current step; a failed step can still leave partial changes. Starting
the same run again reapplies the selected steps and creates what is missing.

What happens to passwords:

- **Key Vault on.** A new role gets a new password, stored in the vault. For an existing role pgp reads
  its connection string from the vault and checks that it still logs in. If the secret is missing or the
  password is wrong, the step fails and says so; tick the role under **Rotate** to give it a new one.
  If a vault write fails after a new password was set, pgp shows the remaining connection strings in
  the page. Other failures during a step can leave partial changes, so inspect the run before retrying.
- **Key Vault off.** A new role gets a new password, and its connection strings appear in the run's
  **Credentials** box: **Show**, **Copy**, then **Clear** when you have stored them. They live only in
  pgp's memory and are cleared by themselves 15 minutes after the run. An existing role keeps its
  password (pgp cannot know it); rotate it to get a new one.

Run logs are kept in `~/.local/state/pgp/jobs/` and never contain a password.

## Security

- pgp listens only on `127.0.0.1` and protects browser API requests against cross-site access; other
  local processes can still call the API.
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
