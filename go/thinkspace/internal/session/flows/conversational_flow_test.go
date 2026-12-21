package flows_test

import (
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

type stubTaskSignal struct {
	flowName string
	mode     flows.ExecutionMode
	tasks    []flows.SubAgentTask
}

func (s stubTaskSignal) SubAgentTasks() []flows.SubAgentTask {
	return s.tasks
}

func (s stubTaskSignal) TargetFlowName() string {
	return s.flowName
}

func (s stubTaskSignal) TargetExecutionMode() flows.ExecutionMode {
	return s.mode
}

type stubEscalateSignal struct {
	brief string
	flow  flows.EscalationFlow
}

func (s stubEscalateSignal) EscalationContextBrief() string                  { return s.brief }
func (s stubEscalateSignal) EscalationRecommendedFlow() flows.EscalationFlow { return s.flow }

type stubNamedFlow struct {
	name string
}

func (f stubNamedFlow) Name() string  { return f.name }
func (f stubNamedFlow) MaxSteps() int { return 5 }
func (f stubNamedFlow) Next(state flows.FlowState) flows.FlowDirective {
	return flows.FlowDirective{Action: flows.ActionFinish}
}

func TestConversationalFlow_Transitions(t *testing.T) {
	delegate := flows.NewFanOutFlow(nil, flows.FanOutConfig{})
	epicFlow := stubNamedFlow{name: "EpicFlow"}
	guidedEpicFlow := stubNamedFlow{name: "GuidedEpicFlow"}
	flow := flows.NewConversationalFlow(delegate, func(name string) (flows.Flow, error) {
		switch name {
		case "epic":
			return epicFlow, nil
		case "guided_epic":
			return guidedEpicFlow, nil
		default:
			return delegate, nil
		}
	})

	t.Run("Initial Step Runs Manager Cognition", func(t *testing.T) {
		dir := flow.Next(flows.FlowState{Prompt: "Build HTTP server"})
		if dir.Action != flows.ActionRunLLM || dir.StepID != "manager" {
			t.Fatalf("expected ActionRunLLM step 'manager', got %+v", dir)
		}
		if dir.Cognition == nil || !dir.Cognition.AllowTools || !dir.Cognition.AnticipateResponse {
			t.Errorf("expected Manager cognition spec with tools and anticipated response, got %+v", dir.Cognition)
		}
	})

	t.Run("Direct Text Response Finishes Turn", func(t *testing.T) {
		state := flows.FlowState{
			CompletedSteps: map[string]bool{"manager": true},
			StepOutputs: map[string]flows.StepResult{
				"manager": {StepID: "manager", Text: "Here is the answer.", ToolYielded: false},
			},
		}
		dir := flow.Next(state)
		if dir.Action != flows.ActionFinish || dir.Summary != "Here is the answer." {
			t.Fatalf("expected ActionFinish with text summary, got %+v", dir)
		}
	})

	t.Run("Transition Tool Yield Finishes Flow For Supervisor Reboot", func(t *testing.T) {
		state := flows.FlowState{
			CompletedSteps: map[string]bool{"manager": true},
			StepOutputs: map[string]flows.StepResult{
				"manager": {StepID: "manager", ToolYielded: true, YieldedKind: "transition"},
			},
		}
		dir := flow.Next(state)
		if dir.Action != flows.ActionFinish || dir.Summary != "transition" {
			t.Fatalf("expected ActionFinish with 'transition', got %+v", dir)
		}
	})

	t.Run("Dispatch Flow Yield Propagates ExecutionMode And Tasks To SubFlow Then Finishes", func(t *testing.T) {
		tasks := []flows.SubAgentTask{
			{AgentID: "agent-1", Instruction: "Write doc A", TargetFiles: []string{"docs/a.md"}},
			{AgentID: "agent-2", Instruction: "Write doc B", TargetFiles: []string{"docs/b.md"}},
		}
		state := flows.FlowState{
			Prompt:         "Write docs",
			CompletedSteps: map[string]bool{"manager": true},
			StepOutputs: map[string]flows.StepResult{
				"manager": {
					StepID:      "manager",
					Text:        "Collaborating on docs",
					ToolYielded: true,
					YieldedKind: "dispatch_flow",
					YieldedData: stubTaskSignal{
						mode:  flows.ExecutionModeCollaborative,
						tasks: tasks,
					},
				},
			},
		}
		dir := flow.Next(state)
		if dir.Action != flows.ActionSubFlow || dir.SubFlow != delegate {
			t.Fatalf("expected ActionSubFlow delegating to FanOutFlow, got %+v", dir)
		}
		if dir.SubGraphPrefix != thinkgraph.PrefixFlow {
			t.Errorf("expected PrefixFlow for standard fanout, got %q", dir.SubGraphPrefix)
		}
		if dir.SubFlowState == nil || len(dir.SubFlowState.InitialTasks) != 2 {
			t.Fatalf("expected SubFlowState to carry 2 initial tasks, got %+v", dir.SubFlowState)
		}
		if dir.SubFlowState.ExecutionMode != flows.ExecutionModeCollaborative {
			t.Errorf("expected SubFlowState.ExecutionMode=%q, got %q", flows.ExecutionModeCollaborative, dir.SubFlowState.ExecutionMode)
		}

		state.CompletedSteps["delegate"] = true
		state.StepOutputs["delegate"] = flows.StepResult{StepID: "delegate", Text: "Merged solution"}
		finalDir := flow.Next(state)
		if finalDir.Action != flows.ActionFinish || finalDir.Summary != "Merged solution" {
			t.Fatalf("expected ActionFinish after sub-flow completes, got %+v", finalDir)
		}
	})

	t.Run("Agent ProposeEpic Routes To EpicFlow With PrefixEpic", func(t *testing.T) {
		state := flows.FlowState{
			Prompt:         "Build epic",
			CompletedSteps: map[string]bool{"manager": true},
			StepOutputs: map[string]flows.StepResult{
				"manager": {
					StepID:      "manager",
					Text:        "Build epic",
					ToolYielded: true,
					YieldedKind: "dispatch_flow",
					YieldedData: stubTaskSignal{flowName: "epic"},
				},
			},
		}
		dir := flow.Next(state)
		if dir.Action != flows.ActionSubFlow || dir.SubFlow != epicFlow {
			t.Fatalf("expected ActionSubFlow delegating to EpicFlow, got %+v", dir)
		}
		if dir.SubGraphPrefix != thinkgraph.PrefixEpic {
			t.Errorf("expected PrefixEpic for epic sub-flow, got %q", dir.SubGraphPrefix)
		}
	})

	t.Run("User FlowOverride Bypasses Manager And Launches Epic Directly", func(t *testing.T) {
		dir := flow.Next(flows.FlowState{
			Prompt:       "Refactor architecture",
			FlowOverride: "epic",
		})
		if dir.Action != flows.ActionSubFlow || dir.StepID != "delegate" || dir.SubFlow != epicFlow {
			t.Fatalf("expected immediate ActionSubFlow to EpicFlow on FlowOverride, got %+v", dir)
		}
		if dir.SubGraphPrefix != thinkgraph.PrefixEpic {
			t.Errorf("expected PrefixEpic, got %q", dir.SubGraphPrefix)
		}
	})

	t.Run("Chat Role Finishes Without Invoking Manager On Normal Ideation Turn", func(t *testing.T) {
		splitFlow := flows.NewConversationalFlow(delegate).WithChatRole(true)

		step1 := splitFlow.Next(flows.FlowState{Prompt: "What are the pros and cons of channels here?"})
		if step1.Action != flows.ActionRunLLM || step1.StepID != "chat" || step1.Cognition.Role != "chat" {
			t.Fatalf("expected initial step 'chat', got %+v", step1)
		}

		done := splitFlow.Next(flows.FlowState{
			Prompt:         "What are the pros and cons of channels here?",
			CompletedSteps: map[string]bool{"chat": true},
			StepOutputs: map[string]flows.StepResult{
				"chat": {StepID: "chat", Text: "Mutexes are simpler here.", ToolYielded: false},
			},
		})
		if done.Action != flows.ActionFinish || done.Summary != "Mutexes are simpler here." {
			t.Fatalf("expected chat response to finish turn without calling manager, got %+v", done)
		}
	})

	t.Run("Chat Escalate Chains Into Manager And GuidedEpic SubFlow", func(t *testing.T) {
		splitFlow := flows.NewConversationalFlow(delegate, func(name string) (flows.Flow, error) {
			if name == "guided_epic" {
				return guidedEpicFlow, nil
			}
			return delegate, nil
		}).WithChatRole(true)

		mgrDir := splitFlow.Next(flows.FlowState{
			Prompt:         "Draft the refactor plan now",
			CompletedSteps: map[string]bool{"chat": true},
			StepOutputs: map[string]flows.StepResult{
				"chat": {
					StepID:      "chat",
					Text:        "Draft phased turn refactor",
					ToolYielded: true,
					YieldedKind: "escalate",
					YieldedData: stubEscalateSignal{
						brief: "Keep models.go pure and add unit tests.",
						flow:  flows.EscalationFlowGuidedEpic,
					},
				},
			},
		})
		if mgrDir.Action != flows.ActionRunLLM || mgrDir.StepID != "manager" || mgrDir.Cognition.Role != "manager" {
			t.Fatalf("expected chat escalation to advance to manager cognition, got %+v", mgrDir)
		}
		if !strings.Contains(mgrDir.Cognition.ContextDigest, "Keep models.go pure") ||
			!strings.Contains(mgrDir.Cognition.ContextDigest, "guided_epic") {
			t.Errorf("expected manager ContextDigest to carry escalation brief, got %q", mgrDir.Cognition.ContextDigest)
		}

		subDir := splitFlow.Next(flows.FlowState{
			Prompt:         "Draft the refactor plan now",
			CompletedSteps: map[string]bool{"chat": true, "manager": true},
			StepOutputs: map[string]flows.StepResult{
				"chat": {
					StepID:      "chat",
					ToolYielded: true,
					YieldedKind: "escalate",
				},
				"manager": {
					StepID:      "manager",
					Text:        "Planning Guided Epic",
					ToolYielded: true,
					YieldedKind: "dispatch_flow",
					YieldedData: stubTaskSignal{flowName: "guided_epic"},
				},
			},
		})
		if subDir.Action != flows.ActionSubFlow || subDir.SubFlow != guidedEpicFlow || subDir.SubGraphPrefix != thinkgraph.PrefixEpic {
			t.Fatalf("expected GuidedEpicFlow with PrefixEpic, got %+v", subDir)
		}
	})

	t.Run("RoleOverride Manager Bypasses Chat Role Directly", func(t *testing.T) {
		splitFlow := flows.NewConversationalFlow(delegate).WithChatRole(true)
		dir := splitFlow.Next(flows.FlowState{
			Prompt:       "Review codebase architecture",
			RoleOverride: "manager",
		})
		if dir.Action != flows.ActionRunLLM || dir.StepID != "manager" || dir.Cognition.Role != "manager" {
			t.Fatalf("expected RoleOverride='manager' to skip chat step, got %+v", dir)
		}
	})
}
