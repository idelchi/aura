---
layout: default
title: Tools
parent: Features
nav_order: 1
---

# Tools

Aura includes built-in tools that the LLM can invoke during conversations. Most are always present; `Skill` is registered only when skills are configured; `Done` and `Ask` are added dynamically per session.

Argument preparation errors remain in saved conversation history, including after the model corrects a call. Before
execution, Aura normalizes explicit string representations to a declared array/object, boolean or integer. For example,
an array encoded as a JSON string becomes an array, and `"True"` becomes `true` for a boolean parameter. Ambiguous
values such as `"yes"`, malformed JSON and fractional integers still fail; string parameters are never converted.
The assistant records a persistent, labelled continuation message while keeping structured tool results intact. Policy and plugin denials
retain their separate behavior.

A response beginning with tool-call markup but containing no parsed calls is treated as a malformed call, rather than
a final answer. The existing parse-recovery loop asks for a valid call and reports failure after repeated malformed
responses. The correction remains in history across later turns and resume. Fenced examples and prose describing markup
remain ordinary responses.

If llama.cpp rejects generated tool markup with a `peg-native` format error, Aura asks the model to correct the call
up to three times. This also works through OpenAI-compatible gateways that relay the diagnostic, including errors
received after streaming starts. Ordinary connection and server failures keep their transport retry policy.

## Built-in Tools

| Tool             | Description                                 | Sandboxable | Parallel |
| ---------------- | ------------------------------------------- | ----------- | -------- |
| **Bash**         | Shell execution (15s default timeout)       | Yes         | Yes      |
| **Ask**          | Prompt the user                             | No          | No       |
| **Read**         | Read numbered lines or selected sections    | Yes         | Yes      |
| **Write**        | Write file (full content)                   | Yes         | No       |
| **Edit**         | String replacement (old→new)                | Yes         | No       |
| **Glob**         | Recursive pattern match                     | Yes         | Yes      |
| **Ls**           | Directory listing                           | Yes         | Yes      |
| **Mkdir**        | Create directories                          | Yes         | Yes      |
| **Patch**        | Context-aware diff patching                 | Yes         | No       |
| **Rg**           | Regex search with globs and context         | Yes         | Yes      |
| **WebFetch**     | Fetch URL as markdown/text/HTML             | No          | Yes      |
| **WebSearch**    | Web search via DuckDuckGo                   | No          | Yes      |
| **TodoCreate**   | Create or update todo list                  | No          | No       |
| **TodoList**     | Show todo list                              | No          | Yes      |
| **TodoProgress** | Update todo item status                     | No          | No       |
| **Vision**       | View images and PDFs or request a review    | No          | Yes      |
| **Transcribe**   | Speech-to-text via whisper server           | No          | Yes      |
| **Speak**        | Text-to-speech via TTS server               | No          | Yes      |
| **Batch**        | Group independent tool calls                | No          | No       |
| **Task**         | Delegate to a subagent (opt-in)             | No          | Yes      |
| **LoadTools**    | Look up deferred schemas by name or glob   | No          | No       |
| **CallTool**     | Invoke a deferred tool by name             | Target      | Target   |
| **MemoryRead**   | Read/list/search persistent memory          | No          | Yes      |
| **MemoryWrite**  | Persist notes to disk                       | No          | Yes      |
| **Tokens**       | Count tokens in a file or string            | Yes         | Yes      |
| **Diagnostics**  | LSP diagnostics for file/workspace (opt-in) | No          | Yes      |
| **LspRestart**   | Restart LSP servers (opt-in)                | No          | No       |
| **Query**        | Embedding-based codebase search             | No          | Yes      |
| **Done**         | Explicit task completion signal             | No          | No       |
| **Skill**        | Invoke LLM-callable skills by name          | No          | Yes      |

## Searching and reading files

Use `Rg` to find relevant lines. Its optional `glob` filters files and `context` adds neighboring lines. A search
without matches returns an empty result. Invalid patterns and inaccessible paths report errors.

