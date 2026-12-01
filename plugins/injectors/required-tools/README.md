# required-tools

Opt-in completion requirement: every configured tool must succeed at least once in the current user turn. Use exact tool
names in `tools`. An empty list leaves behavior unchanged. Enable it only where those calls are always appropriate.

```yaml
features:
  tools:
    max_steps: 10
  plugins:
    include:
      - required-tools
    config:
      local:
        required-tools:
          tools:
            - Review
```

A premature final answer receives a reminder within the existing `max_steps` budget. Missing calls at the limit produce
a policy failure instead of successful completion; unlimited steps are rejected when a requirement is outstanding.
`Done` is blocked until the other requirements succeed, including when submitted alongside them in the same batch.

Only successful execution receipts count. Failed calls, pending calls and prose do not. Tool history is scoped to the
current user turn and survives compaction. A tool's successful no-op or suppression counts; this plugin does not interpret
its arguments, validate its conclusions or guarantee external effects beyond what the tool itself reports.
