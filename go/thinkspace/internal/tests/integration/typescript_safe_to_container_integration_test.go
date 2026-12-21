package integration_test

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dgraph-io/badger/v4"
	"google.golang.org/grpc"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/plugin"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func locateNxMonorepoRoot(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Skip("unable to resolve runtime.Caller path")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", "..", "..", ".."))
	nxRoot := filepath.Join(repoRoot, "nx", "thinkspace-monorepo")
	if _, err := os.Stat(filepath.Join(nxRoot, "nx.json")); err != nil {
		t.Skipf("Nx monorepo not found at %s: %v", nxRoot, err)
	}
	if _, err := os.Stat(filepath.Join(nxRoot, "node_modules", "typescript", "bin", "tsc")); err != nil {
		t.Skipf("Nx node_modules (typescript/vitest) not installed at %s: %v", nxRoot, err)
	}
	return nxRoot
}

func ensureBuiltTypeScriptPluginBundle(t *testing.T, nxRoot string) string {
	t.Helper()
	bundleMain := filepath.Join(nxRoot, "dist", "apps", "llm-plugins", "typescript", "main.mjs")
	yamlAsset := filepath.Join(nxRoot, "dist", "apps", "llm-plugins", "typescript", "assets", "typescript.yaml")
	srcYAML := filepath.Join(nxRoot, "apps", "llm-plugins", "typescript", "src", "assets", "typescript.yaml")

	needsBuild := false
	bundleStat, err := os.Stat(bundleMain)
	if err != nil {
		needsBuild = true
	} else if assetStat, aErr := os.Stat(yamlAsset); aErr != nil {
		needsBuild = true
	} else if srcStat, sErr := os.Stat(srcYAML); sErr == nil && srcStat.ModTime().After(assetStat.ModTime()) {
		needsBuild = true
	} else if srcStat != nil && srcStat.ModTime().After(bundleStat.ModTime()) {
		needsBuild = true
	}

	if needsBuild {
		npxBin := "npx"
		if runtime.GOOS == "windows" {
			npxBin = "npx.cmd"
		}
		buildCtx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		cmd := exec.CommandContext(buildCtx, npxBin, "nx", "build", "llm-plugins-typescript")
		cmd.Dir = nxRoot
		cmd.Env = append(os.Environ(), "CI=true", "NX_DAEMON=false")
		if out, buildErr := cmd.CombinedOutput(); buildErr != nil {
			t.Fatalf("building llm-plugins-typescript failed: %v\n%s", buildErr, string(out))
		}
	}
	return bundleMain
}

func linkDirOrJunction(t *testing.T, targetDir string, linkPath string) {
	t.Helper()
	if _, err := os.Lstat(linkPath); err == nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(linkPath), 0755); err != nil {
		t.Fatalf("MkdirAll(%s) failed: %v", filepath.Dir(linkPath), err)
	}
	if err := os.Symlink(targetDir, linkPath); err != nil {
		if runtime.GOOS == "windows" {
			out, jErr := exec.Command("cmd", "/c", "mklink", "/J", linkPath, targetDir).CombinedOutput()
			if jErr != nil {
				t.Fatalf("mklink /J %s -> %s failed: %v (%s)", linkPath, targetDir, jErr, string(out))
			}
			return
		}
		t.Fatalf("os.Symlink(%s -> %s) failed: %v", linkPath, targetDir, err)
	}
}

