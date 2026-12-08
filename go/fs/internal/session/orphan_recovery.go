package session

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

// OrphanedFlow describes an interrupted flow whose candidate branches
// are still alive in the workbench after a server restart.
type OrphanedFlow struct {
	FlowNodeID uuid.UUID
	FlowID     string
	Agents     []flows.AgentRecord
	Candidates []flows.Candidate
}

// OrphanRecoverer detects and resolves interrupted flows that still have
// live candidate/* branches in the workbench.
type OrphanRecoverer struct {
	logger           *slog.Logger
	spaceID          string
	chatID           string
	workspaceService *thinkspace.Service
	broadcaster      *topology.Broadcaster
}

func NewOrphanRecoverer(
	logger *slog.Logger,
	spaceID string,
	chatID string,
	workspaceService *thinkspace.Service,
	broadcaster *topology.Broadcaster,
) *OrphanRecoverer {
	return &OrphanRecoverer{
		logger:           logger,
		spaceID:          spaceID,
		chatID:           chatID,
		workspaceService: workspaceService,
		broadcaster:      broadcaster,
	}
}

// Find inspects the active workbench Git refs and branch timeline for a flow
// that still owns live refs/heads/candidate/* branches awaiting resolution.
func (r *OrphanRecoverer) Find(ctx context.Context, timeline []thinkgraph.Node) (*OrphanedFlow, bool) {
	if r == nil || r.workspaceService == nil || len(timeline) == 0 {
		return nil, false
	}

	// Fast exit: refs/heads/candidate/* branches ONLY exist in Git while unresolved.
	// Once accepted, rejected, or finalized, CandidateTracker deletes the candidate/* branch.
	baseBranch := r.workspaceService.DefaultBranch()
	wbStatus, err := r.workspaceService.Explorer(r.spaceID).Status(ctx, baseBranch)
	if err != nil || len(wbStatus.ActiveCandidates) == 0 {
		return nil, false
	}

	liveOrder := make([]string, 0, len(wbStatus.ActiveCandidates))
	liveSet := make(map[string]bool, len(wbStatus.ActiveCandidates))
	for _, rawID := range wbStatus.ActiveCandidates {
		norm := candidate.NormalizeID(rawID)
		if norm == "" || strings.HasPrefix(norm, "epic-stage-") {
			continue
		}
		if !liveSet[norm] {
			liveSet[norm] = true
			liveOrder = append(liveOrder, norm)
		}
	}
	if len(liveOrder) == 0 {
		return nil, false
	}

	// Scan newest-to-oldest for the latest flow_lifecycle node that owns any live candidate/* branch.
	for i := len(timeline) - 1; i >= 0; i-- {
		n := timeline[i]
		if n.IsHidden() || n.Type != flows.EventFlowLifecycle {
			continue
		}
		var cfg flows.FlowData
		if err := json.Unmarshal(n.Data, &cfg); err != nil {
			continue
		}
		var st flows.FlowExecutionState
		if len(n.MaterializedState) > 0 {
			_ = json.Unmarshal(n.MaterializedState, &st)
		}

		var declaredIDs []string
		seenIDs := make(map[string]bool)
		addID := func(raw string) {
			norm := candidate.NormalizeID(raw)
			if norm != "" && liveSet[norm] && !seenIDs[norm] {
				seenIDs[norm] = true
				declaredIDs = append(declaredIDs, norm)
			}
		}

		// 1. Explicit candidate_ids stamped on a durable gate node for this flow
		for j := len(timeline) - 1; j >= 0; j-- {
			gn := timeline[j]
			if gn.Type == thinkgraph.EventSystem &&
				gn.Metadata["flow_id"] == cfg.FlowID &&
				gn.Metadata["candidate_ids"] != "" {
				for _, part := range strings.Split(gn.Metadata["candidate_ids"], ",") {
					addID(part)
				}
				if len(declaredIDs) > 0 {
					break
				}
			}
		}

		// 2. AgentRecords persisted on the FlowExecutionState
		agentByCand := make(map[string]flows.AgentRecord, len(st.Agents))
		for _, ag := range st.Agents {
			if norm := candidate.NormalizeID(ag.CandidateID); norm != "" {
				agentByCand[norm] = ag
				addID(norm)
			}
		}

		// 3. Subgraph / naming convention match (<chatID>-<flowID>-* or containing flowID)
		if cfg.FlowID != "" {
			for _, liveID := range liveOrder {
				if strings.Contains(liveID, cfg.FlowID) {
					addID(liveID)
				}
			}
		}

		if len(declaredIDs) == 0 {
			continue
		}

		chatAddr := &thinkgraph.ChatAddress{
			ProjectID: r.spaceID,
			ChatID:    r.chatID,
		}

		cands := make([]flows.Candidate, 0, len(declaredIDs))
		for _, id := range declaredIDs {
			cand := flows.Candidate{
				ID:     id,
				Passed: true,
			}
			ag, hasAgent := agentByCand[id]
			if hasAgent {
				cand.AgentID = ag.AgentID
				cand.Passed = ag.Passed
				cand.Trace = ag.VerificationTrace
				cand.Instruction = ag.Instruction
			}
			if !hasAgent || len(ag.Files) == 0 {
				if rawDiff, diffErr := r.workspaceService.ReadCandidateOnBranch(ctx, chatAddr, baseBranch, id); diffErr == nil && strings.TrimSpace(rawDiff) != "" {
					cand.Diff = rawDiff
				}
			}
			cands = append(cands, cand)
		}

		return &OrphanedFlow{
			FlowNodeID: n.ID,
			FlowID:     cfg.FlowID,
			Agents:     st.Agents,
			Candidates: cands,
		}, true
	}

	return nil, false
}

