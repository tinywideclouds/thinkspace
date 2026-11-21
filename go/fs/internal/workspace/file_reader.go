package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type WorkbenchReader struct {
	projectDir string
	chatID     string
}

func resolveContainedPath(root, targetPath string) (string, error) {
	fullPath := filepath.Join(root, filepath.FromSlash(targetPath))
	rel, err := filepath.Rel(root, fullPath)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes workspace boundary")
	}
	return fullPath, nil
}

func (r *WorkbenchReader) ReadFile(ctx context.Context, targetPath string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.projectDir == "" {
		return nil, fmt.Errorf("WorkbenchReader is unconfigured (empty project directory)")
	}

	cleaned := filepath.Clean(targetPath)
	if targetPath == "" || filepath.IsAbs(cleaned) || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("invalid target file path %q", targetPath)
	}

	slashPath := filepath.ToSlash(cleaned)
	if r.chatID != "" {
		chatPrefix := fmt.Sprintf("chats/%s/", r.chatID)
		if strings.HasPrefix(slashPath, chatPrefix) {
			jailedRel := strings.TrimPrefix(slashPath, chatPrefix)
			jailedRoot := filepath.Join(r.projectDir, "chats", r.chatID)
			fullPath, err := resolveContainedPath(jailedRoot, jailedRel)
			if err != nil {
				return nil, fmt.Errorf("path %q escapes chat workspace", targetPath)
			}
			return os.ReadFile(fullPath)
		}
	}

	fullPath, err := resolveContainedPath(r.projectDir, slashPath)
	if err != nil {
		return nil, fmt.Errorf("path %q escapes project workspace", targetPath)
	}

	data, err := os.ReadFile(fullPath)
	if errors.Is(err, os.ErrNotExist) && r.chatID != "" {
		jailedRoot := filepath.Join(r.projectDir, "chats", r.chatID)
		if jailedPath, err := resolveContainedPath(jailedRoot, slashPath); err == nil {
			if jailedData, err := os.ReadFile(jailedPath); err == nil {
				return jailedData, nil
			}
		}
	}
	return data, err
}
