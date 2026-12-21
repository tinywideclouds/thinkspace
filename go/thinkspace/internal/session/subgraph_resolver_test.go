package session_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

func TestSubGraphResolver_AllocatesPersistsAndProtectsCoreBranches(t *testing.T) {
	workspaceRoot := t.TempDir()
	persisted := make(map[string]string)

	resolver, err := session.NewSubGraphResolver(
		nil,
		"space-1",
		"chat-1",
		workspaceRoot,
		nil,
		func(branch, graphID string) error {
			persisted[branch] = graphID
			return nil
		},
	)
	if err != nil {
		t.Fatalf("NewSubGraphResolver failed: %v", err)
	}

	mainAddr, err := resolver.ResolveBranch("")
	if err != nil {
		t.Fatalf("ResolveBranch('') failed: %v", err)
	}
	if mainAddr.SubGraph.Name != thinkgraph.MainSubGraphName || mainAddr.GraphID.Prefix != thinkgraph.PrefixChat {
		t.Errorf("unexpected main address: %+v", mainAddr)
	}
	if persisted[thinkgraph.MainSubGraphName] != mainAddr.GraphID.String() {
		t.Errorf("expected persisted main GraphID %s, got %q", mainAddr.GraphID, persisted[thinkgraph.MainSubGraphName])
	}

	asideName := thinkgraph.AsideSubGraphName(uuid.NewV7())
	asideAddr, err := resolver.ResolveBranch(asideName)
	if err != nil {
		t.Fatalf("ResolveBranch(%q) failed: %v", asideName, err)
	}
	if asideAddr.SubGraph.Name != asideName || asideAddr.GraphID.Prefix != thinkgraph.PrefixAside {
		t.Errorf("expected PrefixAside for aside branch, got %+v", asideAddr)
	}
	if persisted[asideName] != asideAddr.GraphID.String() {
		t.Errorf("expected persisted aside GraphID %s, got %q", asideAddr.GraphID, persisted[asideName])
	}

	sysAddr, err := resolver.SystemAddress()
	if err != nil {
		t.Fatalf("SystemAddress failed: %v", err)
	}
	if sysAddr.SubGraph.Name != thinkgraph.SystemSubGraphName || sysAddr.GraphID.Prefix != thinkgraph.PrefixSystem {
		t.Errorf("unexpected system address: %+v", sysAddr)
	}

	// Evict must ignore "main" and "system"
	resolver.Evict(thinkgraph.MainSubGraphName)
	resolver.Evict(thinkgraph.SystemSubGraphName)
	resolver.Evict("flow-ephemeral-1")

	mainAgain, err := resolver.ResolveBranch(thinkgraph.MainSubGraphName)
	if err != nil || mainAgain.GraphID != mainAddr.GraphID {
		t.Errorf("expected main GraphID to remain cached after Evict, got %v (err=%v)", mainAgain, err)
	}
}

func TestSubGraphResolver_RecoversGraphIDFromLedgerShards(t *testing.T) {
	workspaceRoot := t.TempDir()
	spaceID := "space-recover"
	chatID := "chat-recover"

	expectedID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	dirName := thinkgraph.ResolveLogDirName(thinkgraph.MainSubGraphName)
	logsDir := filepath.Join(workspaceRoot, spaceID, "chats", chatID, "ledger", "logs", dirName)
	if err := os.MkdirAll(logsDir, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}

	// First shard has an event without GraphID; second shard has the persisted GraphID
	evNoID := thinkgraph.NewEvent(thinkgraph.EventPrompt, "First")
	line1, _ := json.Marshal(evNoID)
	if err := os.WriteFile(filepath.Join(logsDir, "0001.jsonl"), append(line1, '\n'), 0644); err != nil {
		t.Fatalf("WriteFile(0001.jsonl) failed: %v", err)
	}

	evWithID := thinkgraph.NewEvent(thinkgraph.EventModel, "Second")
	evWithID.GraphID = expectedID
	line2, _ := json.Marshal(evWithID)
	if err := os.WriteFile(filepath.Join(logsDir, "0002.jsonl"), append(line2, '\n'), 0644); err != nil {
		t.Fatalf("WriteFile(0002.jsonl) failed: %v", err)
	}

	resolver, err := session.NewSubGraphResolver(nil, spaceID, chatID, workspaceRoot, nil, nil)
	if err != nil {
		t.Fatalf("NewSubGraphResolver failed: %v", err)
	}

	addr, err := resolver.ResolveBranch(thinkgraph.MainSubGraphName)
	if err != nil {
		t.Fatalf("ResolveBranch failed: %v", err)
	}
	if addr.GraphID != expectedID {
		t.Errorf("expected recovered GraphID %s, got %s", expectedID, addr.GraphID)
	}
}

func TestSubGraphResolver_ValidationAndPersistRollback(t *testing.T) {
	if _, err := session.NewSubGraphResolver(nil, "s", "c", "", map[string]string{"main": "not-a-valid-graph-id"}, nil); err == nil {
		t.Errorf("expected error on invalid initial BranchGraphIDs entry")
	}

	resolver, err := session.NewSubGraphResolver(nil, "s", "c", "", nil, func(branch, graphID string) error {
		return errors.New("disk full")
	})
	if err != nil {
		t.Fatalf("NewSubGraphResolver failed: %v", err)
	}
	if _, err := resolver.ResolveBranch("main"); err == nil {
		t.Errorf("expected ResolveBranch to propagate persist error")
	}
}
