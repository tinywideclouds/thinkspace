package session

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

const (
	defaultTagWarmTurns = 3
	maxTagWarmTurns     = 10
)

// TagSessionHost is the narrow graph-projection contract required by TagCoordinator.
type TagSessionHost interface {
	GetGraphDataForBranch(ctx context.Context, branch string) (*thinkgraph.GraphData, error)
}

type tagSubcommandKind string

const (
	tagSubStatus tagSubcommandKind = "status"
	tagSubSet    tagSubcommandKind = "set"
	tagSubFast   tagSubcommandKind = "fast"
	tagSubUpdate tagSubcommandKind = "update"
	tagSubPin    tagSubcommandKind = "pin"
	tagSubUnpin  tagSubcommandKind = "unpin"
	tagSubWarm   tagSubcommandKind = "warm"
)

type parsedTagCommand struct {
	kind       tagSubcommandKind
	rawInput   string
	targetTags []string
	addTags    []string
	removeTags []string
	clearAll   bool
	warmTurns  int
	warmPrompt string
}

// TagCoordinator owns `/tag` (`/tags`) 3-speed graph commands (`set`, `fast`, `update`, `pin`,
// `unpin`, `warm`), pre-switch digest chapter flushing, and in-turn `update_focus_tags` graph barriers.
type TagCoordinator struct {
	spaceID     string
	chatID      string
	host        TagSessionHost
	digestor    *SessionDigestor
	broadcaster *topology.Broadcaster
}

func NewTagCoordinator(
	spaceID string,
	chatID string,
	host TagSessionHost,
	digestor *SessionDigestor,
	broadcaster *topology.Broadcaster,
) *TagCoordinator {
	return &TagCoordinator{
		spaceID:     spaceID,
		chatID:      chatID,
		host:        host,
		digestor:    digestor,
		broadcaster: broadcaster,
	}
}

func (tc *TagCoordinator) currentBranchState(ctx context.Context, address *thinkgraph.ChatAddress) (thinkgraph.AttentionFocus, thinkgraph.BranchTagState) {
	if tc == nil || tc.host == nil || address == nil {
		return thinkgraph.AttentionFocus{}, thinkgraph.BranchTagState{}
	}
	gd, err := tc.host.GetGraphDataForBranch(ctx, address.SubGraph.Name)
	if err != nil || gd == nil {
		return thinkgraph.AttentionFocus{}, thinkgraph.BranchTagState{}
	}
	return gd.Focus, gd.TagState
}

// ApplyWarmFocusUpdate appends a 3-speed graph tag update (`tag_warm`) onto the active branch
// timeline when `update_focus_tags` rotates epoch or fast tags during a turn.
func (tc *TagCoordinator) ApplyWarmFocusUpdate(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	update tools.FocusTagsUpdate,
	sink gate.EventSink,
) error {
	if tc == nil || tc.broadcaster == nil || address == nil || len(update.ActiveTags) == 0 {
		return nil
	}

	msg := fmt.Sprintf("🏷️ Focus updated → %s", formatHashTagPills(update.ActiveTags))
	if update.Reasoning != "" {
		msg = fmt.Sprintf("%s (%s)", msg, update.Reasoning)
	}

	sysEv := thinkgraph.NewEvent(thinkgraph.EventSystem, msg)
	sysEv.Tags = slices.Clone(update.ActiveTags)
	sysEv.Metadata["action"] = "tag_warm"
	if update.ReplaceEpoch {
		sysEv.Metadata["tag_mode"] = "replace"
	}
	if len(update.EpochTags) > 0 {
		sysEv.Metadata["epoch_tags"] = strings.Join(update.EpochTags, ",")
	}
	if len(update.FastTags) > 0 {
		sysEv.Metadata["fast_tags"] = strings.Join(update.FastTags, ",")
	}
	if len(update.DropTags) > 0 {
		sysEv.Metadata["dropped_tags"] = strings.Join(update.DropTags, ",")
	}
	return tc.broadcaster.AppendAndStream(ctx, address, sysEv, sink)
}

