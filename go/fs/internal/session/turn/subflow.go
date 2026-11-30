package turn

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// epicFinalResolutionFlow drives the terminal Epic gate ([Manual Review] [Assisted Review]
// [Adversarial Audit] [Refine] [Cancel]) against the parent baseBranch (e.g., "main") after
// all Epic waves have been staged and squashed into a single deliverable candidate branch.
type epicFinalResolutionFlow struct {
	candID               string
	summary              string
	contextDigest        string
	assistedReviewPrompt string
}

func (f *epicFinalResolutionFlow) Name() string  { return "EpicFinalResolutionFlow" }
func (f *epicFinalResolutionFlow) MaxSteps() int { return 10 }

func (f *epicFinalResolutionFlow) activeCandidateID(state flows.FlowState) string {
	if len(state.Candidates) > 0 && strings.TrimSpace(state.Candidates[0].ID) != "" {
		return state.Candidates[0].ID
	}
	return f.candID
}

func (f *epicFinalResolutionFlow) Next(state flows.FlowState) flows.FlowDirective {
	activeCandID := f.activeCandidateID(state)

	if state.AutoChallengeBeforeReview && !state.ChallengeDone && state.UserStrategy == "" {
		return flows.FlowDirective{
			StepID: "epic_auto_challenge",
			Action: flows.ActionChallenge,
			Challenge: &flows.ChallengeSpec{
				CandidateID: activeCandID,
				Retention:   state.ChallengeRetention,
			},
		}
	}

	if state.UserStrategy == "" {
		return flows.FlowDirective{
			StepID: "epic_final_strategy",
			Action: flows.ActionRequestStrategy,
		}
	}

	switch state.UserStrategy {
	case flows.StrategyChallenge:
		if !state.ChallengeDone {
			return flows.FlowDirective{
				StepID: "epic_final_challenge",
				Action: flows.ActionChallenge,
				Challenge: &flows.ChallengeSpec{
					CandidateID: activeCandID,
					Retention:   state.ChallengeRetention,
				},
			}
		}
		return flows.FlowDirective{
			StepID: "epic_final_strategy_post_challenge",
			Action: flows.ActionRequestStrategy,
		}

	case flows.StrategySkip:
		if !state.ResolutionDone {
			return flows.FlowDirective{
				StepID: "epic_final_cancel",
				Action: flows.ActionResolve,
				Resolution: &flows.ResolutionSpec{
					CandidateIDs: []string{activeCandID},
					Accept:       false,
					Reason:       "Epic cancelled at final review",
					FinalizeRest: true,
				},
			}
		}
		return flows.FlowDirective{
			Action:  flows.ActionFinish,
			Summary: "Epic cancelled; base branch left untouched.",
		}

	case flows.StrategyReview:
		if !state.CompletedSteps["epic_assisted_review"] {
			return flows.FlowDirective{
				StepID: "epic_assisted_review",
				Action: flows.ActionRunLLM,
				Cognition: &flows.CognitionSpec{
					Role:               "milestone_summary",
					Prompt:             f.assistedReviewPrompt,
					ContextDigest:      f.contextDigest,
					TargetSubGraph:     "parent",
					ParentNodeID:       state.LastOptionsNodeID,
					AnticipateResponse: true,
					AllowTools:         false,
				},
			}
		}
		if !state.ResolutionDone {
			return flows.FlowDirective{
				StepID: "epic_final_manual",
				Action: flows.ActionManualReview,
			}
		}
		return flows.FlowDirective{
			Action:  flows.ActionFinish,
			Summary: f.summary,
		}

	case flows.StrategyManual:
		if !state.ResolutionDone {
			return flows.FlowDirective{
				StepID: "epic_final_manual",
				Action: flows.ActionManualReview,
			}
		}
		return flows.FlowDirective{
			Action:  flows.ActionFinish,
			Summary: f.summary,
		}

	case flows.StrategyRefine:
		if !state.ResolutionDone && !state.SynthesisDone && !state.Aborted {
			return flows.FlowDirective{
				StepID:     "epic_final_refine",
				Action:     flows.ActionSynthesize,
				AutoAccept: state.AutoAccept,
			}
		}
		summary := f.summary
		if state.LastStep != nil && strings.TrimSpace(state.LastStep.Text) != "" {
			summary = state.LastStep.Text
		}
		return flows.FlowDirective{
			Action:  flows.ActionFinish,
			Summary: summary,
		}

	default:
		return flows.FlowDirective{
			Action:  flows.ActionFinish,
			Summary: f.summary,
		}
	}
}

