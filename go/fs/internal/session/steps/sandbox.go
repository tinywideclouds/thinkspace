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

	isEpicWaveOrSubFlow := execCtx.State.EpicPlan != nil ||
		strings.HasPrefix(strings.TrimSpace(execCtx.BaseBranch), "candidate/epic-stage-") ||
		(execCtx.FlowAddress != nil && execCtx.FlowAddress.GraphID.Prefix == thinkgraph.PrefixEpic) ||
		execCtx.State.UserStrategy != ""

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
		execCtx.Emitter.Emit("manager", telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "flow_start",
			Timestamp: time.Now(),
			Message:   "Starting Flow Execution",
			Summary:   baseFlowContext.FlowSummary,
			Payload: flows.FlowTelemetry{
				FlowID:     baseFlowContext.FlowID,
				TaskID:     execCtx.ParentAddress.ChatID,
				AgentCount: len(resolvedTasks),
			},
		})
	}

	var candidates []flows.Candidate
	var records []flows.AgentRecord
	var errMsgs []string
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
			if s.tracker != nil {
				s.tracker.RegisterCandidate(res.Candidate)
			}
			candidates = append(candidates, res.Candidate)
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
	var failedTraces []string
	for _, c := range candidates {
		if c.Passed {
			passedCount++
		} else if strings.TrimSpace(c.Trace) != "" {
			failedTraces = append(failedTraces, fmt.Sprintf("[%s]\n%s", c.BranchRef(), c.Trace))
		}
	}

	var joinSummary string
	var statePayload flows.FlowExecutionState
	isEpic := execCtx.State.EpicPlan != nil

	if passedCount == 0 {
		joinSummary = fmt.Sprintf("Generated %d candidate branch(es), but verification failed. Candidate available for review.", len(candidates))
		errSummary := strings.Join(failedTraces, "\n\n")
		statePayload = flows.FlowExecutionState{
			Status:  flows.FlowStatusFailed,
			Summary: joinSummary,
			Error:   errSummary,
			Agents:  leanRecords,
		}
		if s.diamond != nil {
			if isEpic {
				if err := s.diamond.LifecycleNode().SetRunning(ctx, joinSummary, leanRecords, s.sink); err != nil {
					return flows.StepOutcome{}, err
				}
			} else {
				if err := s.diamond.LifecycleNode().Fail(ctx, joinSummary, errSummary, leanRecords, s.sink); err != nil {
					return flows.StepOutcome{}, err
				}
			}
		}
	} else {
		joinSummary = fmt.Sprintf("Generated %d candidate branches (%d passed verification).", len(candidates), passedCount)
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
		Candidates:   candidates,
		AgentRecords: records,
		LeafNodeIDs:  leafIDs,
		JoinNodeID:   joinID,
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
