package thinkspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// WorkbenchReader implements workbench.FileReader over a WorkspaceFS, supporting both shared
// project paths (e.g. "src/main.go") and chat-jailed paths ("chats/<chatID>/...").
type WorkbenchReader struct {
	fs     workbench.WorkspaceFS
	chatID string
}

func NewWorkbenchReader(fs workbench.WorkspaceFS, chatID string) *WorkbenchReader {
	return &WorkbenchReader{
		fs:     fs,
		chatID: chatID,
	}
}

func isMissingFileError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "not exist") || strings.Contains(lower, "not found")
}

func (r *WorkbenchReader) ReadFile(ctx context.Context, targetPath string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r == nil || r.fs == nil {
		return nil, fmt.Errorf("WorkbenchReader is unconfigured (nil workspace filesystem)")
	}

	cleanSlash, err := workbench.SanitizeRelativePath(targetPath)
	if err != nil {
		return nil, err
	}

	if r.chatID != "" {
		chatPrefix := fmt.Sprintf("chats/%s/", r.chatID)
		if strings.HasPrefix(cleanSlash, chatPrefix) {
			return r.fs.ReadFile(ctx, cleanSlash)
		}
	}

	data, err := r.fs.ReadFile(ctx, cleanSlash)
	if isMissingFileError(err) && r.chatID != "" {
		jailedPath := path.Join("chats", r.chatID, cleanSlash)
		if jailedData, jailedErr := r.fs.ReadFile(ctx, jailedPath); jailedErr == nil {
			return jailedData, nil
		}
	}
	return data, err
}
