# llm-ui-chat-input

Pure presentational chat composer (`ChatInputComponent`), slash-command drawer (`SlashCommandDrawerComponent`), `!` external context drawer (`BangCommandDrawerComponent`), and staged command card (`StagedCommandCardComponent`).

## Rules
* **MUST** remain 100% presentational (`input()` / `output()` only).
* **MUST NOT** import `@org/llm-state-*`, `@org/llm-data-access-*`, `@org/llm-facade-*`, or `@org/llm-core-protos`.
* **MUST** import domain contracts exclusively from `@org/llm-domain-*`.