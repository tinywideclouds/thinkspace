package steps

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type multiVerifierSpace struct {
	thinkstate.ThinkState
	verifiers []thinkstate.Verifier
}

func (m *multiVerifierSpace) Verifier() thinkstate.Verifier {
	return m
}

func (m *multiVerifierSpace) Verify(ctx context.Context, runner workbench.CommandRunner) error {
	for _, v := range m.verifiers {
		if v != nil {
			if err := v.Verify(ctx, runner); err != nil {
				return err
			}
		}
	}
	return nil
}

type WaveReviewStep struct {
	logger          *slog.Logger
	session         SessionState
	registry        *config.Registry
	service         *thinkspace.Service
	bundleAssembler *bundle.BundleAssembler
	turnExecutor    *turn.TurnExecutor
	broadcaster     *topology.Broadcaster
	tracker         *candidate.CandidateTracker
	diamond         *topology.DiamondObserver
	sink            gate.EventSink
	gatekeeper      gate.Gatekeeper
}

func NewWaveReviewStep(
	logger *slog.Logger,
	session SessionState,
	registry *config.Registry,
	service *thinkspace.Service,
	bundleAssembler *bundle.BundleAssembler,
	turnExecutor *turn.TurnExecutor,
	broadcaster *topology.Broadcaster,
	tracker *candidate.CandidateTracker,
	diamond *topology.DiamondObserver,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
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

func (s *WaveReviewStep) logWarn(ctx context.Context, msg string, args ...any) {
	if s.logger != nil {
		s.logger.WarnContext(ctx, msg, args...)
	}
}

func (s *WaveReviewStep) resolveBaseBranch(execCtx *flows.ExecutionContext) string {
	if execCtx != nil && strings.TrimSpace(execCtx.BaseBranch) != "" {
		return strings.TrimSpace(execCtx.BaseBranch)
	}
	if s.tracker != nil {
		return s.tracker.BaseBranch()
	}
	if s.service != nil {
		return s.service.DefaultBranch()
	}
	return "main"
}

func (s *WaveReviewStep) resolveWaveCandidates(candidateIDs []string, stateCands []flows.Candidate) []flows.Candidate {
	byID := make(map[string]flows.Candidate)
	if s.tracker != nil {
		for _, c := range s.tracker.Candidates() {
			byID[candidate.NormalizeID(c.ID)] = c
		}
	}
	for _, c := range stateCands {
		byID[candidate.NormalizeID(c.ID)] = c
	}

	out := make([]flows.Candidate, 0, len(candidateIDs))
	for _, rawID := range candidateIDs {
		norm := candidate.NormalizeID(rawID)
		if cand, ok := byID[norm]; ok {
			out = append(out, cand)
		} else if norm != "" {
			out = append(out, flows.Candidate{ID: norm, Passed: true})
		}
	}
	return out
}

func (s *WaveReviewStep) resolveCandidateSpaces(
	effectiveRegistry *config.Registry,
	defaultThinkState string,
	defaultSpace thinkstate.ThinkState,
	plan *flows.EpicGraphPlan,
	waveCands []flows.Candidate,
) ([]thinkstate.ThinkState, thinkstate.ThinkState) {
	mounts := resolveSessionRepoMounts(s.session)
	perCand := make([]thinkstate.ThinkState, len(waveCands))
	seenNames := make(map[string]bool)
	var verifiers []thinkstate.Verifier

	for i, c := range waveCands {
		candSpace := defaultSpace
		candTSName := defaultThinkState

		var targetFiles []string
		var explicitTS string
		if plan != nil {
			if wp, ok := plan.FindPackage(c.AgentID); ok {
				explicitTS = wp.ThinkState
				targetFiles = wp.TargetFiles
			}
		}
		if len(targetFiles) == 0 && len(c.Files) > 0 {
			for p := range c.Files {
				targetFiles = append(targetFiles, p)
			}
		}

		if resolvedName, resolvedSpace, _, err := ResolveTaskDomain(
			effectiveRegistry,
			defaultThinkState,
			mounts,
			flows.SubAgentTask{AgentID: c.AgentID, ThinkState: explicitTS, TargetFiles: targetFiles},
		); err == nil && resolvedSpace != nil {
			candTSName = resolvedName
			candSpace = resolvedSpace
		}

		perCand[i] = candSpace
		if !seenNames[candTSName] {
			seenNames[candTSName] = true
			if candSpace != nil && candSpace.Verifier() != nil {
				verifiers = append(verifiers, candSpace.Verifier())
			}
		}
	}

	combinedSpace := defaultSpace
	if len(verifiers) > 1 {
		combinedSpace = &multiVerifierSpace{
			ThinkState: defaultSpace,
			verifiers:  verifiers,
		}
	} else if len(perCand) == 1 && perCand[0] != nil {
		combinedSpace = perCand[0]
	}
	return perCand, combinedSpace
}

func formatBriefWaveReceipt(waveIndex int, completedIDs []string, rework []flows.WaveReworkSpec, fileCount int, baseBranch string) string {
	var parts []string
	if len(completedIDs) > 0 {
		parts = append(parts, fmt.Sprintf("staged %s", strings.Join(completedIDs, ", ")))
	}
	if fileCount > 0 {
		parts = append(parts, fmt.Sprintf("%d file(s) touched", fileCount))
	}
	if len(rework) > 0 {
		rwIDs := make([]string, 0, len(rework))
		for _, rw := range rework {
			if strings.TrimSpace(rw.PackageID) != "" {
				rwIDs = append(rwIDs, strings.TrimSpace(rw.PackageID))
			}
		}
		if len(rwIDs) > 0 {
			parts = append(parts, fmt.Sprintf("rework queued: %s", strings.Join(rwIDs, ", ")))
		}
	}
	detail := strings.Join(parts, " · ")
	if detail == "" {
		detail = "verified"
	}
	if baseBranch != "" && baseBranch != "main" {
		return fmt.Sprintf("Phase %d receipt (%s): %s.", waveIndex, baseBranch, detail)
	}
	return fmt.Sprintf("Phase %d receipt: %s.", waveIndex, detail)
}

func emitManagerFlowStatus(emitter telemetry.Emitter, message string) {
	if emitter == nil || strings.TrimSpace(message) == "" {
		return
	}
	emitter.Emit("manager", telemetry.Event{
		ID:        uuid.NewV7(),
		Type:      "flow_status",
		Timestamp: time.Now(),
		Message:   message,
	})
}

func (s *WaveReviewStep) Execute(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
	if directive.WaveReview == nil {
		return flows.StepOutcome{}, fmt.Errorf("review_wave directive is missing WaveReviewSpec")
	}
	if s.service == nil || execCtx == nil || execCtx.ParentAddress == nil {
		return flows.StepOutcome{}, fmt.Errorf("workspace service or parent address is nil")
	}

	spec := *directive.WaveReview
	baseBranch := s.resolveBaseBranch(execCtx)

	var activeThinkState string
	if s.session != nil {
		activeThinkState = s.session.ActiveThinkState()
	}

	effectiveRegistry := bundle.ResolveEffectiveRegistry(s.registry, s.service, execCtx.ParentAddress)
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

	candSpaces, assemblyVerifySpace := s.resolveCandidateSpaces(
		effectiveRegistry,
		activeThinkState,
		space,
		execCtx.State.EpicPlan,
		waveCands,
	)

	var assembledCand flows.Candidate
	var assembledRec flows.AgentRecord
	assembledNewBranch := false

	if len(waveCands) == 1 {
		assembledCand = waveCands[0]
		if assembledCand.Diff == "" {
			if diff, err := s.service.ReadCandidateOnBranch(ctx, execCtx.ParentAddress, baseBranch, assembledCand.ID); err == nil {
				assembledCand.Diff = diff
			} else {
				s.logWarn(ctx, "failed reading single wave candidate diff", "candidate", assembledCand.ID, "error", err)
			}
		}
	} else {
		emitManagerFlowStatus(
			execCtx.Emitter,
			fmt.Sprintf("Phase %d: assembling & verifying %d wave candidates...", spec.WaveIndex, len(waveCands)),
		)
		selections := make([]flows.CandidateFileSelection, 0, len(waveCands))
		for _, c := range waveCands {
			selections = append(selections, flows.CandidateFileSelection{
				CandidateID: c.ID,
				Paths:       []string{"*"},
			})
		}
		shortID := uuid.NewV7().String()[:8]
		combinedID := fmt.Sprintf("%s-wave-%d-merged-%s", execCtx.ParentAddress.ChatID, spec.WaveIndex, shortID)
		cand, rec, err := candidate.AssembleCandidatesIntoBranchOnRef(
			ctx,
			s.service,
			execCtx.ParentAddress,
			baseBranch,
			combinedID,
			"wave_reviewer",
			waveCands,
			selections,
			assemblyVerifySpace,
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
	for i, c := range waveCands {
		fmt.Fprintf(&digestBuilder, "\n#### Package `%s` (candidate_id: `%s`)\n", c.AgentID, candidate.NormalizeID(c.ID))
		digestBuilder.WriteString(candidate.ProjectCandidateForSpace(ctx, candSpaces[i], c))
		digestBuilder.WriteString("\n")
	}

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

	reviewCtx := turn.WithRecipeMeta(ctx, cognition.RecipeTurnMeta{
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

	emitManagerFlowStatus(
		execCtx.Emitter,
		fmt.Sprintf("Phase %d: reviewing wave architecture & contracts...", spec.WaveIndex),
	)

	mux := turn.NewStreamMultiplexer(s.sink, false)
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
		fallbackText := strings.TrimSpace(mux.Text())
		if fallbackText == "" {
			fallbackText = fmt.Sprintf("Wave %d verified and approved.", spec.WaveIndex)
		}
		decision = flows.WaveReviewDecision{
			Rationale:        fallbackText,
			MilestoneSummary: fallbackText,
		}
	}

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
			if rejErr := s.tracker.ResolveCandidate(ctx, assembledCand.ID, false, "Superseded by wave_reviewer cherry-pick"); rejErr != nil {
				s.logWarn(ctx, "failed rejecting mechanical merge branch before cherry-pick", "candidate", assembledCand.ID, "error", rejErr)
			}
		}
		shortID := uuid.NewV7().String()[:8]
		cherryID := fmt.Sprintf("%s-wave-%d-adjudicated-%s", execCtx.ParentAddress.ChatID, spec.WaveIndex, shortID)
		cherryCand, cherryRec, cherryErr := candidate.AssembleCandidatesIntoBranchOnRef(
			ctx,
			s.service,
			execCtx.ParentAddress,
			baseBranch,
			cherryID,
			"wave_reviewer",
			waveCands,
			effectiveSelections,
			assemblyVerifySpace,
			fmt.Sprintf("feat(wave-%d): wave_reviewer cherry-pick", spec.WaveIndex),
		)
		if cherryErr != nil {
			return flows.StepOutcome{}, fmt.Errorf("assembling wave_reviewer cherry-picked branch: %w", cherryErr)
		}
		if len(cherryCand.Files) == 0 {
			_ = s.service.CleanupCandidateOnBranch(ctx, execCtx.ParentAddress, baseBranch, cherryID, "Empty cherry-pick selection")
			finalCand = flows.Candidate{}
			assembledRec = flows.AgentRecord{}
			assembledNewBranch = false
		} else {
			finalCand = cherryCand
			assembledRec = cherryRec
			assembledNewBranch = true
			if s.tracker != nil {
				s.tracker.RegisterCandidate(finalCand)
			}
		}
	} else if len(reworkSet) > 0 && len(reworkSet) == len(waveCands) {
		if assembledNewBranch && s.tracker != nil {
			if rejErr := s.tracker.ResolveCandidate(ctx, assembledCand.ID, false, "Wave sent back for rework"); rejErr != nil {
				s.logWarn(ctx, "failed rejecting mechanical wave branch after full rework", "candidate", assembledCand.ID, "error", rejErr)
			}
		}
		finalCand = flows.Candidate{}
		assembledNewBranch = false
	}

	if assembledNewBranch && finalCand.ID != "" && s.tracker != nil {
		for _, c := range waveCands {
			if reworkSet[c.AgentID] {
				if rejErr := s.tracker.ResolveCandidate(ctx, c.ID, false, "Flagged for rework by wave_reviewer"); rejErr != nil {
					s.logWarn(ctx, "failed rejecting reworked candidate", "candidate", c.ID, "error", rejErr)
				}
			} else {
				if retErr := s.tracker.RetireMergedCandidate(ctx, c.ID, "Assembled by wave_reviewer", nil); retErr != nil {
					s.logWarn(ctx, "failed retiring assembled wave candidate", "candidate", c.ID, "error", retErr)
				}
			}
		}
	} else if len(reworkSet) > 0 && s.tracker != nil {
		for _, c := range waveCands {
			if reworkSet[c.AgentID] {
				if rejErr := s.tracker.ResolveCandidate(ctx, c.ID, false, "Flagged for rework by wave_reviewer"); rejErr != nil {
					s.logWarn(ctx, "failed rejecting reworked candidate", "candidate", c.ID, "error", rejErr)
				}
			}
		}
	}

	fanInMode := flows.FanInTimelineReview
	if execCtx.State.EpicPlan != nil {
		fanInMode = execCtx.State.EpicPlan.EffectiveFanInMode(spec.WaveIndex-1, spec.CompletedPackageIDs)
	}

	var mainMilestoneNodeID uuid.UUID
	summaryText := strings.TrimSpace(decision.MilestoneSummary)
	if summaryText == "" {
		summaryText = strings.TrimSpace(decision.Rationale)
	}

	if spec.StreamMilestoneSummary && s.broadcaster != nil && fanInMode != flows.FanInGraphOnly {
		parentID := execCtx.State.LastMilestoneNodeID
		if parentID == uuid.Nil() {
			parentID = execCtx.TurnID
		}
		if parentID == uuid.Nil() {
			parentID = execCtx.CatalystID
		}

		if fanInMode == flows.FanInBriefReceipt {
			surviving := make([]string, 0, len(spec.CompletedPackageIDs))
			for _, id := range spec.CompletedPackageIDs {
				if !reworkSet[id] {
					surviving = append(surviving, id)
				}
			}
			receiptText := formatBriefWaveReceipt(spec.WaveIndex, surviving, decision.ReworkPackages, len(finalCand.Files), baseBranch)
			receiptEv := thinkgraph.NewEvent(thinkgraph.EventSystem, receiptText)
			if parentID != uuid.Nil() {
				receiptEv.Edges = map[string]string{"parent_id": parentID.String()}
			}
			if err := s.broadcaster.AppendAndStream(ctx, execCtx.ParentAddress, receiptEv, s.sink); err != nil {
				return flows.StepOutcome{}, fmt.Errorf("appending brief wave receipt to main timeline: %w", err)
			}
			mainMilestoneNodeID = receiptEv.ID
		} else if summaryText != "" {
			milestoneEv := thinkgraph.NewEvent(thinkgraph.EventModel, summaryText)
			if parentID != uuid.Nil() {
				milestoneEv.Edges = map[string]string{"parent_id": parentID.String()}
			}
			if s.sink != nil {
				s.sink.StreamTextChunk(execCtx.ParentAddress, milestoneEv.ID, summaryText)
			}
			if err := s.broadcaster.AppendAndStream(ctx, execCtx.ParentAddress, milestoneEv, s.sink); err != nil {
				return flows.StepOutcome{}, fmt.Errorf("appending wave_reviewer milestone summary to main timeline: %w", err)
			}
			mainMilestoneNodeID = milestoneEv.ID
		}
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
