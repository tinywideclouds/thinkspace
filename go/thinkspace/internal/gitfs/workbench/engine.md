# GitFS Workbench Engines

The `internal/gitfs/workbench` package provides Git-backed implementations of `workbench.Versioner` and `workbench.Inspector` for ThinkSpace.

## Supported Engines

### 1. GoExec Engine (`GoExecEngine`)
Shells out to the native OS-level Git CLI via `os/exec` and uses `git worktree` for candidate sandbox provisioning and native branch switching[cite: 5].

### 2. GoGit Engine (`GoGitEngine`)
Uses pure Go `github.com/go-git/go-git/v5` (`git.PlainCloneContext` for candidate sandboxes) with zero external Git binary dependency[cite: 5].

### 3. Composite Versioner (`CompositeVersioner`)
Coordinates `workbench.Versioner` operations across one or more external Git repositories mounted under `<spaceID>/workbench/<repoName>/`, selectively branching only repositories modified by a candidate while falling back to a single root repository when no mounts are configured[cite: 5].

### 4. GoGit Inspector (`GoGitInspector`)
Implements `workbench.Inspector` to inspect branch/candidate status, archived proposal tags, directory trees, and ref-scoped file snapshots across both single-repo and multi-repo workbenches without mutating disk[cite: 5].

## Sandbox Execution Modes

* **Shared Codebase Mode (`sharedCodebase: true`):** Sandboxes root at the workbench directory so agents edit shared project files directly (`src/...`)[cite: 5].
* **Jailed Mode (`sharedCodebase: false`):** Sandboxes isolate file operations inside `<baseBranch>/`[cite: 5].

Sandboxes delegate file operations to `workbench.Workbench` to enforce root path containment and block `.git` metadata access while synchronizing repository-level Git mutations across concurrent sub-agents[cite: 5].