package steps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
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

const (
	challengeVerdictPassed  = flows.ChallengeVerdict("passed")
	challengeVerdictSkipped = flows.ChallengeVerdict("skipped")
)

type ChallengeStep struct {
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

func NewChallengeStep(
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
) *ChallengeStep {
	if broadcaster == nil && service != nil {
		broadcaster = topology.NewBroadcasterFromService(logger, service)
	}
	return &ChallengeStep{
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

func (s *ChallengeStep) Action() flows.FlowAction {
	return flows.ActionChallenge
}

func (s *ChallengeStep) resolveVerifyLevel(ctx context.Context, spaceID string, thinkStateID string, cfg thinkstate.Config) thinkstate.LocalVerifyLevel {
	if explicit, ok := thinkstate.ContextVerifyLevel(ctx); ok {
		return explicit
	}
	if s.service == nil || strings.TrimSpace(spaceID) == "" {
		return thinkstate.VerifyLevelFull
	}
	statePath := filepath.Join(s.service.WorkspaceRoot(), strings.TrimSpace(spaceID), "space.json")
	raw, err := os.ReadFile(statePath)
	if err != nil {
		return thinkstate.VerifyLevelFull
	}
	var st thinkspace.SpaceState
	if json.Unmarshal(raw, &st) != nil {
		return thinkstate.VerifyLevelFull
	}
	return st.EffectiveRootVerifyLevel(s.service.SourceRoot(), thinkStateID, cfg)
}

func (s *ChallengeStep) recordSkippedChallengeNode(
	ctx context.Context,
	execCtx *flows.ExecutionContext,
	reason string,
) uuid.UUID {
	targetSubGraph := execCtx.FlowAddress
	if targetSubGraph == nil {
		targetSubGraph = execCtx.ParentAddress
	}
	if s.broadcaster == nil || targetSubGraph == nil {
		return uuid.Nil()
	}
	ev := thinkgraph.NewEvent(thinkgraph.EventSystem, reason)
	ev.Tags = []string{"challenge", "skipped"}
	ev.Metadata = map[string]string{
		"challenge_status": "skipped",
		"verdict":          string(challengeVerdictSkipped),
	}
	parentID := execCtx.State.LastJoinNodeID
	if parentID == uuid.Nil() {
		parentID = execCtx.TurnID
	}
	if parentID != uuid.Nil() {
		ev.Edges = map[string]string{"parent_id": parentID.String()}
	}
	if err := s.broadcaster.AppendAndStream(ctx, targetSubGraph, ev, s.sink); err != nil {
		if s.logger != nil {
			s.logger.WarnContext(ctx, "failed appending skipped challenge node to graph", "error", err)
		}
		return uuid.Nil()
	}
	return ev.ID
}

func (s *ChallengeStep) resolveBaseBranch(execCtx *flows.ExecutionContext) string {
	if execCtx != nil && strings.TrimSpace(execCtx.BaseBranch) != "" {
		return strings.TrimSpace(execCtx.BaseBranch)
	}
	if s.tracker != nil {
		return s.tracker.BaseBranch()
	}
	if s.service != nil {
		return s.service.DefaultBranch()
	}
	return workbench.DefaultBaseBranch
}

func (s *ChallengeStep) resolveRetention(
	space thinkstate.ThinkState,
	execCtx *flows.ExecutionContext,
	spec *flows.ChallengeSpec,
) thinkstate.ChallengeRetention {
	if spec != nil {
		if r := thinkstate.NormalizeChallengeRetention(thinkstate.ChallengeRetention(spec.Retention)); r != "" {
			return r
		}
	}
	if execCtx != nil {
		if r := thinkstate.NormalizeChallengeRetention(thinkstate.ChallengeRetention(execCtx.State.ChallengeRetention)); r != "" {
			return r
		}
	}
	if provider, ok := s.session.(ChallengeRetentionProvider); ok {
		if r := thinkstate.NormalizeChallengeRetention(provider.ChallengeRetention()); r != "" {
			return r
		}
	}
	if space != nil {
		if r := thinkstate.NormalizeChallengeRetention(space.Config().Challenge.DefaultRetention); r != "" {
			return r
		}
	}
	return thinkstate.ChallengeRetentionKeepOnFix
}

func pickChallengeTargetCandidate(execCtx *flows.ExecutionContext, tracker *candidate.CandidateTracker, explicitID string) (flows.Candidate, bool) {
	var pool []flows.Candidate
	if execCtx != nil && execCtx.State.Synthesized != nil && execCtx.State.Synthesized.ID != "" {
		pool = append(pool, *execCtx.State.Synthesized)
	}
	if execCtx != nil && len(execCtx.State.Candidates) > 0 {
		pool = append(pool, execCtx.State.Candidates...)
	}
	if len(pool) == 0 && tracker != nil {
		pool = tracker.Candidates()
	}

	normExplicit := candidate.NormalizeID(explicitID)
	if normExplicit != "" {
		for _, c := range pool {
			if candidate.NormalizeID(c.ID) == normExplicit {
				return c, true
			}
		}
		return flows.Candidate{ID: normExplicit, AgentID: normExplicit, Passed: true}, true
	}

	for _, c := range pool {
		if c.Passed {
			return c, true
		}
	}
	if len(pool) > 0 {
		return pool[0], true
	}
	return flows.Candidate{}, false
}

func collectTargetPaths(cand flows.Candidate, state flows.FlowState) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(p string) {
		clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(p)))
		if clean == "" || clean == "." || seen[clean] {
			return
		}
		seen[clean] = true
		out = append(out, clean)
	}
	for p := range cand.Files {
		add(p)
	}
	for _, t := range state.InitialTasks {
		for _, p := range t.TargetFiles {
			add(p)
		}
	}
	if state.EpicPlan != nil {
		for _, wp := range state.EpicPlan.Packages {
			for _, p := range wp.TargetFiles {
				add(p)
			}
		}
	}
	return out
}

