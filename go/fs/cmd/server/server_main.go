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
	"sort"
	"syscall"
	"time"

	"github.com/dgraph-io/badger/v4"
	"github.com/joho/godotenv"
	"google.golang.org/genai"

	cmdconfig "github.com/tinywideclouds.com/thinkspace/cmd/config"
	"github.com/tinywideclouds.com/thinkspace/internal/api"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/gitfs"
	gitchat "github.com/tinywideclouds.com/thinkspace/internal/gitfs/chat"
	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/llm/gemini"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func main() {
	port := flag.Int("port", 8080, "Port for the ThinkSpace WebServer")
	rootName := flag.String("root", "thinkspace-root", "Root directory for the ThinkSpace repositories")
	engineType := flag.String("engine", "gogit", "State engine backend ('gogit' or 'exec')")

	useSkeleton := flag.Bool("use-skeleton", false, "DEV SHORTCUT: Seed local directories using the internal skeleton configuration")
	cleanDB := flag.Bool("clean", false, "DEV SHORTCUT: Wipe local BadgerDB graph index on startup for a fresh clean state")
	debugLLM := flag.Bool("debug-llm", false, "DEV SHORTCUT: Record full compiled ThinkBundle context to temp Markdown files on every LLM call")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, logger, *port, *rootName, *engineType, *useSkeleton, *cleanDB, *debugLLM); err != nil {
		logger.Error("Server terminated with error", "error", err)
		os.Exit(1)
	}
}

func run(
	ctx context.Context,
	logger *slog.Logger,
	port int,
	rootName string,
	engineType string,
	useSkeleton bool,
	cleanDB bool,
	debugLLM bool,
) error {
	_ = godotenv.Load()

	registry, err := config.NewDefaultRegistry()
	if err != nil {
		return fmt.Errorf("loading default embedded configurations: %w", err)
	}

	var geminiProviderCfg gemini.Config
	if err := registry.DecodeProviderConfig("gemini", &geminiProviderCfg); err != nil {
		logger.Warn("Failed to decode gemini provider config, using defaults", "error", err)
	}

	client, err := genai.NewClient(ctx, nil)
	if err != nil {
		return fmt.Errorf("initializing GenAI client: %w", err)
	}

	var modelClient llm.ModelClient = gemini.NewAdapterWithConfig(client, geminiProviderCfg)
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

	if cleanDB {
		logger.Info("🧹 Clean flag active: wiping BadgerDB graph index directory", "path", dbPath)
		if err := os.RemoveAll(dbPath); err != nil {
			logger.Warn("Failed removing existing database directory", "error", err)
		}
	}

	if err := os.MkdirAll(dbPath, 0755); err != nil {
		return fmt.Errorf("creating database directory: %w", err)
	}

	opts := badger.DefaultOptions(dbPath).WithLoggingLevel(badger.WARNING)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		return fmt.Errorf("initializing BadgerDB: %w", err)
	}
	defer func() {
		if closeErr := graphDB.Close(); closeErr != nil {
			logger.Error("Failed to close BadgerDB", "error", closeErr)
		}
	}()

	const rootMode = true
	baseEngineFactory := func(repoRoot string) workbench.Versioner {
		if engineType == "exec" {
			return gitwb.NewGoExecEngine(repoRoot, rootMode)
		}
		return gitwb.NewGoGitEngine(repoRoot, rootMode)
	}

	factory := func(workbenchRoot string) workbench.Versioner {
		return gitwb.NewCompositeVersioner(workbenchRoot, baseEngineFactory)
	}

	archiverFactory := func(chatsRoot string) thinkspace.LedgerArchiver {
		if engineType == "exec" {
			return gitchat.NewGoExecLedgerArchiver(chatsRoot)
		}
		return gitchat.NewGoGitLedgerArchiver(chatsRoot)
	}

	serviceManager := thinkspace.NewServiceManagerWithArchiver(logger, baseRoot, factory, archiverFactory, graphDB)
	serviceManager.SetInspectorFactory(func(repoRoot string) workbench.Inspector {
		return gitwb.NewGoGitInspector(repoRoot)
	})
	serviceManager.SetConfigScaffolder(func(configsDir string) {
		config.ScaffoldDefaults(logger, configsDir)
	})
	serviceManager.SetRepoCloner(gitfs.CloneRepository)

	if useSkeleton {
		cmdconfig.ApplyDevSkeleton(logger, serviceManager)
	}

	allConfigs := registry.GetAllThinkStates()
	supportedThinkStates := make([]string, 0, len(allConfigs))
	for thinkState := range allConfigs {
		supportedThinkStates = append(supportedThinkStates, thinkState)
	}
	sort.Strings(supportedThinkStates)
	appConfig := thinkspace.AppConfig{
		SupportedThinkStates: supportedThinkStates,
	}

	var fanOutCfg flows.FanOutConfig
	if err := registry.DecodeFlowConfig("fanout", &fanOutCfg); err != nil {
		logger.Warn("Failed to decode fanout config, using defaults", "error", err)
	}
	fanOutFlow := flows.NewFanOutFlow(logger, fanOutCfg)

	var digestCfg session.DigestConfig
	if err := registry.DecodeCoreConfig("digest", &digestCfg); err != nil {
		logger.Warn("Failed to decode digest config, using defaults", "error", err)
	}
	digestManager := session.NewDigestManager(logger, modelClient, digestCfg)

	turnManager := session.NewManager(logger, registry, serviceManager, modelClient, fanOutFlow, digestManager)

	mux := http.NewServeMux()

	managementAPI := api.NewManagementAPI(registry, serviceManager, appConfig)
	managementAPI.RegisterHandlers(mux)

	workbenchAPI := api.NewWorkbenchAPI(serviceManager)
	workbenchAPI.RegisterHandlers(mux)

	recipeAPI := api.NewRecipeAPI(logger, registry, serviceManager)
	recipeAPI.RegisterHandlers(mux)

	webSocketServer := api.NewServer(logger, registry, serviceManager, turnManager)
	webSocketServer.RegisterHandlers(mux)

	httpServer := &http.Server{
		Addr:              fmt.Sprintf(":%d", port),
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("🚀 ThinkSpace Server listening", "addr", httpServer.Addr)
		if serveErr := httpServer.ListenAndServe(); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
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
