package integration_test

import (
	"context"
	"iter"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"uuid"

	"github.com/dgraph-io/badger/v4"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/gitfs"
	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// routedLLMClient dispatches deterministic responses keyed on a custom inspector closure
// so concurrent parallel workers, scouts, planners, wave_reviewers, challengers, and aside turns
// receive exact realistic payloads without fragile call-index ordering assumptions.
type routedLLMClient struct {
	mu      sync.Mutex
	calls   []thinkstate.ModelSpec
	handler func(ctx context.Context, spec thinkstate.ModelSpec, b cognition.ThinkBundle, reg *tools.Registry) (llm.StreamChunk, error)
}

func (c *routedLLMClient) GenerateContentStream(
	ctx context.Context,
	model thinkstate.ModelSpec,
	b cognition.ThinkBundle,
	reg *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	c.mu.Lock()
	c.calls = append(c.calls, model)
	c.mu.Unlock()
	return func(yield func(llm.StreamChunk, error) bool) {
		chunk, err := c.handler(ctx, model, b, reg)
		if err != nil {
			yield(llm.StreamChunk{}, err)
			return
		}
		yield(chunk, nil)
	}
}

type scriptedGateUI struct {
	mu             sync.Mutex
	strategies     []flows.FlowStrategy
	autoAccepts    []bool
	phaseDecisions []flows.PhaseGateDecision
	planTuner      func(plan *flows.EpicGraphPlan) (bool, *flows.EpicGraphPlan, string)
	rosterSelector func(prompt string, opts []gate.CandidateReviewOption) gate.CandidateReviewSelection
	streamedNodes  []thinkgraph.Node
	streamedChunks []string
}

func (u *scriptedGateUI) StreamTextChunk(_ *thinkgraph.ChatAddress, _ uuid.UUID, text string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.streamedChunks = append(u.streamedChunks, text)
}

func (u *scriptedGateUI) StreamGraphEvent(_ *thinkgraph.ChatAddress, node thinkgraph.Node) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.streamedNodes = append(u.streamedNodes, node)
}

func (u *scriptedGateUI) ConfirmTransition(_ string, _ string) bool { return true }

func (u *scriptedGateUI) ReviewContext(_ gate.TurnContext) gate.ContextApprovalDecision {
	return gate.ContextApprovalDecision{Approved: true}
}

func (u *scriptedGateUI) ChooseNextStep() (flows.FlowStrategy, bool) {
	s, auto, _ := u.ChooseNextStepWithOptions(false)
	return s, auto
}

func (u *scriptedGateUI) ChooseNextStepWithOptions(_ bool) (flows.FlowStrategy, bool, string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.strategies) == 0 {
		return flows.StrategyManual, false, ""
	}
	s := u.strategies[0]
	u.strategies = u.strategies[1:]
	auto := false
	if len(u.autoAccepts) > 0 {
		auto = u.autoAccepts[0]
		u.autoAccepts = u.autoAccepts[1:]
	}
	return s, auto, "ephemeral"
}

func (u *scriptedGateUI) ReviewCandidateRoster(prompt string, options []gate.CandidateReviewOption) gate.CandidateReviewSelection {
	u.mu.Lock()
	selFn := u.rosterSelector
	u.mu.Unlock()
	if selFn != nil {
		return selFn(prompt, options)
	}
	if len(options) == 0 {
		return gate.CandidateReviewSelection{Accepted: false}
	}
	return gate.CandidateReviewSelection{
		SelectedBranch: options[0].BranchRef,
		Accepted:       true,
		Reason:         "Integration test approved",
	}
}

func (u *scriptedGateUI) ReviewEpicPlan(plan *flows.EpicGraphPlan) (bool, *flows.EpicGraphPlan, string) {
	u.mu.Lock()
	tuner := u.planTuner
	u.mu.Unlock()
	if tuner != nil {
		return tuner(plan)
	}
	return true, plan, "Blueprint approved"
}

func (u *scriptedGateUI) AwaitPhaseGate(_ flows.PhaseGateRequest, _ int) flows.PhaseGateDecision {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.phaseDecisions) == 0 {
		return flows.PhaseGateDecision{Action: flows.PhaseGateContinue}
	}
	d := u.phaseDecisions[0]
	u.phaseDecisions = u.phaseDecisions[1:]
	return d
}