func (tc *TagCoordinator) appendDeterministicTagTurn(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	rawCommand string,
	action string,
	tagMode string,
	systemMessage string,
	tags []string,
	extraMeta map[string]string,
	sink gate.EventSink,
) error {
	if tc == nil || tc.broadcaster == nil || address == nil {
		return fmt.Errorf("tag coordinator broadcaster or address unavailable")
	}

	promptEv := thinkgraph.NewEvent(thinkgraph.EventPrompt, rawCommand)
	promptEv.Metadata["action"] = action
	if err := tc.broadcaster.AppendAndStream(ctx, address, promptEv, sink); err != nil {
		return fmt.Errorf("appending tag command prompt: %w", err)
	}

	sysEv := thinkgraph.NewEvent(thinkgraph.EventSystem, systemMessage)
	sysEv.Edges = map[string]string{"parent_id": promptEv.ID.String()}
	sysEv.Metadata["action"] = action
	if tagMode != "" {
		sysEv.Metadata["tag_mode"] = tagMode
	}
	for k, v := range extraMeta {
		sysEv.Metadata[k] = v
	}
	if len(tags) > 0 {
		sysEv.Tags = slices.Clone(tags)
	}
	if err := tc.broadcaster.AppendAndStream(ctx, address, sysEv, sink); err != nil {
		return fmt.Errorf("appending tag command system receipt: %w", err)
	}
	return nil
}

