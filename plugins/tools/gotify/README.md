# gotify

Tool plugin. Lets the LLM send push notifications via a Gotify server. Supports INFO, WARNING, and ERROR severity levels.

Requires env vars: `GARFIELD_LABS_GOTIFY_URL`, `GARFIELD_LABS_GOTIFY_TOKEN`.

`GOTIFY_LOG_LEVEL` sets the minimum severity. A task's allowlisted `sdk.Context.Env` value takes precedence over the
startup environment for that invocation only.

Below-threshold calls succeed with an explicit suppressed result and make no HTTP request. Sent notifications return the
server's message ID. A successful HTTP status without a valid receipt is an error.

Delivery retries transient network failures, HTTP 429 and server errors (except 501), with exponential waits of 2–30
seconds and `Retry-After` support. It allows up to 13 attempts, ten seconds per request, within four minutes or the caller's
earlier deadline. Authentication and other permanent client errors are not retried. The token travels in `X-Gotify-Key`,
not the URL. A lost response after server acceptance can still cause a duplicate; Gotify has no idempotency key.
