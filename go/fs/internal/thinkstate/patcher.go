package thinkstate

import (
	"context"
	"path/filepath"
	"strings"
	"sync"

	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

const (
	PatchFormatASTJSON       = "ast_json"
	PatchFormatSearchReplace = "search_replace"
)

// PatcherFactory constructs a workspace.Patcher from formatting instructions.
type PatcherFactory func(instructions string) workspace.Patcher

// PatcherRegistry stores pluggable LLM edit grammars (e.g. ast_json, search_replace, unified_diff)
// so new patch formats can be swapped in without modifying session orchestration.
type PatcherRegistry struct {
	mu        sync.RWMutex
	factories map[string]PatcherFactory
}

func NewPatcherRegistry() *PatcherRegistry {
	return &PatcherRegistry{
		factories: make(map[string]PatcherFactory),
	}
}

func (r *PatcherRegistry) Register(format string, factory PatcherFactory) {
	key := strings.ToLower(strings.TrimSpace(format))
	if key == "" || factory == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.factories[key] = factory
}

func (r *PatcherRegistry) Build(format string, instructions string) (workspace.Patcher, bool) {
	key := strings.ToLower(strings.TrimSpace(format))
	r.mu.RLock()
	factory, ok := r.factories[key]
	r.mu.RUnlock()
	if !ok {
		return nil, false
	}
	return factory(instructions), true
}

var defaultPatcherRegistry = NewPatcherRegistry()

// DefaultPatcherRegistry returns the process-wide registry of named patch formats.
func DefaultPatcherRegistry() *PatcherRegistry {
	return defaultPatcherRegistry
}

// PostProcessHook transforms file bytes immediately before they are written to a FileWorkspace.
type PostProcessHook func(ctx context.Context, fs workspace.FileWorkspace, cleanPath string, data []byte) []byte

// PostProcessedPatcher wraps any underlying workspace.Patcher with a domain-specific file
// post-processor (such as goimports formatting) regardless of the LLM edit grammar used.
type PostProcessedPatcher struct {
	inner workspace.Patcher
	hook  PostProcessHook
}

func WrapPatcherWithHook(inner workspace.Patcher, hook PostProcessHook) workspace.Patcher {
	if inner == nil || hook == nil {
		return inner
	}
	return &PostProcessedPatcher{inner: inner, hook: hook}
}

func (p *PostProcessedPatcher) SystemInstructions() string {
	return p.inner.SystemInstructions()
}

func (p *PostProcessedPatcher) Apply(ctx context.Context, fs workspace.FileWorkspace, llmOutput string) error {
	wrappedFS := &hookedFileWorkspace{
		FileWorkspace: fs,
		hook:          p.hook,
	}
	return p.inner.Apply(ctx, wrappedFS, llmOutput)
}

type hookedFileWorkspace struct {
	workspace.FileWorkspace
	hook PostProcessHook
}

func (w *hookedFileWorkspace) WriteFile(ctx context.Context, path string, data []byte) error {
	cleanPath := filepath.ToSlash(filepath.Clean(path))
	processed := w.hook(ctx, w.FileWorkspace, cleanPath, data)
	return w.FileWorkspace.WriteFile(ctx, path, processed)
}
