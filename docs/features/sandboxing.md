---
layout: default
title: Sandboxing
parent: Features
nav_order: 7
---

# Landlock Sandboxing

Aura runs sandboxable tools in child processes. Linux Landlock limits what those children and their descendants
can do. The assistant, tools that run in-process and remote MCP servers stay outside that boundary.

Use `/sandbox` to inspect the detected Landlock ABI, active rules and unavailable controls. Use `/sandbox on`,
`/sandbox off` or `Ctrl+S` to change tool enforcement for the session.

## Configuration

The sample in `.aura/config/sandbox/sandbox.yaml` permits reads from system directories and writes to temporary and
cache paths. Edit mode adds the working directory. It also enables signal isolation where supported.

```yaml
sandbox:
  enabled: true
  strict: false
  log_subprocesses: false
  restrictions:
    signals: true
    ro: [/bin, /etc, /home, /lib, /lib64, /opt, /run, /sbin, /tmp, /usr, /var]
    rw: [/tmp, $HOME/.cache, $HOME/go/pkg/mod, /dev/null]
```

Paths expand environment variables. Relative paths use the effective working directory. Landlock grants rights on
existing files and directories. Writable directories allow moves and hard links within the writable area. Aura refuses
writable directory rules on ABI 1, which cannot enforce this policy.

## Kernel support

Aura queries the running kernel. In best-effort mode it warns about unavailable controls and applies the supported
ones. Without Landlock, tool restrictions are advisory. Set `strict: true` to reject a policy with missing controls.
Failures applying supported rules stop that invocation even in best-effort mode.

| Setting | Minimum Landlock ABI | Effect |
| --- | --- | --- |
| `ro`, `rw` | 1, full policy at 5 | Limit filesystem access, including truncation and device ioctls on newer kernels. |
| `network.connect.tcp`, `network.bind.tcp` | 4 | Allow listed classic TCP ports. |
| `signals` | 6 | Scope signals to the tool session. |
| `abstract_unix` | 6 | Block connections to abstract Unix sockets outside the invocation's domain. |
| `log_subprocesses` | 7 | Request kernel audit logging of denials after exec. Requires kernel audit support. |
| `unix` | 9 | Allow connections to pathname Unix sockets under listed paths. |
| `network.connect.udp`, `network.bind.udp` | 10 | Allow UDP sends, connections and binds on listed ports. |

With `signals: true`, the first sandboxed tool starts a private launcher. Calls in the same live assistant share a
signal domain, so a later Bash call can stop a server started earlier. The assistant, launcher and other sessions
stay outside that domain. Restarting Aura or resuming a saved conversation creates a fresh domain.

## Optional socket rules

These controls are off by default. For each port or Unix path list, omission inherits the previous layer and
`[]` denies every operation of that kind. An unset list in the final policy imposes no restriction.

```yaml
sandbox:
  restrictions:
    abstract_unix: true
    unix: []
    network:
      connect:
        tcp: [443]
        udp: [53]
      bind:
        tcp: [0, 8080]
        udp: []
```

Port 0 in a bind list allows a kernel-assigned ephemeral port. Port rules apply to all addresses. They do not
filter Multipath TCP, which some runtimes use by default. Existing open descriptors can also remain usable.
Use network isolation at the container level if a task needs to be completely offline.

## Mode and Agent Overrides

Modes and agents can extend or override sandbox restrictions via their `features:` frontmatter.

Use `extra` to **add** paths on top of whatever the base restrictions resolved to:

```yaml
features:
  sandbox:
    extra:
      rw:
        - .
```

Use `restrictions` to **replace** the base paths entirely:

```yaml
features:
  sandbox:
    restrictions:
      rw: [/tmp, /var/log]
```

Values merge in order from global settings through agent, mode, task and CLI overrides. Each list replaces its
inherited value independently. For example, replacing `network.connect.tcp` preserves `network.connect.udp`.
A manual sandbox toggle takes precedence over the configured enable flag.

## MCP Servers

MCP tools run inside their server process, so the tool sandbox does not apply to them. A stdio server configured with
`sandbox: true` is confined itself:

```yaml
crossroads:
  command: uv
  args: [run, --script, /opt/trusted/authoring_mcp.py, --workspace, .]
  sandbox: true
  required: true
```

Aura starts the server through a private entrypoint of its own binary, which applies the same Landlock
policy with relative paths resolved against the working directory. Each server gets its own signal domain
when enabled. Aura restarts a confined server when its effective launch policy changes.
Server confinement stays active even when tool sandboxing is off. Every process the server starts inherits its
restrictions. Writes outside the `rw` paths fail, including through symlinks.

- If Landlock is unavailable or the rules cannot be applied, the connection fails. A `required` server fails startup.
- Keep the server's code outside its writable paths (for example in a separate trusted checkout), so the model cannot
  change code that runs with the server's privileges.
- Temporary and cache paths the server needs (e.g. `TMPDIR`, `UV_CACHE_DIR`) must lie in `rw` paths.
- The server runs in its own process group. Closing the session kills the group, and the server is killed if Aura
  dies.
- `http` servers cannot be confined locally; `sandbox: true` on them is a configuration error.

## CLI Sandboxing

The `aura tools` command supports sandboxed tool execution:

```sh
# Apply the configured policy for this invocation
aura tools --sandbox Read '{"path": "file.txt"}'

# Run with read-only sandbox
aura tools --ro Read '{"path": "file.txt"}'

# Add custom paths (repeat the flag for multiple paths)
aura tools --ro-paths /extra/path --ro-paths /another --rw-paths /tmp/work Read '{"path": "file.txt"}'
```
