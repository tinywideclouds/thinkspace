package gemini

import (
	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// CompileRegistryTools compiles Gemini FunctionDeclarations strictly for the tools registered
// in registry so role-scoped tool isolation (e.g., "chat", "manager", "wave_reviewer") is enforced on the wire.
func CompileRegistryTools(registry *tools.Registry, config thinkstate.Config) []*genai.Tool {
	if registry == nil {
		return nil
	}

	var declarations []*genai.FunctionDeclaration

	if scaffold, ok := registry.GetScaffoldThinkState(); ok && scaffold != nil {
		declarations = append(declarations, CompileScaffoldThinkState(scaffold))
	}
	if escalate, ok := registry.GetEscalateToArchitect(); ok && escalate != nil {
		declarations = append(declarations, CompileEscalateToArchitect(escalate, config))
	}
	if propose, ok := registry.GetProposeChange(); ok && propose != nil {
		declarations = append(declarations, CompileProposeChange(propose, config))
	}
	if guidedEpic, ok := registry.GetProposeGuidedEpic(); ok && guidedEpic != nil {
		declarations = append(declarations, CompileProposeGuidedEpic(guidedEpic, config))
	}
	if proposeEpic, ok := registry.GetProposeEpic(); ok && proposeEpic != nil {
		declarations = append(declarations, CompileProposeEpic(proposeEpic, config))
	}
	if inspect, ok := registry.GetInspectWorkspace(); ok && inspect != nil {
		declarations = append(declarations, CompileInspectWorkspace(inspect, config))
	}
	if query, ok := registry.GetQueryLens(); ok && query != nil {
		declarations = append(declarations, CompileQueryLens(query, config))
	}
	if updateTags, ok := registry.GetUpdateFocusTags(); ok && updateTags != nil {
		declarations = append(declarations, CompileUpdateFocusTags(updateTags))
	}
	if digest, ok := registry.GetCreateDigest(); ok && digest != nil {
		declarations = append(declarations, CompileCreateDigest(digest, config))
	}
	if adjudicate, ok := registry.GetAdjudicateWave(); ok && adjudicate != nil {
		declarations = append(declarations, CompileAdjudicateWave(adjudicate))
	}
	if adjudicateChallenge, ok := registry.GetAdjudicateChallenge(); ok && adjudicateChallenge != nil {
		declarations = append(declarations, CompileAdjudicateChallenge(adjudicateChallenge))
	}

	if len(declarations) == 0 {
		return nil
	}

	return []*genai.Tool{{FunctionDeclarations: declarations}}
}

func CompileCoreTools(
	scaffold *tools.ScaffoldThinkStateTool,
	propose *tools.ProposeChangeTool,
	query *tools.QueryLensTool,
	digest *tools.CreateDigestTool,
	config thinkstate.Config,
) []*genai.Tool {
	return CompileCoreToolsWithEpic(scaffold, propose, nil, query, digest, config)
}

func CompileCoreToolsWithEpic(
	scaffold *tools.ScaffoldThinkStateTool,
	propose *tools.ProposeChangeTool,
	proposeEpic *tools.ProposeEpicTool,
	query *tools.QueryLensTool,
	digest *tools.CreateDigestTool,
	config thinkstate.Config,
) []*genai.Tool {
	reg := tools.NewRegistry()
	if scaffold != nil {
		reg.Register(scaffold)
	}
	if propose != nil {
		reg.Register(propose)
	}
	if proposeEpic != nil {
		reg.Register(proposeEpic)
	}
	if query != nil {
		reg.Register(query)
	}
	if digest != nil {
		reg.Register(digest)
	}
	return CompileRegistryTools(reg, config)
}
