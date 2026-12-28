# Runtime Subsystem (`internal/runtime`)

The `runtime` package coordinates ThinkSpace's execution environments, bridging local host workspaces with containerized workbenches and external `ThinkState` gRPC plugins.

Generic Docker Engine SDK primitives (`APIClient`, `ImageManager`, `ProgressReporter`, `NewDirectoryBuildSource`, `StreamContainerLogs`) live in the standalone `github.com/tinywideclouds.com/docker/pkg/docker` workspace module, while `internal/runtime` owns all ThinkSpace-specific container orchestration, gRPC transport, and plugin discovery.

---

## Package Boundaries

```text
internal/runtime/
├── coordinator.go         # Single runtime authority for registration, readiness & inspection
├── container_manager.go   # Managed Docker containers & shared workspace/cache volumes
├── rpc/
│   └── rpc.go             # Shared gRPC ConnectionPool, Dialer, 64 MiB message caps & error unwrapping
├── workbench/
│   ├── client.go          # Remote gRPC WorkspaceFS, Versioner & Inspector client
│   ├── server.go          # Containerized workbench-server gRPC implementation
│   ├── router.go          # Dynamic Local <-> Container router with on-promotion file hydration
│   ├── requirement.go     # Per-SourceRoot local vs. container runtime resolution
│   └── proto.go           # Internal plugin/v1 protobuf mappers
└── thinkstate/
    ├── client.go          # Dual-mode (host + container) ThinkState gRPC client
    ├── server.go          # ThinkStatePluginServiceServer wrapper (used by cmd/golang-plugin)
    ├── control_server.go  # Loopback HTTP control plane (/plugins/ping, /plugins/register)
    ├── lease.go           # Atomic 0600 server.json runtime lease & dynamic port binding
    └── proto.go           # Capabilities & plugin/v1 protobuf mappers
```

### Dependency Direction
* **`runtime/rpc`** depends only on `google.golang.org/grpc` and standard library packages.
* **`runtime/workbench`** and **`runtime/thinkstate`** are decoupled sibling packages; neither imports the other. Both depend downward on `runtime/rpc`, `api/plugin/v1`, `internal/workbench`, and `internal/thinkstate`.
* **`internal/runtime`** sits above both subpackages, combining `go/docker`, `runtime/rpc`, `runtime/workbench`, and `runtime/thinkstate` behind `Coordinator` and `ContainerManager`.

---

## Core Components

### 1. `Coordinator` (`coordinator.go`)
`Coordinator` is the unified runtime surface wired into `cmd/server`:
* **Plugin Registration (`RegisterPlugin` / `RegisterExternalPlugin`):** Implements `thinkstate.PluginRegistrar` for `ControlServer`. Probes registering plugins via `GetCapabilities`, registers advertised ThinkState YAML templates in `config.Registry`, wires optional `ContainerBuildHint` Dockerfiles into `ImageManager`, and logs an immediate container + local toolchain readiness summary.
* **Unified Scaffold Inspection (`ContainerInspector`):** Produces a single `thinkspace.ContainerInspector` shared by both `session.Manager` (WebSocket chat scaffold prompts) and `api.ScaffoldAPI` (REST `/api/spaces/{space_id}/scaffold/{think_state}`), preventing drift between UI surfaces.
* **Remote Toolchain Probing (`ProbeRemoteRequirements`):** Validates `toolchain.requirements` inside warm containers via `ThinkStatePluginService.CheckRequirements`, falling back to `WorkbenchFSService.ExecuteCommand` when a plugin endpoint is not separate from the workbench container.

### 2. `ContainerManager` (`container_manager.go`)
Manages long-lived, non-privileged Docker containers attached to loopback (`127.0.0.1`) ephemeral host ports:
* **`thinkspace-workbench-server` (`50051/tcp`):** Hosts Git sandboxes, file operations, and command execution over the shared `thinkspace-workspace` Docker volume mounted at `/workspace`.
* **`thinkspace-plugin-<name>` (`50052/tcp`):** Runs language-specific ThinkState daemons (e.g., `golang`, `typescript`) mounting `thinkspace-workspace` alongside per-ThinkState cache volumes (such as `/go/pkg/mod` or plugin-advertised `cache_mounts`).
* **Read-Only Inspection (`InspectThinkStateContainers`):** Performs a bounded 2-second daemon ping and container state check without pulling images or starting containers, classification-mapping state into `unavailable`, `needs_provision`, `ready`, or `misaligned`.
* **Adoption & Lifecycle:** Adopts already-running matching containers across server restarts, streams container `stdout`/`stderr` to `slog`, and honors `-stop-containers` on shutdown.

### 3. Dynamic Workbench Routing (`runtime/workbench`)
`workbench.Router` implements `workbench.WorkspaceFS`, `Versioner`, `Inspector`, `MultiHeadInspector`, and `ScopedCommandRunner`:
* **Local Mode (`SourceRoot.Runtime == "local"`):** Delegates directly to host `workbench.Workbench` and `gitfs` engines with zero Docker dependency.
* **Container Promotion (`SourceRoot.Runtime == "container"`):** Resolves or provisions `thinkspace-workbench-server`, initializes the target branch on the container volume, and automatically hydrates visible non-ignored files from the local root into the container workspace if the remote tree is empty.
* **Multi-Root Isolation:** `ContainerSpaceID(spaceID, rootID)` maps the default `"main"` root to `<spaceID>` and secondary `SourceRoot`s to `<spaceID>--<rootID>`, allowing local and containerized roots to coexist within the same ThinkSpace.

### 4. External ThinkState Plugins & Loopback Discovery (`runtime/thinkstate`)
* **Loopback Lease (`lease.go` & `control_server.go`):** `StartControlServer` binds `127.0.0.1:0` and atomically writes `server.json` (under `$XDG_CONFIG_HOME/thinkspace/server.json`, `~/Library/Application Support/thinkspace/server.json`, or `%AppData%\thinkspace\server.json`) with a 256-bit Bearer token. External host plugins (such as `llm-plugins-typescript`) read the lease and `POST /plugins/register` to advertise their gRPC endpoint, default YAML config, and optional `container_build` context.
* **Dual-Endpoint Client (`thinkstate.Client`):** Uses the lightweight host plugin endpoint for stateless operations (`Mapbook`, `EnrichBundle`, `ProjectCandidate`, local `ApplyPatch`) and transparently switches to `ContainerDialer` whenever the target workspace or `CandidateSandbox` resides on the shared `/workspace` container volume (avoiding redundant file snapshot transfers and running `Verify` directly inside the container sandbox).