package flows

import (
	"bytes"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"text/template"
)

// PipelineStepKind identifies a declarative YAML workflow step mapped to a FlowAction.
type PipelineStepKind string

const (
	PipelineStepLLM       PipelineStepKind = "llm"
	PipelineStepGate      PipelineStepKind = "gate"
	PipelineStepWorkers   PipelineStepKind = "workers"
	PipelineStepChallenge PipelineStepKind = "challenge"
	PipelineStepResolve   PipelineStepKind = "resolve"
	PipelineStepFlow      PipelineStepKind = "flow"
)

// PipelineStep defines a single declarative step in a YAML-authored workflow.
type PipelineStep struct {
	ID                   string           `yaml:"id"`
	Kind                 PipelineStepKind `yaml:"kind"`
	Role                 string           `yaml:"role"`
	SubGraph             string           `yaml:"subgraph"`
	Prompt               string           `yaml:"prompt"`
	ContextFrom          string           `yaml:"context_from"`
	TargetFiles          []string         `yaml:"target_files"`
	AllowTools           bool             `yaml:"allow_tools"`
	IncludeParentContext bool             `yaml:"include_parent_context"`
	GateType             GateKind         `yaml:"gate_type"`
	PromptFrom           string           `yaml:"prompt_from"`
	RetryPrompt          string           `yaml:"retry_prompt"`
	Retention            string           `yaml:"retention,omitempty"`
	Accept               bool             `yaml:"accept"`
	Reason               string           `yaml:"reason"`
	FinalizeRest         bool             `yaml:"finalize_rest"`
	FlowName             string           `yaml:"flow"`
	When                 string           `yaml:"when"`
}

// PipelineConfig defines a YAML-authored multi-step workflow executed by PipelineFlow.
type PipelineConfig struct {
	Name          string            `yaml:"name"`
	Description   string            `yaml:"description,omitempty"`
	SlashCommand  *SlashCommandSpec `yaml:"slash_command,omitempty"`
	MaxSteps      int               `yaml:"max_steps"`
	FinishSummary string            `yaml:"finish_summary"`
	Steps         []PipelineStep    `yaml:"steps"`
}

// FlowResolver resolves named child flows (e.g. "fanout", "research") referenced by kind: "flow" steps.
type FlowResolver func(name string) (Flow, error)

type pipelineTemplateData struct {
	Prompt         string
	Step           map[string]StepResult
	Strategy       string
	ApprovalReason string
	Candidates     []Candidate
}

// PipelineFlow implements Flow by stepping sequentially through a declarative PipelineConfig,
// supporting template interpolation across prior step outputs, conditional `when:` guards,
// and delegation to hardened Go sub-flows.
type PipelineFlow struct {
	logger   *slog.Logger
	config   PipelineConfig
	resolver FlowResolver
}

func NewPipelineFlow(logger *slog.Logger, config PipelineConfig, resolver FlowResolver) *PipelineFlow {
	return &PipelineFlow{
		logger:   logger,
		config:   config,
		resolver: resolver,
	}
}

func (f *PipelineFlow) Name() string {
	if strings.TrimSpace(f.config.Name) != "" {
		return f.config.Name
	}
	return "PipelineFlow"
}

func (f *PipelineFlow) MaxSteps() int {
	if f.config.MaxSteps <= 0 {
		if len(f.config.Steps) > 0 {
			return len(f.config.Steps) + 5
		}
		return 15
	}
	return f.config.MaxSteps
}

func (f *PipelineFlow) Next(state FlowState) FlowDirective {
	for i, step := range f.config.Steps {
		stepID := strings.TrimSpace(step.ID)
		if stepID == "" {
			stepID = fmt.Sprintf("step-%d", i+1)
		}
		if state.CompletedSteps[stepID] {
			continue
		}
		if !evaluatePipelineCondition(step.When, state) {
			continue
		}
		return f.buildDirective(stepID, step, state)
	}

	summary := ""
	if strings.TrimSpace(f.config.FinishSummary) != "" {
		rendered, err := renderPipelineTemplate(f.config.FinishSummary, state)
		if err != nil {
			return FlowDirective{Action: ActionError, Error: err}
		}
		summary = rendered
	} else if state.LastStep != nil {
		summary = state.LastStep.Text
	}

	return FlowDirective{
		Action:  ActionFinish,
		Summary: summary,
	}
}

