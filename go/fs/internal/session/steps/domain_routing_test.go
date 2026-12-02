package steps_test

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"

	"uuid"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/steps"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
	"iter"
)

type polyglotSessionStub struct {
	*stubSessionState
	mounts []workbench.RepoMount
}

func (s *polyglotSessionStub) RepoMounts() []workbench.RepoMount {
	return s.mounts
}

type domainTrackingSpace struct {
	cfg         thinkstate.Config
	mu          sync.Mutex
	verifyCalls int
}

func (s *domainTrackingSpace) Config() thinkstate.Config                               { return s.cfg }
func (s *domainTrackingSpace) Initialize(context.Context, workbench.WorkspaceFS) error { return nil }
func (s *domainTrackingSpace) Patcher() workbench.Patcher                              { return &srMockPatcher{} }
func (s *domainTrackingSpace) Verifier() thinkstate.Verifier                           { return s }
func (s *domainTrackingSpace) Verify(context.Context, workbench.CommandRunner) error {
	s.mu.Lock()
	s.verifyCalls++
	s.mu.Unlock()
	return nil
}
func (s *domainTrackingSpace) Mapbook() thinkstate.Mapbook { return s }
func (s *domainTrackingSpace) GenerateLayers(context.Context, workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	return map[thinkstate.MapbookLayer]string{
		thinkstate.LayerStructural: "tree-for-" + s.cfg.Name,
	}, nil
}
func (s *domainTrackingSpace) EnrichBundle(context.Context, *cognition.ThinkBundle, thinkgraph.AttentionFocus, workbench.WorkspaceFS) error {
	return nil
}

type personaCapturingClient struct {
	mu       sync.Mutex
	personas []string
}

func (c *personaCapturingClient) GenerateContentStream(
	_ context.Context,
	_ thinkstate.ModelSpec,
	b cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	c.mu.Lock()
	c.personas = append(c.personas, b.Rules.Persona)
	c.mu.Unlock()
	return func(yield func(llm.StreamChunk, error) bool) {
		yield(llm.StreamChunk{Text: `{"patches":[]}`}, nil)
	}
}

func TestResolveTaskDomain_EnforcesSingleDomainPurity(t *testing.T) {
	reg := config.NewRegistry()
	goCfg := thinkstate.Config{Name: "golang"}
	goCfg.ApplyDefaults()
	ngCfg := thinkstate.Config{Name: "angular"}
	ngCfg.ApplyDefaults()

	reg.RegisterConfig("golang", goCfg)
	reg.RegisterThinkState("golang", &domainTrackingSpace{cfg: goCfg})
	reg.RegisterConfig("angular", ngCfg)
	reg.RegisterThinkState("angular", &domainTrackingSpace{cfg: ngCfg})

	mounts := []workbench.RepoMount{
		{Name: "go-server", ThinkState: "golang"},
		{Name: "angular-view", ThinkState: "angular"},
	}

	// 1. Auto-infers "angular" from angular-view/ path prefix even when active ThinkState is "golang"
	name, _, _, err := steps.ResolveTaskDomain(reg, "golang", mounts, flows.SubAgentTask{
		AgentID:     "wp-ui",
		TargetFiles: []string{"angular-view/src/app/chat.component.ts"},
	})
	if err != nil || name != "angular" {
		t.Fatalf("expected inferred domain 'angular', got %q (err=%v)", name, err)
	}

	// 2. Rejects a single task that mixes files across go-server/ and angular-view/
	_, _, _, mixErr := steps.ResolveTaskDomain(reg, "golang", mounts, flows.SubAgentTask{
		AgentID: "wp-mixed",
		TargetFiles: []string{
			"go-server/src/api/handler.go",
			"angular-view/src/app/chat.component.ts",
		},
	})
	if mixErr == nil || !strings.Contains(mixErr.Error(), "domain boundary violation") {
		t.Fatalf("expected mixed-domain task to fail validation, got: %v", mixErr)
	}

	// 3. Rejects explicit think_state that contradicts mounted repo path
	_, _, _, conflictErr := steps.ResolveTaskDomain(reg, "golang", mounts, flows.SubAgentTask{
		AgentID:     "wp-conflict",
		ThinkState:  "golang",
		TargetFiles: []string{"angular-view/src/app/chat.component.ts"},
	})
	if conflictErr == nil || !strings.Contains(conflictErr.Error(), "conflicts with file") {
		t.Fatalf("expected conflicting explicit think_state to fail, got: %v", conflictErr)
	}
}