func newRealGitIntegrationHarness(t *testing.T, client llm.ModelClient) (
	*config.Registry,
	*thinkspace.ServiceManager,
	*session.Manager,
	*db.BadgerGraph,
	string,
) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := shortTempDir(t)

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })

	registry, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	// Wire real CompositeVersioner + GoGitEngine + GoGitInspector!
	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(wbRoot string) workbench.Versioner {
		return gitwb.NewCompositeVersioner(wbRoot, func(repoRoot string) workbench.Versioner {
			return gitwb.NewGoGitEngine(repoRoot, true)
		})
	}, graphDB)
	svcManager.SetInspectorFactory(func(wbRoot string) workbench.Inspector {
		return gitwb.NewGoGitInspector(wbRoot)
	})
	svcManager.SetRepoCloner(gitfs.CloneRepository)
	svcManager.SetConfigScaffolder(func(cfgDir string) {
		config.ScaffoldDefaults(logger, cfgDir)
	})

	fanoutFlow, err := registry.ResolveFlow("fanout")
	if err != nil {
		t.Fatalf("ResolveFlow(fanout) failed: %v", err)
	}
	var digestCfg session.DigestConfig
	_ = registry.DecodeCoreConfig("digest", &digestCfg)
	digestMgr := session.NewDigestManager(logger, client, digestCfg)

	turnMgr := session.NewManager(logger, registry, svcManager, client, fanoutFlow, digestMgr)
	return registry, svcManager, turnMgr, graphDB, workspaceRoot
}

