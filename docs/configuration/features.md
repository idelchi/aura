---
layout: default
title: Features
parent: Configuration
nav_order: 4
---

# Feature Configuration

Features are configurable capabilities with their own YAML config files in `.aura/config/features/`. Features that need LLM calls use a dedicated hidden agent defined in `.aura/config/agents/features/`.

## Feature Agent Resolution

Several features delegate work to an LLM. Compaction, Thinking, Guardrail, and Title support two resolution patterns:

1. **`agent:`** — Dedicated hidden agent with its own model/provider. Separate API call.
2. **`prompt:`** — Reuses the current agent's model with a named prompt from `prompts/`. For self-compaction Aura can
   append these instructions to the chat to reuse the cached prefix.

Resolution order: `prompt:` wins over `agent:`. If neither is set: Compaction falls back to prune-only, Title falls back to first user message, others error.

| Feature                                | `agent:` | `prompt:` | Notes                                                                          |
| -------------------------------------- | -------- | --------- | ------------------------------------------------------------------------------ |
| Compaction                             | Yes      | Yes       | Falls back to prune-only if neither configured                                 |
| Thinking                               | Yes      | Yes       | Only runs when thinking blocks cross `keep_last` boundary                      |
| Guardrail                              | Yes      | Yes       | Per-scope: `scope.tool_calls.agent/prompt`, `scope.user_messages.agent/prompt` |
| Title                                  | Yes      | Yes       | Falls back to first user message if neither configured                         |
| Vision, STT, TTS, Embeddings, Reranker | Yes      | No        | Agent name provides model/provider — no runtime resolution                     |

## Terminal Display

`.aura/config/features/display.yaml` controls how assistant messages appear in the terminal.

```yaml
display:
  markdown: true
  width: 0
```

Replies render as Markdown by default. Set `markdown: false` to see the source with word wrapping. Thinking stays plain
and follows the existing verbose setting. Width `0` follows the terminal. A positive width caps the number of columns
used for assistant output, including thinking and tools. The usual agent, mode and CLI overrides apply, including
explicit `false` and `0`. For example, `-O features.display.width=100` limits output on a wide terminal.

