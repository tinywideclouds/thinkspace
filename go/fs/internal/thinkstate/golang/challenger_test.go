package golang_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/concept"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
)

func TestResolveChallenger_ThinkStateNeutrality(t *testing.T) {
	conceptSpace := concept.New(thinkstate.Config{Name: "concept"})
	if got := thinkstate.ResolveChallenger(conceptSpace); got != nil {
		t.Errorf("expected concept ThinkState not to expose a Challenger, got %v", got)
	}

	disabledGo := golang.New(thinkstate.Config{Name: "golang"})
	if got := thinkstate.ResolveChallenger(disabledGo); got != nil {
		t.Errorf("expected golang ThinkState with Challenge.Enabled=false to return nil Challenger")
	}

	enabledCfg := thinkstate.Config{
		Name: "golang",
		Challenge: thinkstate.ChallengeConfig{
			Enabled: true,
		},
	}
	enabledCfg.ApplyDefaults()
	enabledGo := golang.New(enabledCfg)

	ch := thinkstate.ResolveChallenger(enabledGo)
	if ch == nil {
		t.Fatalf("expected golang ThinkState with Challenge.Enabled=true to resolve Challenger")
	}
	if enabledGo.Config().Challenge.DefaultTrigger != thinkstate.ChallengeTriggerOnDemand {
		t.Errorf("expected DefaultTrigger 'on_demand', got %q", enabledGo.Config().Challenge.DefaultTrigger)
	}
	if enabledGo.Config().Challenge.DefaultRetention != thinkstate.ChallengeRetentionKeepOnFix {
		t.Errorf("expected DefaultRetention 'keep_on_fix', got %q", enabledGo.Config().Challenge.DefaultRetention)
	}
}

func TestGolangChallenger_ExtractPublicSurface_StripsBodiesPrivateSymbolsConstLeaksAndUnexportedInterfaceMethods(t *testing.T) {
	ctx := context.Background()
	ws := newMockPatcherWorkspace(t.TempDir())

	_ = ws.WriteFile(ctx, "src/go.mod", []byte("module example.com/vault\n\ngo 1.27\n"))
	_ = ws.WriteFile(ctx, "src/token/token.go", []byte(`package token

const MaxTTLSeconds = 3600
const secretSigningSalt = "never-leak-this-salt"
const secretMultiplier = 7
const DerivedLimit int = secretMultiplier * 10
const LeakyUntyped = secretMultiplier + 1

type Validator interface {
	Validate(raw string) (Claims, error)
	privateSealHook(raw string) error
}

type Claims struct {
	Subject string
	Expires int64
	rawHMAC []byte
}

type internalCache struct {
	entries map[string]Claims
}

func NewService(secret string) *Service {
	if secret == "backdoor" {
		panic("secret implementation branch")
	}
	return &Service{secret: secret}
}

type Service struct {
	PublicName string
	secret     string
}

func (s *Service) VerifyToken(tok string) bool {
	return s.checkInternal(tok)
}

func (s *Service) checkInternal(tok string) bool {
	return tok != ""
}

func (c *internalCache) clear() {}
`))
	_ = ws.WriteFile(ctx, "src/token/token_test.go", []byte(`package token
import "testing"
func TestExistingUnit(t *testing.T) {}
`))

	cfg := thinkstate.Config{
		Name:      "golang",
		Challenge: thinkstate.ChallengeConfig{Enabled: true},
	}
	cfg.ApplyDefaults()
	space := golang.New(cfg)

	surface, err := space.ExtractPublicSurface(ctx, ws, []string{
		"src/go.mod",
		"src/token/token.go",
		"src/token/token_test.go",
	})
	if err != nil {
		t.Fatalf("ExtractPublicSurface failed: %v", err)
	}

	// Must include module path + exported types, exported fields, and body-less exported signatures
	for _, want := range []string{
		"module example.com/vault",
		"package token_test",
		"MaxTTLSeconds = 3600",
		"type Validator interface",
		"Validate(raw string) (Claims, error)",
		"Subject string",
		"PublicName string",
		"func NewService(secret string) *Service",
		"func (s *Service) VerifyToken(tok string) bool",
	} {
		if !strings.Contains(surface, want) {
			t.Errorf("expected public surface to contain %q, got:\n%s", want, surface)
		}
	}

	// Must NEVER leak function bodies, private constants, private const RHS expressions, unexported interface methods, or *_test.go
	for _, forbidden := range []string{
		"never-leak-this-salt",
		"secretSigningSalt",
		"secretMultiplier",
		"LeakyUntyped",
		"privateSealHook",
		"rawHMAC",
		"internalCache",
		"secret implementation branch",
		"checkInternal",
		"TestExistingUnit",
	} {
		if strings.Contains(surface, forbidden) {
			t.Errorf("implementation detail %q leaked into black-box surface:\n%s", forbidden, surface)
		}
	}
}