// Scenario 1: Chat -> Escalate -> Scout (inspect_workspace) -> Competitive 2-Agent FanOut on Real GoGitEngine
// -> Zero-Token `adopt_files` Synthesis -> Real `go test` Verification -> Bitemporal ContextRecipe Drift Audit.
func TestIntegration_ChatEscalateScoutCompetitiveFanOutZeroTokenSynthesisAndRecipeAudit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	var managerPass int
	client := &routedLLMClient{
		handler: func(_ context.Context, _ thinkstate.ModelSpec, b cognition.ThinkBundle, reg *tools.Registry) (llm.StreamChunk, error) {
			if strings.Contains(b.Rules.Persona, "[FORMATTING]: You MUST reply with ONLY a JSON object") {
				return llm.StreamChunk{
					Text: `{"thought":"Compress","digests":[{"topic_name":"Counter","tags":["counter"],"summary":"Counter built."}]}`,
				}, nil
			}

			cat := b.Trajectory.Catalyst.Content

			// 1. Chat advisor escalates to Architect
			if _, hasEsc := reg.GetEscalateToArchitect(); hasEsc {
				return llm.StreamChunk{
					ToolCalls: []llm.ToolCall{{
						ID:   "esc-1",
						Name: "escalate_to_architect",
						Args: map[string]any{
							"objective":        "Implement thread-safe Counter in src/counter",
							"assigned_tags":    []any{"counter", "concurrency"},
							"context_brief":    "User requested atomic or mutex Counter with Add and Value.",
							"recommended_flow": "fanout",
						},
					}},
				}, nil
			}

			// 2. Scout turn (inspect_workspace)
			if strings.Contains(b.Rules.Persona, "Scout") {
				return llm.StreamChunk{Text: "src/go.mod defines module example.com/app; no counter package exists yet."}, nil
			}

			// 3. Architect (manager): Pass 0 calls inspect_workspace, Pass 1 calls propose_change (2 competing agents)
			if _, hasProp := reg.GetProposeChange(); hasProp {
				if managerPass == 0 {
					managerPass++
					return llm.StreamChunk{
						ToolCalls: []llm.ToolCall{{
							ID:               "scout-call-1",
							Name:             "inspect_workspace",
							Args:             map[string]any{"paths": []any{"src/go.mod"}, "question": "What module path is configured?"},
							ThoughtSignature: []byte("sig-architect-scout"),
						}},
					}, nil
				}
				return llm.StreamChunk{
					ToolCalls: []llm.ToolCall{{
						ID:   "prop-1",
						Name: "propose_change",
						Args: map[string]any{
							"intention":      "Explore atomic vs mutex Counter implementations",
							"assigned_tags":  []any{"counter", "concurrency"},
							"context_digest": "Module is example.com/app. Package counter at src/counter/counter.go.",
							"agent_count":    2,
							"agent_instructions": []any{
								map[string]any{
									"approach":    "atomic",
									"instruction": "Implement Counter using sync/atomic in src/counter/counter.go + counter_test.go",
								},
								map[string]any{
									"approach":    "mutex",
									"instruction": "Implement Counter using sync.Mutex in src/counter/counter.go + counter_test.go",
								},
							},
						},
					}},
				}, nil
			}

			// 4. Refine evaluation or synthesis summary on parent timeline
			if strings.Contains(cat, "Evaluate the candidate proposals") {
				return llm.StreamChunk{Text: "Adopt agent-1's lock-free sync/atomic implementation verbatim via adopt_files."}, nil
			}
			if strings.Contains(cat, "completed its unified proposal") {
				return llm.StreamChunk{Text: "Adopted lock-free atomic.Int64 Counter with passing unit tests."}, nil
			}

			// 5. Synthesis worker: zero-token adopt_files of agent-1!
			if strings.Contains(cat, "Zero-Token File Adoption Rules") {
				var cand1ID string
				for _, mem := range b.Trajectory.LongTermMemory {
					for line := range strings.SplitSeq(mem, "\n") {
						if idx := strings.Index(line, "candidate/"); idx != -1 {
							rest := line[idx+len("candidate/"):]
							cand1ID, _, _ = strings.Cut(rest, "`")
							cand1ID = strings.TrimSpace(strings.Trim(cand1ID, "):` "))
							if strings.HasSuffix(cand1ID, "agent-1") {
								break
							}
						}
					}
				}
				return llm.StreamChunk{
					Text: `{"thought":"Adopting verified atomic implementation verbatim","adopt_files":[{"candidate_id":"` + cand1ID + `","paths":["*"]}],"patches":[]}`,
				}, nil
			}

			// 6. Parallel workers (atomic vs mutex) — compiled and tested by real `go test ./...`!
			if strings.Contains(cat, "sync/atomic") {
				return llm.StreamChunk{
					Text: `{"thought":"Lock-free atomic Counter","patches":[` +
						`{"file":"src/counter/counter.go","action":"full_replace","code":"package counter\n\nimport \"sync/atomic\"\n\ntype Counter struct{ v atomic.Int64 }\n\nfunc (c *Counter) Add(delta int64) int64 { return c.v.Add(delta) }\nfunc (c *Counter) Value() int64 { return c.v.Load() }\n"},` +
						`{"file":"src/counter/counter_test.go","action":"full_replace","code":"package counter_test\n\nimport (\n\t\"testing\"\n\t\"example.com/app/counter\"\n)\n\nfunc TestCounter(t *testing.T) {\n\tvar c counter.Counter\n\tif c.Add(5) != 5 || c.Value() != 5 {\n\t\tt.Fatal(\"unexpected value\")\n\t}\n}\n"}` +
						`]}`,
				}, nil
			}
			return llm.StreamChunk{
				Text: `{"thought":"Mutex Counter","patches":[` +
					`{"file":"src/counter/counter.go","action":"full_replace","code":"package counter\n\nimport \"sync\"\n\ntype Counter struct{\n\tmu sync.Mutex\n\tv int64\n}\n\nfunc (c *Counter) Add(delta int64) int64 {\n\tc.mu.Lock()\n\tdefer c.mu.Unlock()\n\tc.v += delta\n\treturn c.v\n}\nfunc (c *Counter) Value() int64 {\n\tc.mu.Lock()\n\tdefer c.mu.Unlock()\n\treturn c.v\n}\n"},` +
					`{"file":"src/counter/counter_test.go","action":"full_replace","code":"package counter_test\n\nimport (\n\t\"testing\"\n\t\"example.com/app/counter\"\n)\n\nfunc TestCounterMutex(t *testing.T) {\n\tvar c counter.Counter\n\tif c.Add(3) != 3 || c.Value() != 3 {\n\t\tt.Fatal(\"unexpected value\")\n\t}\n}\n"}` +
					`]}`,
			}, nil
		},
	}

	reg, svcMgr, turnMgr, graphDB, _ := newRealGitIntegrationHarness(t, client)
	spaceID := "golang-e2e"
	_ = svcMgr.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) {
		s.ThinkState = "golang"
		s.SetThinkStateLocalVerify("golang", thinkstate.VerifyLevelFull)
	})

	meta, err := svcMgr.CreateChat(ctx, spaceID, "Counter Feature")
	if err != nil {
		t.Fatalf("CreateChat failed: %v", err)
	}
	svc := svcMgr.GetService(spaceID)

	// Seed valid Go module on main branch in real Git
	wbDir := svc.WorkbenchDirectory(spaceID)
	_ = os.MkdirAll(filepath.Join(wbDir, "src"), 0755)
	_ = os.WriteFile(filepath.Join(wbDir, "src", "go.mod"), []byte("module example.com/app\n\ngo 1.24\n"), 0644)
	chatSess, err := turnMgr.GetSession(ctx, spaceID, meta.ID)
	if err != nil {
		t.Fatalf("GetSession failed: %v", err)
	}
	if _, err := svc.Checkpoint(ctx, chatSess.GetActiveAddress(), "seed go.mod"); err != nil {
		t.Fatalf("Checkpoint(go.mod) failed: %v", err)
	}

	ui := &scriptedGateUI{
		strategies:  []flows.FlowStrategy{flows.StrategyRefine},
		autoAccepts: []bool{false},
	}
	asyncEmitter := telemetry.NewAsyncEmitter(telemetry.NewSlogEmitter(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))), 128)
	defer func() { _ = asyncEmitter.Close() }()

	if err := turnMgr.RunTurn(ctx, spaceID, meta.ID, "Build a thread-safe Counter package", ui, ui, asyncEmitter); err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}

	// 1. Verify merged atomic implementation on disk & clean active candidate branches in real Git!
	mergedBytes, err := os.ReadFile(filepath.Join(wbDir, "src", "counter", "counter.go"))
	if err != nil || !strings.Contains(string(mergedBytes), "sync/atomic") {
		t.Fatalf("expected adopted sync/atomic counter.go merged onto main, err=%v content=%q", err, string(mergedBytes))
	}
	status, err := svc.Explorer(spaceID).Status(ctx, "main")
	if err != nil || len(status.ActiveCandidates) != 0 || len(status.Proposals) < 3 {
		t.Errorf("expected 0 active candidates and >=3 archived proposal tags (2 workers + synthesis), got status=%+v (err=%v)", status, err)
	}

	// 2. Verify ContextRecipe recorded the Architect's Iteration 1 in-turn `inspect_workspace` tool call & detects drift!
	mainAddr := chatSess.GetActiveAddress()
	mainTL, err := graphDB.GetSubGraphTimeline(ctx, mainAddr, mainAddr.GraphID)
	if err != nil || len(mainTL) == 0 {
		t.Fatalf("GetSubGraphTimeline failed: %v", err)
	}
	var recipeID string
	var promptID uuid.UUID
	for _, n := range mainTL {
		if n.Type == thinkgraph.EventPrompt && promptID == uuid.Nil() {
			promptID = n.ID
		}
		if id := n.Metadata["context_recipe_id"]; id != "" && recipeID == "" {
			recipeID = id
		}
	}
	if recipeID == "" {
		t.Fatalf("expected non-empty context_recipe_id on persisted model/tool node")
	}

	compiler := bundle.NewRecipeCompiler(nil, reg, svc, nil)
	_, sentBundle, err := compiler.CompileAsSent(ctx, mainAddr, recipeID)
	if err != nil {
		t.Fatalf("CompileAsSent(%s) failed: %v", recipeID, err)
	}
	if len(sentBundle.Trajectory.InTurnEvents) != 2 || sentBundle.Trajectory.InTurnEvents[0].ToolCall.Name != "inspect_workspace" {
		t.Errorf("expected Iteration 1 ContextRecipe to reconstruct in-turn inspect_workspace call+response bit-for-bit, got %+v", sentBundle.Trajectory.InTurnEvents)
	}

	// Mutate original prompt and verify RecipeCompiler.Compare flags CatalystChanged
	_ = svc.SaveMutation(ctx, mainAddr, thinkgraph.ContentMutation{
		BaseMutation: thinkgraph.BaseMutation{TargetID: promptID, Type: thinkgraph.MutationContent, Timestamp: time.Now().UTC()},
		Content:      "Build a sharded striped Counter package",
	})
	cmp, err := compiler.Compare(ctx, mainAddr, recipeID)
	if err != nil || !cmp.Delta.CatalystChanged {
		t.Errorf("expected RecipeCompiler.Compare to detect CatalystChanged after prompt edit, got delta=%+v err=%v", cmp.Delta, err)
	}
}

