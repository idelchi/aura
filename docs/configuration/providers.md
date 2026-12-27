---
layout: default
title: Providers
parent: Configuration
nav_order: 3
---

# Providers

Providers are YAML files in `.aura/config/providers/`. Each file configures a connection to an LLM backend.

## Provider Types

| Type         | Protocol                       | Capabilities                                                   |
| ------------ | ------------------------------ | -------------------------------------------------------------- |
| `ollama`     | Native Ollama API              | Chat, embedding, thinking, vision                              |
| `llamacpp`   | OpenAI-compatible              | Chat, reranking, thinking, vision, STT (whisper), TTS (kokoro) |
| `llamaswap` | llama-swap with llama.cpp workers | llama.cpp inference, per-model tokenization, load/unload routing |
| `openrouter` | OpenRouter API                 | Chat, embedding (cloud models, token auth)                     |
| `openai`     | OpenAI Responses / Chat Completions | Chat, embedding, transcription, synthesis                  |
| `anthropic`  | Native Anthropic Messages API  | Chat, thinking, vision, tools                                  |
| `google`     | Native Gemini API              | Chat, thinking, vision, tools, embedding                       |
| `copilot`    | GitHub Copilot (dual-protocol) | Chat (GPT via Responses API, Claude via Messages API)          |
| `codex`      | OpenAI Plus (Responses API)    | Chat (ChatGPT Plus/Pro subscription)                           |
| `script`     | Local replay file              | Deterministic chat for tests (no model)                        |

All providers implement a 4-method core interface (Chat, Models, Model, Estimate). Optional capabilities use opt-in interfaces discovered via `providers.As[T](provider)`.

## YAML Schema

```yaml
provider_name:
  # Required for most providers; optional for anthropic/google (have defaults).
  url: http://host.docker.internal:11434

  # Determines which API protocol to use (required).
  # Values: ollama, llamacpp, llamaswap, openrouter, openai, anthropic, google, copilot, codex.
  type: ollama

  # Auth token. Falls back to AURA_PROVIDERS_{NAME}_TOKEN env var.
  # token: ""

  # Additional HTTP headers (openai type only). Values support environment expansion.
  # headers:
  #   X-Custom-Header: value

  # Wire API for type openai only: responses or chat_completions.
  # Omitted: SDK model-name detection. Set responses for current OpenAI models.
  # api: responses
  # reasoning_content_models:
  #   - local/*

  # How long models stay loaded in VRAM (Ollama only). Go duration syntax.
  # keep_alive: 15m

  # Wait for server to start responding. Does not affect streaming. Default: 5m.
  # timeout: 5m

  # Model visibility filter for `aura models` and `/model`.
  # Does NOT affect --model flag or feature agents.
  models:
    include: [] # Glob patterns — empty means all
    exclude: [] # Applied after include

  # Declared capabilities. Empty = all assumed.
  # Values: chat, embed, rerank, transcribe, synthesize.
  # capabilities: []

  # Defaults for transient chat failures on every provider. Set max_attempts to 0 to opt out.
  retry:
    max_attempts: 10
    base_delay: 2s
    max_delay: 1m
```

Retries belong to each individual Chat call, including calls made by feature agents. They use exponential backoff with
jitter for network failures, rate limits and temporary server errors. `max_attempts: 3` allows up to four requests;
`0` disables retries. Each concurrent call has its own budget. `base_delay` and `max_delay` must be positive, with
`max_delay >= base_delay`; the maximum caps jitter too. A rate limit's `Retry-After` (seconds, HTTP date or
`retry-after-ms`) is a minimum wait and may exceed `max_delay`. Aura does not sleep after the final failed attempt.

Aura shows the retry number and wait before reconnecting. If a stream breaks mid-reply, the interrupted text may
remain visible. Aura marks the interruption and starts the reply afresh. Only the completed answer enters model
history or dispatches tools. Streaming library callers must install `providers.WithRetryHandler` to separate attempts
if they want retries after receiving partial output.

Cancellation and the caller's deadline interrupt requests and backoff waits. Authentication failures, invalid requests,
exhausted credit and context-window errors stop immediately. Retries cover chat requests only. They do not rerun tools,
whole tasks, model discovery or embeddings. Task `foreach.retries` repeats an entire item and can repeat tool actions.

