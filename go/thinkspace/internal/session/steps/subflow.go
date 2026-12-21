package steps

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

const subFlowCleanupTimeout = 15 * time.Second

// SubFlowStep executes ActionSubFlow directives by spinning up (or resuming in-place via ExistingFlowID)
// an isolated flow-<uuid> or epic-<uuid> SubGraph, candidate.CandidateTracker, and topology.DiamondObserver.
type SubFlowStep struct {
	logger        *slog.Logger
	session       SessionState
	service       *thinkspace.Service
	sink          gate.EventSink
	runnerFactory RunnerFactory
}

func NewSubFlowStep(
	logger *slog.Logger,
	session SessionState,
	service *thinkspace.Service,
	sink gate.EventSink,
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

func (s *SubFlowStep) logWarn(ctx context.Context, msg string, args ...any) {
	if s.logger != nil {
		s.logger.WarnContext(ctx, msg, args...)
	}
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
		if diffErr != nil {
			s.logWarn(ctx, "reading epic staging diff returned empty or error", "staging_candidate", stagingCandID, "error", diffErr)
		}
		return flows.Candidate{}, flows.AgentRecord{}, false, nil
	}

	fileRefs := workbench.SummarizeUnifiedDiff(rawDiff)
	if len(fileRefs) == 0 {
		return flows.Candidate{}, flows.AgentRecord{}, false, nil
	}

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

	if err := s.service.CleanupCandidateOnBranch(ctx, parentAddr, mainBranch, stagingCandID, "Squashed into "+finalCandID); err != nil {
		return flows.Candidate{}, flows.AgentRecord{}, false, fmt.Errorf("cleaning up epic staging branch: %w", err)
	}

	sandbox, err := s.service.SpawnSandboxOnBranch(ctx, parentAddr.ChatID, mainBranch, finalCandID)
	if err != nil {
		return flows.Candidate{}, flows.AgentRecord{}, false, fmt.Errorf("spawning final epic squash sandbox: %w", err)
	}
	if sandbox == nil {
		return flows.Candidate{}, flows.AgentRecord{}, false, nil
	}
	defer func() {
		tdCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), subFlowCleanupTimeout)
		defer cancel()
		if tdErr := sandbox.TearDown(tdCtx); tdErr != nil {
			s.logWarn(tdCtx, "failed tearing down epic squash sandbox", "candidate", finalCandID, "error", tdErr)
		}
	}()

	for _, ref := range fileRefs {
		if ref.Status == "deleted" {
			for _, delPath := range []string{ref.Path, ref.OldPath} {
				if delPath != "" {
					if rmErr := sandbox.RemoveFile(ctx, delPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
						s.logWarn(ctx, "failed removing deleted path in epic squash sandbox", "path", delPath, "error", rmErr)
					}
				}
			}
			continue
		}
		if ref.Status == "renamed" && ref.OldPath != "" && ref.OldPath != ref.Path {
			if rmErr := sandbox.RemoveFile(ctx, ref.OldPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				s.logWarn(ctx, "failed removing old renamed path in epic squash sandbox", "old_path", ref.OldPath, "error", rmErr)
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
	resumingExisting := directive.ExistingFlowID != uuid.Nil()
	flowID := directive.ExistingFlowID
	if !resumingExisting {
		flowID = uuid.NewV7()
	}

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
	if resumingExisting {
		diamond.MarkAlreadyStarted()
	}

	defer func() {
		if s.session != nil {
			s.session.EvictSubGraph(flowName)
		}
	}()

	if !isEpic {
		tracker := candidate.NewCandidateTrackerOnBranch(s.service, parentAddr, parentBaseBranch)
		childCompleted := false
		defer func() {
			if !childCompleted && ctx.Err() != nil {
				// Preserve live candidate/* branches on server shutdown / disconnect so OrphanRecoverer can resume review.
				return
			}
			finCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), subFlowCleanupTimeout)
			defer cancel()
			if finalizeErr := tracker.Finalize(finCtx, "Superseded by synthesis"); finalizeErr != nil && s.logger != nil {
				s.logger.ErrorContext(finCtx, "failed to finalize candidate tracker after sub-flow", "error", finalizeErr)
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
			subState.AutoChallengeBeforeReview = false
		}

		childRunner := s.runnerFactory(parentAddr, flowAddress, tracker, diamond)
		res, err := childRunner.Run(ctx, directive.SubFlow, subExec, subState)
		if err != nil {
			return flows.StepOutcome{}, err
		}
		childCompleted = true
		if res.State.Aborted {
			abortMsg := strings.TrimSpace(res.Summary)
			if abortMsg == "" {
				abortMsg = "Flow cancelled after recovery failure."
			}
			if failErr := diamond.LifecycleNode().Fail(ctx, abortMsg, res.State.ApprovalReason, candidate.LeanAgentRecords(res.State.AgentRecords), s.sink); failErr != nil {
				s.logWarn(ctx, "failed marking aborted sub-flow lifecycle node failed", "flow", flowName, "error", failErr)
			}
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

	if err := diamond.StartFlow(ctx, turnID, subFlowCtx, s.sink); err != nil {
		return flows.StepOutcome{}, fmt.Errorf("starting epic lifecycle card: %w", err)
	}
	if setErr := diamond.LifecycleNode().SetRunning(ctx, "Preparing Epic blueprint...", nil, s.sink); setErr != nil {
		s.logWarn(ctx, "failed setting initial epic lifecycle status", "flow", flowName, "error", setErr)
	}

	stagingCandID := "epic-stage-" + flowID.String()
	stagingBranch := "candidate/" + stagingCandID
	stagingCleanedUp := false

	if s.service != nil {
		if err := s.service.EnsureWorkbenchBranch(ctx, stagingBranch); err != nil {
			if failErr := diamond.LifecycleNode().Fail(ctx, "Failed creating Epic staging branch.", err.Error(), nil, s.sink); failErr != nil {
				s.logWarn(ctx, "failed recording epic staging branch failure on lifecycle node", "error", failErr)
			}
			return flows.StepOutcome{}, fmt.Errorf("initializing epic staging branch %s: %w", stagingBranch, err)
		}
	}

	waveTracker := candidate.NewCandidateTrackerOnBranch(s.service, parentAddr, stagingBranch)
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), subFlowCleanupTimeout)
		defer cancel()
		if finalizeErr := waveTracker.Finalize(cleanupCtx, "Epic wave finalized"); finalizeErr != nil && s.logger != nil {
			s.logger.ErrorContext(cleanupCtx, "failed finalizing epic wave tracker", "error", finalizeErr)
		}
		if !stagingCleanedUp && s.service != nil {
			if cleanErr := s.service.CleanupCandidateOnBranch(cleanupCtx, parentAddr, parentBaseBranch, stagingCandID, "Epic exited without squash"); cleanErr != nil {
				s.logWarn(cleanupCtx, "failed cleaning up unmerged epic staging branch on exit", "staging_candidate", stagingCandID, "error", cleanErr)
			}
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
			if cleanErr := s.service.CleanupCandidateOnBranch(ctx, parentAddr, parentBaseBranch, stagingCandID, res.Summary); cleanErr != nil {
				s.logWarn(ctx, "failed cleaning up rejected/stopped epic staging branch", "staging_candidate", stagingCandID, "error", cleanErr)
			} else {
				stagingCleanedUp = true
			}
		}
		if compErr := diamond.LifecycleNode().Complete(ctx, res.Summary, candidate.LeanAgentRecords(res.State.AgentRecords), s.sink); compErr != nil {
			s.logWarn(ctx, "failed completing epic lifecycle node after stop/reject", "error", compErr)
		}
		return flows.StepOutcome{
			StepID:   directive.StepID,
			Text:     res.Summary,
			Approved: res.State.PlanApproved,
			Reason:   res.State.ApprovalReason,
			Aborted:  res.State.Aborted,
		}, nil
	}

	emitManagerFlowStatus(
		execCtx.Emitter,
		"Assembling final Epic deliverable from staged waves...",
	)

	if finWavesErr := waveTracker.Finalize(ctx, "Staged into epic branch"); finWavesErr != nil {
		s.logWarn(ctx, "failed finalizing per-wave worker branches before epic squash", "error", finWavesErr)
	}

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
		if failErr := diamond.LifecycleNode().Fail(ctx, "Failed preparing final Epic candidate.", squashErr.Error(), nil, s.sink); failErr != nil {
			s.logWarn(ctx, "failed recording epic squash failure on lifecycle node", "error", failErr)
		}
		return flows.StepOutcome{}, squashErr
	}
	if hasStagedChanges {
		stagingCleanedUp = true
	} else {
		if s.service != nil {
			if cleanErr := s.service.CleanupCandidateOnBranch(ctx, parentAddr, parentBaseBranch, stagingCandID, "No net file changes"); cleanErr != nil {
				s.logWarn(ctx, "failed cleaning up empty epic staging branch", "staging_candidate", stagingCandID, "error", cleanErr)
			} else {
				stagingCleanedUp = true
			}
		}
		if compErr := diamond.LifecycleNode().Complete(ctx, res.Summary, candidate.LeanAgentRecords(res.State.AgentRecords), s.sink); compErr != nil {
			s.logWarn(ctx, "failed completing empty-diff epic lifecycle node", "error", compErr)
		}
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

	leanFinalRecords := candidate.LeanAgentRecords([]flows.AgentRecord{squashedRec})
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

	if setErr := diamond.LifecycleNode().SetRunning(
		ctx,
		fmt.Sprintf("All waves verified on %s — choose Manual Review, Assisted Review, Refine, or Cancel.", squashedCand.BranchRef()),
		leanFinalRecords,
		s.sink,
	); setErr != nil {
		s.logWarn(ctx, "failed updating epic lifecycle status before final resolution", "error", setErr)
	}

	mainTracker := candidate.NewCandidateTrackerOnBranch(s.service, parentAddr, parentBaseBranch)
	mainTracker.RegisterCandidate(squashedCand)
	finalFlowFinished := false
	defer func() {
		if !finalFlowFinished && ctx.Err() != nil {
			return
		}
		finCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), subFlowCleanupTimeout)
		defer cancel()
		if finErr := mainTracker.Finalize(finCtx, "Epic final resolution finalized"); finErr != nil {
			s.logWarn(finCtx, "failed finalizing main epic candidate tracker", "error", finErr)
		}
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

	finalFlow := flows.NewEpicFinalResolutionFlow(flows.EpicFinalResolutionConfig{
		CandidateID:          squashedCand.ID,
		Summary:              res.Summary,
		ContextDigest:        epicDigest,
		AssistedReviewPrompt: assistedPrompt,
	})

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
	finalFlowFinished = true

	if finalRes.State.UserStrategy == flows.StrategySkip {
		if compErr := diamond.LifecycleNode().Complete(ctx, finalRes.Summary, leanFinalRecords, s.sink); compErr != nil {
			s.logWarn(ctx, "failed completing skipped epic lifecycle node", "error", compErr)
		}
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
		Approved:     res.State.PlanApproved,
		Reason:       res.State.ApprovalReason,
		Synthesized:  finalRes.State.Synthesized,
		Resolved:     finalRes.State.ResolutionDone,
		Aborted:      finalRes.State.Aborted,
	}, nil
}
