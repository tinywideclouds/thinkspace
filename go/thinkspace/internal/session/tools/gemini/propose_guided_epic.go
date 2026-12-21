package gemini

import (
	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func CompileProposeGuidedEpic(tool *tools.ProposeGuidedEpicTool, config thinkstate.Config) *genai.FunctionDeclaration {
	description := tool.DefaultDescription()
	goal := "Clear, user-facing statement of the overarching multi-phase feature, review, or refactoring objective."
	assignedTags := "Semantic tags categorizing this guided epic in the knowledge graph."
	invariants := "Architectural constraints, interface contracts, and non-negotiable rules that every phase must preserve."
	scopeFiles := "Optional list of existing file paths from the Mapbook Directory Tree that anchor the planner's initial inspection."

	guidedCfg := config.Roles.Manager.Tools.ProposeGuidedEpic
	if guidedCfg.Description != "" {
		description = guidedCfg.Description
	}
	if guidedCfg.GoalDescription != "" {
		goal = guidedCfg.GoalDescription
	}
	if guidedCfg.AssignedTagsDescription != "" {
		assignedTags = guidedCfg.AssignedTagsDescription
	}
	if guidedCfg.InvariantsDescription != "" {
		invariants = guidedCfg.InvariantsDescription
	}
	if guidedCfg.ScopeFilesDescription != "" {
		scopeFiles = guidedCfg.ScopeFilesDescription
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