See [chat rendering](../ui/index.md#chat-rendering) for streaming and transcript behaviour.

## Git Snapshots

**File:** `features/snapshot.yaml`

```yaml
snapshot:
  disabled: false # true = skip automatic Git working-tree snapshots
```

Snapshots are enabled by default in Git repositories. Set `disabled: true` to
avoid Git snapshot initialization, working-tree scans, snapshot refs, and the
`Creating snapshot...` status message. Git initialization is deferred until the
first accepted user prompt, after feature overrides have been resolved.

The same setting works under `features.snapshot` in agent, mode, and task
definitions. Normal precedence applies: global → agent → mode → task → CLI.
Omitting `disabled` inherits the parent setting; explicitly setting it to `false`
re-enables snapshots. For a single invocation:

```sh
aura --override features.snapshot.disabled=true
```

With snapshots disabled, `/undo` reports that code restore is unavailable and
offers message-only rewind. Saved conversation sessions and their auto-save are
unaffected. See [Git snapshots and rewind]({{ site.baseurl }}/features/sessions#git-snapshots-and-rewind).

## Compaction

**File:** `features/compaction.yaml` — See [Compaction]({{ site.baseurl }}/features/compaction)

```yaml
compaction:
  timeout: 0s # optional overall compaction limit; 0 uses only the caller's deadline
  threshold: 80 # context fill % that triggers compaction (1-100)
  # max_tokens: 32000    # absolute token trigger (overrides threshold)
  keep_last_messages: 10
  strategy: adaptive # adaptive tries one pass when it fits, fixed splits up front
  reuse_prefix: true # try reusing chat context for single-pass self-compaction
  chunks: 1 # maximum sequential chunks (1 disables splitting)
  receipts:
    max_length: 4096 # bytes for the whole section (0 disables it)
    excerpt_length: 200 # bytes per response (0 keeps names and status only)
  agent: Compaction
  # prompt: ""           # named prompt for self-compaction (overrides agent)
  # think: low           # override the selected model’s reasoning for summaries only
  tool_result_max_length: 200 # bytes per tool result sent to the summarizer; longer results are marked excerpts, <= 0 omits them
  truncation_retries: [150, 100, 50, 0] # smaller lengths for requests over the input budget or after a provider overflow
  prune:
    mode: "off" # "off", "iteration", "compaction"
    protect_percent: 30 # % of context to protect; includes the boundary message
    arg_threshold: 200 # min tokens for tool call args to be prunable
```

The latest unanswered tool-call batch (request and all results) is always protected
from pruning until the model responds, even if it exceeds `protect_percent`.
Oversized new results remain subject to the tool-result admission limit.

## Embeddings

**File:** `features/embeddings.yaml` — See [Embeddings]({{ site.baseurl }}/features/embeddings)

```yaml
embeddings:
  agent: "Embeddings"
  max_results: 5
  gitignore: | # gitignore-style patterns for indexed files
    *
    !*/
    !src/**/*.go
  offload: false # unload embedding model after use (frees VRAM for reranker)
  chunking:
    strategy: "auto" # auto, ast, line
    max_tokens: 500
    overlap_tokens: 75
  reranking:
    agent: "Reranker"
    multiplier: 4 # fetch max_results * multiplier candidates, rerank down
    offload: false
```

## Thinking

**File:** `features/thinking.yaml` — See [Thinking]({{ site.baseurl }}/features/thinking)

```yaml
thinking:
  agent: "Thinking"
  # prompt: ""           # named prompt for self-rewrite (overrides agent)
  keep_last: 5 # most recent messages whose thinking blocks are always preserved
  token_threshold: 300 # min tokens for a block to be affected by strip/rewrite
```

## Vision

**File:** `features/vision.yaml`

```yaml
vision:
  agent: "Vision" # optional reviewer for text-only agents, separate reviews and aura vision
  dimension: 1024 # max pixel dimension for compression
  quality: 75 # JPEG quality (1-100)
```

The [Vision tool](../features/tools#vision) uses the current model directly when it advertises image
support. If the provider reports no capability information for vision, Aura treats the exact provider and model named
by the configured reviewer as image-capable. This also works for gateway aliases. An explicit negative takes precedence.

Other models use the reviewer's text response. Without a reviewer, only models with known vision support get the tool.
`aura vision` always uses the reviewer. `@Image[path]` always attaches the file to the current user message.

## Speech-to-Text (STT)

**File:** `features/stt.yaml`

```yaml
stt:
  agent: "Transcribe" # provider must support /v1/audio/transcriptions
  language: "" # ISO-639-1 hint (e.g. "en"). Empty = auto-detect
```

## Text-to-Speech (TTS)

**File:** `features/tts.yaml`

```yaml
tts:
  agent: "Speak" # provider must support /v1/audio/speech
  voice: "alloy" # voice identifier (server-dependent)
  format: "mp3" # mp3, opus, aac, flac, wav, pcm
  speed: 1.0 # 0.25-4.0
```

## Title

**File:** `features/title.yaml`

```yaml
title:
  disabled: false
  agent: "Title"
  prompt: "" # named prompt for self-title (overrides agent)
  max_length: 50
```

## Tools

**File:** `features/tools.yaml` — See [Tools]({{ site.baseurl }}/features/tools)

{% raw %}
```yaml
tools:
  mode: percentage # "tokens" or "percentage" guard mode
  result:
    max_tokens: 20000 # max tokens per result (mode: tokens)
    max_percentage: 95 # max context fill after result (mode: percentage)
  read_small_file_tokens: 2000 # single bounded reads only, never expands explicit ranges
  max_steps: 50
  # call_limits:           # exact tool names; omitted tools are unlimited
  #   Gotify:
  #     max: 1
  #     count: success     # attempt (default) or success; resets on /new
  token_budget: 0 # cumulative input+output limit; 0 = disabled
  rejection_message: >-
    Error: Tool result too large (%d tokens, limit %d).
    Narrow the request using the tool's declared parameters.
  bash:
    shell: auto # auto, bash or embedded
    truncation:
      max_output_bytes: 1048576 # 1MB per stream; 0 = disabled
      max_lines: 200
      head_lines: 100
      tail_lines: 80
    rewrite: "" # Go text/template rewriting Bash commands; receives {{ .Command }}
  webfetch_max_body_size: 5242880
  # parallel: false      # omit or true = parallel tool calls (default)
  user_input_max_percentage: 80 # max context fill after user message; 0 = disabled
  read_before:
    write: true # require read before overwriting files
    delete: false # require read before deleting files
  enabled: [] # default include patterns (glob); empty = all
  disabled: ["mcp__*"] # default exclude patterns (glob)
  policy: # global default tool policy (additive baseline for agent/mode policies)
    auto: [] # tool/Bash patterns auto-approved
    confirm: [] # tool/Bash patterns requiring user approval
    deny: [] # tool/Bash patterns hard-blocked
  opt_in: [] # tools hidden unless explicitly named
  deferred: [] # tool patterns exposed through LoadTools and CallTool
  eager: [] # override tool or MCP deferral by name or glob after filtering
```
{% endraw %}

## Sandbox

**File:** `features/sandbox.yaml` — See [Sandboxing]({{ site.baseurl }}/features/sandboxing)

```yaml
sandbox:
  enabled: true
  restrictions:
    ro: [] # read-only paths (support $HOME expansion)
    rw: [] # read-write paths
  # extra:    # additive paths from agent/mode frontmatter
  #   ro: []
  #   rw: []
```

## Subagent

**File:** `features/subagent.yaml`

The caller chooses a default role for `Task` and how to run it. For example, give `Explore` a small model and mark
it with `subagent: true`. Hosted callers can delegate to that model with these settings in `features/subagent.yaml`.

```yaml
subagent:
  default_agent: Explore
  model: fixed
  max_steps: 25
```

For local inference, the caller can reuse its active model to avoid loading another one. Add this to the **calling
agent's** frontmatter. The same Explore file serves both callers.

```yaml
features:
  subagent:
    model: parent
```

- `fixed` (default) uses the selected role's model configuration.
- `parent` takes the caller's effective provider, model name, context length, reasoning and generation settings together,
  including runtime overrides. Sampling settings from the role are discarded. A router still decides where an alias runs.
- Omitting `agent` in Task or naming the default role explicitly has the same effect. With no `default_agent`, the
  caller's role is the default. Naming a different registered specialist always selects its own model.
- The role keeps its system prompt, instructions, mode, response format and tools in either case. Its conversation starts
  with the delegated prompt. It receives no transcript from the caller.
- The caller's `subagent.max_steps` limits model round trips per delegation. The built-in default is 25. Set `-1` for
  unlimited steps. Cancellation still stops the run. The starter configuration uses `Explore` and unlimited steps.

## Plugins

**File:** `features/plugins.yaml` — See [Plugins]({{ site.baseurl }}/features/plugins)

```yaml
plugins:
  dir: "" # plugin directory relative to config home; empty = "plugins/"
  unsafe: false # allow plugins compiled without safety checks
  include: [] # load only matching names; empty = all
  exclude: [] # skip matching names (applied after include)
  config:
    global: {} # key-value pairs sent to ALL plugins
    local: {} # per-plugin overrides keyed by plugin name
```

## MCP

**File:** `features/mcp.yaml` — See [MCP]({{ site.baseurl }}/features/mcp)

```yaml
mcp:
  enabled: [] # include patterns (glob); empty = all servers
  disabled: [] # exclude patterns (glob)
```

## Guardrail

**File:** `features/guardrail.yaml` — See [Guardrail]({{ site.baseurl }}/features/guardrail)

```yaml
guardrail:
  mode: "" # "block", "log", "" (disabled)
  # on_error: ""         # "block" (fail-closed) or "allow" (fail-open); inherits from mode
  timeout: 2m
  scope:
    tool_calls:
      agent: ""
      prompt: ""
    user_messages:
      agent: ""
      prompt: ""
  tools:
    enabled: [] # only check matching tools (empty = all)
    disabled: [] # skip matching tools
```

## Estimation

**File:** `features/estimation.yaml`

Ollama's native estimator uses a chat request with thinking disabled and at most one
generated token. Its count includes chat-template overhead, so it is conservative
for individual content fragments and costs an inference round trip. On context
overflow, Aura retains at least the context-window size or the local estimate,
whichever is larger. Use `rough+tiktoken` to avoid these extra inference requests.

```yaml
estimation:
  # rough = chars/divisor | tiktoken = tiktoken encoding
  # rough+tiktoken = max of both (default) | native = provider tokenization
  method: "rough+tiktoken"
  divisor: 4 # chars-per-token for rough estimation
  encoding: "cl100k_base"
```

Tool-result percentage budgets are measured against `max_percentage`, not the full
context window. Every output payload is subject to the configured budget, including
short replies. Execution status is independent: omitted output leaves an explicit
acknowledgement that execution succeeded, in both main and subagent conversations.
That acknowledgement is not evidence of external delivery, and output rejection
does not authorize repeating a mutation. Fixed-token mode enforces its configured
per-result limit in the same way.

## Global Tool Policy

**File:** `features/tools.yaml`

```yaml
tools:
  policy:
    auto: []
    confirm: []
    deny:
      - "Bash:sudo *"
      - "Bash:rm -rf *"
```

The global policy is a baseline merged additively with agent, mode, and task policies. See [Tools — Global Tool Policy]({{ site.baseurl }}/features/tools#global-tool-policy).

## Override Precedence

Each level merges non-zero values on top of the previous:

1. **Global defaults** — `features/*.yaml` (+ `ApplyDefaults()` for omitted fields)
2. **CLI flags** — e.g. `--max-steps` overrides `tools.max_steps`
3. **Agent frontmatter** — `features:` block (see [Agents]({{ site.baseurl }}/configuration/agents#feature-overrides))
4. **Mode frontmatter** — `features:` block (see [Modes]({{ site.baseurl }}/configuration/modes#feature-overrides))
5. **Task definition** — `features:` block (see [Tasks]({{ site.baseurl }}/commands/task))
6. **`--override` / `-O`** — dot-notation overrides (highest priority, see [Runtime Overrides]({{ site.baseurl }}/configuration#runtime-overrides))

Omitting a field preserves the value from the previous level.
