package gitfs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

const chatsGitIgnoreContent = "*/previews/\n*/debug_llm/\n"

func formatLedgerCommitMessage(message string, workbenchHeadSHA string) string {
	msg := strings.TrimSpace(message)
	if msg == "" {
		msg = "chore(ledger): archive cognitive state"
	}
	raw := strings.TrimSpace(workbenchHeadSHA)
	if raw == "" || strings.Contains(msg, "Workbench-Head:") {
		return msg
	}
	lines := strings.Split(raw, "\n")
	var trailers []string
	for _, line := range lines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			trailers = append(trailers, "Workbench-Head: "+trimmed)
		}
	}
	if len(trailers) > 0 {
		msg += "\n\n" + strings.Join(trailers, "\n")
	}
	return msg
}

func ensureChatsGitIgnore(chatsRoot string) error {
	if err := os.MkdirAll(chatsRoot, 0755); err != nil {
		return fmt.Errorf("creating chats root %s: %w", chatsRoot, err)
	}
	ignorePath := filepath.Join(chatsRoot, ".gitignore")
	if _, err := os.Stat(ignorePath); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("checking %s: %w", ignorePath, err)
	}
	if err := os.WriteFile(ignorePath, []byte(chatsGitIgnoreContent), 0644); err != nil {
		return fmt.Errorf("writing %s: %w", ignorePath, err)
	}
	return nil
}

// GoGitLedgerArchiver implements workspace.LedgerArchiver using go-git on <spaceID>/chats/.
type GoGitLedgerArchiver struct {
	mu        sync.Mutex
	chatsRoot string
}

func NewGoGitLedgerArchiver(chatsRoot string) *GoGitLedgerArchiver {
	return &GoGitLedgerArchiver{chatsRoot: chatsRoot}
}

func (a *GoGitLedgerArchiver) initLocked(ctx context.Context) (*git.Repository, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := ensureChatsGitIgnore(a.chatsRoot); err != nil {
		return nil, err
	}

	repository, err := git.PlainInit(a.chatsRoot, false)
	if err == nil {
		headReference := plumbing.NewSymbolicReference(plumbing.HEAD, plumbing.NewBranchReferenceName(thinkgraph.MainSubGraphName))
		if refErr := repository.Storer.SetReference(headReference); refErr != nil {
			return nil, fmt.Errorf("setting chats main branch reference: %w", refErr)
		}

		worktree, wtErr := repository.Worktree()
		if wtErr != nil {
			return nil, fmt.Errorf("getting chats worktree: %w", wtErr)
		}
		if addErr := worktree.AddWithOptions(&git.AddOptions{All: true}); addErr != nil {
			return nil, fmt.Errorf("staging initial chats files: %w", addErr)
		}

		_, commitErr := worktree.Commit("chore(chats): initialize cognitive ledger", &git.CommitOptions{
			Author: &object.Signature{
				Name:  "ThinkSpace Ledger",
				Email: "ledger@local.workspace",
				When:  time.Now().UTC(),
			},
			AllowEmptyCommits: true,
		})
		if commitErr != nil {
			return nil, fmt.Errorf("creating initial chats commit: %w", commitErr)
		}
		return repository, nil
	}

	if !errors.Is(err, git.ErrRepositoryAlreadyExists) {
		return nil, fmt.Errorf("initializing chats git repository: %w", err)
	}

	repository, openErr := git.PlainOpen(a.chatsRoot)
	if openErr != nil {
		return nil, fmt.Errorf("opening chats git repository: %w", openErr)
	}
	return repository, nil
}

func (a *GoGitLedgerArchiver) Init(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err := a.initLocked(ctx)
	return err
}

func (a *GoGitLedgerArchiver) Commit(ctx context.Context, message string, workbenchHeadSHA string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	repository, err := a.initLocked(ctx)
	if err != nil {
		return "", err
	}

	worktree, err := repository.Worktree()
	if err != nil {
		return "", fmt.Errorf("getting chats worktree: %w", err)
	}

	if err := worktree.AddWithOptions(&git.AddOptions{All: true}); err != nil {
		return "", fmt.Errorf("staging chat ledger files: %w", err)
	}

	status, err := worktree.Status()
	if err != nil {
		return "", fmt.Errorf("checking chats worktree status: %w", err)
	}
	if status.IsClean() {
		head, headErr := repository.Head()
		if headErr != nil {
			return "", fmt.Errorf("resolving chats HEAD: %w", headErr)
		}
		return head.Hash().String(), nil
	}

	commitMsg := formatLedgerCommitMessage(message, workbenchHeadSHA)
	hash, err := worktree.Commit(commitMsg, &git.CommitOptions{
		Author: &object.Signature{
			Name:  "ThinkSpace Ledger",
			Email: "ledger@local.workspace",
			When:  time.Now().UTC(),
		},
	})
	if err != nil {
		return "", fmt.Errorf("committing chat ledger snapshot: %w", err)
	}

	return hash.String(), nil
}

// GoExecLedgerArchiver implements workspace.LedgerArchiver using the native Git CLI on <spaceID>/chats/.
type GoExecLedgerArchiver struct {
	mu        sync.Mutex
	chatsRoot string
}

func NewGoExecLedgerArchiver(chatsRoot string) *GoExecLedgerArchiver {
	return &GoExecLedgerArchiver{chatsRoot: chatsRoot}
}

func (a *GoExecLedgerArchiver) initLocked(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ensureChatsGitIgnore(a.chatsRoot); err != nil {
		return err
	}

	if _, err := runGit(ctx, a.chatsRoot, "rev-parse", "--git-dir"); err != nil {
		if _, initErr := runGit(ctx, a.chatsRoot, "init", "-b", thinkgraph.MainSubGraphName); initErr != nil {
			if _, fallbackErr := runGit(ctx, a.chatsRoot, "init"); fallbackErr != nil {
				return fallbackErr
			}
			if _, branchErr := runGit(ctx, a.chatsRoot, "branch", "-M", thinkgraph.MainSubGraphName); branchErr != nil {
				return branchErr
			}
		}
		if _, addErr := runGit(ctx, a.chatsRoot, "add", "--all"); addErr != nil {
			return addErr
		}
		if _, commitErr := runGit(ctx, a.chatsRoot, "commit", "--allow-empty", "-m", "chore(chats): initialize cognitive ledger"); commitErr != nil {
			return commitErr
		}
	}
	return nil
}

func (a *GoExecLedgerArchiver) Init(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.initLocked(ctx)
}

func (a *GoExecLedgerArchiver) Commit(ctx context.Context, message string, workbenchHeadSHA string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if err := a.initLocked(ctx); err != nil {
		return "", err
	}

	if _, err := runGit(ctx, a.chatsRoot, "add", "--all"); err != nil {
		return "", err
	}

	status, err := runGit(ctx, a.chatsRoot, "status", "--porcelain")
	if err != nil {
		return "", err
	}
	if status == "" {
		return runGit(ctx, a.chatsRoot, "rev-parse", "HEAD")
	}

	commitMsg := formatLedgerCommitMessage(message, workbenchHeadSHA)
	if _, err := runGit(ctx, a.chatsRoot, "commit", "-m", commitMsg); err != nil {
		return "", err
	}
	return runGit(ctx, a.chatsRoot, "rev-parse", "HEAD")
}
