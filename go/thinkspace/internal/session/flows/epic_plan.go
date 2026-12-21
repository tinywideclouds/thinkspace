package flows

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/fileutils"
)

// WorkPackageStatus tracks the lifecycle state of a single node inside EpicGraphPlan.
type WorkPackageStatus string

const (
	WorkPackagePending   WorkPackageStatus = "pending"
	WorkPackageRunning   WorkPackageStatus = "running"
	WorkPackageCompleted WorkPackageStatus = "completed"
	WorkPackageFailed    WorkPackageStatus = "failed"
	WorkPackageBlocked   WorkPackageStatus = "blocked"
	WorkPackageSkipped   WorkPackageStatus = "skipped"
)

// FanInMode controls what main-timeline output is emitted when a wave or work package completes.
type FanInMode string

const (
	FanInUnspecified    FanInMode = ""
	FanInTimelineReview FanInMode = "timeline_review"
	FanInBriefReceipt   FanInMode = "brief_receipt"
	FanInGraphOnly      FanInMode = "graph_only"
)

// NormalizeFanInMode normalizes raw wire/YAML fan-in mode values, returning FanInUnspecified when unset or unknown.
func NormalizeFanInMode(raw FanInMode) FanInMode {
	switch FanInMode(strings.ToLower(strings.TrimSpace(string(raw)))) {
	case FanInTimelineReview:
		return FanInTimelineReview
	case FanInBriefReceipt:
		return FanInBriefReceipt
	case FanInGraphOnly:
		return FanInGraphOnly
	default:
		return FanInUnspecified
	}
}

// WorkPackage defines a single dependency-ordered unit of work within an EpicGraphPlan,
// strictly scoped to a single ThinkState (language/plugin domain).
type WorkPackage struct {
	ID               string            `json:"id" yaml:"id"`
	Title            string            `json:"title" yaml:"title"`
	ThinkState       string            `json:"think_state,omitempty" yaml:"think_state,omitempty"`
	Instruction      string            `json:"instruction" yaml:"instruction"`
	DependsOn        []string          `json:"depends_on,omitempty" yaml:"depends_on,omitempty"`
	TargetFiles      []string          `json:"target_files,omitempty" yaml:"target_files,omitempty"`
	AgentCount       int               `json:"agent_count,omitempty" yaml:"agent_count,omitempty"`
	RequireGate      bool              `json:"require_gate,omitempty" yaml:"require_gate,omitempty"`
	RiskReason       string            `json:"risk_reason,omitempty" yaml:"risk_reason,omitempty"`
	Status           WorkPackageStatus `json:"status,omitempty" yaml:"status,omitempty"`
	CandidateID      string            `json:"candidate_id,omitempty" yaml:"candidate_id,omitempty"`
	LeafNodeID       uuid.UUID         `json:"leaf_node_id,omitempty" yaml:"leaf_node_id,omitempty"`
	FailureTrace     string            `json:"failure_trace,omitempty" yaml:"failure_trace,omitempty"`
	RecoveryGuidance string            `json:"recovery_guidance,omitempty" yaml:"recovery_guidance,omitempty"`
	Attempt          int               `json:"attempt,omitempty" yaml:"attempt,omitempty"`
	SubFlowID        string            `json:"sub_flow_id,omitempty" yaml:"sub_flow_id,omitempty"`
	FanInMode        FanInMode         `json:"fan_in_mode,omitempty" yaml:"fan_in_mode,omitempty"`
}

func (wp WorkPackage) EffectiveInstruction() string {
	base := strings.TrimSpace(wp.Instruction)
	if guidance := strings.TrimSpace(wp.RecoveryGuidance); guidance != "" {
		return fmt.Sprintf("%s\n\n[Recovery Guidance]:\n%s", base, guidance)
	}
	return base
}

func (wp WorkPackage) NormalizedTargetFiles() []string {
	if len(wp.TargetFiles) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(wp.TargetFiles))
	out := make([]string, 0, len(wp.TargetFiles))
	for _, f := range wp.TargetFiles {
		clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(f)))
		if clean == "" || clean == "." || seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	return out
}

