package bundle_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

func TestBundleAssembler_ThreeSpeedTaggingGraphDerivedHorizonsAndWarmCountdown(t *testing.T) {
	ctx := context.Background()
	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}
	intakeTS, ok := reg.GetThinkState("intake")
	if !ok {
		t.Fatalf("expected default intake ThinkState")
	}

	t0 := time.Now().UTC().Add(-10 * time.Minute)
	nextTS := func(sec int) time.Time { return t0.Add(time.Duration(sec) * time.Second) }

	// 1. Pinned tag (`tag_pin: film`) BEFORE a digested Bogart turn
	pinFilm := thinkgraph.NewEvent(thinkgraph.EventSystem, "Pinned #film")
	pinFilm.Timestamp = nextTS(1)
	pinFilm.Tags = []string{"film"}
	pinFilm.Metadata = map[string]string{"action": "tag_pin"}

	bogartPrompt := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Laurel's line to the police chief")
	bogartPrompt.Timestamp = nextTS(2)
	bogartReply := thinkgraph.NewEvent(thinkgraph.EventModel, "Romantic illusion vs cycle of violence.")
	bogartReply.Timestamp = nextTS(3)
	bogartReply.Tags = []string{"film", "in-a-lonely-place", "humphrey-bogart", "noir"}

	// Digest summarizes bogartPrompt & bogartReply -> graph-derived DigestionHorizon lands at bogartReply.ID!
	bogartDigest := thinkgraph.DigestMeta{
		ID:               uuid.NewV7(),
		Title:            "In a Lonely Place Analysis",
		Summary:          "Bogart plays Dixon Steele with genuine volatility.",
		Tags:             []string{"film", "in-a-lonely-place", "humphrey-bogart", "noir"},
		SummarizedEvents: []uuid.UUID{bogartPrompt.ID, bogartReply.ID},
	}

	// Space graph.yaml configures episodic profile: cadence=on_turn, auto_stamp_epoch=false, fast_depth=1
	wsRoot := t.TempDir()
	spaceCfgDir := filepath.Join(wsRoot, "movies", "chats", "configs")
	if err := os.MkdirAll(spaceCfgDir, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	epGraphYAML := `graph:
  version: 1
  type: "core"
  name: "Episodic Graph"
  tagging:
    default_profile: "episodic"
    profiles:
      episodic:
        cadence: "on_turn"
        auto_stamp_epoch: false
        fast_depth: 1
        rule: "[TAXONOMY RULE]: rotate epoch_tags cleanly on subject switches."
`
	if err := os.WriteFile(filepath.Join(spaceCfgDir, "graph.yaml"), []byte(epGraphYAML), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	epReg, err := reg.ResolveForChat(wsRoot, "movies", "noir")
	if err != nil {
		t.Fatalf("ResolveForChat failed: %v", err)
	}

	chatAddr := &thinkgraph.ChatAddress{ProjectID: "movies", ChatID: "noir"}

	// 2. Post-digest turn BEFORE any new epoch switch:
	// - Bogart messages are excluded from WorkingMemory by graph-derived DigestionHorizon!
	// - Pinned #film crosses the horizon into PrimaryFocus & AutoStampTags!
	sinnersQ1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "ok - last night's movie: Sinners")
	sinnersQ1.Timestamp = nextTS(4)

	preSwitchRepo := &baMockGraphRepo{
		nodes:   []thinkgraph.Node{{Event: pinFilm}, {Event: bogartPrompt}, {Event: bogartReply}, {Event: sinnersQ1}},
		digests: []thinkgraph.DigestMeta{bogartDigest},
	}
	epAssembler := bundle.NewBundleAssembler(nil, preSwitchRepo, thinkgraph.NewContextProjecter(), epReg, wsRoot)

	bPre, gdPre, err := epAssembler.AssembleForRoleWithRegistry(ctx, chatAddr, uuid.Nil(), sinnersQ1.ID, "chat", "intake", intakeTS, epReg)
	if err != nil {
		t.Fatalf("Assemble(pre-switch) failed: %v", err)
	}
	if gdPre.TagState.DigestionHorizonEvent != bogartReply.ID {
		t.Fatalf("expected graph-derived DigestionHorizonEvent == bogartReply (%s), got %s", bogartReply.ID, gdPre.TagState.DigestionHorizonEvent)
	}
	if len(bPre.Trajectory.WorkingMemory) != 0 {
		t.Errorf("expected digested Bogart turns excluded from WorkingMemory, got %+v", bPre.Trajectory.WorkingMemory)
	}
	if !slices.Equal(bPre.TagsToAutoStamp(), []string{"film"}) {
		t.Errorf("expected only pinned ['film'] to auto-stamp before switch, got %v", bPre.TagsToAutoStamp())
	}
	if !strings.Contains(bPre.Rules.Persona, "rotate epoch_tags cleanly on subject switches") {
		t.Errorf("expected graph.yaml tagging rule in Persona, got:\n%s", bPre.Rules.Persona)
	}

	// 3. Arm `/tag warm 3`, emit a 3-speed switch (`epoch_tags: sinners,southern-gothic`, `fast_tags: crossroads-scene`),
	// then advance 2 model turns so `fast_depth: 1` decays `crossroads-scene` out of PrimaryFocus while `epoch_tags` hold!
	warmArm := thinkgraph.NewEvent(thinkgraph.EventSystem, "Armed warm-in for 3 turns")
	warmArm.Timestamp = nextTS(5)
	warmArm.Metadata = map[string]string{"action": "tag_warm", "warm_turns": "3"}

	switchNode := thinkgraph.NewEvent(thinkgraph.EventSystem, "Switched to Sinners")
	switchNode.Timestamp = nextTS(6)
	switchNode.Tags = []string{"film", "sinners", "southern-gothic", "crossroads-scene"}
	switchNode.Metadata = map[string]string{
		"action":     "tag_warm",
		"tag_mode":   "replace",
		"epoch_tags": "sinners,southern-gothic",
		"fast_tags":  "crossroads-scene",
	}

	sinnersA1 := thinkgraph.NewEvent(thinkgraph.EventModel, "Sinners reply 1")
	sinnersA1.Timestamp = nextTS(7)
	sinnersA1.Tags = []string{"film", "sinners", "southern-gothic"}

	sinnersQ2 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Now compare the ending")
	sinnersQ2.Timestamp = nextTS(8)
	sinnersA2 := thinkgraph.NewEvent(thinkgraph.EventModel, "Sinners reply 2")
	sinnersA2.Timestamp = nextTS(9)
	sinnersA2.Tags = []string{"film", "sinners", "southern-gothic"}
	sinnersA2.Metadata = map[string]string{"fast_tags": "ending-motif"}

	sinnersQ3 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Final question on Sinners")
	sinnersQ3.Timestamp = nextTS(10)

	threeSpeedRepo := &baMockGraphRepo{
		nodes: []thinkgraph.Node{
			{Event: pinFilm},
			{Event: bogartPrompt},
			{Event: bogartReply},
			{Event: warmArm},
			{Event: sinnersQ1},
			{Event: switchNode},
			{Event: sinnersA1},
			{Event: sinnersQ2},
			{Event: sinnersA2},
			{Event: sinnersQ3},
		},
		digests: []thinkgraph.DigestMeta{bogartDigest},
	}
	threeSpeedAssembler := bundle.NewBundleAssembler(nil, threeSpeedRepo, thinkgraph.NewContextProjecter(), epReg, wsRoot)
	bPost, gdPost, err := threeSpeedAssembler.AssembleForRoleWithRegistry(ctx, chatAddr, uuid.Nil(), sinnersQ3.ID, "chat", "intake", intakeTS, epReg)
	if err != nil {
		t.Fatalf("Assemble(3-speed) failed: %v", err)
	}

	// 3 warm turns armed minus 2 completed EventModel replies (sinnersA1, sinnersA2) == 1 warm turn remaining!
	if gdPost.TagState.WarmTurnsRemaining != 1 {
		t.Errorf("expected WarmTurnsRemaining == 1 (3 armed - 2 replies), got %d", gdPost.TagState.WarmTurnsRemaining)
	}
	// Newest fast tag ("ending-motif") is in PrimaryFocus; older fast tag ("crossroads-scene") decayed to RelatedContext!
	wantPrimary := []string{"ending-motif", "film", "sinners", "southern-gothic"}
	if !slices.Equal(gdPost.Focus.PrimaryFocus, wantPrimary) {
		t.Errorf("expected PrimaryFocus %v, got %v", wantPrimary, gdPost.Focus.PrimaryFocus)
	}
	if !slices.Equal(gdPost.Focus.RelatedContext, []string{"crossroads-scene"}) {
		t.Errorf("expected older fast_tag 'crossroads-scene' to decay into RelatedContext, got %v", gdPost.Focus.RelatedContext)
	}
	// AutoStampTags includes pinned + epoch, NEVER fast_tags!
	wantAutoStamp := []string{"film", "sinners", "southern-gothic"}
	if !slices.Equal(bPost.TagsToAutoStamp(), wantAutoStamp) {
		t.Errorf("expected AutoStampTags %v (excluding fast_tags), got %v", wantAutoStamp, bPost.TagsToAutoStamp())
	}
}