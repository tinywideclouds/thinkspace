package flows

import (
	"fmt"
	"log/slog"
)

type ResearchConfig struct {
	MaxSteps       int    `yaml:"max_steps"`
	ResearchPrompt string `yaml:"research_prompt"`
}

type ResearchFlow struct {
	logger *slog.Logger
	config ResearchConfig
}

func NewResearchFlow(logger *slog.Logger, config ResearchConfig) *ResearchFlow {
	return &ResearchFlow{
		logger: logger,
		config: config,
	}
}

func (f *ResearchFlow) Name() string {
	return "ResearchFlow"
}

func (f *ResearchFlow) MaxSteps() int {
	if f.config.MaxSteps <= 0 {
		return 10
	}
	return f.config.MaxSteps
}

func (f *ResearchFlow) Next(state FlowState) FlowDirective {
	if state.ResolutionDone || state.Aborted {
		summary := ""
		if state.LastStep != nil {
			summary = state.LastStep.Text
		}
		return FlowDirective{
			Action:  ActionFinish,
			Summary: summary,
		}
	}

	if len(state.Candidates) == 0 {
		if len(state.InitialTasks) == 0 {
			return FlowDirective{
				Action: ActionError,
				Error:  fmt.Errorf("manager provided no topics to research"),
			}
		}

		tasks := make([]SubAgentTask, len(state.InitialTasks))
		for i, t := range state.InitialTasks {
			tCopy := t
			if tCopy.AgentID == "" {
				tCopy.AgentID = fmt.Sprintf("researcher-%d", i+1)
			}
			tCopy.Instruction = fmt.Sprintf("%s\nTopic: %s", f.config.ResearchPrompt, t.Instruction)
			tasks[i] = tCopy
		}

		return FlowDirective{
			Action: ActionSpawnAgents,
			Tasks:  tasks,
		}
	}

	if len(state.Candidates) > 0 {
		hasPass := false
		for _, c := range state.Candidates {
			if c.Passed {
				hasPass = true
				break
			}
		}
		if !hasPass {
			return FlowDirective{
				Action: ActionError,
				Error:  fmt.Errorf("all research agents failed to compile their notes"),
			}
		}

		return FlowDirective{Action: ActionManualReview}
	}

	return FlowDirective{Action: ActionFinish}
}