func (wp WorkPackage) validateAndSanitizeTargetFiles() ([]string, error) {
	if len(wp.TargetFiles) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(wp.TargetFiles))
	out := make([]string, 0, len(wp.TargetFiles))
	for _, raw := range wp.TargetFiles {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || trimmed == "." {
			continue
		}
		clean, err := fileutils.SanitizeRelativePath(trimmed)
		if err != nil {
			return nil, fmt.Errorf("work package %q has invalid target_file %q: %w", wp.ID, raw, err)
		}
		if clean == "" || seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	return out, nil
}

// EpicGraphPlan represents the pre-compiled dependency DAG of work packages held in FlowState
// and ticked off as waves execute and merge.
type EpicGraphPlan struct {
	Goal             string            `json:"goal" yaml:"goal"`
	Invariants       string            `json:"invariants,omitempty" yaml:"invariants,omitempty"`
	Packages         []WorkPackage     `json:"packages" yaml:"packages"`
	DefaultFanInMode FanInMode         `json:"default_fan_in_mode,omitempty" yaml:"default_fan_in_mode,omitempty"`
	PhaseFanInModes  map[int]FanInMode `json:"phase_fan_in_modes,omitempty" yaml:"phase_fan_in_modes,omitempty"`
}

// EffectiveFanInMode resolves the fan-in output mode for a 0-based waveIndex and optional completed package IDs.
func (p *EpicGraphPlan) EffectiveFanInMode(waveIndex int, completedPackageIDs []string) FanInMode {
	if p != nil {
		for _, pkgID := range completedPackageIDs {
			if wp, ok := p.FindPackage(pkgID); ok {
				if m := NormalizeFanInMode(wp.FanInMode); m != FanInUnspecified {
					return m
				}
			}
		}
		if p.PhaseFanInModes != nil {
			if m := NormalizeFanInMode(p.PhaseFanInModes[waveIndex]); m != FanInUnspecified {
				return m
			}
		}
		if m := NormalizeFanInMode(p.DefaultFanInMode); m != FanInUnspecified {
			return m
		}
	}
	return FanInTimelineReview
}

// ParseEpicPlanJSON extracts and validates an EpicGraphPlan from raw planner LLM output
// (stripping optional markdown code fences).
func ParseEpicPlanJSON(raw string) (*EpicGraphPlan, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return nil, fmt.Errorf("planner returned empty response")
	}

	if strings.HasPrefix(cleaned, "```") {
		if firstNL := strings.Index(cleaned, "\n"); firstNL != -1 {
			cleaned = cleaned[firstNL+1:]
		}
		if lastFence := strings.LastIndex(cleaned, "```"); lastFence != -1 {
			cleaned = cleaned[:lastFence]
		}
		cleaned = strings.TrimSpace(cleaned)
	}

	var plan EpicGraphPlan
	if err := json.Unmarshal([]byte(cleaned), &plan); err != nil {
		return nil, fmt.Errorf("invalid epic plan JSON: %w", err)
	}
	if err := plan.ValidateAndNormalize(); err != nil {
		return nil, err
	}
	return &plan, nil
}

