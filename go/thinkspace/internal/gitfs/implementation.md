### Architectural Note: Workbench VCS Isolation and Engine Implementations

**Physical Isolation of `workbench/` and `chats/`**
ThinkSpace strictly separates conversational state (`<space>/chats/<chat-id>/ledger/`) from the version-controlled project artifact directory (`<space>/workbench/`). Because the conversation ledger and BadgerDB graph index live outside `workbench/`, `ChatVersioner` engines operate purely on project artifacts without needing to stash or float uncommitted ledger files across branch transitions.

**Sandbox Path Normalization**
To support both "Shared Codebase" (`sharedCodebase: true`, rooted at the sandbox root) and "Jailed" (`sharedCodebase: false`, rooted at `chats/<chat-id>/`) workflows without polluting the domain's `workspace.CandidateSandbox` interface, both engines normalize sandbox-relative paths and enforce root containment (`resolveSafePath`).

**The Native Exec Implementation (`GoExecEngine`)**
`GoExecEngine` shells out to the native OS-level Git CLI (`git switch`, `git worktree`, `git merge --ff-only`), using Git worktrees for low-overhead candidate sandbox provisioning.

**The `go-git` Implementation (`GoGitEngine`)**
`GoGitEngine` uses pure Go `github.com/go-git/go-git/v5` (`git.PlainCloneContext` for isolated candidate sandboxes and forced worktree checkouts on `PreviewCandidate`, `Accept`, and `Reject`) with zero external Git binary dependency.