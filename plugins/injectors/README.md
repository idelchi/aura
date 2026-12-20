# Injectors

Injectors hook into the conversation loop and inject system messages to steer LLM behavior. They fire at specific points: before a chat turn, during streaming, after a response, after a tool call, or on error.

Each injector lives in its own subdirectory with a `plugin.yaml` and one or more `.go` files.

## Included injectors

| Plugin                  | What it does                                                                      |
| ----------------------- | --------------------------------------------------------------------------------- |
| done-reminder           | Reminds the LLM to call the Done tool when it stops without finishing             |
| empty-response          | Nudges the LLM when it returns an empty response                                  |
| failure-circuit-breaker | Asks the agent to reconsider after consecutive tool failures                     |
| [repetition](repetition/) | Interrupts exact repetition in streaming reasoning and retries the reply once     |
| loop-detection          | Detects consecutive identical tool calls                                          |
| max-steps               | Disables tools and forces a summary after the iteration limit is reached          |
| response-validation     | Requests a bounded correction when a final answer violates its response format |
| required-tools          | Requires configured tools to succeed before the current user turn completes |
| session-stats           | Injects a session summary every 5 turns (elapsed time, tool calls, context usage) |
| todo-not-finished       | Nudges the LLM when it stops but has incomplete tasks                             |
| todo-reminder           | Periodic reminder to review and update the TodoList                               |
