package gemini

import (
	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func CompileEscalateToArchitect(tool *tools.EscalateToArchitectTool, config thinkstate.Config) *genai.FunctionDeclaration {
	description := tool.DefaultDescription()
	objective := "Clear statement of what the user has asked to plan, review, or implement."
	assignedTags := "Semantic tags categorizing the active architectural focus."
	contextBrief := "Concise synthesis of constraints, trade-offs, and target files established during the conversation."
	recommendedFlow := "Suggested workflow scale ('auto' lets the Architect decide, 'fanout' for single-step tasks, 'guided_epic' for multi-phase plans)."

	escCfg := config.Roles.Chat.Tools.EscalateToArchitect
	if escCfg.Description == "" {
		escCfg = config.Roles.Manager.Tools.EscalateToArchitect
	}
	if escCfg.Description != "" {
		description = escCfg.Description
	}
	if escCfg.ObjectiveDescription != "" {
		objective = escCfg.ObjectiveDescription
	}
	if escCfg.AssignedTagsDescription != "" {
		assignedTags = escCfg.AssignedTagsDescription
	}
	if escCfg.ContextBriefDescription != "" {
		contextBrief = escCfg.ContextBriefDescription
	}
	if escCfg.RecommendedFlowDescription != "" {
		recommendedFlow = escCfg.RecommendedFlowDescription
	}

	return &genai.FunctionDeclaration{
		Name:        tool.Name().String(),
		Description: description,
		Parameters: &genai.Schema{
			Type: genai.TypeObject,
			Properties: map[string]*genai.Schema{
				tools.EscalateObjective: {
					Type:        genai.TypeString,
					Description: objective,
				},
				tools.AssignedTags: {
					Type:        genai.TypeArray,
					Items:       &genai.Schema{Type: genai.TypeString},
					Description: assignedTags,
				},
				tools.EscalateContextBrief: {
					Type:        genai.TypeString,
					Description: contextBrief,
				},
				tools.EscalateRecommendedFlow: {
					Type:        genai.TypeString,
					Enum:        flows.ValidAgentEscalationFlows(),
					Description: recommendedFlow,
				},
			},
			Required: []string{tools.EscalateObjective, tools.AssignedTags, tools.EscalateContextBrief},
		},
	}
}
