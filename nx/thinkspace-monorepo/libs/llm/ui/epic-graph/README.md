# llm-ui-epic-graph

Pure presentational Kahn-wave Epic DAG canvas (`EpicGraphComponent`), workspace manager (`EpicGraphManagerComponent`), progress monitor (`EpicProgressMonitorComponent`), and scope/package inspector panels.

## Rules
* **MUST** remain 100% presentational (`input()` / `output()` only).
* **MUST NOT** import `@org/llm-state-*`, `@org/llm-data-access-*`, `@org/llm-facade-*`, or `@org/llm-core-protos`.
* **MUST** import domain contracts exclusively from `@org/llm-domain-*`, `@org/core-file-utils`, and `@org/core-ui-graph`.