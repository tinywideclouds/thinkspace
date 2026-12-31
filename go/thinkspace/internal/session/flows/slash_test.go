package flows_test

import (
	"slices"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
)

func TestSlashRegistry_DefaultSelfRegistrationsSubcommandsMatchingAndGating(t *testing.T) {
	def := flows.DefaultSlashRegistry()

	all := def.All()
	var slashes []string
	var tagCmd *flows.SlashCommand
	for i := range all {
		slashes = append(slashes, all[i].Slash)
		if all[i].Slash == "/tag" {
			cp := all[i]
			tagCmd = &cp
		}
	}
	for _, expected := range []string{"/tag", "/guided", "/epic", "/architect", "/chat"} {
		if !slices.Contains(slashes, expected) {
			t.Errorf("expected built-in command %q to self-register on DefaultSlashRegistry, got %v", expected, slashes)
		}
	}

	if tagCmd == nil || len(tagCmd.Subcommands) != 6 {
		t.Fatalf("expected /tag command with 6 3-speed subcommands, got %+v", tagCmd)
	}
	wantSubs := []string{"/tag set", "/tag fast", "/tag update", "/tag pin", "/tag unpin", "/tag warm"}
	var gotSubs []string
	for _, sub := range tagCmd.Subcommands {
		gotSubs = append(gotSubs, sub.Slash)
	}
	if !slices.Equal(gotSubs, wantSubs) {
		t.Errorf("expected /tag subcommands %v, got %v", wantSubs, gotSubs)
	}

	if cmd, rem, ok := def.MatchInput("/tags [southern gothic], [blues]"); !ok || cmd.Slash != "/tag" || rem != "[southern gothic], [blues]" {
		t.Errorf("expected /tags alias to match /tag, got cmd=%+v rem=%q ok=%v", cmd, rem, ok)
	}

	cloned := tagCmd.Clone()
	cloned.Subcommands[0].Label = "Mutated"
	if tagCmd.Subcommands[0].Label == "Mutated" {
		t.Errorf("expected SlashCommand.Clone() to deep-copy Subcommands slice")
	}

	defaultAvail := def.Available(flows.SlashGateContext{
		ThinkState:      "golang",
		HasChatRole:     true,
		AllowGuidedEpic: true,
	})
	var availSlashes []string
	for _, c := range defaultAvail {
		availSlashes = append(availSlashes, c.Slash)
	}
	if !slices.Contains(availSlashes, "/guided") || !slices.Contains(availSlashes, "/architect") || !slices.Contains(availSlashes, "/tag") {
		t.Errorf("expected /tag, /guided, and /architect when enabled, got %v", availSlashes)
	}
	if slices.Contains(availSlashes, "/epic") {
		t.Errorf("expected /epic to be hidden in Available() when AllowAgenticEpic is false, got %v", availSlashes)
	}

	if cmd, rem, ok := def.MatchInput("/guided"); !ok || cmd.FlowOverride != "guided_epic" || rem != "" {
		t.Errorf("expected bare /guided to match guided_epic, got cmd=%+v rem=%q ok=%v", cmd, rem, ok)
	}
	if cmd, rem, ok := def.MatchInput("/plan Split turn helpers"); !ok || cmd.RoleOverride != "manager" || rem != "Split turn helpers" {
		t.Errorf("expected /plan alias to match /architect with remainder, got cmd=%+v rem=%q ok=%v", cmd, rem, ok)
	}
	if _, _, ok := def.MatchInput("/architect"); ok {
		t.Errorf("expected bare /architect without prompt argument not to match when RequireArg is true")
	}
	if _, _, ok := def.MatchInput("/etc/hosts is missing"); ok {
		t.Errorf("expected unix file path '/etc/hosts' not to match any slash command")
	}
}