# gotify

Tool plugin. Lets the LLM send push notifications via a Gotify server. Supports INFO, WARNING, and ERROR severity levels.

Requires env vars: `GARFIELD_LABS_GOTIFY_URL`, `GARFIELD_LABS_GOTIFY_TOKEN`.

`GOTIFY_LOG_LEVEL` sets the minimum severity. A task's allowlisted `sdk.Context.Env` value takes precedence over the
startup environment for that invocation only.
