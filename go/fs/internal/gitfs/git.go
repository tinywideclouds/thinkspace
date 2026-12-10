package gitfs

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing/object"
)

const DefaultBaseBranch = "main"

// NormalizeBaseBranch returns baseBranch trimmed, defaulting to "main" when empty.
func NormalizeBaseBranch(baseBranch string) string {
	trimmed := strings.TrimSpace(baseBranch)
	if trimmed == "" {
		return DefaultBaseBranch
	}
	return trimmed
}

// ValidateRefSegment ensures a branch, tag, or candidate identifier is safe for Git ref paths
// per git-check-ref-format rules and cannot inject CLI flags.
func ValidateRefSegment(name string) error {
	if name == "" ||
		name == "@" ||
		strings.ContainsAny(name, " \t\r\n~^:?*[\\") ||
		strings.Contains(name, "..") ||
		strings.Contains(name, "//") ||
		strings.Contains(name, "@{") ||
		strings.HasPrefix(name, "-") ||
		strings.HasPrefix(name, "/") ||
		strings.HasSuffix(name, "/") ||
		strings.HasSuffix(name, ".") ||
		strings.HasSuffix(name, ".lock") {
		return fmt.Errorf("invalid git ref segment %q", name)
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == "" || strings.HasPrefix(seg, ".") || strings.HasSuffix(seg, ".lock") {
			return fmt.Errorf("invalid git ref segment %q", name)
		}
	}
	return nil
}

// RunGit executes a Git CLI command in dir with deterministic author/committer identity defaults.
func RunGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir

	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=ThinkSpace Engine",
		"GIT_AUTHOR_EMAIL=engine@local.thinkspace",
		"GIT_COMMITTER_NAME=ThinkSpace Engine",
		"GIT_COMMITTER_EMAIL=engine@local.thinkspace",
	)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s failed: %w - %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}

	return strings.TrimSpace(stdout.String()), nil
}

// DefaultSignature constructs a UTC Git object signature for programmatic commits and tags.
func DefaultSignature(name, email string) *object.Signature {
	return &object.Signature{
		Name:  name,
		Email: email,
		When:  time.Now().UTC(),
	}
}