For `type: openai`, set `api: responses` when using the OpenAI API or a gateway that implements Responses.
Set `api: chat_completions` for a server that only implements Chat Completions. This explicit choice also applies
to models introduced after the SDK was released; an unrecognized name must not determine which endpoint you use.
Omitting `api` retains the SDK's model-name detection. Copilot follows its discovered supported endpoints, and
Codex always uses Responses.

For mixed gateways, list model names or `*` patterns under `reasoning_content_models` on the `openai` provider.
Matching models use Chat Completions even when the provider defaults to Responses. Aura sends the retained thinking
of each assistant message in `reasoning_content`, including messages with tool calls. Use only for endpoints that
accept that field. Other models keep the provider's usual API. The patterns match the full model ID sent to the
gateway, including any routing prefix. They do not affect model discovery or restore reasoning removed by compaction.

For gateways that keep a conversation on one backend, set a session header on the OpenAI-compatible provider.

```yaml
gateway:
  type: openai
  url: https://gateway.example.com/v1
  session:
    header: x-bf-session-id
    models:
      - auto/*
```

Aura sends an opaque ID for matching chats. The conversation keeps the same ID across turns, renames, resumes,
delegated calls and same-model prefix compaction. New sessions and forks get a fresh ID, even if they reuse the same
filename. Omit `models` to include every chat route. Discovery and separate summary requests omit the header.
The gateway controls how long it remembers a backend and what happens when that backend fails.

For `type: openrouter`, `url` applies to model discovery, embeddings and streaming chat. Omit it to use
`https://openrouter.ai/api/v1`, or supply an absolute HTTP(S) base URL for an OpenRouter-compatible gateway, including
its path prefix. Trailing slashes are accepted; put authentication in `token`, not URL credentials or query parameters.

## Token Resolution

1. `token` field in provider YAML — supports `$VAR` / `${VAR}` expansion
2. `AURA_PROVIDERS_{NAME}_TOKEN` environment variable
3. Value from `--env-file`

```yaml
openrouter:
  type: openrouter
  url: https://openrouter.ai/api/v1
  token: ${OPENROUTER_API_KEY}

anthropic:
  type: anthropic
  token: ${ANTHROPIC_API_KEY}
```

## Examples

```yaml
# Ollama (local)
my_ollama:
  url: http://host.docker.internal:11434
  type: ollama
  keep_alive: 15m
  models:
    exclude: ["*embed*"]

# OpenAI (also works for Groq, DeepSeek, or any /v1/responses-compatible service)
openai:
  url: https://api.openai.com/v1
  type: openai
  timeout: 5m

# Anthropic — URL defaults to https://api.anthropic.com
anthropic:
  type: anthropic
  timeout: 5m

# Google Gemini — URL defaults to Google's endpoint
google:
  type: google
  timeout: 5m

# GitHub Copilot — authenticate via `aura login copilot` or AURA_PROVIDERS_COPILOT_TOKEN
copilot:
  type: copilot
  timeout: 5m

# ChatGPT Plus/Pro — authenticate via `aura login codex` or AURA_PROVIDERS_CODEX_TOKEN
codex:
  type: codex
  timeout: 5m
```

---

## Local servers and gateways

For Chat Completions, Aura forwards explicitly configured `seed`, `stop` and `top_k`. Set `top_k` only on servers
that support this extension. Responses requests omit all three.

For the `openai` type, `generation.think_budget` is forwarded as the
`thinking_budget_tokens` extension on both Chat Completions and Responses requests.
Use it with a compatible backend; the OpenAI API itself does not support this numeric
budget. Omitting it leaves the backend default unchanged. Bifrost requires its
documented passthrough header to retain extensions:

```yaml
bifrost:
  type: openai
  url: https://bifrost.example.com/v1
  token: ${BIFROST_TOKEN}
  headers:
    x-bf-passthrough-extra-params: "true"
```

Use `llamacpp` for llama-server and its native router. Use `llamaswap` for llama-swap backed by llama.cpp workers:

```yaml
local_models:
  type: llamaswap
  url: http://localhost:8080
```

Both share the chat implementation. llama-swap routes native properties, template application and tokenization through `/upstream/<model>/`; its unload API is `/api/models/unload/<model>`. Loading requests the worker's properties. These routes differ from llama.cpp's native router, which uses `/models/load` and `/models/unload`.

