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
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

type SandboxStep struct {
	logger          *slog.Logger
	session         SessionState
	registry        *config.Registry
	service         *thinkspace.Service
	bundleAssembler *bundle.BundleAssembler
	runner          *turn.SubAgentRunner
	tracker         *candidate.CandidateTracker
	diamond         *topology.DiamondObserver
	sink            gate.EventSink
	gatekeeper      gate.Gatekeeper
}

func NewSandboxStep(
	logger *slog.Logger,
	session SessionState,
	registry *config.Registry,
	service *thinkspace.Service,
	bundleAssembler *bundle.BundleAssembler,
	runner *turn.SubAgentRunner,
	tracker *candidate.CandidateTracker,
	diamond *topology.DiamondObserver,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
) *SandboxStep {
	return &SandboxStep{
		logger:          logger,
		session:         session,
		registry:        registry,
		service:         service,
		bundleAssembler: bundleAssembler,
		runner:          runner,
		tracker:         tracker,
		diamond:         diamond,
		sink:            sink,
		gatekeeper:      gatekeeper,
	}
}

func (s *SandboxStep) Action() flows.FlowAction {
	return flows.ActionSpawnAgents
}

type resolvedWorkerDomain struct {
	thinkStateName string
	space          thinkstate.ThinkState
	prov           config.ConfigProvenance
	flowContext    flows.FlowContext
}

