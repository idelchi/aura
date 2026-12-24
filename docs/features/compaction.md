---
layout: default
title: Compaction
parent: Features
nav_order: 5
---

# Context Compaction

The starter configuration uses the current model and the `Compaction` prompt. Aura summarizes older messages
to free space for new work. Without a configured prompt or agent, only mechanical pruning is available.

## How It Works

1. **Auto-compaction** — At 80% context fill (configurable), compaction triggers automatically.
2. **Summarize** — Aura separates the older conversation from the recent messages it will keep. The model receives
   the older messages with their roles, tool calls and results. Rendering a transcript for token estimation does
   not turn the request into one block of text.
3. **Rebuild** — Aura refreshes the system prompt, inserts the summary as a user message, then restores the recent
   messages. A failed summary leaves the conversation intact.

## Prompt reuse

With a named `prompt`, Aura can reuse the active model's cached input. It sends the chat system prompt, the active
tool schemas and the older portion of the conversation, followed by the summary instructions in a user message.
This includes retained reasoning and reminders so the beginning can match. The preserved tail stays out of the
summary request. Temporary tool errors and their calls are removed together.

Aura asks the provider to disable tool calls while retaining the schemas. Native Ollama omits the schemas instead.
Aura never executes summary tool calls. The model must wrap the handoff in `<summary>` tags. Aura removes the tags
before storing it. The tags help detect a model continuing the original task, but cannot verify the facts.

A dedicated agent always gets its own system prompt and no tools. This isolated request also handles self-compaction
when `reuse_prefix: false`, there is no previous chat input count or known budget, a message transformer or structured
response format is active, the previous request filtered tools, or the longer request does not fit. If the prefix
attempt overflows, tries a tool or misses the tags, Aura tries isolation at the same evidence limit before splitting
or shortening results. Explicit output limits and unrelated provider errors still stop compaction.

Isolated requests omit reminders and reasoning and disable explicit cache creation. They can be cheaper on short
histories or servers without prefix caching. Another model cannot reuse the active model's cached computation.
Neither path guarantees a cache hit. Tool excerpts, template changes and eviction can all reduce reuse.

After compaction the summary changes the prefix. Even if recent messages are byte-identical, a prefix cache normally
has to process them again. A stable system prompt and tool definitions may still be reused.

With `/verbose true`, each summary attempt reports elapsed time and token usage. The next chat reports input and
cached tokens separately, plus time to first streamed text (including reasoning). This includes network and queue
time. A tool-only response may have no text. Missing cache counts do not prove a miss. `/stats` separates summary
usage from the main token budget. Compaction time includes retries and rebuilding, excluding the next chat.

## What Gets Preserved

- Requirements, constraints, decisions and corrections as the conversation states them; a later correction replaces
  what it corrects
- Identifiers, paths, values and quotations only where the transcript shows them in full
- Todo state — mechanically appended to the summary

User and assistant text is sent to the summarizer unshortened. Each tool result keeps at most
`tool_result_max_length` bytes. A longer result ends in a marker such as
`[tool result excerpt: first 200 of 18097 bytes shown; the remaining 17897 bytes are absent from this transcript]`,
cut on a UTF-8 character boundary. A length of zero or less replaces every non-empty result with
`[tool result omitted: all 18097 bytes are absent from this transcript]`. The summarization instruction forbids
completing schemas, listings, code, JSON or quotations from partial evidence and asks the summary to name the source to
re-read instead. An instruction does not guarantee that a model complies; summary faithfulness has to be evaluated on
actual outputs. The instruction is the same for single-pass and chunked compaction; the configured compaction prompt
still decides what to retain.

## Manual Trigger

Use `/compact` to trigger compaction manually at any time.

## Configuration

| Setting                  | Default    | Description                                                      |
| ------------------------ | ---------- | ---------------------------------------------------------------- |
| `threshold`              | 80         | Context fill % that triggers auto-compaction                     |
| `timeout`                | 0s         | Total compaction/recovery deadline; 0 uses only the caller deadline |
| `max_tokens`             | 0          | Absolute token count trigger (overrides `threshold` when set)    |
| `keep_last_messages`     | 10         | Messages preserved during compaction                             |
| `strategy`               | adaptive   | `adaptive` tries one pass when it fits, `fixed` splits up front  |
| `receipts.max_length`    | 4096       | Total receipt bytes in the rebuilt context, 0 disables receipts  |
| `receipts.excerpt_length` | 200       | Bytes per receipt, 0 keeps tool names and status only           |
| `chunks`                 | 1          | Maximum sequential chunks (1 disables splitting)                 |
| `agent`                  |            | Agent for generating summaries                                   |
| `reuse_prefix`           | true       | Try the active chat prefix for single-pass self-compaction       |
| `prompt`                 |            | Named prompt for self-compaction (overrides `agent`)             |
| `tool_result_max_length` | 200        | Max bytes per tool result sent to the summarizer; <= 0 omits them |
| `truncation_retries`     | 150, 100, 50, 0 | Smaller lengths for over-budget requests and provider overflow |
| `prune.mode`             | off        | When to prune old tool results: `off`, `iteration`, `compaction` |
| `prune.protect_percent`  | 30         | % of context window to protect from pruning                      |
| `prune.arg_threshold`    | 200        | Min estimated tokens for tool call args to be prunable           |

