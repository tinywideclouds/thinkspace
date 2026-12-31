package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dgraph-io/badger/v4"
	"github.com/joho/godotenv"
	"google.golang.org/grpc"

	"github.com/tinywideclouds.com/badgerview/pkg/badgerview"
	"github.com/tinywideclouds.com/content/llmcontent/pkg/llmcontent"
	"github.com/tinywideclouds.com/docker/pkg/docker"
	"github.com/tinywideclouds.com/fileindex/pkg/fileindex"
	cmdconfig "github.com/tinywideclouds.com/thinkspace/cmd/config"
	"github.com/tinywideclouds.com/thinkspace/internal/api"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/gitfs"
	gitchat "github.com/tinywideclouds.com/thinkspace/internal/gitfs/chat"
	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/llm/gemini"
	"github.com/tinywideclouds.com/thinkspace/internal/runtime"
	"github.com/tinywideclouds.com/thinkspace/internal/runtime/rpc"
	rtthinkstate "github.com/tinywideclouds.com/thinkspace/internal/runtime/thinkstate"
	rtworkbench "github.com/tinywideclouds.com/thinkspace/internal/runtime/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func main() {
	port := flag.Int("port", 8080, "Preferred port for the ThinkSpace WebServer (0 or busy port auto-selects a free OS port)")
	bindHost := flag.String("host", "", "Host interface to bind for the Web/API server ('' for all interfaces matching ':port', or '127.0.0.1' for loopback only)")
	rootName := flag.String("root", "thinkspace-root", "Root directory for the ThinkSpace repositories")
	engineType := flag.String("engine", "gogit", "State engine backend ('gogit' or 'exec')")
	enablePlugins := flag.Bool("enable-plugins", true, "Enable external loopback plugin control plane, lease file, and containerized workbenches")

	useSkeleton := flag.Bool("use-skeleton", false, "DEV SHORTCUT: Seed local directories using the internal skeleton configuration")
	cleanDB := flag.Bool("clean", false, "DEV SHORTCUT: Wipe local BadgerDB graph index on startup for a fresh clean state")
	debugLLM := flag.Bool("debug-llm", false, "DEV SHORTCUT: Record full compiled ThinkBundle context to temp Markdown files on every LLM call")
	stopContainers := flag.Bool("stop-containers", false, "Stop and remove managed Docker plugin containers on server shutdown")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, logger, *bindHost, *port, *rootName, *engineType, *enablePlugins, *useSkeleton, *cleanDB, *debugLLM, *stopContainers); err != nil {
		logger.Error("Server terminated with error", "error", err)
		os.Exit(1)
	}
}

func locateDevGoWorkspaceRoot() string {
	candidates := []string{".", "..", "../.."}
	if exePath, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exePath)
		candidates = append(candidates, exeDir, filepath.Join(exeDir, ".."), filepath.Join(exeDir, "../.."))
	}
	for _, cand := range candidates {
		abs, err := filepath.Abs(cand)
		if err != nil {
			continue
		}
		if _, workErr := os.Stat(filepath.Join(abs, "go.work")); workErr == nil {
			if _, dfErr := os.Stat(filepath.Join(abs, "docker", "workbench-server.Dockerfile")); dfErr == nil {
				return abs
			}
		}
	}
	return ""
}

func registerDevBuildSources(logger *slog.Logger, imgMgr *docker.ImageManager, goRoot string) {
	dockerDir := filepath.Join(goRoot, "docker")
	entries, err := os.ReadDir(dockerDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".Dockerfile") {
			continue
		}
		serviceName := strings.TrimSuffix(entry.Name(), ".Dockerfile")
		if serviceName == "" {
			continue
		}
		imageTag := fmt.Sprintf("thinkspace/%s:latest", serviceName)
		relDockerfile := "docker/" + entry.Name()
		imgMgr.RegisterBuildSource(imageTag, docker.NewDirectoryBuildSource(goRoot, relDockerfile))
		if logger != nil {
			logger.Info("🐳 Registered local Dockerfile build source", "image", imageTag, "dockerfile", relDockerfile)
		}
	}
}

func spaceAndRootFromWorkbenchPath(baseRoot string, workbenchDir string) (spaceID string, rootID string) {
	rel, err := filepath.Rel(baseRoot, workbenchDir)
	if err != nil {
		return "", thinkspace.DefaultSourceRootID
	}
	slash := filepath.ToSlash(filepath.Clean(rel))
	parts := strings.Split(slash, "/")
	if len(parts) < 1 || parts[0] == "" || parts[0] == "." || parts[0] == ".." {
		return "", thinkspace.DefaultSourceRootID
	}
	spaceID = parts[0]
	if len(parts) >= 3 && parts[1] == thinkspace.WorkbenchLocation {
		return spaceID, thinkspace.NormalizeSourceRootID(parts[2])
	}
	return spaceID, thinkspace.DefaultSourceRootID
}

