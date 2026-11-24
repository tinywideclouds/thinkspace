package flows_test

import (
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

type stubTaskSignal struct {
	flowName string
	tasks    []flows.SubAgentTask
}

func (s stubTaskSignal) SubAgentTasks() []flows.SubAgentTask {
	return s.tasks
}

func (s stubTaskSignal) TargetFlowName() string {
	return s.flowName
}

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
	flow := flows.NewConversationalFlow(delegate, func(name string) (flows.Flow, error) {
		if name == "epic" {
			return epicFlow, nil
		}
		return delegate, nil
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

	t.Run("Dispatch Flow Yield Delegates To SubFlow Then Finishes", func(t *testing.T) {
		tasks := []flows.SubAgentTask{{AgentID: "agent-1", Instruction: "Write code"}}
		state := flows.FlowState{
			Prompt:         "Write code",
			CompletedSteps: map[string]bool{"manager": true},
			StepOutputs: map[string]flows.StepResult{
				"manager": {
					StepID:      "manager",
					Text:        "Implementing feature",
					ToolYielded: true,
					YieldedKind: "dispatch_flow",
					YieldedData: stubTaskSignal{tasks: tasks},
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
		if dir.SubFlowState == nil || len(dir.SubFlowState.InitialTasks) != 1 {
			t.Fatalf("expected SubFlowState to carry initial tasks, got %+v", dir.SubFlowState)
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
}