// InterceptSlashCommand evaluates `/tag` (`/tags`) commands on primary conversation tracks.
func (tc *TagCoordinator) InterceptSlashCommand(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	promptText string,
	opts TurnOptions,
	sink gate.EventSink,
) (handled bool, remainingPrompt string, err error) {
	if tc == nil || tc.host == nil || address == nil || thinkgraph.IsAsideSubGraph(address.SubGraph.Name) {
		return false, promptText, nil
	}
	if opts.FlowOverride != "" || opts.RoleOverride != "" {
		return false, promptText, nil
	}

	cmd, matched := parseTagSlashCommand(promptText)
	if !matched {
		return false, promptText, nil
	}

	focus, tagState := tc.currentBranchState(ctx, address)

	switch cmd.kind {
	case tagSubStatus:
		parts := []string{fmt.Sprintf("Active focus: %s", formatHashTagPills(focus.PrimaryFocus))}
		if len(tagState.PinnedTags) > 0 {
			parts = append(parts, fmt.Sprintf("pinned: %s", formatHashTagPills(tagState.PinnedTags)))
		}
		if len(tagState.EpochTags) > 0 {
			parts = append(parts, fmt.Sprintf("epoch: %s", formatHashTagPills(tagState.EpochTags)))
		}
		if len(tagState.FastTags) > 0 {
			parts = append(parts, fmt.Sprintf("fast: %s", formatHashTagPills(tagState.FastTags)))
		}
		if tagState.WarmTurnsRemaining > 0 {
			parts = append(parts, fmt.Sprintf("warm-in: %d turn(s) remaining", tagState.WarmTurnsRemaining))
		}
		msg := "🏷️ " + strings.Join(parts, " · ")
		return true, "", tc.appendDeterministicTagTurn(ctx, address, cmd.rawInput, "tag_status", "", msg, nil, nil, sink)

	case tagSubSet:
		if tc.digestor != nil {
			tc.digestor.FlushBeforeSwitch(ctx, address, uuid.Nil())
		}
		merged := mergeTagsPreservingOrder(tagState.PinnedTags, cmd.targetTags)
		msg := fmt.Sprintf("🏷️ Epoch shifted → %s", formatHashTagPills(merged))
		if len(merged) == 0 {
			msg = "🏷️ Active epoch focus cleared."
		}
		extra := map[string]string{}
		if len(cmd.targetTags) > 0 {
			extra["epoch_tags"] = strings.Join(cmd.targetTags, ",")
		}
		return true, "", tc.appendDeterministicTagTurn(ctx, address, cmd.rawInput, "tag_switch", "replace", msg, merged, extra, sink)

	case tagSubFast:
		msg := fmt.Sprintf("🏷️ Fast turn tags → %s", formatHashTagPills(cmd.targetTags))
		extra := map[string]string{}
		if len(cmd.targetTags) > 0 {
			extra["fast_tags"] = strings.Join(cmd.targetTags, ",")
		}
		return true, "", tc.appendDeterministicTagTurn(ctx, address, cmd.rawInput, "tag_fast", "", msg, cmd.targetTags, extra, sink)

	case tagSubUpdate:
		removeSet := make(map[string]bool, len(cmd.removeTags))
		for _, r := range cmd.removeTags {
			removeSet[r] = true
		}

		// If `-tag` targets a currently pinned tag, record an explicit unpin on the branch first.
		var unpinned []string
		var remainingPinned []string
		for _, p := range tagState.PinnedTags {
			if removeSet[p] {
				unpinned = append(unpinned, p)
			} else {
				remainingPinned = append(remainingPinned, p)
			}
		}
		if len(unpinned) > 0 && tc.broadcaster != nil {
			unpinEv := thinkgraph.NewEvent(thinkgraph.EventSystem, fmt.Sprintf("🏷️ Unpinned → %s", formatHashTagPills(unpinned)))
			unpinEv.Tags = unpinned
			unpinEv.Metadata["action"] = "tag_unpin"
			if err := tc.broadcaster.AppendAndStream(ctx, address, unpinEv, sink); err != nil {
				return true, "", fmt.Errorf("appending implicit tag_unpin: %w", err)
			}
		}

		var keptEpoch []string
		for _, existing := range tagState.EpochTags {
			if !removeSet[existing] {
				keptEpoch = append(keptEpoch, existing)
			}
		}
		if len(keptEpoch) == 0 && len(tagState.FastTags) == 0 {
			for _, existing := range focus.PrimaryFocus {
				if !removeSet[existing] && !slices.Contains(remainingPinned, existing) {
					keptEpoch = append(keptEpoch, existing)
				}
			}
		}
		nextEpoch := mergeTagsPreservingOrder(keptEpoch, cmd.addTags)
		merged := mergeTagsPreservingOrder(remainingPinned, nextEpoch)

		extra := map[string]string{}
		if len(nextEpoch) > 0 {
			extra["epoch_tags"] = strings.Join(nextEpoch, ",")
		}
		msg := fmt.Sprintf("🏷️ Focus updated → %s", formatHashTagPills(merged))
		return true, "", tc.appendDeterministicTagTurn(ctx, address, cmd.rawInput, "tag_update", "replace", msg, merged, extra, sink)

	case tagSubPin:
		if cmd.clearAll {
			return true, "", tc.appendDeterministicTagTurn(
				ctx,
				address,
				cmd.rawInput,
				"tag_unpin",
				"",
				"🏷️ Pinned branch lenses cleared.",
				nil,
				map[string]string{"clear_all": "true"},
				sink,
			)
		}
		msg := fmt.Sprintf("🏷️ Pinned branch lenses → %s", formatHashTagPills(cmd.targetTags))
		return true, "", tc.appendDeterministicTagTurn(ctx, address, cmd.rawInput, "tag_pin", "", msg, cmd.targetTags, nil, sink)

	case tagSubUnpin:
		if cmd.clearAll {
			return true, "", tc.appendDeterministicTagTurn(
				ctx,
				address,
				cmd.rawInput,
				"tag_unpin",
				"",
				"🏷️ Pinned branch lenses cleared.",
				nil,
				map[string]string{"clear_all": "true"},
				sink,
			)
		}
		msg := fmt.Sprintf("🏷️ Unpinned branch lenses → %s", formatHashTagPills(cmd.targetTags))
		return true, "", tc.appendDeterministicTagTurn(ctx, address, cmd.rawInput, "tag_unpin", "", msg, cmd.targetTags, nil, sink)

	case tagSubWarm:
		msg := "🏷️ Auto-tagging warm-in turned off."
		if cmd.warmTurns > 0 {
			msg = fmt.Sprintf("🏷️ Auto-tagging armed for the next %d turn(s).", cmd.warmTurns)
		}
		warmMeta := map[string]string{"warm_turns": strconv.Itoa(cmd.warmTurns)}

		if strings.TrimSpace(cmd.warmPrompt) == "" {
			return true, "", tc.appendDeterministicTagTurn(ctx, address, cmd.rawInput, "tag_warm", "", msg, nil, warmMeta, sink)
		}

		// Inline `/tag warm [N] <prompt>`: record the graph `tag_warm` marker first so BundleAssembler
		// sees WarmTurnsRemaining == N immediately on this turn, then pass stripped prompt through!
		if tc.broadcaster != nil {
			sysEv := thinkgraph.NewEvent(thinkgraph.EventSystem, msg)
			sysEv.Metadata["action"] = "tag_warm"
			sysEv.Metadata["warm_turns"] = strconv.Itoa(cmd.warmTurns)
			if err := tc.broadcaster.AppendAndStream(ctx, address, sysEv, sink); err != nil {
				return true, "", fmt.Errorf("appending inline tag_warm marker: %w", err)
			}
		}
		return false, cmd.warmPrompt, nil
	}

	return false, promptText, nil
}

