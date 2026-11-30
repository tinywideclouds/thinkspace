package turn

import (
	"context"
	"encoding/json"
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
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// ChallengeStep executes ActionChallenge directives for ThinkStates implementing thinkstate.Challenger:
//  1. Forks a workspace off the target candidate branch and extracts ONLY exported public signatures
//     (blindfolded from implementation bodies) so the challenger role writes hostile black-box tests.
//  2. Runs the Challenger's bounded verification suite.
//  3. If hostile tests fail, invokes the arbitrator role (wave_reviewer) via adjudicate_challenge to
//     separate "spec_ambiguity" false positives from genuine "real_bug" defects.
//  4. On "real_bug", runs a repair pass with write-locked *_adversarial_test.go files so the worker
//     fixes the implementation and standard *_test.go unit tests, then applies ChallengeRetention
//     ("ephemeral" strips adversarial harness files; "keep_on_fix" keeps them when a real bug was fixed;
//     "keep_always" retains passing adversarial test files).
type ChallengeStep struct {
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

func NewChallengeStep(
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
		if execCtx.ParentAddress != nil && s.service != nil && s.service.WorkspaceRoot() != "" {
			mgr := thinkspace.NewServiceManager(s.logger, s.service.WorkspaceRoot(), func(string) workbench.Versioner { return nil }, nil)
			if settings, err := mgr.GetSpaceSettings(execCtx.ParentAddress.ProjectID); err == nil {
				if r := thinkstate.NormalizeChallengeRetention(thinkstate.ChallengeRetention(settings.ChallengeRetention)); r != "" {
					return r
				}
			}
		}
	}
	if space != nil {
		if r := thinkstate.NormalizeChallengeRetention(space.Config().Challenge.DefaultRetention); r != "" {
			return r
		}
	}
	return thinkstate.ChallengeRetentionKeepOnFix
}

func pickChallengeTargetCandidate(execCtx *flows.ExecutionContext, tracker *CandidateTracker, explicitID string) (flows.Candidate, bool) {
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

	normExplicit := normalizeCandidateID(explicitID)
	if normExplicit != "" {
		for _, c := range pool {
			if normalizeCandidateID(c.ID) == normExplicit {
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

func collectChallengeFilesFromSandbox(ctx context.Context, sb workbench.CandidateSandbox, challenger thinkstate.Challenger, candidates []string) map[string][]byte {
	found := make(map[string][]byte)
	for _, p := range candidates {
		clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(p)))
		if clean == "" || !challenger.IsChallengeFile(clean) {
			continue
		}
		if raw, err := sb.ReadFile(ctx, clean); err == nil && len(raw) > 0 {
			found[clean] = raw
		}
	}
	return found
}

func removeChallengeFilesFromSandbox(sb workbench.CandidateSandbox, challenger thinkstate.Challenger, paths []string) {
	for _, p := range paths {
		clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(p)))
		if clean == "" || !challenger.IsChallengeFile(clean) {
			continue
		}
		if full := sb.ResolvePath(clean); full != "" {
			_ = os.Remove(full)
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

	effectiveRegistry := resolveEffectiveRegistry(s.registry, s.service, execCtx.ParentAddress)
	if effectiveRegistry == nil {
		return flows.StepOutcome{}, fmt.Errorf("configuration registry is nil")
	}

	space, exists := effectiveRegistry.GetThinkState(activeThinkState)
	if !exists {
		return flows.StepOutcome{}, fmt.Errorf("think state configuration not found: %s", activeThinkState)
	}
	prov, _ := effectiveRegistry.GetProvenance(activeThinkState)

	challenger := thinkstate.ResolveChallenger(space)
	if challenger == nil {
		return flows.StepOutcome{
			StepID:        directive.StepID,
			Text:          fmt.Sprintf("Adversarial black-box testing is not enabled for ThinkState %q.", activeThinkState),
			ChallengeDone: true,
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
	if !ok || normalizeCandidateID(targetCand.ID) == "" {
		return flows.StepOutcome{
			StepID:        directive.StepID,
			Text:          "No candidate available for adversarial black-box audit.",
			ChallengeDone: true,
		}, nil
	}
	normTargetID := normalizeCandidateID(targetCand.ID)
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

	// Fork an isolated challenge sandbox off baseBranch and materialize targetCand's files so the
	// blindfolded challenger can compile & execute *_adversarial_test.go against the candidate code.
	challengeCandID := fmt.Sprintf("%s-chal-%s", normTargetID, uuid.NewV7().String()[:8])
	sb, err := s.service.SpawnSandboxOnBranch(ctx, execCtx.ParentAddress.ChatID, baseBranch, challengeCandID)
	if err != nil {
		return flows.StepOutcome{}, fmt.Errorf("spawning adversarial challenge sandbox: %w", err)
	}
	defer func() {
		_ = sb.TearDown(ctx)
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

	tsCfg := space.Config()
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
		nil, // Intentionally omit raw Workbench files to enforce black-box blindness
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

	chalCtx := WithRecipeMeta(ctx, cognition.RecipeTurnMeta{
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

	chalMux := &streamMultiplexer{sink: s.sink, streamTextChunks: false}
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

	rawChalPayload := strings.TrimSpace(chalMux.buffer.String())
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

	challengeSuiteBytes := collectChallengeFilesFromSandbox(ctx, sb, challenger, generatedPaths)
	lockedPaths := make([]string, 0, len(challengeSuiteBytes))
	for p := range challengeSuiteBytes {
		lockedPaths = append(lockedPaths, p)
	}

	// Step 2: Run bounded black-box adversarial verification
	chalVerifyErr := challenger.ChallengeVerifier().Verify(ctx, sb)
	if chalVerifyErr == nil {
		finalSummary := fmt.Sprintf("Adversarial audit passed against candidate/%s (%d test file(s)).", normTargetID, len(lockedPaths))
		var outCands []flows.Candidate

		if retention == thinkstate.ChallengeRetentionKeepAlways && len(challengeSuiteBytes) > 0 {
			for p, b := range challengeSuiteBytes {
				_ = sb.WriteFile(ctx, p, b)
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
			newDiff, _ := s.service.ReadCandidateOnBranch(ctx, execCtx.ParentAddress, baseBranch, challengeCandID)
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
				_ = s.tracker.RetireMergedCandidate(ctx, normTargetID, "Superseded by candidate with retained adversarial suite", nil)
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
				Verdict:   flows.ChallengeVerdictSpecAmbiguity,
				Rationale: "All adversarial black-box checks passed.",
				Summary:   finalSummary,
			},
		}, nil
	}

	// Step 3: Hostile tests failed -> Arbitrator classifies as "real_bug" vs "spec_ambiguity"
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
	arbPromptBuilder.WriteString(ProjectCandidateForSpace(ctx, space, targetCand))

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
	arbCtx := WithRecipeMeta(ctx, cognition.RecipeTurnMeta{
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

	arbMux := &streamMultiplexer{sink: s.sink, streamTextChunks: false}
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

	decision := flows.ChallengeDecision{
		Verdict:     flows.ChallengeVerdictRealBug,
		Rationale:   strings.TrimSpace(arbMux.buffer.String()),
		BugCritique: strings.TrimSpace(chalVerifyErr.Error()),
		Summary:     "Adversarial test failure classified as real_bug.",
	}
	if chalSig, ok := arbSig.(*signals.SignalAdjudicateChallenge); ok {
		decision = chalSig.Decision
	}

	// Spec ambiguity: discard adversarial tests cleanly without wasting a repair pass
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

	// Step 4: Real bug confirmed -> Repair implementation + update standard *_test.go while keeping
	// adversarial tests locked during verification, then honor ChallengeRetention afterward.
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
	repairCtx := WithRecipeMeta(ctx, cognition.RecipeTurnMeta{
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

	repairMux := &streamMultiplexer{sink: s.sink, streamTextChunks: false}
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

	if rawRepair := strings.TrimSpace(repairMux.buffer.String()); rawRepair != "" {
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
		return flows.StepOutcome{
			StepID:             directive.StepID,
			Text:               failMsg,
			NodeID:             repairNodeID,
			ChallengeRetention: string(retention),
			ChallengeDone:      true,
			ChallengeDecision:  &decision,
		}, nil
	}

	finalChallengeBytes := collectChallengeFilesFromSandbox(ctx, sb, challenger, lockedPaths)

	// If ephemeral, strip *_adversarial_test.go now that the bug is fixed and folded into local *_test.go
	if retention == thinkstate.ChallengeRetentionEphemeral {
		removeChallengeFilesFromSandbox(sb, challenger, lockedPaths)
		if space.Verifier() != nil {
			_ = space.Verifier().Verify(ctx, sb)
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

	repairedDiff, _ := s.service.ReadCandidateOnBranch(ctx, execCtx.ParentAddress, baseBranch, challengeCandID)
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
		_ = s.tracker.RetireMergedCandidate(ctx, normTargetID, "Superseded by adversarially repaired candidate", nil)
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
