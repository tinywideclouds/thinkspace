package workbench

import "context"

const DefaultBaseBranch = "main"

// RepoMount describes an external Git repository mounted under <spaceID>/workbench/<Name>/.
type RepoMount struct {
	Name          string `json:"name"`
	RepoURL       string `json:"repo_url"`
	DefaultBranch string `json:"default_branch,omitempty"`
	ThinkState    string `json:"think_state,omitempty"`
}

// ProposalRecord summarizes an in-flight candidate branch or archived proposal tag in the workbench.
type ProposalRecord struct {
	CandidateID string `json:"candidate_id"`
	Status      string `json:"status"` // "in_flight", "accepted", "rejected"
	Message     string `json:"message,omitempty"`
	CommitSHA   string `json:"commit_sha,omitempty"`
}

// Status describes the active VCS branch, candidate preview state, and available refs in workbench/.
type Status struct {
	BaseBranch         string            `json:"base_branch"`
	CurrentRef         string            `json:"current_ref"`
	IsPreview          bool              `json:"is_preview"`
	PreviewCandidateID string            `json:"preview_candidate_id,omitempty"`
	Branches           []string          `json:"branches"`
	ActiveCandidates   []string          `json:"active_candidates"`
	Proposals          []ProposalRecord  `json:"proposals"`
	Heads              map[string]string `json:"heads,omitempty"`
}

// Versioner manages the artifact repository inside workbench/.
type Versioner interface {
	InitWorkbench(ctx context.Context, baseBranch string) error
	Snapshot(ctx context.Context, baseBranch string, message string) (string, error)
	SpawnCandidateSandbox(ctx context.Context, baseBranch string, candidateID string) (CandidateSandbox, error)
	PreviewCandidate(ctx context.Context, baseBranch string, candidateID string) error
	ReadCandidateDiff(ctx context.Context, baseBranch string, candidateID string) (string, error)
	Accept(ctx context.Context, baseBranch string, candidateID string, reason string) error
	Reject(ctx context.Context, baseBranch string, candidateID string, reason string) error
}

// Inspector provides read-only branch/candidate status, tree listings, and ref-scoped file reads.
type Inspector interface {
	InspectWorkbench(ctx context.Context, baseBranch string) (Status, error)
	ReadFileAtRef(ctx context.Context, baseBranch string, ref string, filePath string) ([]byte, error)
	ListTreeAtRef(ctx context.Context, baseBranch string, ref string) ([]TreeEntry, error)
}

type HeadInspector interface {
	Head(ctx context.Context) (string, error)
}

type MultiHeadInspector interface {
	Heads(ctx context.Context) (map[string]string, error)
}

type RepoMounter interface {
	MountRepo(ctx context.Context, mount RepoMount) error
}

type RepoCloner func(ctx context.Context, repoURL string, branch string, destDir string) error

type FileReader interface {
	ReadFile(ctx context.Context, path string) ([]byte, error)
}

// TreeLister provides read-only file reading and directory tree enumeration across a local or remote workbench.
type TreeLister interface {
	FileReader
	ListTree(ctx context.Context) ([]TreeEntry, error)
}

type FileWorkspace interface {
	FileReader
	ResolvePath(path string) string
	WriteFile(ctx context.Context, path string, data []byte) error
	RemoveFile(ctx context.Context, path string) error
}

// WorkspaceFS abstracts live workbench filesystem and directory operations across local host folders
// and remote containerized volumes.
type WorkspaceFS interface {
	FileWorkspace
	ListTree(ctx context.Context) ([]TreeEntry, error)
	MkdirAll(ctx context.Context, path string) error
}

type CommandRunner interface {
	ExecuteCommand(ctx context.Context, command string, args ...string) (string, error)
}

// ScopedCommandRunner executes a command rooted at a relative subdirectory inside a workbench or sandbox
// without exposing host OS paths to callers such as CIVerifier.
type ScopedCommandRunner interface {
	CommandRunner
	ExecuteCommandInDir(ctx context.Context, relDir string, command string, args ...string) (string, error)
}

type CandidateSandbox interface {
	FileWorkspace
	CommandRunner
	ApplyDraft(ctx context.Context, message string) error
	DeliverForReview(ctx context.Context) error
	TearDown(ctx context.Context) error
}
