package turn

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"text/template"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

type SynthesisStep struct {
	logger          *slog.Logger
	registry        *config.Registry
	service         *thinkspace.Service
	turnExecutor    *TurnExecutor
	session         SessionState
	bundleAssembler *BundleAssembler
	broadcaster     *topology.Broadcaster
	runner          *SubAgentRunner
	tracker         *CandidateTracker
	diamond         *topology.DiamondObserver
	sink            EventSink
	gatekeeper      Gatekeeper
}

func NewSynthesisStep(
	logger *slog.Logger,
	registry *config.Registry,
	service *thinkspace.Service,
	turnExecutor *TurnExecutor,
	session SessionState,
	bundleAssembler *BundleAssembler,
	broadcaster *topology.Broadcaster,
	runner *SubAgentRunner,
	tracker *CandidateTracker,
	diamond *topology.DiamondObserver,
	sink EventSink,
	gatekeeper Gatekeeper,
) *SynthesisStep {
	return &SynthesisStep{
		logger:          logger,
		registry:        registry,
		service:         service,
		turnExecutor:    turnExecutor,
		session:         session,
		bundleAssembler: bundleAssembler,
		broadcaster:     broadcaster,
		runner:          runner,
		tracker:         tracker,
		diamond:         diamond,
		sink:            sink,
		gatekeeper:      gatekeeper,
	}
}

func (s *SynthesisStep) Action() flows.FlowAction {
	return flows.ActionSynthesize
}

type synthesisReviewView struct {
	CandidateID string
	Passed      bool
	Trace       string
	Diff        string
	Reasoning   string
}

