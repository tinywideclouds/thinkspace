# llm-feature-chat

Smart feature library (`ChatContainerComponent` and sub-features: `ChatComposerComponent`, `ChatSidePanelComponent`, `ChatModalsComponent`, `ChatDagObservatoryComponent`) driving the interactive conversation and multi-agent observatory surface.

## Responsibilities
* Coordinate `@org/llm-state-chat` stores (`ChatConnectionService`, `CognitiveStore`, `FlowStore`, `AsideStore`) and `@org/llm-state-thinkspace` with presentational UI components.
* Manage Focus Mode, right-panel persistence, Wikipedia `!w` bang autocomplete, pre-flight context approval modals, and the full-screen Epic/Flow DAG observatory.

## Rules
* **MUST NOT** import `@org/llm-facade-*`, `@org/llm-core-transport`, or `@org/llm-core-protos`.
* **MUST** import domain contracts exclusively from `@org/llm-domain-*`.