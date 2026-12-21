package gemini

import (
	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
)

func CompileAdjudicateChallenge(tool *tools.AdjudicateChallengeTool) *genai.FunctionDeclaration {
	return &genai.FunctionDeclaration{
		Name:        tool.Name().String(),
		Description: tool.DefaultDescription(),
		Parameters: &genai.Schema{
			Type: genai.TypeObject,
			Properties: map[string]*genai.Schema{
				tools.ChallengeVerdictField: {
					Type: genai.TypeString,
					Enum: []string{
						string(flows.ChallengeVerdictRealBug),
						string(flows.ChallengeVerdictSpecAmbiguity),
					},
					Description: "'real_bug' when the adversarial test exposed a genuine panic, data race, or broken contract; 'spec_ambiguity' when the test asserted an unstated formatting/status preference not required by the spec.",
				},
				tools.ChallengeRationaleField: {
					Type:        genai.TypeString,
					Description: "Technical root-cause analysis comparing the failing test assertion against the specification and implementation.",
				},
				tools.ChallengeBugCritiqueField: {
					Type:        genai.TypeString,
					Description: "When verdict is 'real_bug', explicit repair instructions for the worker detailing how to fix the implementation and add idiomatic regression coverage in the local *_test.go file.",
				},
				tools.ChallengeSummaryField: {
					Type:        genai.TypeString,
					Description: "Concise user-facing summary of what the adversarial audit found and decided.",
				},
			},
			Required: []string{
				tools.ChallengeVerdictField,
				tools.ChallengeRationaleField,
				tools.ChallengeSummaryField,
			},
		},
	}
}