func (s *SynthesisStep) resolveBaseBranch(execCtx *flows.ExecutionContext) string {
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

func (s *SynthesisStep) resolveRosterSelection(
	ctx context.Context,
	gatekeeper Gatekeeper,
	prompt string,
	roster []CandidateReviewOption,
	synthCand *flows.Candidate,
	workers []flows.Candidate,
	synthOutcomeParent uuid.UUID,
	reviewNodeID uuid.UUID,
) (winnerCand *flows.Candidate, accepted bool, resolutionReason string, decisionContent string, err error) {
	if gatekeeper == nil || len(roster) == 0 {
		return nil, false, "No candidate selected", "", nil
	}

	sel := gatekeeper.ReviewCandidateRoster(prompt, roster)
	trimmedReason := strings.TrimSpace(sel.Reason)
	chosenNorm := ""
	if sel.Accepted && strings.TrimSpace(sel.SelectedBranch) != "" {
		chosenNorm = normalizeCandidateID(sel.SelectedBranch)
	}

	if synthCand != nil && chosenNorm != "" && chosenNorm == normalizeCandidateID(synthCand.ID) {
		winnerCand = synthCand
		accepted = true
		resolutionReason = trimmedReason
		if resolutionReason == "" {
			resolutionReason = "Accepted by user"
		}
		decisionContent = fmt.Sprintf("accepted flow: %s", resolutionReason)

		if s.tracker != nil {
			if resErr := s.tracker.ResolveCandidate(ctx, synthCand.ID, true, resolutionReason); resErr != nil {
				return nil, false, "", "", fmt.Errorf("resolving synthesized candidate %s: %w", synthCand.ID, resErr)
			}
			if finErr := s.tracker.Finalize(ctx, "Superseded by synthesis"); finErr != nil {
				return nil, false, "", "", fmt.Errorf("finalizing superseded worker candidates: %w", finErr)
			}
		}

		recordedReason := resolutionReason
		if !synthCand.Passed && strings.TrimSpace(synthCand.Trace) != "" && !strings.Contains(recordedReason, synthCand.Trace) {
			recordedReason = fmt.Sprintf("%s\n\n%s", resolutionReason, synthCand.Trace)
		}
		if s.diamond != nil {
			if _, dErr := s.diamond.RecordCandidateResolution(ctx, "synthesis", synthOutcomeParent, synthCand.ID, true, recordedReason, s.sink); dErr != nil {
				return nil, false, "", "", dErr
			}
		}
		return winnerCand, true, resolutionReason, decisionContent, nil
	}

	if chosenNorm != "" {
		for i := range workers {
			if normalizeCandidateID(workers[i].ID) == chosenNorm {
				winnerCand = &workers[i]
				break
			}
		}
	}

	if winnerCand != nil {
		accepted = true
		resolutionReason = trimmedReason
		if resolutionReason == "" {
			resolutionReason = "Selected from candidate roster"
		}
		decisionContent = fmt.Sprintf("accepted candidate %s: %s", winnerCand.BranchRef(), resolutionReason)

		if synthCand != nil && s.diamond != nil {
			synthRejectReason := "Rejected in favor of " + winnerCand.BranchRef()
			if !synthCand.Passed && strings.TrimSpace(synthCand.Trace) != "" {
				synthRejectReason = fmt.Sprintf("%s\n\n%s", synthRejectReason, synthCand.Trace)
			}
			if _, dErr := s.diamond.RecordCandidateResolution(ctx, "synthesis", synthOutcomeParent, synthCand.ID, false, synthRejectReason, s.sink); dErr != nil {
				return nil, false, "", "", dErr
			}
		}

		if s.tracker != nil {
			if resErr := s.tracker.ResolveCandidate(ctx, winnerCand.ID, true, resolutionReason); resErr != nil {
				return nil, false, "", "", fmt.Errorf("resolving selected worker candidate %s: %w", winnerCand.ID, resErr)
			}
			if finErr := s.tracker.Finalize(ctx, "Superseded by "+winnerCand.BranchRef()); finErr != nil {
				return nil, false, "", "", fmt.Errorf("finalizing unselected candidates: %w", finErr)
			}
		}

		if s.diamond != nil {
			parent := winnerCand.LeafNodeID
			if parent == uuid.Nil() {
				parent = reviewNodeID
			}
			if _, dErr := s.diamond.RecordCandidateResolution(ctx, winnerCand.AgentID, parent, winnerCand.ID, true, resolutionReason, s.sink); dErr != nil {
				return nil, false, "", "", dErr
			}
		}
		return winnerCand, true, resolutionReason, decisionContent, nil
	}

	resolutionReason = trimmedReason
	if resolutionReason == "" {
		resolutionReason = "Rejected by user"
	}
	decisionContent = fmt.Sprintf("rejected flow: %s", resolutionReason)

	if synthCand != nil {
		if s.tracker != nil {
			if resErr := s.tracker.ResolveCandidate(ctx, synthCand.ID, false, resolutionReason); resErr != nil {
				return nil, false, "", "", fmt.Errorf("rejecting synthesized candidate %s: %w", synthCand.ID, resErr)
			}
		}
		recordedReason := resolutionReason
		if !synthCand.Passed && strings.TrimSpace(synthCand.Trace) != "" && !strings.Contains(recordedReason, synthCand.Trace) {
			recordedReason = fmt.Sprintf("%s\n\n%s", resolutionReason, synthCand.Trace)
		}
		if s.diamond != nil {
			if _, dErr := s.diamond.RecordCandidateResolution(ctx, "synthesis", synthOutcomeParent, synthCand.ID, false, recordedReason, s.sink); dErr != nil {
				return nil, false, "", "", dErr
			}
		}
	}

	if s.tracker != nil {
		if finErr := s.tracker.Finalize(ctx, resolutionReason); finErr != nil {
			return nil, false, "", "", fmt.Errorf("finalizing rejected candidates: %w", finErr)
		}
	}

	return nil, false, resolutionReason, decisionContent, nil
}

func (s *SynthesisStep) Execute(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
	effectiveRegistry := resolveEffectiveRegistry(s.registry, s.service, execCtx.ParentAddress)
	if effectiveRegistry == nil {
		return flows.StepOutcome{}, fmt.Errorf("config registry is nil; cannot load fanout flow config")
	}
	fanoutCfg, err := effectiveRegistry.GetFanOutConfig()
	if err != nil {
		return flows.StepOutcome{}, fmt.Errorf("loading fanout flow config: %w", err)
	}

	synthesizePrompt := strings.TrimSpace(fanoutCfg.SynthesizePrompt)
	if len(directive.Tasks) > 0 && strings.TrimSpace(directive.Tasks[0].Instruction) != "" && directive.Tasks[0].Instruction != fanoutCfg.RefinePrompt {
		synthesizePrompt = strings.TrimSpace(directive.Tasks[0].Instruction)
	}
	synthesisReviewPromptTmpl := strings.TrimSpace(fanoutCfg.SynthesisReviewPrompt)

	effectiveGatekeeper := s.gatekeeper
	if s.session != nil {
		effectiveGatekeeper = s.session.WrapPolicyGatekeeper(effectiveGatekeeper)
	}

	var activeThinkState string
	if s.session != nil {
		activeThinkState = s.session.ActiveThinkState()
	}
	space, exists := effectiveRegistry.GetThinkState(activeThinkState)
	if !exists {
		return flows.StepOutcome{}, fmt.Errorf("think state configuration not found: %s", activeThinkState)
	}
	prov, _ := effectiveRegistry.GetProvenance(activeThinkState)

	baseRef := s.resolveBaseBranch(execCtx)

	candidates := execCtx.State.Candidates
	if len(candidates) == 0 && s.tracker != nil {
		candidates = s.tracker.Candidates()
	}

	if execCtx.Emitter != nil {
		execCtx.Emitter.Emit("manager", telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "flow_status",
			Timestamp: time.Now(),
			Message:   fmt.Sprintf("Preparing %d candidate proposal(s) for synthesis...", len(candidates)),
		})
	}

	var originalContext string
	var allTargets []string
	seenTargets := make(map[string]bool)
	for i, t := range execCtx.State.InitialTasks {
		if i == 0 {
			originalContext = t.ContextDigest
		}
		for _, f := range t.TargetFiles {
			if !seenTargets[f] {
				seenTargets[f] = true
				allTargets = append(allTargets, f)
			}
		}
	}

	var digestBuilder strings.Builder
	if strings.TrimSpace(originalContext) != "" {
		digestBuilder.WriteString(strings.TrimSpace(originalContext))
	}

	chatSession := execCtx.ParentAddress
	if len(candidates) > 0 {
		if digestBuilder.Len() > 0 {
			digestBuilder.WriteString("\n\n")
		}
		digestBuilder.WriteString("### Candidate Proposals to Merge\n")
		for i := range candidates {
			cand := &candidates[i]
			if cand.Diff == "" && s.service != nil {
				if readDiff, diffErr := s.service.ReadCandidateOnBranch(ctx, chatSession, baseRef, cand.ID); diffErr == nil {
					cand.Diff = readDiff
				} else if s.logger != nil {
					s.logger.WarnContext(ctx, "failed reading candidate diff for synthesis", "candidate", cand.ID, "error", diffErr)
				}
			}

			statusBadge := "PASSED"
			if !cand.Passed {
				statusBadge = "VERIFICATION FAILED"
			}
			fmt.Fprintf(&digestBuilder, "\n### Candidate `%s` (candidate_id: `%s` | branch: `%s` — %s)\n", cand.AgentID, normalizeCandidateID(cand.ID), cand.BranchRef(), statusBadge)
			if !cand.Passed && strings.TrimSpace(cand.Trace) != "" {
				fmt.Fprintf(&digestBuilder, "Verification Trace:\n```\n%s\n```\n", strings.TrimSpace(cand.Trace))
			}
			digestBuilder.WriteString(ProjectCandidateForSpace(ctx, space, *cand))
			digestBuilder.WriteString("\n")
		}
	}

	var baseWorkbenchItems []cognition.WorkbenchItem
	if s.service != nil && len(allTargets) > 0 {
		reader := s.service.WorkbenchReader(chatSession)
		existingBaseFiles, resolveErr := ResolveExistingTargetFiles(ctx, s.logger, reader, allTargets)
		if resolveErr != nil {
			return flows.StepOutcome{}, resolveErr
		}
		allTargets = existingBaseFiles
		if len(existingBaseFiles) > 0 {
			items, readErr := ReadFileContexts(ctx, reader, existingBaseFiles)
			if readErr != nil {
				return flows.StepOutcome{}, readErr
			}
			baseWorkbenchItems = items
		}
	}

	flowName := ""
	if execCtx.FlowAddress != nil && execCtx.FlowAddress.SubGraph.Name != "" {
		flowName = execCtx.FlowAddress.SubGraph.Name
	} else {
		flowName = thinkgraph.FlowSubGraphName(uuid.NewV7())
	}

	synthPersona := space.Config().RoleSystemPrompt("synthesis")
	flowContext := flows.FlowContext{
		FlowID:         flowName,
		SpaceID:        chatSession.ProjectID,
		BaseAgentRules: synthPersona,
		FlowSummary:    "Synthesizing refined solution",
	}

	synthTask := flows.SubAgentTask{
		AgentID:       "synthesis",
		ContextDigest: digestBuilder.String(),
		Instruction:   synthesizePrompt,
		RetryPrompt:   space.Config().Roles.Worker.RetryPrompt,
		TargetFiles:   allTargets,
	}

	synthBundle := s.bundleAssembler.AssembleWorkerBundle(
		ctx,
		chatSession.ProjectID,
		space,
		flowContext.BaseAgentRules,
		synthTask.ContextDigest,
		synthTask.Instruction,
		baseWorkbenchItems,
	)
	synthSpec := space.Config().RoleModelSpec("synthesis")
	if patcher := thinkstate.ResolvePatcher(space, synthSpec.Name); patcher != nil {
		synthBundle.Rules.FormattingConstraints = patcher.SystemInstructions()
	}

	var droppedFiles []string
	if effectiveGatekeeper != nil {
		reviewID := uuid.NewV7()
		turnContext := ProjectTurnContext(chatSession.ProjectID, chatSession.ChatID, reviewID, ContextStageWorker, &synthBundle, thinkgraph.AttentionFocus{})
		turnContext.PreviewMarkdown = FormatBundlePreviewMarkdown("Sub-Agent Context Preview (synthesis)", &synthBundle)
		var approved bool
		approved, _, droppedFiles = applyContextGateTracked(effectiveGatekeeper, turnContext, &synthBundle)
		if !approved {
			if s.diamond != nil {
				if failErr := s.diamond.LifecycleNode().Fail(ctx, "Synthesis aborted by user during context review.", "", nil, s.sink); failErr != nil && s.logger != nil {
					s.logger.ErrorContext(ctx, "failed recording synthesis abort state", "error", failErr)
				}
			}
			return flows.StepOutcome{StepID: directive.StepID, Aborted: true}, nil
		}
	}

	parentNodeID := execCtx.State.LastOptionsNodeID
	if parentNodeID == uuid.Nil() {
		parentNodeID = execCtx.TurnID
	}

	synthCtx := WithRecipeMeta(ctx, cognition.RecipeTurnMeta{
		Role:             "synthesis",
		ModelFamily:      synthSpec.Family,
		Model:            synthSpec.Name,
		Thinking:         synthSpec.Thinking,
		ThinkState:       activeThinkState,
		ConfigScope:      string(prov.Scope),
		ConfigRawYAML:    prov.RawYAML,
		DroppedFilePaths: droppedFiles,
	})

	synthResult := s.runner.Run(synthCtx, SubAgentRunRequest{
		ChatSession:          chatSession,
		FlowAddress:          execCtx.FlowAddress,
		BaseBranch:           baseRef,
		Space:                space,
		Role:                 "synthesis",
		SourceCandidates:     candidates,
		FlowContext:          flowContext,
		Task:                 synthTask,
		AgentIndex:           len(candidates) + 1,
		ParentNodeID:         parentNodeID,
		DeferResolutionEvent: true,
		PrebuiltBundle:       &synthBundle,
		SkipContextReview:    true,
		Sink:                 s.sink,
		Gatekeeper:           effectiveGatekeeper,
		Emitter:              execCtx.Emitter,
	})
	if synthResult.Err == nil && s.tracker != nil && synthResult.PatchApplied {
		s.tracker.RegisterCandidate(synthResult.Candidate)
	}

	recordsWithSynth := append(append([]flows.AgentRecord(nil), execCtx.State.AgentRecords...), synthResult.Record)
	if recordsWithSynth[len(recordsWithSynth)-1].AgentID == "" {
		recordsWithSynth[len(recordsWithSynth)-1].AgentID = "synthesis"
		recordsWithSynth[len(recordsWithSynth)-1].CandidateID = synthResult.CandidateID
		recordsWithSynth[len(recordsWithSynth)-1].Instruction = synthTask.Instruction
		recordsWithSynth[len(recordsWithSynth)-1].BaseRef = baseRef
	}
	leanWithSynth := leanAgentRecords(recordsWithSynth)

	if synthResult.Err != nil || !synthResult.PatchApplied {
		errMsg := "Synthesis failed to produce a patch."
		if synthResult.Err != nil {
			errMsg = synthResult.Err.Error()
		} else if synthResult.Trace != "" {
			errMsg = synthResult.Trace
		}
		if strings.TrimSpace(recordsWithSynth[len(recordsWithSynth)-1].VerificationTrace) == "" {
			recordsWithSynth[len(recordsWithSynth)-1].VerificationTrace = errMsg
			leanWithSynth[len(leanWithSynth)-1].VerificationTrace = errMsg
		}

		outcomeParent := synthResult.GenNodeID
		if outcomeParent == uuid.Nil() {
			outcomeParent = parentNodeID
		}
		if outcomeParent != uuid.Nil() && s.diamond != nil {
			if _, outErr := s.diamond.RecordCandidateOutcome(ctx, topology.CandidateOutcomeParams{
				AgentID:      "synthesis",
				ParentNodeID: outcomeParent,
				CandidateID:  synthResult.CandidateID,
				PatchApplied: false,
				Passed:       false,
				BaseRef:      baseRef,
				Reason:       errMsg,
			}, s.sink); outErr != nil {
				return flows.StepOutcome{}, outErr
			}
		}

		roster := buildCandidateReviewOptions(candidates, execCtx.State.AgentRecords)
		if len(roster) > 0 && effectiveGatekeeper != nil {
			winner, accepted, reason, _, resolveErr := s.resolveRosterSelection(
				ctx,
				effectiveGatekeeper,
				fmt.Sprintf("Synthesis failed (%s). Select a surviving candidate branch to merge or reject all.", errMsg),
				roster,
				nil,
				candidates,
				outcomeParent,
				parentNodeID,
			)
			if resolveErr != nil {
				return flows.StepOutcome{}, resolveErr
			}

			if s.diamond != nil {
				if accepted && winner != nil {
					if err := s.diamond.LifecycleNode().CompleteWithWarning(
						ctx,
						fmt.Sprintf("Synthesis failed; accepted candidate %s.", winner.BranchRef()),
						errMsg,
						leanWithSynth,
						s.sink,
					); err != nil {
						return flows.StepOutcome{}, err
					}
				} else {
					if err := s.diamond.LifecycleNode().Fail(ctx, "Synthesis failed and no candidate was accepted.", errMsg, leanWithSynth, s.sink); err != nil {
						return flows.StepOutcome{}, err
					}
				}
			}

			return flows.StepOutcome{
				StepID:       directive.StepID,
				Text:         reason,
				AgentRecords: recordsWithSynth,
				Synthesized:  winner,
				Resolved:     true,
			}, nil
		}

		if s.diamond != nil {
			if failErr := s.diamond.LifecycleNode().Fail(ctx, "Synthesis failed: "+errMsg, errMsg, leanWithSynth, s.sink); failErr != nil && s.logger != nil {
				s.logger.ErrorContext(ctx, "failed recording synthesis failure state", "error", failErr)
			}
		}
		if synthResult.Err != nil {
			return flows.StepOutcome{}, fmt.Errorf("synthesis execution failed: %w", synthResult.Err)
		}
		return flows.StepOutcome{
			StepID:       directive.StepID,
			AgentRecords: recordsWithSynth,
			Resolved:     true,
		}, nil
	}

	outcomeNodeID := synthResult.GenNodeID
	if s.diamond != nil {
		recordedOutcomeID, outErr := s.diamond.RecordCandidateOutcome(ctx, topology.CandidateOutcomeParams{
			AgentID:      "synthesis",
			ParentNodeID: synthResult.GenNodeID,
			CandidateID:  synthResult.CandidateID,
			PatchApplied: synthResult.PatchApplied,
			Passed:       synthResult.Passed,
			BaseRef:      synthResult.Record.BaseRef,
			TargetRef:    synthResult.Record.TargetRef,
			Files:        synthResult.Record.Files,
			Reason:       synthResult.Trace,
		}, s.sink)
		if outErr != nil {
			return flows.StepOutcome{}, outErr
		}
		outcomeNodeID = recordedOutcomeID
		synthResult.Candidate.LeafNodeID = recordedOutcomeID
	}

	mergeReasoning := extractSynthesisReasoning(synthResult.RawPayload)
	renderedReviewPrompt := synthesisReviewPromptTmpl
	if tmpl, parseErr := template.New("synthesis_review").Parse(synthesisReviewPromptTmpl); parseErr == nil {
		var buf bytes.Buffer
		reviewView := synthesisReviewView{
			CandidateID: synthResult.Candidate.BranchRef(),
			Passed:      synthResult.Passed,
			Trace:       synthResult.Trace,
			Diff:        synthResult.Diff,
			Reasoning:   mergeReasoning,
		}
		if execErr := tmpl.Execute(&buf, reviewView); execErr == nil {
			renderedReviewPrompt = buf.String()
		} else if s.logger != nil {
			s.logger.WarnContext(ctx, "failed executing synthesis_review_prompt template", "error", execErr)
		}
	} else if s.logger != nil {
		s.logger.WarnContext(ctx, "failed parsing synthesis_review_prompt template", "error", parseErr)
	}

	// Only stream parent synthesis review onto main when resolving directly onto a conversation branch (not an internal Epic staging branch)
	var reviewNodeID uuid.UUID
	isInternalStaging := strings.HasPrefix(baseRef, "candidate/epic-stage-")
	if !isInternalStaging {
		var reviewErr error
		reviewNodeID, _, reviewErr = ExecuteParentMilestoneSummary(ctx, s.bundleAssembler, s.turnExecutor, ParentMilestoneSummaryRequest{
			ParentAddress:  chatSession,
			ParentNodeID:   parentNodeID,
			CatalystNodeID: outcomeNodeID,
			RecipeRole:     "synthesis_review",
			ThinkStateName: activeThinkState,
			Space:          space,
			Provenance:     prov,
			ContextDigest:  originalContext,
			Prompt:         renderedReviewPrompt,
			Sink:           s.sink,
			Gatekeeper:     effectiveGatekeeper,
			Emitter:        execCtx.Emitter,
		})
		if reviewErr != nil {
			return flows.StepOutcome{}, fmt.Errorf("executing parent subgraph synthesis review: %w", reviewErr)
		}
	}

	candidateID := synthResult.CandidateID
	verified := synthResult.Passed
	verifyTrace := synthResult.Trace

	accepted := false
	resolutionReason := "Synthesis verification passed."
	if !verified {
		resolutionReason = verifyTrace
	}
	var userDecisionNodeContent string
	winnerCand := &synthResult.Candidate

	autoAccept := directive.AutoAccept || execCtx.State.AutoAccept
	if verified && autoAccept {
		accepted = true
		resolutionReason = "Auto-accepted by Refine strategy"
		if s.tracker != nil {
			if err := s.tracker.ResolveCandidate(ctx, candidateID, true, resolutionReason); err != nil {
				return flows.StepOutcome{}, fmt.Errorf("auto-accepting synthesized candidate: %w", err)
			}
			if finErr := s.tracker.Finalize(ctx, "Superseded by synthesis"); finErr != nil {
				return flows.StepOutcome{}, fmt.Errorf("finalizing superseded worker candidates: %w", finErr)
			}
		}
		if s.diamond != nil {
			resNodeID, err := s.diamond.RecordCandidateResolution(ctx, "synthesis", outcomeNodeID, candidateID, true, resolutionReason, s.sink)
			if err != nil {
				return flows.StepOutcome{}, err
			}
			synthResult.Candidate.LeafNodeID = resNodeID
		}
	} else if effectiveGatekeeper != nil {
		roster := buildCandidateReviewOptions(append([]flows.Candidate{synthResult.Candidate}, candidates...), recordsWithSynth)
		prompt := "Review the synthesized candidate branch or select a worker candidate instead."
		if !verified {
			prompt = "Synthesis failed verification. Accept the synthesized branch anyway, select a worker candidate instead, or reject all."
		}
		var resolveErr error
		winnerCand, accepted, resolutionReason, userDecisionNodeContent, resolveErr = s.resolveRosterSelection(
			ctx,
			effectiveGatekeeper,
			prompt,
			roster,
			&synthResult.Candidate,
			candidates,
			outcomeNodeID,
			reviewNodeID,
		)
		if resolveErr != nil {
			return flows.StepOutcome{}, resolveErr
		}
	}

	if !isInternalStaging && userDecisionNodeContent != "" && s.broadcaster != nil {
		decisionEvent := thinkgraph.NewEvent(thinkgraph.EventPrompt, userDecisionNodeContent)
		if reviewNodeID != uuid.Nil() {
			decisionEvent.Edges = map[string]string{"parent_id": reviewNodeID.String()}
		}

		if err := s.broadcaster.AppendAndStream(ctx, chatSession, decisionEvent, s.sink); err != nil {
			return flows.StepOutcome{}, fmt.Errorf("appending user decision node to parent subgraph: %w", err)
		}
	}

	flowSummary := "Refined solution synthesized and accepted."
	if accepted {
		if winnerCand != nil && winnerCand.ID != synthResult.Candidate.ID {
			flowSummary = fmt.Sprintf("Synthesis rejected; accepted candidate %s.", winnerCand.BranchRef())
			if s.diamond != nil {
				if err := s.diamond.LifecycleNode().CompleteWithWarning(ctx, flowSummary, verifyTrace, leanWithSynth, s.sink); err != nil {
					return flows.StepOutcome{}, err
				}
			}
		} else if !verified {
			flowSummary = "Refined solution accepted despite verification failure."
			if s.diamond != nil {
				if err := s.diamond.LifecycleNode().CompleteWithWarning(ctx, flowSummary, verifyTrace, leanWithSynth, s.sink); err != nil {
					return flows.StepOutcome{}, err
				}
			}
		} else if s.diamond != nil {
			if err := s.diamond.LifecycleNode().Complete(ctx, flowSummary, leanWithSynth, s.sink); err != nil {
				return flows.StepOutcome{}, err
			}
		}
	} else if !verified {
		flowSummary = "Synthesis verification failed and no candidate was accepted."
		if s.diamond != nil {
			if err := s.diamond.LifecycleNode().Fail(ctx, flowSummary, verifyTrace, leanWithSynth, s.sink); err != nil {
				return flows.StepOutcome{}, err
			}
		}
	} else {
		flowSummary = "Refined solution rejected: " + resolutionReason
		if s.diamond != nil {
			if err := s.diamond.LifecycleNode().Complete(ctx, flowSummary, leanWithSynth, s.sink); err != nil {
				return flows.StepOutcome{}, err
			}
		}
	}

	if execCtx.Emitter != nil {
		execCtx.Emitter.Emit("manager", telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "flow_complete",
			Timestamp: time.Now(),
			Message:   flowSummary,
		})
	}

	var outSynth *flows.Candidate
	if accepted && winnerCand != nil {
		cp := *winnerCand
		outSynth = &cp
	}

	return flows.StepOutcome{
		StepID:       directive.StepID,
		Text:         flowSummary,
		AgentRecords: recordsWithSynth,
		Synthesized:  outSynth,
		Resolved:     true,
	}, nil
}
