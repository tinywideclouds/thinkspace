# llm-feature-thinkspace

Top-level application shell (`ThinkspaceShellComponent`) coordinating workspace selection, surface switching (`chat` vs. `workbench`), left navigation drawers (`Chats` and `TOC`), and space settings.

## Responsibilities
* Compose `@org/llm-feature-chat` and `@org/llm-feature-workbench` under a unified header and drawer shell.
* Bridge workspace state (`@org/llm-state-thinkspace`, `@org/llm-state-workbench`, `@org/llm-state-chat`) into presentational UI components (`@org/llm-ui-thinkspace`, `@org/llm-ui-chat`, `@org/core-ui`).
* Route deep-linked workbench file requests and review decisions between chat and workbench surfaces.

## Rules
* **MUST NOT** import `@org/llm-facade-*`, `@org/llm-core-transport`, or `@org/llm-core-protos`.