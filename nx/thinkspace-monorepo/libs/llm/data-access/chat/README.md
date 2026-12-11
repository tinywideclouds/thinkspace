# llm-data-access-chat

Driven HTTP and WebSocket adapters (`ChatApiService` and `ChatSocketService`) for chat graph events, digests, context recipes, and real-time turn streaming.

## Responsibilities
* **`ChatSocketService`:** Wrap `TransportService` (`@org/llm-core-transport`) and translate `WSEvent` frames to/from `AppEvent` domain commands via `ChatWsFacade` (`@org/llm-facade-chat`).
* **`ChatApiService`:** Execute REST calls for sparse history windows, digests, event pins/tombstones/detachment, context recipe inspection, and preview markdown via `ChatRestFacade`.

## Rules
* **MUST** remain stateless and expose strictly `@org/llm-domain-chat` contracts to upper layers.
* **MUST NOT** import `@org/llm-state-*` or `@org/llm-core-protos` directly.