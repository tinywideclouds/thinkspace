package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/dgraph-io/badger/v4"
	"github.com/joho/godotenv"

	"github.com/tinywideclouds.com/thinkspace/internal/cli"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/gitfs"
	gitchat "github.com/tinywideclouds.com/thinkspace/internal/gitfs/chat"
	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/llm/gemini"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func main() {
	chatName := flag.String("chat", "unit-circle-test", "The name or ID of the exploration chat")
	engineType := flag.String("engine", "gogit", "State engine backend to use ('gogit' or 'exec')")
	spaceName := flag.String("space", "sandbox", "The think space to use")
	thinkStateName := flag.String("thinkstate", "intake", "The ThinkState configuration to load")
	debugLLM := flag.Bool("debug-llm", false, "DEV SHORTCUT: Record full compiled ThinkBundle context to temp Markdown files on every LLM call")
	flag.Parse()

	explicitThinkState := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "thinkstate" {
			explicitThinkState = true
		}
	})

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(context.Background(), logger, *spaceName, *chatName, *engineType, *thinkStateName, explicitThinkState, *debugLLM); err != nil {
		logger.Error("CLI execution failed", "error", err)
		os.Exit(1)
	}
}

func resolveOrCreateChat(
	ctx context.Context,
	serviceManager *thinkspace.ServiceManager,
	spaceName string,
	chatName string,
	thinkStateName string,
) (thinkspace.ChatMeta, bool, error) {
	if meta, err := serviceManager.GetChatMeta(spaceName, chatName); err == nil {
		return meta, false, nil
	}

	chats, err := serviceManager.ListChats(ctx, spaceName)
	if err != nil {
		return thinkspace.ChatMeta{}, false, fmt.Errorf("listing chats: %w", err)
	}
	for _, existing := range chats {
		if existing.Name == chatName {
			return existing, false, nil
		}
	}

	meta, err := serviceManager.CreateChat(ctx, spaceName, chatName)
	if err != nil {
		return thinkspace.ChatMeta{}, false, fmt.Errorf("creating initial chat: %w", err)
	}

	if err := serviceManager.UpdateChatMeta(spaceName, meta.ID, func(m *thinkspace.ChatMeta) {
		m.ActiveThinkState = thinkStateName
	}); err != nil {
		return thinkspace.ChatMeta{}, false, fmt.Errorf("persisting initial chat think state: %w", err)
	}
	meta.ActiveThinkState = thinkStateName

	return meta, true, nil
}

