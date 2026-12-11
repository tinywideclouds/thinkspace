# llm-data-access-thinkspace

Driven HTTP adapter for ThinkSpace workspace, chat catalog, settings, and shortcut endpoints.

## Responsibilities
* Execute REST requests via Angular `HttpClient` against `/api/spaces/*`.
* Translate raw `protojson` wire payloads and request bodies to and from `@org/llm-domain-thinkspace` models using `SpaceRestFacade` (`@org/llm-facade-thinkspace`).

## Rules
* **MUST** remain stateless (no session Signals or UI caching).
* **MUST** return pure `@org/llm-domain-thinkspace` types across its public API.
* **MUST NOT** import `@org/llm-state-*` or `@org/llm-core-protos` directly.