func collectChallengeFilesFromSandbox(ctx context.Context, logger *slog.Logger, sb workbench.CandidateSandbox, challenger thinkstate.Challenger, paths []string) map[string][]byte {
	found := make(map[string][]byte)
	for _, p := range paths {
		clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(p)))
		if clean == "" || !challenger.IsChallengeFile(clean) {
			continue
		}
		raw, err := sb.ReadFile(ctx, clean)
		if err != nil {
			if logger != nil && !errors.Is(err, os.ErrNotExist) {
				logger.WarnContext(ctx, "failed reading adversarial test file from sandbox", "path", clean, "error", err)
			}
			continue
		}
		if len(raw) > 0 {
			found[clean] = raw
		}
	}
	return found
}

func removeChallengeFilesFromSandbox(ctx context.Context, logger *slog.Logger, sb workbench.CandidateSandbox, challenger thinkstate.Challenger, paths []string) {
	for _, p := range paths {
		clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(p)))
		if clean == "" || !challenger.IsChallengeFile(clean) {
			continue
		}
		if err := sb.RemoveFile(ctx, clean); err != nil && logger != nil && !errors.Is(err, os.ErrNotExist) {
			logger.WarnContext(ctx, "failed removing ephemeral adversarial test file from sandbox", "path", clean, "error", err)
		}
	}
}

