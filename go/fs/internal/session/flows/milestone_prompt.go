package flows

import (
	"bytes"
	"fmt"
	"strings"
	"text/template"
)

// MilestoneFileSummary describes a deduplicated file change entry passed into a milestone prompt template.
type MilestoneFileSummary struct {
	Path      string
	Status    string
	Additions int
	Deletions int
}

// MilestonePromptData is the template context passed to a YAML-configured milestone_prompt.
type MilestonePromptData struct {
	PhaseIndex        int
	NextPhaseIndex    int
	Goal              string
	CompletedCount    int
	TotalCount        int
	CompletedPackages []WorkPackage
	ChangedFiles      []MilestoneFileSummary
	NextPackages      []WorkPackage
}

// MilestonePromptRenderer compiles and executes a YAML-supplied Go text/template that formats
// phase-completion context (completed work packages, changed file pointers, and upcoming work)
// for a main-timeline milestone report.
type MilestonePromptRenderer struct {
	tmpl *template.Template
}

// NewMilestonePromptRenderer parses and validates a non-empty milestone prompt template string.
func NewMilestonePromptRenderer(rawTemplate string) (*MilestonePromptRenderer, error) {
	trimmed := strings.TrimSpace(rawTemplate)
	if trimmed == "" {
		return nil, fmt.Errorf("milestone_prompt template is empty")
	}

	tmpl, err := template.New("milestone_prompt").Funcs(template.FuncMap{
		"join": strings.Join,
	}).Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("parsing milestone_prompt template: %w", err)
	}

	return &MilestonePromptRenderer{tmpl: tmpl}, nil
}

// BuildMilestonePromptData extracts completed phase packages, deduplicated file pointers,
// and next-wave preview metadata from plan and agent records.
func BuildMilestonePromptData(
	plan *EpicGraphPlan,
	completedWaveIDs []string,
	records []AgentRecord,
	phaseIndex int,
	nextPackages []WorkPackage,
) MilestonePromptData {
	var goal string
	var totalCount int
	var completedCount int
	var completedPackages []WorkPackage

	completedSet := make(map[string]bool, len(completedWaveIDs))
	for _, id := range completedWaveIDs {
		completedSet[id] = true
	}

	if plan != nil {
		goal = plan.Goal
		totalCount = len(plan.Packages)
		for _, wp := range plan.Packages {
			if wp.Status == WorkPackageCompleted {
				completedCount++
			}
			if completedSet[wp.ID] {
				completedPackages = append(completedPackages, wp)
			}
		}
	}

	var changedFiles []MilestoneFileSummary
	seenFiles := make(map[string]bool)
	for _, rec := range records {
		if len(completedSet) > 0 && !completedSet[rec.AgentID] {
			continue
		}
		for _, fc := range rec.Files {
			if fc.Path == "" || seenFiles[fc.Path] {
				continue
			}
			seenFiles[fc.Path] = true
			changedFiles = append(changedFiles, MilestoneFileSummary{
				Path:      fc.Path,
				Status:    fc.Status,
				Additions: fc.Additions,
				Deletions: fc.Deletions,
			})
		}
	}

	return MilestonePromptData{
		PhaseIndex:        phaseIndex,
		NextPhaseIndex:    phaseIndex + 1,
		Goal:              goal,
		CompletedCount:    completedCount,
		TotalCount:        totalCount,
		CompletedPackages: completedPackages,
		ChangedFiles:      changedFiles,
		NextPackages:      append([]WorkPackage(nil), nextPackages...),
	}
}

// Render executes the compiled milestone prompt template against the phase data.
func (r *MilestonePromptRenderer) Render(data MilestonePromptData) (string, error) {
	if r == nil || r.tmpl == nil {
		return "", fmt.Errorf("milestone prompt renderer is not initialized")
	}

	var buf bytes.Buffer
	if err := r.tmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("executing milestone_prompt template: %w", err)
	}
	return strings.TrimSpace(buf.String()), nil
}
