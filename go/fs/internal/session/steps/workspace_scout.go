package steps

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"path/filepath"
	"sort"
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
	maxScoutFiles       = 12
	maxScoutTotalBytes  = 128 * 1024
	maxSummaryDirSample = 20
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

func isIgnoredScoutPath(rawPath string) bool {
	clean := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(rawPath)), "./")
	if clean == "" || clean == "." {
		return true
	}
	for _, seg := range strings.Split(clean, "/") {
		if seg == "" || seg == "chats" || seg == "node_modules" || seg == "vendor" || strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

func listVisibleWorkspaceFiles(ctx context.Context, wsFS workbench.WorkspaceFS) ([]workbench.TreeEntry, error) {
	if wsFS == nil {
		return nil, nil
	}
	entries, err := wsFS.ListTree(ctx)
	if err != nil {
		return nil, err
	}
	visible := make([]workbench.TreeEntry, 0, len(entries))
	for _, e := range entries {
		if e.IsDir {
			continue
		}
		clean := strings.TrimPrefix(filepath.ToSlash(e.Path), "./")
		if isIgnoredScoutPath(clean) {
			continue
		}
		e.Path = clean
		visible = append(visible, e)
	}
	sort.Slice(visible, func(i, j int) bool {
		return visible[i].Path < visible[j].Path
	})
	return visible, nil
}

func summarizeWorkspaceDirectories(visibleFiles []workbench.TreeEntry) []string {
	dirSet := make(map[string]bool)
	for _, f := range visibleFiles {
		dir := path.Dir(f.Path)
		for dir != "" && dir != "." && dir != "/" {
			dirSet[dir] = true
			dir = path.Dir(dir)
		}
	}
	dirs := make([]string, 0, len(dirSet))
	for d := range dirSet {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	if len(dirs) > maxSummaryDirSample {
		dirs = dirs[:maxSummaryDirSample]
	}
	return dirs
}

func expandScoutTargetFiles(
	ctx context.Context,
	visibleFiles []workbench.TreeEntry,
	reader workbench.FileReader,
	requestedPaths []string,
) ([]cognition.WorkbenchItem, error) {
	if len(requestedPaths) == 0 || reader == nil {
		return nil, nil
	}

	seen := make(map[string]bool)
	var candidateFiles []string
	addFile := func(slash string) {
		clean, err := workbench.SanitizeRelativePath(slash)
		if err != nil || clean == "" || isIgnoredScoutPath(clean) || seen[clean] {
			return
		}
		seen[clean] = true
		candidateFiles = append(candidateFiles, clean)
	}

	for _, raw := range requestedPaths {
		trimmed := strings.TrimSuffix(strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(raw)), "./"), "/")
		if trimmed == "" || trimmed == "." {
			for _, e := range visibleFiles {
				if !strings.HasSuffix(e.Path, "_test.go") {
					addFile(e.Path)
				}
			}
			continue
		}

		matchedPrefix := false
		for _, e := range visibleFiles {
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
	for _, filePath := range candidateFiles {
		if len(items) >= maxScoutFiles || totalBytes >= maxScoutTotalBytes {
			break
		}
		data, err := reader.ReadFile(ctx, filePath)
		if err != nil || len(data) == 0 || workbench.IsBinaryPayload(data) {
			continue
		}
		if totalBytes+len(data) > maxScoutTotalBytes && len(items) > 0 {
			break
		}
		totalBytes += len(data)
		text := string(data)
		items = append(items, cognition.WorkbenchItem{
			Path:       filePath,
			Content:    text,
			TokenCount: cognition.EstimateTextTokens(text),
		})
	}
	return items, nil
}

func resolveScoutAuditAddress(session SessionState, parent *thinkgraph.ChatAddress) *thinkgraph.ChatAddress {
	if provider, ok := session.(SystemAddressProvider); ok {
		if sysAddr := provider.GetSystemAddress(); sysAddr != nil {
			return sysAddr
		}
	}
	return &thinkgraph.ChatAddress{
		ProjectID: parent.ProjectID,
		ChatID:    parent.ChatID,
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.SystemSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixSystem),
		},
	}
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
	visibleFiles, listErr := listVisibleWorkspaceFiles(ctx, wsFS)
	if listErr == nil && len(visibleFiles) == 0 {
		return fmt.Sprintf("Workspace %q currently has no files.", address.ProjectID), nil
	}

	reader := w.service.WorkbenchReader(address)
	items, err := expandScoutTargetFiles(ctx, visibleFiles, reader, paths)
	if err != nil {
		return "", err
	}

	// Short-circuit deterministically with 0 LLM calls when explicit paths match no readable files.
	if len(paths) > 0 && len(items) == 0 {
		dirs := summarizeWorkspaceDirectories(visibleFiles)
		if len(dirs) > 0 {
			return fmt.Sprintf(
				"Requested paths %v do not exist in workspace %q. Existing directories: [%s].",
				paths,
				address.ProjectID,
				strings.Join(dirs, ", "),
			), nil
		}
		return fmt.Sprintf("Requested paths %v do not match any readable files in workspace %q.", paths, address.ProjectID), nil
	}

	tsCfg := targetSpace.Config()
	scoutPersona := tsCfg.RoleSystemPrompt("scout")
	scoutSpec := tsCfg.RoleModelSpec("scout")

	scoutBundle := w.bundleAssembler.AssembleWorkerBundle(
		ctx,
		address.ProjectID,
		targetSpace,
		scoutPersona,
		"",
		question,
		items,
	)
	scoutBundle.Rules.FormattingConstraints = ""

	// Record scout audit nodes on the canonical "system" subgraph so raw files stay off main
	// without leaving behind orphan per-call scout-<uuid> directories on disk.
	scoutAddr := resolveScoutAuditAddress(w.session, address)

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
