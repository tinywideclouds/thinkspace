package cognition

import (
	"bytes"
	"reflect"
	"slices"
	"sort"
)

// FileContextDelta describes how a single workbench file changed between T_sent and T_now.
type FileContextDelta struct {
	Path      string `json:"path"`
	Status    string `json:"status"` // "added", "removed", "modified"
	OldTokens int    `json:"old_tokens"`
	NewTokens int    `json:"new_tokens"`
}

// ContextDelta summarizes exact structural differences between a historical ThinkBundle (T_sent)
// and a newly simulated ThinkBundle (T_now).
type ContextDelta struct {
	Identical             bool               `json:"identical"`
	ConfigChanged         bool               `json:"config_changed"`
	OldConfigScope        string             `json:"old_config_scope,omitempty"`
	NewConfigScope        string             `json:"new_config_scope,omitempty"`
	PersonaChanged        bool               `json:"persona_changed"`
	FormattingChanged     bool               `json:"formatting_changed"`
	ChangedMapbookLayers  []string           `json:"changed_mapbook_layers,omitempty"`
	AddedLongTermCount    int                `json:"added_long_term_count"`
	RemovedLongTermCount  int                `json:"removed_long_term_count"`
	WorkingMemoryOldCount int                `json:"working_memory_old_count"`
	WorkingMemoryNewCount int                `json:"working_memory_new_count"`
	WorkingMemoryChanged  bool               `json:"working_memory_changed"`
	CatalystChanged       bool               `json:"catalyst_changed"`
	InTurnChanged         bool               `json:"in_turn_changed,omitempty"`
	ContextSourcesChanged bool               `json:"context_sources_changed,omitempty"`
	FileDeltas            []FileContextDelta `json:"file_deltas,omitempty"`
	TokenDelta            int                `json:"token_delta"`
}

func totalBundleTokens(b ThinkBundle) int {
	total := EstimateTextTokens(b.Rules.Persona) + EstimateTextTokens(b.Rules.FormattingConstraints)
	for _, v := range b.Mapbook.Maps {
		total += EstimateTextTokens(v)
	}
	for _, v := range b.Trajectory.CombinedLongTermMemory() {
		total += EstimateTextTokens(v)
	}
	for _, v := range b.Trajectory.WorkingMemory {
		total += EstimateTextTokens(v.Content)
	}
	total += EstimateTextTokens(b.Trajectory.Catalyst.Content)
	for _, ev := range b.Trajectory.InTurnEvents {
		total += estimateTrajectoryEventTokens(ev)
	}
	for _, item := range b.Workbench {
		if item.TokenCount > 0 {
			total += item.TokenCount
		} else {
			total += EstimateTextTokens(item.Content)
		}
	}
	return total
}

func inTurnEventsEqual(a, b []TrajectoryEvent) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Role != b[i].Role || a[i].Content != b[i].Content {
			return false
		}
		if (a[i].ToolCall == nil) != (b[i].ToolCall == nil) {
			return false
		}
		if a[i].ToolCall != nil {
			if a[i].ToolCall.ID != b[i].ToolCall.ID ||
				a[i].ToolCall.Name != b[i].ToolCall.Name ||
				!bytes.Equal(a[i].ToolCall.ThoughtSignature, b[i].ToolCall.ThoughtSignature) ||
				!reflect.DeepEqual(a[i].ToolCall.Args, b[i].ToolCall.Args) {
				return false
			}
		}
		if (a[i].ToolResponse == nil) != (b[i].ToolResponse == nil) {
			return false
		}
		if a[i].ToolResponse != nil && *a[i].ToolResponse != *b[i].ToolResponse {
			return false
		}
	}
	return true
}

