package golang_test

import (
	"context"
	"encoding/json"
	"fmt"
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
		Name:      "golang",
		Challenge: thinkstate.ChallengeConfig{Enabled: true},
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

func TestGolangChallenger_ExtractPublicSurface_StripsBodiesPrivateSymbolsConstLeaksAndBodyOnlyImports(t *testing.T) {
	ctx := context.Background()
	ws := newMockPatcherWorkspace(t.TempDir())

	_ = ws.WriteFile(ctx, "src/go.mod", []byte("module example.com/vault\n\ngo 1.27\n"))
	_ = ws.WriteFile(ctx, "src/token/token.go", []byte(`package token

import (
	"context"
	"crypto/hmac"
	"net/http"
)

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
	Store      *internalCache
	secret     string
}

func NewMiddleware(ctx context.Context, next http.Handler) http.Handler {
	_ = hmac.New
	return next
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

	for _, want := range []string{
		"module example.com/vault",
		"package token_test",
		`"context"`,
		`"net/http"`,
		"MaxTTLSeconds = 3600",
		"type Validator interface",
		"Validate(raw string) (Claims, error)",
		"Subject string",
		"PublicName string",
		"func NewService(secret string) *Service",
		"func NewMiddleware(ctx context.Context, next http.Handler) http.Handler",
		"func (s *Service) VerifyToken(tok string) bool",
	} {
		if !strings.Contains(surface, want) {
			t.Errorf("expected public surface to contain %q, got:\n%s", want, surface)
		}
	}

	for _, forbidden := range []string{
		`"crypto/hmac"`,
		"never-leak-this-salt",
		"secretSigningSalt",
		"secretMultiplier",
		"LeakyUntyped",
		"privateSealHook",
		"rawHMAC",
		"internalCache",
		"Store",
		"secret implementation branch",
		"checkInternal",
		"TestExistingUnit",
	} {
		if strings.Contains(surface, forbidden) {
			t.Errorf("implementation detail %q leaked into black-box surface:\n%s", forbidden, surface)
		}
	}
}

func TestGolangChallenger_RaceVerifierRunsRaceFirstAndFallsBackOnlyOnMissingCGOCompiler(t *testing.T) {
	ctx := context.Background()
	cfg := thinkstate.Config{
		Name: "golang",
		Challenge: thinkstate.ChallengeConfig{
			Enabled:        true,
			Verify:         []string{"go test -race -count=1 ./..."},
			TimeoutSeconds: 5,
		},
	}
	cfg.ApplyDefaults()
	space := golang.New(cfg)

	// 1. Missing gcc / CGO retries cleanly without -race
	cgoMissingRunner := &recordingCommandRunner{
		onExec: func(_ string, args []string) (string, error) {
			if strings.Contains(strings.Join(args, " "), "-race") {
				return `cgo: C compiler "gcc" not found: exec: "gcc": executable file not found in %PATH%`, fmt.Errorf("exit status 2")
			}
			return "ok  \texample.com/safemath\t0.01s", nil
		},
	}
	if err := space.ChallengeVerifier().Verify(ctx, cgoMissingRunner); err != nil {
		t.Fatalf("expected ChallengeVerifier to retry cleanly without -race when gcc/CGO is unavailable, got: %v", err)
	}
	if len(cgoMissingRunner.calls) != 2 ||
		strings.Join(cgoMissingRunner.calls[0], " ") != "go test -race -count=1 ./..." ||
		strings.Join(cgoMissingRunner.calls[1], " ") != "go test -count=1 ./..." {
		t.Errorf("unexpected command sequence on missing CGO fallback: %+v", cgoMissingRunner.calls)
	}

	// 2. Real race/test failure MUST NOT retry without -race
	realRaceRunner := &recordingCommandRunner{
		onExec: func(_ string, _ []string) (string, error) {
			return "WARNING: DATA RACE\nFAIL example.com/safemath", fmt.Errorf("exit status 1")
		},
	}
	if err := space.ChallengeVerifier().Verify(ctx, realRaceRunner); err == nil {
		t.Fatalf("expected real race detector failure to fail verification")
	}
	if len(realRaceRunner.calls) != 1 {
		t.Errorf("expected real test/race failure NOT to retry without -race, got %d calls", len(realRaceRunner.calls))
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

	prodAttempt, _ := json.Marshal(map[string]any{
		"patches": []map[string]string{
			{"file": "src/token/token.go", "action": "full_replace", "code": "package token\n"},
		},
	})
	if err := chPatcher.Apply(ctx, ws, string(prodAttempt)); err == nil || !strings.Contains(err.Error(), "_adversarial_test.go") {
		t.Fatalf("expected ChallengePatcher to block production file write, got: %v", err)
	}

	garbledAttempt, _ := json.Marshal(map[string]any{
		"patches": []map[string]string{
			{"file": "src/token/token_adversarial_test.go", "action": "full_replace", "code": "not valid go without package clause"},
		},
	})
	if err := chPatcher.Apply(ctx, ws, string(garbledAttempt)); err == nil {
		t.Fatalf("expected ChallengePatcher to reject file missing valid Go package clause")
	}

	whiteBoxAttempt, _ := json.Marshal(map[string]any{
		"patches": []map[string]string{
			{"file": "src/token/token_adversarial_test.go", "action": "full_replace", "code": "package token\nimport \"testing\"\nfunc TestWhiteBox(t *testing.T) {}\n"},
		},
	})
	if err := chPatcher.Apply(ctx, ws, string(whiteBoxAttempt)); err == nil || !strings.Contains(err.Error(), "_test") {
		t.Fatalf("expected ChallengePatcher to block non-external package clause, got: %v", err)
	}

	validAdv, _ := json.Marshal(map[string]any{
		"patches": []map[string]string{{
			"file":   "src/token/token_adversarial_test.go",
			"action": "full_replace",
			"code":   "package token_test\n\nimport \"testing\"\n\nfunc TestHostileBoundary(t *testing.T) {}\n",
		}},
	})
	if err := chPatcher.Apply(ctx, ws, string(validAdv)); err != nil {
		t.Fatalf("expected valid external *_adversarial_test.go to succeed, got: %v", err)
	}
	if !space.IsChallengeFile("src/token/token_adversarial_test.go") {
		t.Errorf("expected IsChallengeFile to return true for *_adversarial_test.go")
	}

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
