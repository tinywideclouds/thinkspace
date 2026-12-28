package thinkgraph

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
)

type ContextRequest struct {
	Manifest        *ChatManifest
	RecentEvents    []Node
	Catalyst        *Node
	Focus           AttentionFocus
	Amendments      map[string]Node
	MaxWorkingTurns int
}

type ContextProjecter struct{}

func NewContextProjecter() *ContextProjecter {
	return &ContextProjecter{}
}

func (a *ContextProjecter) extractContent(node Node) string {
	switch node.Type {
	case EventFlowLifecycle:
		return fmt.Sprintf("[System: A sub-agent flow is executing or completed. Result: %s]", node.Content)
	case EventCandidateResolution:
		if len(node.Data) > 0 {
			var resMeta struct {
				ResolutionStatus   string `json:"resolution_status"`
				VerificationStatus string `json:"verification_status"`
			}
			if json.Unmarshal(node.Data, &resMeta) == nil && resMeta.ResolutionStatus == "pending" {
				return fmt.Sprintf("[System: A sub-agent candidate completed verification (%s). Result: %s]", resMeta.VerificationStatus, node.Content)
			}
		}
		return fmt.Sprintf("[System: The user resolved a proposal. Result: %s]", node.Content)
	case EventFileUpdate:
		return fmt.Sprintf("[System: Workbench artifact updated. %s]", node.Content)
	case EventPrompt:
		if len(node.Data) > 0 {
			var p Prompt
			if err := json.Unmarshal(node.Data, &p); err == nil && p.Content != "" {
				return p.Content
			}
		}
	case EventModel:
		if len(node.Data) > 0 {
			var m ModelResponse
			if err := json.Unmarshal(node.Data, &m); err == nil && m.Content != "" {
				return m.Content
			}
		}
	}
	return node.Content
}

// TrimWorkingMemoryToTurnPairs keeps at most maxTurns most-recent user-initiated turn pairs
// from working, ensuring the sliced result starts on a "user" beat whenever possible so
// trimming never leaves a leading orphaned "model" response.
func TrimWorkingMemoryToTurnPairs(working []cognition.TrajectoryEvent, maxTurns int) []cognition.TrajectoryEvent {
	if maxTurns <= 0 || len(working) == 0 {
		return working
	}

	userCount := 0
	cutIdx := 0
	foundBoundary := false
	for i := len(working) - 1; i >= 0; i-- {
		if working[i].Role == "user" {
			userCount++
			if userCount == maxTurns {
				cutIdx = i
				foundBoundary = true
				break
			}
		}
	}
	if !foundBoundary {
		return working
	}
	return append([]cognition.TrajectoryEvent(nil), working[cutIdx:]...)
}