func (s *ChallengeStep) Execute(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
	if execCtx == nil || execCtx.ParentAddress == nil {
		return flows.StepOutcome{}, fmt.Errorf("parent chat address is nil")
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

	space, exists := effectiveRegistry.GetThinkState(activeThinkState)
	if !exists {
		return flows.StepOutcome{}, fmt.Errorf("think state configuration not found: %s", activeThinkState)
	}
	prov, provOK := effectiveRegistry.GetProvenance(activeThinkState)
	if !provOK && s.logger != nil {
		s.logger.DebugContext(ctx, "no explicit YAML provenance recorded for think state", "think_state", activeThinkState)
	}

	challenger := thinkstate.ResolveChallenger(space)
	if challenger == nil {
		return flows.StepOutcome{
			StepID:        directive.StepID,
			Text:          fmt.Sprintf("Adversarial black-box testing is not enabled for ThinkState %q.", activeThinkState),
			ChallengeDone: true,
		}, nil
	}

	tsCfg := space.Config()
	verifyLevel := s.resolveVerifyLevel(ctx, execCtx.ParentAddress.ProjectID, activeThinkState, tsCfg)
	if !tsCfg.Challenge.CanRunAtLevel(verifyLevel) {
		skipMsg := fmt.Sprintf("Adversarial challenge skipped: verification level %q does not execute untrusted challenge commands for ThinkState %q.", verifyLevel, activeThinkState)
		skippedNodeID := s.recordSkippedChallengeNode(ctx, execCtx, skipMsg)
		if execCtx.Emitter != nil {
			execCtx.Emitter.Emit("manager", telemetry.Event{
				ID:        uuid.NewV7(),
				Type:      "flow_status",
				Timestamp: time.Now(),
				Message:   skipMsg,
			})
		}
		return flows.StepOutcome{
			StepID:        directive.StepID,
			Text:          skipMsg,
			NodeID:        skippedNodeID,
			ChallengeDone: true,
			ChallengeDecision: &flows.ChallengeDecision{
				Verdict:   challengeVerdictSkipped,
				Rationale: skipMsg,
				Summary:   skipMsg,
			},
		}, nil
	}

	if s.bundleAssembler == nil || s.turnExecutor == nil {
		return flows.StepOutcome{}, fmt.Errorf("bundle assembler and turn executor are required when Challenger is enabled")
	}

	var spec flows.ChallengeSpec
	if directive.Challenge != nil {
		spec = *directive.Challenge
	}
	retention := s.resolveRetention(space, execCtx, &spec)

	targetCand, ok := pickChallengeTargetCandidate(execCtx, s.tracker, spec.CandidateID)
	if !ok || candidate.NormalizeID(targetCand.ID) == "" {
		return flows.StepOutcome{
			StepID:        directive.StepID,
			Text:          "No candidate available for adversarial black-box audit.",
			ChallengeDone: true,
		}, nil
	}
	normTargetID := candidate.NormalizeID(targetCand.ID)
	baseBranch := s.resolveBaseBranch(execCtx)

	effectiveGatekeeper := s.gatekeeper
	if s.session != nil {
		effectiveGatekeeper = s.session.WrapPolicyGatekeeper(effectiveGatekeeper)
	}

	if execCtx.Emitter != nil {
		execCtx.Emitter.Emit("manager", telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "flow_status",
			Timestamp: time.Now(),
			Message:   fmt.Sprintf("Running blindfolded adversarial audit on candidate/%s (retention=%s)...", normTargetID, retention),
		})
	}

	challengeCandID := fmt.Sprintf("%s-chal-%s", normTargetID, uuid.NewV7().String()[:8])
	sb, err := s.service.SpawnSandboxOnBranch(ctx, execCtx.ParentAddress.ChatID, baseBranch, challengeCandID)
	if err != nil {
		return flows.StepOutcome{}, fmt.Errorf("spawning adversarial challenge sandbox: %w", err)
	}
	defer func() {
		tdCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), subFlowCleanupTimeout)
		defer cancel()
		if tdErr := sb.TearDown(tdCtx); tdErr != nil && s.logger != nil {
			s.logger.WarnContext(tdCtx, "failed tearing down adversarial challenge sandbox", "candidate", challengeCandID, "error", tdErr)
		}
	}()

	for filePath, fileContent := range targetCand.Files {
		if !challenger.IsChallengeFile(filePath) {
			if writeErr := sb.WriteFile(ctx, filePath, []byte(fileContent)); writeErr != nil {
				return flows.StepOutcome{}, fmt.Errorf("materializing candidate file %s in challenge sandbox: %w", filePath, writeErr)
			}
		}
	}

	targetPaths := collectTargetPaths(targetCand, execCtx.State)
	publicSurface, surfErr := challenger.ExtractPublicSurface(ctx, sb, targetPaths)
	if surfErr != nil {
		return flows.StepOutcome{}, fmt.Errorf("extracting public surface for challenger: %w", surfErr)
	}

	challengerPersona := tsCfg.RoleSystemPrompt("challenger")
	challengerSpec := tsCfg.RoleModelSpec("challenger")

	var digestBuilder strings.Builder
	if strings.TrimSpace(execCtx.State.Prompt) != "" {
		fmt.Fprintf(&digestBuilder, "Original Request / Intention:\n%s\n\n", strings.TrimSpace(execCtx.State.Prompt))
	}
	if execCtx.State.EpicPlan != nil && strings.TrimSpace(execCtx.State.EpicPlan.Invariants) != "" {
		fmt.Fprintf(&digestBuilder, "Architectural Invariants:\n%s\n\n", strings.TrimSpace(execCtx.State.EpicPlan.Invariants))
	}
	if strings.TrimSpace(spec.Prompt) != "" {
		fmt.Fprintf(&digestBuilder, "Additional Challenge Focus:\n%s\n\n", strings.TrimSpace(spec.Prompt))
	}
	if publicSurface != "" {
		fmt.Fprintf(&digestBuilder, "Black-Box Public API Surface (Implementation Bodies Omitted):\n%s\n", publicSurface)
	}

	chalBundle := s.bundleAssembler.AssembleWorkerBundle(
		ctx,
		execCtx.ParentAddress.ProjectID,
		space,
		challengerPersona,
		digestBuilder.String(),
		"Write external black-box *_adversarial_test.go tests targeting boundary inputs, concurrency races, and behavioral invariants against the public surface.",
		nil,
	)
	chalPatcher := challenger.ChallengePatcher(challengerSpec.Name)
	chalBundle.Rules.FormattingConstraints = chalPatcher.SystemInstructions()

	targetSubGraph := execCtx.FlowAddress
	if targetSubGraph == nil {
		targetSubGraph = execCtx.ParentAddress
	}
	chalNodeID := uuid.NewV7()
	parentNodeID := execCtx.State.LastJoinNodeID
	if parentNodeID == uuid.Nil() {
		parentNodeID = execCtx.TurnID
	}

	chalCtx := turn.WithRecipeMeta(ctx, cognition.RecipeTurnMeta{
		TargetNodeID:   chalNodeID,
		CatalystNodeID: parentNodeID,
		SubGraphName:   targetSubGraph.SubGraph.Name,
		Role:           "challenger",
		ModelFamily:    challengerSpec.Family,
		Model:          challengerSpec.Name,
		Thinking:       challengerSpec.Thinking,
		ThinkState:     activeThinkState,
		ConfigScope:    string(prov.Scope),
		ConfigRawYAML:  prov.RawYAML,
	})

	chalMux := turn.NewStreamMultiplexer(s.sink, false)
	if _, execErr := s.turnExecutor.Execute(
		chalCtx,
		targetSubGraph,
		chalNodeID,
		parentNodeID,
		challengerSpec,
		false,
		space,
		chalBundle,
		tools.NewRegistry(),
		chalMux,
		effectiveGatekeeper,
		execCtx.Emitter,
	); execErr != nil {
		return flows.StepOutcome{}, fmt.Errorf("challenger execution failed: %w", execErr)
	}

	rawChalPayload := strings.TrimSpace(chalMux.Text())
	var generatedPaths []string
	if rawChalPayload != "" {
		healed := rawChalPayload
		if h, mod := llm.DefaultJSONHealer().Heal(rawChalPayload); mod {
			healed = h
		}
		if patchErr := chalPatcher.Apply(ctx, sb, healed); patchErr != nil {
			return flows.StepOutcome{}, fmt.Errorf("applying adversarial test patch: %w", patchErr)
		}

		var env struct {
			Patches []struct {
				File string `json:"file"`
			} `json:"patches"`
		}
		if json.Unmarshal([]byte(healed), &env) == nil {
			for _, p := range env.Patches {
				clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(p.File)))
				if challenger.IsChallengeFile(clean) {
					generatedPaths = append(generatedPaths, clean)
				}
			}
		}
	}

	challengeSuiteBytes := collectChallengeFilesFromSandbox(ctx, s.logger, sb, challenger, generatedPaths)
	lockedPaths := make([]string, 0, len(challengeSuiteBytes))
	for p := range challengeSuiteBytes {
		lockedPaths = append(lockedPaths, p)
	}

	chalVerifyErr := challenger.ChallengeVerifier().Verify(ctx, sb)
	if chalVerifyErr == nil {
		finalSummary := fmt.Sprintf("Adversarial audit passed against candidate/%s (%d test file(s)).", normTargetID, len(lockedPaths))
		var outCands []flows.Candidate

		if retention == thinkstate.ChallengeRetentionKeepAlways && len(challengeSuiteBytes) > 0 {
			for p, b := range challengeSuiteBytes {
				if writeErr := sb.WriteFile(ctx, p, b); writeErr != nil {
					return flows.StepOutcome{}, fmt.Errorf("writing retained adversarial suite file %s: %w", p, writeErr)
				}
			}
			if err := sb.ApplyDraft(ctx, "test(adversarial): retain black-box test suite"); err != nil {
				return flows.StepOutcome{}, fmt.Errorf("committing retained adversarial suite: %w", err)
			}
			if err := sb.DeliverForReview(ctx); err != nil {
				return flows.StepOutcome{}, fmt.Errorf("delivering retained adversarial suite: %w", err)
			}

			filesCopy := make(map[string]string, len(targetCand.Files)+len(challengeSuiteBytes))
			for k, v := range targetCand.Files {
				filesCopy[k] = v
			}
			for p, b := range challengeSuiteBytes {
				filesCopy[p] = string(b)
			}
			newDiff, diffErr := s.service.ReadCandidateOnBranch(ctx, execCtx.ParentAddress, baseBranch, challengeCandID)
			if diffErr != nil && s.logger != nil {
				s.logger.WarnContext(ctx, "failed reading candidate diff for retained adversarial suite", "candidate", challengeCandID, "error", diffErr)
			}
			keptCand := flows.Candidate{
				ID:         challengeCandID,
				AgentID:    targetCand.AgentID,
				LeafNodeID: chalNodeID,
				Passed:     true,
				Diff:       newDiff,
				Files:      filesCopy,
			}
			if s.tracker != nil {
				s.tracker.RegisterCandidate(keptCand)
				if retireErr := s.tracker.RetireMergedCandidate(ctx, normTargetID, "Superseded by candidate with retained adversarial suite", nil); retireErr != nil && s.logger != nil {
					s.logger.WarnContext(ctx, "failed retiring superseded candidate after retaining adversarial suite", "candidate", normTargetID, "error", retireErr)
				}
			}
			outCands = []flows.Candidate{keptCand}
		}

		return flows.StepOutcome{
			StepID:             directive.StepID,
			Text:               finalSummary,
			NodeID:             chalNodeID,
			Candidates:         outCands,
			ChallengeRetention: string(retention),
			ChallengeDone:      true,
			ChallengeDecision: &flows.ChallengeDecision{
				Verdict:   challengeVerdictPassed,
				Rationale: "All adversarial black-box checks passed.",
				Summary:   finalSummary,
			},
		}, nil
	}

	arbRole := "wave_reviewer"
	arbPersona := tsCfg.RoleSystemPrompt(arbRole)
	arbSpec := tsCfg.RoleModelSpec(arbRole)

	var arbPromptBuilder strings.Builder
	arbPromptBuilder.WriteString("A black-box adversarial test suite ran against the candidate implementation and reported failures.\n")
	arbPromptBuilder.WriteString("Classify the failure by invoking `adjudicate_challenge` as either:\n")
	arbPromptBuilder.WriteString("- `real_bug`: genuine panic, data race, wrong state transition, or violated contract in the implementation (include concrete `bug_critique` instructing the worker to fix the code AND add regression coverage to the standard `*_test.go` file).\n")
	arbPromptBuilder.WriteString("- `spec_ambiguity`: over-opinionated test assumption (such as an unmandated status code or format) where the implementation is valid.\n\n")
	fmt.Fprintf(&arbPromptBuilder, "### Adversarial Failure Trace\n```\n%s\n```\n\n", strings.TrimSpace(chalVerifyErr.Error()))
	for p, b := range challengeSuiteBytes {
		fmt.Fprintf(&arbPromptBuilder, "### Adversarial Test File `%s`\n```go\n%s\n```\n\n", p, string(b))
	}
	arbPromptBuilder.WriteString("### Candidate Implementation & Diff\n")
	arbPromptBuilder.WriteString(candidate.ProjectCandidateForSpace(ctx, space, targetCand))

	arbBundle := s.bundleAssembler.AssembleWorkerBundle(
		ctx,
		execCtx.ParentAddress.ProjectID,
		space,
		arbPersona,
		digestBuilder.String(),
		arbPromptBuilder.String(),
		nil,
	)
	arbBundle.Rules.FormattingConstraints = ""

	arbTools := tools.NewRegistry()
	arbTools.Register(tools.NewAdjudicateChallengeTool())

	arbNodeID := uuid.NewV7()
	arbCtx := turn.WithRecipeMeta(ctx, cognition.RecipeTurnMeta{
		TargetNodeID:   arbNodeID,
		CatalystNodeID: chalNodeID,
		SubGraphName:   targetSubGraph.SubGraph.Name,
		Role:           arbRole,
		ModelFamily:    arbSpec.Family,
		Model:          arbSpec.Name,
		Thinking:       arbSpec.Thinking,
		ThinkState:     activeThinkState,
		ConfigScope:    string(prov.Scope),
		ConfigRawYAML:  prov.RawYAML,
	})

	arbMux := turn.NewStreamMultiplexer(s.sink, false)
	arbSig, arbErr := s.turnExecutor.Execute(
		arbCtx,
		targetSubGraph,
		arbNodeID,
		chalNodeID,
		arbSpec,
		false,
		space,
		arbBundle,
		arbTools,
		arbMux,
		effectiveGatekeeper,
		execCtx.Emitter,
	)
	if arbErr != nil {
		return flows.StepOutcome{}, fmt.Errorf("challenge arbitrator failed: %w", arbErr)
	}

	var decision flows.ChallengeDecision
	if chalSig, ok := arbSig.(*signals.SignalAdjudicateChallenge); ok {
		decision = chalSig.Decision
	} else {
		if s.logger != nil {
			s.logger.WarnContext(ctx, "challenge arbitrator completed without invoking adjudicate_challenge; defaulting to real_bug repair",
				"candidate", normTargetID,
				"raw_response_len", arbMux.Len(),
			)
		}
		decision = flows.ChallengeDecision{
			Verdict:     flows.ChallengeVerdictRealBug,
			Rationale:   strings.TrimSpace(arbMux.Text()),
			BugCritique: strings.TrimSpace(chalVerifyErr.Error()),
			Summary:     "Adversarial test failure classified as real_bug (fallback).",
		}
	}

	if decision.Verdict != flows.ChallengeVerdictRealBug {
		summary := decision.Summary
		if summary == "" {
			summary = fmt.Sprintf("Adversarial test failure treated as spec ambiguity: %s", decision.Rationale)
		}
		return flows.StepOutcome{
			StepID:             directive.StepID,
			Text:               summary,
			NodeID:             arbNodeID,
			ChallengeRetention: string(retention),
			ChallengeDone:      true,
			ChallengeDecision:  &decision,
		}, nil
	}

	repairSpec := tsCfg.RoleModelSpec("worker")
	repairPersona := tsCfg.RoleSystemPrompt("worker")
	repairPatcher := challenger.LockedRepairPatcher(repairSpec.Name, lockedPaths)

	var repairDigest strings.Builder
	repairDigest.WriteString(digestBuilder.String())
	fmt.Fprintf(&repairDigest, "\n### Confirmed Adversarial Bug & Failure Trace\nCritique: %s\n\nTrace:\n```\n%s\n```\n",
		decision.BugCritique, strings.TrimSpace(chalVerifyErr.Error()))
	for p, b := range challengeSuiteBytes {
		fmt.Fprintf(&repairDigest, "\n### Locked Adversarial Test `%s` (MUST PASS; DO NOT MODIFY)\n```go\n%s\n```\n", p, string(b))
	}

	var repairItems []cognition.WorkbenchItem
	for _, p := range targetPaths {
		if challenger.IsChallengeFile(p) {
			continue
		}
		if raw, rErr := sb.ReadFile(ctx, p); rErr == nil {
			repairItems = append(repairItems, cognition.WorkbenchItem{Path: p, Content: string(raw)})
		}
	}

	repairBundle := s.bundleAssembler.AssembleWorkerBundle(
		ctx,
		execCtx.ParentAddress.ProjectID,
		space,
		repairPersona,
		repairDigest.String(),
		fmt.Sprintf("Fix the real bug identified by adversarial testing: %s\nAlso add or update idiomatic unit test assertions in the package's standard *_test.go file so local tests cover this case.", decision.BugCritique),
		repairItems,
	)
	repairBundle.Rules.FormattingConstraints = repairPatcher.SystemInstructions()

	repairNodeID := uuid.NewV7()
	repairCtx := turn.WithRecipeMeta(ctx, cognition.RecipeTurnMeta{
		TargetNodeID:   repairNodeID,
		CatalystNodeID: arbNodeID,
		SubGraphName:   targetSubGraph.SubGraph.Name,
		Role:           "worker",
		ModelFamily:    repairSpec.Family,
		Model:          repairSpec.Name,
		Thinking:       repairSpec.Thinking,
		ThinkState:     activeThinkState,
		ConfigScope:    string(prov.Scope),
		ConfigRawYAML:  prov.RawYAML,
	})

	repairMux := turn.NewStreamMultiplexer(s.sink, false)
	if _, repErr := s.turnExecutor.Execute(
		repairCtx,
		targetSubGraph,
		repairNodeID,
		arbNodeID,
		repairSpec,
		false,
		space,
		repairBundle,
		tools.NewRegistry(),
		repairMux,
		effectiveGatekeeper,
		execCtx.Emitter,
	); repErr != nil {
		return flows.StepOutcome{}, fmt.Errorf("adversarial repair worker failed: %w", repErr)
	}

	if rawRepair := strings.TrimSpace(repairMux.Text()); rawRepair != "" {
		healed := rawRepair
		if h, mod := llm.DefaultJSONHealer().Heal(rawRepair); mod {
			healed = h
		}
		if patchErr := repairPatcher.Apply(ctx, sb, healed); patchErr != nil {
			return flows.StepOutcome{}, fmt.Errorf("applying adversarial repair patch: %w", patchErr)
		}
	}

	if postRepErr := challenger.ChallengeVerifier().Verify(ctx, sb); postRepErr != nil {
		failMsg := fmt.Sprintf("Adversarial repair attempt did not pass verification: %v", postRepErr)
		if s.logger != nil {
			s.logger.WarnContext(ctx, "adversarial repair failed verification; marking surviving candidate unverified",
				"candidate", normTargetID,
				"error", postRepErr,
			)
		}
		flaggedCand := targetCand
		flaggedCand.Passed = false
		flaggedCand.Trace = failMsg
		var updatedPool []flows.Candidate
		if execCtx != nil && len(execCtx.State.Candidates) > 0 {
			for _, c := range execCtx.State.Candidates {
				if candidate.NormalizeID(c.ID) == normTargetID {
					updatedPool = append(updatedPool, flaggedCand)
				} else {
					updatedPool = append(updatedPool, c)
				}
			}
		} else {
			updatedPool = []flows.Candidate{flaggedCand}
		}
		return flows.StepOutcome{
			StepID:             directive.StepID,
			Text:               failMsg,
			NodeID:             repairNodeID,
			Candidates:         updatedPool,
			ChallengeRetention: string(retention),
			ChallengeDone:      true,
			ChallengeDecision:  &decision,
		}, nil
	}

	finalChallengeBytes := collectChallengeFilesFromSandbox(ctx, s.logger, sb, challenger, lockedPaths)

	if retention == thinkstate.ChallengeRetentionEphemeral {
		removeChallengeFilesFromSandbox(ctx, s.logger, sb, challenger, lockedPaths)
		if space.Verifier() != nil {
			if baseVerErr := space.Verifier().Verify(ctx, sb); baseVerErr != nil {
				failMsg := fmt.Sprintf("Standard verification failed after stripping ephemeral adversarial tests: %v", baseVerErr)
				return flows.StepOutcome{
					StepID:             directive.StepID,
					Text:               failMsg,
					NodeID:             repairNodeID,
					ChallengeRetention: string(retention),
					ChallengeDone:      true,
					ChallengeDecision:  &decision,
				}, nil
			}
		}
	}

	if err := sb.ApplyDraft(ctx, "fix(adversarial): resolve real bug caught by black-box audit"); err != nil {
		return flows.StepOutcome{}, fmt.Errorf("committing adversarial repair draft: %w", err)
	}
	if err := sb.DeliverForReview(ctx); err != nil {
		return flows.StepOutcome{}, fmt.Errorf("delivering adversarial repair candidate: %w", err)
	}

	repairedFiles := make(map[string]string)
	for _, p := range targetPaths {
		if retention == thinkstate.ChallengeRetentionEphemeral && challenger.IsChallengeFile(p) {
			continue
		}
		if raw, rErr := sb.ReadFile(ctx, p); rErr == nil {
			repairedFiles[p] = string(raw)
		}
	}
	if retention != thinkstate.ChallengeRetentionEphemeral {
		for p, b := range finalChallengeBytes {
			repairedFiles[p] = string(b)
		}
	}

	repairedDiff, diffErr := s.service.ReadCandidateOnBranch(ctx, execCtx.ParentAddress, baseBranch, challengeCandID)
	if diffErr != nil && s.logger != nil {
		s.logger.WarnContext(ctx, "failed reading diff on adversarially repaired candidate", "candidate", challengeCandID, "error", diffErr)
	}
	repairedCand := flows.Candidate{
		ID:         challengeCandID,
		AgentID:    targetCand.AgentID,
		LeafNodeID: repairNodeID,
		Passed:     true,
		Diff:       repairedDiff,
		Files:      repairedFiles,
	}
	if s.tracker != nil {
		s.tracker.RegisterCandidate(repairedCand)
		if retireErr := s.tracker.RetireMergedCandidate(ctx, normTargetID, "Superseded by adversarially repaired candidate", nil); retireErr != nil && s.logger != nil {
			s.logger.WarnContext(ctx, "failed retiring superseded candidate after adversarial repair", "candidate", normTargetID, "error", retireErr)
		}
	}

	doneMsg := decision.Summary
	if doneMsg == "" {
		doneMsg = fmt.Sprintf("Adversarial audit caught and repaired real bug on candidate/%s.", challengeCandID)
	}

	return flows.StepOutcome{
		StepID:             directive.StepID,
		Text:               doneMsg,
		NodeID:             repairNodeID,
		Candidates:         []flows.Candidate{repairedCand},
		ChallengeRetention: string(retention),
		ChallengeDone:      true,
		ChallengeDecision:  &decision,
	}, nil
}