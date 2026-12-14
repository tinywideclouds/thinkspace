package session

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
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

type candidateDeltaFile struct {
	path      string
	oldPath   string
	status    string // "added", "modified", "deleted", "renamed"
	content   []byte
	parentRaw []byte
	hadParent bool
}

func (r *OrphanRecoverer) inspectCandidateCommitDelta(
	ctx context.Context,
	baseBranch string,
	candID string,
) ([]candidateDeltaFile, string, error) {
	normID := candidate.NormalizeID(candID)
	exp := r.workspaceService.Explorer(r.spaceID)
	if exp == nil {
		return nil, "", fmt.Errorf("workbench explorer unavailable for space %s", r.spaceID)
	}

	candRef := "candidate/" + normID
	parentRef := candRef + "~1"

	candEntries, err := exp.ListTree(ctx, baseBranch, candRef)
	if err != nil {
		return nil, "", err
	}
	parentEntries, parentListErr := exp.ListTree(ctx, baseBranch, parentRef)

	candFiles := make(map[string]bool)
	for _, e := range candEntries {
		if !e.IsDir {
			candFiles[e.Path] = true
		}
	}
	parentFiles := make(map[string]bool)
	if parentListErr == nil {
		for _, e := range parentEntries {
			if !e.IsDir {
				parentFiles[e.Path] = true
			}
		}
	}

	var deltas []candidateDeltaFile
	var summaryLines []string

	for _, e := range candEntries {
		if e.IsDir {
			continue
		}
		newPreview, newErr := exp.InspectFile(ctx, baseBranch, candRef, e.Path)
		if newErr != nil {
			return nil, "", newErr
		}
		newBytes := []byte(newPreview.Content)

		if !parentFiles[e.Path] {
			deltas = append(deltas, candidateDeltaFile{
				path:      e.Path,
				status:    "added",
				content:   newBytes,
				hadParent: false,
			})
			summaryLines = append(summaryLines, buildSyntheticUnifiedHeader(e.Path, "added", 0, countLines(newBytes)))
			continue
		}

		oldPreview, oldErr := exp.InspectFile(ctx, baseBranch, parentRef, e.Path)
		if oldErr != nil {
			continue
		}
		oldBytes := []byte(oldPreview.Content)
		if bytes.Equal(oldBytes, newBytes) {
			continue
		}
		deltas = append(deltas, candidateDeltaFile{
			path:      e.Path,
			status:    "modified",
			content:   newBytes,
			parentRaw: oldBytes,
			hadParent: true,
		})
		summaryLines = append(summaryLines, buildSyntheticUnifiedHeader(e.Path, "modified", countLines(oldBytes), countLines(newBytes)))
	}

	if parentListErr == nil {
		for _, pe := range parentEntries {
			if pe.IsDir || candFiles[pe.Path] {
				continue
			}
			var oldBytes []byte
			if oldPreview, oldErr := exp.InspectFile(ctx, baseBranch, parentRef, pe.Path); oldErr == nil {
				oldBytes = []byte(oldPreview.Content)
			}
			deltas = append(deltas, candidateDeltaFile{
				path:      pe.Path,
				status:    "deleted",
				parentRaw: oldBytes,
				hadParent: true,
			})
			summaryLines = append(summaryLines, buildSyntheticUnifiedHeader(pe.Path, "deleted", countLines(oldBytes), 0))
		}
	}

	return deltas, strings.Join(summaryLines, "\n"), nil
}

func countLines(b []byte) int {
	if len(b) == 0 {
		return 0
	}
	n := bytes.Count(b, []byte("\n"))
	if b[len(b)-1] != '\n' {
		n++
	}
	return n
}

func buildSyntheticUnifiedHeader(path string, status string, oldLines int, newLines int) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "diff --git a/%s b/%s\n", path, path)
	switch status {
	case "added":
		sb.WriteString("new file mode 100644\n--- /dev/null\n")
		fmt.Fprintf(&sb, "+++ b/%s\n@@ -0,0 +1,%d @@\n", path, max(1, newLines))
		for range newLines {
			sb.WriteString("+line\n")
		}
	case "deleted":
		sb.WriteString("deleted file mode 100644\n")
		fmt.Fprintf(&sb, "--- a/%s\n+++ /dev/null\n@@ -1,%d +0,0 @@\n", path, max(1, oldLines))
		for range oldLines {
			sb.WriteString("-line\n")
		}
	default:
		fmt.Fprintf(&sb, "--- a/%s\n+++ b/%s\n@@ -1,%d +1,%d @@\n", path, path, max(1, oldLines), max(1, newLines))
		for range oldLines {
			sb.WriteString("-line\n")
		}
		for range newLines {
			sb.WriteString("+line\n")
		}
	}
	return strings.TrimRight(sb.String(), "\n")
}

