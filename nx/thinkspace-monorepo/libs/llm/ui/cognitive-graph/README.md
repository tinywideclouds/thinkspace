# llm-ui-cognitive-graph

Pure presentational cognitive graph view (`CognitiveGraphComponent`) displaying Core Anchors (sticky digests), Cognitive Trajectory clusters, and active Working Memory items.

## Rules
* **MUST** remain 100% presentational (`input()` / `output()` only).
* **MUST NOT** import `@org/llm-state-*`, `@org/llm-data-access-*`, `@org/llm-facade-*`, or `@org/llm-core-protos`.
* **MUST** import domain contracts exclusively from `@org/llm-domain-*`.