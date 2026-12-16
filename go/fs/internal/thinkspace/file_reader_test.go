package thinkspace_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type stubVirtualProvider struct{}

func (stubVirtualProvider) Scheme() string { return "wiki" }

func (stubVirtualProvider) MatchSource(_ string, rawTarget string) (string, bool) {
	if strings.HasPrefix(rawTarget, "wiki://") {
		return rawTarget, true
	}
	return "", false
}

func (stubVirtualProvider) Read(_ context.Context, virtualURI string, _ workbench.VirtualReadOptions) (workbench.VirtualItem, error) {
	return workbench.VirtualItem{
		URI:     virtualURI,
		Content: "# Hurrian Songs\nSource text.",
		Status:  workbench.VirtualStatusOK,
	}, nil
}

func TestWorkbenchReader_SharedJailedVirtualAndSecurityContainment(t *testing.T) {
	svc, _, workspaceRoot := setupServiceTest(t)
	ctx := context.Background()

	vReg := workbench.NewVirtualRegistry()
	vReg.Add(stubVirtualProvider{})
	svc.SetVirtualRegistry(vReg)

	chat := &thinkgraph.ChatAddress{
		ChatID:    "reader-chat",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	sharedFile := filepath.Join(workspaceRoot, chat.ProjectID, "workbench", "src", "main.go")
	if err := os.MkdirAll(filepath.Dir(sharedFile), 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(sharedFile, []byte("package main\n"), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	jailedFile := filepath.Join(workspaceRoot, chat.ProjectID, "workbench", "chats", chat.ChatID, "docs", "spec.md")
	if err := os.MkdirAll(filepath.Dir(jailedFile), 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(jailedFile, []byte("# Spec\n"), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	gitHead := filepath.Join(workspaceRoot, chat.ProjectID, "workbench", ".git", "HEAD")
	if err := os.MkdirAll(filepath.Dir(gitHead), 0755); err != nil {
		t.Fatalf("MkdirAll(.git) failed: %v", err)
	}
	if err := os.WriteFile(gitHead, []byte("ref: refs/heads/main\n"), 0644); err != nil {
		t.Fatalf("WriteFile(.git/HEAD) failed: %v", err)
	}

	reader := svc.WorkbenchReader(chat)

	mainBytes, err := reader.ReadFile(ctx, "src/main.go")
	if err != nil || string(mainBytes) != "package main\n" {
		t.Fatalf("expected shared workbench file content, got %q (err=%v)", string(mainBytes), err)
	}

	specBytes, err := reader.ReadFile(ctx, "docs/spec.md")
	if err != nil || string(specBytes) != "# Spec\n" {
		t.Fatalf("expected jailed chat workbench file content, got %q (err=%v)", string(specBytes), err)
	}

	explicitJailedBytes, err := reader.ReadFile(ctx, fmt.Sprintf("chats/%s/docs/spec.md", chat.ChatID))
	if err != nil || string(explicitJailedBytes) != "# Spec\n" {
		t.Fatalf("expected explicit chats/<chatID>/ jailed file content, got %q (err=%v)", string(explicitJailedBytes), err)
	}

	virtualBytes, err := reader.ReadFile(ctx, "wiki://en/Hurrian_songs")
	if err != nil || !strings.Contains(string(virtualBytes), "Hurrian Songs") {
		t.Fatalf("expected virtual wiki:// item content, got %q (err=%v)", string(virtualBytes), err)
	}

	if _, err := reader.ReadFile(ctx, "../meta.json"); err == nil {
		t.Errorf("expected path traversal to be rejected")
	}
	if _, err := reader.ReadFile(ctx, ".git/HEAD"); err == nil {
		t.Errorf("expected .git metadata access to be rejected")
	}

	unconfigured := thinkspace.NewWorkbenchReader(nil, "chat-1")
	if _, err := unconfigured.ReadFile(ctx, "src/main.go"); err == nil {
		t.Errorf("expected error on unconfigured WorkbenchReader with nil WorkspaceFS")
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := reader.ReadFile(canceledCtx, "src/main.go"); err == nil {
		t.Errorf("expected canceled context error")
	}
}