Model listings retain the context and capabilities the server advertises. Aura reads effort levels from
`reasoning.supported_efforts` in the catalog and `chat_template_caps.reasoning_effort_levels` in the selected
worker's `/props`. If thinking support is unknown, Aura compares templates with thinking enabled and disabled.
This uses no generated tokens. An unchanged template or an unavailable template endpoint leaves support unknown.
Preserving prior reasoning is a separate capability.

Bifrost uses `type: openai` with its `/v1` URL and qualified model IDs. It does not expose llama-swap's native control endpoints. Reasoning efforts follow the OpenAI contract; model-specific template switches are not inferred or injected into gateway requests. If the upstream has no token-count endpoint, native estimation reports that limitation and uses the configured local estimator. Use `rough+tiktoken` explicitly when native counting is unavailable.

## Script

The `script` provider replays a JSON file of scripted responses, tool calls, delays and typed failures through the
real engine. It exists to test automation clients and lifecycle behaviour deterministically.

```yaml
scripted:
  type: script
  script: /abs/path/script.json
```

```json
{
  "models": [{ "name": "script", "context": 65536 }],
  "steps": [
    { "content": "Looking.", "calls": [{ "name": "Bash", "args": { "command": "ls" } }] },
    { "content": "partial", "stall": "30s" },
    { "error": { "class": "server", "status": 503, "message": "the engine is not running" } }
  ]
}
```

Each chat request consumes the next step: `delay` (wait before responding), `thinking`, `content`, `stall` (wait
after streaming, before returning), `calls` (`id` optional), `finish` (the reported finish reason: `stop`, `length`,
`tool_calls`, `content_filter`, `error`, `other` or `unreported`; by default `tool_calls` with calls and `stop`
otherwise) or `error` (`class` is one of `network`, `server`, `rate_limit`, `auth`, `credit`, `model_unavailable`,
`content_filter`, `context`; optional `status`, `retry_after`).
Waits honour cancellation. `metadata_error` (same shape as `error`) fails every model metadata request. The replay
position is persisted in `<script>.cursor` (a step is consumed when it starts), so a run killed and resumed in a new
process continues with the next step; delete the cursor to restart. An exhausted script fails the request explicitly.
Unknown fields, classes or durations fail at load.

## Catwalk Registry

The `openai` provider resolves model IDs from `GET /models`, so gateways do not need a separate
`GET /models/<id>` endpoint. Explicit model IDs also work when absent from the catalog, such as gateway routing aliases.
The server validates their availability when called; Aura does not invent capabilities for an unknown alias.
Catalog errors still propagate. Requests retain that qualified ID; registry enrichment also
recognizes the matching provider prefix. The provider's `api` setting selects the wire protocol.
Catalog context lengths and reported vision, tools and reasoning capabilities are retained. Missing capability
fields remain unknown.

Model capabilities (context length, vision, thinking levels) are enriched at startup using [Catwalk](https://catwalk.charm.sh) metadata. Aura ships with compiled-in embedded data for offline use. On startup it fetches fresh data and caches it to `.aura/cache/catwalk/`; on failure it falls back to the disk cache then the embedded data.

Enrichment only fills gaps — it never overwrites capabilities reported by the provider API. Applies to `anthropic`, `openai`, and `google` (their listing APIs return only model IDs). Other providers build capabilities inline from their own API responses.

Use `--no-cache` to force a fresh fetch, or `aura cache clean` to delete cached data.

---

Add as many providers as needed — create new YAML files in `providers/`. Any provider type can use a custom URL (remote Ollama instance, self-hosted OpenAI-compatible server, etc.).

## Prompt caching

Aura enables native automatic prompt caching for direct Anthropic conversations, using the provider's default ephemeral
lifetime. Isolated summaries omit cache creation. Self-compaction can reuse the chat prefix. Other providers retain their
native caching behaviour. With llama.cpp the server must still have the prefix in its cache.

Full input-token counts include cached tokens. Provider-reported cache reads and writes appear separately in `/stats`,
saved session usage and debug response lines (`cache_read`, `cache_write`). They are subsets of input, not extra context.
Zero counters can mean either no cache use or an endpoint that does not report it. Aura does not infer hits from latency.

Changing tools, system instructions or compacting history can invalidate a prompt prefix. Ordinary turns preserve prior
reminders. Mode changes can change the tool set. [Deferred discovery](../features/tools.md#deferred-tools) keeps
the prompt and function definitions stable as the model requests schemas.
