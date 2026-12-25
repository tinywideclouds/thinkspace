package thinkgraph_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

func TestContextProjecter_BuildAndPrefixPartitioning(t *testing.T) {
	manifest := thinkgraph.NewChatManifest()

	stickyID := uuid.NewV7()
	manifest.Digests[stickyID] = thinkgraph.DigestMeta{
		ID:       stickyID,
		Summary:  "Always remember the user prefers idiomatic Go.",
		IsSticky: true,
	}

	time.Sleep(2 * time.Millisecond)
	focusDigestID := uuid.NewV7()
	manifest.Digests[focusDigestID] = thinkgraph.DigestMeta{
		ID:       focusDigestID,
		Summary:  "PostgreSQL connection pool configured in internal/db.",
		IsSticky: false,
	}

	ruleID := uuid.NewV7()
	manifest.SpaceContexts[ruleID] = thinkgraph.SpaceContext{
		ID:      ruleID,
		Content: "Use PostgreSQL exclusively.",
	}

	taggedCtxID := uuid.NewV7()
	manifest.SpaceContexts[taggedCtxID] = thinkgraph.SpaceContext{
		ID:      taggedCtxID,
		Content: "DB pool max connections = 32.",
		Tags:    []string{"database"},
	}

	mistakeEvent := thinkgraph.NewEvent(thinkgraph.EventPrompt, "I want to use MySQL")
	mistakeNode := thinkgraph.Node{Event: mistakeEvent}

	amendingEvent := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Actually, switch to PostgreSQL")
	amendingNode := thinkgraph.Node{Event: amendingEvent}
	mistakeNode.Metadata["amended_by"] = amendingNode.ID.String()

	catalystID := uuid.NewV7()
	assemblyRequest := thinkgraph.ContextRequest{
		Manifest: manifest,
		RecentEvents: []thinkgraph.Node{
			mistakeNode,
			{Event: thinkgraph.NewEvent(thinkgraph.EventModel, "Previous answer")},
		},
		Catalyst: &thinkgraph.Node{
			Event: thinkgraph.Event{
				ID:      catalystID,
				Type:    thinkgraph.EventPrompt,
				Content: "Recent question",
			},
		},
		Focus: thinkgraph.AttentionFocus{
			PrimaryFocus:  []string{"golang"},
			DormantLenses: []string{"auth", "middleware"},
		},
		Amendments: map[string]thinkgraph.Node{
			amendingNode.ID.String(): amendingNode,
		},
	}

	projecter := thinkgraph.NewContextProjecter()
	trajectory, err := projecter.Build(context.Background(), assemblyRequest)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// StableMemory must contain ONLY untagged global SpaceContexts + sticky digests.
	if len(trajectory.StableMemory) != 2 ||
		trajectory.StableMemory[0] != "Use PostgreSQL exclusively." ||
		trajectory.StableMemory[1] != "Always remember the user prefers idiomatic Go." {
		t.Fatalf("unexpected StableMemory partition: %+v", trajectory.StableMemory)
	}

	// RecalledMemory must contain [CONTEXT HORIZON METADATA], tagged SpaceContexts, and non-sticky digests.
	if len(trajectory.RecalledMemory) != 3 ||
		!strings.Contains(trajectory.RecalledMemory[0], "Dormant Memories Available via query_lens: auth, middleware") ||
		trajectory.RecalledMemory[1] != "DB pool max connections = 32." ||
		trajectory.RecalledMemory[2] != "PostgreSQL connection pool configured in internal/db." {
		t.Fatalf("unexpected RecalledMemory partition: %+v", trajectory.RecalledMemory)
	}

	if len(trajectory.LongTermMemory) != 5 {
		t.Fatalf("Expected 5 combined long-term memory items, got %d", len(trajectory.LongTermMemory))
	}
	if !strings.Contains(trajectory.LongTermMemory[0], "[CONTEXT HORIZON METADATA]") {
		t.Errorf("Missing context horizon metadata in first slot")
	}

	if len(trajectory.WorkingMemory) != 2 {
		t.Fatalf("Expected 2 working memory events, got %d", len(trajectory.WorkingMemory))
	}
	if trajectory.WorkingMemory[0].ID != mistakeEvent.ID {
		t.Errorf("Expected WorkingMemory[0].ID to preserve event UUID %s, got %s", mistakeEvent.ID, trajectory.WorkingMemory[0].ID)
	}

	if !strings.Contains(trajectory.WorkingMemory[0].Content, "I want to use MySQL") {
		t.Errorf("Missing original mistaken prompt")
	}
	if !strings.Contains(trajectory.WorkingMemory[0].Content, "[System Note: This prompt was later amended to: Actually, switch to PostgreSQL]") {
		t.Errorf("Context projecter failed to inject the inline amendment")
	}

	if trajectory.Catalyst.Content != "Recent question" || trajectory.Catalyst.ID != catalystID {
		t.Errorf("Missing recent catalyst context or ID: %+v", trajectory.Catalyst)
	}
}

