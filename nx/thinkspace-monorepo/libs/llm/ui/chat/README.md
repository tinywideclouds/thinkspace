# llm-ui-chat

Pure presentational UI cards, gate prompts, and conversation list panels for ThinkSpace chat workflows.

## Components
* **Workflow & Gate Prompts:** `ChatStrategyPromptComponent`, `ChatReviewPromptComponent`, `ChatScaffoldPromptComponent`, `ChatFallbackPromptComponent`, `ChatPhaseGatePromptComponent`.
* **Timeline & Navigation Cards:** `ChatFlowCardComponent`, `ChatDigestChapterComponent`, `ChatListPanelComponent`.

## Rules
* **MUST** remain 100% presentational (`input()` / `output()` only).
* **MUST NOT** import `@org/llm-state-*`, `@org/llm-data-access-*`, `@org/llm-facade-*`, or `@org/llm-core-protos`.
* **MUST** import domain contracts exclusively from `@org/llm-domain-*`.