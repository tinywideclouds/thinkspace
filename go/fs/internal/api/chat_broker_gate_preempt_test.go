package api

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
)

func TestChatBroker_CancelPendingGateAndWait_PreemptsParkedGateButNotRunningTurn(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	broker := NewChatBroker(context.Background(), logger)
	broker.SetCoordinate("concept", "chat-preempt")

	// 1. Start a turn and park it inside ReviewCandidateRoster (simulating OrphanRecoverer or ManualReview gate).
	_, started := broker.TryStartTurnContext()
	if !started {
		t.Fatalf("expected initial TryStartTurnContext to succeed")
	}

	gateExited := make(chan gate.CandidateReviewSelection, 1)
	go func() {
		defer broker.FinishTurn()
		sel := broker.ReviewCandidateRoster("Recovered orphan candidates", []gate.CandidateReviewOption{
			{CandidateID: "cand-1", BranchRef: "candidate/cand-1", Passed: true},
		})
		gateExited <- sel
	}()

	deadline := time.Now().Add(2 * time.Second)
	for !broker.HasPendingPrompt() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for broker to enter pending review gate")
		}
		time.Sleep(5 * time.Millisecond)
	}

	snap := broker.SnapshotRuntimeState()
	if !snap.MainTurnActive || !snap.MainAwaitingHumanGate {
		t.Fatalf("expected MainTurnActive=true and MainAwaitingHumanGate=true while parked, got %+v", snap)
	}

	// 2. User submits a fresh prompt instead of clicking the gate: CancelPendingGateAndWait must preempt cleanly.
	if !broker.CancelPendingGateAndWait(2 * time.Second) {
		t.Fatalf("expected CancelPendingGateAndWait to preempt parked review gate")
	}

	sel := <-gateExited
	if sel.Accepted {
		t.Errorf("expected preempted review gate to resolve with Accepted=false, got %+v", sel)
	}

	// 3. New prompt turn must now acquire TryStartTurnContext immediately instead of being dropped.
	_, startedAfterPreempt := broker.TryStartTurnContext()
	if !startedAfterPreempt {
		t.Fatalf("expected TryStartTurnContext to succeed immediately after preempting parked gate")
	}

	// 4. While actively running (NOT parked at a human gate), CancelPendingGateAndWait must return false.
	if broker.CancelPendingGateAndWait(50 * time.Millisecond) {
		t.Errorf("expected CancelPendingGateAndWait to return false when turn is actively executing (no pending gate)")
	}
	broker.FinishTurn()
}

func TestChatBroker_MultiBranchReviewAndMergeStrategyCapabilities(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	broker := NewChatBroker(context.Background(), logger)
	broker.SetCoordinate("concept", "chat-multi")

	_, started := broker.TryStartTurnContext()
	if !started {
		t.Fatalf("TryStartTurnContext failed")
	}
	defer broker.FinishTurn()

	type stratResult struct {
		strategy   flows.FlowStrategy
		autoAccept bool
		retention  string
	}
	stratCh := make(chan stratResult, 1)
	go func() {
		s, auto, ret := broker.ChooseNextStepWithCapabilities(true, true)
		stratCh <- stratResult{strategy: s, autoAccept: auto, retention: ret}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for !broker.HasPendingPrompt() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for strategy gate")
		}
		time.Sleep(5 * time.Millisecond)
	}

	broker.PushStrategy(flows.StrategyMerge, true)
	gotStrat := <-stratCh
	if gotStrat.strategy != flows.StrategyMerge || !gotStrat.autoAccept {
		t.Fatalf("expected StrategyMerge with autoAccept=true, got %+v", gotStrat)
	}

	revCh := make(chan gate.CandidateReviewSelection, 1)
	go func() {
		revCh <- broker.ReviewCandidateRoster("Select branches", []gate.CandidateReviewOption{
			{CandidateID: "cand-1", BranchRef: "candidate/cand-1", Passed: true},
			{CandidateID: "cand-2", BranchRef: "candidate/cand-2", Passed: true},
		})
	}()

	for !broker.HasPendingPrompt() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for candidate review gate")
		}
		time.Sleep(5 * time.Millisecond)
	}

	broker.PushReviewDecision("", true, "Merge both chapters", "candidate/cand-1", "candidate/cand-2")
	gotRev := <-revCh
	if !gotRev.Accepted || gotRev.SelectedBranch != "candidate/cand-1" {
		t.Fatalf("unexpected primary branch on multi-select review decision: %+v", gotRev)
	}
	if eff := gotRev.EffectiveSelectedBranches(); len(eff) != 2 || eff[0] != "candidate/cand-1" || eff[1] != "candidate/cand-2" {
		t.Errorf("expected EffectiveSelectedBranches=[candidate/cand-1, candidate/cand-2], got %v", eff)
	}
}