`Read` accepts a single inclusive, 1-based interval with `line_start` and `line_end`. Either end can be omitted.
Use `ranges` for exact excerpts, even from small files. Both endpoints are required in each range. Overlapping ranges
return each line once, in file order. Use `count: true` alone with `path` to request just the line count.

```json
{"pattern": "func New", "glob": "*.go", "context": 2}
{"path": "main.go", "ranges": [{"line_start": 1, "line_end": 8}, {"line_start": 60, "line_end": 75}]}
```

## Conversation Call Limits

Set `features.tools.call_limits` in an agent, mode or task, or `tools.call_limits` in a features file:

```yaml
features:
  tools:
    call_limits:
      Gotify:
        max: 1
        count: success
```

Keys are exact registered tool names (including plugin and MCP names); `max` must be positive.
Omitted tools are unlimited. `count: attempt` (the default) counts each execution, including failures;
`count: success` counts only executions returning without an error. Rejected preflight checks and calls blocked
by a limit do not count. Failed calls can be corrected and retried with success counting; `max_steps` remains
the overall loop bound. A successful suppression/no-op also counts as success, not proof of a remote side effect.
A delivery timeout followed by a retry may still duplicate a remotely completed operation.

Limited calls execute serially per tool, including calls requested together or through Batch. Sandbox re-execution
shares the parent's counters. Subagents obey both their own limits and their parent conversation's limits.
Counters survive turns, agent/mode changes, pruning, compaction, save/resume and fork. `/new` (alias `/clear`)
resets them. Resume of a session saved before call counters existed starts with no recorded usage.
Standalone `aura tools` invocations and task shell hooks have no assistant conversation budget.

Call-limit maps follow the normal feature override chain: a supplied map replaces the previous map;
`call_limits: {}` removes inherited limits. Usage remains recorded even while unlimited, so changing the
policy does not reset counters. Limits are execution budgets, not duplicate-content detection or exactly-once delivery.

## Fixed Tool Arguments

`features.tools.bindings` fixes top-level inputs by exact tool name. It works for built-in, plugin and MCP tools:

```yaml
features:
  tools:
    bindings:
      mcp__issues__list:
        project: homelab
        include_archived: false
```

Aura removes bound properties from the model-facing schema and its required list, then injects the configured
values before validation, policy checks, hooks and execution. Caller-supplied values cannot override them;
bindings are reapplied after argument-rewriting plugins. Other inputs remain model-controlled.
Unknown fields or incompatible values on available tools are configuration errors. Bindings for tools excluded
from the current agent are inactive. Values retain their JSON types; nested objects are bound as a whole.

Bindings follow the normal global → agent → mode → task feature chain. A supplied map replaces the inherited
map; `bindings: {}` clears it. Eager and deferred tools, reloads, Batch and subagent execution use the same
mechanism, with each agent's effective configuration. Subagents resolve their own global → child-agent → mode
bindings, not the parent's agent/mode/task overlay. Sandbox re-execution receives the fully bound arguments.
Standalone `aura tools` and shell hooks retain their normal explicit-argument behavior.

Task bindings can use runtime templates, resolved **once per run after task environment resolution**, before
pre hooks and foreach iterations. Task vars, env and the shared assistant context are available; `.Item` is not.
For example, a time window stays stable across all pages and containers:

```yaml
logs:
  env:
    WINDOW_END: "$[[ now | unixEpoch ]]"
  features:
    tools:
      bindings:
        mcp__portainer__logs:
          since: "$[[ sub (int64 .WINDOW_END) 86400 ]]"
          until: "$[[ .WINDOW_END ]]"
          timestamps: true
```

These are agent configuration constraints, not a server-side authorization boundary: other tools or direct API
clients may have separate access. Hiding an argument from the schema is not a secret-storage guarantee; tool
output and execution diagnostics may still expose it.

## Iteration and token limits