// Scenario 2: Polyglot Multi-Repo `CompositeVersioner` + GuidedEpicFlow v2 (`wave_reviewer` + Phase Gate Steer + Staged Squash Merge).
func TestIntegration_PolyglotMultiRepoGuidedEpicWaveReviewSteerAndSquashMerge(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Seed two external origin Git repositories: `docs-portal` (concept) and `notes-archive` (concept)
	seedOrigin := func(files map[string]string) string {
		dir := shortTempDir(t)
		eng := gitwb.NewGoGitEngine(dir, true)
		if err := eng.InitWorkbench(ctx, "main"); err != nil {
			t.Fatalf("InitWorkbench(origin) failed: %v", err)
		}
		for rel, body := range files {
			full := filepath.Join(dir, filepath.FromSlash(rel))
			_ = os.MkdirAll(filepath.Dir(full), 0755)
			_ = os.WriteFile(full, []byte(body), 0644)
		}
		if _, err := eng.Snapshot(ctx, "main", "seed origin"); err != nil {
			t.Fatalf("Snapshot(origin) failed: %v", err)
		}
		return dir
	}

	portalOrigin := seedOrigin(map[string]string{
		"docs/index.md": "---\ntitle: \"Portal\"\noverview: \"Root portal.\"\ntags: [\"portal\"]\n---\n# Portal\n",
	})
	archiveOrigin := seedOrigin(map[string]string{
		"docs/readme.md": "---\ntitle: \"Archive\"\noverview: \"Source archive.\"\ntags: [\"archive\"]\n---\n# Archive\n",
	})

	waveReviewPass := 0
	client := &routedLLMClient{
		handler: func(_ context.Context, _ thinkstate.ModelSpec, b cognition.ThinkBundle, reg *tools.Registry) (llm.StreamChunk, error) {
			if strings.Contains(b.Rules.Persona, "[FORMATTING]: You MUST reply with ONLY a JSON object") {
				return llm.StreamChunk{
					Text: `{"thought":"Compress","digests":[{"topic_name":"Sumerian Edition","tags":["sumerian"],"summary":"Completed cross-repo Sumerian corpus."}]}`,
				}, nil
			}

			cat := b.Trajectory.Catalyst.Content

			// 1. Planner compiles initial 2-repo DAG (and handles steered replan after Phase 1!)
			if strings.Contains(b.Rules.Persona, "Planner") {
				if strings.Contains(cat, "[GUIDED EPIC STEERING RE-PLAN]") {
					return llm.StreamChunk{
						Text: `{
							"goal": "Cross-repo Sumerian corpus edition",
							"invariants": "Valid YAML frontmatter on every Markdown file.",
							"packages": [
								{
									"id": "wp-archive",
									"title": "Archive Witness",
									"think_state": "concept",
									"instruction": "Create notes-archive/docs/shuruppak.md",
									"target_files": ["notes-archive/docs/readme.md"]
								},
								{
									"id": "wp-glossary",
									"title": "Steered Glossary",
									"think_state": "concept",
									"depends_on": ["wp-archive"],
									"instruction": "Create notes-archive/docs/glossary.md",
									"target_files": ["notes-archive/docs/readme.md"]
								},
								{
									"id": "wp-portal",
									"title": "Portal Commentary",
									"think_state": "concept",
									"depends_on": ["wp-glossary"],
									"instruction": "Create docs-portal/docs/commentary.md",
									"target_files": ["docs-portal/docs/index.md"]
								}
							]
						}`,
					}, nil
				}
				return llm.StreamChunk{
					Text: `{
						"goal": "Cross-repo Sumerian corpus edition",
						"invariants": "Valid YAML frontmatter on every Markdown file.",
						"packages": [
							{
								"id": "wp-archive",
								"title": "Archive Witness",
								"think_state": "concept",
								"instruction": "Create notes-archive/docs/shuruppak.md",
								"target_files": ["notes-archive/docs/readme.md"]
							},
							{
								"id": "wp-portal",
								"title": "Portal Commentary",
								"think_state": "concept",
								"depends_on": ["wp-archive"],
								"instruction": "Create docs-portal/docs/commentary.md",
								"target_files": ["docs-portal/docs/index.md"]
							}
						]
					}`,
				}, nil
			}

			// 2. Wave Reviewer adjudicates each completed phase
			if _, hasAdj := reg.GetAdjudicateWave(); hasAdj {
				waveReviewPass++
				return llm.StreamChunk{
					ToolCalls: []llm.ToolCall{{
						ID:   "adj-wave",
						Name: "adjudicate_wave",
						Args: map[string]any{
							"rationale":         "Verified YAML frontmatter and cross-repo links.",
							"milestone_summary": "Phase verified cleanly.",
						},
					}},
				}, nil
			}

			// 3. Workers write valid frontmatter Markdown into the respective mounted repo!
			switch {
			case strings.Contains(cat, "shuruppak.md"):
				return llm.StreamChunk{
					Text: "Writing witness.\n### notes-archive/docs/shuruppak.md\n<<<< NEW FILE\n---\ntitle: \"Instructions of Shuruppak\"\noverview: \"Abu Salabikh witness edition.\"\ntags: [\"sumerian\"]\n---\n# Shuruppak\n>>>> END FILE",
				}, nil
			case strings.Contains(cat, "glossary.md"):
				return llm.StreamChunk{
					Text: "Writing glossary.\n### notes-archive/docs/glossary.md\n<<<< NEW FILE\n---\ntitle: \"Glossary\"\noverview: \"Sumerian terms.\"\ntags: [\"sumerian\", \"glossary\"]\n---\n# Glossary\n>>>> END FILE",
				}, nil
			default:
				return llm.StreamChunk{
					Text: "Writing commentary.\n### docs-portal/docs/commentary.md\n<<<< NEW FILE\n---\ntitle: \"Commentary\"\noverview: \"Portal commentary.\"\ntags: [\"portal\", \"sumerian\"]\n---\n# Commentary\n>>>> END FILE",
				}, nil
			}
		},
	}

	_, svcMgr, turnMgr, _, _ := newRealGitIntegrationHarness(t, client)
	spaceID := "polyglot-corpus"
	_ = svcMgr.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "concept" })

	svc := svcMgr.GetService(spaceID)
	wbRoot := svc.WorkbenchDirectory(spaceID)
	for _, mount := range []workbench.RepoMount{
		{Name: "docs-portal", RepoURL: portalOrigin, DefaultBranch: "main", ThinkState: "concept"},
		{Name: "notes-archive", RepoURL: archiveOrigin, DefaultBranch: "main", ThinkState: "concept"},
	} {
		dest := filepath.Join(wbRoot, mount.Name)
		if err := gitfs.CloneRepository(ctx, mount.RepoURL, mount.DefaultBranch, dest); err != nil {
			t.Fatalf("CloneRepository(%s) failed: %v", mount.Name, err)
		}
		if err := svc.RegisterRepoMount(ctx, mount); err != nil {
			t.Fatalf("RegisterRepoMount(%s) failed: %v", mount.Name, err)
		}
	}

	meta, err := svcMgr.CreateChat(ctx, spaceID, "Guided Polyglot Epic")
	if err != nil {
		t.Fatalf("CreateChat failed: %v", err)
	}
	if sess, sessErr := turnMgr.GetSession(ctx, spaceID, meta.ID); sessErr == nil {
		sess.SetDigestionRunner(func(fn func()) { fn() })
	}

	// Steer after Phase 1 to insert wp-glossary, then continue after Phase 2, then accept final squashed candidate!
	ui := &scriptedGateUI{
		strategies: []flows.FlowStrategy{flows.StrategyManual},
		phaseDecisions: []flows.PhaseGateDecision{
			{Action: flows.PhaseGateSteer, Guidance: "Add a glossary document before writing the portal commentary"},
			{Action: flows.PhaseGateContinue},
		},
	}

	if err := turnMgr.RunTurn(ctx, spaceID, meta.ID, "/guided Build cross-repo Sumerian edition", ui, ui, nil); err != nil {
		t.Fatalf("RunTurn(/guided polyglot) failed: %v", err)
	}

	if waveReviewPass != 3 {
		t.Errorf("expected 3 wave_reviewer adjudications across steered 3-phase Guided Epic, got %d", waveReviewPass)
	}

	for _, expectedRel := range []string{
		"notes-archive/docs/shuruppak.md",
		"notes-archive/docs/glossary.md",
		"docs-portal/docs/commentary.md",
	} {
		if _, err := os.Stat(filepath.Join(wbRoot, filepath.FromSlash(expectedRel))); err != nil {
			t.Errorf("expected merged file %s on main after final Guided Epic squash resolution: %v", expectedRel, err)
		}
	}

	heads := svc.WorkbenchHeadsMap(ctx)
	if heads["docs-portal"] == "" || heads["notes-archive"] == "" {
		t.Errorf("expected multi-repo HEAD SHAs for both mounted repos, got %+v", heads)
	}
}

