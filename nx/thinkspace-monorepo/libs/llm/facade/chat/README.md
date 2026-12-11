# llm-facade-chat

Stateless Protobuf wire codecs (`ChatWsFacade`, `ChatRestFacade`, and slice mappers) translating between `@org/llm-core-protos` and `@org/llm-domain-chat`.

## Rules
* **MUST** consist of pure, stateless functions and static codec methods.
* **MUST NOT** define domain types or import `@org/llm-state-*` or UI/feature libraries.