For long-running supervised work, `features.tools.max_steps: -1` disables the
iteration limit. `token_budget: 0` disables the cumulative input/output token
budget, and `aura run --timeout 0` has no wall-clock deadline. Positive step limits
still allow their existing final text-only wrap-up. Context-window handling and
cancellation remain active independently of these limits.

## Skills

Skills are capabilities defined as packages under `.aura/skills/`. The LLM can invoke them through the `Skill` tool,
and users can invoke one deterministically with `/skill <name>`.

Set `explicit: true` in a skill's frontmatter to keep it out of the model-facing `Skill` tool while retaining explicit
user invocation through `/skill <name>`. The default is `false`, so existing skills remain available through both paths.

Only skill names and one-line descriptions are visible in the tool schema. The full body is returned only when invoked — token overhead stays flat regardless of how many skills exist.

```text
.aura/skills/commit/
├── SKILL.md
├── references/
│   └── conventions.md
└── scripts/
    └── verify.sh
```

{% raw %}
```markdown
---
name: commit
description: Review staged changes and create a git commit with a meaningful message
explicit: false
---
Review all staged and unstaged changes using git status and git diff.
Read `{{ .Skill.Dir }}/references/conventions.md` when repository conventions are needed.
Draft a concise commit message that summarizes the changes.
Create the commit.
```

`SKILL.md` defines the package root. Other Markdown beneath that root is bundled material rather than another skill; a nested `SKILL.md` defines another package. `{{ .Skill.Dir }}` resolves to the absolute package directory when the skill is invoked. No other template expressions in the body are expanded.
{% endraw %}

Loose Markdown files directly or recursively beneath `.aura/skills/` remain supported as standalone skills when they are not inside a `SKILL.md` package. The `Skill` tool registers when at least one skill exists and deregisters on `/reload` if all are removed.

## Memory

`MemoryRead` and `MemoryWrite` provide persistent key-value storage backed by markdown files. Memory survives across sessions and compactions.

| Scope             | Path              | Purpose                |
| ----------------- | ----------------- | ---------------------- |
| `local` (default) | `.aura/memory/`   | Project-specific notes |
| `global`          | `~/.aura/memory/` | Cross-project notes    |

`MemoryWrite` takes `key`, `content`, and optional `scope`. `MemoryRead` supports read by `key`, list all, or search by `query`.

## Vision

`Vision` opens a local screenshot, diagram or PDF. A multimodal agent sees the pixels alongside the conversation and can
answer follow-ups. For a before/after comparison, request each file in the same turn. Aura keeps the images in result
order, including inside `Batch`. A PDF contributes one image per page.

```json
{"path": "before.png"}
{"path": "after.png"}
{"path": "after.png", "crop": {"x": 120, "y": 40, "width": 480, "height": 240}}
```

Use `crop` for fine detail. Coordinates start at the top left in **original image pixels**. Aura crops before resizing
and reports the original size. Cropping applies to images only.

For a second opinion, set `delegate` and give the reviewer a self-contained question. The reviewer sees only that
file and instruction. Text-only agents use the reviewer automatically.

```json
{"path": "after.png", "delegate": true, "instruction": "Which labels overlap the map?"}
```

Direct views count towards the context budget. The session stores compressed images with their tool results, so
resuming still works after temporary files disappear. Pruning removes the images with the result. Compaction retains
images only in preserved messages. Keep source files for later inspection.

## Full-File Writes

`Write` creates a file or replaces its complete content, creating parent directories
when needed. `content` must be supplied as a string; `""` creates an empty file or
clears an existing file. Missing or null content is rejected. Existing files remain
subject to the read-before-write policy.

## Targeted Edits

`Edit` looks for `old_string` exactly first. If there is no exact match, it tolerates
CRLF/LF differences and trailing spaces or tabs. Leading indentation must still match.
Ambiguous matches report their line numbers; add context or explicitly use `replace_all`.
Uniqueness includes overlapping occurrences: `aba` occurs twice in `ababa`.
`replace_all` replaces non-overlapping occurrences, as ordinary string replacement does.
A missing match can include a short nearby excerpt to help retry, but that approximate
match is never applied automatically. An empty `new_string` deletes the matched text.
Replacement text follows the file's newline style; unrelated content is preserved.
Separate Edit calls are independent: a later failure does not undo an earlier edit.

