# llm-ui-flow

Pure presentational UI components for inspecting multi-agent orchestration flows (`FlowInspectorComponent`) and live manager/worker telemetry logs (`FlowTrackerComponent`).

## Rules
* **MUST** remain 100% presentational (`input()` / `output()` only).
* **MUST NOT** import `@org/llm-state-*`, `@org/llm-data-access-*`, `@org/llm-facade-*`, or `@org/llm-core-protos`.
* **MUST** import domain contracts exclusively from `@org/llm-domain-*`.