func parseBracketOrCommaTagList(raw string) []string {
	var parts []string
	var cur strings.Builder
	inBracket := false

	flush := func() {
		if cur.Len() > 0 {
			parts = append(parts, cur.String())
			cur.Reset()
		}
	}

	for _, r := range raw {
		switch {
		case r == '[':
			flush()
			inBracket = true
		case r == ']':
			flush()
			inBracket = false
		case r == ',' || r == ';' || r == '\n':
			flush()
		case !inBracket && (r == ' ' || r == '\t') && !strings.Contains(raw, ",") && !strings.Contains(raw, "["):
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return thinkspace.NormalizeSemanticTags(parts)
}

func parseTagDeltaTokens(raw string) (add []string, remove []string) {
	cleaned := strings.NewReplacer(",", " ", ";", " ").Replace(raw)
	var rawAdd, rawRem []string
	var cur strings.Builder
	inBracket := false
	prefixSign := rune(0)

	flushToken := func() {
		tok := strings.TrimSpace(cur.String())
		cur.Reset()
		if tok == "" {
			prefixSign = 0
			return
		}
		if prefixSign == '-' {
			rawRem = append(rawRem, tok)
		} else {
			rawAdd = append(rawAdd, strings.TrimPrefix(tok, "+"))
		}
		prefixSign = 0
	}

	for _, r := range cleaned {
		switch {
		case !inBracket && (r == '+' || r == '-') && cur.Len() == 0:
			prefixSign = r
		case r == '[':
			inBracket = true
		case r == ']':
			inBracket = false
			flushToken()
		case !inBracket && (r == ' ' || r == '\t' || r == '\r' || r == '\n'):
			flushToken()
		default:
			cur.WriteRune(r)
		}
	}
	flushToken()

	return thinkspace.NormalizeSemanticTags(rawAdd), thinkspace.NormalizeSemanticTags(rawRem)
}

func parseTagSlashCommand(rawPrompt string) (parsedTagCommand, bool) {
	trimmed := strings.TrimSpace(rawPrompt)
	if !strings.HasPrefix(trimmed, "/") {
		return parsedTagCommand{}, false
	}

	var firstToken, rest string
	if idx := strings.IndexAny(trimmed, " \t\r\n"); idx >= 0 {
		firstToken = strings.ToLower(trimmed[:idx])
		rest = strings.TrimSpace(trimmed[idx:])
	} else {
		firstToken = strings.ToLower(trimmed)
	}

	if firstToken != "/tag" && firstToken != "/tags" {
		return parsedTagCommand{}, false
	}
	if rest == "" {
		return parsedTagCommand{kind: tagSubStatus, rawInput: trimmed}, true
	}

	var subToken, subRest string
	if idx := strings.IndexAny(rest, " \t\r\n"); idx >= 0 {
		subToken = strings.ToLower(rest[:idx])
		subRest = strings.TrimSpace(rest[idx:])
	} else {
		subToken = strings.ToLower(rest)
	}

	isClearKeyword := func(s string) bool {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "all", "clear", "none", "off":
			return true
		default:
			return false
		}
	}

	switch subToken {
	case "set", "switch", "replace", "epoch":
		if isClearKeyword(subRest) {
			return parsedTagCommand{kind: tagSubSet, rawInput: trimmed}, true
		}
		return parsedTagCommand{
			kind:       tagSubSet,
			rawInput:   trimmed,
			targetTags: parseBracketOrCommaTagList(subRest),
		}, true

	case "fast", "turn":
		return parsedTagCommand{
			kind:       tagSubFast,
			rawInput:   trimmed,
			targetTags: parseBracketOrCommaTagList(subRest),
		}, true

	case "update", "nudge":
		add, rem := parseTagDeltaTokens(subRest)
		return parsedTagCommand{
			kind:       tagSubUpdate,
			rawInput:   trimmed,
			addTags:    add,
			removeTags: rem,
		}, true

	case "pin", "sticky":
		if isClearKeyword(subRest) {
			return parsedTagCommand{kind: tagSubPin, rawInput: trimmed, clearAll: true}, true
		}
		return parsedTagCommand{
			kind:       tagSubPin,
			rawInput:   trimmed,
			targetTags: parseBracketOrCommaTagList(subRest),
		}, true

	case "unpin":
		if subRest == "" || isClearKeyword(subRest) {
			return parsedTagCommand{kind: tagSubUnpin, rawInput: trimmed, clearAll: true}, true
		}
		return parsedTagCommand{
			kind:       tagSubUnpin,
			rawInput:   trimmed,
			targetTags: parseBracketOrCommaTagList(subRest),
		}, true

	case "warm", "auto":
		turns := defaultTagWarmTurns
		trailing := subRest
		if trailing != "" {
			var maybeNum, afterNum string
			if idx := strings.IndexAny(trailing, " \t\r\n"); idx >= 0 {
				maybeNum = trailing[:idx]
				afterNum = strings.TrimSpace(trailing[idx:])
			} else {
				maybeNum = trailing
			}
			lowerNum := strings.ToLower(maybeNum)
			if lowerNum == "off" || lowerNum == "none" || lowerNum == "clear" {
				turns = 0
				trailing = afterNum
			} else if n, err := strconv.Atoi(maybeNum); err == nil {
				switch {
				case n <= 0:
					turns = 0
				case n > maxTagWarmTurns:
					turns = maxTagWarmTurns
				default:
					turns = n
				}
				trailing = afterNum
			}
		}
		return parsedTagCommand{
			kind:       tagSubWarm,
			rawInput:   trimmed,
			warmTurns:  turns,
			warmPrompt: trailing,
		}, true

	default:
		if strings.HasPrefix(rest, "+") || strings.HasPrefix(rest, "-") {
			add, rem := parseTagDeltaTokens(rest)
			return parsedTagCommand{
				kind:       tagSubUpdate,
				rawInput:   trimmed,
				addTags:    add,
				removeTags: rem,
			}, true
		}
		return parsedTagCommand{
			kind:       tagSubSet,
			rawInput:   trimmed,
			targetTags: parseBracketOrCommaTagList(rest),
		}, true
	}
}

func formatHashTagPills(tags []string) string {
	if len(tags) == 0 {
		return "none"
	}
	parts := make([]string, len(tags))
	for i, t := range tags {
		parts[i] = "#" + t
	}
	return strings.Join(parts, " · ")
}

func mergeTagsPreservingOrder(groups ...[]string) []string {
	var raw []string
	for _, g := range groups {
		raw = append(raw, g...)
	}
	return thinkspace.NormalizeSemanticTags(raw)
}