Agents that use Edit for related changes in one file can opt into grouped replacements:

```yaml
# Agent frontmatter (or tools.edit_multiple in config/features/tools.yaml)
features:
  tools:
    edit_multiple: true
```

This changes Edit's arguments to `file_path` and a non-empty `edits` array:

```json
{"file_path":"/project/config.yaml","edits":[{"old_string":"port: 8080","new_string":"port: 9090"},{"old_string":"timeout: 30","new_string":"timeout: 60"}]}
```

Each entry has `old_string`, `new_string` and optional `replace_all`. All matches
refer to the **original file**. Missing, ambiguous, overlapping or no-op entries
reject the whole group before writing. One entry handles a simple edit. Changes
that depend on an earlier replacement need separate calls. The same read-before,
preview, permissions and sandbox checks apply. Post hooks run once; normal assistant
dispatch also requests LSP diagnostics once for the completed group. This is validation
before a single write, not a rollback guarantee for I/O failures or protection against
outside writers.

The default remains the existing single-replacement schema. Explicit
`edit_multiple: false` overrides an inherited opt-in. The model sees only the
selected schema. Use Patch for changes across files or for patch-oriented agents.

Write, Edit and Patch run sequentially by default, both in a normal tool response
and inside Batch. This prevents simultaneous edits from overwriting one another;
it does not coordinate separate Aura processes or external file changes.
Batch groups themselves run sequentially, while each group can still parallelize
its independent reads and other parallel-safe calls.

## Patch Format

`*** Begin Patch` / `*** End Patch` markers with three operations: `*** Add File`, `*** Update File`, `*** Delete File`. Updates use `@@` context markers, `-` for removals, `+` for additions. Fuzzy context matching — exact line numbers not required. To rename, place `*** Move to: new/path` immediately after an Update File header.

    *** Begin Patch
    *** Update File: path/to/file.go
    @@ func main
    -old line
    +new line
    *** Delete File: obsolete.go
    *** End Patch

Patch checks every operation against an in-memory view before changing files. Later
operations see earlier changes in the same patch, including newly added or moved files.
Prefix context lines with a space. A malformed patch, missing file or mismatched context leaves the filesystem unchanged.
An unexpected I/O failure during writing can still leave partial changes. The error lists those changes for recovery.

## Global Tool Filters

```yaml
# features/tools.yaml
tools:
  enabled: [] # glob patterns to include (empty = all)
  disabled: ["mcp__*"] # glob patterns to exclude
```

CLI flags override config when present:

```sh
aura --include-tools "Read,Glob,Rg,Ls"
aura --exclude-tools "Bash,Patch,Mkdir"
```

Patterns support wildcards (`*`, `Todo*`, `mcp__*`). Environment variables `AURA_INCLUDE_TOOLS` and `AURA_EXCLUDE_TOOLS` also work.

## Tool Filtering Pipeline

Each layer further restricts the set from the previous:

1. **Global** — `features/tools.yaml` or `--include-tools`/`--exclude-tools`. Modifies the base set for all subsequent layers.
2. **Agent** — `tools.enabled`/`tools.disabled` in agent frontmatter.
3. **Mode** — same fields in mode frontmatter.
4. **Task** — same fields in task definitions.
5. **Opt-in exclusion** — opt-in tools are dropped unless explicitly named at any prior layer.
6. **Deferred split** — list deferred tools in the prompt index. Matching `eager` patterns take precedence.

### `opt_in` vs `disabled`

- **`disabled`**: Tool is removed. No layer can re-enable it.
- **`opt_in`**: Tool is hidden by default. Any layer can surface it by explicit name — not via `"*"` wildcard.

