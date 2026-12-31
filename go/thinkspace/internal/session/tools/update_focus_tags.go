package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

const UpdateFocusTags ToolName = "update_focus_tags"

const (
	FocusEpochTags = "epoch_tags"
	FocusFastTags  = "fast_tags"
	FocusDropTags  = "drop_tags"
)

type UpdateFocusTagsRequest struct {
	EpochTags []string `json:"epoch_tags,omitempty"`
	FastTags  []string `json:"fast_tags,omitempty"`
	DropTags  []string `json:"drop_tags,omitempty"`
	Reasoning string   `json:"reasoning,omitempty"`
}

// FocusTagsUpdate captures a 3-speed graph tag update produced during a conversational turn:
//   - PinnedTags: branch-pinned lenses preserved across subject switches unless explicitly dropped.
//   - EpochTags: chapter/subject tags that hold steady across the current epoch and auto-stamp onto the reply.
//   - FastTags: short-lived turn-local detail tags that focus immediate recall without auto-stamping indefinitely.
//   - ActiveTags: union of PinnedTags + EpochTags + FastTags (minus DropTags).
//   - AutoStampTags: union of PinnedTags + EpochTags (minus DropTags) stamped onto this turn's EventModel node.
type FocusTagsUpdate struct {
	PinnedTags    []string
	EpochTags     []string
	FastTags      []string
	DropTags      []string
	ActiveTags    []string
	AutoStampTags []string
	ReplaceEpoch  bool
	Reasoning     string
}

// FocusTagsUpdater records a timeline tag event (`tag_warm`) when `update_focus_tags` rotates focus.
type FocusTagsUpdater func(ctx context.Context, address *thinkgraph.ChatAddress, update FocusTagsUpdate) error

type UpdateFocusTagsTool struct {
	pinnedTags []string
	updater    FocusTagsUpdater
}

func NewUpdateFocusTagsTool(pinnedTags []string, updater FocusTagsUpdater) *UpdateFocusTagsTool {
	return &UpdateFocusTagsTool{
		pinnedTags: thinkspace.NormalizeSemanticTags(pinnedTags),
		updater:    updater,
	}
}

func (t *UpdateFocusTagsTool) Name() ToolName {
	return UpdateFocusTags
}

func (t *UpdateFocusTagsTool) DefaultDescription() string {
	return "Update the conversation graph's 3-speed semantic tags—setting `epoch_tags` for the current chapter/subject, `fast_tags` for transient turn-local details, and `drop_tags` for superseded prior-subject tags."
}

func (t *UpdateFocusTagsTool) Execute(ctx context.Context, ec ExecutionContext) (ToolResponse, error) {
	argumentBytes, err := json.Marshal(ec.RawArguments)
	if err != nil {
		return ToolResponse{}, fmt.Errorf("marshaling update_focus_tags arguments: %w", err)
	}

	var req UpdateFocusTagsRequest
	if err := json.Unmarshal(argumentBytes, &req); err != nil {
		return ToolResponse{}, fmt.Errorf("invalid update_focus_tags schema: %w", err)
	}

	epoch := thinkspace.NormalizeSemanticTags(req.EpochTags)
	fast := thinkspace.NormalizeSemanticTags(req.FastTags)
	drop := thinkspace.NormalizeSemanticTags(req.DropTags)

	if len(epoch) == 0 && len(fast) == 0 && len(drop) == 0 {
		return ToolResponse{}, fmt.Errorf("update_focus_tags requires at least one of epoch_tags, fast_tags, or drop_tags")
	}

	dropSet := make(map[string]bool, len(drop))
	for _, d := range drop {
		dropSet[d] = true
	}

	var pinned []string
	if t != nil {
		for _, p := range t.pinnedTags {
			if !dropSet[p] {
				pinned = append(pinned, p)
			}
		}
	}

	replaceEpoch := len(epoch) > 0 || len(drop) > 0

	var autoStamp []string
	seenStamp := make(map[string]bool)
	addStamp := func(tag string) {
		if tag == "" || dropSet[tag] || seenStamp[tag] {
			return
		}
		seenStamp[tag] = true
		autoStamp = append(autoStamp, tag)
	}

	for _, p := range pinned {
		addStamp(p)
	}
	if len(epoch) > 0 {
		for _, e := range epoch {
			addStamp(e)
		}
	} else if ec.Bundle != nil {
		for _, existing := range ec.Bundle.AutoStampTags {
			addStamp(thinkspace.NormalizeSemanticTag(existing))
		}
	}

	active := slices.Clone(autoStamp)
	seenActive := mapsCloneBool(seenStamp)
	var cleanFast []string
	for _, f := range fast {
		if f == "" || dropSet[f] {
			continue
		}
		if !seenStamp[f] {
			cleanFast = append(cleanFast, f)
		}
		if !seenActive[f] {
			seenActive[f] = true
			active = append(active, f)
		}
	}

	update := FocusTagsUpdate{
		PinnedTags:    pinned,
		EpochTags:     epoch,
		FastTags:      cleanFast,
		DropTags:      drop,
		ActiveTags:    active,
		AutoStampTags: autoStamp,
		ReplaceEpoch:  replaceEpoch,
		Reasoning:     strings.TrimSpace(req.Reasoning),
	}

	if t != nil && t.updater != nil {
		if upErr := t.updater(ctx, ec.Address, update); upErr != nil {
			return ToolResponse{}, fmt.Errorf("applying focus tags update: %w", upErr)
		}
	}

	if ec.Bundle != nil {
		ec.Bundle.ActiveTags = slices.Clone(active)
		ec.Bundle.AutoStampTags = slices.Clone(autoStamp)
	}

	if ec.Emitter != nil {
		label := "cleared"
		if len(active) > 0 {
			label = "#" + strings.Join(active, " · #")
		}
		ec.Emitter.Emit(telemetryChannelForAddress(ec.Address), telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "tool_status",
			Timestamp: time.Now(),
			Message:   fmt.Sprintf("Updated graph focus tags: %s", label),
		})
	}

	if ec.Bundle != nil {
		summary := "none"
		if len(active) > 0 {
			summary = strings.Join(active, ", ")
		}
		ec.Bundle.Trajectory.WorkingMemory = append(ec.Bundle.Trajectory.WorkingMemory, cognition.TrajectoryEvent{
			Role:    "user",
			Content: fmt.Sprintf("[System Tool Response: update_focus_tags]\nActive graph tags updated to: [%s]. Proceed with your response to the user.", summary),
		})
	}

	return ToolResponse{}, nil
}

func mapsCloneBool(src map[string]bool) map[string]bool {
	out := make(map[string]bool, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}