func TestSandboxStep_DispatchesDomainPureWorkersInPolyglotWave(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &sbMockEngine{}
	}, graphDB)
	svc := svcManager.GetService("polyglot-space")

	parentAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-poly",
		ProjectID: "polyglot-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, parentAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	goCfg := thinkstate.Config{
		Name:  "golang",
		Roles: thinkstate.RolesConfig{Worker: thinkstate.WorkerConfig{SystemPrompt: "PURE_GO_WORKER_RULES"}},
	}
	goCfg.ApplyDefaults()
	ngCfg := thinkstate.Config{
		Name:  "angular",
		Roles: thinkstate.RolesConfig{Worker: thinkstate.WorkerConfig{SystemPrompt: "PURE_ANGULAR_WORKER_RULES"}},
	}
	ngCfg.ApplyDefaults()

	goSpace := &domainTrackingSpace{cfg: goCfg}
	ngSpace := &domainTrackingSpace{cfg: ngCfg}

	reg := config.NewRegistry()
	reg.RegisterConfig("golang", goCfg)
	reg.RegisterThinkState("golang", goSpace)
	reg.RegisterConfig("angular", ngCfg)
	reg.RegisterThinkState("angular", ngSpace)

	client := &personaCapturingClient{}
	turnExec := turn.NewTurnExecutor(logger, client, svc)
	assembler := bundle.NewBundleAssemblerWithWorkspaceFS(logger, graphDB, thinkgraph.NewContextProjecter(), reg, workspaceRoot, svc.WorkspaceFS)
	broadcaster := topology.NewBroadcasterFromService(logger, svc)
	subRunner := turn.NewSubAgentRunner(logger, svc, turnExec, assembler, broadcaster)
	tracker := candidate.NewCandidateTracker(svc, parentAddr)

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-poly",
		ProjectID: "polyglot-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.EpicSubGraphName(flowID),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixEpic, UUID: flowID},
		},
	}
	diamond := topology.NewDiamondObserver(logger, broadcaster, parentAddr, flowAddr, flowID)

	sess := &polyglotSessionStub{
		stubSessionState: &stubSessionState{thinkState: "golang", branch: "main"},
		mounts: []workbench.RepoMount{
			{Name: "go-server", ThinkState: "golang"},
			{Name: "angular-view", ThinkState: "angular"},
		},
	}

	step := steps.NewSandboxStep(logger, sess, reg, svc, assembler, subRunner, tracker, diamond, nil, nil)
	out, err := step.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		FlowAddress:   flowAddr,
		TurnID:        uuid.NewV7(),
		State:         flows.FlowState{EpicPlan: &flows.EpicGraphPlan{Goal: "Polyglot wave"}},
	}, flows.FlowDirective{
		StepID: "wave_1",
		Action: flows.ActionSpawnAgents,
		Tasks: []flows.SubAgentTask{
			{AgentID: "wp-backend", Instruction: "Add handler", TargetFiles: []string{"go-server/src/api.go"}},
			{AgentID: "wp-frontend", Instruction: "Add component", TargetFiles: []string{"angular-view/src/app.ts"}},
		},
	})
	if err != nil {
		t.Fatalf("SandboxStep(polyglot wave) failed: %v", err)
	}
	if len(out.Candidates) != 2 {
		t.Fatalf("expected 2 candidates, got %d", len(out.Candidates))
	}
	if goSpace.verifyCalls != 1 || ngSpace.verifyCalls != 1 {
		t.Errorf("expected 1 verify call on each ThinkState, got go=%d angular=%d", goSpace.verifyCalls, ngSpace.verifyCalls)
	}

	joinedPersonas := strings.Join(client.personas, "\n---\n")
	if !strings.Contains(joinedPersonas, "PURE_GO_WORKER_RULES") || !strings.Contains(joinedPersonas, "PURE_ANGULAR_WORKER_RULES") {
		t.Errorf("expected each worker to receive its own domain-pure persona, got:\n%s", joinedPersonas)
	}
}
