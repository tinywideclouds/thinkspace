# llm-state-chat

Pure reactive Angular Signal stores managing the chat, timeline, aside, flow-telemetry, and cognitive-gate state machine.

## Responsibilities
* Orchestrate chat session lifecycle via `@org/llm-data-access-chat` (`ChatSocketService`, `ChatApiService`).
* Maintain partitioned reactive state (`GraphStore`, `TimelineStore`, `AsideStore`, `FlowStore`, `CognitiveStore`, `UiSettingsService`).
* Enforce viewport hysteresis eviction, sparse history islands, and LRU/TTL context recipe caching.

## Rules
* **MUST** use `inject()` for all dependency resolution.
* **MUST NOT** import `HttpClient`, `TransportService`, `@org/llm-facade-*`, or `@org/llm-core-protos`.
* **MUST** import domain contracts exclusively from `@org/llm-domain-*`.