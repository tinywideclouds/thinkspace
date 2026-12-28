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
	"sync"
	"syscall"

	"github.com/tinywideclouds.com/thinkspace/internal/gitfs"
	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/runtime/rpc"
	rtworkbench "github.com/tinywideclouds.com/thinkspace/internal/runtime/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
	"google.golang.org/grpc"
)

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
	port := flag.Int("port", 50051, "gRPC listen port for workbench-server")
	workspaceRoot := flag.String("workspace", "/workspace", "Shared container volume root directory")
	engineType := flag.String("engine", "exec", "Git backend ('exec' or 'gogit')")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := os.MkdirAll(*workspaceRoot, 0755); err != nil {
		logger.Error("Failed creating workspace root", "path", *workspaceRoot, "error", err)
		os.Exit(1)
	}

	var backendsMu sync.Mutex
	backends := make(map[string]*rtworkbench.SpaceBackend)

	resolveBackend := func(spaceID string) (*rtworkbench.SpaceBackend, error) {
		cleanID := strings.TrimSpace(spaceID)
		if cleanID == "" || strings.ContainsAny(cleanID, `/\`) || cleanID == "." || cleanID == ".." || strings.HasPrefix(cleanID, ".") {
			return nil, fmt.Errorf("invalid space_id %q", spaceID)
		}

		backendsMu.Lock()
		defer backendsMu.Unlock()

		if existing, ok := backends[cleanID]; ok {
			return existing, nil
		}

		spaceDir := filepath.Join(*workspaceRoot, cleanID)
		sandboxDir := filepath.Join(*workspaceRoot, ".sandboxes", cleanID)
		if err := os.MkdirAll(spaceDir, 0755); err != nil {
			return nil, fmt.Errorf("creating space workbench dir %s: %w", spaceDir, err)
		}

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

		b := &rtworkbench.SpaceBackend{
			FS:        workbench.New(spaceDir),
			Versioner: composite,
			Inspector: gitwb.NewGoGitInspector(spaceDir),
			Cloner:    gitfs.CloneRepository,
			RootDir:   spaceDir,
		}
		backends[cleanID] = b
		return b, nil
	}

	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", *port))
	if err != nil {
		logger.Error("Failed listening on TCP socket", "port", *port, "error", err)
		os.Exit(1)
	}

	grpcServer := grpc.NewServer(rpc.DefaultServerOptions()...)
	wbServer := rtworkbench.NewServer(resolveBackend)
	wbServer.Register(grpcServer)

	go func() {
		<-ctx.Done()
		logger.Info("Shutting down workbench-server gracefully...")
		grpcServer.GracefulStop()
	}()

	logger.Info("workbench-server listening", "addr", lis.Addr().String(), "workspace", *workspaceRoot, "engine", *engineType)
	if serveErr := grpcServer.Serve(lis); serveErr != nil {
		logger.Error("workbench-server exited with error", "error", serveErr)
		os.Exit(1)
	}
}