// Recover presents an interrupted flow's live candidate branches to gatekeeper,
// resolves them in Git via CandidateTracker, and transitions the FlowNode to COMPLETED or FAILED.
func (r *OrphanRecoverer) Recover(
	ctx context.Context,
	addr *thinkgraph.ChatAddress,
	orphan *OrphanedFlow,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
) error {
	if r == nil || orphan == nil || gatekeeper == nil {
		return nil
	}
	if addr == nil {
		return fmt.Errorf("active chat address unavailable for orphan recovery")
	}

	roster := gate.BuildCandidateReviewOptions(orphan.Candidates, orphan.Agents)
	if len(roster) == 0 {
		return nil
	}

	if r.logger != nil {
		r.logger.InfoContext(ctx, "Recovering orphaned flow with live candidate branches",
			"space_id", r.spaceID,
			"chat_id", r.chatID,
			"flow_id", orphan.FlowID,
			"candidates", len(roster),
		)
	}

	sel := gatekeeper.ReviewCandidateRoster(
		"Recovered pending candidate branch(es) from an interrupted flow. Select a branch to merge, or reject all.",
		roster,
	)
	if ctx.Err() != nil {
		return ctx.Err()
	}

	tracker := candidate.NewCandidateTracker(r.workspaceService, addr)
	for _, c := range orphan.Candidates {
		tracker.RegisterCandidate(c)
	}

	chosenID := ""
	if sel.Accepted && strings.TrimSpace(sel.SelectedBranch) != "" {
		chosenID = candidate.NormalizeID(sel.SelectedBranch)
	}

	acceptedCount := 0
	userReason := strings.TrimSpace(sel.Reason)
	for _, cand := range orphan.Candidates {
		candNorm := candidate.NormalizeID(cand.ID)
		if chosenID != "" && candNorm == chosenID {
			acceptedCount++
			reason := userReason
			if reason == "" {
				reason = "Accepted via recovered review"
			}
			if err := tracker.ResolveCandidate(ctx, cand.ID, true, reason); err != nil {
				return fmt.Errorf("accepting recovered candidate %s: %w", cand.ID, err)
			}
		} else {
			reason := "Rejected via recovered review"
			if !sel.Accepted && userReason != "" {
				reason = userReason
			}
			if err := tracker.ResolveCandidate(ctx, cand.ID, false, reason); err != nil {
				return fmt.Errorf("rejecting recovered candidate %s: %w", cand.ID, err)
			}
		}
	}

	flowNode := topology.NewFlowNode(r.logger, r.broadcaster, addr, orphan.FlowNodeID)
	leanRecords := candidate.LeanAgentRecords(orphan.Agents)

	if acceptedCount > 0 {
		summary := fmt.Sprintf("Accepted %d candidate branch(es) via manual review.", acceptedCount)
		return flowNode.Complete(ctx, summary, leanRecords, sink)
	}
	summary := "All candidate branches were rejected during manual review."
	return flowNode.Fail(ctx, summary, "", leanRecords, sink)
}