// Scenario 3: Black-Box Adversarial Challenge (`ActionChallenge` -> Real Bug Verdict -> Locked Repair -> Ephemeral Test Strip)
// + Concurrent Aside Diamond Splice + Cold-Boot Badger Wipe & Rehydration Parity.
func TestIntegration_AdversarialChallengeLockedRepairAndDiamondAsideRehydrationParity(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	workerCall := 0
	client := &routedLLMClient{
		handler: func(_ context.Context, _ thinkstate.ModelSpec, b cognition.ThinkBundle, reg *tools.Registry) (llm.StreamChunk, error) {
			if strings.Contains(b.Rules.Persona, "[FORMATTING]: You MUST reply with ONLY a JSON object") {
				return llm.StreamChunk{
					Text: `{"thought":"Compress","digests":[{"topic_name":"SafeDiv","tags":["safemath"],"summary":"SafeDiv hardened."}]}`,
				}, nil
			}

			cat := b.Trajectory.Catalyst.Content

			// 1. Arbitrator adjudicates failing black-box test as `real_bug`
			if _, hasChal := reg.GetAdjudicateChallenge(); hasChal {
				return llm.StreamChunk{
					ToolCalls: []llm.ToolCall{{
						ID:   "arb-1",
						Name: "adjudicate_challenge",
						Args: map[string]any{
							"verdict":      "real_bug",
							"rationale":    "SafeDiv panics on zero divisor instead of returning an error.",
							"bug_critique": "Guard divisor == 0 and return (0, errors.New(\"division by zero\")) before a / b.",
							"summary":      "Adversarial test caught zero-divisor panic in SafeDiv.",
						},
					}},
				}, nil
			}

			// 2. Architect proposes single-agent SafeDiv implementation
			if _, hasProp := reg.GetProposeChange(); hasProp {
				return llm.StreamChunk{
					ToolCalls: []llm.ToolCall{{
						ID:   "prop-div",
						Name: "propose_change",
						Args: map[string]any{
							"intention":      "Implement SafeDiv(a, b int) (int, error)",
							"assigned_tags":  []any{"safemath"},
							"context_digest": "Module example.com/mathlib. SafeDiv must return an error on division by zero.",
							"instruction":    "Implement SafeDiv in src/safemath/div.go with unit tests.",
						},
					}},
				}, nil
			}

			// 3. Black-box Challenger (blindfolded from body!) writes *_adversarial_test.go probing b == 0
			if strings.Contains(b.Rules.Persona, "Adversarial Black-Box") {
				for _, f := range b.Workbench {
					if strings.Contains(f.Content, "a / b") {
						t.Errorf("blindfold breach: Challenger saw implementation body of %s:\n%s", f.Path, f.Content)
					}
				}
				for _, mem := range b.Trajectory.LongTermMemory {
					if strings.Contains(mem, "a / b") {
						t.Errorf("blindfold breach: Challenger LongTermMemory leaked implementation body:\n%s", mem)
					}
				}
				return llm.StreamChunk{
					Text: `{"thought":"Probe zero divisor boundary","patches":[{"file":"src/safemath/div_adversarial_test.go","action":"full_replace","code":"package safemath_test\n\nimport (\n\t\"testing\"\n\t\"example.com/mathlib/safemath\"\n)\n\nfunc TestSafeDiv_ZeroDivisor_Adversarial(t *testing.T) {\n\tif _, err := safemath.SafeDiv(10, 0); err == nil {\n\t\tt.Fatal(\"expected error on zero divisor\")\n\t}\n}\n"}]}`,
				}, nil
			}

			// 4. Aside conversational reply
			if strings.Contains(cat, "Quick aside:") {
				return llm.StreamChunk{Text: "Aside reply: Go integer division by zero panics at runtime."}, nil
			}

			// 5. Worker Pass 1 (has latent b==0 bug) vs Worker Pass 2 (locked repair against adversarial test!)
			workerCall++
			if workerCall == 1 {
				return llm.StreamChunk{
					Text: `{"thought":"Initial SafeDiv missing zero check","patches":[` +
						`{"file":"src/safemath/div.go","action":"full_replace","code":"package safemath\n\nfunc SafeDiv(a, b int) (int, error) {\n\treturn a / b, nil\n}\n"},` +
						`{"file":"src/safemath/div_test.go","action":"full_replace","code":"package safemath_test\n\nimport (\n\t\"testing\"\n\t\"example.com/mathlib/safemath\"\n)\n\nfunc TestSafeDiv_HappyPath(t *testing.T) {\n\tv, err := safemath.SafeDiv(10, 2)\n\tif err != nil || v != 5 { t.Fatal(\"bad\") }\n}\n"}` +
						`]}`,
				}, nil
			}
			return llm.StreamChunk{
				Text: `{"thought":"Fix zero-divisor guard","patches":[` +
					`{"file":"src/safemath/div.go","action":"full_replace","code":"package safemath\n\nimport \"errors\"\n\nfunc SafeDiv(a, b int) (int, error) {\n\tif b == 0 {\n\t\treturn 0, errors.New(\"division by zero\")\n\t}\n\treturn a / b, nil\n}\n"}` +
					`]}`,
			}, nil
		},
	}

	_, svcMgr, turnMgr, graphDB, workspaceRoot := newRealGitIntegrationHarness(t, client)
	spaceID := "golang-challenge"
	_ = svcMgr.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) {
		s.ThinkState = "golang"
		// Explicitly opt into full local test & race execution (VerifyLevelFull) so auto_before_review runs!
		s.SetThinkStateLocalVerify("golang", thinkstate.VerifyLevelFull)
	})
	_ = svcMgr.UpdateSpaceSettings(spaceID, func(s *thinkspace.SpaceSettings) {
		s.ChallengeTrigger = "auto_before_review"
		s.ChallengeRetention = "ephemeral"
	})

	meta, err := svcMgr.CreateChat(ctx, spaceID, "Challenge + Diamond Aside")
	if err != nil {
		t.Fatalf("CreateChat failed: %v", err)
	}
	svc := svcMgr.GetService(spaceID)
	wbDir := svc.WorkbenchDirectory(spaceID)
	_ = os.MkdirAll(filepath.Join(wbDir, "src"), 0755)
	_ = os.WriteFile(filepath.Join(wbDir, "src", "go.mod"), []byte("module example.com/mathlib\n\ngo 1.24\n"), 0644)

	chatSess, _ := turnMgr.GetSession(ctx, spaceID, meta.ID)
	_, _ = svc.Checkpoint(ctx, chatSess.GetActiveAddress(), "seed mathlib go.mod")

	ui := &scriptedGateUI{}
	if err := turnMgr.RunTurnWithOptions(ctx, spaceID, meta.ID, "Implement SafeDiv", session.TurnOptions{RoleOverride: "manager"}, ui, ui, nil); err != nil {
		t.Fatalf("RunTurn(AutoChallenge + LockedRepair) failed: %v", err)
	}

	// Verify repaired div.go landed on main AND ephemeral *_adversarial_test.go was stripped!
	divCode, err := os.ReadFile(filepath.Join(wbDir, "src", "safemath", "div.go"))
	if err != nil || !strings.Contains(string(divCode), `if b == 0`) {
		t.Fatalf("expected repaired zero-divisor guard merged onto main, err=%v code=%q", err, string(divCode))
	}
	if _, err := os.Stat(filepath.Join(wbDir, "src", "safemath", "div_adversarial_test.go")); !os.IsNotExist(err) {
		t.Errorf("expected ephemeral div_adversarial_test.go stripped before final delivery, stat err=%v", err)
	}

	// Fork an Aside branch, run an Aside turn, splice it back into main, then wipe BadgerDB and verify full rehydration!
	asideAddr, _, err := turnMgr.StartAsideBranch(ctx, spaceID, meta.ID, uuid.Nil(), ui)
	if err != nil {
		t.Fatalf("StartAsideBranch failed: %v", err)
	}
	if err := turnMgr.RunAsideTurn(ctx, spaceID, meta.ID, asideAddr.SubGraph.Name, "Quick aside: how does Go handle int div by 0?", session.TurnOptions{}, ui, ui, nil); err != nil {
		t.Fatalf("RunAsideTurn failed: %v", err)
	}
	if _, err := turnMgr.RejoinAsideBranch(ctx, spaceID, meta.ID, asideAddr.SubGraph.Name, thinkgraph.BranchJoinSplice, ui); err != nil {
		t.Fatalf("RejoinAsideBranch failed: %v", err)
	}

	mainAddr := chatSess.GetActiveAddress()
	beforeWipe, err := thinkgraph.NewTraversalEngine(graphDB).GetFullTimeline(ctx, mainAddr)
	if err != nil {
		t.Fatalf("GetFullTimeline(beforeWipe) failed: %v", err)
	}

	// Wipe BadgerDB completely and force cold SyncGraphContext rehydration from FileLedger shards!
	if err := graphDB.ClearChatGraph(ctx, mainAddr); err != nil {
		t.Fatalf("ClearChatGraph failed: %v", err)
	}
	if err := svc.SyncGraphContext(ctx, mainAddr); err != nil {
		t.Fatalf("SyncGraphContext(cold rehydration) failed: %v", err)
	}

	afterRehydrate, err := thinkgraph.NewTraversalEngine(graphDB).GetFullTimeline(ctx, mainAddr)
	if err != nil {
		t.Fatalf("GetFullTimeline(afterRehydrate) failed: %v", err)
	}
	if len(afterRehydrate) != len(beforeWipe) {
		t.Fatalf("rehydrated stitched timeline length %d != pre-wipe length %d", len(afterRehydrate), len(beforeWipe))
	}
	for i := range beforeWipe {
		if afterRehydrate[i].ID != beforeWipe[i].ID {
			t.Errorf("node[%d] mismatch after cold rehydration: got %s, want %s", i, afterRehydrate[i].ID, beforeWipe[i].ID)
		}
	}

	// Verify exact parity with bitemporal LedgerSnapshotReader!
	snap, err := thinkgraph.NewLedgerSnapshotReader(workspaceRoot).ReplayStateAsOf(ctx, mainAddr, 0)
	if err != nil || len(snap.Timeline) != len(afterRehydrate) {
		t.Fatalf("ReplayStateAsOf(0) length %d != Badger stitched timeline %d (err=%v)", len(snap.Timeline), len(afterRehydrate), err)
	}
}

func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ts-it-*")
	if err != nil {
		t.Fatalf("os.MkdirTemp failed: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}