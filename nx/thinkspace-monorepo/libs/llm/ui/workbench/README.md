# llm-ui-workbench

Pure presentational UI components for the Git workbench explorer (`WorkbenchTreeComponent`, `WorkbenchHistoryComponent`, `WorkbenchOpenFlowsComponent`) and the chat side-panel desk (`DeskComponent`).

## Rules
* **MUST** remain 100% presentational (`input()` / `output()` only).
* **MUST NOT** import `@org/llm-state-*`, `@org/llm-data-access-*`, `@org/llm-facade-*`, or `@org/llm-core-protos`.
* **MUST** import domain contracts exclusively from `@org/llm-domain-*` and `@org/core-file-utils`.