// ComputeContextDelta compares an As-Sent ThinkBundle against a newly simulated As-Now ThinkBundle.
func ComputeContextDelta(asSent, asNow ThinkBundle) ContextDelta {
	delta := ContextDelta{
		PersonaChanged:        asSent.Rules.Persona != asNow.Rules.Persona,
		FormattingChanged:     asSent.Rules.FormattingConstraints != asNow.Rules.FormattingConstraints,
		WorkingMemoryOldCount: len(asSent.Trajectory.WorkingMemory),
		WorkingMemoryNewCount: len(asNow.Trajectory.WorkingMemory),
		CatalystChanged:       asSent.Trajectory.Catalyst.Content != asNow.Trajectory.Catalyst.Content || asSent.Trajectory.Catalyst.Role != asNow.Trajectory.Catalyst.Role,
		InTurnChanged:         !inTurnEventsEqual(asSent.Trajectory.InTurnEvents, asNow.Trajectory.InTurnEvents),
		ContextSourcesChanged: !slices.Equal(asSent.ContextSources, asNow.ContextSources),
		TokenDelta:            totalBundleTokens(asNow) - totalBundleTokens(asSent),
	}

	allLayers := make(map[string]bool)
	for k := range asSent.Mapbook.Maps {
		allLayers[k] = true
	}
	for k := range asNow.Mapbook.Maps {
		allLayers[k] = true
	}
	for layer := range allLayers {
		if asSent.Mapbook.Maps[layer] != asNow.Mapbook.Maps[layer] {
			delta.ChangedMapbookLayers = append(delta.ChangedMapbookLayers, layer)
		}
	}
	sort.Strings(delta.ChangedMapbookLayers)

	sentCombined := asSent.Trajectory.CombinedLongTermMemory()
	nowCombined := asNow.Trajectory.CombinedLongTermMemory()
	sentLTM := make(map[string]int, len(sentCombined))
	for _, item := range sentCombined {
		sentLTM[item]++
	}
	nowLTM := make(map[string]int, len(nowCombined))
	for _, item := range nowCombined {
		nowLTM[item]++
	}
	for item, count := range nowLTM {
		if diff := count - sentLTM[item]; diff > 0 {
			delta.AddedLongTermCount += diff
		}
	}
	for item, count := range sentLTM {
		if diff := count - nowLTM[item]; diff > 0 {
			delta.RemovedLongTermCount += diff
		}
	}

	if len(asSent.Trajectory.WorkingMemory) != len(asNow.Trajectory.WorkingMemory) {
		delta.WorkingMemoryChanged = true
	} else {
		for i := range asSent.Trajectory.WorkingMemory {
			if asSent.Trajectory.WorkingMemory[i].Role != asNow.Trajectory.WorkingMemory[i].Role ||
				asSent.Trajectory.WorkingMemory[i].Content != asNow.Trajectory.WorkingMemory[i].Content {
				delta.WorkingMemoryChanged = true
				break
			}
		}
	}

	sentFiles := make(map[string]WorkbenchItem, len(asSent.Workbench))
	for _, f := range asSent.Workbench {
		sentFiles[f.Path] = f
	}
	nowFiles := make(map[string]WorkbenchItem, len(asNow.Workbench))
	for _, f := range asNow.Workbench {
		nowFiles[f.Path] = f
	}

	allPaths := make(map[string]bool)
	for p := range sentFiles {
		allPaths[p] = true
	}
	for p := range nowFiles {
		allPaths[p] = true
	}

	sortedPaths := make([]string, 0, len(allPaths))
	for p := range allPaths {
		sortedPaths = append(sortedPaths, p)
	}
	sort.Strings(sortedPaths)

	for _, p := range sortedPaths {
		oldF, hadOld := sentFiles[p]
		newF, hasNew := nowFiles[p]
		oldTok := oldF.TokenCount
		if oldTok == 0 && oldF.Content != "" {
			oldTok = EstimateTextTokens(oldF.Content)
		}
		newTok := newF.TokenCount
		if newTok == 0 && newF.Content != "" {
			newTok = EstimateTextTokens(newF.Content)
		}

		switch {
		case !hadOld && hasNew:
			delta.FileDeltas = append(delta.FileDeltas, FileContextDelta{
				Path: p, Status: "added", OldTokens: 0, NewTokens: newTok,
			})
		case hadOld && !hasNew:
			delta.FileDeltas = append(delta.FileDeltas, FileContextDelta{
				Path: p, Status: "removed", OldTokens: oldTok, NewTokens: 0,
			})
		case oldF.Content != newF.Content:
			delta.FileDeltas = append(delta.FileDeltas, FileContextDelta{
				Path: p, Status: "modified", OldTokens: oldTok, NewTokens: newTok,
			})
		}
	}

	delta.Identical = !delta.PersonaChanged &&
		!delta.FormattingChanged &&
		len(delta.ChangedMapbookLayers) == 0 &&
		delta.AddedLongTermCount == 0 &&
		delta.RemovedLongTermCount == 0 &&
		!delta.WorkingMemoryChanged &&
		!delta.CatalystChanged &&
		!delta.InTurnChanged &&
		!delta.ContextSourcesChanged &&
		len(delta.FileDeltas) == 0

	return delta
}

// ApplyConfigProvenanceDelta enriches delta with ThinkState YAML tier/hash drift.
func ApplyConfigProvenanceDelta(delta *ContextDelta, oldScope, oldSHA, newScope, newSHA string) {
	if delta == nil {
		return
	}
	delta.OldConfigScope = oldScope
	delta.NewConfigScope = newScope
	if (oldSHA != "" && newSHA != "" && oldSHA != newSHA) || (oldScope != "" && newScope != "" && oldScope != newScope) {
		delta.ConfigChanged = true
		delta.Identical = false
	}
}