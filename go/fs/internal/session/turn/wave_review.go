package turn

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

// WaveReviewStep executes the 2-step wave_reviewer pipeline at the end of a Kahn wave:
//  1. Mechanically merges all candidate files from the wave into a combined integration branch
//     and runs ThinkState build + test verification once across the combined tree.
//  2. Invokes the wave_reviewer role with the combined verification trace, AST symbol projections,
//     and the `adjudicate_wave` tool (zero-token cherry-picking, selective package rework,
//     and main-timeline milestone conclusion).
type WaveReviewStep struct {
	logger          *slog.Logger
	session         SessionState
	registry        *config.Registry
	service         *thinkspace.Service
	bundleAssembler *BundleAssembler
	turnExecutor    *TurnExecutor
	broadcaster     *topology.Broadcaster
	tracker         *CandidateTracker
	diamond         *topology.DiamondObserver
	sink            EventSink
	gatekeeper      Gatekeeper
}

func NewWaveReviewStep(
	logger *slog.Logger,
	session SessionState,
	registry *config.Registry,
	service *thinkspace.Service,
	bundleAssembler *BundleAssembler,
	turnExecutor *TurnExecutor,
	broadcaster *topology.Broadcaster,
	tracker *CandidateTracker,
	diamond *topology.DiamondObserver,
	sink EventSink,
	gatekeeper Gatekeeper,
) *WaveReviewStep {
	if broadcaster == nil && service != nil {
		broadcaster = topology.NewBroadcasterFromService(logger, service)
	}
	return &WaveReviewStep{
		logger:          logger,
		session:         session,
		registry:        registry,
		service:         service,
		bundleAssembler: bundleAssembler,
		turnExecutor:    turnExecutor,
		broadcaster:     broadcaster,
		tracker:         tracker,
		diamond:         diamond,
		sink:            sink,
		gatekeeper:      gatekeeper,
	}
}

func (s *WaveReviewStep) Action() flows.FlowAction {
	return flows.ActionReviewWave
}

func (s *WaveReviewStep) resolveWaveCandidates(candidateIDs []string, stateCands []flows.Candidate) []flows.Candidate {
	byID := make(map[string]flows.Candidate)
	if s.tracker != nil {
		for _, c := range s.tracker.Candidates() {
			byID[normalizeCandidateID(c.ID)] = c
		}
	}
	for _, c := range stateCands {
		byID[normalizeCandidateID(c.ID)] = c
	}

	out := make([]flows.Candidate, 0, len(candidateIDs))
	for _, rawID := range candidateIDs {
		norm := normalizeCandidateID(rawID)
		if cand, ok := byID[norm]; ok {
			out = append(out, cand)
		} else if norm != "" {
			out = append(out, flows.Candidate{ID: norm, Passed: true})
		}
	}
	return out
}