func (f *PipelineFlow) buildDirective(stepID string, step PipelineStep, state FlowState) FlowDirective {
	switch step.Kind {
	case PipelineStepLLM:
		prompt, err := renderPipelineTemplate(step.Prompt, state)
		if err != nil {
			return FlowDirective{StepID: stepID, Action: ActionError, Error: fmt.Errorf("step %q prompt: %w", stepID, err)}
		}
		if strings.TrimSpace(prompt) == "" {
			prompt = state.Prompt
		}

		contextDigest := ""
		if fromID := strings.TrimSpace(step.ContextFrom); fromID != "" {
			if prev, ok := state.StepOutputs[fromID]; ok {
				contextDigest = prev.Text
			}
		}

		role := strings.TrimSpace(step.Role)
		if role == "" {
			role = "manager"
		}
		subGraph := strings.TrimSpace(step.SubGraph)
		if subGraph == "" {
			subGraph = "parent"
		}

		return FlowDirective{
			StepID: stepID,
			Action: ActionRunLLM,
			Cognition: &CognitionSpec{
				Role:                 role,
				Prompt:               prompt,
				ContextDigest:        contextDigest,
				TargetFiles:          slices.Clone(step.TargetFiles),
				TargetSubGraph:       subGraph,
				AnticipateResponse:   subGraph != "flow",
				AllowTools:           step.AllowTools,
				IncludeParentContext: step.IncludeParentContext,
			},
		}

	case PipelineStepGate:
		gateType := step.GateType
		if gateType == "" {
			gateType = GateKindApproval
		}

		prompt := ""
		if fromID := strings.TrimSpace(step.PromptFrom); fromID != "" {
			if prev, ok := state.StepOutputs[fromID]; ok {
				prompt = prev.Text
			}
		} else if strings.TrimSpace(step.Prompt) != "" {
			rendered, err := renderPipelineTemplate(step.Prompt, state)
			if err != nil {
				return FlowDirective{StepID: stepID, Action: ActionError, Error: fmt.Errorf("step %q gate prompt: %w", stepID, err)}
			}
			prompt = rendered
		}

		return FlowDirective{
			StepID: stepID,
			Action: ActionGate,
			Gate: &GateSpec{
				Kind:   gateType,
				Prompt: prompt,
			},
		}

	case PipelineStepWorkers:
		var tasks []SubAgentTask
		if len(state.InitialTasks) > 0 {
			tasks = append([]SubAgentTask(nil), state.InitialTasks...)
			for i := range tasks {
				if step.RetryPrompt != "" {
					tasks[i].RetryPrompt = step.RetryPrompt
				}
				if len(tasks[i].TargetFiles) == 0 && len(step.TargetFiles) > 0 {
					tasks[i].TargetFiles = slices.Clone(step.TargetFiles)
				}
			}
		} else {
			prompt, err := renderPipelineTemplate(step.Prompt, state)
			if err != nil {
				return FlowDirective{StepID: stepID, Action: ActionError, Error: fmt.Errorf("step %q worker prompt: %w", stepID, err)}
			}
			if strings.TrimSpace(prompt) == "" {
				prompt = state.Prompt
			}
			contextDigest := ""
			if fromID := strings.TrimSpace(step.ContextFrom); fromID != "" {
				if prev, ok := state.StepOutputs[fromID]; ok {
					contextDigest = prev.Text
				}
			}
			tasks = []SubAgentTask{{
				AgentID:       "agent-1",
				ContextDigest: contextDigest,
				Instruction:   prompt,
				TargetFiles:   slices.Clone(step.TargetFiles),
				RetryPrompt:   step.RetryPrompt,
			}}
		}

		return FlowDirective{
			StepID: stepID,
			Action: ActionSpawnAgents,
			Tasks:  tasks,
		}

	case PipelineStepChallenge:
		prompt, err := renderPipelineTemplate(step.Prompt, state)
		if err != nil {
			return FlowDirective{StepID: stepID, Action: ActionError, Error: fmt.Errorf("step %q challenge prompt: %w", stepID, err)}
		}
		retention := strings.TrimSpace(step.Retention)
		if retention == "" {
			retention = state.ChallengeRetention
		}
		return FlowDirective{
			StepID: stepID,
			Action: ActionChallenge,
			Challenge: &ChallengeSpec{
				Retention: retention,
				Prompt:    prompt,
			},
		}

	case PipelineStepResolve:
		var ids []string
		for _, c := range state.Candidates {
			ids = append(ids, c.ID)
		}
		reason, err := renderPipelineTemplate(step.Reason, state)
		if err != nil {
			return FlowDirective{StepID: stepID, Action: ActionError, Error: fmt.Errorf("step %q resolve reason: %w", stepID, err)}
		}
		return FlowDirective{
			StepID: stepID,
			Action: ActionResolve,
			Resolution: &ResolutionSpec{
				CandidateIDs: ids,
				Accept:       step.Accept,
				Reason:       reason,
				FinalizeRest: step.FinalizeRest,
			},
		}

	case PipelineStepFlow:
		flowName := strings.TrimSpace(step.FlowName)
		if flowName == "" {
			return FlowDirective{StepID: stepID, Action: ActionError, Error: fmt.Errorf("step %q (kind: flow) is missing 'flow' name", stepID)}
		}
		if f.resolver == nil {
			return FlowDirective{StepID: stepID, Action: ActionError, Error: fmt.Errorf("step %q cannot resolve sub-flow %q: flow resolver is nil", stepID, flowName)}
		}
		subFlow, err := f.resolver(flowName)
		if err != nil {
			return FlowDirective{StepID: stepID, Action: ActionError, Error: fmt.Errorf("step %q resolving sub-flow %q: %w", stepID, flowName, err)}
		}

		subState := FlowState{
			Prompt:       state.Prompt,
			InitialTasks: append([]SubAgentTask(nil), state.InitialTasks...),
		}
		if len(subState.InitialTasks) == 0 && strings.TrimSpace(step.Prompt) != "" {
			rendered, renderErr := renderPipelineTemplate(step.Prompt, state)
			if renderErr != nil {
				return FlowDirective{StepID: stepID, Action: ActionError, Error: renderErr}
			}
			subState.InitialTasks = []SubAgentTask{{
				AgentID:     "agent-1",
				Instruction: rendered,
				TargetFiles: slices.Clone(step.TargetFiles),
			}}
		}

		return FlowDirective{
			StepID:         stepID,
			Action:         ActionSubFlow,
			Summary:        state.Prompt,
			SubFlow:        subFlow,
			SubGraphPrefix: subGraphPrefixForFlow(flowName, subFlow),
			SubFlowState:   &subState,
		}

	default:
		return FlowDirective{
			StepID: stepID,
			Action: ActionError,
			Error:  fmt.Errorf("unknown pipeline step kind %q on step %q", step.Kind, stepID),
		}
	}
}

