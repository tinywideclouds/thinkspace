package gemini

import (
	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func CompileProposeEpic(tool *tools.ProposeEpicTool, config thinkstate.Config) *genai.FunctionDeclaration {
	description := tool.DefaultDescription()
	goal := "Clear, user-facing statement of the overarching feature or refactoring objective."
	assignedTags := "Semantic tags categorizing this epic in the knowledge graph."
	invariants := "Architectural constraints, interface contracts, and non-negotiable rules that every wave must preserve."
	scopeFiles := "Optional list of existing file paths from the Mapbook Directory Tree that anchor the planner's initial inspection."

	epicCfg := config.Roles.Manager.Tools.ProposeEpic
	if epicCfg.Description != "" {
		description = epicCfg.Description
	}
	if epicCfg.GoalDescription != "" {
		goal = epicCfg.GoalDescription
	}
	if epicCfg.AssignedTagsDescription != "" {
		assignedTags = epicCfg.AssignedTagsDescription
	}
	if epicCfg.InvariantsDescription != "" {
		invariants = epicCfg.InvariantsDescription
	}
	if epicCfg.ScopeFilesDescription != "" {
		scopeFiles = epicCfg.ScopeFilesDescription
	}

	return &genai.FunctionDeclaration{
		Name:        tool.Name().String(),
		Description: description,
		Parameters: &genai.Schema{
			Type: genai.TypeObject,
			Properties: map[string]*genai.Schema{
				tools.EpicGoal: {
					Type:        genai.TypeString,
					Description: goal,
				},
				tools.AssignedTags: {
					Type:        genai.TypeArray,
					Items:       &genai.Schema{Type: genai.TypeString},
					Description: assignedTags,
				},
				tools.EpicInvariants: {
					Type:        genai.TypeString,
					Description: invariants,
				},
				tools.EpicScopeFiles: {
					Type:        genai.TypeArray,
					Items:       &genai.Schema{Type: genai.TypeString},
					Description: scopeFiles,
				},
			},
			Required: []string{tools.EpicGoal, tools.AssignedTags},
		},
	}
}
