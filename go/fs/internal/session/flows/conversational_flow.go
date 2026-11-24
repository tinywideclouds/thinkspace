package flows

import (
	"fmt"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

// FlowNameCarrier is optionally implemented by yielded tool signals targeting a specific named flow.
type FlowNameCarrier interface {
	TargetFlowName() string
}

// TaskCarrier is optionally implemented by yielded tool signals carrying SubAgentTasks.
type TaskCarrier interface {
	SubAgentTasks() []SubAgentTask
}

func (r StepResult) YieldedTasks() []SubAgentTask {
	if carrier, ok := r.YieldedData.(TaskCarrier); ok {
		return carrier.SubAgentTasks()
	}
	return nil
}

func (r StepResult) YieldedFlowName() string {
	if carrier, ok := r.YieldedData.(FlowNameCarrier); ok {
		return strings.TrimSpace(carrier.TargetFlowName())
	}
	return ""
}

// ConversationalFlow orchestrates a standard human-AI turn:
//  1. If FlowOverride is set (e.g. "/epic"), bypass Manager triage and launch the requested flow directly.
//  2. Otherwise, run the Manager cognition step on the parent SubGraph.
//  3. If the Manager completes with text or yields a workspace transition, finish the turn.
//  4. If the Manager delegates work via propose_change or propose_epic, invoke the resolved SubFlow.
type ConversationalFlow struct {
	delegateFlow Flow
	resolver     FlowResolver
}

func NewConversationalFlow(delegateFlow Flow, resolvers ...FlowResolver) *ConversationalFlow {
	var resolver FlowResolver
	if len(resolvers) > 0 {
		resolver = resolvers[0]
	}
	return &ConversationalFlow{
		delegateFlow: delegateFlow,
		resolver:     resolver,
	}
}

func (f *ConversationalFlow) Name() string {
	return "ConversationalFlow"
}

func (f *ConversationalFlow) MaxSteps() int {
	return 10
}

func (f *ConversationalFlow) resolveSubFlow(requestedName string) (Flow, error) {
	name := strings.TrimSpace(requestedName)
	if name == "" {
		if f.delegateFlow == nil {
			return nil, fmt.Errorf("no flow configured to execute delegated tasks")
		}
		return f.delegateFlow, nil
	}
	if f.resolver != nil {
		return f.resolver(name)
	}
	if f.delegateFlow != nil && strings.EqualFold(f.delegateFlow.Name(), name) {
		return f.delegateFlow, nil
	}
	return nil, fmt.Errorf("no flow resolver configured to resolve flow %q", name)
}

func subGraphPrefixForFlow(flowName string, flow Flow) thinkgraph.GraphPrefix {
	if strings.EqualFold(strings.TrimSpace(flowName), "epic") {
		return thinkgraph.PrefixEpic
	}
	if flow != nil && strings.EqualFold(strings.TrimSpace(flow.Name()), "EpicFlow") {
		return thinkgraph.PrefixEpic
	}
	return thinkgraph.PrefixFlow
}

func (f *ConversationalFlow) Next(state FlowState) FlowDirective {
	// User-initiated turn override (e.g. /epic) bypasses Manager tool selection
	if override := strings.TrimSpace(state.FlowOverride); override != "" {
		if !state.CompletedSteps["delegate"] {
			targetFlow, err := f.resolveSubFlow(override)
			if err != nil {
				return FlowDirective{Action: ActionError, Error: err}
			}
			summary := strings.TrimSpace(state.Prompt)
			if summary == "" {
				summary = "Executing " + override + " workflow"
			}
			return FlowDirective{
				StepID:         "delegate",
				Action:         ActionSubFlow,
				Summary:        summary,
				SubFlow:        targetFlow,
				SubGraphPrefix: subGraphPrefixForFlow(override, targetFlow),
				SubFlowState: &FlowState{
					Prompt:       state.Prompt,
					InitialTasks: append([]SubAgentTask(nil), state.InitialTasks...),
				},
			}
		}
		return FlowDirective{
			Action:  ActionFinish,
			Summary: state.StepOutputs["delegate"].Text,
		}
	}

	if !state.CompletedSteps["manager"] {
		return FlowDirective{
			StepID: "manager",
			Action: ActionRunLLM,
			Cognition: &CognitionSpec{
				Role:               "manager",
				Prompt:             state.Prompt,
				TargetSubGraph:     "parent",
				AnticipateResponse: true,
				AllowTools:         true,
			},
		}
	}

	mgrStep := state.StepOutputs["manager"]
	if mgrStep.Aborted || !mgrStep.ToolYielded {
		return FlowDirective{
			Action:  ActionFinish,
			Summary: mgrStep.Text,
		}
	}

	if mgrStep.YieldedKind == "transition" {
		return FlowDirective{
			Action:  ActionFinish,
			Summary: "transition",
		}
	}

	if mgrStep.YieldedKind == "dispatch_flow" {
		requestedFlow := mgrStep.YieldedFlowName()
		targetFlow, err := f.resolveSubFlow(requestedFlow)
		if err != nil {
			return FlowDirective{
				Action: ActionError,
				Error:  err,
			}
		}

		if !state.CompletedSteps["delegate"] {
			subState := FlowState{
				Prompt:       state.Prompt,
				InitialTasks: mgrStep.YieldedTasks(),
			}
			intention := strings.TrimSpace(mgrStep.Text)
			return FlowDirective{
				StepID:         "delegate",
				Action:         ActionSubFlow,
				Summary:        intention,
				SubFlow:        targetFlow,
				SubGraphPrefix: subGraphPrefixForFlow(requestedFlow, targetFlow),
				SubFlowState:   &subState,
			}
		}

		return FlowDirective{
			Action:  ActionFinish,
			Summary: state.StepOutputs["delegate"].Text,
		}
	}

	return FlowDirective{
		Action:  ActionFinish,
		Summary: mgrStep.Text,
	}
}
