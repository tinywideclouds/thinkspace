package golang_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/generic"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
)

type recordingCommandRunner struct {
	calls  [][]string
	onExec func(cmd string, args []string) (string, error)
}

func (r *recordingCommandRunner) ExecuteCommand(_ context.Context, cmd string, args ...string) (string, error) {
	entry := append([]string{cmd}, args...)
	r.calls = append(r.calls, entry)
	if r.onExec != nil {
		return r.onExec(cmd, args)
	}
	return "ok", nil
}

func TestGolangChallenger_PublicSurfaceRetainsSignatureImportsAndStripsUnexportedFieldTypes(t *testing.T) {
	ctx := context.Background()
	ws := newMockPatcherWorkspace(t.TempDir())

	_ = ws.WriteFile(ctx, "src/auth/service.go", []byte(`package auth

import (
	"context"
	"crypto/hmac"
	"net/http"
)

type secretStore struct{}

type Handler struct {
	Name  string
	Store *secretStore
}

func NewMiddleware(ctx context.Context, next http.Handler) http.Handler {
	_ = hmac.New
	return next
}
`))

	cfg := thinkstate.Config{
		Name:      "golang",
		Challenge: thinkstate.ChallengeConfig{Enabled: true},
	}
	cfg.ApplyDefaults()
	space := golang.New(cfg)

	surface, err := space.ExtractPublicSurface(ctx, ws, []string{"src/auth/service.go"})
	if err != nil {
		t.Fatalf("ExtractPublicSurface failed: %v", err)
	}

	// Must keep signature-referenced imports ("context", "net/http")
	for _, want := range []string{`"context"`, `"net/http"`, "Name string", "func NewMiddleware(ctx context.Context, next http.Handler) http.Handler"} {
		if !strings.Contains(surface, want) {
			t.Errorf("expected public surface to contain %q, got:\n%s", want, surface)
		}
	}

	// Must strip body-only import ("crypto/hmac") and exported field referencing unexported type (`Store *secretStore`)
	for _, forbidden := range []string{`"crypto/hmac"`, "secretStore", "Store"} {
		if strings.Contains(surface, forbidden) {
			t.Errorf("expected %q to be stripped from public surface, got:\n%s", forbidden, surface)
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

	// 1. Missing gcc / CGO retries without -race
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

	// 2. Real race/test failure MUST NOT retry without -race!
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

func TestCIVerifier_PreservesQuotedCommandArguments(t *testing.T) {
	runner := &recordingCommandRunner{}
	ver := generic.NewCIVerifier(thinkstate.ToolchainConfig{
		Verify: []string{`go test -ldflags "-X main.env=ci" -run "TestAlpha|TestBeta" ./...`},
	}, 5*time.Second)

	if err := ver.Verify(context.Background(), runner); err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("expected 1 command execution, got %d", len(runner.calls))
	}
	got := runner.calls[0]
	if len(got) != 7 || got[3] != "-X main.env=ci" || got[5] != "TestAlpha|TestBeta" {
		t.Errorf("expected quoted args preserved intact, got %#v", got)
	}
}