func TestContextProjecter_MaxWorkingTurnsSlicesCleanTurnPairs(t *testing.T) {
	projecter := thinkgraph.NewContextProjecter()
	traj, err := projecter.Build(context.Background(), thinkgraph.ContextRequest{
		Manifest: thinkgraph.NewChatManifest(),
		RecentEvents: []thinkgraph.Node{
			{Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "Turn 1 prompt")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventModel, "Turn 1 answer")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "Turn 2 prompt")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventModel, "Turn 2 answer")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "Turn 3 prompt")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventModel, "Turn 3 answer")},
		},
		Catalyst: &thinkgraph.Node{
			Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "Turn 4 catalyst"),
		},
		MaxWorkingTurns: 2,
	})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if len(traj.WorkingMemory) != 4 {
		t.Fatalf("expected 4 events (last 2 prompt+reply pairs), got %d: %+v", len(traj.WorkingMemory), traj.WorkingMemory)
	}
	if traj.WorkingMemory[0].Role != "user" || traj.WorkingMemory[0].Content != "Turn 2 prompt" {
		t.Errorf("expected sliced WorkingMemory to begin cleanly at Turn 2 user prompt, got %+v", traj.WorkingMemory[0])
	}
	if traj.WorkingMemory[3].Role != "model" || traj.WorkingMemory[3].Content != "Turn 3 answer" {
		t.Errorf("expected sliced WorkingMemory to end at Turn 3 model answer, got %+v", traj.WorkingMemory[3])
	}
}

func TestContextProjecter_RoleCollapsingAndFiltering(t *testing.T) {
	req := thinkgraph.ContextRequest{
		Manifest: thinkgraph.NewChatManifest(),
		RecentEvents: []thinkgraph.Node{
			{Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "First user prompt")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventSystem, "System noise")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "Second user prompt")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventModel, "")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventModel, "Model reply 1")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventModel, "Model reply 2")},
		},
		Catalyst: &thinkgraph.Node{
			Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "Final catalyst prompt"),
		},
	}

	projecter := thinkgraph.NewContextProjecter()
	trajectory, err := projecter.Build(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(trajectory.WorkingMemory) != 2 {
		t.Fatalf("Expected exactly 2 working memory items due to collapsing and filtering, got %d", len(trajectory.WorkingMemory))
	}

	if trajectory.WorkingMemory[0].Role != "user" {
		t.Errorf("Expected first role to be user")
	}
	if !strings.Contains(trajectory.WorkingMemory[0].Content, "First user prompt") || !strings.Contains(trajectory.WorkingMemory[0].Content, "Second user prompt") {
		t.Errorf("User prompts were not collapsed correctly")
	}

	if trajectory.WorkingMemory[1].Role != "model" {
		t.Errorf("Expected second role to be model")
	}
	if !strings.Contains(trajectory.WorkingMemory[1].Content, "Model reply 1") || !strings.Contains(trajectory.WorkingMemory[1].Content, "Model reply 2") {
		t.Errorf("Model replies were not collapsed correctly")
	}
}

