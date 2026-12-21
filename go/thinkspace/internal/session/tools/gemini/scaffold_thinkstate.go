package gemini

import (
	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
)

func CompileScaffoldThinkState(tool *tools.ScaffoldThinkStateTool) *genai.FunctionDeclaration {
	return &genai.FunctionDeclaration{
		Name:        tool.Name().String(),
		Description: tool.DefaultDescription(),
		Parameters: &genai.Schema{
			Type: genai.TypeObject,
			Properties: map[string]*genai.Schema{
				tools.TargetThinkState: {
					Type:        genai.TypeString,
					Enum:        tool.ValidStates(),
					Description: "The identifier of the specialized ThinkState toolchain/environment to scaffold and initialize.",
				},
				tools.Reasoning: {
					Type:        genai.TypeString,
					Description: "Concrete explanation of why provisioning this toolchain/container is required by the user's explicit build request.",
				},
			},
			Required: []string{tools.TargetThinkState, tools.Reasoning},
		},
	}
}