`max_tokens` takes priority over `threshold` when set. The agent's `context:` field sets the effective context window
size and takes priority over provider-reported values.

Automatic compaction runs before a model request needs the space, not after a completed answer. A following `/new`
or process exit therefore does not pay for a discarded summary. Explicit `/compact` and bounded overflow recovery
are unchanged. Compaction time includes failed attempts as well as successful summaries.

The recent-message count excludes internal UI bookkeeping such as bookmarks. Tool calls and their results remain
together when choosing the preserved tail. Before accepting new input, Aura rechecks the input budget after compaction;
a summary that leaves too little space is an admission failure. Automation, including `/until`, stops on that error
instead of retrying rejected input. Interactive sessions stay open so you can compact, clear context or revise the input.

Aura adjusts the active model's estimate for observed overhead such as chat templates. A dedicated summarizer uses
the local estimator and its own input budget. It does not inherit that adjustment. Changing models or resetting token
state clears the calibration. The provider can still report an overflow.

See [Compaction Config]({{ site.baseurl }}/configuration/features#compaction) for the full YAML.

## Per-Agent Overrides

Agents override compaction via `features.compaction` in their frontmatter. Resolution order:

1. `prompt` set → **self-compact**: current agent's model with the named prompt. Dedicated compaction agent bypassed.
2. `agent` set → use that dedicated agent.
3. Neither set after merging → **prune-only**: mechanical pruning without LLM summarization.

Self-compaction inherits the active agent's current `model.think` and `model.generation` settings,
including thinking budgets, sampling controls and output limits. A dedicated compaction agent uses
its own settings. Set `features.compaction.think` to override only the reasoning setting on either path.
It accepts the same values as `model.think`, including `off` and `auto`. Omit it to inherit the selected model's
setting. The override applies to every chunk and overflow retry. Generation settings and ordinary turns stay unchanged.

```yaml
# Self-compact
features:
  compaction:
    prompt: "Compaction"
    think: low

# Different dedicated agent
features:
  compaction:
    agent: "FastCompactor"

# Tweak thresholds only
features:
  compaction:
    threshold: 95
    keep_last_messages: 20
```

## Chunked Compaction

With `chunks: 1` both strategies use one pass. With a higher chunk count, `strategy` determines when Aura splits.

- `adaptive` first tries a single summary if the request at `tool_result_max_length` fits the known input budget.
  When the estimated input is too large, Aura packs consecutive messages into up to the configured number of
  requests. It accounts for the previous summary before choosing each boundary. An indivisible oversized tool batch
  and the last available chunk can still require shorter excerpts. An unknown budget or unexpected provider overflow
  uses the fixed split.
- `fixed` splits the history into the requested number of chunks immediately, or fewer when there are too few
  messages or splitting would separate tool calls from results.

An exhausted explicit output limit stops compaction immediately in either strategy.

Each chunk receives the preceding summary. Tool calls stay with their results. Only the final request includes the
current todo state.

## Progressive Retry

Overflow recovery requires the estimated request size to decrease, not merely its
message count. It can reduce the preserved tail to zero; zero preserves no
non-system messages. An ineffective zero-tail attempt or a skipped recovery stops
with an error. At most three consecutive provider-overflow recoveries are allowed
without a successful main response; cancellation stops recovery immediately.

### Summarization request budget

Each summarization request — the single pass, or each chunk — is admitted against an estimated input budget before it
is sent. The budget reuses the conversation's own compaction trigger, applied to the summarizer's context window:
`max_tokens` when set and smaller than that window, otherwise `threshold` percent of the window. A `max_tokens` that
reaches or exceeds a smaller summarizer window would leave no room for the summary, so that window's `threshold`
percentage applies instead. A `threshold` above 100 (automatic compaction effectively disabled) is capped at the window
and leaves no headroom; a `threshold` at or below 0 cannot derive a budget and is a configuration error. When the
summarizer's agent sets a positive `max_output_tokens`, that many tokens then stay free within the window. Nonpositive
provider sentinel values remain unchanged on the wire and are not treated as finite output caps. The budget limits only
what is sent; it never caps the summary, its reasoning or the task. A `max_output_tokens` that leaves no input room is
a configuration error. With neither a known window nor `max_tokens`, no budget is applied and only provider overflow
handling remains. The window is the summarizer agent's configured `context`, otherwise the context the provider reports
for the model.

An isolated request tries `tool_result_max_length` and then `truncation_retries` in order. Larger
lengths that do not fit are skipped without a provider call. If the provider still reports a context overflow, the
request moves on to the next length. For providers exposing truncation and context-shift controls (Ollama), compaction
disables both so overflow is reported. An empty summary, tool call, authorization error, exhausted transport retries
or cancellation stops the isolated request. Chunks choose their lengths independently, so one large tool result
does not shorten the evidence of every other chunk.

A summary is accepted only if the provider does not report it cut off. When the provider reports that generation
stopped at a length limit (`finish` `length`, normalized from llama.cpp/OpenAI-compatible `finish_reason`, Ollama
`done_reason` and the Fantasy-based providers), the summary may be incomplete and never replaces the history. If the
summarizer agent's `max_output_tokens` was used up, compaction fails at once, because less input would not help.
Otherwise the request moves on to the next length, which leaves more room; when the lengths run out it fails with
`ErrCompactionSummaryCutOff`. Recovery then stops instead of shortening the preserved tail. A provider that reports no
finish reason is accepted as before; that is not proof of completeness. Reported errors, content filtering and tool-call
termination are rejected even when the provider supplies text without actual tool calls. The debug log records the
finish reason of each accepted summary. Ordinary chat responses are unaffected by this check.

User and assistant text is never shortened. When even the last configured length does not fit, compaction fails
with `ErrCompactionInputBudget`, naming the estimate, the budget and how the budget was derived. The conversation is
unchanged. Recovery does not retry with a shorter preserved tail, because that would only enlarge the request. Raise
`chunks`, clear context or start a new conversation. A provider overflow at the last length keeps the earlier
behaviour: recovery then also reduces `keep_last_messages` towards 0. Set `truncation_retries: []` to use only
`tool_result_max_length`.

Self-compaction uses the session estimator and its observed input overhead. A dedicated agent uses local estimates
without the main provider's calibration or native token-count endpoint. The estimates include image allowances and,
for the prefix request, tool schemas. Provider overflow handling remains necessary.

`timeout` bounds the whole recovery, including all chunks and retries. It cannot extend the parent task deadline.
For a short automated assessment, a single chunk and a bounded timeout avoid multiplying summarization calls.

## Tool receipts

After compaction, Aura attaches current-turn tool receipts outside the generated summary. `receipts.max_length`
bounds the entire section including headings and omission notices. Zero disables it. If the metadata alone exceeds
the budget, Aura omits the section. `receipts.excerpt_length` limits response text per call, cutting at a UTF-8
boundary. Zero retains tool names and status only. Both limits are nonnegative byte counts and can be overridden
independently. `tool_result_max_length` separately controls what the summarizer sees.

Aura prioritizes the latest response per tool, then fills remaining space with recent calls. It keeps the original
order and call numbers and marks omissions and excerpts. Plugins still have the full current-turn tool history.

Receipts take precedence over conflicting summary claims. They only confirm what the tool reported, including failed
or suppressed actions. An omitted receipt tells you nothing about whether an action ran.

## Plugin Hooks

**`BeforeCompaction`** fires before compaction; skip by returning `sdk.Result{Compaction: &sdk.CompactionModification{Skip: true}}`. Context: `Forced`, `TokensUsed`, `ContextPercent`, `MessageCount`, `KeepLast`. **`AfterCompaction`** fires after completion (read-only). Context: `Success`, `PreMessages`, `PostMessages`, `SummaryLength`. Neither hook fires on the prune-only path. See [Plugins]({{ site.baseurl }}/features/plugins#hook-timings).

## Pruning

Pruning removes old tool results and large tool call arguments to reclaim context space without summarizing. Three modes: `off` (default), `iteration` (after each tool-use loop), `compaction` (during compaction). Only arguments exceeding `arg_threshold` estimated tokens are candidates. The most recent messages covering `protect_percent` of the context window, including the message crossing that boundary, are protected. The latest unanswered tool-call batch and all its results remain intact until an assistant response has assessed them.

```yaml
compaction:
  prune:
    mode: "off"
    protect_percent: 30
    arg_threshold: 200
```