func (a *ContextProjecter) Build(ctx context.Context, req ContextRequest) (cognition.Trajectory, error) {
	var trajectory cognition.Trajectory

	var metadata strings.Builder
	metadata.WriteString("[CONTEXT HORIZON METADATA]\n")

	if len(req.Focus.PrimaryFocus) > 0 {
		metadata.WriteString(fmt.Sprintf("Active Topic Focus: %s\n", strings.Join(req.Focus.PrimaryFocus, ", ")))
	}
	if len(req.Focus.RelatedContext) > 0 {
		metadata.WriteString(fmt.Sprintf("Active Tag Bridges: %s\n", strings.Join(req.Focus.RelatedContext, ", ")))
	}
	if len(req.Focus.DormantLenses) > 0 {
		metadata.WriteString(fmt.Sprintf("Dormant Memories Available via query_lens: %s\n", strings.Join(req.Focus.DormantLenses, ", ")))
	}
	horizonMeta := metadata.String()

	var stableContexts []string
	var taggedContexts []string
	var stickyDigests []string
	var recalledDigests []string

	if req.Manifest != nil {
		contexts := make([]SpaceContext, 0, len(req.Manifest.SpaceContexts))
		for _, sc := range req.Manifest.SpaceContexts {
			contexts = append(contexts, sc)
		}
		sort.Slice(contexts, func(i, j int) bool {
			return contexts[i].ID.String() < contexts[j].ID.String()
		})
		for _, sc := range contexts {
			if len(sc.Tags) == 0 {
				stableContexts = append(stableContexts, sc.Content)
			} else {
				taggedContexts = append(taggedContexts, sc.Content)
			}
		}

		digests := make([]DigestMeta, 0, len(req.Manifest.Digests))
		for _, d := range req.Manifest.Digests {
			digests = append(digests, d)
		}
		sort.Slice(digests, func(i, j int) bool {
			return digests[i].ID.String() < digests[j].ID.String()
		})
		for _, d := range digests {
			if d.IsSticky {
				stickyDigests = append(stickyDigests, d.Summary)
			} else {
				recalledDigests = append(recalledDigests, d.Summary)
			}
		}
	}

	// StableMemory holds prefix-invariant items (untagged global SpaceContexts + sticky digests).
	trajectory.StableMemory = make([]string, 0, len(stableContexts)+len(stickyDigests))
	trajectory.StableMemory = append(trajectory.StableMemory, stableContexts...)
	trajectory.StableMemory = append(trajectory.StableMemory, stickyDigests...)

	// RecalledMemory holds turn-dynamic items (horizon metadata + tag-matched SpaceContexts + non-sticky digests).
	trajectory.RecalledMemory = make([]string, 0, 1+len(taggedContexts)+len(recalledDigests))
	trajectory.RecalledMemory = append(trajectory.RecalledMemory, horizonMeta)
	trajectory.RecalledMemory = append(trajectory.RecalledMemory, taggedContexts...)
	trajectory.RecalledMemory = append(trajectory.RecalledMemory, recalledDigests...)

	// LongTermMemory preserves the combined historical view (horizon metadata, SpaceContexts, sticky, recalled).
	trajectory.LongTermMemory = make([]string, 0, len(trajectory.StableMemory)+len(trajectory.RecalledMemory))
	trajectory.LongTermMemory = append(trajectory.LongTermMemory, horizonMeta)
	trajectory.LongTermMemory = append(trajectory.LongTermMemory, stableContexts...)
	trajectory.LongTermMemory = append(trajectory.LongTermMemory, taggedContexts...)
	trajectory.LongTermMemory = append(trajectory.LongTermMemory, stickyDigests...)
	trajectory.LongTermMemory = append(trajectory.LongTermMemory, recalledDigests...)

	// Track whether an EventBranchAnchor separates the last WorkingMemory item from subsequent turns.
	// An Aside branch must NEVER merge its user prompt into a trailing unanswered parent-branch prompt.
	crossedBranchAnchor := false

	for _, node := range req.RecentEvents {
		if node.Type == EventBranchAnchor {
			crossedBranchAnchor = true
			continue
		}
		if node.Type == EventSystem ||
			node.Type == EventBranchFork ||
			node.Type == EventBranchJoin ||
			node.Type == EventThinkStateTransition {
			continue
		}

		role := "user"
		if node.Type == EventModel {
			role = "model"
		}

		content := a.extractContent(node)
		if content == "" {
			continue
		}

		if amendingID, ok := node.Metadata["amended_by"]; ok && req.Amendments != nil {
			if correctionNode, exists := req.Amendments[amendingID]; exists {
				correctionContent := a.extractContent(correctionNode)
				content = fmt.Sprintf("%s\n\n[System Note: This prompt was later amended to: %s]", content, correctionContent)
			}
		}

		if !crossedBranchAnchor && len(trajectory.WorkingMemory) > 0 && trajectory.WorkingMemory[len(trajectory.WorkingMemory)-1].Role == role {
			trajectory.WorkingMemory[len(trajectory.WorkingMemory)-1].Content += "\n\n" + content
		} else {
			if crossedBranchAnchor && role == "user" && len(trajectory.WorkingMemory) > 0 && trajectory.WorkingMemory[len(trajectory.WorkingMemory)-1].Role == "user" {
				trajectory.WorkingMemory = trajectory.WorkingMemory[:len(trajectory.WorkingMemory)-1]
			}
			trajectory.WorkingMemory = append(trajectory.WorkingMemory, cognition.TrajectoryEvent{
				ID:      node.ID,
				Role:    role,
				Content: content,
			})
		}
		crossedBranchAnchor = false
	}

	if req.Catalyst == nil {
		return cognition.Trajectory{}, fmt.Errorf("invalid trajectory state: catalyst node is nil")
	}

	role := "user"
	if req.Catalyst.Type == EventModel {
		role = "model"
	}

	content := a.extractContent(*req.Catalyst)
	if content == "" {
		return cognition.Trajectory{}, fmt.Errorf("invalid trajectory state: catalyst node %s has empty content", req.Catalyst.ID)
	}

	if amendingID, ok := req.Catalyst.Metadata["amended_by"]; ok && req.Amendments != nil {
		if correctionNode, exists := req.Amendments[amendingID]; exists {
			correctionContent := a.extractContent(correctionNode)
			content = fmt.Sprintf("%s\n\n[System Note: This prompt was later amended to: %s]", content, correctionContent)
		}
	}

	if len(trajectory.WorkingMemory) > 0 && trajectory.WorkingMemory[len(trajectory.WorkingMemory)-1].Role == role {
		if crossedBranchAnchor && role == "user" {
			trajectory.WorkingMemory = trajectory.WorkingMemory[:len(trajectory.WorkingMemory)-1]
		} else {
			trailing := trajectory.WorkingMemory[len(trajectory.WorkingMemory)-1]
			trajectory.WorkingMemory = trajectory.WorkingMemory[:len(trajectory.WorkingMemory)-1]
			content = trailing.Content + "\n\n" + content
		}
	}

	if req.MaxWorkingTurns > 0 {
		trajectory.WorkingMemory = TrimWorkingMemoryToTurnPairs(trajectory.WorkingMemory, req.MaxWorkingTurns)
	}

	trajectory.Catalyst = cognition.TrajectoryEvent{
		ID:      req.Catalyst.ID,
		Role:    role,
		Content: content,
	}

	return trajectory, nil
}