func (r *OrphanRecoverer) isDeltaAlreadyOnBase(
	ctx context.Context,
	baseBranch string,
	deltas []candidateDeltaFile,
) bool {
	if len(deltas) == 0 {
		return true
	}
	exp := r.workspaceService.Explorer(r.spaceID)
	if exp == nil {
		return false
	}
	for _, d := range deltas {
		cur, err := exp.InspectFile(ctx, baseBranch, baseBranch, d.path)
		if d.status == "deleted" {
			if err == nil {
				return false
			}
			continue
		}
		if err != nil || !bytes.Equal([]byte(cur.Content), d.content) {
			return false
		}
	}
	return true
}

func (r *OrphanRecoverer) replayDisjointCandidateOntoBase(
	ctx context.Context,
	addr *thinkgraph.ChatAddress,
	baseBranch string,
	candID string,
	reason string,
) error {
	normID := candidate.NormalizeID(candID)
	deltas, _, err := r.inspectCandidateCommitDelta(ctx, baseBranch, normID)
	if err != nil {
		return fmt.Errorf("inspecting diverged candidate %s delta: %w", normID, err)
	}

	if r.isDeltaAlreadyOnBase(ctx, baseBranch, deltas) {
		return r.workspaceService.ResolveCandidate(ctx, addr, normID, false, "Superseded: identical changes already on "+baseBranch)
	}

	exp := r.workspaceService.Explorer(r.spaceID)
	for _, d := range deltas {
		cur, curErr := exp.InspectFile(ctx, baseBranch, baseBranch, d.path)
		switch d.status {
		case "added":
			if curErr == nil && !bytes.Equal([]byte(cur.Content), d.content) {
				return fmt.Errorf("conflict on %s: file was also added on %s with different content", d.path, baseBranch)
			}
		case "modified", "deleted":
			if curErr != nil {
				if d.status == "deleted" && os.IsNotExist(curErr) {
					continue
				}
				return fmt.Errorf("conflict on %s: file was deleted or moved on %s", d.path, baseBranch)
			}
			if d.hadParent && !bytes.Equal([]byte(cur.Content), d.parentRaw) && !bytes.Equal([]byte(cur.Content), d.content) {
				return fmt.Errorf("conflict on %s: %s modified the same file after candidate %s branched", d.path, baseBranch, normID)
			}
		}
	}

	rebasedID := normID + "-rebased"
	sb, err := r.workspaceService.SpawnSandbox(ctx, r.chatID, rebasedID)
	if err != nil {
		return fmt.Errorf("spawning disjoint rebase sandbox for %s: %w", normID, err)
	}
	defer func() { _ = sb.TearDown(ctx) }()

	for _, d := range deltas {
		if d.status == "deleted" {
			if rmErr := sb.RemoveFile(ctx, d.path); rmErr != nil {
				return fmt.Errorf("replaying delete of %s: %w", d.path, rmErr)
			}
		} else {
			if wErr := sb.WriteFile(ctx, d.path, d.content); wErr != nil {
				return fmt.Errorf("replaying write of %s: %w", d.path, wErr)
			}
		}
	}
	if err := sb.ApplyDraft(ctx, fmt.Sprintf("feat: replay disjoint candidate %s onto %s", normID, baseBranch)); err != nil {
		return fmt.Errorf("committing disjoint replay for %s: %w", normID, err)
	}
	if err := sb.DeliverForReview(ctx); err != nil {
		return fmt.Errorf("delivering disjoint replay for %s: %w", normID, err)
	}
	if err := sb.TearDown(ctx); err != nil {
		return fmt.Errorf("tearing down disjoint replay sandbox for %s: %w", normID, err)
	}

	if err := r.workspaceService.ResolveCandidate(ctx, addr, rebasedID, true, reason); err != nil {
		_ = r.workspaceService.ResolveCandidate(ctx, addr, rebasedID, false, "Cleanup failed disjoint replay")
		return err
	}
	return r.workspaceService.ResolveCandidate(
		ctx,
		addr,
		normID,
		false,
		fmt.Sprintf("ACCEPTED (rebased onto %s via %s): %s", baseBranch, rebasedID, reason),
	)
}

