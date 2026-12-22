# loop-detection

The advisory warns when consecutive calls have identical names, arguments, results and errors. A changing result
counts as progress. A repeated acknowledgement can still reflect a successful action, so the warning asks the agent
to check the state.

`window` sets the default number of consecutive calls (default and minimum 2). Set `windows` under
`features.plugins.config.local.loop-detection` to override it by exact tool name.

```yaml
window: 2
windows:
  advance: 4
```

`disable_tool: true` enforces a stricter retrieval policy. It disables the tool for this turn after the configured
number of successful calls with identical arguments, even if the result changed. This suits repeated log retrieval.
Failures never disable the tool. Avoid this option for polling and interactive controls.

`unavailable_limit: 2` opts into stopping after two consecutive failed calls to tools that are no longer available
in this turn (including exhausted call budgets). Default `0` disables this policy.
The `BeforeChat` hook uses Aura's tool availability, not error-message matching.

`failure_limit` defaults to 6. Consecutive failures must match on tool, arguments, result and error. A different
argument, changed output or successful call breaks the streak. Set the limit to 0 to keep warnings only.
An exhausted [optional prompt](../../../docs/commands/task.md#handing-work-between-sessions) can hand off to
another agent. Ordinary prompts stop with the failure reason.