func (s *SandboxStep) Execute(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
	if len(directive.Tasks) == 0 {
		return flows.StepOutcome{}, fmt.Errorf("spawnAgents called with empty task list")
	}
	if s.service == nil {
		return flows.StepOutcome{}, fmt.Errorf("workspace service is nil")
	}

	var activeThinkState string
	if s.session != nil {
		activeThinkState = s.session.ActiveThinkState()
	}

	effectiveRegistry := bundle.ResolveEffectiveRegistry(s.registry, s.service, execCtx.ParentAddress)
	if effectiveRegistry == nil {
		return flows.StepOutcome{}, fmt.Errorf("configuration registry is nil")
	}

	defaultSpace, exists := effectiveRegistry.GetThinkState(activeThinkState)
	if !exists {
		return flows.StepOutcome{}, fmt.Errorf("think state configuration not found: %s", activeThinkState)
	}

	effectiveGatekeeper := s.gatekeeper
	if s.session != nil {
		effectiveGatekeeper = s.session.WrapPolicyGatekeeper(effectiveGatekeeper)
	}

	baseFlowContext := execCtx.FlowContext
	if baseFlowContext.FlowID == "" && execCtx.FlowAddress != nil {
		baseFlowContext.FlowID = execCtx.FlowAddress.SubGraph.Name
	}

	mounts := resolveSessionRepoMounts(s.session)
	domains := make([]resolvedWorkerDomain, len(directive.Tasks))
	tasksWithDomain := make([]flows.SubAgentTask, len(directive.Tasks))

	// Deterministic safety net for direct /guided, /epic, or polyglot wave work packages:
	// Ensure any uninitialized toolchain ThinkState targeted by a worker is provisioned before spawning sandboxes.
	if provisioner, hasProv := s.session.(ToolchainProvisioner); hasProv {
		checkedDomains := make(map[string]bool)
		reloadedRegistry := false
		for _, task := range directive.Tasks {
			tsName, _, _, domErr := ResolveTaskDomain(effectiveRegistry, activeThinkState, mounts, task)
			if domErr != nil {
				return flows.StepOutcome{}, domErr
			}
			if checkedDomains[tsName] || !provisioner.NeedsToolchainScaffold(execCtx.ParentAddress, tsName) {
				checkedDomains[tsName] = true
				continue
			}
			checkedDomains[tsName] = true

			reasoning := strings.TrimSpace(baseFlowContext.FlowSummary)
			if reasoning == "" {
				reasoning = strings.TrimSpace(task.Instruction)
			}
			approved, newVerifyLevel, provErr := provisioner.EnsureToolchainProvisioned(
				ctx,
				execCtx.ParentAddress,
				execCtx.TurnID,
				execCtx.CatalystID,
				tsName,
				reasoning,
				s.sink,
				effectiveGatekeeper,
				execCtx.Emitter,
			)
			if provErr != nil {
				return flows.StepOutcome{}, provErr
			}
			if !approved {
				return flows.StepOutcome{
					StepID:  directive.StepID,
					Aborted: true,
				}, nil
			}
			if newVerifyLevel != thinkstate.VerifyLevelUnspecified {
				ctx = thinkstate.WithVerifyLevel(ctx, newVerifyLevel)
			}
			reloadedRegistry = true
		}
		if reloadedRegistry {
			if s.session != nil {
				activeThinkState = s.session.ActiveThinkState()
			}
			if refreshed := bundle.ResolveEffectiveRegistry(s.registry, s.service, execCtx.ParentAddress); refreshed != nil {
				effectiveRegistry = refreshed
			}
			if sp, ok := effectiveRegistry.GetThinkState(activeThinkState); ok && sp != nil {
				defaultSpace = sp
			}
		}
	}

	for i, task := range directive.Tasks {
		tsName, taskSpace, taskProv, domErr := ResolveTaskDomain(effectiveRegistry, activeThinkState, mounts, task)
		if domErr != nil {
			return flows.StepOutcome{}, domErr
		}
		task.ThinkState = tsName
		tasksWithDomain[i] = task

		taskFlowCtx := baseFlowContext
		if tsName != activeThinkState || strings.TrimSpace(taskFlowCtx.BaseAgentRules) == "" {
			taskFlowCtx.BaseAgentRules = taskSpace.Config().WorkerSystemPrompt()
		}
		domains[i] = resolvedWorkerDomain{
			thinkStateName: tsName,
			space:          taskSpace,
			prov:           taskProv,
			flowContext:    taskFlowCtx,
		}
	}

	if baseFlowContext.BaseAgentRules == "" {
		baseFlowContext.BaseAgentRules = defaultSpace.Config().WorkerSystemPrompt()
	}

	var flowUUID uuid.UUID
	if execCtx.FlowAddress != nil {
		flowUUID = execCtx.FlowAddress.GraphID.UUID
	}

	isRetryAttempt := execCtx.State.SpawnAttempts > 0
	isEpicWaveOrSubFlow := execCtx.State.EpicPlan != nil ||
		strings.HasPrefix(strings.TrimSpace(execCtx.BaseBranch), "candidate/epic-stage-") ||
		(execCtx.FlowAddress != nil && execCtx.FlowAddress.GraphID.Prefix == thinkgraph.PrefixEpic) ||
		execCtx.State.UserStrategy != "" ||
		isRetryAttempt

	initialRecords := make([]flows.AgentRecord, 0, len(tasksWithDomain))
	for _, task := range tasksWithDomain {
		initialRecords = append(initialRecords, flows.AgentRecord{
			AgentID:     task.AgentID,
			Instruction: task.Instruction,
			Passed:      false,
		})
	}
	if s.diamond != nil {
		if err := s.diamond.StartFlow(ctx, execCtx.TurnID, baseFlowContext, s.sink); err != nil {
			return flows.StepOutcome{}, fmt.Errorf("failed to initialize flow anchor in graph: %w", err)
		}
		if !isEpicWaveOrSubFlow {
			if setErr := s.diamond.LifecycleNode().SetRunning(ctx, "Preparing sub-agent branches...", candidate.LeanAgentRecords(initialRecords), s.sink); setErr != nil && s.logger != nil {
				s.logger.WarnContext(ctx, "failed setting initial flow preparation status", "error", setErr)
			}
		} else if isRetryAttempt {
			retrySummary := strings.TrimSpace(directive.Summary)
			if retrySummary == "" {
				retrySummary = fmt.Sprintf("Auto-retrying sub-agent tasks (attempt %d)...", execCtx.State.SpawnAttempts+1)
			}
			if setErr := s.diamond.LifecycleNode().SetRunning(ctx, retrySummary, candidate.LeanAgentRecords(initialRecords), s.sink); setErr != nil && s.logger != nil {
				s.logger.WarnContext(ctx, "failed setting retry status on flow lifecycle node", "error", setErr)
			}
		}
	}

	var reviewGatekeeper gate.Gatekeeper
	if !isEpicWaveOrSubFlow {
		reviewGatekeeper = effectiveGatekeeper
	}

	preparedBundles, resolvedTasks, droppedByWorker, approved, err := s.prepareAndReviewWorkers(ctx, execCtx.ParentAddress, flowUUID, domains, tasksWithDomain, reviewGatekeeper)
	if err != nil {
		if s.diamond != nil {
			if failErr := s.diamond.LifecycleNode().Fail(ctx, "Flow aborted before spawning sub-agents.", err.Error(), candidate.LeanAgentRecords(initialRecords), s.sink); failErr != nil && s.logger != nil {
				s.logger.WarnContext(ctx, "failed recording pre-spawn flow abort status", "error", failErr)
			}
		}
		return flows.StepOutcome{}, fmt.Errorf("fatal system errors aborted execution: %w", err)
	}
	if !approved {
		if s.diamond != nil {
			if failErr := s.diamond.LifecycleNode().Fail(ctx, "Flow cancelled during blueprint & context review.", "", candidate.LeanAgentRecords(initialRecords), s.sink); failErr != nil && s.logger != nil {
				s.logger.WarnContext(ctx, "failed recording blueprint cancellation status", "error", failErr)
			}
		}
		return flows.StepOutcome{
			StepID:  directive.StepID,
			Aborted: true,
		}, nil
	}

	if execCtx.Emitter != nil {
		evType := "flow_start"
		evMsg := "Starting Flow Execution"
		if isRetryAttempt {
			evType = "flow_retry"
			evMsg = strings.TrimSpace(directive.Summary)
			if evMsg == "" {
				evMsg = fmt.Sprintf("Retrying Flow Execution (attempt %d)", execCtx.State.SpawnAttempts+1)
			}
		}
		execCtx.Emitter.Emit("manager", telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      evType,
			Timestamp: time.Now(),
			Message:   evMsg,
			Summary:   baseFlowContext.FlowSummary,
			Payload: flows.FlowTelemetry{
				FlowID:     baseFlowContext.FlowID,
				TaskID:     execCtx.ParentAddress.ChatID,
				AgentCount: len(resolvedTasks),
			},
		})
	}

	var deliverableCandidates []flows.Candidate
	var records []flows.AgentRecord
	var errMsgs []string
	var failedTraces []string
	var joinEdges []string
	var leafIDs []uuid.UUID

	for _, task := range resolvedTasks {
		records = append(records, flows.AgentRecord{
			AgentID:     task.AgentID,
			Instruction: task.Instruction,
			Passed:      false,
		})
	}

	if s.diamond != nil {
		if err := s.diamond.LifecycleNode().SetRunning(ctx, "Agents initializing...", candidate.LeanAgentRecords(records), s.sink); err != nil {
			return flows.StepOutcome{}, err
		}
	}

	parentNodeID := execCtx.TurnID
	if parentNodeID == uuid.Nil() {
		parentNodeID = execCtx.CatalystID
	}

	results := make(chan turn.SubAgentResult, len(resolvedTasks))
	for i, task := range resolvedTasks {
		bundlePtr := preparedBundles[i]
		droppedPaths := droppedByWorker[i]
		dom := domains[i]
		go func(agentIndex int, t flows.SubAgentTask, d resolvedWorkerDomain, b *cognition.ThinkBundle, dropped []string) {
			workerCtx := turn.WithRecipeMeta(ctx, cognition.RecipeTurnMeta{
				Role:             "worker",
				ThinkState:       d.thinkStateName,
				ConfigScope:      string(d.prov.Scope),
				ConfigRawYAML:    d.prov.RawYAML,
				DroppedFilePaths: dropped,
			})
			results <- s.runner.Run(workerCtx, turn.SubAgentRunRequest{
				ChatSession:       execCtx.ParentAddress,
				FlowAddress:       execCtx.FlowAddress,
				BaseBranch:        execCtx.BaseBranch,
				Space:             d.space,
				FlowContext:       d.flowContext,
				Task:              t,
				AgentIndex:        agentIndex,
				ParentNodeID:      parentNodeID,
				PrebuiltBundle:    b,
				SkipContextReview: true,
				Sink:              s.sink,
				Gatekeeper:        effectiveGatekeeper,
				Emitter:           execCtx.Emitter,
			})
		}(i+1, task, dom, bundlePtr, droppedPaths)
	}

	for i := 0; i < len(resolvedTasks); i++ {
		res := <-results
		if res.Err != nil {
			errMsgs = append(errMsgs, res.Err.Error())
		} else {
			for j := range records {
				if records[j].AgentID == res.Record.AgentID {
					records[j] = res.Record
					break
				}
			}
			for _, id := range res.LeafEventIDs {
				joinEdges = append(joinEdges, id.String())
				leafIDs = append(leafIDs, id)
			}

			hasDeliverableBranch := res.Candidate.Passed ||
				len(res.Candidate.Files) > 0 ||
				strings.TrimSpace(res.Candidate.Diff) != "" ||
				strings.TrimSpace(res.Record.TargetRef) != ""

			if hasDeliverableBranch {
				if s.tracker != nil {
					s.tracker.RegisterCandidate(res.Candidate)
				}
				deliverableCandidates = append(deliverableCandidates, res.Candidate)
			}
			if !res.Candidate.Passed && strings.TrimSpace(res.Candidate.Trace) != "" {
				label := res.Record.AgentID
				if label == "" {
					label = res.Candidate.BranchRef()
				}
				failedTraces = append(failedTraces, fmt.Sprintf("[%s]\n%s", label, strings.TrimSpace(res.Candidate.Trace)))
			}
		}

		if s.diamond != nil {
			if err := s.diamond.LifecycleNode().SetRunning(ctx, "Agents executing...", candidate.LeanAgentRecords(records), s.sink); err != nil {
				return flows.StepOutcome{}, err
			}
		}
	}

	leanRecords := candidate.LeanAgentRecords(records)

	if len(errMsgs) > 0 {
		combinedErr := strings.Join(errMsgs, " ; ")
		if s.diamond != nil {
			if failErr := s.diamond.LifecycleNode().Fail(ctx, "Flow aborted due to system error.", combinedErr, leanRecords, s.sink); failErr != nil && s.logger != nil {
				s.logger.ErrorContext(ctx, "failed recording flow abort state", "error", failErr)
			}
		}
		return flows.StepOutcome{}, fmt.Errorf("fatal system errors aborted execution: %s", combinedErr)
	}

	passedCount := 0
	for _, c := range deliverableCandidates {
		if c.Passed {
			passedCount++
		}
	}

	errSummary := strings.Join(failedTraces, "\n\n")
	var joinSummary string
	var statePayload flows.FlowExecutionState

	switch {
	case len(deliverableCandidates) == 0:
		joinSummary = fmt.Sprintf("Attempt %d failed before delivering any candidate branches.", execCtx.State.SpawnAttempts+1)
		statePayload = flows.FlowExecutionState{
			Status:  flows.FlowStatusFailed,
			Summary: joinSummary,
			Error:   errSummary,
			Agents:  leanRecords,
		}
		if execCtx.Emitter != nil {
			execCtx.Emitter.Emit("manager", telemetry.Event{
				ID:        uuid.NewV7(),
				Type:      "flow_attempt_failed",
				Timestamp: time.Now(),
				Message:   joinSummary,
				Summary:   errSummary,
				Payload: flows.FlowTelemetry{
					FlowID:     baseFlowContext.FlowID,
					TaskID:     execCtx.ParentAddress.ChatID,
					AgentCount: len(resolvedTasks),
				},
			})
		}
		if s.diamond != nil {
			if err := s.diamond.LifecycleNode().SetRunning(ctx, joinSummary, leanRecords, s.sink); err != nil {
				return flows.StepOutcome{}, err
			}
		}

	case passedCount == 0:
		joinSummary = fmt.Sprintf("Generated %d candidate branch(es), but verification failed. Candidate available for review.", len(deliverableCandidates))
		statePayload = flows.FlowExecutionState{
			Status:  flows.FlowStatusFailed,
			Summary: joinSummary,
			Error:   errSummary,
			Agents:  leanRecords,
		}
		if s.diamond != nil {
			if err := s.diamond.LifecycleNode().SetRunning(ctx, joinSummary, leanRecords, s.sink); err != nil {
				return flows.StepOutcome{}, err
			}
		}

	default:
		joinSummary = fmt.Sprintf("Generated %d candidate branches (%d passed verification).", len(deliverableCandidates), passedCount)
		statePayload = flows.FlowExecutionState{
			Status:  flows.FlowStatusCompleted,
			Summary: joinSummary,
			Agents:  leanRecords,
		}
		if s.diamond != nil {
			if err := s.diamond.LifecycleNode().SetRunning(ctx, joinSummary, leanRecords, s.sink); err != nil {
				return flows.StepOutcome{}, err
			}
		}
	}

	var joinID uuid.UUID
	if s.diamond != nil {
		var joinErr error
		joinID, joinErr = s.diamond.JoinBranches(ctx, joinSummary, statePayload, joinEdges, s.sink)
		if joinErr != nil {
			return flows.StepOutcome{}, joinErr
		}
	}

	return flows.StepOutcome{
		StepID:       directive.StepID,
		Candidates:   deliverableCandidates,
		AgentRecords: records,
		LeafNodeIDs:  leafIDs,
		JoinNodeID:   joinID,
		FailureTrace: errSummary,
	}, nil
}