func TestContextProjecter_ExcludesBranchTopologyNodesAndIsolatesAsideCatalyst(t *testing.T) {
	projecter := thinkgraph.NewContextProjecter()

	catalyst := thinkgraph.Node{Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "Final question")}
	traj, err := projecter.Build(context.Background(), thinkgraph.ContextRequest{
		Manifest: thinkgraph.NewChatManifest(),
		RecentEvents: []thinkgraph.Node{
			{Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "Initial prompt")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventBranchAnchor, "Branched from main")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventBranchFork, "Forked aside-123")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventModel, "Side answer")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventBranchJoin, "Rejoined aside-123")},
		},
		Catalyst: &catalyst,
	})
	if err != nil {
		t.Fatalf("ContextProjecter.Build failed: %v", err)
	}
	if len(traj.WorkingMemory) != 2 {
		t.Fatalf("expected 2 clean [user, model] working memory turns without topology markers, got %+v", traj.WorkingMemory)
	}
	for _, wm := range traj.WorkingMemory {
		if strings.Contains(wm.Content, "Branched from main") ||
			strings.Contains(wm.Content, "Forked aside-123") ||
			strings.Contains(wm.Content, "Rejoined aside-123") {
			t.Errorf("topology marker leaked into WorkingMemory: %+v", wm)
		}
	}

	asideTraj, err := projecter.Build(context.Background(), thinkgraph.ContextRequest{
		Manifest: thinkgraph.NewChatManifest(),
		RecentEvents: []thinkgraph.Node{
			{Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "Earlier answered prompt")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventModel, "Earlier model answer")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "Dangling parent prompt: Accident of conquest or deliberate change?")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventBranchAnchor, "Branched from main")},
		},
		Catalyst: &thinkgraph.Node{
			Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "what is the modern name for Nineva?"),
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if asideTraj.Catalyst.Content != "what is the modern name for Nineva?" {
		t.Fatalf("expected Aside catalyst to remain strictly isolated from parent prompt, got: %q", asideTraj.Catalyst.Content)
	}
	for _, wm := range asideTraj.WorkingMemory {
		if strings.Contains(wm.Content, "Accident of conquest") {
			t.Errorf("expected dangling unanswered parent prompt dropped across BranchAnchor, got WorkingMemory: %+v", asideTraj.WorkingMemory)
		}
	}
	if len(asideTraj.WorkingMemory) != 2 || asideTraj.WorkingMemory[1].Role != "model" {
		t.Errorf("expected clean [user, model] WorkingMemory before Aside catalyst, got %+v", asideTraj.WorkingMemory)
	}
}

func TestContextProjecter_DefensiveIntegrityError(t *testing.T) {
	req := thinkgraph.ContextRequest{
		Manifest: thinkgraph.NewChatManifest(),
		RecentEvents: []thinkgraph.Node{
			{Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "User prompt")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventModel, "Model reply")},
		},
		Catalyst: nil,
	}

	projecter := thinkgraph.NewContextProjecter()
	_, err := projecter.Build(context.Background(), req)
	if err == nil {
		t.Fatalf("Expected defensive error regarding invalid trajectory state, got nil")
	}
	if !strings.Contains(err.Error(), "invalid trajectory state") {
		t.Errorf("Expected specific invalid trajectory error, got: %v", err)
	}
}

func TestContextProjecter_NilManifestAndSystemNodeAnnotations(t *testing.T) {
	pendingCandEv := thinkgraph.NewEvent("candidate_resolution", "Candidate verified (2 files changed)")
	pendingCandEv.Data = []byte(`{"candidate_id":"c-1","verification_status":"verified","resolution_status":"pending"}`)

	req := thinkgraph.ContextRequest{
		Manifest: nil,
		RecentEvents: []thinkgraph.Node{
			{Event: thinkgraph.NewEvent("flow_lifecycle", "Flow completed")},
			{Event: pendingCandEv},
			{Event: thinkgraph.NewEvent("candidate_resolution", "Proposal accepted")},
		},
		Catalyst: &thinkgraph.Node{
			Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "Next step"),
		},
	}

	projecter := thinkgraph.NewContextProjecter()
	trajectory, err := projecter.Build(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error with nil Manifest: %v", err)
	}

	if !strings.Contains(trajectory.Catalyst.Content, "[System: A sub-agent flow is executing or completed. Result: Flow completed]") {
		t.Errorf("expected flow_lifecycle annotation in collapsed catalyst, got: %q", trajectory.Catalyst.Content)
	}
	if !strings.Contains(trajectory.Catalyst.Content, "[System: A sub-agent candidate completed verification (verified). Result: Candidate verified (2 files changed)]") {
		t.Errorf("expected pending candidate verification annotation, got: %q", trajectory.Catalyst.Content)
	}
	if !strings.Contains(trajectory.Catalyst.Content, "[System: The user resolved a proposal. Result: Proposal accepted]") {
		t.Errorf("expected candidate_resolution annotation in collapsed catalyst, got: %q", trajectory.Catalyst.Content)
	}
}