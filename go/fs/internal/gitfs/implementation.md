### Architectural Note: The "Floating Ledger" and Engine Implementations

**The Domain Requirement**
Our chat orchestration relies on a "floating ledger" pattern. Uncommitted or untracked state—specifically the `chats/<chat-id>/` ledger files—must survive branch transitions. When the engine switches between the thread branch (`chat/<id>`) and a candidate branch (`candidate/<id>`) during `PreviewCandidate`, `Accept`, or `Reject`, working tree files untouched by the candidate branch must carry over seamlessly while candidate changes materialize cleanly onto disk.

**Sandbox Path Normalization**
To support both "Shared Codebase" and "Jailed" workflows without polluting the domain's `workspace.CandidateSandbox` interface, the concrete sandboxes normalize paths relative to either the sandbox root (`sharedCodebase: true`) or `chats/<chat-id>/` (`sharedCodebase: false`).

**The Native Exec Implementation (`GoExecEngine`)**
`GoExecEngine` delegates to the native OS Git CLI (`git switch`, `git worktree`, `git merge --ff-only`). Native Git implements two-tree merge checkout (`read-tree -m -u`), preserving unstaged and untracked files whose tree entries are identical between `HEAD` and the target branch.

**The `go-git` Implementation (`GoGitEngine`)**
`go-git`'s `Worktree.Checkout` does not implement two-tree merge checkout: `Force: false` rejects checkouts whenever any tracked file has unstaged modifications, `Force: true` overwrites modified tracked files back to target `HEAD`, and `Keep: true` skips materializing new files added by the candidate branch. `GoGitEngine.checkoutBranchPreservingUnchanged` bridges this gap by comparing the `HEAD` tree against the target branch tree and only preserving dirty/untracked files whose blob hash is unchanged between the two commits.