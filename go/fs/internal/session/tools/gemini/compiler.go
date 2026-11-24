package gemini

import (
	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func CompileCoreTools(
	transition *tools.TransitionThinkStateTool,
	propose *tools.ProposeChangeTool,
	query *tools.QueryLensTool,
	digest *tools.CreateDigestTool,
	config thinkstate.Config,
) []*genai.Tool {
	return CompileCoreToolsWithEpic(transition, propose, nil, query, digest, config)
}

func CompileCoreToolsWithEpic(
	transition *tools.TransitionThinkStateTool,
	propose *tools.ProposeChangeTool,
	proposeEpic *tools.ProposeEpicTool,
	query *tools.QueryLensTool,
	digest *tools.CreateDigestTool,
	config thinkstate.Config,
) []*genai.Tool {
	var declarations []*genai.FunctionDeclaration

	if transition != nil {
		declarations = append(declarations, CompileTransitionThinkState(transition))
	}
	if propose != nil {
		declarations = append(declarations, CompileProposeChange(propose, config))
	}
	if proposeEpic != nil {
		declarations = append(declarations, CompileProposeEpic(proposeEpic, config))
	}
	if query != nil {
		declarations = append(declarations, CompileQueryLens(query, config))
	}
	if digest != nil {
		declarations = append(declarations, CompileCreateDigest(digest, config))
	}

	if len(declarations) == 0 {
		return nil
	}

	return []*genai.Tool{{FunctionDeclarations: declarations}}
}
