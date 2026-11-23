package flows

import (
	"fmt"
	"strings"
)

// ConversationalFlow orchestrates a standard human-AI turn:
//  1. Run the Manager cognition step on the parent SubGraph.
//  2. If the Manager completes with text or yields a workspace transition, finish the turn.
//  3. If the Manager delegates work via propose_change, invoke delegateFlow as an isolated SubFlow.
type ConversationalFlow struct {
	delegateFlow Flow
}

func NewConversationalFlow(delegateFlow Flow) *ConversationalFlow {
	return &ConversationalFlow{delegateFlow: delegateFlow}
}

func (f *ConversationalFlow) Name() string {
	return "ConversationalFlow"
}

func (f *ConversationalFlow) MaxSteps() int {
	return 10
}

func (f *ConversationalFlow) Next(state FlowState) FlowDirective {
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
		if f.delegateFlow == nil {
			return FlowDirective{
				Action: ActionError,
				Error:  fmt.Errorf("no flow configured to execute delegated tasks"),
			}
		}

		if !state.CompletedSteps["delegate"] {
			subState := FlowState{
				Prompt:       state.Prompt,
				InitialTasks: mgrStep.YieldedTasks(),
			}
			intention := strings.TrimSpace(mgrStep.Text)
			return FlowDirective{
				StepID:       "delegate",
				Action:       ActionSubFlow,
				Summary:      intention,
				SubFlow:      f.delegateFlow,
				SubFlowState: &subState,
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
