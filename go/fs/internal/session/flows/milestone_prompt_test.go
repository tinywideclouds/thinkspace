package flows_test

import (
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestMilestonePromptRenderer_ValidationAndRendering(t *testing.T) {
	t.Run("Rejects Empty Or Malformed Templates", func(t *testing.T) {
		if _, err := flows.NewMilestonePromptRenderer("   "); err == nil {
			t.Errorf("expected error for empty milestone_prompt template")
		}
		if _, err := flows.NewMilestonePromptRenderer("Phase {{ .PhaseIndex "); err == nil {
			t.Errorf("expected error for malformed milestone_prompt template")
		}
		var nilRenderer *flows.MilestonePromptRenderer
		if _, err := nilRenderer.Render(flows.MilestonePromptData{}); err == nil {
			t.Errorf("expected error when rendering on nil MilestonePromptRenderer")
		}
	})

	t.Run("Builds Deduplicated Data And Renders Template With Join Helper", func(t *testing.T) {
		rawTmpl := `Phase {{ .PhaseIndex }}/{{ .NextPhaseIndex }} ({{ .CompletedCount }}/{{ .TotalCount }}) for {{ .Goal }}:
Done:{{ range .CompletedPackages }} {{ .ID }}{{ end }}
Files:{{ range .ChangedFiles }} {{ .Path }}(+{{ .Additions }}/-{{ .Deletions }}){{ end }}
Next:{{ range .NextPackages }} {{ .ID }}[{{ join .TargetFiles "," }}]{{ end }}`

		renderer, err := flows.NewMilestonePromptRenderer(rawTmpl)
		if err != nil {
			t.Fatalf("NewMilestonePromptRenderer failed: %v", err)
		}

		plan := &flows.EpicGraphPlan{
			Goal: "Modularize session",
			Packages: []flows.WorkPackage{
				{ID: "wp-1", Title: "Core", Instruction: "Extract helpers", Status: flows.WorkPackageCompleted},
				{ID: "wp-2", Title: "Tests", Instruction: "Add unit tests", Status: flows.WorkPackagePending, TargetFiles: []string{"a_test.go", "b_test.go"}},
			},
		}

		records := []flows.AgentRecord{
			{
				AgentID: "wp-1",
				Passed:  true,
				Files: []workbench.FileChangeRef{
					{Path: "src/helpers.go", Status: "added", Additions: 25, Deletions: 0},
					{Path: "src/helpers.go", Status: "modified", Additions: 2, Deletions: 1}, // duplicate path must deduplicate
				},
			},
			{
				AgentID: "unrelated-agent",
				Passed:  true,
				Files: []workbench.FileChangeRef{
					{Path: "src/ignored.go", Status: "added", Additions: 9, Deletions: 0},
				},
			},
		}

		data := flows.BuildMilestonePromptData(plan, []string{"wp-1"}, records, 1, plan.NextReadyBatch())
		out, err := renderer.Render(data)
		if err != nil {
			t.Fatalf("Render failed: %v", err)
		}

		for _, want := range []string{
			"Phase 1/2 (1/2) for Modularize session:",
			"Done: wp-1",
			"Files: src/helpers.go(+25/-0)",
			"Next: wp-2[a_test.go,b_test.go]",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("expected rendered milestone prompt to contain %q, got:\n%s", want, out)
			}
		}
		if strings.Contains(out, "src/ignored.go") {
			t.Errorf("expected files from non-wave agents to be excluded, got:\n%s", out)
		}
	})
}
