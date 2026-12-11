# llm-state-workbench

Pure reactive Angular Signal store managing Git workbench refs, directory trees, file previews, and candidate diff materialization.

## Responsibilities
* Coordinate workbench status, tree browsing, and file selection via `@org/llm-data-access-workbench` (`WorkbenchApiService`).
* Maintain bounded LRU + TTL caches and in-flight request deduplication for candidate diffs and file previews.
* Automatically reset active refs, previews, and materialized caches when `ThinkspaceStateService` switches space or chat.

## Rules
* **MUST** use `inject()` for all dependency resolution.
* **MUST NOT** import `HttpClient`, `TransportService`, `@org/llm-facade-*`, or `@org/llm-core-protos`.
* **MUST** import domain types and pure diff/ref utilities exclusively from `@org/llm-domain-workbench` and `@org/core-file-utils`.