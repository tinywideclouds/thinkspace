package gitfs

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

// CloneRepository clones an external or local Git repository into destDir.
// If branch is specified, it checks out that branch ref on clone.
func CloneRepository(ctx context.Context, repoURL string, branch string, destDir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	trimmedURL := strings.TrimSpace(repoURL)
	if trimmedURL == "" {
		return fmt.Errorf("repository URL cannot be empty")
	}

	opts := &git.CloneOptions{
		URL: trimmedURL,
	}
	if trimmedBranch := strings.TrimSpace(branch); trimmedBranch != "" {
		opts.ReferenceName = plumbing.NewBranchReferenceName(trimmedBranch)
		opts.SingleBranch = false
	}

	if _, err := git.PlainCloneContext(ctx, destDir, false, opts); err != nil {
		_ = os.RemoveAll(destDir)
		return fmt.Errorf("cloning %s into %s: %w", trimmedURL, destDir, err)
	}

	return nil
}