// ValidateAndNormalize checks for non-empty package IDs, contained target file paths,
// valid dependency references, and DAG acyclicity via Kahn's topological sort.
func (p *EpicGraphPlan) ValidateAndNormalize() error {
	if p == nil || len(p.Packages) == 0 {
		return fmt.Errorf("epic plan must contain at least one work package")
	}

	p.DefaultFanInMode = NormalizeFanInMode(p.DefaultFanInMode)
	if len(p.PhaseFanInModes) > 0 {
		cleanedModes := make(map[int]FanInMode, len(p.PhaseFanInModes))
		for k, v := range p.PhaseFanInModes {
			if norm := NormalizeFanInMode(v); k >= 0 && norm != FanInUnspecified {
				cleanedModes[k] = norm
			}
		}
		if len(cleanedModes) > 0 {
			p.PhaseFanInModes = cleanedModes
		} else {
			p.PhaseFanInModes = nil
		}
	}

	indexByID := make(map[string]int, len(p.Packages))
	for i := range p.Packages {
		wp := &p.Packages[i]
		wp.ID = strings.TrimSpace(wp.ID)
		if wp.ID == "" {
			return fmt.Errorf("work package at index %d is missing an id", i)
		}
		if _, dup := indexByID[wp.ID]; dup {
			return fmt.Errorf("duplicate work package id %q", wp.ID)
		}
		indexByID[wp.ID] = i

		wp.ThinkState = strings.TrimSpace(wp.ThinkState)
		if strings.TrimSpace(wp.Instruction) == "" {
			return fmt.Errorf("work package %q is missing an instruction", wp.ID)
		}
		if wp.AgentCount < 1 {
			wp.AgentCount = 1
		}
		if wp.Status == "" {
			wp.Status = WorkPackagePending
		}
		wp.FanInMode = NormalizeFanInMode(wp.FanInMode)

		sanitizedFiles, fileErr := wp.validateAndSanitizeTargetFiles()
		if fileErr != nil {
			return fileErr
		}
		wp.TargetFiles = sanitizedFiles
	}

	inDegree := make(map[string]int, len(p.Packages))
	dependents := make(map[string][]string, len(p.Packages))
	for _, wp := range p.Packages {
		inDegree[wp.ID] = 0
	}

	for i := range p.Packages {
		wp := &p.Packages[i]
		seenDeps := make(map[string]bool, len(wp.DependsOn))
		var cleanDeps []string
		for _, rawDep := range wp.DependsOn {
			dep := strings.TrimSpace(rawDep)
			if dep == "" || seenDeps[dep] {
				continue
			}
			seenDeps[dep] = true
			if dep == wp.ID {
				return fmt.Errorf("work package %q cannot depend on itself", wp.ID)
			}
			if _, exists := indexByID[dep]; !exists {
				return fmt.Errorf("work package %q depends on unknown package %q", wp.ID, dep)
			}
			cleanDeps = append(cleanDeps, dep)
			inDegree[wp.ID]++
			dependents[dep] = append(dependents[dep], wp.ID)
		}
		wp.DependsOn = cleanDeps
	}

	var queue []string
	for _, wp := range p.Packages {
		if inDegree[wp.ID] == 0 {
			queue = append(queue, wp.ID)
		}
	}

	visited := 0
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		visited++
		for _, next := range dependents[curr] {
			inDegree[next]--
			if inDegree[next] == 0 {
				queue = append(queue, next)
			}
		}
	}

	if visited != len(p.Packages) {
		return fmt.Errorf("epic plan contains a dependency cycle (%d of %d packages resolved)", visited, len(p.Packages))
	}

	return nil
}

func (p *EpicGraphPlan) Clone() *EpicGraphPlan {
	if p == nil {
		return nil
	}
	cp := *p
	if p.PhaseFanInModes != nil {
		cp.PhaseFanInModes = maps.Clone(p.PhaseFanInModes)
	}
	if p.Packages != nil {
		cp.Packages = make([]WorkPackage, len(p.Packages))
		for i, wp := range p.Packages {
			wpCopy := wp
			if wp.DependsOn != nil {
				wpCopy.DependsOn = append([]string(nil), wp.DependsOn...)
			}
			if wp.TargetFiles != nil {
				wpCopy.TargetFiles = append([]string(nil), wp.TargetFiles...)
			}
			cp.Packages[i] = wpCopy
		}
	}
	return &cp
}

func (p *EpicGraphPlan) FindPackage(id string) (*WorkPackage, bool) {
	if p == nil {
		return nil, false
	}
	for i := range p.Packages {
		if p.Packages[i].ID == id {
			return &p.Packages[i], true
		}
	}
	return nil, false
}

