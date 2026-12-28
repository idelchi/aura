# tool-cycles

Install separately for tasks where a model might keep repeating several successful calls in the same order.
The standard injector pack leaves this plugin out. From an Aura checkout with the matching SDK published, run

```sh
aura plugins add ./plugins/optional/tool-cycles
```

The defaults below can be overridden in `config/features/plugins.yaml`.

```yaml
plugins:
  config:
    local:
      tool-cycles:
        cycles: 12
        max_period: 4
```

A cycle contains two to `max_period` calls and at least two different tool names. For example, alternating
`Move` and `Observe` 12 times takes 24 calls. An intervening failure or a different order breaks that sequence.
Set `cycles` to zero to disable detection. Both settings must be at least two to activate it.

1. After `cycles` repetitions, ask the agent to check whether the action is working.
2. After twice that many, ask it to try another method or report the gap.
3. After three times that many, hand the pending reply to its configured `/optional` backup. If no backup is
   available, disable the repeating tools for the rest of this turn. Other tools remain available.

The last two actions require repeated inputs. For each position in the cycle, at least half the calls must reuse
arguments seen at that position in the measured sequence. A model reading a different file on every pass can
receive the first reminder but keeps its tools. Results can change throughout a loop, especially screenshots.

The plugin checks completed calls. It cannot cancel a running tool or prevent the remainder of an already issued
batch. The history survives compaction and starts fresh on a new user turn or a handoff.
