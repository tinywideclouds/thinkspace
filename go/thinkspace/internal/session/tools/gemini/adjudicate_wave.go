package gemini

import (
	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
)

func CompileAdjudicateWave(tool *tools.AdjudicateWaveTool) *genai.FunctionDeclaration {
	return &genai.FunctionDeclaration{
		Name:        tool.Name().String(),
		Description: tool.DefaultDescription(),
		Parameters: &genai.Schema{
			Type: genai.TypeObject,
			Properties: map[string]*genai.Schema{
				tools.WaveRationale: {
					Type:        genai.TypeString,
					Description: "Technical audit notes explaining whether the merged wave satisfies all invariants or why specific packages require rework.",
				},
				tools.WaveMilestoneSummary: {
					Type:        genai.TypeString,
					Description: "Concise user-facing milestone conclusion for the main conversation timeline summarizing what this phase achieved and what comes next.",
				},
				tools.WaveFileSelections: {
					Type:        genai.TypeArray,
					Description: "Optional zero-token file selections to cherry-pick across candidate branches. Leave empty when accepting the full merged wave as-is.",
					Items: &genai.Schema{
						Type: genai.TypeObject,
						Properties: map[string]*genai.Schema{
							"candidate_id": {
								Type:        genai.TypeString,
								Description: "Source candidate identifier (e.g. 'cand-1101').",
							},
							"paths": {
								Type:        genai.TypeArray,
								Items:       &genai.Schema{Type: genai.TypeString},
								Description: "Relative file paths to adopt verbatim from this candidate, or ['*'] for all changed files.",
							},
						},
						Required: []string{"candidate_id", "paths"},
					},
				},
				tools.WaveReworkPackages: {
					Type:        genai.TypeArray,
					Description: "Optional list of flawed work packages to send back for rework before unlocking their dependents. Leave empty when all packages are sound.",
					Items: &genai.Schema{
						Type: genai.TypeObject,
						Properties: map[string]*genai.Schema{
							"package_id": {
								Type:        genai.TypeString,
								Description: "Work package ID in the EpicGraphPlan (e.g. 'wp-2').",
							},
							"base_candidate_id": {
								Type:        genai.TypeString,
								Description: "Optional candidate ID whose draft failed architectural review.",
							},
							"critique": {
								Type:        genai.TypeString,
								Description: "Specific defect or architectural boundary violation the retry worker must fix.",
							},
							"agent_count": {
								Type:        genai.TypeInteger,
								Description: "Optional agent count override for the rework attempt (default 1).",
							},
						},
						Required: []string{"package_id", "critique"},
					},
				},
				tools.WaveRequireHumanGate: {
					Type:        genai.TypeBoolean,
					Description: "Set to true ONLY if a subtle cross-package architectural trade-off requires explicit human approval before landing on the branch.",
				},
			},
			Required: []string{tools.WaveRationale, tools.WaveMilestoneSummary},
		},
	}
}
