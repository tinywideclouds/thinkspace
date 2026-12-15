package generic_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type genericMockWorkspace struct {
	rootDir      string
	files        map[string][]byte
	executedCmds []string
	recordedArgv [][]string
	failCmds     map[string]error
}

func newGenericMockWorkspace() *genericMockWorkspace {
	return &genericMockWorkspace{
		files:    make(map[string][]byte),
		failCmds: make(map[string]error),
	}
}

func (m *genericMockWorkspace) ResolvePath(path string) string {
	if m.rootDir == "" {
		return path
	}
	if path == "." {
		return m.rootDir
	}
	return filepath.Join(m.rootDir, filepath.FromSlash(path))
}

func (m *genericMockWorkspace) MkdirAll(_ context.Context, relDir string) error {
	if m.rootDir == "" {
		return nil
	}
	return os.MkdirAll(m.ResolvePath(relDir), 0755)
}

func (m *genericMockWorkspace) WriteFile(_ context.Context, path string, data []byte) error {
	m.files[path] = data
	return nil
}

func (m *genericMockWorkspace) RemoveFile(_ context.Context, path string) error {
	delete(m.files, path)
	return nil
}

func (m *genericMockWorkspace) ReadFile(_ context.Context, path string) ([]byte, error) {
	data, ok := m.files[path]
	if !ok {
		return nil, errors.New("not found")
	}
	return data, nil
}

func (m *genericMockWorkspace) ListTree(ctx context.Context) ([]workbench.TreeEntry, error) {
	if m.rootDir != "" {
		return workbench.New(m.rootDir).ListTree(ctx)
	}
	return nil, nil
}

func (m *genericMockWorkspace) ExecuteCommand(ctx context.Context, command string, args ...string) (string, error) {
	if ctx != nil && ctx.Err() != nil {
		return "", ctx.Err()
	}
	m.recordedArgv = append(m.recordedArgv, append([]string{command}, args...))
	full := strings.TrimSpace(command + " " + strings.Join(args, " "))
	m.executedCmds = append(m.executedCmds, full)
	if err, ok := m.failCmds[full]; ok {
		return "cmd failed", err
	}
	return "ok", nil
}

func (m *genericMockWorkspace) ExecuteCommandInDir(ctx context.Context, relDir string, command string, args ...string) (string, error) {
	if m.rootDir != "" {
		return workbench.New(m.rootDir).ExecuteCommandInDir(ctx, relDir, command, args...)
	}
	return m.ExecuteCommand(ctx, command, args...)
}
