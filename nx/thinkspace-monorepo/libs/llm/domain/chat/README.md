# llm-domain-chat

Pure TypeScript domain models, inbound/outbound event contracts (`AppEvent`), and pure projection, trace, and timestamp helpers for chat graphs and multi-agent flows.

## Rules
* **MUST** remain framework-free (no Angular, RxJS, HTTP, WebSocket, or Protobuf imports).
* **MUST** import domain types exclusively from `@org/llm-domain-*` and `@org/core-file-utils`.