Run `/tools debug` to see all tools with their include/exclude status and the reason for each.

## Task

`Task` delegates a self-contained request to a separate conversation. Mark at least one agent with `subagent: true`
to register the tool. Aura refreshes the available roles when it reloads the configuration.

| Param         | Required | Description                                                     |
| ------------- | -------- | --------------------------------------------------------------- |
| `description` | yes      | Short summary (3–5 words)                                       |
| `prompt`      | yes      | Full task description                                           |
| `agent`       | no       | Registered role. Defaults to saved role, then configured default or caller |
| `session`     | no       | Name a child conversation to continue within this parent session |

For example, a caller can delegate a search without naming a model or giving the explorer its own conversation history.

```json
{"description":"Locate auth handlers","prompt":"Find the login handlers under internal/ and report file names and lines."}
```

The caller's `features.subagent.model` selects the role's model (`fixed`) or the caller's (`parent`). The role
resolves its own tools within the session's available set. It has a private todo list,
read tracker and deferred tool selection. It cannot use `Task`, `Batch`, `Ask` or `Done`. Both the caller's and the
role's tool policies, call limits and applicable sandbox restrictions apply. Calls requiring confirmation are rejected.
The child runs its configured pre- and post-tool hooks. Its loop does not run conversation injectors or model-based
guardrail checks on individual child calls.

Omit `session` for a fresh conversation. To return to the same reviewer after a fix, pass the same name on both calls.

```json
{"description":"Review movement controls","agent":"reviewer","session":"movement","prompt":"Test keyboard movement."}
```

```json
{"description":"Retest keyboard movement","session":"movement","prompt":"I fixed diagonal speed. Recheck it."}
```

