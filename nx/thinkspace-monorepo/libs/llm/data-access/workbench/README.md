# llm-data-access-workbench

Driven HTTP adapter for Git workbench status, directory trees, file previews, and candidate unified diffs.

## Responsibilities
* Execute REST requests via Angular `HttpClient` against `/api/spaces/:spaceId/workbench/*`.
* Decode `protojson` responses into `@org/llm-domain-workbench` models using `WorkbenchRestFacade` (`@org/llm-facade-workbench`).

## Rules
* **MUST** remain stateless (caching and ref selection belong in `@org/llm-state-workbench`).
* **MUST** return pure `@org/llm-domain-workbench` types across its public API.
* **MUST NOT** import `@org/llm-state-*` or `@org/llm-core-protos` directly.