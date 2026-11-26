# Chat App Mock Data & Transport (`VITE_USE_MOCK=true`)

> ⚠️ **DO NOT EDIT `mock-graph.json` DIRECTLY!**
> `mock-graph.json` is an auto-generated artifact. Manual edits to `mock-graph.json` will be overwritten whenever the generator runs.

## How to Update Mock Data

All mock timelines, digests, scenarios, subgraphs, and full file snapshots live under **`tools/scripts/llm/data/`**:

* `tools/scripts/llm/data/logs/*.jsonl` — Base main-timeline `GraphEvent` shards loaded on startup.
* `tools/scripts/llm/data/digests/*.md` — Markdown digests with YAML frontmatter (`id`, `sticky`, `tags`, `summarizes`).
* `tools/scripts/llm/data/scenarios/*.json` — Scripted WebSocket scenarios triggered via `/debug <name>` or `/d <name>`.
* `tools/scripts/llm/data/subgraphs/*.json` — Subgraph node arrays (`flow-*` / `epic-*`) returned on `loadSubGraph`.
* `tools/scripts/llm/data/files/` — **Full file contents only (never raw diffs)**:
  * Top-level files (e.g. `ref-123.go`) map directly to `files["ref-123.go"]`.
  * Ref-scoped subdirectories (e.g. `files/main/src/main.go`, `files/cand-proj-1/src/main.go`) map to `files["<ref>:<path>"]` so the UI always inspects complete updated files and computes line-highlight ranges cleanly.

## Regenerating `mock-graph.json`

After adding or editing any file under `tools/scripts/llm/data/`, run:

```bash
npx nx run chat-app:generate-mock