package flows

import (
	"fmt"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

func init() {
	DefaultSlashRegistry().Register(SlashCommand{
		ID:           "role:architect",
		Slash:        "/architect",
		Aliases:      []string{"/plan"},
		Label:        "Architect",
		Description:  "Route directly to the Lead Architect (manager) role to plan or delegate changes, skipping conversational triage.",
		Placeholder:  "Describe what to plan, audit, or implement...",
		Kind:         SlashKindMode,
		RoleOverride: "manager",
		RequireArg:   true,
		IsEnabled: func(ctx SlashGateContext) bool {
			return ctx.HasChatRole
		},
	})
	DefaultSlashRegistry().Register(SlashCommand{
		ID:           "role:chat",
		Slash:        "/chat",
		Label:        "Chat Advisor",
		Description:  "Keep this turn in fast conversational ideation mode without invoking the Architect.",
		Placeholder:  "Ask a question or explore trade-offs...",
		Kind:         SlashKindMode,
		RoleOverride: "chat",
		RequireArg:   true,
		IsEnabled: func(ctx SlashGateContext) bool {
			return ctx.HasChatRole
		},
	})
}

// FlowNameCarrier is optionally implemented by yielded tool signals targeting a specific named flow.
type FlowNameCarrier interface {
	TargetFlowName() string
}

// TaskCarrier is optionally implemented by yielded tool signals carrying SubAgentTasks.
type TaskCarrier interface {
	SubAgentTasks() []SubAgentTask
}

// ExecutionModeCarrier is optionally implemented by yielded tool signals carrying an ExecutionMode.
type ExecutionModeCarrier interface {
	TargetExecutionMode() ExecutionMode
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

func (r StepResult) YieldedExecutionMode() ExecutionMode {
	if carrier, ok := r.YieldedData.(ExecutionModeCarrier); ok {
		return carrier.TargetExecutionMode()
	}
	return ExecutionModeDefault
}

// EscalationBriefExtractor formats a grounding digest for the Lead Architect ("manager")
// when the conversational "chat" role escalates via SignalEscalate (duck-typed without importing signals).
func formatEscalationBrief(step StepResult) string {
	var sb strings.Builder
	sb.WriteString("[Escalated from Conversational Advisor to Lead Architect]\n")
	if strings.TrimSpace(step.Text) != "" {
		fmt.Fprintf(&sb, "Objective: %s\n", strings.TrimSpace(step.Text))
	}

	// Optional rich carrier for ContextBrief and RecommendedFlow
	type escalationDetail interface {
		EscalationContextBrief() string
		EscalationRecommendedFlow() EscalationFlow
	}
	if detail, ok := step.YieldedData.(escalationDetail); ok {
		if brief := strings.TrimSpace(detail.EscalationContextBrief()); brief != "" {
			fmt.Fprintf(&sb, "Context Brief: %s\n", brief)
		}
		if rec := detail.EscalationRecommendedFlow(); rec != EscalationFlowUnspecified && rec != EscalationFlowAuto {
			fmt.Fprintf(&sb, "Recommended Workflow: %s\n", rec)
		}
	}
	return strings.TrimSpace(sb.String())
}

// ConversationalFlow orchestrates a standard human-AI turn:
//  1. If FlowOverride is set (e.g. "/guided", "/epic", or UI shortcut), launch the requested flow directly.
//  2. If chat-role split is active (and RoleOverride != "manager"), run the fast "chat" advisor first;
//     only advance to "manager" if "chat" explicitly yields "escalate".
//  3. Run the "manager" (Architect) cognition step on the parent SubGraph.
//  4. If "manager" delegates work via propose_change, propose_guided_epic, or propose_epic, invoke the resolved SubFlow.
type ConversationalFlow struct {
	delegateFlow   Flow
	resolver       FlowResolver
	enableChatRole bool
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

// WithChatRole enables or disables starting normal turns on the conversational "chat" role
// before escalating to "manager".
func (f *ConversationalFlow) WithChatRole(enabled bool) *ConversationalFlow {
	f.enableChatRole = enabled
	return f
}

func (f *ConversationalFlow) Name() string {
	return "ConversationalFlow"
}

func (f *ConversationalFlow) MaxSteps() int {
	return 12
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
	norm := strings.ToLower(strings.TrimSpace(flowName))
	if norm == "epic" || norm == "guided_epic" {
		return thinkgraph.PrefixEpic
	}
	if flow != nil {
		fn := strings.ToLower(strings.TrimSpace(flow.Name()))
		if fn == "epicflow" || fn == "guidedepicflow" {
			return thinkgraph.PrefixEpic
		}
	}
	return thinkgraph.PrefixFlow
}

func (f *ConversationalFlow) shouldStartWithChat(state FlowState) bool {
	roleOverride := strings.ToLower(strings.TrimSpace(state.RoleOverride))
	if roleOverride == "manager" || roleOverride == "architect" {
		return false
	}
	if roleOverride == "chat" {
		return true
	}
	return f.enableChatRole
}

func (f *ConversationalFlow) Next(state FlowState) FlowDirective {
	// 1. User-initiated turn override (e.g. /guided, /epic, or explicit UI flow shortcut) bypasses triage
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
					Prompt:                    state.Prompt,
					ContextStrategy:           state.ContextStrategy,
					ExecutionMode:             state.ExecutionMode,
					InitialTasks:              append([]SubAgentTask(nil), state.InitialTasks...),
					AutoChallengeBeforeReview: state.AutoChallengeBeforeReview,
					ChallengeRetention:        state.ChallengeRetention,
				},
			}
		}
		return FlowDirective{
			Action:  ActionFinish,
			Summary: state.StepOutputs["delegate"].Text,
		}
	}

	// 2. Fast conversational "chat" advisor stage (when ThinkState configures roles.chat and not overridden)
	var managerDigest string
	var managerParentNodeID = state.StepOutputs["chat"].NodeID
	startedWithChat := f.shouldStartWithChat(state)
	if startedWithChat {
		if !state.CompletedSteps["chat"] {
			return FlowDirective{
				StepID: "chat",
				Action: ActionRunLLM,
				Cognition: &CognitionSpec{
					Role:               "chat",
					Prompt:             state.Prompt,
					ContextStrategy:    state.ContextStrategy,
					ModelOverride:      state.ModelOverride,
					ThinkingOverride:   state.ThinkingOverride,
					RoutedIntention:    state.RoutedIntention,
					RouterMode:         state.RouterMode,
					RoutingReason:      state.RoutingReason,
					CacheAffinityHit:   state.CacheAffinityHit,
					TargetSubGraph:     "parent",
					AnticipateResponse: true,
					AllowTools:         true,
				},
			}
		}

		chatStep := state.StepOutputs["chat"]
		if chatStep.Aborted || !chatStep.ToolYielded {
			return FlowDirective{
				Action:  ActionFinish,
				Summary: chatStep.Text,
			}
		}
		if chatStep.YieldedKind == "transition" {
			return FlowDirective{
				Action:  ActionFinish,
				Summary: "transition",
			}
		}
		if chatStep.YieldedKind != "escalate" {
			return FlowDirective{
				Action:  ActionFinish,
				Summary: chatStep.Text,
			}
		}
		managerDigest = formatEscalationBrief(chatStep)
		managerParentNodeID = chatStep.NodeID
	}

	// 3. Lead Architect ("manager") stage.
	// When escalated from "chat", let the Architect keep its own default model/thinking/long strategy
	// unless the user explicitly specified a ContextStrategy override; when entry started directly on
	// "manager", apply ModelOverride / ThinkingOverride / RoutedIntention directly to "manager".
	mgrModelOverride := state.ModelOverride
	mgrThinkingOverride := state.ThinkingOverride
	mgrRoutedIntention := state.RoutedIntention
	mgrRouterMode := state.RouterMode
	mgrRoutingReason := state.RoutingReason
	mgrCacheAffinityHit := state.CacheAffinityHit
	if startedWithChat {
		mgrModelOverride = ""
		mgrThinkingOverride = ""
		mgrRoutedIntention = ""
		mgrRouterMode = ""
		mgrRoutingReason = ""
		mgrCacheAffinityHit = false
	}

	if !state.CompletedSteps["manager"] {
		return FlowDirective{
			StepID: "manager",
			Action: ActionRunLLM,
			Cognition: &CognitionSpec{
				Role:               "manager",
				Prompt:             state.Prompt,
				ContextDigest:      managerDigest,
				ContextStrategy:    state.ContextStrategy,
				ModelOverride:      mgrModelOverride,
				ThinkingOverride:   mgrThinkingOverride,
				RoutedIntention:    mgrRoutedIntention,
				RouterMode:         mgrRouterMode,
				RoutingReason:      mgrRoutingReason,
				CacheAffinityHit:   mgrCacheAffinityHit,
				ParentNodeID:       managerParentNodeID,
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
				Prompt:                    state.Prompt,
				ContextStrategy:           state.ContextStrategy,
				ExecutionMode:             mgrStep.YieldedExecutionMode(),
				InitialTasks:              mgrStep.YieldedTasks(),
				AutoChallengeBeforeReview: state.AutoChallengeBeforeReview,
				ChallengeRetention:        state.ChallengeRetention,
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