func (s *SandboxStep) prepareAndReviewWorkers(
	ctx context.Context,
	chatSession *thinkgraph.ChatAddress,
	flowID uuid.UUID,
	domains []resolvedWorkerDomain,
	tasks []flows.SubAgentTask,
	gatekeeper gate.Gatekeeper,
) ([]*cognition.ThinkBundle, []flows.SubAgentTask, [][]string, bool, error) {
	reader := s.service.WorkbenchReader(chatSession)
	bundles := make([]*cognition.ThinkBundle, 0, len(tasks))
	resolvedTasks := make([]flows.SubAgentTask, len(tasks))
	droppedByWorker := make([][]string, len(tasks))

	for i, task := range tasks {
		existingFiles, resolveErr := bundle.ResolveExistingTargetFiles(ctx, s.logger, reader, task.TargetFiles)
		if resolveErr != nil {
			return nil, nil, nil, false, resolveErr
		}
		task.TargetFiles = existingFiles
		resolvedTasks[i] = task

		items, buildErr := bundle.ReadFileContexts(ctx, reader, existingFiles)
		if buildErr != nil {
			return nil, nil, nil, false, buildErr
		}

		dom := domains[i]
		workerBundle := s.bundleAssembler.AssembleWorkerBundle(
			ctx,
			chatSession.ProjectID,
			dom.space,
			dom.flowContext.BaseAgentRules,
			task.ContextDigest,
			task.Instruction,
			items,
		)
		bundles = append(bundles, &workerBundle)
	}

	if gatekeeper == nil {
		return bundles, resolvedTasks, droppedByWorker, true, nil
	}

	combinedBundle := gate.BuildBundledWorkerThinkBundle(resolvedTasks, bundles)
	turnContext := gate.ProjectTurnContext(chatSession.ProjectID, chatSession.ChatID, flowID, gate.ContextStageWorker, &combinedBundle, thinkgraph.AttentionFocus{})
	previewTitle := fmt.Sprintf("Sub-Agent Batch Context Preview (%d agent(s))", len(resolvedTasks))
	turnContext.PreviewMarkdown = gate.FormatBundlePreviewMarkdown(previewTitle, &combinedBundle)

	decision := gatekeeper.ReviewContext(turnContext)
	if !decision.Approved {
		return nil, nil, nil, false, nil
	}

	if len(decision.BranchInstructions) > 0 {
		for i := range resolvedTasks {
			if override, ok := decision.BranchInstructions[resolvedTasks[i].AgentID]; ok && strings.TrimSpace(override) != "" {
				resolvedTasks[i].Instruction = strings.TrimSpace(override)
				bundles[i].Trajectory.Catalyst.Content = strings.TrimSpace(override)
			}
		}
	}

	if decision.RetainedFilePaths != nil {
		retainedPaths := make(map[string]bool, len(decision.RetainedFilePaths))
		for _, p := range decision.RetainedFilePaths {
			retainedPaths[p] = true
		}
		for i := range bundles {
			var prunedWorkbench []cognition.WorkbenchItem
			var dropped []string
			for _, item := range bundles[i].Workbench {
				if retainedPaths[item.Path] {
					prunedWorkbench = append(prunedWorkbench, item)
				} else {
					dropped = append(dropped, item.Path)
				}
			}
			bundles[i].Workbench = prunedWorkbench
			droppedByWorker[i] = dropped

			if len(resolvedTasks[i].TargetFiles) > 0 {
				keptTargets := make([]string, 0, len(resolvedTasks[i].TargetFiles))
				for _, tf := range resolvedTasks[i].TargetFiles {
					if retainedPaths[tf] {
						keptTargets = append(keptTargets, tf)
					}
				}
				resolvedTasks[i].TargetFiles = keptTargets
			}
		}
	}

	return bundles, resolvedTasks, droppedByWorker, true, nil
}