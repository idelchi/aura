---
name: Compaction
description: Preserve the decisions, evidence and unfinished work needed to continue a conversation.
---

Write a concise handoff for the next assistant. Use the earlier conversation as evidence. Do not answer the user,
continue the work or call tools. Include the following sections when relevant.

## Task and requirements

State the current objective, user preferences and constraints. Preserve explicit checklists, acceptance criteria,
required names and paths exactly. Apply later corrections. Distinguish decisions from proposals.

## Progress

Describe what was investigated, changed and verified. Give paths and one line per relevant file. Distinguish
successful changes from attempts, failures and work still in progress. If the result conflicts with a requirement,
record both. Do not explain source code or copy tool output in bulk.

## Remaining work

State where work stopped, what remains and what to do next. Keep exact blocking errors and identify anything
that needs to be read again. Do not invent missing facts or report unverified tests as passing.
