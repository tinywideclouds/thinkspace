# llm-feature-workbench

Smart feature container (`WorkbenchViewerComponent`) for browsing repository trees, inspecting historical proposal batches, and reviewing active candidate branches.

## Responsibilities
* Orchestrate `@org/llm-state-workbench` and `@org/llm-state-thinkspace` to load status, trees, file previews, and parent-baseline diffs.
* Guard concurrent refreshes and file switches against stale responses using request nonces.
* Emit review decisions upward to the shell without coupling directly to `@org/llm-state-chat`.

## Rules
* **MUST NOT** import `@org/llm-state-chat`, `@org/llm-facade-*`, `@org/llm-core-transport`, or `@org/llm-core-protos`.