// NextReadyBatch returns the next set of pending work packages whose dependencies are satisfied
// and whose target_files do not overlap with one another. Multi-agent packages (AgentCount > 1)
// are isolated into single-package batches so they can run competitive FanOut sub-flows.
func (p *EpicGraphPlan) NextReadyBatch() []WorkPackage {
	if p == nil {
		return nil
	}

	statusByID := make(map[string]WorkPackageStatus, len(p.Packages))
	for _, wp := range p.Packages {
		statusByID[wp.ID] = wp.Status
	}

	var ready []WorkPackage
	for _, wp := range p.Packages {
		if wp.Status != WorkPackagePending {
			continue
		}
		depsSatisfied := true
		for _, dep := range wp.DependsOn {
			st := statusByID[dep]
			if st != WorkPackageCompleted && st != WorkPackageSkipped {
				depsSatisfied = false
				break
			}
		}
		if depsSatisfied {
			ready = append(ready, wp)
		}
	}

	if len(ready) == 0 {
		return nil
	}

	if ready[0].AgentCount > 1 {
		return []WorkPackage{ready[0]}
	}

	var batch []WorkPackage
	claimedFiles := make(map[string]bool)
	for _, wp := range ready {
		if wp.AgentCount > 1 {
			continue
		}
		if len(wp.TargetFiles) == 0 {
			if len(batch) == 0 {
				return []WorkPackage{wp}
			}
			continue
		}

		overlaps := false
		for _, f := range wp.TargetFiles {
			if claimedFiles[f] {
				overlaps = true
				break
			}
		}
		if overlaps {
			continue
		}

		for _, f := range wp.TargetFiles {
			claimedFiles[f] = true
		}
		batch = append(batch, wp)
	}

	return batch
}

// PropagateBlocks marks any pending work package whose dependency has failed or been blocked
// as WorkPackageBlocked without touching unrelated branches of the DAG.
func (p *EpicGraphPlan) PropagateBlocks() {
	if p == nil {
		return
	}
	changed := true
	for changed {
		changed = false
		statusByID := make(map[string]WorkPackageStatus, len(p.Packages))
		for _, wp := range p.Packages {
			statusByID[wp.ID] = wp.Status
		}

		for i := range p.Packages {
			wp := &p.Packages[i]
			if wp.Status != WorkPackagePending {
				continue
			}
			for _, dep := range wp.DependsOn {
				st := statusByID[dep]
				if st == WorkPackageFailed || st == WorkPackageBlocked {
					wp.Status = WorkPackageBlocked
					changed = true
					break
				}
			}
		}
	}
}

// ClearBlocks restores blocked packages back to pending when their upstream dependencies
// are no longer failed or blocked (e.g., after retry, force_accept, or skip).
func (p *EpicGraphPlan) ClearBlocks() {
	if p == nil {
		return
	}
	for i := range p.Packages {
		if p.Packages[i].Status == WorkPackageBlocked {
			p.Packages[i].Status = WorkPackagePending
		}
	}
	p.PropagateBlocks()
}

func (p *EpicGraphPlan) AllTerminal() bool {
	if p == nil || len(p.Packages) == 0 {
		return true
	}
	for _, wp := range p.Packages {
		if wp.Status != WorkPackageCompleted && wp.Status != WorkPackageSkipped {
			return false
		}
	}
	return true
}

func (p *EpicGraphPlan) FailedPackages() []WorkPackage {
	if p == nil {
		return nil
	}
	var failed []WorkPackage
	for _, wp := range p.Packages {
		if wp.Status == WorkPackageFailed {
			failed = append(failed, wp)
		}
	}
	return failed
}

func (p *EpicGraphPlan) HasActionableFailures() bool {
	return len(p.FailedPackages()) > 0
}

