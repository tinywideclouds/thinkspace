package facade_test

import (
	"strings"
	"testing"
	"time"

	"uuid"

	"google.golang.org/protobuf/encoding/protojson"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

func TestRESTChatsCodecs_ChatMetaGraphEventsDigestsMutationsContextsAndLenses(t *testing.T) {
	strict := protojson.UnmarshalOptions{DiscardUnknown: false}

	// 1. ChatMeta, ChatMetaList & CreateChatRequest / CreateChatOptions
	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	chatMeta := thinkspace.ChatMeta{
		ID:               "shuruppak-edition",
		Name:             "Instructions of Shuruppak",
		CreatedAt:        now,
		SourceRoot:       "ng-ui",
		ActiveThinkState: "concept",
		ActiveBranch:     "main",
	}
	chatBytes, err := facade.MarshalRESTChatMeta(chatMeta)
	if err != nil {
		t.Fatalf("MarshalRESTChatMeta failed: %v", err)
	}
	if !strings.Contains(string(chatBytes), `"createdAt"`) || !strings.Contains(string(chatBytes), `"sourceRoot"`) {
		t.Errorf("expected camelCase createdAt & sourceRoot on wire, got: %s", string(chatBytes))
	}
	gotChat, err := facade.UnmarshalRESTChatMeta(chatBytes)
	if err != nil || gotChat.ID != chatMeta.ID || gotChat.SourceRoot != "ng-ui" || !gotChat.CreatedAt.Equal(now) {
		t.Errorf("unexpected ChatMeta round-trip: %+v (err=%v)", gotChat, err)
	}

	chatListBytes, err := facade.MarshalRESTChatMetaList([]thinkspace.ChatMeta{chatMeta})
	if err != nil {
		t.Fatalf("MarshalRESTChatMetaList failed: %v", err)
	}
	gotChats, err := facade.UnmarshalRESTChatMetaList(chatListBytes)
	if err != nil || len(gotChats) != 1 || gotChats[0].Name != "Instructions of Shuruppak" {
		t.Errorf("unexpected ChatMetaList round-trip: %+v (err=%v)", gotChats, err)
	}

	if emptyName, err := facade.UnmarshalRESTCreateChatRequest(nil); err != nil || emptyName != "" {
		t.Errorf("expected empty CreateChatRequest body to return '', got %q (err=%v)", emptyName, err)
	}
	if reqName, err := facade.UnmarshalRESTCreateChatRequest([]byte(`{"name":"Hurrian Hymn"}`)); err != nil || reqName != "Hurrian Hymn" {
		t.Errorf("unexpected CreateChatRequest decode: %q (err=%v)", reqName, err)
	}
	chatOpts, err := facade.UnmarshalRESTCreateChatOptions([]byte(`{"name":"Angular UI","sourceRoot":"ng-ui","activeThinkState":"typescript","focusPrompt":"Place components in libs/llm/ui"}`))
	if err != nil || chatOpts.SourceRoot != "ng-ui" || chatOpts.ActiveThinkState != "typescript" || chatOpts.FocusPrompt != "Place components in libs/llm/ui" {
		t.Errorf("unexpected CreateChatOptions decode: %+v (err=%v)", chatOpts, err)
	}

	// 2. GraphEvents, Digests, Mutations, SpaceContexts & Lenses
	ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Translate Shuruppak")
	node := thinkgraph.Node{Event: ev}

	evBytes, err := facade.MarshalRESTGraphEvents([]thinkgraph.Node{node})
	if err != nil {
		t.Fatalf("MarshalRESTGraphEvents failed: %v", err)
	}
	var pbEvList pb.GraphEventList
	if err := strict.Unmarshal(evBytes, &pbEvList); err != nil || len(pbEvList.Events) != 1 {
		t.Fatalf("strict GraphEventList unmarshal failed: %+v (err=%v)", &pbEvList, err)
	}

	digest := thinkgraph.DigestMeta{
		ID:               uuid.NewV7(),
		Title:            "Sumerian Wisdom Literature",
		Summary:          "Early Dynastic IIIa Abu Salabikh witnesses.",
		IsSticky:         true,
		Tags:             []string{"sumerian", "shuruppak"},
		SummarizedEvents: []uuid.UUID{ev.ID},
	}
	digListBytes, err := facade.MarshalRESTDigestList([]thinkgraph.DigestMeta{digest})
	if err != nil {
		t.Fatalf("MarshalRESTDigestList failed: %v", err)
	}
	var pbDigList pb.DigestList
	if err := strict.Unmarshal(digListBytes, &pbDigList); err != nil ||
		len(pbDigList.Digests) != 1 ||
		!pbDigList.Digests[0].IsSticky ||
		pbDigList.Digests[0].Kind != pb.DigestKind_DIGEST_KIND_MAIN {
		t.Fatalf("strict DigestList unmarshal failed: %+v (err=%v)", &pbDigList, err)
	}

	patchDig, err := facade.UnmarshalRESTPatchDigestRequest([]byte(`{"isSticky":false,"title":"Updated Chapter"}`))
	if err != nil || patchDig.IsSticky == nil || *patchDig.IsSticky || patchDig.Title == nil || *patchDig.Title != "Updated Chapter" {
		t.Errorf("unexpected PatchDigestInput: %+v (err=%v)", patchDig, err)
	}

	pinReq, err := facade.UnmarshalRESTPinEventRequest([]byte(`{"pinUi":true,"pinContext":false}`))
	if err != nil || pinReq.PinUI == nil || !*pinReq.PinUI || pinReq.PinContext == nil || *pinReq.PinContext {
		t.Errorf("unexpected PinEventInput: %+v (err=%v)", pinReq, err)
	}

	if updContent, err := facade.UnmarshalRESTUpdateEventRequest([]byte(`{"content":"Amended text"}`)); err != nil || updContent != "Amended text" {
		t.Errorf("unexpected UpdateEventRequest: %q (err=%v)", updContent, err)
	}

	if detReason, err := facade.UnmarshalRESTDetachEventRequest([]byte(`{"reason":"noise"}`)); err != nil || detReason != "noise" {
		t.Errorf("unexpected DetachEventRequest: %q (err=%v)", detReason, err)
	}

	sc := thinkgraph.SpaceContext{ID: uuid.NewV7(), Content: "Preserve cuneiform Unicode", Tags: []string{"sumerian"}}
	scListBytes, err := facade.MarshalRESTSpaceContextList([]thinkgraph.SpaceContext{sc})
	if err != nil {
		t.Fatalf("MarshalRESTSpaceContextList failed: %v", err)
	}
	var pbSCList pb.SpaceContextList
	if err := strict.Unmarshal(scListBytes, &pbSCList); err != nil || len(pbSCList.Contexts) != 1 {
		t.Fatalf("strict SpaceContextList unmarshal failed: %+v (err=%v)", &pbSCList, err)
	}

	scContent, scTags, err := facade.UnmarshalRESTCreateSpaceContextRequest([]byte(`{"content":"Use Go 1.27","tags":["golang"]}`))
	if err != nil || scContent != "Use Go 1.27" || len(scTags) != 1 || scTags[0] != "golang" {
		t.Errorf("unexpected CreateSpaceContextRequest decode: content=%q tags=%v err=%v", scContent, scTags, err)
	}

	lensBytes, err := facade.MarshalRESTLensResult("sumerian", thinkgraph.LensResult{
		Nodes:         []thinkgraph.Node{node},
		Digests:       []thinkgraph.DigestMeta{digest},
		SpaceContexts: []thinkgraph.SpaceContext{sc},
	})
	if err != nil {
		t.Fatalf("MarshalRESTLensResult failed: %v", err)
	}
	var pbLens pb.LensResult
	if err := strict.Unmarshal(lensBytes, &pbLens); err != nil ||
		pbLens.Tag != "sumerian" ||
		len(pbLens.Events) != 1 ||
		len(pbLens.Digests) != 1 ||
		len(pbLens.SpaceContexts) != 1 {
		t.Fatalf("strict LensResult unmarshal failed: %+v (err=%v)", &pbLens, err)
	}
}