Names follow the same rules as session IDs. A name belongs to one role and accepts one call at a time. The parent
saves the child's history, todos, loaded tools and usage counters with its own session. Each call rechecks permissions,
starts a fresh file-read tracker and resolves the role's current prompt and model. Child history does not compact
automatically. For long-running independent work, use [two task sessions](../commands/task#handing-work-between-sessions).

Multiple `Task` calls can run in parallel. They share the working directory, so keep concurrent writes independent.
The caller sees the role's final answer and tool counts. A step limit produces a marked partial result.

## Batch

Executes multiple independent tool calls concurrently.

| Param   | Required | Description                                               |
| ------- | -------- | --------------------------------------------------------- |
| `calls` | yes      | Array of 1–25 sub-calls, each with `name` and `arguments` |

Partial failures do not stop other calls. Tool policy, guardrails, plugin hooks, sandbox checks and user hooks run for
each call. A batch cannot contain `Batch`, `Ask`, `Done`, `Task`, `LoadTools` or `CallTool`.

## Opt-In Tools

Named in `opt_in` and hidden by default — the `"*"` wildcard does not surface them:

```yaml
# features/tools.yaml
tools:
  opt_in:
    - Ask
    - Done
    - Gotify
    - Diagnostics
    - LspRestart
    - Speak
    - Task
    - Transcribe
    - WebFetch
    - WebSearch
    - Write
```

Enable by explicit name at any layer:

```yaml
# tasks/notify.yaml
notify:
  tools:
    enabled:
      - Gotify
```

Plugin tools are also opt-in via `opt_in: true` in `plugin.yaml`.

## Deferred Tools

Use `tools.deferred` for built-ins, plugins or individual MCP tools. Set `deferred: true` on an MCP server to defer
all its tools. Use `tools.eager` to give matching tools their own schemas even when either setting defers them.
Both lists accept globs. The eager list only affects tools already allowed by the filters and opt-in rules.
For a model that struggles to fill the generic `CallTool.arguments` object, set `features.tools.eager: ['*']`
on its agent. This trades a larger fixed prompt for direct calls.

```yaml
tools:
  deferred:
    - Vision
    - mcp__portainer__*
```

When any deferred tools are visible, Aura lists their names in the system prompt and advertises two functions.

| Function | Example arguments |
|---|---|
| `LoadTools` returns descriptions and JSON schemas in a tool result | `{"tools":["mcp__portainer__*"]}` |
| `CallTool` runs one target by exact name | `{"name":"mcp__portainer__envs","arguments":{}}` |

The model can call a known tool immediately or request its schema again after compaction. Invalid target arguments
return the expected input schema. Discovery leaves the system prompt and advertised functions unchanged so the provider
can reuse the conversation prefix. A large lookup still costs context. Prefer specific names or narrow globs.

The target goes through normal validation, bindings, permissions, sandboxing, hooks and call limits. Configure those by
target name. In a `Batch`, name the target directly. The session records which schemas were requested, but that record
never grants access. Each delegation has its own filtered tools and discovery history.

## Tool Guards

- **Percentage mode** (default): Rejects tool results if projected context usage exceeds `result.max_percentage` (default: 95%).
- **Token mode**: Rejects results exceeding `result.max_tokens` (default: 20000).

User input messages are guarded separately: rejected if they would push context above `user_input_max_percentage` (default: 80%).

Additional per-tool guards:

- **`read_small_file_tokens`** (default: 2000) — Read may expand a single bounded interval to the whole file below this threshold. Explicit `ranges` stay exact.
- **`webfetch_max_body_size`** (default: 5 MiB) — maximum response body for WebFetch; larger responses are truncated.

Configure in `.aura/config/features/tools.yaml`. See [Features Config]({{ site.baseurl }}/configuration/features#tools).

## Read-Before Policy

Write, Edit and Patch enforce that existing files must be read before overwriting.

```yaml
tools:
  read_before:
    write: true # default: true
    delete: false # default: false
```

Toggle at runtime with `/readbefore` (alias `/rb`):

```
/readbefore                → show current state
/readbefore write off      → disable write enforcement
/readbefore delete on      → enable delete enforcement
/readbefore all off        → disable both
```

## Tool Definitions

YAML overrides in `.aura/config/tools/**/*.yaml` tune LLM prompts without recompiling; `disabled: true` removes a tool entirely. For custom tools, see [Extending Aura]({{ site.baseurl }}/contributing/extending).

## Execution Pipeline

For each tool call in the main conversation, Aura follows these steps.

1. **Prepare arguments.** Apply fixed bindings, normalize arguments and validate them against the tool schema.
   Invalid calls return a correction to the model before any hooks run. Aura includes the first example if it is valid
   JSON and the tool has no fixed bindings.
2. **Run plugins.** A `BeforeToolExecution` plugin can block the call or change arguments. Aura reapplies bindings and
   validates the arguments again before proceeding.
3. **Check permissions.** Run the tool's own pre-check, evaluate tool policy and guardrails, check declared sandbox
   paths and run matching pre-execution hooks. A blocked call never reaches execution.
4. **Execute.** With parallel execution enabled, Aura runs parallel-safe calls together, then the remaining calls
   sequentially.
5. **Process results.** Aura processes results in request order, runs post-execution hooks, gathers diagnostics,
   checks output size and runs `AfterToolExecution` plugins. A size rejection after a successful call preserves an
   acknowledgement so the model knows the operation succeeded.

## Bash execution

Set `tools.bash.shell` in a features file or `features.tools.bash.shell` on an agent, mode or task.
The Bash tool and `@Bash[...]` directives use this setting. Task hooks and loop commands use their own interpreter.

| Shell | Behaviour |
| --- | --- |
| `auto` (default) | Use Bash on the local PATH when available, otherwise use the embedded interpreter. |
| `bash` | Require native Bash. A missing executable fails the call. |
| `embedded` | Use the built-in mvdan/sh interpreter. Background job IDs such as `g1` are local to one call. |

Each call starts a fresh shell. Native execution uses `bash -c` and skips the Windows System32 WSL launcher.
To keep a server running across calls, redirect all three streams and save the process ID. For example, in a Unix
workspace with a writable `/tmp` directory, run these commands in separate Bash calls.

```sh
./server </dev/null >/tmp/server.log 2>&1 & echo "$!" >/tmp/server.pid
curl -fsS http://localhost:8000/
kill "$(cat /tmp/server.pid)"
```

The caller owns the process. Aura applies the tool timeout to the foreground command and does not track detached jobs.
The same sandbox restrictions apply to both shells.

A completed command with a nonzero exit status reports its exit code and counts as an executed tool call. A timeout
counts as a failed call for statistics, injectors and call limits. Partial output remains subject to the usual limits.

## Output Truncation

Bash output is truncated in two stages:

1. **Byte cap** — stdout and stderr each capped at `max_output_bytes` (default: 1MB).
2. **Line truncation** — output exceeding `max_lines` (default: 200) is middle-truncated; first `head_lines` and last `tail_lines` are kept with a separator showing the omitted count and a path to the full output.

```yaml
bash:
  truncation:
    max_output_bytes: 1048576
    max_lines: 200
    head_lines: 100
    tail_lines: 80
```

## Command Rewrite

{% raw %}
`bash.rewrite` rewrites every Bash command before execution. The template receives `{{ .Command }}` and [sprig](https://masterminds.github.io/sprig/) functions.

```yaml
bash:
  rewrite: "rtk {{ .Command }}"
```

Common uses:

- Tool wrapping: `rtk {{ .Command }}`
- Environment setup: `source .venv/bin/activate && {{ .Command }}`
- Containerized execution: `docker exec -i mycontainer sh -c '{{ .Command }}'`
- Logging: `{{ .Command }} | tee /tmp/aura-bash.log`
{% endraw %}

## Failed Tool Call Pruning

When a tool call fails (tool not found, policy block, parse error), the error is injected as a tool result and pruned from history after one turn — preventing stale errors from permanently consuming context tokens.

## Global Tool Policy

A global default tool policy can be set in `features/tools.yaml`:

```yaml
tools:
  policy:
    auto: []
    confirm: []
    deny:
      - "Bash:sudo *"
      - "Bash:rm -rf *"
```

The effective policy is built additively: global `features.tools.policy` + agent `tools.policy` + mode `tools.policy` + persisted approval rules. Agent and mode policies are set in their respective `tools:` frontmatter blocks (see [Agents]({{ site.baseurl }}/configuration/agents) and [Modes]({{ site.baseurl }}/configuration/modes)).

Precedence within the merged policy: `deny > confirm > auto > default (auto)`.

## Persistent Approval Rules

When a tool requires confirmation and the user approves, the approval is saved at one of three scopes:

- **Session** — in-memory, cleared on exit
- **Project** — `.aura/config/rules/approvals.yaml`
- **Global** — `~/.aura/config/rules/approvals.yaml`

Approvals are scoped to the tool's primary argument where possible: Bash matches by command prefix, file tools by directory, others by tool name. Saved approvals merge into the `auto` tier of the tool policy.

## Parallel Execution

When the LLM emits multiple tool calls in one response, independent tools run concurrently. Non-parallel tools (Ask, Done, TodoCreate, TodoProgress, LoadTools, LspRestart) run after all parallel tools complete.

Disable globally:

```yaml
# features/tools.yaml
parallel: false
```

Override per-tool in [Tool Definitions]({{ site.baseurl }}/configuration/tools#parallel-override):

```yaml
# .aura/config/tools/bash.yaml
bash:
  parallel: false
```

## Max Steps

After `max_steps` normal LLM iterations (default: 50), one final text-only wrap-up iteration is allowed with tools disabled. Override with `--max-steps`, `--override features.tools.max_steps=N`, or `max_steps:` in task definitions.

## Token Budget

`token_budget` sets a cumulative token limit (input + output). Once reached, the assistant stops immediately. Default: `0` (disabled). Override with `--token-budget` (env: `AURA_TOKEN_BUDGET`) or per-task in task definitions.