func run(
	ctx context.Context,
	logger *slog.Logger,
	bindHost string,
	preferredPort int,
	rootName string,
	engineType string,
	enablePlugins bool,
	useSkeleton bool,
	cleanDB bool,
	debugLLM bool,
	stopContainers bool,
) error {
	_ = godotenv.Load()

	registry, err := config.NewDefaultRegistry()
	if err != nil {
		return fmt.Errorf("loading default embedded configurations: %w", err)
	}

	sysEmitter := telemetry.NewSlogEmitter(logger)

	var grpcPool *rpc.ConnectionPool
	var containerMgr *runtime.ContainerManager
	var runtimeCoord *runtime.Coordinator

	if enablePlugins {
		grpcPool = rpc.NewConnectionPool()
		defer func() { _ = grpcPool.Close() }()

		if dockerCli, dockerErr := docker.NewClientFromEnv(); dockerErr == nil {
			imgMgr := docker.NewImageManager(dockerCli, nil)
			if goRoot := locateDevGoWorkspaceRoot(); goRoot != "" {
				registerDevBuildSources(logger, imgMgr, goRoot)
			}
			containerMgr = runtime.NewContainerManager(logger, dockerCli, imgMgr)
			containerMgr.SetStopOnClose(stopContainers)
			defer func() {
				stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				if closeErr := containerMgr.Close(stopCtx); closeErr != nil {
					logger.Warn("Failed stopping managed Docker containers", "error", closeErr)
				}
			}()
		} else {
			logger.Warn("Docker client unavailable; containerized workbenches will require explicit endpoints or runtime: local", "error", dockerErr)
		}

		runtimeCoord = runtime.NewCoordinator(logger, registry, containerMgr, grpcPool)

		registry.RegisterThinkStateFactory("plugin", func(cfg thinkstate.Config) thinkstate.ThinkState {
			var containerDialer rtthinkstate.ContainerDialer
			if containerMgr != nil {
				containerDialer = func(callCtx context.Context) (grpc.ClientConnInterface, error) {
					startedEndpoint, startErr := containerMgr.EnsurePluginContainer(callCtx, cfg, thinkspace.PullAlways, sysEmitter)
					if startErr != nil {
						return nil, startErr
					}
					return grpcPool.Dial(startedEndpoint)
				}
			}

			return rtthinkstate.NewClientWithEndpoints(
				cfg,
				func(endpoint string) (grpc.ClientConnInterface, error) {
					target := strings.TrimSpace(endpoint)
					if target == "" {
						if containerDialer != nil {
							return containerDialer(ctx)
						}
						return nil, fmt.Errorf("thinkstate %q has no registered plugin endpoint", cfg.Name)
					}
					return grpcPool.Dial(target)
				},
				containerDialer,
			)
		})

		controlSrv, ctrlErr := rtthinkstate.StartControlServer(logger, "", runtimeCoord)
		if ctrlErr != nil {
			return fmt.Errorf("starting loopback plugin control server: %w", ctrlErr)
		}
		defer func() {
			ctrlShutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = controlSrv.Close(ctrlShutdownCtx)
		}()
		logger.Info("🔌 Loopback plugin control plane active",
			"lease_file", controlSrv.LeasePath(),
			"register_url", controlSrv.Lease().RegisterURL,
		)
	} else {
		logger.Info("🔒 Plugin subsystem disabled (-enable-plugins=false); running built-in ThinkStates only")
	}

	var geminiProviderCfg gemini.Config
	if err := registry.DecodeProviderConfig("gemini", &geminiProviderCfg); err != nil {
		logger.Warn("Failed to decode gemini provider config, using defaults", "error", err)
	}

	var modelClient llm.ModelClient
	modelClient, err = gemini.NewFromConfig(ctx, geminiProviderCfg)
	if err != nil {
		return err
	}
	if debugLLM {
		logger.Info("🔍 LLM debug recording enabled: compiled ThinkBundle contexts will be saved to temp files")
		modelClient = llm.NewLoggingModelClient(logger, "", modelClient)
	}

	homeDirectory, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("getting home directory: %w", err)
	}

	baseRoot := filepath.Join(homeDirectory, "Documents", rootName)
	dbPath := filepath.Join(baseRoot, ".graphdb")
	fileIndexDBPath := filepath.Join(baseRoot, ".fileindex")
	contentCachePath := filepath.Join(baseRoot, ".webcache")
	navigatorYAMLPath := filepath.Join(baseRoot, "navigator.yaml")

	if cleanDB {
		logger.Info("🧹 Clean flag active: wiping BadgerDB graph and fileindex directories",
			"graph_path", dbPath,
			"fileindex_path", fileIndexDBPath,
		)
		if err := os.RemoveAll(dbPath); err != nil {
			logger.Warn("Failed removing existing database directory", "error", err)
		}
		if err := os.RemoveAll(fileIndexDBPath); err != nil {
			logger.Warn("Failed removing existing fileindex directory", "error", err)
		}
	}

	if err := os.MkdirAll(dbPath, 0755); err != nil {
		return fmt.Errorf("creating database directory: %w", err)
	}

	rawGraphDB, err := badger.Open(badger.DefaultOptions(dbPath).WithLoggingLevel(badger.WARNING))
	if err != nil {
		return fmt.Errorf("opening graph BadgerDB: %w", err)
	}
	defer func() {
		if closeErr := rawGraphDB.Close(); closeErr != nil {
			logger.Error("Failed to close graph BadgerDB", "error", closeErr)
		}
	}()

	graphDB, err := db.NewBadgerGraphWithDB(rawGraphDB)
	if err != nil {
		return fmt.Errorf("initializing BadgerGraph: %w", err)
	}

	if navErr := cmdconfig.EnsureNavigatorYAML(navigatorYAMLPath); navErr != nil {
		logger.Warn("Failed scaffolding default navigator.yaml; Badger explorer will use generic heuristics", "error", navErr)
	}
	badgerExplorer := badgerview.New(badgerview.DefaultConfig())
	defer func() { _ = badgerExplorer.Close() }()
	if mountErr := badgerExplorer.MountWithYAMLFile("thinkgraph", rawGraphDB, navigatorYAMLPath); mountErr != nil {
		logger.Warn("Failed mounting navigator.yaml into Badger explorer; falling back to heuristic mount", "error", mountErr)
		_ = badgerExplorer.Mount("thinkgraph", rawGraphDB)
	}

	const rootMode = true
	baseEngineFactory := func(repoRoot string) workbench.Versioner {
		if engineType == "exec" {
			return gitwb.NewGoExecEngine(repoRoot, rootMode)
		}
		return gitwb.NewGoGitEngine(repoRoot, rootMode)
	}

	var serviceManager *thinkspace.ServiceManager
	var routersMu sync.Mutex
	routers := make(map[string]*rtworkbench.Router)

	getOrCreateRouter := func(workbenchRoot string) *rtworkbench.Router {
		routersMu.Lock()
		defer routersMu.Unlock()

		if existing, ok := routers[workbenchRoot]; ok {
			return existing
		}

		spaceID, rootID := spaceAndRootFromWorkbenchPath(baseRoot, workbenchRoot)
		containerSpaceID := rtworkbench.ContainerSpaceID(spaceID, rootID)

		localFS := workbench.New(workbenchRoot)
		localVer := gitwb.NewCompositeVersioner(workbenchRoot, baseEngineFactory)
		localInsp := gitwb.NewGoGitInspector(workbenchRoot)

		router := rtworkbench.NewRouter(localFS, localVer, localInsp, func(callCtx context.Context) (*rtworkbench.Client, error) {
			if !enablePlugins || grpcPool == nil {
				return nil, nil
			}
			effReg, _ := registry.ResolveForChat(baseRoot, spaceID, "")
			if effReg == nil {
				effReg = registry
			}
			needsContainer, explicitEndpoint := rtworkbench.ResolveRootContainerRequirement(callCtx, spaceID, rootID, effReg, serviceManager)
			if !needsContainer {
				return nil, nil
			}

			targetEndpoint := strings.TrimSpace(explicitEndpoint)
			if targetEndpoint == "" {
				if containerMgr == nil {
					return nil, fmt.Errorf("space %q (root %q) requires containerized workbench-server, but Docker is unavailable (switch root runtime to 'local' to run without Docker)", spaceID, rootID)
				}
				policy := thinkspace.PullAlways
				if settings, setErr := serviceManager.GetSpaceSettings(spaceID); setErr == nil {
					policy = settings.EffectiveImagePolicy()
				}
				ep, ensureErr := containerMgr.EnsureWorkbenchServer(callCtx, policy, sysEmitter)
				if ensureErr != nil {
					return nil, ensureErr
				}
				targetEndpoint = ep
			}

			cc, dialErr := grpcPool.Dial(targetEndpoint)
			if dialErr != nil {
				return nil, dialErr
			}
			return rtworkbench.NewClient(containerSpaceID, cc), nil
		})

		routers[workbenchRoot] = router
		return router
	}

	archiverFactory := func(chatsRoot string) thinkspace.LedgerArchiver {
		if engineType == "exec" {
			return gitchat.NewGoExecLedgerArchiver(chatsRoot)
		}
		return gitchat.NewGoGitLedgerArchiver(chatsRoot)
	}

	serviceManager = thinkspace.NewServiceManagerWithArchiver(
		logger,
		baseRoot,
		func(workbenchRoot string) workbench.Versioner { return getOrCreateRouter(workbenchRoot) },
		archiverFactory,
		graphDB,
	)
	serviceManager.SetInspectorFactory(func(repoRoot string) workbench.Inspector {
		return getOrCreateRouter(repoRoot)
	})
	serviceManager.SetWorkspaceFSFactory(func(repoRoot string) workbench.WorkspaceFS {
		return getOrCreateRouter(repoRoot)
	})
	serviceManager.SetConfigScaffolder(func(configsDir string) {
		config.ScaffoldCoreDefaults(logger, configsDir)
	})
	serviceManager.SetThinkStateConfigScaffolder(func(configsDir string, thinkState string) (string, bool, error) {
		res, found, scErr := registry.ScaffoldThinkStateConfig(logger, configsDir, thinkState)
		if scErr != nil || !found {
			return "", false, scErr
		}
		changed := res.Action == config.ScaffoldActionCreated || res.Action == config.ScaffoldActionUpgraded
		return res.Path, changed, nil
	})
	serviceManager.SetRepoCloner(gitfs.CloneRepository)

	llmContentSvc, llmContentErr := llmcontent.New(llmcontent.Config{
		BaseDir:        contentCachePath,
		SoftMaxTokens:  llmcontent.DefaultSoftMaxTokens,
		EstimateTokens: cognition.EstimateTextTokens,
	})
	if llmContentErr != nil {
		logger.Warn("Failed initializing LLM content service; !w and !g will fall back to URLContext", "error", llmContentErr)
	} else {
		defer func() {
			if closeErr := llmContentSvc.Close(); closeErr != nil {
				logger.Warn("Failed closing LLM content service", "error", closeErr)
			}
		}()
		for _, src := range llmContentSvc.Sources() {
			serviceManager.AddVirtualProvider(
				workbench.NewWebCacheAdapter(src, llmcontent.DefaultSoftMaxTokens, cognition.EstimateTextTokens),
			)
		}
		logger.Info("📚 Initialized LLM content service", "schemes", []string{"wiki", "gutenberg"}, "dir", contentCachePath)

		go func() {
			syncCtx, syncCancel := context.WithTimeout(ctx, 2*time.Minute)
			defer syncCancel()
			if res, syncErr := llmContentSvc.SyncCatalogs(syncCtx); syncErr != nil {
				logger.Warn("Background Gutenberg catalog sync failed", "error", syncErr)
			} else if !res.Skipped {
				logger.Info("📖 Gutenberg catalog synchronized", "records", res.RecordCount, "not_modified", res.NotModified)
			}
		}()
	}

	fileIdx, fileIdxErr := fileindex.New(fileindex.Config{
		DBDir: fileIndexDBPath,
	})
	if fileIdxErr != nil {
		logger.Warn("Failed initializing workbench fileindex; !f autocomplete will be unavailable", "error", fileIdxErr)
	} else {
		defer func() {
			if closeErr := fileIdx.Close(); closeErr != nil {
				logger.Warn("Failed closing workbench fileindex", "error", closeErr)
			}
		}()
		serviceManager.SetIndexRootObserver(fileIdx)
	}

	if useSkeleton {
		cmdconfig.ApplyDevSkeleton(logger, serviceManager)
	}

	if fileIdx != nil {
		if spaces, listErr := serviceManager.ListSpaces(ctx); listErr == nil {
			for _, sp := range spaces {
				serviceManager.NotifyWorkbenchCreated(sp)
			}
			logger.Info("🗂️  Initialized workbench fileindex", "spaces", len(spaces), "db_dir", fileIndexDBPath)
		}
	}

	var fanOutCfg flows.FanOutConfig
	if err := registry.DecodeFlowConfig("fanout", &fanOutCfg); err != nil {
		logger.Warn("Failed to decode fanout config, using defaults", "error", err)
	}
	fanOutFlow := flows.NewFanOutFlow(logger, fanOutCfg)

	var digestCfg session.DigestConfig
	if graphRules, hasGraph, gErr := registry.GraphRules(); gErr != nil {
		logger.Warn("Failed to decode graph digest rules, using defaults", "error", gErr)
	} else if hasGraph {
		resolvedDigest := graphRules.Digest.ResolveProfile("", thinkstate.MemoryConfig{})
		digestCfg = session.DigestConfig{
			ManualPrompt:     resolvedDigest.ManualPrompt,
			BackgroundPrompt: resolvedDigest.BackgroundPrompt,
		}
	}
	digestManager := session.NewDigestManager(logger, modelClient, digestCfg)

	containerInspector := runtimeCoord.ContainerInspector()

	turnManager := session.NewManager(logger, registry, serviceManager, modelClient, fanOutFlow, digestManager)
	turnManager.SetContainerInspector(containerInspector)

	listener, actualPort, err := rtthinkstate.ListenPreferredOrDynamic(bindHost, preferredPort)
	if err != nil {
		return err
	}
	defer func() { _ = listener.Close() }()
	if preferredPort > 0 && actualPort != preferredPort {
		logger.Warn("Preferred port was busy; bound dynamic OS port instead", "preferred_port", preferredPort, "actual_port", actualPort)
	}

	mux := http.NewServeMux()

	managementAPI := api.NewManagementAPI(registry, serviceManager, thinkspace.AppConfig{})
	managementAPI.SetModelClient(modelClient)
	managementAPI.RegisterHandlers(mux)

	workbenchAPI := api.NewWorkbenchAPI(serviceManager)
	if llmContentSvc != nil {
		workbenchAPI.SetContentSnapshotter(llmContentSvc)
	}
	workbenchAPI.RegisterHandlers(mux)

	var containerProber api.ContainerReadinessProber
	var containerReqProber api.ContainerRequirementsProber
	if enablePlugins && runtimeCoord != nil && containerMgr != nil {
		containerProber = func(probeCtx context.Context, containerSpaceID, _ string, tsCfg thinkstate.Config) (string, error) {
			spaceKey, _, _ := strings.Cut(containerSpaceID, "--")
			policy := thinkspace.PullAlways
			if settings, err := serviceManager.GetSpaceSettings(spaceKey); err == nil {
				policy = settings.EffectiveImagePolicy()
			}
			wbEp, _, err := runtimeCoord.EnsureContainerReady(probeCtx, tsCfg, policy, sysEmitter)
			return wbEp, err
		}
		containerReqProber = func(probeCtx context.Context, containerSpaceID, thinkStateID, wbEp string, tsCfg thinkstate.Config) ([]thinkstate.RequirementCheckResult, bool, error) {
			insp := containerMgr.InspectThinkStateContainers(probeCtx, tsCfg)
			return runtimeCoord.ProbeRemoteRequirements(
				probeCtx,
				insp.PluginEndpoint,
				wbEp,
				containerSpaceID,
				thinkStateID,
				tsCfg.Toolchain.Requirements,
				thinkstate.DefaultRequirementProbeTimeout,
			)
		}
	}

	scaffoldAPI := api.NewScaffoldAPI(registry, serviceManager, containerProber)
	scaffoldAPI.SetContainerInspector(containerInspector)
	scaffoldAPI.SetContainerRequirementsProber(containerReqProber)
	scaffoldAPI.RegisterHandlers(mux)

	if fileIdx != nil {
		mux.Handle("/api/fileindex/", http.StripPrefix("/api/fileindex", fileIdx.Handler()))
	}
	if llmContentSvc != nil {
		mux.Handle("/api/content/", http.StripPrefix("/api/content", llmContentSvc.Handler()))
	}
	mux.Handle("/api/badger/", http.StripPrefix("/api/badger", badgerExplorer.Handler()))

	recipeAPI := api.NewRecipeAPI(logger, registry, serviceManager)
	recipeAPI.RegisterHandlers(mux)

	webSocketServer := api.NewServer(logger, registry, serviceManager, turnManager)
	webSocketServer.RegisterHandlers(mux)
	workbenchAPI.SetGraphBroadcaster(webSocketServer)
	managementAPI.SetGraphBroadcaster(webSocketServer)

	httpServer := &http.Server{
		Addr:              listener.Addr().String(),
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("🚀 ThinkSpace Server listening", "addr", httpServer.Addr, "port", actualPort)
		if serveErr := httpServer.Serve(listener); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
		close(errCh)
	}()

	select {
	case serveErr := <-errCh:
		return serveErr
	case <-ctx.Done():
		logger.Info("Shutting down ThinkSpace Server gracefully...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return httpServer.Shutdown(shutdownCtx)
	}
}