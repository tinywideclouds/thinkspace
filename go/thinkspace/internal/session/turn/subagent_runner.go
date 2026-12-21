package turn

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type SubAgentRunRequest struct {
	ChatSession          *thinkgraph.ChatAddress
	FlowAddress          *thinkgraph.ChatAddress
	BaseBranch           string
	Space                thinkstate.ThinkState
	Role                 string
	SourceCandidates     []flows.Candidate
	FlowContext          flows.FlowContext
	Task                 flows.SubAgentTask
	AgentIndex           int
	ParentNodeID         uuid.UUID
	MaxAttempts          int
	DeferResolutionEvent bool
	PrebuiltSandbox      workbench.CandidateSandbox
	KeepPrebuiltSandbox  bool
	PrebuiltBundle       *cognition.ThinkBundle
	SkipContextReview    bool
	WorkerReviewPolicy   gate.ContextReviewPolicy
	WorkerPolicySettings thinkspace.ReviewPolicySettings
	Sink                 gate.EventSink
	Gatekeeper           gate.Gatekeeper
	Emitter              telemetry.Emitter
}

type SubAgentResult struct {
	Candidate           flows.Candidate
	CandidateID         string
	Err                 error
	Record              flows.AgentRecord
	PatchApplied        bool
	Passed              bool
	VerificationSkipped bool
	Trace               string
	Diff                string
	RawPayload          string
	GenNodeID           uuid.UUID
	LeafEventIDs        []uuid.UUID
}

type SubAgentRunner struct {
	logger          *slog.Logger
	service         *thinkspace.Service
	turnExecutor    *TurnExecutor
	bundleAssembler *bundle.BundleAssembler
	broadcaster     *topology.Broadcaster
}

func NewSubAgentRunner(
	logger *slog.Logger,
	service *thinkspace.Service,
	turnExecutor *TurnExecutor,
	bundleAssembler *bundle.BundleAssembler,
	broadcaster *topology.Broadcaster,
) *SubAgentRunner {
	if broadcaster == nil {
		broadcaster = topology.NewBroadcasterFromService(logger, service)
	}
	if bundleAssembler == nil && service != nil {
		bundleAssembler = bundle.NewBundleAssemblerWithWorkspaceFS(
			logger,
			service.Graph(),
			thinkgraph.NewContextProjecter(),
			nil,
			service.WorkspaceRoot(),
			service.WorkspaceFS,
		)
	}
	return &SubAgentRunner{
		logger:          logger,
		service:         service,
		turnExecutor:    turnExecutor,
		bundleAssembler: bundleAssembler,
		broadcaster:     broadcaster,
	}
}

func (r *SubAgentRunner) resolveVerifyLevel(ctx context.Context, req SubAgentRunRequest) thinkstate.LocalVerifyLevel {
	if explicit, ok := thinkstate.ContextVerifyLevel(ctx); ok {
		return explicit
	}
	var cfg thinkstate.Config
	var tsName string
	if req.Space != nil {
		cfg = req.Space.Config()
		tsName = strings.TrimSpace(cfg.Name)
	}
	if r.service == nil || req.ChatSession == nil || strings.TrimSpace(req.ChatSession.ProjectID) == "" {
		return thinkstate.VerifyLevelFull
	}
	statePath := filepath.Join(r.service.WorkspaceRoot(), strings.TrimSpace(req.ChatSession.ProjectID), "space.json")
	raw, err := os.ReadFile(statePath)
	if err != nil {
		return thinkstate.VerifyLevelFull
	}
	var st thinkspace.SpaceState
	if json.Unmarshal(raw, &st) != nil {
		return thinkstate.VerifyLevelFull
	}
	if tsName == "" {
		tsName = st.ThinkState
	}
	return st.EffectiveRootVerifyLevel(r.service.SourceRoot(), tsName, cfg)
}

func extractChangedFilesFromRefs(fileRefs []workbench.FileChangeRef) []string {
	if len(fileRefs) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(fileRefs))
	var paths []string
	for _, ref := range fileRefs {
		if ref.Status == "deleted" || ref.Path == "" || seen[ref.Path] {
			continue
		}
		seen[ref.Path] = true
		paths = append(paths, ref.Path)
	}
	return paths
}

