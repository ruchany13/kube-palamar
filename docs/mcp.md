# MCP: asking an AI assistant about your releases

[Türkçe](mcp_TR.md) | English

`palamar mcp` lets an AI assistant on your computer (Claude Code, Claude Desktop or another MCP client) ask
the running palamar questions such as "what has drifted in prod?" or "which secrets does stage have that prod
does not?". It is read-only: applying, editing and secret values stay in the web page, with you.

## Connecting

palamar must be running (`palamar start` or the service). Then, for Claude Code:

```bash
claude mcp add palamar -- palamar mcp
```

For Claude Desktop, add this to `claude_desktop_config.json`. Desktop apps do not see your shell's `PATH`, so
use the full path that `which palamar` prints:

```json
{
  "mcpServers": {
    "palamar": { "command": "/usr/local/bin/palamar", "args": ["mcp"] }
  }
}
```

The assistant starts the command itself and talks to it over stdin/stdout; no port is opened. `palamar mcp`
finds the port the same way the other commands do. If you start palamar with `--port`, pass it here too.

## Tools

| Tool | What it does |
|---|---|
| `hfm_status` | Releases per environment: wanted and deployed chart version, result of the last diff |
| `hfm_scan` | Reads the clusters again and diffs every active release in the background |
| `hfm_diff`, `hfm_diff_result` | Diffs chosen releases and lists the resources that would change |
| `hfm_diff_text` | The changed lines; only with `--diff-text` |
| `hfm_versions` | Releases with a newer chart version |
| `kvm_apps` | Apps and their vaults from the settings |
| `kvm_compare` | Which secret names exist in which environment |
| `kvm_list_secrets` | Secret names of one configured vault, with enabled, updated and expiry |

`hfm_scan` and `hfm_diff` are the same jobs the web page starts and appear under **Jobs**. hfm runs one diff
or apply at a time, so while the assistant's `hfm_diff` runs you have to wait for it or stop it there.

## What is protected, and what is not

- `palamar mcp` can call only a short list of palamar's API routes, fixed in the code. Applying a release,
  changing a chart version, reading a secret value, any write and all of pgp are not on it.
- Answers hold selected fields. Environment values from the helmfile and the tags of a secret are left out.
- Only vaults in palamar's settings can be listed.
- The changed lines of a diff are off by default. Kubernetes Secrets are always suppressed, but a password
  written straight into a ConfigMap or an env value is not a Secret. `palamar mcp --diff-text` turns the lines
  on and masks values that look like credentials. That masking goes by names and is not a guarantee.
- What the assistant reads (release, cluster, vault and secret names, error messages) goes to its model
  provider. Check that this is fine for a company cluster.
- This is not a sandbox. An assistant that can run commands on your computer can call `kubectl`, `az` or
  palamar's own API without MCP. The real limit for production is the access you give the account it runs in.

## Adding a tool

Each palamar tool is one `module` in `internal/mcp`: its name, its API header, the routes it may call and a
function that registers its MCP tools. Add it to `modules()`. Routes that are not listed are refused.
