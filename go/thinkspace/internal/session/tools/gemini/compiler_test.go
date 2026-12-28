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

	scaffoldTool := tools.NewScaffoldThinkStateTool([]string{"golang", "concept"})
	proposeTool := tools.NewProposeChangeTool()
	epicTool := tools.NewProposeEpicTool()
	queryTool := tools.NewQueryLensTool(nil)
	digestTool := tools.NewCreateDigestTool(nil)

	genaiTools := gemini.CompileCoreToolsWithEpic(scaffoldTool, proposeTool, epicTool, queryTool, digestTool, cfg)

	if len(genaiTools) != 1 {
		t.Fatalf("Expected 1 GenAI Tool object, got %d", len(genaiTools))
	}

	decls := genaiTools[0].FunctionDeclarations
	if len(decls) != 5 {
		t.Fatalf("Expected 5 function declarations, got %d", len(decls))
	}

	scaffoldDecl := decls[0]
	if scaffoldDecl.Name != "scaffold_thinkstate" {
		t.Errorf("Expected 'scaffold_thinkstate', got %s", scaffoldDecl.Name)
	}
	targetProp := scaffoldDecl.Parameters.Properties[tools.TargetThinkState]
	if targetProp.Type != genai.TypeString {
		t.Errorf("Schema lock failed: expected string type for target_think_state")
	}
	if len(targetProp.Enum) != 2 || targetProp.Enum[0] != "golang" {
		t.Errorf("Enum injection failed for scaffold_thinkstate tool")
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
	execModeProp, hasExecMode := proposeDecl.Parameters.Properties[tools.ExecutionModeArg]
	if !hasExecMode || !slices.Equal(execModeProp.Enum, []string{"direct", "collaborative", "competitive"}) {
		t.Errorf("Expected execution_mode enum [direct collaborative competitive] on standard ProposeChange, got %+v", execModeProp)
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

func TestCompileProposeChange_MaxAgentsOneStripsMultiAgentFieldsAndRequiresInstruction(t *testing.T) {
	intakeCfg := thinkstate.Config{
		Roles: thinkstate.RolesConfig{
			Manager: thinkstate.ManagerConfig{
				Tools: thinkstate.ToolsConfig{
					ProposeChange: thinkstate.ToolProposeChangeConfig{
						MaxAgents: 1,
					},
				},
			},
		},
	}

	decl := gemini.CompileProposeChange(tools.NewProposeChangeToolWithStates([]string{"concept"}), intakeCfg)
	for _, forbidden := range []string{tools.ExecutionModeArg, tools.AgentCount, tools.AgentInstructions} {
		if _, exists := decl.Parameters.Properties[forbidden]; exists {
			t.Errorf("expected %q to be stripped from Gemini schema when max_agents == 1", forbidden)
		}
	}
	if !slices.Contains(decl.Parameters.Required, tools.Instruction) {
		t.Errorf("expected 'instruction' to be required when max_agents == 1, got %v", decl.Parameters.Required)
	}
}

func TestCompileRegistryTools_EnforcesRoleIsolationForChatAndArchitect(t *testing.T) {
	cfg := thinkstate.Config{
		Roles: thinkstate.RolesConfig{
			Chat: thinkstate.ChatConfig{
				Tools: thinkstate.ToolsConfig{
					EscalateToArchitect: thinkstate.ToolEscalateConfig{
						Description: "Custom Escalate",
					},
					InspectWorkspace: thinkstate.ToolInspectWorkspaceConfig{
						Description: "Custom Scout",
					},
				},
			},
			Manager: thinkstate.ManagerConfig{
				Tools: thinkstate.ToolsConfig{
					ProposeGuidedEpic: thinkstate.ToolProposeEpicConfig{
						Description: "Custom Guided Epic",
					},
				},
			},
		},
	}

	// 1. Chat registry includes escalate, inspect_workspace, and query_lens (no propose_* or scaffold_thinkstate)
	chatReg := tools.NewRegistry()
	chatReg.Register(tools.NewEscalateToArchitectTool())
	chatReg.Register(tools.NewInspectWorkspaceTool(nil, []string{"golang", "concept"}))
	chatReg.Register(tools.NewQueryLensTool(nil))

	chatCompiled := gemini.CompileRegistryTools(chatReg, cfg)
	if len(chatCompiled) != 1 || len(chatCompiled[0].FunctionDeclarations) != 3 {
		t.Fatalf("expected 3 chat declarations, got %+v", chatCompiled)
	}
	var chatNames []string
	for _, d := range chatCompiled[0].FunctionDeclarations {
		chatNames = append(chatNames, d.Name)
	}
	if !slices.Contains(chatNames, "escalate_to_architect") ||
		!slices.Contains(chatNames, "inspect_workspace") ||
		slices.Contains(chatNames, "propose_change") ||
		slices.Contains(chatNames, "scaffold_thinkstate") {
		t.Errorf("unexpected chat tool names: %v", chatNames)
	}

	// 2. Manager registry includes scaffold_thinkstate, propose_change, and propose_guided_epic
	mgrReg := tools.NewRegistry()
	mgrReg.Register(tools.NewScaffoldThinkStateTool([]string{"golang"}))
	mgrReg.Register(tools.NewProposeChangeTool())
	mgrReg.Register(tools.NewProposeGuidedEpicTool())

	mgrCompiled := gemini.CompileRegistryTools(mgrReg, cfg)
	if len(mgrCompiled) != 1 || len(mgrCompiled[0].FunctionDeclarations) != 3 {
		t.Fatalf("expected 3 manager declarations, got %+v", mgrCompiled)
	}
	if mgrCompiled[0].FunctionDeclarations[0].Name != "scaffold_thinkstate" {
		t.Errorf("expected scaffold_thinkstate first, got %q", mgrCompiled[0].FunctionDeclarations[0].Name)
	}
	if mgrCompiled[0].FunctionDeclarations[2].Name != "propose_guided_epic" ||
		mgrCompiled[0].FunctionDeclarations[2].Description != "Custom Guided Epic" {
		t.Errorf("unexpected propose_guided_epic declaration: %+v", mgrCompiled[0].FunctionDeclarations[2])
	}
}

func TestCompileProposeChange_RequiresThinkStateWhenActiveStateIsIntake(t *testing.T) {
	intakeTool := tools.NewProposeChangeToolWithStates([]string{"concept", "golang"}).
		WithToolchainGate("intake", nil, nil)

	decl := gemini.CompileProposeChange(intakeTool, thinkstate.Config{})
	if !slices.Contains(decl.Parameters.Required, tools.ActionThinkState) {
		t.Errorf("expected %q to be required when activeThinkState is 'intake', got %v",
			tools.ActionThinkState, decl.Parameters.Required)
	}
}