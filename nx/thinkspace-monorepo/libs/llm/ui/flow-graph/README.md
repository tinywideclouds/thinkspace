# llm-ui-flow-graph

Pure presentational top-to-bottom Flow Diamond DAG canvas (`FlowGraphComponent`), pipeline overview sidebar (`FlowOverviewPanelComponent`), and pure layout/badge helpers.

## Rules
* **MUST** remain 100% presentational (`input()` / `output()` only).
* **MUST NOT** import `@org/llm-state-*`, `@org/llm-data-access-*`, `@org/llm-facade-*`, or `@org/llm-core-protos`.
* **MUST** import domain contracts exclusively from `@org/llm-domain-*` and `@org/core-ui-graph`.