func (r *SubAgentRunner) captureCandidateFiles(ctx context.Context, sandbox workbench.FileReader, fileRefs []workbench.FileChangeRef, fallbackTargets []string) map[string]string {
	if sandbox == nil {
		return nil
	}

	paths := extractChangedFilesFromRefs(fileRefs)
	if len(paths) == 0 {
		paths = fallbackTargets
	}
	if len(paths) == 0 {
		return nil
	}

	files := make(map[string]string, len(paths))
	for _, p := range paths {
		data, err := sandbox.ReadFile(ctx, p)
		if err != nil {
			if r.logger != nil && !errors.Is(err, os.ErrNotExist) {
				r.logger.WarnContext(ctx, "failed reading candidate file from sandbox snapshot", "path", p, "error", err)
			}
			continue
		}
		files[p] = string(data)
	}
	if len(files) == 0 {
		return nil
	}
	return files
}

func refreshWorkbenchFromSandbox(ctx context.Context, sandbox workbench.FileReader, current []cognition.WorkbenchItem) []cognition.WorkbenchItem {
	if sandbox == nil || len(current) == 0 {
		return current
	}
	refreshed := make([]cognition.WorkbenchItem, 0, len(current))
	for _, item := range current {
		if workbench.IsSchemeURI(item.Path) {
			refreshed = append(refreshed, item)
			continue
		}
		data, err := sandbox.ReadFile(ctx, item.Path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			refreshed = append(refreshed, item)
			continue
		}
		content := string(data)
		refreshed = append(refreshed, cognition.WorkbenchItem{
			Path:       item.Path,
			Content:    content,
			TokenCount: cognition.EstimateTextTokens(content),
		})
	}
	return refreshed
}

