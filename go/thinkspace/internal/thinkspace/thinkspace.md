# ThinkSpace Architecture

The `thinkspace` package coordinates multi-tenant ThinkSpace environments (`ServiceManager` and `Service`), bridging the cognitive ledger/graph (`internal/thinkgraph`) with the physical artifact workbench (`internal/workbench`)[cite: 2, 3].

## Core Boundaries

* **`internal/workbench`**: Pure-stdlib filesystem containment (`Workbench`), stateless file preview helpers (`BuildFilePreview`, `SanitizeRelativePath`), read-only live/ref exploration (`Explorer`), and VCS/sandbox/patcher contracts (`Versioner`, `Inspector`, `CandidateSandbox`, `FileWorkspace`, `FileReader`, `CommandRunner`, `Patcher`)[cite: 2].
* **`internal/gitfs`**: Git-backed implementations of `workbench.Versioner`, `workbench.Inspector`, and `thinkspace.LedgerArchiver`[cite: 2].
* **`internal/thinkspace`**: Space-level lifecycle coordination (`ServiceManager`, `Service`, `SpaceState`, `SpaceSettings`, `ChatMeta`, `WorkbenchReader`).

## The Dual-Write Architecture

### 1. The Write Model (`thinkgraph.FileLedger`)
`thinkgraph.Dispatcher` appends events, digests, mutations, and space contexts directly to sharded JSONL files under `chats/{id}/ledger/` (`logs/`, `digests/`, `mutations/`, `contexts/`)[cite: 2].

### 2. The Read Model (`thinkgraph.GraphRepository` / BadgerDB)
`thinkgraph.GraphStore` mirrors all ledger writes into a multi-tenant `BadgerDB` instance (typically at `.graphdb`) using `{ProjectID}:{ChatID}` routing keys for fast timeline extraction, sticky digests, and semantic `#tags`[cite: 2].

### 3. Glass Box Rehydration (`Service.SyncGraphContext`)
Before serving a timeline or subgraph, `Service.SyncGraphContext` walks branch ancestry via `EventBranchAnchor` headers (or isolates `flow-*` / `epic-*` subgraphs directly) and invokes `thinkgraph.Rehydrator` to fast-forward (`SyncStatusBehind`) or rebuild (`SyncStatusMismatch`) the BadgerDB index from disk[cite: 2, 3].