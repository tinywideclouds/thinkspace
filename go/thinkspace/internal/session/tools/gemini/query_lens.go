package gemini

import (
	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func CompileQueryLens(tool *tools.QueryLensTool, config thinkstate.Config) *genai.FunctionDeclaration {
	description := tool.DefaultDescription()
	tag := "The tag to query from memory (e.g. 'architecture', 'auth')."
	reasoning := "Why this context is needed for the current turn."

	qCfg := config.Roles.Manager.Tools.QueryLens
	if qCfg.Description == "" {
		qCfg = config.Roles.Chat.Tools.QueryLens
	}
	if qCfg.Description != "" {
		description = qCfg.Description
	}
	if qCfg.TagDescription != "" {
		tag = qCfg.TagDescription
	}
	if qCfg.ReasoningDescription != "" {
		reasoning = qCfg.ReasoningDescription
	}

	return &genai.FunctionDeclaration{
		Name:        tool.Name().String(),
		Description: description,
		Parameters: &genai.Schema{
			Type: genai.TypeObject,
			Properties: map[string]*genai.Schema{
				tools.Tag: {
					Type:        genai.TypeString,
					Description: tag,
				},
				tools.Reasoning: {
					Type:        genai.TypeString,
					Description: reasoning,
				},
			},
			Required: []string{tools.Tag},
		},
	}
}
