package session_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type stubTagSessionHost struct {
	focus    thinkgraph.AttentionFocus
	tagState thinkgraph.BranchTagState
}

func (h *stubTagSessionHost) GetGraphDataForBranch(_ context.Context, _ string) (*thinkgraph.GraphData, error) {
	return &thinkgraph.GraphData{
		Focus: thinkgraph.AttentionFocus{
			PrimaryFocus:   slices.Clone(h.focus.PrimaryFocus),
			RelatedContext: slices.Clone(h.focus.RelatedContext),
			DormantLenses:  slices.Clone(h.focus.DormantLenses),
		},
		TagState: thinkgraph.BranchTagState{
			PinnedTags:            slices.Clone(h.tagState.PinnedTags),
			EpochTags:             slices.Clone(h.tagState.EpochTags),
			FastTags:              slices.Clone(h.tagState.FastTags),
			WarmTurnsRemaining:    h.tagState.WarmTurnsRemaining,
			DigestionHorizonEvent: h.tagState.DigestionHorizonEvent,
		},
	}, nil
}

type spyEventSink struct {
	events []thinkgraph.Node
}

func (s *spyEventSink) StreamTextChunk(*thinkgraph.ChatAddress, uuid.UUID, string) {}
func (s *spyEventSink) StreamGraphEvent(_ *thinkgraph.ChatAddress, node thinkgraph.Node) {
	s.events = append(s.events, node)
}

