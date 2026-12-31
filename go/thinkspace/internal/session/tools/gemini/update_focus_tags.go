package gemini

import (
	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
)

func CompileUpdateFocusTags(tool *tools.UpdateFocusTagsTool) *genai.FunctionDeclaration {
	return &genai.FunctionDeclaration{
		Name:        tool.Name().String(),
		Description: tool.DefaultDescription(),
		Parameters: &genai.Schema{
			Type: genai.TypeObject,
			Properties: map[string]*genai.Schema{
				tools.FocusEpochTags: {
					Type:        genai.TypeArray,
					Items:       &genai.Schema{Type: genai.TypeString},
					Description: "Chapter/subject tags that hold steady across the current discussion epoch until the topic switches (e.g. ['sinners', 'southern-gothic']).",
				},
				tools.FocusFastTags: {
					Type:        genai.TypeArray,
					Items:       &genai.Schema{Type: genai.TypeString},
					Description: "Optional short-lived turn-local detail tags relevant for 1-2 turns that should not stamp onto the whole chapter (e.g. ['crossroads-scene', 'guitar-motif']).",
				},
				tools.FocusDropTags: {
					Type:        genai.TypeArray,
					Items:       &genai.Schema{Type: genai.TypeString},
					Description: "Prior subject tags from earlier turns that no longer apply and must be fenced out of active focus (e.g. ['noir', 'humphrey-bogart']).",
				},
				tools.Reasoning: {
					Type:        genai.TypeString,
					Description: "Brief 1-sentence note explaining why these tags fit the current turn or switch point.",
				},
			},
		},
	}
}