# llm-state-thinkspace

Pure reactive Angular Signal store managing workspace, chat thread catalog, space settings, and slash-command/shortcut state.

## Responsibilities
* Load and switch active spaces and chat threads via `@org/llm-data-access-thinkspace` (`ThinkspaceApiService`).
* Guard concurrent space/chat/settings transitions against out-of-order network responses using request nonces.
* Derive active ThinkState metadata, challenge defaults, and fallback composer slash commands from shortcuts.

## Rules
* **MUST** use `inject()` for all dependency resolution.
* **MUST NOT** import `HttpClient`, `TransportService`, `@org/llm-facade-*`, or `@org/llm-core-protos`.
* **MUST** import domain contracts and pure command helpers exclusively from `@org/llm-domain-thinkspace`.