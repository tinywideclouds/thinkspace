package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/runtime/rpc"
	rtthinkstate "github.com/tinywideclouds.com/thinkspace/internal/runtime/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
	"google.golang.org/grpc"
)

func validateSegment(seg string) error {
	clean := strings.TrimSpace(seg)
	if clean == "" || strings.ContainsAny(clean, `/\`) || clean == "." || clean == ".." || strings.HasPrefix(clean, ".") {
		return fmt.Errorf("invalid identifier %q", seg)
	}
	return nil
}

func discoverMountedRepoDirs(spaceDir string) []string {
	if _, err := os.Stat(filepath.Join(spaceDir, ".git")); err == nil {
		return nil
	}
	entries, err := os.ReadDir(spaceDir)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if _, gitErr := os.Stat(filepath.Join(spaceDir, entry.Name(), ".git")); gitErr == nil {
			names = append(names, entry.Name())
		}
	}
	return names
}

func main() {
	port := flag.Int("port", 50052, "gRPC listen port for golang-plugin")
	workspaceRoot := flag.String("workspace", "/workspace", "Shared container volume root directory")
	engineType := flag.String("engine", "exec", "Git backend ('exec' or 'gogit')")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	resolveFS := func(spaceID string) (workbench.WorkspaceFS, error) {
		if err := validateSegment(spaceID); err != nil {
			return nil, err
		}
		spaceDir := filepath.Join(*workspaceRoot, strings.TrimSpace(spaceID))
		if err := os.MkdirAll(spaceDir, 0755); err != nil {
			return nil, err
		}
		return workbench.New(spaceDir), nil
	}

	resolveSandbox := func(spaceID string, sandboxID string) (workbench.CandidateSandbox, error) {
		if err := validateSegment(spaceID); err != nil {
			return nil, err
		}
		if err := validateSegment(sandboxID); err != nil {
			return nil, err
		}

		cleanSpace := strings.TrimSpace(spaceID)
		cleanSandbox := strings.TrimSpace(sandboxID)
		spaceDir := filepath.Join(*workspaceRoot, cleanSpace)
		sandboxDir := filepath.Join(*workspaceRoot, ".sandboxes", cleanSpace)

		baseFactory := func(repoRoot string) workbench.Versioner {
			if strings.EqualFold(*engineType, "gogit") {
				return gitwb.NewGoGitEngine(repoRoot, true)
			}
			return gitwb.NewGoExecEngine(repoRoot, true)
		}

		composite := gitwb.NewCompositeVersioner(spaceDir, baseFactory)
		composite.SetSandboxRoot(sandboxDir)
		for _, repoName := range discoverMountedRepoDirs(spaceDir) {
			_ = composite.MountRepo(context.Background(), workbench.RepoMount{Name: repoName})
		}
		return composite.OpenCandidateSandbox("main", cleanSandbox)
	}

	capabilities := rtthinkstate.Capabilities{
		Name:                     "golang",
		Extensions:               []string{".go", ".mod", ".sum"},
		MarkerFiles:              []string{"go.mod", "go.work"},
		DefaultPatchFormat:       thinkstate.PatchFormatASTJSON,
		ChallengeFileSuffix:      "_adversarial_test.go",
		SupportsInitialize:       true,
		SupportsMapbook:          true,
		SupportsEnrichBundle:     true,
		SupportsApplyPatch:       true,
		SupportsProjectCandidate: true,
		SupportsPublicSurface:    true,
		SupportsVerify:           true,
		SupportsChallenge:        true,
	}

	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", *port))
	if err != nil {
		logger.Error("Failed listening on TCP socket", "port", *port, "error", err)
		os.Exit(1)
	}

	grpcServer := grpc.NewServer(rpc.DefaultServerOptions()...)
	tsServer := rtthinkstate.NewServer(
		func(cfg thinkstate.Config) thinkstate.ThinkState {
			return golang.New(cfg)
		},
		capabilities,
		rtthinkstate.WorkbenchTargetResolver{
			ResolveFS:      resolveFS,
			ResolveSandbox: resolveSandbox,
		},
	)
	tsServer.Register(grpcServer)

	go func() {
		<-ctx.Done()
		logger.Info("Shutting down golang-plugin gracefully...")
		grpcServer.GracefulStop()
	}()

	logger.Info("golang-plugin listening", "addr", lis.Addr().String(), "workspace", *workspaceRoot)
	if serveErr := grpcServer.Serve(lis); serveErr != nil {
		logger.Error("golang-plugin exited with error", "error", serveErr)
		os.Exit(1)
	}
}