// SubFlowStep executes ActionSubFlow directives by spinning up an isolated flow-<uuid> or epic-<uuid> SubGraph,
// CandidateTracker, and DiamondObserver. For PrefixEpic sub-flows, it forks an isolated staging branch
// ("candidate/epic-stage-<uuid>") so waves never auto-merge onto main until final user sign-off.
type SubFlowStep struct {
	logger        *slog.Logger
	session       SessionState
	service       *thinkspace.Service
	sink          EventSink
	runnerFactory RunnerFactory
}

func NewSubFlowStep(
	logger *slog.Logger,
	session SessionState,
	service *thinkspace.Service,
	sink EventSink,
	runnerFactory RunnerFactory,
) *SubFlowStep {
	return &SubFlowStep{
		logger:        logger,
		session:       session,
		service:       service,
		sink:          sink,
		runnerFactory: runnerFactory,
	}
}

func (s *SubFlowStep) Action() flows.FlowAction {
	return flows.ActionSubFlow
}

func (s *SubFlowStep) squashStagingIntoDeliverableCandidate(
	ctx context.Context,
	parentAddr *thinkgraph.ChatAddress,
	mainBranch string,
	stagingCandID string,
	finalCandID string,
	commitMsg string,
) (flows.Candidate, flows.AgentRecord, bool, error) {
	if s.service == nil || parentAddr == nil {
		return flows.Candidate{}, flows.AgentRecord{}, false, nil
	}

	rawDiff, diffErr := s.service.ReadCandidateOnBranch(ctx, parentAddr, mainBranch, stagingCandID)
	if diffErr != nil || strings.TrimSpace(rawDiff) == "" {
		return flows.Candidate{}, flows.AgentRecord{}, false, nil
	}

	fileRefs := workbench.SummarizeUnifiedDiff(rawDiff)
	if len(fileRefs) == 0 {
		return flows.Candidate{}, flows.AgentRecord{}, false, nil
	}

	// 1. Capture all non-deleted staged file contents before retiring the staging branch
	stagingBranch := "candidate/" + stagingCandID
	explorer := s.service.Explorer(parentAddr.ProjectID)
	liveReader := s.service.WorkbenchReader(parentAddr)
	stagedContents := make(map[string][]byte, len(fileRefs))
	filesMap := make(map[string]string, len(fileRefs))

	for _, ref := range fileRefs {
		if ref.Status == "deleted" {
			continue
		}
		var contentBytes []byte
		var readOK bool
		if explorer != nil {
			if preview, inspErr := explorer.InspectFile(ctx, mainBranch, stagingBranch, ref.Path); inspErr == nil && !preview.IsBinary {
				contentBytes = []byte(preview.Content)
				readOK = true
			}
		}
		if !readOK && liveReader != nil {
			if raw, readErr := liveReader.ReadFile(ctx, ref.Path); readErr == nil {
				contentBytes = raw
				readOK = true
			}
		}
		if !readOK {
			return flows.Candidate{}, flows.AgentRecord{}, false, fmt.Errorf("reading staged file %s from %s", ref.Path, stagingBranch)
		}
		stagedContents[ref.Path] = contentBytes
		filesMap[ref.Path] = string(contentBytes)
	}

	// 2. Restore live worktree back to mainBranch and archive temporary staging branch
	if err := s.service.CleanupCandidateOnBranch(ctx, parentAddr, mainBranch, stagingCandID, "Squashed into "+finalCandID); err != nil {
		return flows.Candidate{}, flows.AgentRecord{}, false, fmt.Errorf("cleaning up epic staging branch: %w", err)
	}

	// 3. Spawn single squashed candidate sandbox directly off mainBranch
	sandbox, err := s.service.SpawnSandboxOnBranch(ctx, parentAddr.ChatID, mainBranch, finalCandID)
	if err != nil {
		return flows.Candidate{}, flows.AgentRecord{}, false, fmt.Errorf("spawning final epic squash sandbox: %w", err)
	}
	if sandbox == nil {
		return flows.Candidate{}, flows.AgentRecord{}, false, nil
	}
	defer func() {
		_ = sandbox.TearDown(ctx)
	}()

	for _, ref := range fileRefs {
		if ref.Status == "deleted" {
			for _, delPath := range []string{ref.Path, ref.OldPath} {
				if delPath != "" {
					if full := sandbox.ResolvePath(delPath); full != "" {
						_ = os.Remove(full)
					}
				}
			}
			continue
		}
		if ref.Status == "renamed" && ref.OldPath != "" && ref.OldPath != ref.Path {
			if oldFull := sandbox.ResolvePath(ref.OldPath); oldFull != "" {
				_ = os.Remove(oldFull)
			}
		}
		if err := sandbox.WriteFile(ctx, ref.Path, stagedContents[ref.Path]); err != nil {
			return flows.Candidate{}, flows.AgentRecord{}, false, fmt.Errorf("writing squashed file %s: %w", ref.Path, err)
		}
	}

	if strings.TrimSpace(commitMsg) == "" {
		commitMsg = "feat(epic): staged epic implementation"
	}
	if err := sandbox.ApplyDraft(ctx, commitMsg); err != nil {
		return flows.Candidate{}, flows.AgentRecord{}, false, fmt.Errorf("committing squashed epic candidate: %w", err)
	}
	if err := sandbox.DeliverForReview(ctx); err != nil {
		return flows.Candidate{}, flows.AgentRecord{}, false, fmt.Errorf("delivering squashed epic candidate: %w", err)
	}

	squashedDiff := rawDiff
	squashedRefs := fileRefs
	if freshDiff, freshErr := s.service.ReadCandidateOnBranch(ctx, parentAddr, mainBranch, finalCandID); freshErr == nil && strings.TrimSpace(freshDiff) != "" {
		squashedDiff = freshDiff
		squashedRefs = workbench.SummarizeUnifiedDiff(freshDiff)
	}

	cand := flows.Candidate{
		ID:          finalCandID,
		AgentID:     "epic",
		Passed:      true,
		Diff:        squashedDiff,
		Files:       filesMap,
		RawPayload:  commitMsg,
		Instruction: commitMsg,
	}
	rec := flows.AgentRecord{
		AgentID:     "epic",
		CandidateID: finalCandID,
		Passed:      true,
		Instruction: commitMsg,
		StateDelta:  squashedDiff,
		BaseRef:     mainBranch,
		TargetRef:   "candidate/" + finalCandID,
		Files:       squashedRefs,
	}
	return cand, rec, true, nil
}

