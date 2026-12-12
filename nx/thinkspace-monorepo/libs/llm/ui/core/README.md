# llm-ui-core

Shared presentational Angular UI primitives for LLM context inspection across chat, timeline, and modal surfaces.

## Components
* `ContextInspectorComponent`: Renders both pre-flight JIT context review previews (Manager and Worker stages with file/history selection and per-branch task overrides) and bitemporal Context Recipe inspections (`As Sent`, `Simulate Now`, and `Sent ↔ Now` drift deltas).

## Rules
* **MUST** remain 100% presentational (`input()` / `output()` only).
* **MUST NOT** import `@org/llm-state-*`, `@org/llm-data-access-*`, `@org/llm-facade-*`, or `@org/llm-core-protos`.
* **MUST** import domain contracts exclusively from `@org/llm-domain-*`.