func TestTagCoordinator_NilSafetyAndThreeSpeedIntercepts(t *testing.T) {
	ctx := context.Background()
	addr := &thinkgraph.ChatAddress{ProjectID: "movies", ChatID: "noir"}

	var nilCoord *session.TagCoordinator
	if err := nilCoord.ApplyWarmFocusUpdate(ctx, addr, tools.FocusTagsUpdate{ActiveTags: []string{"film"}}, nil); err != nil {
		t.Errorf("expected nil error on nil ApplyWarmFocusUpdate, got %v", err)
	}
	if handled, rem, err := nilCoord.InterceptSlashCommand(ctx, addr, "/tag set noir", session.TurnOptions{}, nil); handled || rem != "/tag set noir" || err != nil {
		t.Errorf("expected nil TagCoordinator to pass prompt through untouched, got handled=%v rem=%q err=%v", handled, rem, err)
	}

	logger := testLogger()
	wsRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)
	svcMgr := thinkspace.NewServiceManager(logger, wsRoot, func(string) workbench.Versioner { return &mockVersioner{} }, graphDB)
	svc := svcMgr.GetService("movies")
	broadcaster := topology.NewBroadcasterFromService(logger, svc)

	mainAddr := &thinkgraph.ChatAddress{
		ProjectID: "movies",
		ChatID:    "noir",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, mainAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	host := &stubTagSessionHost{
		focus: thinkgraph.AttentionFocus{
			PrimaryFocus: []string{"film", "noir", "humphrey-bogart"},
		},
		tagState: thinkgraph.BranchTagState{
			PinnedTags: []string{"film", "salon"},
			EpochTags:  []string{"noir", "humphrey-bogart"},
		},
	}
	coord := session.NewTagCoordinator("movies", "noir", host, nil, broadcaster)

	// 1. Bypass checks: normal text, unix path, aside subgraph, and explicit RoleOverride
	for _, raw := range []string{"Tell me about Sinners", "/etc/hosts", "/guided build plan"} {
		handled, rem, err := coord.InterceptSlashCommand(ctx, mainAddr, raw, session.TurnOptions{}, nil)
		if err != nil || handled || rem != raw {
			t.Errorf("expected %q not to be intercepted, got handled=%v rem=%q err=%v", raw, handled, rem, err)
		}
	}
	asideAddr := &thinkgraph.ChatAddress{ProjectID: "movies", ChatID: "noir", SubGraph: thinkgraph.SubGraph{Name: "aside-1234"}}
	if handled, _, _ := coord.InterceptSlashCommand(ctx, asideAddr, "/tag set sinners", session.TurnOptions{}, nil); handled {
		t.Errorf("expected aside subgraph to bypass /tag interception")
	}
	if handled, _, _ := coord.InterceptSlashCommand(ctx, mainAddr, "/tag set sinners", session.TurnOptions{RoleOverride: "manager"}, nil); handled {
		t.Errorf("expected explicit RoleOverride turn to bypass /tag interception")
	}

	// 2. `/tag pin [Film], #Salon` records action="tag_pin" on the graph
	sink := &spyEventSink{}
	handled, rem, err := coord.InterceptSlashCommand(ctx, mainAddr, "/tag pin [Film], #Salon", session.TurnOptions{}, sink)
	if err != nil || !handled || rem != "" {
		t.Fatalf("expected /tag pin handled deterministically, got handled=%v rem=%q err=%v", handled, rem, err)
	}
	if len(sink.events) != 2 || sink.events[1].Metadata["action"] != "tag_pin" || !slices.Equal(sink.events[1].Tags, []string{"film", "salon"}) {
		t.Fatalf("unexpected /tag pin receipt: %+v", sink.events)
	}

	// 3. `/tag set [Southern Gothic], blues` merges pinned + epoch onto a tag_mode="replace" System node
	sink.events = nil
	handled, _, err = coord.InterceptSlashCommand(ctx, mainAddr, "/tag set [Southern Gothic], blues", session.TurnOptions{}, sink)
	if err != nil || !handled {
		t.Fatalf("/tag set failed: handled=%v err=%v", handled, err)
	}
	sysSet := sink.events[1]
	if sysSet.Metadata["tag_mode"] != "replace" ||
		sysSet.Metadata["epoch_tags"] != "southern-gothic,blues" ||
		!slices.Equal(sysSet.Tags, []string{"film", "salon", "southern-gothic", "blues"}) {
		t.Errorf("unexpected /tag set System node: tags=%v meta=%v", sysSet.Tags, sysSet.Metadata)
	}

	// 4. `/tag fast crossroads-scene` records fast_tags without replacing epoch
	sink.events = nil
	handled, _, err = coord.InterceptSlashCommand(ctx, mainAddr, "/tag fast [Crossroads Scene]", session.TurnOptions{}, sink)
	if err != nil || !handled {
		t.Fatalf("/tag fast failed: handled=%v err=%v", handled, err)
	}
	sysFast := sink.events[1]
	if sysFast.Metadata["action"] != "tag_fast" ||
		sysFast.Metadata["tag_mode"] != "" ||
		sysFast.Metadata["fast_tags"] != "crossroads-scene" {
		t.Errorf("unexpected /tag fast System node: %+v", sysFast)
	}

	// 5. Shorthand delta `/tags +vampire -noir -humphrey-bogart -salon` unpins -salon and updates epoch tags!
	sink.events = nil
	handled, _, err = coord.InterceptSlashCommand(ctx, mainAddr, "/tags +vampire -noir -humphrey-bogart -salon", session.TurnOptions{}, sink)
	if err != nil || !handled {
		t.Fatalf("shorthand /tags delta failed: handled=%v err=%v", handled, err)
	}
	// Expect 3 streamed events: implicit tag_unpin(salon) + prompt + tag_update receipt
	if len(sink.events) != 3 || sink.events[0].Metadata["action"] != "tag_unpin" || !slices.Equal(sink.events[0].Tags, []string{"salon"}) {
		t.Fatalf("expected implicit tag_unpin for -salon, got %+v", sink.events)
	}
	if !slices.Equal(sink.events[2].Tags, []string{"film", "vampire"}) || sink.events[2].Metadata["epoch_tags"] != "vampire" {
		t.Errorf("expected updated tags [film vampire] with epoch_tags='vampire', got %+v", sink.events[2])
	}

	// 6. `/tag unpin all` records clear_all="true"
	sink.events = nil
	handled, _, err = coord.InterceptSlashCommand(ctx, mainAddr, "/tag unpin all", session.TurnOptions{}, sink)
	if err != nil || !handled || sink.events[1].Metadata["action"] != "tag_unpin" || sink.events[1].Metadata["clear_all"] != "true" {
		t.Errorf("expected /tag unpin all to emit clear_all=true, got %+v (err=%v)", sink.events, err)
	}

	// 7. `/tag warm`: clamp >10 -> 10 on standalone command; append graph marker + strip prefix on inline prompt
	sink.events = nil
	handled, rem, err = coord.InterceptSlashCommand(ctx, mainAddr, "/tag warm 99", session.TurnOptions{}, sink)
	if err != nil || !handled || rem != "" || sink.events[1].Metadata["warm_turns"] != "10" {
		t.Fatalf("expected standalone '/tag warm 99' to clamp warm_turns='10', got handled=%v rem=%q events=%+v err=%v",
			handled, rem, sink.events, err)
	}

	sink.events = nil
	handled, rem, err = coord.InterceptSlashCommand(ctx, mainAddr, "/tag warm 2 ok - last night's movie: Sinners", session.TurnOptions{}, sink)
	if err != nil || handled || rem != "ok - last night's movie: Sinners" {
		t.Fatalf("expected inline '/tag warm 2 <prompt>' to return handled=false with stripped prompt, got handled=%v rem=%q err=%v",
			handled, rem, err)
	}
	if len(sink.events) != 1 || sink.events[0].Metadata["action"] != "tag_warm" || sink.events[0].Metadata["warm_turns"] != "2" {
		t.Errorf("expected inline /tag warm to append graph tag_warm marker immediately, got %+v", sink.events)
	}

	// 8. ApplyWarmFocusUpdate stamps 3-speed epoch_tags + fast_tags + tag_mode="replace"
	sink.events = nil
	if err := coord.ApplyWarmFocusUpdate(ctx, mainAddr, tools.FocusTagsUpdate{
		PinnedTags:    []string{"film"},
		EpochTags:     []string{"sinners"},
		FastTags:      []string{"crossroads-scene"},
		DropTags:      []string{"noir"},
		ActiveTags:    []string{"film", "sinners", "crossroads-scene"},
		AutoStampTags: []string{"film", "sinners"},
		ReplaceEpoch:  true,
		Reasoning:     "New film subject",
	}, sink); err != nil {
		t.Fatalf("ApplyWarmFocusUpdate failed: %v", err)
	}
	if len(sink.events) != 1 ||
		sink.events[0].Metadata["tag_mode"] != "replace" ||
		sink.events[0].Metadata["epoch_tags"] != "sinners" ||
		sink.events[0].Metadata["fast_tags"] != "crossroads-scene" ||
		sink.events[0].Metadata["dropped_tags"] != "noir" {
		t.Errorf("unexpected ApplyWarmFocusUpdate System node: %+v", sink.events)
	}

	// 9. Bare `/tag` status reports pinned, epoch, fast, and warm-in state
	host.focus.PrimaryFocus = []string{"crossroads-scene", "film", "sinners"}
	host.tagState = thinkgraph.BranchTagState{
		PinnedTags:         []string{"film"},
		EpochTags:          []string{"sinners"},
		FastTags:           []string{"crossroads-scene"},
		WarmTurnsRemaining: 2,
	}
	sink.events = nil
	handled, _, err = coord.InterceptSlashCommand(ctx, mainAddr, "/tag", session.TurnOptions{}, sink)
	if err != nil || !handled ||
		!strings.Contains(sink.events[1].Content, "pinned: #film") ||
		!strings.Contains(sink.events[1].Content, "epoch: #sinners") ||
		!strings.Contains(sink.events[1].Content, "fast: #crossroads-scene") ||
		!strings.Contains(sink.events[1].Content, "warm-in: 2 turn(s) remaining") {
		t.Errorf("expected /tag status summary to report all 3 tiers & warm turns, got %+v (err=%v)", sink.events, err)
	}
}