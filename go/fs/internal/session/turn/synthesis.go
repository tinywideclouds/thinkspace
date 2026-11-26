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
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

// SynthesisStep executes ActionSynthesize directives, merging candidate proposals via SubAgentRunner,
// running the Manager review turn on the parent SubGraph, and resolving the synthesized candidate.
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
		for _, cand := range candidates {
			if cand.Diff == "" && s.service != nil {
				if readDiff, diffErr := s.service.ReadCandidate(ctx, chatSession, cand.ID); diffErr == nil {
					cand.Diff = readDiff
				} else if s.logger != nil {
					s.logger.WarnContext(ctx, "failed reading candidate diff for synthesis", "candidate", cand.ID, "error", diffErr)
				}
			}

			statusBadge := "PASSED"
			if !cand.Passed {
				statusBadge = "VERIFICATION FAILED"
			}
			fmt.Fprintf(&digestBuilder, "\n### Candidate `%s` (`%s` — %s)\n", cand.AgentID, cand.BranchRef(), statusBadge)
			if !cand.Passed && strings.TrimSpace(cand.Trace) != "" {
				fmt.Fprintf(&digestBuilder, "Verification Trace:\n```\n%s\n```\n", strings.TrimSpace(cand.Trace))
			}
			digestBuilder.WriteString(ProjectCandidateForSpace(ctx, space, cand))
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

	flowContext := flows.FlowContext{
		FlowID:         flowName,
		SpaceID:        chatSession.ProjectID,
		BaseAgentRules: space.Config().WorkerSystemPrompt(),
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
		ThinkState:       activeThinkState,
		ConfigScope:      string(prov.Scope),
		ConfigRawYAML:    prov.RawYAML,
		DroppedFilePaths: droppedFiles,
	})

	synthResult := s.runner.Run(synthCtx, SubAgentRunRequest{
		ChatSession:          chatSession,
		FlowAddress:          execCtx.FlowAddress,
		Space:                space,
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

	baseRef := "main"
	if s.service != nil {
		baseRef = s.service.DefaultBranch()
	}

	if synthResult.Err != nil || !synthResult.PatchApplied {
		errMsg := "Synthesis failed to produce a patch."
		if synthResult.Err != nil {
			errMsg = synthResult.Err.Error()
		} else if synthResult.Trace != "" {
			errMsg = synthResult.Trace
		}

		failedSynthRecord := synthResult.Record
		if failedSynthRecord.AgentID == "" {
			failedSynthRecord = flows.AgentRecord{
				AgentID:           "synthesis",
				CandidateID:       synthResult.CandidateID,
				Passed:            false,
				Instruction:       synthTask.Instruction,
				VerificationTrace: errMsg,
				BaseRef:           baseRef,
			}
		} else if strings.TrimSpace(failedSynthRecord.VerificationTrace) == "" {
			failedSynthRecord.VerificationTrace = errMsg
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

		recordsWithSynth := append(append([]flows.AgentRecord(nil), execCtx.State.AgentRecords...), failedSynthRecord)
		leanWithSynth := leanAgentRecords(recordsWithSynth)

		if len(candidates) > 0 && effectiveGatekeeper != nil {
			acceptedCount := 0
			for _, cand := range candidates {
				accepted, userReason := effectiveGatekeeper.ReviewCandidate(cand.BranchRef())
				if accepted {
					acceptedCount++
				}
				reason := strings.TrimSpace(userReason)
				if reason == "" {
					if accepted {
						reason = "Accepted by user after synthesis failure"
					} else {
						reason = "Rejected by user after synthesis failure"
					}
				}
				if s.tracker != nil {
					if err := s.tracker.ResolveCandidate(ctx, cand.ID, accepted, reason); err != nil {
						return flows.StepOutcome{}, fmt.Errorf("resolving surviving candidate %s: %w", cand.ID, err)
					}
				}
			}

			if s.diamond != nil {
				if acceptedCount > 0 {
					if err := s.diamond.LifecycleNode().CompleteWithWarning(
						ctx,
						fmt.Sprintf("Synthesis failed; accepted %d surviving candidate(s).", acceptedCount),
						errMsg,
						leanWithSynth,
						s.sink,
					); err != nil {
						return flows.StepOutcome{}, err
					}
				} else {
					if err := s.diamond.LifecycleNode().Fail(ctx, "Synthesis failed and all surviving candidates were rejected.", errMsg, leanWithSynth, s.sink); err != nil {
						return flows.StepOutcome{}, err
					}
				}
			}
			return flows.StepOutcome{
				StepID:       directive.StepID,
				AgentRecords: recordsWithSynth,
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

	reviewBundle := s.bundleAssembler.AssembleWorkerBundle(
		ctx,
		chatSession.ProjectID,
		space,
		space.Config().ManagerSystemPrompt(),
		originalContext,
		renderedReviewPrompt,
		nil,
	)
	reviewBundle.Rules.FormattingConstraints = ""

	managerModel := space.Config().Roles.Manager.Model
	reviewNodeID := uuid.NewV7()
	reviewCtx := WithRecipeMeta(ctx, cognition.RecipeTurnMeta{
		TargetNodeID:   reviewNodeID,
		CatalystNodeID: outcomeNodeID,
		SubGraphName:   chatSession.SubGraph.Name,
		Role:           "synthesis_review",
		Model:          managerModel,
		ThinkState:     activeThinkState,
		ConfigScope:    string(prov.Scope),
		ConfigRawYAML:  prov.RawYAML,
	})
	if _, reviewErr := s.turnExecutor.Execute(reviewCtx, chatSession, reviewNodeID, parentNodeID, managerModel, true, space, reviewBundle, tools.NewRegistry(), s.sink, effectiveGatekeeper, execCtx.Emitter); reviewErr != nil {
		return flows.StepOutcome{}, fmt.Errorf("executing parent subgraph synthesis review: %w", reviewErr)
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

	autoAccept := directive.AutoAccept || execCtx.State.AutoAccept
	if verified && autoAccept {
		accepted = true
		resolutionReason = "Auto-accepted by Refine strategy"
		if s.tracker != nil {
			if err := s.tracker.ResolveCandidate(ctx, candidateID, true, resolutionReason); err != nil {
				return flows.StepOutcome{}, fmt.Errorf("auto-accepting synthesized candidate: %w", err)
			}
		}
	} else if effectiveGatekeeper != nil {
		var userReason string
		accepted, userReason = effectiveGatekeeper.ReviewCandidate(synthResult.Candidate.BranchRef())
		trimmedReason := strings.TrimSpace(userReason)

		if accepted {
			resolutionReason = trimmedReason
			if resolutionReason == "" {
				resolutionReason = "Accepted by user"
			}
			userDecisionNodeContent = fmt.Sprintf("accepted flow: %s", resolutionReason)
		} else {
			resolutionReason = trimmedReason
			if resolutionReason == "" {
				resolutionReason = "Rejected by user"
			}
			userDecisionNodeContent = fmt.Sprintf("rejected flow: %s", resolutionReason)
		}

		if s.tracker != nil {
			if err := s.tracker.ResolveCandidate(ctx, candidateID, accepted, resolutionReason); err != nil {
				return flows.StepOutcome{}, fmt.Errorf("resolving synthesized candidate: %w", err)
			}
		}
	}

	recordedResolutionReason := resolutionReason
	if !verified && strings.TrimSpace(verifyTrace) != "" && !strings.Contains(recordedResolutionReason, verifyTrace) {
		recordedResolutionReason = fmt.Sprintf("%s\n\n%s", resolutionReason, verifyTrace)
	}

	if s.diamond != nil {
		resNodeID, err := s.diamond.RecordCandidateResolution(ctx, "synthesis", outcomeNodeID, candidateID, accepted, recordedResolutionReason, s.sink)
		if err != nil {
			return flows.StepOutcome{}, err
		}
		synthResult.Candidate.LeafNodeID = resNodeID
	}

	if userDecisionNodeContent != "" && s.broadcaster != nil {
		decisionEvent := thinkgraph.NewEvent(thinkgraph.EventPrompt, userDecisionNodeContent)
		decisionEvent.Edges = map[string]string{"parent_id": reviewNodeID.String()}

		if err := s.broadcaster.AppendAndStream(ctx, chatSession, decisionEvent, s.sink); err != nil {
			return flows.StepOutcome{}, fmt.Errorf("appending user decision node to parent subgraph: %w", err)
		}
	}

	combinedRecords := append(append([]flows.AgentRecord(nil), execCtx.State.AgentRecords...), synthResult.Record)
	leanCombined := leanAgentRecords(combinedRecords)

	flowSummary := "Refined solution synthesized and accepted."
	if accepted {
		if !verified {
			flowSummary = "Refined solution accepted despite verification failure."
			if s.diamond != nil {
				if err := s.diamond.LifecycleNode().CompleteWithWarning(ctx, flowSummary, verifyTrace, leanCombined, s.sink); err != nil {
					return flows.StepOutcome{}, err
				}
			}
		} else if s.diamond != nil {
			if err := s.diamond.LifecycleNode().Complete(ctx, flowSummary, leanCombined, s.sink); err != nil {
				return flows.StepOutcome{}, err
			}
		}
	} else if !verified {
		flowSummary = "Synthesis verification failed and candidate was rejected."
		if s.diamond != nil {
			if err := s.diamond.LifecycleNode().Fail(ctx, flowSummary, verifyTrace, leanCombined, s.sink); err != nil {
				return flows.StepOutcome{}, err
			}
		}
	} else {
		flowSummary = "Refined solution rejected: " + resolutionReason
		if s.diamond != nil {
			if err := s.diamond.LifecycleNode().Complete(ctx, flowSummary, leanCombined, s.sink); err != nil {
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

	candCopy := synthResult.Candidate
	return flows.StepOutcome{
		StepID:       directive.StepID,
		Text:         flowSummary,
		AgentRecords: combinedRecords,
		Synthesized:  &candCopy,
		Resolved:     true,
	}, nil
}
