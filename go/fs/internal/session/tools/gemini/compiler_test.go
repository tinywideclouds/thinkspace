package gemini_test

import (
	"slices"
	"testing"

	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools/gemini"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func TestCompileCoreTools_OverridesDescriptionsNotSchema(t *testing.T) {
	cfg := thinkstate.Config{
		Roles: thinkstate.RolesConfig{
			Manager: thinkstate.ManagerConfig{
				Tools: thinkstate.ToolsConfig{
					ProposeChange: thinkstate.ToolProposeChangeConfig{
						Description:             "Custom Propose",
						IntentionDescription:    "Custom Intention",
						AssignedTagsDescription: "Custom Tags",
						InstructionDescription:  "Custom Instruction",
					},
					ProposeEpic: thinkstate.ToolProposeEpicConfig{
						Description: "Custom Epic",
					},
					QueryLens: thinkstate.ToolQueryLensConfig{
						Description: "Custom Query",
					},
					CreateDigest: thinkstate.ToolCreateDigestConfig{
						Description: "Custom Digest",
					},
				},
			},
		},
	}

	transitionTool := tools.NewTransitionThinkStateTool([]string{"golang", "concept"})
	proposeTool := tools.NewProposeChangeTool()
	epicTool := tools.NewProposeEpicTool()
	queryTool := tools.NewQueryLensTool(nil)
	digestTool := tools.NewCreateDigestTool(nil)

	genaiTools := gemini.CompileCoreToolsWithEpic(transitionTool, proposeTool, epicTool, queryTool, digestTool, cfg)

	if len(genaiTools) != 1 {
		t.Fatalf("Expected 1 GenAI Tool object, got %d", len(genaiTools))
	}

	decls := genaiTools[0].FunctionDeclarations
	if len(decls) != 5 {
		t.Fatalf("Expected 5 function declarations, got %d", len(decls))
	}

	transitionDecl := decls[0]
	if transitionDecl.Name != "transition_workspace" {
		t.Errorf("Expected 'transition_workspace', got %s", transitionDecl.Name)
	}
	targetProp := transitionDecl.Parameters.Properties[tools.TargetThinkState]
	if targetProp.Type != genai.TypeString {
		t.Errorf("Schema lock failed: expected string type for target_think_state")
	}
	if len(targetProp.Enum) != 2 || targetProp.Enum[0] != "golang" {
		t.Errorf("Enum injection failed for transition tool")
	}

	proposeDecl := decls[1]
	if proposeDecl.Description != "Custom Propose" {
		t.Errorf("YAML config failed to override ProposeChange description")
	}
	intentionProp, ok := proposeDecl.Parameters.Properties[tools.Intention]
	if !ok || intentionProp.Type != genai.TypeString {
		t.Fatalf("Schema lock failed: expected string property 'intention' on ProposeChange")
	}
	if intentionProp.Description != "Custom Intention" {
		t.Errorf("YAML config failed to override Intention description, got %q", intentionProp.Description)
	}
	tagsProp, ok := proposeDecl.Parameters.Properties[tools.AssignedTags]
	if !ok || tagsProp.Type != genai.TypeArray {
		t.Fatalf("Schema lock failed: expected array property 'assigned_tags' on ProposeChange")
	}
	if tagsProp.Description != "Custom Tags" {
		t.Errorf("YAML config failed to override AssignedTags description, got %q", tagsProp.Description)
	}
	if !slices.Contains(proposeDecl.Parameters.Required, tools.Intention) || !slices.Contains(proposeDecl.Parameters.Required, tools.AssignedTags) {
		t.Errorf("Expected 'intention' and 'assigned_tags' to be in ProposeChange required parameters, got %v", proposeDecl.Parameters.Required)
	}
	instructionProp := proposeDecl.Parameters.Properties[tools.Instruction]
	if instructionProp.Description != "Custom Instruction" {
		t.Errorf("YAML config failed to override property description")
	}
	if instructionProp.Type != genai.TypeString {
		t.Errorf("Schema lock failed: expected string type for instruction")
	}

	epicDecl := decls[2]
	if epicDecl.Name != "propose_epic" || epicDecl.Description != "Custom Epic" {
		t.Errorf("unexpected ProposeEpic declaration: name=%q desc=%q", epicDecl.Name, epicDecl.Description)
	}

	queryDecl := decls[3]
	if queryDecl.Description != "Custom Query" {
		t.Errorf("YAML config failed to override QueryLens description")
	}

	digestDecl := decls[4]
	if digestDecl.Description != "Custom Digest" {
		t.Errorf("YAML config failed to override CreateDigest description")
	}
}
