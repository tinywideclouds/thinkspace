package steps

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

const (
	maxScoutFiles      = 12
	maxScoutTotalBytes = 128 * 1024
)

type workspaceScout struct {
	logger          *slog.Logger
	session         SessionState
	baseRegistry    *config.Registry
	effectiveReg    *config.Registry
	service         *thinkspace.Service
	bundleAssembler *bundle.BundleAssembler
	turnExecutor    *turn.TurnExecutor
	catalystNodeID  uuid.UUID
}

func expandScoutTargetFiles(
	ctx context.Context,
	wsFS workbench.WorkspaceFS,
	reader workbench.FileReader,
	requestedPaths []string,
) ([]cognition.WorkbenchItem, error) {
	if len(requestedPaths) == 0 || reader == nil {
		return nil, nil
	}

	var treeEntries []workbench.TreeEntry
	if wsFS != nil {
		treeEntries, _ = wsFS.ListTree(ctx)
	}

	seen := make(map[string]bool)
	var candidateFiles []string
	addFile := func(slash string) {
		clean, err := workbench.SanitizeRelativePath(slash)
		if err != nil || clean == "" || seen[clean] {
			return
		}
		seen[clean] = true
		candidateFiles = append(candidateFiles, clean)
	}

	for _, raw := range requestedPaths {
		trimmed := strings.TrimSuffix(filepath.ToSlash(strings.TrimSpace(raw)), "/")
		if trimmed == "" || trimmed == "." {
			for _, e := range treeEntries {
				if !e.IsDir && !strings.HasSuffix(e.Path, "_test.go") {
					addFile(e.Path)
				}
			}
			continue
		}

		matchedPrefix := false
		for _, e := range treeEntries {
			if e.IsDir {
				continue
			}
			if e.Path == trimmed {
				addFile(e.Path)
				matchedPrefix = true
			} else if strings.HasPrefix(e.Path, trimmed+"/") && !strings.HasSuffix(e.Path, "_test.go") {
				addFile(e.Path)
				matchedPrefix = true
			}
		}
		if !matchedPrefix {
			addFile(trimmed)
		}
	}

	var items []cognition.WorkbenchItem
	totalBytes := 0
	for _, path := range candidateFiles {
		if len(items) >= maxScoutFiles || totalBytes >= maxScoutTotalBytes {
			break
		}
		data, err := reader.ReadFile(ctx, path)
		if err != nil || len(data) == 0 {
			continue
		}
		if totalBytes+len(data) > maxScoutTotalBytes && len(items) > 0 {
			break
		}
		totalBytes += len(data)
		items = append(items, cognition.WorkbenchItem{
			Path:       path,
			Content:    string(data),
			TokenCount: (len(data) + 3) / 4,
		})
	}
	return items, nil
}

func workspaceHasAnyFile(ctx context.Context, wsFS workbench.WorkspaceFS) bool {
	if wsFS == nil {
		return false
	}
	entries, err := wsFS.ListTree(ctx)
	if err != nil {
		return true
	}
	for _, e := range entries {
		if e.IsDir {
			continue
		}
		clean := strings.TrimPrefix(filepath.ToSlash(e.Path), "./")
		if clean == "" || strings.HasPrefix(clean, ".") || strings.HasPrefix(clean, "chats/") {
			continue
		}
		return true
	}
	return false
}

func (w *workspaceScout) InspectWorkspace(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	requestedThinkState string,
	question string,
	paths []string,
	emitter telemetry.Emitter,
) (string, error) {
	if w.service == nil || w.bundleAssembler == nil || w.turnExecutor == nil {
		return "", fmt.Errorf("workspace scout dependencies are not initialized")
	}
	if address == nil {
		return "", fmt.Errorf("chat address is nil")
	}

	reg := w.effectiveReg
	if reg == nil {
		reg = bundle.ResolveEffectiveRegistry(w.baseRegistry, w.service, address)
	}
	if reg == nil {
		return "", fmt.Errorf("configuration registry is nil")
	}

	defaultTS := ""
	if w.session != nil {
		defaultTS = w.session.ActiveThinkState()
	}
	mounts := resolveSessionRepoMounts(w.session)

	resolvedTSName, targetSpace, prov, domErr := ResolveTaskDomain(reg, defaultTS, mounts, flows.SubAgentTask{
		AgentID:     "scout",
		ThinkState:  strings.TrimSpace(requestedThinkState),
		TargetFiles: paths,
	})
	if domErr != nil {
		return "", domErr
	}

	wsFS := w.service.WorkspaceFS(address.ProjectID)
	if !workspaceHasAnyFile(ctx, wsFS) {
		return fmt.Sprintf("Workspace %q currently has no files.", address.ProjectID), nil
	}

	reader := w.service.WorkbenchReader(address)
	items, err := expandScoutTargetFiles(ctx, wsFS, reader, paths)
	if err != nil {
		return "", err
	}

	tsCfg := targetSpace.Config()
	scoutPersona := tsCfg.RoleSystemPrompt("scout")
	scoutSpec := tsCfg.RoleModelSpec("scout")

	var digestNote string
	if len(paths) > 0 && len(items) == 0 {
		digestNote = fmt.Sprintf("Requested paths %v did not match any readable files in workspace %q.", paths, address.ProjectID)
	}

	scoutBundle := w.bundleAssembler.AssembleWorkerBundle(
		ctx,
		address.ProjectID,
		targetSpace,
		scoutPersona,
		digestNote,
		question,
		items,
	)
	scoutBundle.Rules.FormattingConstraints = ""

	// Record scout execution on an isolated system subgraph so raw inspected files never enter main
	scoutGraphID := uuid.NewV7()
	scoutAddr := &thinkgraph.ChatAddress{
		ProjectID: address.ProjectID,
		ChatID:    address.ChatID,
		SubGraph: thinkgraph.SubGraph{
			Name:    "scout-" + scoutGraphID.String(),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixSystem, UUID: scoutGraphID},
		},
	}
	defer func() {
		if w.session != nil {
			w.session.EvictSubGraph(scoutAddr.SubGraph.Name)
		}
	}()

	nodeID := uuid.NewV7()
	scoutCtx := turn.WithRecipeMeta(ctx, cognition.RecipeTurnMeta{
		TargetNodeID:   nodeID,
		CatalystNodeID: w.catalystNodeID,
		SubGraphName:   scoutAddr.SubGraph.Name,
		Role:           "scout",
		ModelFamily:    scoutSpec.Family,
		Model:          scoutSpec.Name,
		Thinking:       scoutSpec.Thinking,
		ThinkState:     resolvedTSName,
		ConfigScope:    string(prov.Scope),
		ConfigRawYAML:  prov.RawYAML,
	})

	mux := turn.NewStreamMultiplexer(nil, false)
	if _, execErr := w.turnExecutor.Execute(
		scoutCtx,
		scoutAddr,
		nodeID,
		w.catalystNodeID,
		scoutSpec,
		false,
		targetSpace,
		scoutBundle,
		tools.NewRegistry(),
		mux,
		nil,
		emitter,
	); execErr != nil {
		return "", fmt.Errorf("scout execution failed: %w", execErr)
	}

	reply := strings.TrimSpace(mux.Text())
	if reply == "" {
		return "No findings returned from workspace inspection.", nil
	}
	return reply, nil
}
