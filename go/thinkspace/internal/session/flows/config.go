package flows

type FlowConfig struct {
	Name              string `yaml:"name"`
	Description       string `yaml:"description"`
	ManagerGuidelines string `yaml:"manager_guidelines"`
	RetryPrompt       string `yaml:"retry_prompt"`
	ReviewPrompt      string `yaml:"review_prompt"`
	RefinePrompt      string `yaml:"refine_prompt"`
}

const defaultEpicPlannerPrompt = `Decompose this feature or refactoring request into a deterministic, dependency-ordered DAG of work packages.
Respond with ONLY a valid JSON object matching this exact schema (no markdown fences):
{
  "goal": "Concise overarching goal",
  "invariants": "Architectural contracts and rules all waves must preserve",
  "packages": [
    {
      "id": "wp-1",
      "title": "Short work package title",
      "think_state": "golang",
      "instruction": "Self-contained implementation instructions including unit tests",
      "depends_on": [],
      "target_files": ["src/interfaces.go"],
      "agent_count": 1,
      "require_gate": false,
      "risk_reason": ""
    }
  ]
}

Rules:
- Put shared interfaces, core types, and schemas in early packages with empty depends_on.
- Keep concurrent work packages in the same wave disjoint across target_files.
- Enforce strict single-domain purity: NEVER mix multiple languages, plugins, or mounted repositories inside a single work package. Set "think_state" explicitly when targeting a mounted repository or secondary language domain, and split cross-stack features into separate domain-pure packages ordered by their shared contract.
- Use agent_count: 1 for straightforward tasks, and agent_count: 2 or 3 only for high-risk algorithmic or architectural seams.`