func TestGolangChallenger_PatcherGuardsAndLockedRepairPatcher(t *testing.T) {
	ctx := context.Background()
	ws := newMockPatcherWorkspace(t.TempDir())
	_ = ws.WriteFile(ctx, "src/go.mod", []byte("module example.com/vault\n\ngo 1.27\n"))
	_ = ws.WriteFile(ctx, "src/token/token.go", []byte("package token\n\nfunc Parse(s string) string { return s }\n"))

	cfg := thinkstate.Config{
		Name:      "golang",
		Options:   map[string]any{"format_imports": true},
		Challenge: thinkstate.ChallengeConfig{Enabled: true},
	}
	cfg.ApplyDefaults()
	space := golang.New(cfg)
	chPatcher := space.ChallengePatcher("gemini-4-hydrogen")

	// 1. Reject attempts to touch production .go or standard *_test.go files
	prodAttempt, _ := json.Marshal(map[string]any{
		"patches": []map[string]string{
			{"file": "src/token/token.go", "action": "full_replace", "code": "package token\n"},
		},
	})
	if err := chPatcher.Apply(ctx, ws, string(prodAttempt)); err == nil || !strings.Contains(err.Error(), "_adversarial_test.go") {
		t.Fatalf("expected ChallengePatcher to block production file write, got: %v", err)
	}

	// 2. Reject missing/garbled package clause (must NOT bypass validation on parse error!)
	garbledAttempt, _ := json.Marshal(map[string]any{
		"patches": []map[string]string{
			{"file": "src/token/token_adversarial_test.go", "action": "full_replace", "code": "not valid go without package clause"},
		},
	})
	if err := chPatcher.Apply(ctx, ws, string(garbledAttempt)); err == nil {
		t.Fatalf("expected ChallengePatcher to reject file missing valid Go package clause")
	}

	// 3. Reject white-box package name (must end in _test)
	whiteBoxAttempt, _ := json.Marshal(map[string]any{
		"patches": []map[string]string{
			{"file": "src/token/token_adversarial_test.go", "action": "full_replace", "code": "package token\nimport \"testing\"\nfunc TestWhiteBox(t *testing.T) {}\n"},
		},
	})
	if err := chPatcher.Apply(ctx, ws, string(whiteBoxAttempt)); err == nil || !strings.Contains(err.Error(), "_test") {
		t.Fatalf("expected ChallengePatcher to block non-external package clause, got: %v", err)
	}

	// 4. Accept valid external black-box *_adversarial_test.go
	validAdv, _ := json.Marshal(map[string]any{
		"patches": []map[string]string{
			{
				"file":   "src/token/token_adversarial_test.go",
				"action": "full_replace",
				"code":   "package token_test\n\nimport \"testing\"\n\nfunc TestHostileBoundary(t *testing.T) {}\n",
			},
		},
	})
	if err := chPatcher.Apply(ctx, ws, string(validAdv)); err != nil {
		t.Fatalf("expected valid external *_adversarial_test.go to succeed, got: %v", err)
	}
	if !space.IsChallengeFile("src/token/token_adversarial_test.go") {
		t.Errorf("expected IsChallengeFile to return true for *_adversarial_test.go")
	}

	// 5. LockedRepairPatcher blocks tampering with *_adversarial_test.go while allowing production + unit test fixes
	repairPatcher := space.LockedRepairPatcher("gemini-4-hydrogen", []string{"src/token/token_adversarial_test.go"})
	tamperAttempt, _ := json.Marshal(map[string]any{
		"patches": []map[string]string{
			{"file": "src/token/token_adversarial_test.go", "action": "full_replace", "code": "package token_test\n"},
		},
	})
	if err := repairPatcher.Apply(ctx, ws, string(tamperAttempt)); err == nil || !strings.Contains(err.Error(), "locked adversarial test") {
		t.Fatalf("expected LockedRepairPatcher to block tampering with adversarial test file, got: %v", err)
	}

	legitFix, _ := json.Marshal(map[string]any{
		"patches": []map[string]string{
			{"file": "src/token/token.go", "action": "full_replace", "code": "package token\n\nfunc Parse(s string) string { return s }\n"},
			{"file": "src/token/token_test.go", "action": "full_replace", "code": "package token\n\nimport \"testing\"\n\nfunc TestParseRegression(t *testing.T) {}\n"},
		},
	})
	if err := repairPatcher.Apply(ctx, ws, string(legitFix)); err != nil {
		t.Fatalf("expected LockedRepairPatcher to allow implementation and standard *_test.go updates, got: %v", err)
	}
}