func run(
	ctx context.Context,
	logger *slog.Logger,
	spaceName string,
	chatName string,
	engineType string,
	thinkStateName string,
	explicitThinkState bool,
	debugLLM bool,
) error {
	_ = godotenv.Load()

	baseRegistry, err := config.NewDefaultRegistry()
	if err != nil {
		return fmt.Errorf("loading embedded default configurations: %w", err)
	}

	var geminiProviderCfg gemini.Config
	if err := baseRegistry.DecodeProviderConfig("gemini", &geminiProviderCfg); err != nil {
		logger.Warn("Failed to decode gemini provider config, using defaults", "error", err)
	}

	var modelClient llm.ModelClient
	modelClient, err = gemini.NewFromConfig(ctx, geminiProviderCfg)
	if err != nil {
		return fmt.Errorf("initializing GenAI client: %w", err)
	}
	if debugLLM {
		logger.Info("🔍 LLM debug recording enabled: compiled ThinkBundle contexts will be saved to temp files")
		modelClient = llm.NewLoggingModelClient(logger, "", modelClient)
	}

	homeDirectory, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("getting user home directory: %w", err)
	}

	baseRoot := filepath.Join(homeDirectory, "Documents", "thinkspace")
	repositoryRoot := filepath.Join(baseRoot, spaceName)
	dbPath := filepath.Join(baseRoot, ".graphdb")

	if err := os.MkdirAll(repositoryRoot, 0755); err != nil {
		return fmt.Errorf("creating thinkspace directory: %w", err)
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

	baseEngineFactory := func(repoRoot string) workbench.Versioner {
		if engineType == "exec" {
			return gitwb.NewGoExecEngine(repoRoot, true)
		}
		return gitwb.NewGoGitEngine(repoRoot, true)
	}

	engineFactory := func(workbenchRoot string) workbench.Versioner {
		return gitwb.NewCompositeVersioner(workbenchRoot, baseEngineFactory)
	}

	archiverFactory := func(chatsRoot string) thinkspace.LedgerArchiver {
		if engineType == "exec" {
			return gitchat.NewGoExecLedgerArchiver(chatsRoot)
		}
		return gitchat.NewGoGitLedgerArchiver(chatsRoot)
	}

	serviceManager := thinkspace.NewServiceManagerWithArchiver(logger, baseRoot, engineFactory, archiverFactory, graphDB)
	serviceManager.SetInspectorFactory(func(repoRoot string) workbench.Inspector {
		return gitwb.NewGoGitInspector(repoRoot)
	})
	serviceManager.SetConfigScaffolder(func(configsDir string) {
		config.ScaffoldDefaults(logger, configsDir)
	})
	serviceManager.SetRepoCloner(gitfs.CloneRepository)

	if err := serviceManager.UpdateSpaceState(spaceName, func(s *thinkspace.SpaceState) {
		if explicitThinkState || strings.TrimSpace(s.ThinkState) == "" {
			s.ThinkState = thinkStateName
		}
	}); err != nil {
		return fmt.Errorf("updating space state: %w", err)
	}

	fmt.Printf("📂 Thinkspace root: %s\n", repositoryRoot)
	if engineType == "exec" {
		fmt.Println("⚙️  Engine: Git CLI (ExecEngine with Worktrees)")
	} else {
		fmt.Println("⚙️  Engine: go-git (GoGitEngine with Local Clones)")
	}

	effectiveDefaultState := thinkStateName
	if !explicitThinkState {
		if state, stateErr := serviceManager.GetSpaceState(spaceName); stateErr == nil && state.ThinkState != "" {
			effectiveDefaultState = state.ThinkState
		}
	}

	meta, isNewChat, err := resolveOrCreateChat(ctx, serviceManager, spaceName, chatName, effectiveDefaultState)
	if err != nil {
		return err
	}

	registry, err := baseRegistry.ResolveForChat(baseRoot, spaceName, meta.ID)
	if err != nil {
		logger.Warn("Failed loading space/chat config overrides, falling back to defaults", "error", err)
		registry = baseRegistry
	}

	var promptText string
	if isNewChat {
		fmt.Printf("🌱 Creating new exploration chat: %s (ThinkState: %s)\n", meta.ID, meta.ActiveThinkState)
		promptText = "Hello! Let's explore some concepts."
		fmt.Printf("💬 Initial Prompt: %s\n", promptText)
	} else {
		fmt.Printf("📖 Resuming exploration chat: %s (Active ThinkState: %s)\n", meta.ID, meta.ActiveThinkState)

		fmt.Print("\n> ")
		reader := bufio.NewReader(os.Stdin)
		input, readErr := reader.ReadString('\n')
		if readErr != nil && (!errors.Is(readErr, io.EOF) || input == "") {
			return fmt.Errorf("reading prompt from stdin: %w", readErr)
		}
		promptText = strings.TrimSpace(input)

		if promptText == "" {
			fmt.Println("No input provided. Exiting.")
			return nil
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

	turnManager := session.NewManager(logger, registry, serviceManager, modelClient, fanOutFlow, digestManager)
	emitter := telemetry.NewSlogEmitter(logger)
	terminal := cli.NewTerminalUI()

	fmt.Println("\n🤖 Main Session Thinking...")

	if err := turnManager.RunTurn(ctx, spaceName, meta.ID, promptText, terminal, terminal, emitter); err != nil {
		return fmt.Errorf("execution turn failed: %w", err)
	}

	fmt.Println("\nDone.")
	return nil
}
