---
name: High
description: GPT-OSS 20B editing preset with high reasoning and native token estimation.
inherit:
  - Base
model:
  think: high
mode: Edit
tools:
  disabled: []
features:
  subagent:
    model: parent
  estimation:
    method: native
---