func (s *SubFlowStep) Execute(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
	if directive.SubFlow == nil {
		return flows.StepOutcome{}, fmt.Errorf("sub-flow directive has nil SubFlow")
	}
	if s.runnerFactory == nil {
		return flows.StepOutcome{}, fmt.Errorf("sub-flow runner factory is nil")
	}

	parentAddr := execCtx.ParentAddress
	flowID := uuid.NewV7()

	prefix := directive.SubGraphPrefix
	if prefix == "" {
		prefix = thinkgraph.PrefixFlow
	}
	flowName := thinkgraph.FlowSubGraphName(flowID)
	if prefix == thinkgraph.PrefixEpic {
		flowName = thinkgraph.EpicSubGraphName(flowID)
	}

	flowAddress := &thinkgraph.ChatAddress{
		ProjectID: parentAddr.ProjectID,
		ChatID:    parentAddr.ChatID,
		SubGraph: thinkgraph.SubGraph{
			GraphID: thinkgraph.GraphID{Prefix: prefix, UUID: flowID},
			Name:    flowName,
		},
	}

	summary := strings.TrimSpace(directive.Summary)
	if summary == "" {
		summary = execCtx.FlowContext.FlowSummary
	}
	if summary == "" && directive.SubFlowState != nil {
		summary = fmt.Sprintf("Executing %d sub-agent tasks", len(directive.SubFlowState.InitialTasks))
	}

	subFlowCtx := execCtx.FlowContext
	subFlowCtx.FlowID = flowName
	subFlowCtx.SpaceID = parentAddr.ProjectID
	subFlowCtx.FlowSummary = summary

	parentBaseBranch := strings.TrimSpace(execCtx.BaseBranch)
	if parentBaseBranch == "" && s.service != nil {
		parentBaseBranch = s.service.DefaultBranch()
	}
	if parentBaseBranch == "" {
		parentBaseBranch = workbench.DefaultBaseBranch
	}

	isEpic := prefix == thinkgraph.PrefixEpic
	isNestedInsideSubGraph := !isEpic && execCtx.FlowAddress != nil

	// Anchor nested sub-flow lifecycle nodes inside the enclosing Epic subgraph rather than polluting main
	diamondParentAddr := parentAddr
	if isNestedInsideSubGraph {
		diamondParentAddr = execCtx.FlowAddress
	}

	turnID := execCtx.TurnID
	if mgrStep, ok := execCtx.State.StepOutputs["manager"]; ok && mgrStep.NodeID != uuid.Nil() {
		turnID = mgrStep.NodeID
	} else if directive.SubFlowState != nil && len(directive.SubFlowState.InitialTasks) > 0 && len(directive.SubFlowState.InitialTasks[0].ParentNodeIDs) > 0 {
		if predID := directive.SubFlowState.InitialTasks[0].ParentNodeIDs[0]; predID != uuid.Nil() {
			turnID = predID
		}
	}

	broadcaster := topology.NewBroadcasterFromService(s.logger, s.service)
	diamond := topology.NewDiamondObserver(s.logger, broadcaster, diamondParentAddr, flowAddress, flowID)
	diamond.SetStreamer(s.sink)

	defer func() {
		if s.session != nil {
			s.session.EvictSubGraph(flowName)
		}
	}()

	// Standard (non-Epic) SubFlow execution (e.g., FanOutFlow or competitive Epic WorkPackage sub-flow)
	if !isEpic {
		tracker := NewCandidateTrackerOnBranch(s.service, parentAddr, parentBaseBranch)
		defer func() {
			if finalizeErr := tracker.Finalize(ctx, "Superseded by synthesis"); finalizeErr != nil && s.logger != nil {
				s.logger.ErrorContext(ctx, "failed to finalize candidate tracker after sub-flow", "error", finalizeErr)
			}
		}()

		subExec := &flows.ExecutionContext{
			ParentAddress:       parentAddr,
			FlowAddress:         flowAddress,
			BaseBranch:          parentBaseBranch,
			TurnID:              turnID,
			CatalystID:          execCtx.CatalystID,
			FlowContext:         subFlowCtx,
			Emitter:             execCtx.Emitter,
			EmitLifecycle:       !isNestedInsideSubGraph,
			DeferLifecycleStart: true,
		}

		subState := execCtx.State
		if directive.SubFlowState != nil {
			subState = *directive.SubFlowState
		}
		if isNestedInsideSubGraph {
			// Never run final-gate adversarial testing on intermediate Epic work-package sub-flows
			subState.AutoChallengeBeforeReview = false
		}

		childRunner := s.runnerFactory(parentAddr, flowAddress, tracker, diamond)
		res, err := childRunner.Run(ctx, directive.SubFlow, subExec, subState)
		if err != nil {
			return flows.StepOutcome{}, err
		}

		return flows.StepOutcome{
			StepID:       directive.StepID,
			Text:         res.Summary,
			SubFlowID:    flowName,
			Candidates:   res.State.Candidates,
			AgentRecords: res.State.AgentRecords,
			JoinNodeID:   res.State.LastJoinNodeID,
			OptionsID:    res.State.LastOptionsNodeID,
			Strategy:     res.State.UserStrategy,
			AutoAccept:   res.State.AutoAccept,
			Approved:     res.State.PlanApproved,
			Reason:       res.State.ApprovalReason,
			Synthesized:  res.State.Synthesized,
			Resolved:     res.State.ResolutionDone,
			Aborted:      res.State.Aborted,
		}, nil
	}

	// Epic / GuidedEpic Execution:
	// 1. Emit immediate "Preparing Epic..." lifecycle card on main before planner runs.
	if err := diamond.StartFlow(ctx, turnID, subFlowCtx, s.sink); err != nil {
		return flows.StepOutcome{}, fmt.Errorf("starting epic lifecycle card: %w", err)
	}
	_ = diamond.LifecycleNode().SetRunning(ctx, "Preparing Epic blueprint...", nil, s.sink)

	// 2. Fork isolated Epic staging branch ("candidate/epic-stage-<uuid>") from parentBaseBranch ("main").
	stagingCandID := "epic-stage-" + flowID.String()
	stagingBranch := "candidate/" + stagingCandID
	stagingCleanedUp := false

	if s.service != nil {
		if err := s.service.EnsureWorkbenchBranch(ctx, stagingBranch); err != nil {
			_ = diamond.LifecycleNode().Fail(ctx, "Failed creating Epic staging branch.", err.Error(), nil, s.sink)
			return flows.StepOutcome{}, fmt.Errorf("initializing epic staging branch %s: %w", stagingBranch, err)
		}
	}

	waveTracker := NewCandidateTrackerOnBranch(s.service, parentAddr, stagingBranch)
	defer func() {
		if finalizeErr := waveTracker.Finalize(ctx, "Epic wave finalized"); finalizeErr != nil && s.logger != nil {
			s.logger.ErrorContext(ctx, "failed finalizing epic wave tracker", "error", finalizeErr)
		}
		if !stagingCleanedUp && s.service != nil {
			_ = s.service.CleanupCandidateOnBranch(ctx, parentAddr, parentBaseBranch, stagingCandID, "Epic exited without squash")
		}
	}()

	diamond.SetSuppressCompletion(true)

	subExec := &flows.ExecutionContext{
		ParentAddress:       parentAddr,
		FlowAddress:         flowAddress,
		BaseBranch:          stagingBranch,
		TurnID:              turnID,
		CatalystID:          execCtx.CatalystID,
		FlowContext:         subFlowCtx,
		Emitter:             execCtx.Emitter,
		EmitLifecycle:       true,
		DeferLifecycleStart: true,
	}

	subState := execCtx.State
	if directive.SubFlowState != nil {
		subState = *directive.SubFlowState
	}
	subState.DeferFinalSignOff = true

	waveRunner := s.runnerFactory(parentAddr, flowAddress, waveTracker, diamond)
	res, err := waveRunner.Run(ctx, directive.SubFlow, subExec, subState)
	if err != nil {
		return flows.StepOutcome{}, err
	}

	diamond.SetSuppressCompletion(false)

	wasRejectedOrStopped := (res.State.PlanApproved != nil && !*res.State.PlanApproved) ||
		(res.State.PhaseDecision != nil && res.State.PhaseDecision.Action == flows.PhaseGateStop) ||
		res.State.Aborted

	if wasRejectedOrStopped {
		if s.service != nil {
			_ = s.service.CleanupCandidateOnBranch(ctx, parentAddr, parentBaseBranch, stagingCandID, res.Summary)
			stagingCleanedUp = true
		}
		_ = diamond.LifecycleNode().Complete(ctx, res.Summary, leanAgentRecords(res.State.AgentRecords), s.sink)
		return flows.StepOutcome{
			StepID:   directive.StepID,
			Text:     res.Summary,
			Approved: res.State.PlanApproved,
			Reason:   res.State.ApprovalReason,
			Aborted:  res.State.Aborted,
		}, nil
	}

	// 3. Squash all completed waves from stagingBranch into a single deliverable candidate on parentBaseBranch ("main")
	finalCandID := fmt.Sprintf("%s-%s-final", parentAddr.ChatID, flowName)
	commitTitle := summary
	if res.State.EpicPlan != nil && strings.TrimSpace(res.State.EpicPlan.Goal) != "" {
		commitTitle = fmt.Sprintf("feat(epic): %s", strings.TrimSpace(res.State.EpicPlan.Goal))
	}

	squashedCand, squashedRec, hasStagedChanges, squashErr := s.squashStagingIntoDeliverableCandidate(
		ctx,
		parentAddr,
		parentBaseBranch,
		stagingCandID,
		finalCandID,
		commitTitle,
	)
	if squashErr != nil {
		_ = diamond.LifecycleNode().Fail(ctx, "Failed preparing final Epic candidate.", squashErr.Error(), nil, s.sink)
		return flows.StepOutcome{}, squashErr
	}
	if hasStagedChanges {
		stagingCleanedUp = true
	} else {
		if s.service != nil {
			_ = s.service.CleanupCandidateOnBranch(ctx, parentAddr, parentBaseBranch, stagingCandID, "No net file changes")
			stagingCleanedUp = true
		}
		_ = diamond.LifecycleNode().Complete(ctx, res.Summary, leanAgentRecords(res.State.AgentRecords), s.sink)
		return flows.StepOutcome{
			StepID:       directive.StepID,
			Text:         res.Summary,
			Candidates:   res.State.Candidates,
			AgentRecords: res.State.AgentRecords,
			Approved:     res.State.PlanApproved,
			Reason:       res.State.ApprovalReason,
			Resolved:     true,
		}, nil
	}

	// 4. Run Final Epic Resolution against parentBaseBranch ("main")
	outcomeNodeID, outErr := diamond.RecordCandidateOutcome(ctx, topology.CandidateOutcomeParams{
		AgentID:      "epic",
		ParentNodeID: res.State.PlanNodeID,
		CandidateID:  squashedCand.ID,
		PatchApplied: true,
		Passed:       true,
		BaseRef:      parentBaseBranch,
		TargetRef:    squashedRec.TargetRef,
		Files:        squashedRec.Files,
		Reason:       res.Summary,
	}, s.sink)
	if outErr != nil {
		return flows.StepOutcome{}, outErr
	}
	squashedCand.LeafNodeID = outcomeNodeID

	leanFinalRecords := leanAgentRecords([]flows.AgentRecord{squashedRec})
	joinID, joinErr := diamond.JoinBranches(
		ctx,
		fmt.Sprintf("Epic staged on %s (%d file(s) changed); awaiting final resolution.", squashedCand.BranchRef(), len(squashedRec.Files)),
		flows.FlowExecutionState{
			Status:   flows.FlowStatusCompleted,
			Summary:  res.Summary,
			Agents:   leanFinalRecords,
			EpicPlan: res.State.EpicPlan,
		},
		[]string{outcomeNodeID.String()},
		s.sink,
	)
	if joinErr != nil {
		return flows.StepOutcome{}, joinErr
	}

	_ = diamond.LifecycleNode().SetRunning(
		ctx,
		fmt.Sprintf("All waves verified on %s — choose Manual Review, Assisted Review, Refine, or Cancel.", squashedCand.BranchRef()),
		leanFinalRecords,
		s.sink,
	)

	mainTracker := NewCandidateTrackerOnBranch(s.service, parentAddr, parentBaseBranch)
	mainTracker.RegisterCandidate(squashedCand)
	defer func() {
		_ = mainTracker.Finalize(ctx, "Epic final resolution finalized")
	}()

	var allTargets []string
	for _, ref := range squashedRec.Files {
		if ref.Status != "deleted" && ref.Path != "" {
			allTargets = append(allTargets, ref.Path)
		}
	}
	var epicDigest string
	if res.State.EpicPlan != nil {
		epicDigest = res.State.EpicPlan.WorkerContextDigest()
	}

	assistedPrompt := fmt.Sprintf(
		"Provide a concise architectural review of the completed Epic (%s) staged on `%s` (%d file(s) changed) so the user can decide whether to merge onto `%s`.",
		commitTitle,
		squashedCand.BranchRef(),
		len(squashedRec.Files),
		parentBaseBranch,
	)

	finalFlow := &epicFinalResolutionFlow{
		candID:               squashedCand.ID,
		summary:              res.Summary,
		contextDigest:        epicDigest,
		assistedReviewPrompt: assistedPrompt,
	}

	finalExec := &flows.ExecutionContext{
		ParentAddress: parentAddr,
		FlowAddress:   flowAddress,
		BaseBranch:    parentBaseBranch,
		TurnID:        turnID,
		CatalystID:    execCtx.CatalystID,
		FlowContext:   subFlowCtx,
		Emitter:       execCtx.Emitter,
		EmitLifecycle: false,
	}

	finalInitialState := flows.FlowState{
		Prompt:                    subState.Prompt,
		AutoChallengeBeforeReview: execCtx.State.AutoChallengeBeforeReview || subState.AutoChallengeBeforeReview,
		ChallengeRetention:        subState.ChallengeRetention,
		InitialTasks:              []flows.SubAgentTask{{AgentID: "epic", ContextDigest: epicDigest, TargetFiles: allTargets}},
		Candidates:                []flows.Candidate{squashedCand},
		AgentRecords:              []flows.AgentRecord{squashedRec},
		LastJoinNodeID:            joinID,
		EpicPlan:                  res.State.EpicPlan,
	}
	if finalInitialState.ChallengeRetention == "" {
		finalInitialState.ChallengeRetention = execCtx.State.ChallengeRetention
	}

	mainRunner := s.runnerFactory(parentAddr, flowAddress, mainTracker, diamond)
	finalRes, finalErr := mainRunner.Run(ctx, finalFlow, finalExec, finalInitialState)
	if finalErr != nil {
		return flows.StepOutcome{}, finalErr
	}

	if finalRes.State.UserStrategy == flows.StrategySkip {
		_ = diamond.LifecycleNode().Complete(ctx, finalRes.Summary, leanFinalRecords, s.sink)
	}

	return flows.StepOutcome{
		StepID:       directive.StepID,
		Text:         finalRes.Summary,
		SubFlowID:    flowName,
		Candidates:   finalRes.State.Candidates,
		AgentRecords: finalRes.State.AgentRecords,
		JoinNodeID:   joinID,
		OptionsID:    finalRes.State.LastOptionsNodeID,
		Strategy:     finalRes.State.UserStrategy,
		AutoAccept:   finalRes.State.AutoAccept,
		Approved:     finalRes.State.PlanApproved,
		Reason:       finalRes.State.ApprovalReason,
		Synthesized:  finalRes.State.Synthesized,
		Resolved:     finalRes.State.ResolutionDone,
		Aborted:      finalRes.State.Aborted,
	}, nil
}
