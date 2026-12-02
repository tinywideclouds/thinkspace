package gemini

import (
	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func CompileInspectWorkspace(tool *tools.InspectWorkspaceTool, config thinkstate.Config) *genai.FunctionDeclaration {
	description := tool.DefaultDescription()
	question := "Specific technical or conceptual question for the read-only scout to verify against workspace files (e.g. 'Does cmd/server/main.go configure http.Server timeouts or graceful shutdown?')."
	paths := "Optional file paths or directory prefixes from the Mapbook Directory Tree to inspect (e.g. ['src/cmd/server/main.go', 'src/internal/handler'])."
	thinkState := "Optional ThinkState domain to use when inspecting a mounted sibling repository or secondary domain; leave empty to use the active ThinkState."

	inspCfg := config.Roles.Chat.Tools.InspectWorkspace
	if inspCfg.Description == "" {
		inspCfg = config.Roles.Manager.Tools.InspectWorkspace
	}
	if inspCfg.Description != "" {
		description = inspCfg.Description
	}
	if inspCfg.QuestionDescription != "" {
		question = inspCfg.QuestionDescription
	}
	if inspCfg.PathsDescription != "" {
		paths = inspCfg.PathsDescription
	}
	if inspCfg.ThinkStateDescription != "" {
		thinkState = inspCfg.ThinkStateDescription
	}

	thinkStateSchema := &genai.Schema{
		Type:        genai.TypeString,
		Description: thinkState,
	}
	if valid := tool.ValidStates(); len(valid) > 0 {
		thinkStateSchema.Enum = valid
	}

	return &genai.FunctionDeclaration{
		Name:        tool.Name().String(),
		Description: description,
		Parameters: &genai.Schema{
			Type: genai.TypeObject,
			Properties: map[string]*genai.Schema{
				tools.InspectQuestion: {
					Type:        genai.TypeString,
					Description: question,
				},
				tools.InspectPaths: {
					Type:        genai.TypeArray,
					Items:       &genai.Schema{Type: genai.TypeString},
					Description: paths,
				},
				tools.InspectThinkState: thinkStateSchema,
			},
			Required: []string{tools.InspectQuestion},
		},
	}
}