func (r *SubAgentRunner) Run(ctx context.Context, req SubAgentRunRequest) SubAgentResult {
	if r.service == nil {
		return SubAgentResult{Err: fmt.Errorf("workspace service is nil")}
	}
	if req.ChatSession == nil {
		return SubAgentResult{Err: fmt.Errorf("chat session address is nil")}
	}

	role := strings.TrimSpace(req.Role)
	if role == "" {
		role = "worker"
	}

	effectiveBase := strings.TrimSpace(req.BaseBranch)
	if effectiveBase == "" {
		effectiveBase = r.service.DefaultBranch()
	}

	if req.Emitter != nil {
		req.Emitter.Emit(req.Task.AgentID, telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "flow_status",
			Timestamp: time.Now(),
			Message:   "Agent spawning and parsing context",
			Payload: flows.AgentTelemetry{
				FlowID:      req.FlowContext.FlowID,
				AgentID:     req.Task.AgentID,
				AgentIndex:  req.AgentIndex,
				Instruction: req.Task.Instruction,
			},
		})
	}

	candidateID := fmt.Sprintf("%s-%s-%s", req.ChatSession.ChatID, req.FlowContext.FlowID, req.Task.AgentID)

	sandbox := req.PrebuiltSandbox
	shouldTearDown := !(req.PrebuiltSandbox != nil && req.KeepPrebuiltSandbox)
	if sandbox == nil {
		var err error
		sandbox, err = r.service.SpawnSandboxOnBranch(ctx, req.ChatSession.ChatID, effectiveBase, candidateID)
		if err != nil {
			return SubAgentResult{CandidateID: candidateID, Err: err}
		}
	}
	defer func() {
		if !shouldTearDown || sandbox == nil {
			return
		}
		tdCtx := ctx
		if tdCtx == nil || tdCtx.Err() != nil {
			var cancel context.CancelFunc
			tdCtx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
		}
		if tdErr := sandbox.TearDown(tdCtx); tdErr != nil && r.logger != nil {
			r.logger.WarnContext(tdCtx, "failed to teardown sandbox", "candidate", candidateID, "error", tdErr)
		}
	}()

	var workerBundle cognition.ThinkBundle
	if req.PrebuiltBundle != nil {
		workerBundle = *req.PrebuiltBundle
	} else {
		existingFiles, resolveErr := bundle.ResolveExistingTargetFiles(ctx, r.logger, sandbox, req.Task.TargetFiles)
		if resolveErr != nil {
			return SubAgentResult{CandidateID: candidateID, Err: resolveErr}
		}
		req.Task.TargetFiles = existingFiles

		workbenchItems, err := bundle.ReadFileContexts(ctx, sandbox, existingFiles)
		if err != nil {
			return SubAgentResult{CandidateID: candidateID, Err: err}
		}

		workerBundle = r.bundleAssembler.AssembleWorkerBundle(
			ctx,
			req.ChatSession.ProjectID,
			req.Space,
			req.FlowContext.BaseAgentRules,
			req.Task.ContextDigest,
			req.Task.Instruction,
			workbenchItems,
		)
		if req.Space != nil {
			roleModel := req.Space.Config().RoleModelSpec(role).Name
			if patcher := thinkstate.ResolvePatcher(req.Space, roleModel); patcher != nil {
				workerBundle.Rules.FormattingConstraints = patcher.SystemInstructions()
			}
		}
	}

	var droppedFiles []string
	if !req.SkipContextReview && req.WorkerPolicySettings.Active && req.Gatekeeper != nil {
		gk := req.Gatekeeper
		if _, alreadyWrapped := gk.(*gate.PolicyGatekeeper); !alreadyWrapped {
			gk = gate.NewStaticPolicyGatekeeper(r.logger, r.service, req.WorkerReviewPolicy, req.WorkerPolicySettings, gk)
		}
		reviewID := uuid.NewV7()
		turnContext := gate.ProjectTurnContext(req.ChatSession.ProjectID, req.ChatSession.ChatID, reviewID, gate.ContextStageWorker, &workerBundle, thinkgraph.AttentionFocus{})
		previewTitle := fmt.Sprintf("Sub-Agent Context Preview (%s)", req.Task.AgentID)
		turnContext.PreviewMarkdown = gate.FormatBundlePreviewMarkdown(previewTitle, &workerBundle)

		var approved bool
		approved, _, droppedFiles = gate.ApplyContextGateTracked(gk, turnContext, &workerBundle)
		if !approved {
			return SubAgentResult{CandidateID: candidateID, Err: fmt.Errorf("sub-agent %s execution aborted by user during context review", req.Task.AgentID)}
		}
	}

	diamond := topology.NewDiamondObserver(r.logger, r.broadcaster, req.ChatSession, req.FlowAddress, uuid.Nil())
	taskEventID, appendErr := diamond.RecordTask(ctx, req.ParentNodeID, req.Task, req.Sink)
	if appendErr != nil {
		return SubAgentResult{CandidateID: candidateID, Err: appendErr}
	}

	maxAttempts := req.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 2
	}

	existingMeta, hasMeta := recipeMetaFromContext(ctx)
	if !hasMeta {
		existingMeta = cognition.RecipeTurnMeta{Role: role}
	}
	if existingMeta.Role == "" {
		existingMeta.Role = role
	}
	if existingMeta.ThinkState == "" && req.Space != nil {
		existingMeta.ThinkState = req.Space.Config().Name
	}
	if len(droppedFiles) > 0 && len(existingMeta.DroppedFilePaths) == 0 {
		existingMeta.DroppedFilePaths = droppedFiles
	}

	verifyLevel := r.resolveVerifyLevel(ctx, req)
	runCtx := thinkstate.WithVerifyLevel(WithRecipeMeta(ctx, existingMeta), verifyLevel)

	patchApplied, passed, finalTrace, rawPayload, genNodeID, loopErr := r.attemptLoop(runCtx, req, effectiveBase, role, diamond, sandbox, workerBundle, taskEventID, maxAttempts)
	if loopErr != nil {
		return SubAgentResult{CandidateID: candidateID, Err: loopErr}
	}

	verificationSkipped := false
	if patchApplied && passed && verifyLevel == thinkstate.VerifyLevelNone {
		if req.Space == nil || req.Space.Config().HasToolchain() || req.Space.Verifier() != nil {
			verificationSkipped = true
		}
	}

	record := flows.AgentRecord{
		AgentID:           req.Task.AgentID,
		CandidateID:       candidateID,
		Passed:            passed,
		Instruction:       req.Task.Instruction,
		RawPayload:        rawPayload,
		VerificationTrace: finalTrace,
		BaseRef:           effectiveBase,
	}

	var diff string
	var fileRefs []workbench.FileChangeRef
	var files map[string]string
	if patchApplied {
		if sandbox != nil && !req.KeepPrebuiltSandbox {
			if err := sandbox.DeliverForReview(ctx); err != nil {
				return SubAgentResult{CandidateID: candidateID, Err: err}
			}
		}

		record.TargetRef = "candidate/" + candidateID

		readDiff, readErr := r.service.ReadCandidateOnBranch(ctx, req.ChatSession, effectiveBase, candidateID)
		if readErr != nil {
			if r.logger != nil {
				r.logger.WarnContext(ctx, "failed to read candidate diff", "error", readErr)
			}
		} else {
			diff = readDiff
			record.StateDelta = diff
			fileRefs = workbench.SummarizeUnifiedDiff(diff)
			record.Files = fileRefs
		}

		files = r.captureCandidateFiles(ctx, sandbox, fileRefs, req.Task.TargetFiles)
	}

	if req.Emitter != nil {
		req.Emitter.Emit("manager", telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "flow_complete",
			Timestamp: time.Now(),
			Message:   "Flow pipeline completed",
			Payload: flows.AgentTelemetry{
				FlowID:      req.FlowContext.FlowID,
				AgentID:     req.Task.AgentID,
				AgentIndex:  req.AgentIndex,
				CandidateID: candidateID,
				Passed:      passed,
			},
		})
	}

	leafNodeID := genNodeID
	if leafNodeID == uuid.Nil() {
		leafNodeID = taskEventID
	}

	if !req.DeferResolutionEvent {
		resID, resErr := diamond.RecordCandidateOutcome(ctx, topology.CandidateOutcomeParams{
			AgentID:             req.Task.AgentID,
			ParentNodeID:        leafNodeID,
			CandidateID:         candidateID,
			PatchApplied:        patchApplied,
			Passed:              passed,
			VerificationSkipped: verificationSkipped,
			BaseRef:             effectiveBase,
			TargetRef:           record.TargetRef,
			Files:               fileRefs,
			Reason:              finalTrace,
		}, req.Sink)
		if resErr != nil {
			return SubAgentResult{CandidateID: candidateID, Err: resErr}
		}
		leafNodeID = resID
	}

	cand := flows.Candidate{
		ID:          candidateID,
		AgentID:     req.Task.AgentID,
		LeafNodeID:  leafNodeID,
		Passed:      passed,
		Trace:       finalTrace,
		Diff:        diff,
		Files:       files,
		RawPayload:  rawPayload,
		Instruction: req.Task.Instruction,
	}

	return SubAgentResult{
		Candidate:           cand,
		CandidateID:         candidateID,
		PatchApplied:        patchApplied,
		Passed:              passed,
		VerificationSkipped: verificationSkipped,
		Trace:               finalTrace,
		Diff:                diff,
		RawPayload:          rawPayload,
		GenNodeID:           genNodeID,
		Record:              record,
		LeafEventIDs:        []uuid.UUID{leafNodeID},
	}
}

