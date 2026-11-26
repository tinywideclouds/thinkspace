package thinkgraph_test

import (
	"context"
	"testing"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

func TestLedgerSnapshotReader_ReplayStateAsOf_BitemporalIsolation(t *testing.T) {
	ctx := context.Background()
	workspaceRoot := t.TempDir()
	ledger := thinkgraph.NewFileLedger(100, workspaceRoot)

	chat := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-bitemporal",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	t0 := time.Now().UTC()
	prompt1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Original prompt v1")
	prompt1.Timestamp = t0
	prompt1.Tags = []string{"initial"}
	if err := ledger.AppendEvent(ctx, chat, prompt1); err != nil {
		t.Fatalf("AppendEvent(prompt1) failed: %v", err)
	}

	t1 := t0.Add(10 * time.Millisecond)
	reply1 := thinkgraph.NewEvent(thinkgraph.EventModel, "Model answer to v1")
	reply1.Timestamp = t1
	if err := ledger.AppendEvent(ctx, chat, reply1); err != nil {
		t.Fatalf("AppendEvent(reply1) failed: %v", err)
	}

	digestEarly := thinkgraph.DigestMeta{
		ID:       uuid.NewV7(),
		Summary:  "Early architectural decision",
		IsSticky: true,
	}
	if err := ledger.SaveDigest(ctx, chat, digestEarly); err != nil {
		t.Fatalf("SaveDigest(early) failed: %v", err)
	}

	// Capture watermark right after Turn 1 (T_sent)
	watermarkSent := time.Now().UTC().UnixNano()
	time.Sleep(5 * time.Millisecond)

	// Later mutations & events at T_now:
	// 1. User inline-edits prompt1
	tEdit := time.Now().UTC()
	if err := ledger.SaveMutation(ctx, chat, thinkgraph.ContentMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  prompt1.ID,
			Type:      thinkgraph.MutationContent,
			Timestamp: tEdit,
		},
		Content: "Amended prompt v2",
	}); err != nil {
		t.Fatalf("SaveMutation(Content) failed: %v", err)
	}

	// 2. User tombstones reply1
	if err := ledger.SaveMutation(ctx, chat, thinkgraph.TombstoneMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  reply1.ID,
			Type:      thinkgraph.MutationTombstone,
			Timestamp: tEdit.Add(time.Millisecond),
		},
	}); err != nil {
		t.Fatalf("SaveMutation(Tombstone) failed: %v", err)
	}

	// 3. New digest and new prompt arrive after watermarkSent
	digestLate := thinkgraph.DigestMeta{
		ID:       uuid.NewV7(),
		Summary:  "Later background compression",
		IsSticky: false,
	}
	if err := ledger.SaveDigest(ctx, chat, digestLate); err != nil {
		t.Fatalf("SaveDigest(late) failed: %v", err)
	}

	promptLate := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Future turn prompt")
	promptLate.Timestamp = time.Now().UTC()
	if err := ledger.AppendEvent(ctx, chat, promptLate); err != nil {
		t.Fatalf("AppendEvent(promptLate) failed: %v", err)
	}

	reader := thinkgraph.NewLedgerSnapshotReader(workspaceRoot)

	// Replay at watermarkSent -> must see unedited prompt1, non-tombstoned reply1, and only digestEarly
	sentSnap, err := reader.ReplayStateAsOf(ctx, chat, watermarkSent)
	if err != nil {
		t.Fatalf("ReplayStateAsOf(sent) failed: %v", err)
	}
	if len(sentSnap.Timeline) != 2 {
		t.Fatalf("expected 2 timeline nodes at T_sent, got %d", len(sentSnap.Timeline))
	}
	if sentSnap.Timeline[0].Content != "Original prompt v1" {
		t.Errorf("expected original unedited content at T_sent, got %q", sentSnap.Timeline[0].Content)
	}
	if sentSnap.Timeline[1].ID != reply1.ID || sentSnap.Timeline[1].Tombstoned {
		t.Errorf("expected reply1 to still be alive at T_sent, got %+v", sentSnap.Timeline[1])
	}
	if len(sentSnap.Digests) != 1 || sentSnap.Digests[0].ID != digestEarly.ID {
		t.Errorf("expected only digestEarly at T_sent, got %+v", sentSnap.Digests)
	}

	// Replay with asOfUnixNano=0 (latest) -> must see edited prompt1, tombstoned reply1 omitted, promptLate, and both digests
	nowSnap, err := reader.ReplayStateAsOf(ctx, chat, 0)
	if err != nil {
		t.Fatalf("ReplayStateAsOf(now) failed: %v", err)
	}
	if len(nowSnap.Timeline) != 2 {
		t.Fatalf("expected 2 live timeline nodes at T_now (edited prompt1 + promptLate), got %d", len(nowSnap.Timeline))
	}
	if nowSnap.Timeline[0].Content != "Amended prompt v2" || nowSnap.Timeline[1].Content != "Future turn prompt" {
		t.Errorf("unexpected T_now timeline: %+v", nowSnap.Timeline)
	}
	if len(nowSnap.Digests) != 2 {
		t.Errorf("expected 2 digests at T_now, got %d", len(nowSnap.Digests))
	}
}
