# llm-domain-workbench

Pure TypeScript domain models, candidate ref/ID utilities, and unified diff hydration helpers for Git workbench state.

## Rules
* **MUST** remain framework-free (no Angular, RxJS, HTTP, WebSocket, or Protobuf imports).
* **MUST** import diff parsing/record primitives from `@org/core-file-utils`.