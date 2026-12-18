# llm-ui-node-inspector

Pure presentational node inspection sidebar (`NodeInspectorComponent`), gate action widget (`GateActionPanelComponent`), and specialized LLM node panels (`Prompt`, `Model`, `Candidate`, `Proposal`, `Flow`, and `Planned` stages) built on `@org/core-ui-graph` inspector primitives.

## Rules
* **MUST** remain 100% presentational (`input()` / `output()` only).
* **MUST NOT** import `@org/llm-state-*`, `@org/llm-data-access-*`, `@org/llm-facade-*`, or `@org/llm-core-protos`.
* **MUST** import domain contracts exclusively from `@org/llm-domain-*`, `@org/core-file-utils`, and `@org/core-ui-graph`.