// MergeReplan preserves all already-completed or skipped work packages as immutable
// and replaces the unmerged tail with the planner's revised packages.
func (p *EpicGraphPlan) MergeReplan(revised *EpicGraphPlan) error {
	if revised == nil {
		return fmt.Errorf("revised epic plan is nil")
	}

	var merged []WorkPackage
	preservedIDs := make(map[string]bool)
	for _, wp := range p.Packages {
		if wp.Status == WorkPackageCompleted || wp.Status == WorkPackageSkipped {
			merged = append(merged, wp)
			preservedIDs[wp.ID] = true
		}
	}

	for _, wp := range revised.Packages {
		if preservedIDs[wp.ID] {
			continue
		}
		wpCopy := wp
		wpCopy.Status = WorkPackagePending
		wpCopy.CandidateID = ""
		wpCopy.LeafNodeID = uuid.Nil()
		wpCopy.FailureTrace = ""
		wpCopy.SubFlowID = ""
		merged = append(merged, wpCopy)
	}

	var preservedPhaseModes map[int]FanInMode
	if p.PhaseFanInModes != nil {
		preservedPhaseModes = maps.Clone(p.PhaseFanInModes)
	}

	candidate := &EpicGraphPlan{
		Goal:             p.Goal,
		Invariants:       p.Invariants,
		Packages:         merged,
		DefaultFanInMode: p.DefaultFanInMode,
		PhaseFanInModes:  preservedPhaseModes,
	}
	if strings.TrimSpace(revised.Goal) != "" {
		candidate.Goal = revised.Goal
	}
	if strings.TrimSpace(revised.Invariants) != "" {
		candidate.Invariants = revised.Invariants
	}

	if err := candidate.ValidateAndNormalize(); err != nil {
		return err
	}
	*p = *candidate
	return nil
}

// WorkerContextDigest renders the overarching epic goal, invariants, and completed neighbor status
// so every wave worker sees the full architectural picture before executing its narrow task.
func (p *EpicGraphPlan) WorkerContextDigest() string {
	if p == nil {
		return ""
	}
	var sb strings.Builder
	if strings.TrimSpace(p.Goal) != "" {
		fmt.Fprintf(&sb, "Epic Goal: %s\n", strings.TrimSpace(p.Goal))
	}
	if strings.TrimSpace(p.Invariants) != "" {
		fmt.Fprintf(&sb, "\nArchitectural Invariants:\n%s\n", strings.TrimSpace(p.Invariants))
	}
	sb.WriteString("\nEpic Work Package Map:\n")
	for _, wp := range p.Packages {
		deps := "none"
		if len(wp.DependsOn) > 0 {
			deps = strings.Join(wp.DependsOn, ", ")
		}
		domainMeta := ""
		if strings.TrimSpace(wp.ThinkState) != "" {
			domainMeta = fmt.Sprintf(", domain: %s", strings.TrimSpace(wp.ThinkState))
		}
		fmt.Fprintf(&sb, "- [%s] %s (%s) — depends_on: [%s]%s\n", wp.Status, wp.ID, wp.Title, deps, domainMeta)
	}
	return strings.TrimSpace(sb.String())
}

// SummaryMarkdown renders a human-readable overview of the planned DAG for the Blueprint Gate.
func (p *EpicGraphPlan) SummaryMarkdown() string {
	if p == nil {
		return ""
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "### Epic Plan: %s\n", p.Goal)
	if strings.TrimSpace(p.Invariants) != "" {
		fmt.Fprintf(&sb, "\n**Invariants:** %s\n", strings.TrimSpace(p.Invariants))
	}
	sb.WriteString("\n**Work Packages:**\n")
	for _, wp := range p.Packages {
		deps := "root"
		if len(wp.DependsOn) > 0 {
			deps = strings.Join(wp.DependsOn, ", ")
		}
		domainBadge := ""
		if strings.TrimSpace(wp.ThinkState) != "" {
			domainBadge = fmt.Sprintf(" [%s]", strings.TrimSpace(wp.ThinkState))
		}
		gateBadge := ""
		if wp.RequireGate {
			gateBadge = " [GATE]"
		}
		fmt.Fprintf(&sb, "- `%s` (%s)%s — agents: %d, depends_on: [%s]%s\n", wp.ID, wp.Title, domainBadge, wp.AgentCount, deps, gateBadge)
	}
	return strings.TrimSpace(sb.String())
}

// CompletionSummary renders the final status breakdown across all work packages.
func (p *EpicGraphPlan) CompletionSummary() string {
	if p == nil {
		return "Epic completed."
	}
	completed, skipped := 0, 0
	for _, wp := range p.Packages {
		switch wp.Status {
		case WorkPackageCompleted:
			completed++
		case WorkPackageSkipped:
			skipped++
		}
	}
	if skipped > 0 {
		return fmt.Sprintf("Epic completed (%d package(s) merged, %d skipped).", completed, skipped)
	}
	return fmt.Sprintf("Epic completed (%d package(s) merged).", completed)
}
