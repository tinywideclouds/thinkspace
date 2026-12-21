package workbench

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/fileutils"
)

var (
	_ WorkspaceFS         = (*Workbench)(nil)
	_ ScopedCommandRunner = (*Workbench)(nil)
)

// FormatExecOutputs merges stdout and stderr cleanly so failing test runners (like `go test`,
// which writes failure traces to stdout) never lose their diagnostic output.
func FormatExecOutputs(stdout, stderr string) string {
	outTrim := strings.TrimSpace(stdout)
	errTrim := strings.TrimSpace(stderr)
	switch {
	case outTrim != "" && errTrim != "":
		return outTrim + "\n" + errTrim
	case outTrim != "":
		return outTrim
	default:
		return errTrim
	}
}

// Workbench manages contained filesystem operations within a project artifact or sandbox directory.
type Workbench struct {
	rootDir string
}

func New(rootDir string) *Workbench {
	return &Workbench{rootDir: rootDir}
}

func (w *Workbench) Root() string {
	if w == nil {
		return ""
	}
	return w.rootDir
}

func (w *Workbench) resolveSafePath(targetPath string) (string, error) {
	if w == nil || w.rootDir == "" {
		return "", fmt.Errorf("workbench root directory is not configured")
	}
	cleanSlash, err := fileutils.SanitizeRelativePath(targetPath)
	if err != nil {
		return "", err
	}

	fullPath := filepath.Join(w.rootDir, filepath.FromSlash(cleanSlash))
	rel, err := filepath.Rel(w.rootDir, fullPath)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes workbench root", targetPath)
	}

	return fullPath, nil
}

func (w *Workbench) resolveSafeDir(relDir string) (string, error) {
	if w == nil || w.rootDir == "" {
		return "", fmt.Errorf("workbench root directory is not configured")
	}
	trimmed := strings.TrimSpace(relDir)
	if trimmed == "" || trimmed == "." {
		return w.rootDir, nil
	}
	return w.resolveSafePath(trimmed)
}

func (w *Workbench) ResolvePath(targetPath string) string {
	if strings.TrimSpace(targetPath) == "." {
		if w == nil {
			return ""
		}
		return w.rootDir
	}
	fullPath, err := w.resolveSafePath(targetPath)
	if err != nil {
		return ""
	}
	return fullPath
}

func (w *Workbench) ReadFile(ctx context.Context, targetPath string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fullPath, err := w.resolveSafePath(targetPath)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(fullPath)
}

func (w *Workbench) WriteFile(ctx context.Context, targetPath string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.HasSuffix(targetPath, "/") || strings.HasSuffix(targetPath, string(filepath.Separator)) {
		return fmt.Errorf("target path %q appears to be a directory, cannot write file", targetPath)
	}

	fullPath, err := w.resolveSafePath(targetPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
		return err
	}
	return os.WriteFile(fullPath, data, 0644)
}

func (w *Workbench) RemoveFile(ctx context.Context, targetPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.HasSuffix(targetPath, "/") || strings.HasSuffix(targetPath, string(filepath.Separator)) {
		return fmt.Errorf("target path %q appears to be a directory, cannot remove file", targetPath)
	}
	fullPath, err := w.resolveSafePath(targetPath)
	if err != nil {
		return err
	}
	if err := os.Remove(fullPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (w *Workbench) MkdirAll(ctx context.Context, targetDir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fullDir, err := w.resolveSafeDir(targetDir)
	if err != nil {
		return err
	}
	return os.MkdirAll(fullDir, 0755)
}

func (w *Workbench) ExecuteCommand(ctx context.Context, command string, args ...string) (string, error) {
	return w.ExecuteCommandInDir(ctx, ".", command, args...)
}

func (w *Workbench) ExecuteCommandInDir(ctx context.Context, relDir string, command string, args ...string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	workDir, err := w.resolveSafeDir(relDir)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Dir = workDir

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		combined := FormatExecOutputs(stdout.String(), stderr.String())
		if combined != "" {
			return combined, fmt.Errorf("exec %s failed: %w - %s", command, err, combined)
		}
		return "", fmt.Errorf("exec %s failed: %w", command, err)
	}
	return strings.TrimSpace(stdout.String()), nil
}

// ListTree walks the live working directory on disk, skipping .git and temporary staging files.
func (w *Workbench) ListTree(ctx context.Context) ([]TreeEntry, error) {
	if w == nil || w.rootDir == "" {
		return []TreeEntry{}, nil
	}
	if _, err := os.Stat(w.rootDir); errors.Is(err, os.ErrNotExist) {
		return []TreeEntry{}, nil
	}

	var entries []TreeEntry
	err := filepath.WalkDir(w.rootDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if p == w.rootDir {
			return nil
		}

		name := d.Name()
		if d.IsDir() && name == ".git" {
			return filepath.SkipDir
		}
		if strings.HasPrefix(name, ".tmp-") {
			return nil
		}

		rel, err := filepath.Rel(w.rootDir, p)
		if err != nil {
			return err
		}
		slashRel := filepath.ToSlash(rel)
		if d.IsDir() && slashRel == "chats" {
			return filepath.SkipDir
		}

		var size int64
		if !d.IsDir() {
			if info, infoErr := d.Info(); infoErr == nil {
				size = info.Size()
			}
		}

		entries = append(entries, TreeEntry{
			Path:      slashRel,
			Name:      name,
			IsDir:     d.IsDir(),
			SizeBytes: size,
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walking workbench directory: %w", err)
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Path < entries[j].Path
	})
	if entries == nil {
		return []TreeEntry{}, nil
	}
	return entries, nil
}
