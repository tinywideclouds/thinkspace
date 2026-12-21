package flows

import (
	"fmt"
	"strings"

	"uuid"
)

const maxAutomatedWaveAttempts = 3

func applyEpicDirective(state *FlowState, directive FlowDirective) {
	if directive.Plan != nil {
		state.EpicPlan = directive.Plan.Clone()
		if state.PlanNodeID == uuid.Nil() && state.LastStep != nil && state.LastStep.NodeID != uuid.Nil() {
			state.PlanNodeID = state.LastStep.NodeID
		}
	}
	if len(directive.TargetPackageIDs) > 0 {
		state.ActivePackageIDs = append([]string(nil), directive.TargetPackageIDs...)
		state.RecoveryDecision = nil
		state.PhaseDecision = nil
		if state.EpicPlan != nil {
			for _, id := range directive.TargetPackageIDs {
				if wp, ok := state.EpicPlan.FindPackage(id); ok {
					wp.Status = WorkPackageRunning
				}
			}
		}
	}
}

func foldEpicWaveOutcome(state *FlowState, directive FlowDirective, outcome StepOutcome) {
	if state.EpicPlan == nil {
		return
	}

	if state.PendingWaveGate && directive.StepID == fmt.Sprintf("wave_gate_%d", state.WaveIndex) && outcome.Approved != nil {
		state.PendingWaveGate = false
		state.PendingGatePackageID = ""
		if !*outcome.Approved {
			reason := strings.TrimSpace(outcome.Reason)
			if reason == "" {
				reason = "Rejected at pre-merge wave gate"
			}
			for _, pkgID := range state.LastCompletedWaveIDs {
				if wp, ok := state.EpicPlan.FindPackage(pkgID); ok {
					wp.Status = WorkPackageFailed
					wp.FailureTrace = reason
				}
			}
			state.PendingWaveReviewIDs = nil
			state.PendingWaveAcceptIDs = nil
			state.LastCompletedWaveIDs = nil
			state.EpicPlan.PropagateBlocks()
		}
		return
	}

	if state.PendingGatePackageID != "" && directive.StepID == "node_gate_"+state.PendingGatePackageID && outcome.Approved != nil {
		pkgID := state.PendingGatePackageID
		state.PendingGatePackageID = ""
		if !*outcome.Approved {
			var rejectedCandID string
			if wp, ok := state.EpicPlan.FindPackage(pkgID); ok {
				rejectedCandID = wp.CandidateID
				wp.Status = WorkPackageFailed
				wp.FailureTrace = strings.TrimSpace(outcome.Reason)
				if wp.FailureTrace == "" {
					wp.FailureTrace = "Rejected at node gate"
				}
			}
			if rejectedCandID != "" {
				state.PendingWaveReviewIDs = removeStringItem(state.PendingWaveReviewIDs, rejectedCandID)
				state.PendingWaveAcceptIDs = removeStringItem(state.PendingWaveAcceptIDs, rejectedCandID)
			}
			state.LastCompletedWaveIDs = removeStringItem(state.LastCompletedWaveIDs, pkgID)
			state.EpicPlan.PropagateBlocks()
		}
		return
	}

	if directive.Action == ActionReviewWave {
		reworkedSet := make(map[string]bool)
		if outcome.WaveReview != nil {
			state.PendingWaveSummary = strings.TrimSpace(outcome.WaveReview.MilestoneSummary)
			for _, rw := range outcome.WaveReview.ReworkPackages {
				pkgID := strings.TrimSpace(rw.PackageID)
				if pkgID == "" {
					continue
				}
				if wp, ok := state.EpicPlan.FindPackage(pkgID); ok {
					reworkedSet[pkgID] = true
					critique := strings.TrimSpace(rw.Critique)
					if wp.Attempt >= maxAutomatedWaveAttempts {
						// Prevent unbounded wave_reviewer rework loops: surface to human NodeRecovery gate.
						wp.Status = WorkPackageFailed
						if critique != "" {
							wp.FailureTrace = fmt.Sprintf("Exceeded %d automated wave_reviewer rework attempts: %s", maxAutomatedWaveAttempts, critique)
						} else {
							wp.FailureTrace = fmt.Sprintf("Exceeded %d automated wave_reviewer rework attempts", maxAutomatedWaveAttempts)
						}
						continue
					}
					wp.Status = WorkPackagePending
					wp.FailureTrace = ""
					if critique != "" {
						wp.RecoveryGuidance = critique
					}
					if rw.AgentCount > 0 {
						wp.AgentCount = rw.AgentCount
					}
				}
			}
			if outcome.WaveReview.RequireHumanGate {
				state.PendingWaveGate = true
			}
		}

		var survivingCompleted []string
		for _, pkgID := range state.LastCompletedWaveIDs {
			if !reworkedSet[pkgID] {
				survivingCompleted = append(survivingCompleted, pkgID)
				if wp, ok := state.EpicPlan.FindPackage(pkgID); ok && wp.RequireGate {
					state.PendingWaveGate = true
				}
			}
		}
		state.LastCompletedWaveIDs = survivingCompleted
		state.PendingGatePackageID = ""

		if outcome.AssembledCandidate != nil && outcome.AssembledCandidate.ID != "" {
			if !outcome.AssembledCandidate.Passed && len(reworkedSet) == 0 {
				for _, pkgID := range survivingCompleted {
					if wp, ok := state.EpicPlan.FindPackage(pkgID); ok {
						wp.Status = WorkPackageFailed
						wp.FailureTrace = outcome.AssembledCandidate.Trace
					}
				}
				state.LastCompletedWaveIDs = nil
				state.PendingWaveAcceptIDs = nil
				state.PendingWaveGate = false
			} else if len(survivingCompleted) > 0 {
				state.PendingWaveAcceptIDs = []string{outcome.AssembledCandidate.ID}
			} else {
				state.PendingWaveAcceptIDs = nil
				state.PendingWaveGate = false
			}
		} else if len(reworkedSet) > 0 {
			var keepCands []string
			for _, pkgID := range survivingCompleted {
				if wp, ok := state.EpicPlan.FindPackage(pkgID); ok && wp.CandidateID != "" {
					keepCands = append(keepCands, wp.CandidateID)
				}
			}
			state.PendingWaveAcceptIDs = keepCands
		} else {
			state.PendingWaveAcceptIDs = append([]string(nil), state.PendingWaveReviewIDs...)
		}

		state.PendingWaveReviewIDs = nil
		state.EpicPlan.ClearBlocks()

		if len(state.PendingWaveAcceptIDs) == 0 {
			state.WaveIndex++
		}
		return
	}

	if directive.Action == ActionResolve {
		state.RecoveryDecision = nil
		if directive.Resolution != nil && len(directive.Resolution.PackageIDs) > 0 {
			state.LastCompletedWaveIDs = append([]string(nil), directive.Resolution.PackageIDs...)
		}
		if len(state.PendingWaveAcceptIDs) > 0 ||
			len(state.PendingWaveReviewIDs) > 0 ||
			(directive.Resolution != nil && len(directive.Resolution.PackageIDs) > 0) ||
			strings.HasPrefix(directive.StepID, "force_accept_wave_") {
			state.PendingWaveReviewIDs = nil
			state.PendingWaveAcceptIDs = nil
			state.WaveIndex++
		}
		return
	}

	if directive.Action == ActionSpawnAgents && len(state.ActivePackageIDs) > 0 {
		candByAgent := make(map[string]Candidate, len(outcome.Candidates))
		for _, c := range outcome.Candidates {
			candByAgent[c.AgentID] = c
		}

		var reviewIDs []string
		var completedPkgIDs []string
		for _, pkgID := range state.ActivePackageIDs {
			wp, ok := state.EpicPlan.FindPackage(pkgID)
			if !ok {
				continue
			}
			wp.Attempt++
			cand, hasCand := candByAgent[pkgID]
			if hasCand && cand.Passed {
				wp.Status = WorkPackageCompleted
				wp.CandidateID = cand.ID
				wp.LeafNodeID = cand.LeafNodeID
				wp.FailureTrace = ""
				reviewIDs = append(reviewIDs, cand.ID)
				completedPkgIDs = append(completedPkgIDs, wp.ID)
				if wp.RequireGate && state.PendingGatePackageID == "" {
					state.PendingGatePackageID = wp.ID
				}
			} else {
				wp.Status = WorkPackageFailed
				if hasCand {
					wp.CandidateID = cand.ID
					wp.LeafNodeID = cand.LeafNodeID
					wp.FailureTrace = cand.Trace
				} else {
					wp.FailureTrace = "No candidate produced for work package"
				}
			}
		}

		state.ActivePackageIDs = nil
		state.LastCompletedWaveIDs = completedPkgIDs
		state.EpicPlan.PropagateBlocks()
		if len(reviewIDs) > 0 {
			state.PendingWaveReviewIDs = reviewIDs
		} else {
			state.WaveIndex++
		}
		return
	}

	if directive.Action == ActionSubFlow && len(state.ActivePackageIDs) == 1 {
		pkgID := state.ActivePackageIDs[0]
		state.ActivePackageIDs = nil

		wp, ok := state.EpicPlan.FindPackage(pkgID)
		if !ok {
			return
		}
		wp.Attempt++
		if outcome.SubFlowID != "" {
			wp.SubFlowID = outcome.SubFlowID
		}

		var winner *Candidate
		if outcome.Synthesized != nil && outcome.Synthesized.Passed {
			winner = outcome.Synthesized
		} else if outcome.Synthesized == nil && !wp.RequireGate {
			for i := range outcome.Candidates {
				if outcome.Candidates[i].Passed {
					winner = &outcome.Candidates[i]
					break
				}
			}
		}

		// Note: when wp.RequireGate is true, the child FanOutFlow ran SynthesisStep with AutoAccept=false,
		// which ALREADY presented the interactive roster review gate before merging onto the staging branch.
		if !outcome.Aborted && winner != nil {
			wp.Status = WorkPackageCompleted
			wp.CandidateID = winner.ID
			wp.LeafNodeID = winner.LeafNodeID
			wp.FailureTrace = ""
			state.LastCompletedWaveIDs = []string{wp.ID}
		} else {
			wp.Status = WorkPackageFailed
			state.LastCompletedWaveIDs = nil
			if winner != nil {
				wp.CandidateID = winner.ID
				wp.LeafNodeID = winner.LeafNodeID
			}
			wp.FailureTrace = strings.TrimSpace(outcome.Text)
			if wp.FailureTrace == "" {
				wp.FailureTrace = "Competitive sub-flow failed or was rejected during review"
			}
		}

		state.EpicPlan.PropagateBlocks()
		state.WaveIndex++
		return
	}

	if strings.HasPrefix(directive.StepID, "replan_recovery_") {
		// RecoveryDecision will be consumed and cleared once EpicFlow.Next parses & merges LastStep.Text.
		return
	}

	if strings.HasPrefix(directive.StepID, "replan_wave_") {
		state.PhaseDecision = nil
	}

	if directive.StepID == "final_epic_review" && outcome.Approved != nil {
		if *outcome.Approved {
			state.FinalSignOffDone = true
		} else {
			state.Aborted = true
			state.ApprovalReason = outcome.Reason
		}
	}
}

func removeStringItem(items []string, target string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		if it != target {
			out = append(out, it)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