func startNodePluginProcess(t *testing.T, nxRoot string, bundleMain string, args ...string) string {
	t.Helper()
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node binary not found in PATH")
	}

	cmd := exec.Command(nodeBin, append([]string{bundleMain}, args...)...)
	cmd.Dir = nxRoot
	cmd.Env = append(
		os.Environ(),
		"NODE_PATH="+filepath.Join(nxRoot, "node_modules"),
		"CI=true",
		"NX_DAEMON=false",
	)

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe failed: %v", err)
	}
	var stderrBuf strings.Builder
	cmd.Stderr = &syncWriter{b: &stderrBuf}

	if err := cmd.Start(); err != nil {
		t.Fatalf("starting node typescript-plugin failed: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	})

	addrCh := make(chan string, 1)
	go func() {
		buf := make([]byte, 4096)
		var acc string
		for {
			n, rErr := stdoutPipe.Read(buf)
			if n > 0 {
				acc += string(buf[:n])
				for line := range strings.SplitSeq(acc, "\n") {
					const marker = "listening on "
					if idx := strings.Index(line, marker); idx != -1 {
						rest := line[idx+len(marker):]
						addr, _, _ := strings.Cut(rest, " ")
						addr = strings.TrimSpace(addr)
						if addr != "" {
							select {
							case addrCh <- addr:
							default:
							}
							return
						}
					}
				}
			}
			if rErr != nil {
				return
			}
		}
	}()

	select {
	case addr := <-addrCh:
		return addr
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for typescript-plugin daemon startup; stderr:\n%s", stderrBuf.String())
		return ""
	}
}

type syncWriter struct {
	mu sync.Mutex
	b  *strings.Builder
}

func (w *syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func startInProcessWorkbenchServer(t *testing.T, volumeRoot string) string {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen(workbench-server) failed: %v", err)
	}

	var backendsMu sync.Mutex
	backends := make(map[string]*plugin.SpaceWorkbenchBackend)

	wbServer := plugin.NewWorkbenchServer(func(spaceID string) (*plugin.SpaceWorkbenchBackend, error) {
		backendsMu.Lock()
		defer backendsMu.Unlock()
		if existing, ok := backends[spaceID]; ok {
			return existing, nil
		}
		spaceDir := filepath.Join(volumeRoot, spaceID)
		sandboxDir := filepath.Join(volumeRoot, ".sandboxes", spaceID)
		if mkErr := os.MkdirAll(spaceDir, 0755); mkErr != nil {
			return nil, mkErr
		}
		composite := gitwb.NewCompositeVersioner(spaceDir, func(repoRoot string) workbench.Versioner {
			return gitwb.NewGoGitEngine(repoRoot, true)
		})
		composite.SetSandboxRoot(sandboxDir)
		b := &plugin.SpaceWorkbenchBackend{
			FS:        workbench.New(spaceDir),
			Versioner: composite,
			Inspector: gitwb.NewGoGitInspector(spaceDir),
			RootDir:   spaceDir,
		}
		backends[spaceID] = b
		return b, nil
	})

	grpcSrv := grpc.NewServer(plugin.DefaultServerOptions()...)
	wbServer.Register(grpcSrv)
	go func() { _ = grpcSrv.Serve(lis) }()
	t.Cleanup(grpcSrv.GracefulStop)

	return lis.Addr().String()
}

func TestIntegration_TypeScriptSafeLocalCodegenThenContainerPromotionWithAdversarialRepair(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	nxRoot := locateNxMonorepoRoot(t)
	bundleMain := ensureBuiltTypeScriptPluginBundle(t, nxRoot)

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))

	// Place `node_modules` at a shared ancestor directory ABOVE both baseRoot and containerVolumeRoot
	// (mirroring `/node_modules` above `/workspace` in plugin.dockerfile!). That way upward Node CLI
	// resolution finds `typescript` and `vitest` instantaneously while Git worktrees stay 100% clean!
	testEnvRoot := shortTempDir(t)
	nxNodeModules := filepath.Join(nxRoot, "node_modules")
	linkDirOrJunction(t, nxNodeModules, filepath.Join(testEnvRoot, "node_modules"))

	baseRoot := filepath.Join(testEnvRoot, "host")
	containerVolumeRoot := filepath.Join(testEnvRoot, "vol")
	if err := os.MkdirAll(baseRoot, 0755); err != nil {
		t.Fatalf("MkdirAll(baseRoot) failed: %v", err)
	}
	if err := os.MkdirAll(containerVolumeRoot, 0755); err != nil {
		t.Fatalf("MkdirAll(containerVolumeRoot) failed: %v", err)
	}

	wbServerEndpoint := startInProcessWorkbenchServer(t, containerVolumeRoot)

	grpcPool := plugin.NewConnectionPool()
	t.Cleanup(func() { _ = grpcPool.Close() })

	registry, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	containerPluginEndpoint := startNodePluginProcess(
		t,
		nxRoot,
		bundleMain,
		"-host", "127.0.0.1",
		"-port", "0",
		"-workspace", containerVolumeRoot,
	)

	registry.RegisterThinkStateFactory("plugin", func(cfg thinkstate.Config) thinkstate.ThinkState {
		return plugin.NewThinkStateClientWithEndpoints(
			cfg,
			grpcPool.Dial,
			func(_ context.Context) (grpc.ClientConnInterface, error) {
				return grpcPool.Dial(containerPluginEndpoint)
			},
		)
	})

	leasePath := filepath.Join(shortTempDir(t), "server.json")
	var advertisedBuild plugin.ContainerBuildHint
	registeredCh := make(chan []string, 1)

	ctrlSrv, err := plugin.StartControlServer(
		logger,
		leasePath,
		grpcPool.Dial,
		func(rawYAML []byte, endpoint string, challengeSuffix string) ([]string, error) {
			ids, regErr := registry.RegisterAdvertisedPluginYAML(rawYAML, endpoint, challengeSuffix)
			if regErr == nil {
				select {
				case registeredCh <- ids:
				default:
				}
			}
			return ids, regErr
		},
	)
	if err != nil {
		t.Fatalf("StartControlServer failed: %v", err)
	}
	ctrlSrv.SetContainerBuildRegistrar(func(imageRef, contextDir, dockerfile string) {
		advertisedBuild = plugin.ContainerBuildHint{
			Image:      imageRef,
			ContextDir: contextDir,
			Dockerfile: dockerfile,
		}
	})
	t.Cleanup(func() { _ = ctrlSrv.Close(context.Background()) })

	_ = startNodePluginProcess(
		t,
		nxRoot,
		bundleMain,
		"--host-plugin",
		"-lease-file", leasePath,
	)

	select {
	case ids := <-registeredCh:
		if len(ids) != 1 || ids[0] != "typescript" {
			t.Fatalf("expected self-registered ['typescript'], got %v", ids)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for host typescript-plugin to self-register via server.json")
	}

	tsCfg, ok := registry.GetConfig("typescript")
	if !ok {
		t.Fatalf("expected 'typescript' config in registry after self-registration")
	}
	if got := tsCfg.EffectiveDefaultLocalVerify(); got != thinkstate.VerifyLevelSafe {
		t.Fatalf("expected typescript.yaml to advertise local_verify: 'safe', got %q", got)
	}
	if advertisedBuild.Image != "thinkspace/typescript-plugin:latest" ||
		!strings.HasSuffix(advertisedBuild.Dockerfile, "plugin.dockerfile") {
		t.Errorf("expected plugin to self-advertise plugin.dockerfile build hint, got %+v", advertisedBuild)
	}

	graphDB, err := db.NewBadgerGraph(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })

	var svcMgr *thinkspace.ServiceManager
	var routersMu sync.Mutex
	routers := make(map[string]*plugin.WorkbenchRouter)

	getOrCreateRouter := func(wbRoot string) *plugin.WorkbenchRouter {
		routersMu.Lock()
		defer routersMu.Unlock()
		if existing, exists := routers[wbRoot]; exists {
			return existing
		}
		rel, _ := filepath.Rel(baseRoot, wbRoot)
		parts := strings.Split(filepath.ToSlash(filepath.Clean(rel)), "/")
		spID := parts[0]
		rtID := thinkspace.DefaultSourceRootID
		if len(parts) >= 3 && parts[1] == thinkspace.WorkbenchLocation {
			rtID = thinkspace.NormalizeSourceRootID(parts[2])
		}
		contSpaceID := plugin.ContainerWorkbenchSpaceID(spID, rtID)

		localFS := workbench.New(wbRoot)
		localVer := gitwb.NewCompositeVersioner(wbRoot, func(r string) workbench.Versioner {
			return gitwb.NewGoGitEngine(r, true)
		})
		localVer.SetSandboxRoot(filepath.Join(testEnvRoot, "host-sb", spID, rtID))
		localInsp := gitwb.NewGoGitInspector(wbRoot)

		r := plugin.NewWorkbenchRouter(localFS, localVer, localInsp, func(callCtx context.Context) (*plugin.WorkbenchClient, error) {
			effReg, _ := registry.ResolveForChat(baseRoot, spID, "")
			if effReg == nil {
				effReg = registry
			}
			needsContainer, _ := plugin.ResolveRootContainerRequirement(callCtx, spID, rtID, effReg, svcMgr)
			if !needsContainer {
				return nil, nil
			}
			cc, dialErr := grpcPool.Dial(wbServerEndpoint)
			if dialErr != nil {
				return nil, dialErr
			}
			return plugin.NewWorkbenchClient(contSpaceID, cc), nil
		})
		routers[wbRoot] = r
		return r
	}

	svcMgr = thinkspace.NewServiceManager(
		logger,
		baseRoot,
		func(wbRoot string) workbench.Versioner { return getOrCreateRouter(wbRoot) },
		graphDB,
	)
	svcMgr.SetInspectorFactory(func(wbRoot string) workbench.Inspector { return getOrCreateRouter(wbRoot) })
	svcMgr.SetWorkspaceFSFactory(func(wbRoot string) workbench.WorkspaceFS { return getOrCreateRouter(wbRoot) })
	svcMgr.SetConfigScaffolder(func(cfgDir string) { config.ScaffoldCoreDefaults(logger, cfgDir) })
	svcMgr.SetThinkStateConfigScaffolder(func(cfgDir, ts string) (string, bool, error) {
		res, found, scErr := registry.ScaffoldThinkStateConfig(logger, cfgDir, ts)
		if scErr != nil || !found {
			return "", false, scErr
		}
		return res.Path, res.Action != config.ScaffoldActionUnchanged, nil
	})

	stage := 1
	stage2WorkerPass := 0
	challengerInvoked := false

	client := &routedLLMClient{
		handler: func(_ context.Context, _ thinkstate.ModelSpec, b cognition.ThinkBundle, reg *tools.Registry) (llm.StreamChunk, error) {
			if strings.Contains(b.Rules.Persona, "[FORMATTING]: You MUST reply with ONLY a JSON object") {
				return llm.StreamChunk{
					Text: `{"thought":"Compress","digests":[{"topic_name":"RingBuffer","tags":["ring-buffer"],"summary":"RingBuffer progress."}]}`,
				}, nil
			}

			// Stage 1: Safe Local Architect -> Worker
			if stage == 1 {
				if _, hasProp := reg.GetProposeChange(); hasProp {
					return llm.StreamChunk{
						ToolCalls: []llm.ToolCall{{
							ID:   "prop-stage1",
							Name: "propose_change",
							Args: map[string]any{
								"intention":      "Implement RingBuffer<T> in src/ring-buffer.ts",
								"assigned_tags":  []any{"ring-buffer"},
								"context_digest": "Bounded FIFO RingBuffer<T> with push(item: T) and toArray(): T[]. Evict oldest element when at capacity.",
								"instruction":    "Create src/ring-buffer.ts, export from src/index.ts, and add src/ring-buffer.spec.ts.",
							},
						}},
					}, nil
				}
				return llm.StreamChunk{
					Text: `{"thought":"Initial RingBuffer with latent off-by-one eviction bug","patches":[` +
						`{"file":"src/ring-buffer.ts","action":"full_replace","code":"export class RingBuffer<T> {\n  private readonly items: T[] = [];\n\n  constructor(public readonly capacity: number) {\n    if (capacity <= 0) {\n      throw new RangeError('capacity must be positive');\n    }\n  }\n\n  push(item: T): void {\n    if (this.items.length > this.capacity) {\n      this.items.shift();\n    }\n    this.items.push(item);\n  }\n\n  toArray(): T[] {\n    return [...this.items];\n  }\n}\n"},` +
						`{"file":"src/index.ts","action":"full_replace","code":"export * from './ring-buffer';\n"},` +
						`{"file":"src/ring-buffer.spec.ts","action":"full_replace","code":"import { RingBuffer } from './ring-buffer';\n\nconst buf = new RingBuffer<number>(2);\nbuf.push(1);\nif (buf.toArray().length === 1) {\n  throw new Error('UNSAFE_LOCAL_VITEST_SHOULD_HAVE_BEEN_SKIPPED');\n}\n"}` +
						`]}`,
				}, nil
			}

			// Stage 2: Containerized execution with full Vitest + Blindfolded Adversarial Challenge + Locked AST Repair
			if _, hasChal := reg.GetAdjudicateChallenge(); hasChal {
				return llm.StreamChunk{
					ToolCalls: []llm.ToolCall{{
						ID:   "arb-ts-1",
						Name: "adjudicate_challenge",
						Args: map[string]any{
							"verdict":      "real_bug",
							"rationale":    "RingBuffer.push checks `this.items.length > this.capacity` before pushing, allowing length to reach capacity + 1.",
							"bug_critique": "Change eviction guard in RingBuffer.push from `> this.capacity` to `>= this.capacity`.",
							"summary":      "Adversarial capacity overflow test caught off-by-one eviction bug in RingBuffer.push.",
						},
					}},
				}, nil
			}

			if _, hasProp := reg.GetProposeChange(); hasProp {
				return llm.StreamChunk{
					ToolCalls: []llm.ToolCall{{
						ID:   "prop-stage2",
						Name: "propose_change",
						Args: map[string]any{
							"intention":      "Add Vitest unit suite for RingBuffer<T> in container",
							"assigned_tags":  []any{"ring-buffer"},
							"context_digest": "Run Vitest unit suite against RingBuffer<T>.",
							"target_files":   []any{"src/ring-buffer.ts", "src/ring-buffer.spec.ts"},
							"instruction":    "Replace src/ring-buffer.spec.ts with an executable Vitest happy-path suite.",
						},
					}},
				}, nil
			}

			if strings.Contains(b.Rules.Persona, "Adversarial Black-Box") {
				challengerInvoked = true
				if len(b.Workbench) != 0 {
					t.Errorf("expected Challenger bundle to have 0 raw Workbench files, got %d", len(b.Workbench))
				}
				joinedMemory := strings.Join(b.Trajectory.LongTermMemory, "\n")
				if !strings.Contains(joinedMemory, "export declare class RingBuffer") {
					t.Errorf("expected Challenger LongTermMemory to include blindfolded public surface `export declare class RingBuffer`, got:\n%s", joinedMemory)
				}
				if strings.Contains(joinedMemory, "this.items") || strings.Contains(joinedMemory, ".shift()") {
					t.Errorf("TypeScript Challenger blindfold breach in LongTermMemory:\n%s", joinedMemory)
				}
				return llm.StreamChunk{
					Text: `{"thought":"Probe capacity wrap boundary when pushing capacity + 1 elements","patches":[` +
						`{"file":"src/ring-buffer.adversarial.spec.ts","action":"full_replace","code":"import { describe, it, expect } from 'vitest';\nimport { RingBuffer } from './ring-buffer';\n\ndescribe('RingBuffer adversarial boundaries', () => {\n  it('never exceeds capacity when overflowing', () => {\n    const rb = new RingBuffer<string>(2);\n    rb.push('a');\n    rb.push('b');\n    rb.push('c');\n    expect(rb.toArray()).toEqual(['b', 'c']);\n  });\n});\n"}` +
						`]}`,
				}, nil
			}

			stage2WorkerPass++
			if stage2WorkerPass == 1 {
				return llm.StreamChunk{
					Text: `{"thought":"Add happy-path Vitest spec","patches":[` +
						`{"file":"src/ring-buffer.spec.ts","action":"full_replace","code":"import { describe, it, expect } from 'vitest';\nimport { RingBuffer } from './ring-buffer';\n\ndescribe('RingBuffer', () => {\n  it('stores items within capacity', () => {\n    const rb = new RingBuffer<number>(2);\n    rb.push(10);\n    rb.push(20);\n    expect(rb.toArray()).toEqual([10, 20]);\n  });\n});\n"}` +
						`]}`,
				}, nil
			}

			return llm.StreamChunk{
				Text: `{"thought":"Fix off-by-one eviction guard using AST replace_symbol","patches":[` +
					`{"file":"src/ring-buffer.ts","action":"replace_symbol","name":"RingBuffer.push","code":"push(item: T): void {\n  if (this.items.length >= this.capacity) {\n    this.items.shift();\n  }\n  this.items.push(item);\n}"}` +
					`]}`,
			}, nil
		},
	}

	fanoutFlow, err := registry.ResolveFlow("fanout")
	if err != nil {
		t.Fatalf("ResolveFlow(fanout) failed: %v", err)
	}
	var digestCfg session.DigestConfig
	_ = registry.DecodeCoreConfig("digest", &digestCfg)
	turnMgr := session.NewManager(logger, registry, svcMgr, client, fanoutFlow, session.NewDigestManager(logger, client, digestCfg))

	const spaceID = "ts-safe-to-container"

	_, err = svcMgr.UpdateRoot(spaceID, "main", func(r *thinkspace.SourceRoot) {
		r.Runtime = thinkstate.RuntimeLocal
		r.ThinkStates = []string{"typescript"}
	})
	if err != nil {
		t.Fatalf("UpdateRoot(main local) failed: %v", err)
	}
	if err := svcMgr.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) {
		s.ThinkState = "typescript"
		s.SetThinkStateLocalVerify("typescript", thinkstate.VerifyLevelSafe)
	}); err != nil {
		t.Fatalf("UpdateSpaceState(SetThinkStateLocalVerify) failed: %v", err)
	}
	if err := svcMgr.UpdateSpaceSettings(spaceID, func(s *thinkspace.SpaceSettings) {
		s.ChallengeTrigger = "auto_before_review"
		s.ChallengeRetention = "ephemeral"
	}); err != nil {
		t.Fatalf("UpdateSpaceSettings failed: %v", err)
	}

	chatMeta, err := svcMgr.CreateChatWithOptions(ctx, spaceID, thinkspace.CreateChatOptions{
		Name:             "RingBuffer Lifecycle",
		SourceRoot:       "main",
		ActiveThinkState: "typescript",
	})
	if err != nil {
		t.Fatalf("CreateChatWithOptions failed: %v", err)
	}

	svc := svcMgr.GetServiceForRoot(spaceID, "main")
	localWBDir := svc.WorkbenchDirectory(spaceID)

	if err := svc.WorkspaceFS(spaceID).MkdirAll(ctx, "src"); err != nil {
		t.Fatalf("MkdirAll(local src) failed: %v", err)
	}
	// Seed frozen package.json on main (user-owned per Frozen Dependencies Policy) so Vitest recognizes ESM project root
	if err := svc.WorkspaceFS(spaceID).WriteFile(ctx, "package.json", []byte("{\n  \"name\": \"ring-buffer-demo\",\n  \"private\": true,\n  \"type\": \"module\"\n}\n")); err != nil {
		t.Fatalf("WriteFile(package.json) failed: %v", err)
	}
	tsSpace, ok := registry.GetThinkState("typescript")
	if !ok {
		t.Fatalf("expected 'typescript' ThinkState in registry")
	}
	if err := tsSpace.Initialize(ctx, svc.WorkspaceFS(spaceID)); err != nil {
		t.Fatalf("Initialize(typescript safe local) failed: %v", err)
	}

	chatSess, err := turnMgr.GetSession(ctx, spaceID, chatMeta.ID)
	if err != nil {
		t.Fatalf("GetSession failed: %v", err)
	}
	mainAddr := chatSess.GetActiveAddress()
	if _, err := svc.Checkpoint(ctx, mainAddr, "chore: scaffold typescript"); err != nil {
		t.Fatalf("Checkpoint(scaffold) failed: %v", err)
	}

	if chatSess.CanChallenge(mainAddr) {
		t.Fatalf("expected CanChallenge(mainAddr) == false in Safe Local mode because vitest is untrusted on the local host")
	}

	// --- EXECUTE STAGE 1: SAFE LOCAL CODE GENERATION ---
	var stage1Roster []gate.CandidateReviewOption
	uiStage1 := &scriptedGateUI{
		rosterSelector: func(_ string, opts []gate.CandidateReviewOption) gate.CandidateReviewSelection {
			stage1Roster = append([]gate.CandidateReviewOption(nil), opts...)
			for _, opt := range opts {
				if opt.Passed {
					return gate.CandidateReviewSelection{SelectedBranch: opt.BranchRef, Accepted: true, Reason: "Stage 1 Safe Local approved"}
				}
			}
			return gate.CandidateReviewSelection{Accepted: false}
		},
	}
	if err := turnMgr.RunTurnWithOptions(
		ctx,
		spaceID,
		chatMeta.ID,
		"Implement RingBuffer<T> in TypeScript",
		session.TurnOptions{RoleOverride: "manager"},
		uiStage1,
		uiStage1,
		nil,
	); err != nil {
		t.Fatalf("Stage 1 (Safe Local TypeScript codegen) failed: %v", err)
	}
	if len(stage1Roster) == 0 || !stage1Roster[0].Passed {
		t.Fatalf("Stage 1 candidate did not pass Safe Local tsc verification; roster=%+v", stage1Roster)
	}

	stage1Code, err := os.ReadFile(filepath.Join(localWBDir, "src", "ring-buffer.ts"))
	if err != nil || !strings.Contains(string(stage1Code), "this.items.length > this.capacity") {
		t.Fatalf("expected Stage 1 RingBuffer merged onto local main, err=%v code=%q", err, string(stage1Code))
	}

	// --- STAGE 2: PROMOTE ROOT TO CONTAINER & RUN FULL VITEST + ADVERSARIAL CHALLENGE ---
	// Notice: We leave ThinkStates["typescript"].LocalVerify == "safe" intact in space.json;
	// promoting 'main' to RuntimeContainer automatically resolves EffectiveRootVerifyLevel == VerifyLevelFull!
	stage = 2
	_, err = svcMgr.UpdateRoot(spaceID, "main", func(r *thinkspace.SourceRoot) {
		r.Runtime = thinkstate.RuntimeContainer
	})
	if err != nil {
		t.Fatalf("UpdateRoot(promote to container) failed: %v", err)
	}

	if !chatSess.CanChallenge(mainAddr) {
		t.Fatalf("expected CanChallenge(mainAddr) == true after promoting root to runtime: container")
	}

	var stage2Roster []gate.CandidateReviewOption
	uiStage2 := &scriptedGateUI{
		rosterSelector: func(_ string, opts []gate.CandidateReviewOption) gate.CandidateReviewSelection {
			stage2Roster = append([]gate.CandidateReviewOption(nil), opts...)
			for _, opt := range opts {
				if opt.Passed {
					return gate.CandidateReviewSelection{SelectedBranch: opt.BranchRef, Accepted: true, Reason: "Stage 2 Containerized repair approved"}
				}
			}
			return gate.CandidateReviewSelection{Accepted: false}
		},
	}
	if err := turnMgr.RunTurnWithOptions(
		ctx,
		spaceID,
		chatMeta.ID,
		"Run full Vitest verification and adversarial boundary audit on RingBuffer<T>",
		session.TurnOptions{RoleOverride: "manager"},
		uiStage2,
		uiStage2,
		nil,
	); err != nil {
		t.Fatalf("Stage 2 (Containerized Vitest + Adversarial Challenge + Locked AST Repair) failed: %v", err)
	}

	if len(stage2Roster) == 0 || !stage2Roster[0].Passed {
		t.Fatalf("Stage 2 candidate failed containerized verification; roster=%+v (challengerInvoked=%v, workerPasses=%d)",
			stage2Roster, challengerInvoked, stage2WorkerPass)
	}
	if !challengerInvoked {
		t.Fatalf("expected Adversarial Black-Box Challenger to execute in Stage 2 after container promotion")
	}
	if stage2WorkerPass != 2 {
		t.Fatalf("expected 2 worker passes in Stage 2 (Pass 1 happy-path spec + Pass 2 locked adversarial repair), got %d", stage2WorkerPass)
	}

	containerSpaceDir := filepath.Join(containerVolumeRoot, spaceID)
	repairedBytes, err := os.ReadFile(filepath.Join(containerSpaceDir, "src", "ring-buffer.ts"))
	if err != nil {
		t.Fatalf("reading repaired container src/ring-buffer.ts failed: %v", err)
	}
	if !strings.Contains(string(repairedBytes), "this.items.length >= this.capacity") {
		t.Fatalf("expected AST replace_symbol repair (`>= this.capacity`) merged in container volume, got:\n%s", string(repairedBytes))
	}
	if _, err := os.Stat(filepath.Join(containerSpaceDir, "tsconfig.json")); err != nil {
		t.Errorf("expected Stage 1 tsconfig.json hydrated into container volume: %v", err)
	}
	if _, err := os.Stat(filepath.Join(containerSpaceDir, "src", "ring-buffer.adversarial.spec.ts")); !os.IsNotExist(err) {
		t.Errorf("expected ephemeral ring-buffer.adversarial.spec.ts stripped before delivery, stat err=%v", err)
	}
	fmt.Printf("Safe Local -> Container Promotion + Real Vitest + Blindfolded Adversarial Repair passed!\n")
}