func (r *OrphanRecoverer) Find(ctx context.Context, timeline []thinkgraph.Node) (*OrphanedFlow, bool) {
	if r == nil || r.workspaceService == nil || len(timeline) == 0 {
		return nil, false
	}

	baseBranch := r.workspaceService.DefaultBranch()
	wbStatus, err := r.workspaceService.Explorer(r.spaceID).Status(ctx, baseBranch)
	if err != nil || len(wbStatus.ActiveCandidates) == 0 {
		return nil, false
	}

	chatAddr := &thinkgraph.ChatAddress{
		ProjectID: r.spaceID,
		ChatID:    r.chatID,
	}

	liveOrder := make([]string, 0, len(wbStatus.ActiveCandidates))
	liveSet := make(map[string]bool, len(wbStatus.ActiveCandidates))
	for _, rawID := range wbStatus.ActiveCandidates {
		norm := candidate.NormalizeID(rawID)
		if norm == "" || strings.HasPrefix(norm, "epic-stage-") {
			continue
		}
		if deltas, _, dErr := r.inspectCandidateCommitDelta(ctx, baseBranch, norm); dErr == nil && len(deltas) > 0 && r.isDeltaAlreadyOnBase(ctx, baseBranch, deltas) {
			if r.logger != nil {
				r.logger.InfoContext(ctx, "Auto-archiving stale candidate branch whose changes are already on base branch",
					"space_id", r.spaceID,
					"chat_id", r.chatID,
					"candidate_id", norm,
					"base_branch", baseBranch,
				)
			}
			_ = r.workspaceService.ResolveCandidate(ctx, chatAddr, norm, false, "Auto-archived: changes already landed on "+baseBranch)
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

		if st.Status == flows.FlowStatusFailed {
			continue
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

		agentByCand := make(map[string]flows.AgentRecord, len(st.Agents))
		for _, ag := range st.Agents {
			if norm := candidate.NormalizeID(ag.CandidateID); norm != "" {
				agentByCand[norm] = ag
				addID(norm)
			}
		}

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
			if deltas, synthDiff, dErr := r.inspectCandidateCommitDelta(ctx, baseBranch, id); dErr == nil && len(deltas) > 0 {
				cand.Diff = synthDiff
				filesMap := make(map[string]string, len(deltas))
				for _, d := range deltas {
					if d.status != "deleted" {
						filesMap[d.path] = string(d.content)
					}
				}
				if len(filesMap) > 0 {
					cand.Files = filesMap
				}
				if hasAgent && len(ag.Files) == 0 {
					ag.Files = workbench.SummarizeUnifiedDiff(synthDiff)
					agentByCand[id] = ag
				}
			} else if !hasAgent || len(ag.Files) == 0 {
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
		"Recovered pending candidate branch(es) from an interrupted flow. Select branch(es) to merge, or reject all.",
		roster,
	)
	if ctx.Err() != nil {
		return ctx.Err()
	}

	tracker := candidate.NewCandidateTracker(r.workspaceService, addr)
	for _, c := range orphan.Candidates {
		tracker.RegisterCandidate(c)
	}

	baseBranch := r.workspaceService.DefaultBranch()
	var selectedIDs []string
	for _, b := range sel.EffectiveSelectedBranches() {
		norm := candidate.NormalizeID(b)
		if norm != "" && !slices.Contains(selectedIDs, norm) {
			selectedIDs = append(selectedIDs, norm)
		}
	}

	if len(selectedIDs) > 1 {
		conflicts, _, _ := candidate.DetectCandidateFileConflicts(orphan.Candidates, orphan.Agents, selectedIDs)
		if len(conflicts) > 0 {
			return &candidate.CandidateCollisionError{Conflicts: conflicts}
		}
	}

	selectedSet := make(map[string]bool, len(selectedIDs))
	for _, id := range selectedIDs {
		selectedSet[id] = true
	}

	acceptedCount := 0
	userReason := strings.TrimSpace(sel.Reason)
	for _, cand := range orphan.Candidates {
		candNorm := candidate.NormalizeID(cand.ID)
		if selectedSet[candNorm] {
			acceptedCount++
			reason := userReason
			if reason == "" {
				reason = "Accepted via recovered review"
			}
			if err := tracker.ResolveCandidate(ctx, cand.ID, true, reason); err != nil {
				if strings.Contains(err.Error(), "diverged") || strings.Contains(err.Error(), "fast-forward") || strings.Contains(err.Error(), "Not possible to fast-forward") {
					if replayErr := r.replayDisjointCandidateOntoBase(ctx, addr, baseBranch, cand.ID, reason); replayErr != nil {
						return fmt.Errorf("accepting recovered candidate %s (fast-forward failed and disjoint replay conflicted): %w", cand.ID, replayErr)
					}
					continue
				}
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
