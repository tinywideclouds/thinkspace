package golang_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

type mockPatcherWorkspace struct {
	rootDir string
	files   map[string][]byte
}

func newMockPatcherWorkspace(rootDir string) *mockPatcherWorkspace {
	return &mockPatcherWorkspace{
		rootDir: rootDir,
		files:   make(map[string][]byte),
	}
}

func (m *mockPatcherWorkspace) ResolvePath(path string) string {
	if m.rootDir == "" {
		return path
	}
	if path == "." {
		return m.rootDir
	}
	return filepath.Join(m.rootDir, filepath.FromSlash(path))
}

func (m *mockPatcherWorkspace) WriteFile(_ context.Context, path string, data []byte) error {
	m.files[path] = data
	if m.rootDir != "" {
		full := m.ResolvePath(path)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			return err
		}
		return os.WriteFile(full, data, 0644)
	}
	return nil
}

func (m *mockPatcherWorkspace) RemoveFile(_ context.Context, path string) error {
	delete(m.files, path)
	if m.rootDir != "" {
		if err := os.Remove(m.ResolvePath(path)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (m *mockPatcherWorkspace) ReadFile(_ context.Context, path string) ([]byte, error) {
	if data, ok := m.files[path]; ok {
		return data, nil
	}
	if m.rootDir != "" {
		return os.ReadFile(m.ResolvePath(path))
	}
	return nil, os.ErrNotExist
}

type recordingCommandRunner struct {
	calls  [][]string
	onExec func(cmd string, args []string) (string, error)
}

func (r *recordingCommandRunner) ExecuteCommand(_ context.Context, cmd string, args ...string) (string, error) {
	entry := append([]string{cmd}, args...)
	r.calls = append(r.calls, entry)
	if r.onExec != nil {
		return r.onExec(cmd, args)
	}
	return "ok", nil
}
