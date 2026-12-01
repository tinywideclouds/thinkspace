package flows_test

import (
	"slices"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
)

func TestSlashRegistry_DefaultSelfRegistrationsMatchingAndGating(t *testing.T) {
	def := flows.DefaultSlashRegistry()

	all := def.All()
	var slashes []string
	for _, c := range all {
		slashes = append(slashes, c.Slash)
	}
	for _, expected := range []string{"/guided", "/epic", "/architect", "/chat"} {
		if !slices.Contains(slashes, expected) {
			t.Errorf("expected built-in flow/role command %q to self-register on DefaultSlashRegistry, got %v", expected, slashes)
		}
	}

	// Gate filtering respects HasChatRole, AllowGuidedEpic, and AllowAgenticEpic
	defaultAvail := def.Available(flows.SlashGateContext{
		ThinkState:      "golang",
		HasChatRole:     true,
		AllowGuidedEpic: true,
	})
	var availSlashes []string
	for _, c := range defaultAvail {
		availSlashes = append(availSlashes, c.Slash)
	}
	if !slices.Contains(availSlashes, "/guided") || !slices.Contains(availSlashes, "/architect") {
		t.Errorf("expected /guided and /architect when enabled, got %v", availSlashes)
	}
	if slices.Contains(availSlashes, "/epic") {
		t.Errorf("expected /epic to be hidden in Available() when AllowAgenticEpic is false, got %v", availSlashes)
	}

	// MatchInput handles bare optional-arg commands, aliases, required-arg commands, and ignores file paths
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
