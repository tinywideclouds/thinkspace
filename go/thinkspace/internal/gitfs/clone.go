package gitfs

import (
	"context"
	"errors"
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
	if trimmedURL == "" || strings.HasPrefix(trimmedURL, "-") {
		return fmt.Errorf("invalid repository URL %q", repoURL)
	}
	trimmedBranch := strings.TrimSpace(branch)
	if trimmedBranch != "" {
		if err := ValidateRefSegment(trimmedBranch); err != nil {
			return fmt.Errorf("invalid clone branch %q: %w", branch, err)
		}
	}

	opts := &git.CloneOptions{
		URL: trimmedURL,
	}
	if trimmedBranch != "" {
		opts.ReferenceName = plumbing.NewBranchReferenceName(trimmedBranch)
		opts.SingleBranch = false
	}

	if _, err := git.PlainCloneContext(ctx, destDir, false, opts); err != nil {
		rmErr := os.RemoveAll(destDir)
		return errors.Join(fmt.Errorf("cloning %s into %s: %w", trimmedURL, destDir, err), rmErr)
	}

	return nil
}