func (s *WaveReviewStep) Execute(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
	if directive.WaveReview == nil {
		return flows.StepOutcome{}, fmt.Errorf("review_wave directive is missing WaveReviewSpec")
	}
	if s.service == nil || execCtx == nil || execCtx.ParentAddress == nil {
		return flows.StepOutcome{}, fmt.Errorf("workspace service or parent address is nil")
	}

	spec := *directive.WaveReview
	var activeThinkState string
	if s.session != nil {
		activeThinkState = s.session.ActiveThinkState()
	}

	effectiveRegistry := resolveEffectiveRegistry(s.registry, s.service, execCtx.ParentAddress)
	if effectiveRegistry == nil {
		return flows.StepOutcome{}, fmt.Errorf("configuration registry is nil")
	}
	space, exists := effectiveRegistry.GetThinkState(activeThinkState)
	if !exists {
		return flows.StepOutcome{}, fmt.Errorf("think state configuration not found: %s", activeThinkState)
	}
	prov, _ := effectiveRegistry.GetProvenance(activeThinkState)

	effectiveGatekeeper := s.gatekeeper
	if s.session != nil {
		effectiveGatekeeper = s.session.WrapPolicyGatekeeper(effectiveGatekeeper)
	}

	waveCands := s.resolveWaveCandidates(spec.CandidateIDs, execCtx.State.Candidates)
	if len(waveCands) == 0 {
		return flows.StepOutcome{StepID: directive.StepID}, nil
	}

	// Step 1: Mechanical Wave Assembly + Combined Build/Test Verification
	var assembledCand flows.Candidate
	var assembledRec flows.AgentRecord
	assembledNewBranch := false

	if len(waveCands) == 1 {
		assembledCand = waveCands[0]
		if assembledCand.Diff == "" {
			if diff, err := s.service.ReadCandidate(ctx, execCtx.ParentAddress, assembledCand.ID); err == nil {
				assembledCand.Diff = diff
			}
		}
	} else {
		selections := make([]flows.CandidateFileSelection, 0, len(waveCands))
		for _, c := range waveCands {
			selections = append(selections, flows.CandidateFileSelection{
				CandidateID: c.ID,
				Paths:       []string{"*"},
			})
		}
		shortID := uuid.NewV7().String()[:8]
		combinedID := fmt.Sprintf("%s-wave-%d-merged-%s", execCtx.ParentAddress.ChatID, spec.WaveIndex, shortID)
		cand, rec, err := AssembleCandidatesIntoBranch(
			ctx,
			s.service,
			execCtx.ParentAddress,
			combinedID,
			"wave_reviewer",
			waveCands,
			selections,
			space,
			fmt.Sprintf("chore(wave-%d): mechanical wave merge (%d packages)", spec.WaveIndex, len(waveCands)),
		)
		if err != nil {
			return flows.StepOutcome{}, fmt.Errorf("mechanical wave assembly failed: %w", err)
		}
		assembledCand = cand
		assembledRec = rec
		assembledNewBranch = true
		if s.tracker != nil {
			s.tracker.RegisterCandidate(assembledCand)
		}
	}

	// Build rich architectural context digest for wave_reviewer
	var digestBuilder strings.Builder
	if execCtx.State.EpicPlan != nil {
		digestBuilder.WriteString(execCtx.State.EpicPlan.WorkerContextDigest())
		digestBuilder.WriteString("\n\n")
	}
	verifyHeadline := "PASSED"
	if !assembledCand.Passed {
		verifyHeadline = "FAILED"
	}
	fmt.Fprintf(&digestBuilder, "### Combined Wave %d Build & Test Verification: %s\n", spec.WaveIndex, verifyHeadline)
	if !assembledCand.Passed && strings.TrimSpace(assembledCand.Trace) != "" {
		fmt.Fprintf(&digestBuilder, "```\n%s\n```\n\n", strings.TrimSpace(assembledCand.Trace))
	}

	digestBuilder.WriteString("### Wave Candidate Projections\n")
	for _, c := range waveCands {
		fmt.Fprintf(&digestBuilder, "\n#### Package `%s` (candidate_id: `%s`)\n", c.AgentID, normalizeCandidateID(c.ID))
		digestBuilder.WriteString(ProjectCandidateForSpace(ctx, space, c))
		digestBuilder.WriteString("\n")
	}

	// Step 2: Wave Reviewer LLM Audit via adjudicate_wave tool
	tsCfg := space.Config()
	reviewerPersona := tsCfg.RoleSystemPrompt("wave_reviewer")
	reviewerSpec := tsCfg.RoleModelSpec("wave_reviewer")

	reviewBundle := s.bundleAssembler.AssembleWorkerBundle(
		ctx,
		execCtx.ParentAddress.ProjectID,
		space,
		reviewerPersona,
		digestBuilder.String(),
		strings.TrimSpace(spec.Prompt),
		nil,
	)
	reviewBundle.Rules.FormattingConstraints = ""

	toolRegistry := tools.NewRegistry()
	toolRegistry.Register(tools.NewAdjudicateWaveTool())

	targetSubGraph := execCtx.FlowAddress
	if targetSubGraph == nil {
		targetSubGraph = execCtx.ParentAddress
	}
	reviewNodeID := uuid.NewV7()
	parentNodeID := execCtx.State.LastJoinNodeID
	if parentNodeID == uuid.Nil() {
		parentNodeID = execCtx.TurnID
	}

	reviewCtx := WithRecipeMeta(ctx, cognition.RecipeTurnMeta{
		TargetNodeID:   reviewNodeID,
		CatalystNodeID: parentNodeID,
		SubGraphName:   targetSubGraph.SubGraph.Name,
		Role:           "wave_reviewer",
		ModelFamily:    reviewerSpec.Family,
		Model:          reviewerSpec.Name,
		Thinking:       reviewerSpec.Thinking,
		ThinkState:     activeThinkState,
		ConfigScope:    string(prov.Scope),
		ConfigRawYAML:  prov.RawYAML,
	})

	mux := &streamMultiplexer{sink: s.sink, streamTextChunks: false}
	sig, err := s.turnExecutor.Execute(
		reviewCtx,
		targetSubGraph,
		reviewNodeID,
		parentNodeID,
		reviewerSpec,
		false,
		space,
		reviewBundle,
		toolRegistry,
		mux,
		effectiveGatekeeper,
		execCtx.Emitter,
	)
	if err != nil {
		return flows.StepOutcome{}, fmt.Errorf("wave_reviewer execution failed: %w", err)
	}

	var decision flows.WaveReviewDecision
	if adjSig, ok := sig.(*signals.SignalAdjudicateWave); ok {
		decision = adjSig.Decision
	} else {
		fallbackText := strings.TrimSpace(mux.buffer.String())
		if fallbackText == "" {
			fallbackText = fmt.Sprintf("Wave %d verified and approved.", spec.WaveIndex)
		}
		decision = flows.WaveReviewDecision{
			Rationale:        fallbackText,
			MilestoneSummary: fallbackText,
		}
	}

	// If wave_reviewer specified explicit file_selections (or excluded reworked packages),
	// assemble a clean cherry-picked branch from those exact files and verify it once.
	finalCand := assembledCand
	reworkSet := make(map[string]bool, len(decision.ReworkPackages))
	for _, rw := range decision.ReworkPackages {
		reworkSet[strings.TrimSpace(rw.PackageID)] = true
	}

	effectiveSelections := decision.FileSelections
	if len(effectiveSelections) == 0 && len(reworkSet) > 0 {
		for _, c := range waveCands {
			if !reworkSet[c.AgentID] {
				effectiveSelections = append(effectiveSelections, flows.CandidateFileSelection{
					CandidateID: c.ID,
					Paths:       []string{"*"},
				})
			}
		}
	}

	if len(effectiveSelections) > 0 {
		if assembledNewBranch && s.tracker != nil {
			_ = s.tracker.ResolveCandidate(ctx, assembledCand.ID, false, "Superseded by wave_reviewer cherry-pick")
		}
		shortID := uuid.NewV7().String()[:8]
		cherryID := fmt.Sprintf("%s-wave-%d-adjudicated-%s", execCtx.ParentAddress.ChatID, spec.WaveIndex, shortID)
		cherryCand, cherryRec, cherryErr := AssembleCandidatesIntoBranch(
			ctx,
			s.service,
			execCtx.ParentAddress,
			cherryID,
			"wave_reviewer",
			waveCands,
			effectiveSelections,
			space,
			fmt.Sprintf("feat(wave-%d): wave_reviewer cherry-pick", spec.WaveIndex),
		)
		if cherryErr != nil {
			return flows.StepOutcome{}, fmt.Errorf("assembling wave_reviewer cherry-picked branch: %w", cherryErr)
		}
		finalCand = cherryCand
		assembledRec = cherryRec
		assembledNewBranch = true
		if s.tracker != nil {
			s.tracker.RegisterCandidate(finalCand)
		}
	} else if len(reworkSet) > 0 && len(reworkSet) == len(waveCands) {
		// Entire wave was sent back for rework -> reject temporary combined branch and leave nothing to merge
		if assembledNewBranch && s.tracker != nil {
			_ = s.tracker.ResolveCandidate(ctx, assembledCand.ID, false, "Wave sent back for rework")
		}
		finalCand = flows.Candidate{}
		assembledNewBranch = false
	}

	// Retire constituent worker branches that were folded into the new assembled branch
	if assembledNewBranch && finalCand.ID != "" && s.tracker != nil {
		for _, c := range waveCands {
			if reworkSet[c.AgentID] {
				_ = s.tracker.ResolveCandidate(ctx, c.ID, false, "Flagged for rework by wave_reviewer")
			} else {
				_ = s.tracker.RetireMergedCandidate(ctx, c.ID, "Assembled by wave_reviewer", nil)
			}
		}
	} else if len(reworkSet) > 0 && s.tracker != nil {
		for _, c := range waveCands {
			if reworkSet[c.AgentID] {
				_ = s.tracker.ResolveCandidate(ctx, c.ID, false, "Flagged for rework by wave_reviewer")
			}
		}
	}

	// Stream the milestone conclusion directly onto the main conversation timeline when requested (GuidedEpicFlow)
	var mainMilestoneNodeID uuid.UUID
	summaryText := strings.TrimSpace(decision.MilestoneSummary)
	if summaryText == "" {
		summaryText = strings.TrimSpace(decision.Rationale)
	}
	if spec.StreamMilestoneSummary && summaryText != "" && s.broadcaster != nil {
		parentID := execCtx.State.LastMilestoneNodeID
		if parentID == uuid.Nil() {
			parentID = execCtx.TurnID
		}
		if parentID == uuid.Nil() {
			parentID = execCtx.CatalystID
		}

		milestoneEv := thinkgraph.NewEvent(thinkgraph.EventModel, summaryText)
		if parentID != uuid.Nil() {
			milestoneEv.Edges = map[string]string{"parent_id": parentID.String()}
		}
		if s.sink != nil {
			s.sink.OnTextChunk(thinkspace.NodeChunk{NodeID: milestoneEv.ID, Text: summaryText})
		}
		if err := s.broadcaster.AppendAndStream(ctx, execCtx.ParentAddress, milestoneEv, s.sink); err != nil {
			return flows.StepOutcome{}, fmt.Errorf("appending wave_reviewer milestone summary to main timeline: %w", err)
		}
		mainMilestoneNodeID = milestoneEv.ID
	}

	var outCandPtr *flows.Candidate
	if finalCand.ID != "" {
		cp := finalCand
		outCandPtr = &cp
	}

	updatedRecords := execCtx.State.AgentRecords
	if assembledRec.CandidateID != "" {
		updatedRecords = append(append([]flows.AgentRecord(nil), execCtx.State.AgentRecords...), assembledRec)
	}

	return flows.StepOutcome{
		StepID:             directive.StepID,
		Text:               summaryText,
		NodeID:             mainMilestoneNodeID,
		AgentRecords:       updatedRecords,
		WaveReview:         &decision,
		AssembledCandidate: outCandPtr,
	}, nil
}