func (r *SubAgentRunner) attemptLoop(
	ctx context.Context,
	req SubAgentRunRequest,
	effectiveBase string,
	role string,
	diamond *topology.DiamondObserver,
	sandbox workbench.CandidateSandbox,
	workerBundle cognition.ThinkBundle,
	taskEventID uuid.UUID,
	maxAttempts int,
) (bool, bool, string, string, uuid.UUID, error) {
	var finalTrace string
	var lastPayload string
	var genNodeID uuid.UUID
	anyPatchApplied := false

	var workerSpec thinkstate.ModelSpec
	var patchFormat string
	if req.Space != nil {
		workerSpec = req.Space.Config().RoleModelSpec(role)
		if strings.TrimSpace(workerSpec.Name) == "" {
			workerSpec = req.Space.Config().RoleModelSpec("manager")
		}
		patchFormat, _ = req.Space.Config().Roles.Worker.PatcherSpecForModel(workerSpec.Name, "")
	}
	healer := llm.GetHealerForModel(workerSpec.Name)
	patcher := thinkstate.ResolvePatcher(req.Space, workerSpec.Name)

	workerBundle.Trajectory.Catalyst.ID = taskEventID

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return anyPatchApplied, false, "", "", uuid.Nil(), ctxErr
		}

		if attempt > 1 {
			if anyPatchApplied {
				workerBundle.Workbench = refreshWorkbenchFromSandbox(ctx, sandbox, workerBundle.Workbench)
			}
			if req.Task.RetryPrompt != "" {
				tmpl, err := template.New("retry").Parse(req.Task.RetryPrompt)
				if err != nil {
					if r.logger != nil {
						r.logger.WarnContext(ctx, "failed to parse retry template", "error", err)
					}
				} else {
					var buf bytes.Buffer
					if execErr := tmpl.Execute(&buf, map[string]string{
						"ErrorTrace":     finalTrace,
						"BaseAgentRules": req.FlowContext.BaseAgentRules,
					}); execErr != nil {
						if r.logger != nil {
							r.logger.WarnContext(ctx, "failed to execute retry template", "error", execErr)
						}
					} else {
						workerBundle.Trajectory.Catalyst.Content = buf.String()

						retryParent := taskEventID
						if genNodeID != uuid.Nil() {
							retryParent = genNodeID
						}
						retryID, appendErr := diamond.RecordRetryPrompt(ctx, req.Task.AgentID, retryParent, buf.String(), req.Sink)
						if appendErr != nil {
							return false, false, "", "", uuid.Nil(), appendErr
						}
						taskEventID = retryID
						workerBundle.Trajectory.Catalyst.ID = retryID
					}
				}
			}
		}

		if req.Emitter != nil {
			req.Emitter.Emit(req.Task.AgentID, telemetry.Event{
				ID:        uuid.NewV7(),
				Type:      "flow_status",
				Timestamp: time.Now(),
				Message:   "Executing instructions...",
				Payload: flows.AgentTelemetry{
					FlowID:     req.FlowContext.FlowID,
					AgentID:    req.Task.AgentID,
					AgentIndex: req.AgentIndex,
					Attempt:    attempt,
				},
			})
		}

		mux := NewStreamMultiplexer(req.Sink, false)
		taskResponseID := uuid.NewV7()

		baseMeta, _ := recipeMetaFromContext(ctx)
		baseMeta.CatalystNodeID = taskEventID
		attemptCtx := WithRecipeMeta(ctx, baseMeta)

		_, err := r.turnExecutor.Execute(attemptCtx, req.FlowAddress, taskResponseID, taskEventID, workerSpec, false, req.Space, workerBundle, tools.NewRegistry(), mux, req.Gatekeeper, req.Emitter)
		if err != nil {
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				if ctx.Err() != nil {
					return anyPatchApplied, false, "", "", uuid.Nil(), ctx.Err()
				}
				return anyPatchApplied, false, "", "", uuid.Nil(), err
			}
			return anyPatchApplied, false, fmt.Sprintf("Execution Error: %v", err), "", uuid.Nil(), nil
		}

		lastPayload = mux.Text()
		trimmedPayload := strings.TrimSpace(lastPayload)
		if trimmedPayload == "" {
			finalTrace = "Patch Error: worker model returned empty response"
			if req.Emitter != nil {
				req.Emitter.Emit(req.Task.AgentID, telemetry.Event{
					ID:        uuid.NewV7(),
					Type:      "flow_error",
					Timestamp: time.Now(),
					Message:   "Worker returned empty response",
					Payload: flows.AgentTelemetry{
						FlowID:     req.FlowContext.FlowID,
						AgentID:    req.Task.AgentID,
						AgentIndex: req.AgentIndex,
						Attempt:    attempt,
						Trace:      finalTrace,
					},
				})
			}
			continue
		}

		genNodeID = taskResponseID

		mut := thinkgraph.MetadataMutation{Metadata: map[string]string{"agent_id": req.Task.AgentID}}
		mut.TargetID = taskResponseID
		mut.Type = thinkgraph.MutationMetadata
		mut.Timestamp = time.Now().UTC()
		if err := r.broadcaster.MutateAndStream(ctx, req.FlowAddress, mut, taskResponseID, req.Sink); err != nil {
			return anyPatchApplied, false, "", "", uuid.Nil(), fmt.Errorf("mutating agent metadata on response node: %w", err)
		}

		healedPayload := lastPayload
		isJSONPayload := patchFormat == thinkstate.PatchFormatASTJSON ||
			strings.HasPrefix(trimmedPayload, "{") ||
			strings.HasPrefix(trimmedPayload, "```json")
		if healer != nil && isJSONPayload {
			if healed, modified := healer.Heal(lastPayload); modified {
				if r.logger != nil {
					r.logger.InfoContext(ctx, "healed worker LLM response before patching", "agent_id", req.Task.AgentID, "model", workerSpec.Name, "attempt", attempt)
				}
				healedPayload = healed
			}
		}

		adoptedSelections, hasAdditionalPatches, hasAdopt := candidate.ParseAdoptFilesEnvelope(healedPayload)
		if hasAdopt {
			if _, adoptErr := candidate.ApplyCandidateFileSelectionsOnBranch(ctx, sandbox, r.service, req.ChatSession, effectiveBase, req.SourceCandidates, adoptedSelections); adoptErr != nil {
				finalTrace = fmt.Sprintf("Adopt Files Error: %v", adoptErr)
				if req.Emitter != nil {
					req.Emitter.Emit(req.Task.AgentID, telemetry.Event{
						ID:        uuid.NewV7(),
						Type:      "flow_error",
						Timestamp: time.Now(),
						Message:   "Adopting candidate files failed",
						Payload: flows.AgentTelemetry{
							FlowID:     req.FlowContext.FlowID,
							AgentID:    req.Task.AgentID,
							AgentIndex: req.AgentIndex,
							Attempt:    attempt,
							Trace:      finalTrace,
						},
					})
				}
				continue
			}
		}

		if patcher != nil && (!hasAdopt || hasAdditionalPatches) {
			if applyErr := patcher.Apply(ctx, sandbox, healedPayload); applyErr != nil {
				finalTrace = fmt.Sprintf("Patch Error: %v", applyErr)
				if req.Emitter != nil {
					req.Emitter.Emit(req.Task.AgentID, telemetry.Event{
						ID:        uuid.NewV7(),
						Type:      "flow_error",
						Timestamp: time.Now(),
						Message:   "Patch application failed",
						Payload: flows.AgentTelemetry{
							FlowID:     req.FlowContext.FlowID,
							AgentID:    req.Task.AgentID,
							AgentIndex: req.AgentIndex,
							Attempt:    attempt,
							Trace:      finalTrace,
						},
					})
				}
				continue
			}
		}

		anyPatchApplied = true

		if sandbox != nil {
			if applyErr := sandbox.ApplyDraft(ctx, fmt.Sprintf("attempt %d", attempt)); applyErr != nil {
				return anyPatchApplied, false, "", "", uuid.Nil(), fmt.Errorf("applying sandbox draft on attempt %d: %w", attempt, applyErr)
			}
		}

		if thinkstate.EffectiveVerifyLevel(ctx) == thinkstate.VerifyLevelNone {
			return true, true, "", lastPayload, genNodeID, nil
		}

		if req.Emitter != nil {
			req.Emitter.Emit(req.Task.AgentID, telemetry.Event{
				ID:        uuid.NewV7(),
				Type:      "flow_status",
				Timestamp: time.Now(),
				Message:   "Running tests and verification...",
				Payload: flows.AgentTelemetry{
					FlowID:     req.FlowContext.FlowID,
					AgentID:    req.Task.AgentID,
					AgentIndex: req.AgentIndex,
					Attempt:    attempt,
				},
			})
		}

		if req.Space != nil && req.Space.Verifier() != nil {
			err = req.Space.Verifier().Verify(ctx, sandbox)
			if err == nil {
				return true, true, "", lastPayload, genNodeID, nil
			}
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				if ctx.Err() != nil {
					return anyPatchApplied, false, "", "", uuid.Nil(), ctx.Err()
				}
				return anyPatchApplied, false, "", "", uuid.Nil(), err
			}
			finalTrace = err.Error()

			if req.Emitter != nil {
				req.Emitter.Emit(req.Task.AgentID, telemetry.Event{
					ID:        uuid.NewV7(),
					Type:      "flow_error",
					Timestamp: time.Now(),
					Message:   "Verification failed",
					Payload: flows.AgentTelemetry{
						FlowID:     req.FlowContext.FlowID,
						AgentID:    req.Task.AgentID,
						AgentIndex: req.AgentIndex,
						Attempt:    attempt,
						Trace:      finalTrace,
					},
				})
			}
		} else {
			return true, true, "", lastPayload, genNodeID, nil
		}
	}

	return anyPatchApplied, false, finalTrace, lastPayload, genNodeID, nil
}