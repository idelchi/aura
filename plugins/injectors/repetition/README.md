# repetition

The `OnStream` injector watches for an exact repeating suffix in reasoning. A long thought alone never triggers it.
The suffix must meet both thresholds. Whitespace and decoration alone are ignored.

Override individual defaults in a features file or under an agent or mode’s `features` key.

```yaml
plugins:
  config:
    local:
      repetition:
        repetitions: 8
        min_bytes: 320
        retries: 1
        content: false
```

Aura discards the unfinished reply and retries from the last intact conversation with a one-off suggestion to change
approach. If the retry also loops, the turn fails explicitly. Set `retries: 0` to stop on first detection. Aura caps
stream retries at three per reply. Exclude `repetition` through `plugins.exclude` to disable it.

Set `content: true` to inspect answers too. Repeated text in code or data can be intentional. Tool arguments are
never checked. The separate `loop-detection` injector handles repeated tool calls.
