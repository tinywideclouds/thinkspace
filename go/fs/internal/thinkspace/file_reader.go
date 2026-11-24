package thinkspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type WorkbenchReader struct {
	projectDir string
	chatID     string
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
			return workbench.New(filepath.Join(r.projectDir, "chats", r.chatID)).ReadFile(ctx, jailedRel)
		}
	}

	data, err := workbench.New(r.projectDir).ReadFile(ctx, slashPath)
	if errors.Is(err, os.ErrNotExist) && r.chatID != "" {
		if jailedData, jailedErr := workbench.New(filepath.Join(r.projectDir, "chats", r.chatID)).ReadFile(ctx, slashPath); jailedErr == nil {
			return jailedData, nil
		}
	}
	return data, err
}