var _ SlashCommandProvider = (*PipelineFlow)(nil)

func (f *PipelineFlow) SlashCommands() []SlashCommand {
	if f == nil || f.config.SlashCommand == nil {
		return nil
	}
	spec := f.config.SlashCommand
	slash := NormalizeSlashToken(spec.Slash)
	if slash == "" {
		return nil
	}

	targetFlowName := f.Name()
	label := strings.TrimSpace(spec.Label)
	if label == "" {
		label = targetFlowName
	}
	desc := strings.TrimSpace(spec.Description)
	if desc == "" {
		desc = strings.TrimSpace(f.config.Description)
	}
	if desc == "" {
		desc = "Execute the " + label + " pipeline workflow."
	}

	requiresChallenge := false
	for _, st := range f.config.Steps {
		if st.Kind == PipelineStepChallenge {
			requiresChallenge = true
			break
		}
	}

	var gateFn func(SlashGateContext) bool
	if requiresChallenge {
		gateFn = func(ctx SlashGateContext) bool {
			return ctx.SupportsChallenge
		}
	}

	return []SlashCommand{{
		ID:           "pipeline:" + strings.TrimPrefix(slash, "/"),
		Slash:        slash,
		Aliases:      slices.Clone(spec.Aliases),
		Label:        label,
		Description:  desc,
		Placeholder:  strings.TrimSpace(spec.Placeholder),
		Kind:         SlashKindMode,
		FlowOverride: targetFlowName,
		RequireArg:   spec.RequireArg,
		IsEnabled:    gateFn,
	}}
}

func renderPipelineTemplate(raw string, state FlowState) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	tmpl, err := template.New("pipeline").Parse(raw)
	if err != nil {
		return "", fmt.Errorf("parsing pipeline template: %w", err)
	}
	stepMap := state.StepOutputs
	if stepMap == nil {
		stepMap = make(map[string]StepResult)
	}
	data := pipelineTemplateData{
		Prompt:         state.Prompt,
		Step:           stepMap,
		Strategy:       string(state.UserStrategy),
		ApprovalReason: state.ApprovalReason,
		Candidates:     state.Candidates,
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("executing pipeline template: %w", err)
	}
	return buf.String(), nil
}

func evaluatePipelineCondition(expr string, state FlowState) bool {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return true
	}

	if strings.HasPrefix(trimmed, "!") {
		return !evaluatePipelineCondition(strings.TrimPrefix(trimmed, "!"), state)
	}

	if lhs, rhs, ok := strings.Cut(trimmed, "=="); ok {
		return resolveConditionValue(lhs, state) == strings.Trim(strings.TrimSpace(rhs), `"'`)
	}
	if lhs, rhs, ok := strings.Cut(trimmed, "!="); ok {
		return resolveConditionValue(lhs, state) != strings.Trim(strings.TrimSpace(rhs), `"'`)
	}

	switch trimmed {
	case "plan_approved":
		return state.PlanApproved != nil && *state.PlanApproved
	case "has_candidates":
		return len(state.Candidates) > 0
	case "any_passed":
		for _, c := range state.Candidates {
			if c.Passed {
				return true
			}
		}
		return false
	case "any_failed":
		for _, c := range state.Candidates {
			if !c.Passed {
				return true
			}
		}
		return false
	}

	if stepID, prop, ok := strings.Cut(trimmed, "."); ok {
		res, exists := state.StepOutputs[strings.TrimSpace(stepID)]
		if !exists {
			return false
		}
		switch strings.TrimSpace(prop) {
		case "approved":
			return res.Approved
		case "tool_yielded":
			return res.ToolYielded
		}
	}

	return false
}

func resolveConditionValue(ident string, state FlowState) string {
	switch strings.TrimSpace(ident) {
	case "strategy":
		return string(state.UserStrategy)
	case "yielded_kind":
		if state.LastStep != nil {
			return state.LastStep.YieldedKind
		}
		return ""
	default:
		return strings.Trim(strings.TrimSpace(ident), `"'`)
	}
}
