package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/content/llmcontent/pkg/llmcontent"
	"github.com/tinywideclouds.com/fileindex/pkg/fileindex"
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// ContentSnapshotter is satisfied by *llmcontent.Service.
type ContentSnapshotter interface {
	PrepareSnapshot(ctx context.Context, rawURI string) (llmcontent.Snapshot, error)
}

// GraphEventBroadcaster is satisfied by *api.Server so deterministic REST turns live-stream to active WS clients.
type GraphEventBroadcaster interface {
	BroadcastGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node)
}

func (wb *WorkbenchAPI) SetContentSnapshotter(s ContentSnapshotter) {
	if wb != nil {
		wb.snapshotter = s
	}
}

func (wb *WorkbenchAPI) SetGraphBroadcaster(b GraphEventBroadcaster) {
	if wb != nil {
		wb.broadcaster = b
	}
}

func (wb *WorkbenchAPI) handlePipeToWorkbench(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	if !isValidPathSegment(spaceID) {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
		return
	}
	if wb == nil || wb.manager == nil {
		http.Error(w, "Service manager is not initialized", http.StatusInternalServerError)
		return
	}
	if wb.snapshotter == nil {
		http.Error(w, "LLM content snapshot service is not configured", http.StatusServiceUnavailable)
		return
	}

	rawBody, err := readRequestBody(r)
	if err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	req, err := facade.UnmarshalRESTPipeWorkbenchRequest(rawBody)
	if err != nil {
		http.Error(w, "Invalid PipeWorkbenchRequest payload", http.StatusBadRequest)
		return
	}
	rawURI := strings.TrimSpace(req.URI)
	if rawURI == "" {
		http.Error(w, "uri is required", http.StatusBadRequest)
		return
	}

	chatID := strings.TrimSpace(req.ChatID)
	if chatID != "" && (!isValidPathSegment(chatID) || chatID == thinkspace.ConfigsLocation || strings.HasPrefix(chatID, ".")) {
		http.Error(w, "Invalid chatId", http.StatusBadRequest)
		return
	}

	var explicitDestPath string
	if strings.TrimSpace(req.Path) != "" {
		cleanReqPath, sanitizeErr := workbench.SanitizeRelativePath(strings.TrimSpace(req.Path))
		if sanitizeErr != nil {
			http.Error(w, fmt.Sprintf("invalid destination path %q: %v", req.Path, sanitizeErr), http.StatusBadRequest)
			return
		}
		explicitDestPath = cleanReqPath
	}

	targetRoot := strings.TrimSpace(req.SourceRoot)
	var chatMeta thinkspace.ChatMeta
	hasChatMeta := false
	if chatID != "" {
		if m, metaErr := wb.manager.GetChatMeta(spaceID, chatID); metaErr == nil {
			chatMeta = m
			hasChatMeta = true
			if targetRoot == "" {
				targetRoot = m.EffectiveSourceRoot()
			}
		}
	}
	normRoot := thinkspace.NormalizeSourceRootID(targetRoot)
	if !isValidPathSegment(normRoot) || normRoot == "chats" || strings.HasPrefix(normRoot, ".") {
		http.Error(w, "Invalid sourceRoot", http.StatusBadRequest)
		return
	}

	svc := wb.manager.GetServiceForRoot(spaceID, normRoot)
	if svc == nil {
		http.Error(w, "Workbench service unavailable for space/root", http.StatusBadRequest)
		return
	}

	shouldRecordTurn := chatID != "" && (req.RecordTurn == nil || *req.RecordTurn) && svc.Dispatcher() != nil
	var chatAddr *thinkgraph.ChatAddress
	var promptID uuid.UUID

	if shouldRecordTurn {
		chatAddr = wb.resolvePipeChatAddress(r.Context(), svc, spaceID, chatID, chatMeta, hasChatMeta)
		if trimmedRetry := strings.TrimSpace(req.RetryEventID); trimmedRetry != "" {
			if parsedID, parseErr := uuid.Parse(trimmedRetry); parseErr == nil {
				promptID = parsedID
				wb.patchPipePromptDeliveryStatus(r.Context(), svc, chatAddr, promptID, "", "")
			}
		}
		if promptID == uuid.Nil() {
			promptID = wb.appendPipeUserPrompt(r.Context(), svc, chatAddr, normRoot, rawURI, req.Command, explicitDestPath)
		}
	}

	failPipe := func(status int, cause error) {
		if shouldRecordTurn && chatAddr != nil && promptID != uuid.Nil() {
			wb.patchPipePromptDeliveryStatus(r.Context(), svc, chatAddr, promptID, "failed", cause.Error())
		}
		http.Error(w, cause.Error(), status)
	}

	snap, err := wb.snapshotter.PrepareSnapshot(r.Context(), rawURI)
	if err != nil {
		failPipe(http.StatusBadGateway, err)
		return
	}

	cleanPath := explicitDestPath
	if cleanPath == "" {
		sanitizedSuggested, sanitizeErr := workbench.SanitizeRelativePath(snap.SuggestedPath)
		if sanitizeErr != nil {
			failPipe(http.StatusBadRequest, fmt.Errorf("invalid destination path %q: %w", snap.SuggestedPath, sanitizeErr))
			return
		}
		cleanPath = sanitizedSuggested
	}

	if err := svc.WorkspaceFS(spaceID).WriteFile(r.Context(), cleanPath, []byte(snap.Markdown)); err != nil {
		failPipe(http.StatusInternalServerError, fmt.Errorf("writing snapshot to workbench: %w", err))
		return
	}

	wb.manager.NotifyFileUpserted(spaceID, normRoot, cleanPath, []byte(snap.Markdown))

	var commitSHA string
	checkpointAddr := &thinkgraph.ChatAddress{ProjectID: spaceID, ChatID: chatID}
	if sha, cpErr := svc.Checkpoint(r.Context(), checkpointAddr, fmt.Sprintf("pipe %s -> %s", snap.URI, cleanPath)); cpErr == nil {
		commitSHA = sha
	}

	fsURI, _ := workbench.FormatFSURI(normRoot, cleanPath)
	related := wb.manager.RelatedWorkbenchFiles(r.Context(), spaceID, path.Join(normRoot, cleanPath), 6)

	var turnEventID string
	if shouldRecordTurn && chatAddr != nil {
		if promptID != uuid.Nil() && explicitDestPath == "" {
			wb.patchPipePromptTargetPath(r.Context(), svc, chatAddr, promptID, cleanPath)
		}
		turnEventID = wb.appendPipeOutcomeEvent(
			r.Context(),
			svc,
			chatAddr,
			promptID,
			normRoot,
			req.Command,
			cleanPath,
			fsURI,
			commitSHA,
			snap,
			related,
		)
	}

	var promptIDStr string
	if promptID != uuid.Nil() {
		promptIDStr = promptID.String()
	}

	payload, err := facade.MarshalRESTPipeWorkbenchResponse(facade.PipeWorkbenchOutput{
		SpaceID:       spaceID,
		SourceRoot:    normRoot,
		Path:          cleanPath,
		FSURI:         fsURI,
		SourceURI:     snap.URI,
		SourceURL:     snap.SourceURL,
		Title:         snap.Title,
		RevisionID:    snap.RevisionID,
		AccessedAt:    snap.AccessedAt.UTC().Format(time.RFC3339),
		ContentSHA256: snap.ContentSHA256,
		CommitSHA:     commitSHA,
		TokenCount:    snap.TokenCount,
		Truncated:     snap.Truncated,
		OutboundLinks: len(snap.Links),
		RelatedLocal:  related,
		PromptEventID: promptIDStr,
		TurnEventID:   turnEventID,
	})
	if err != nil {
		http.Error(w, "Failed encoding pipe response", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusCreated, payload)
}

func (wb *WorkbenchAPI) resolvePipeChatAddress(
	ctx context.Context,
	svc *thinkspace.Service,
	spaceID string,
	chatID string,
	chatMeta thinkspace.ChatMeta,
	hasChatMeta bool,
) *thinkgraph.ChatAddress {
	activeBranch := thinkgraph.MainSubGraphName
	var graphID thinkgraph.GraphID

	if hasChatMeta {
		if chatMeta.ActiveBranch != "" {
			activeBranch = chatMeta.ActiveBranch
		}
		if rawGID, ok := chatMeta.BranchGraphIDs[activeBranch]; ok && strings.TrimSpace(rawGID) != "" {
			if parsed, err := thinkgraph.ParseGraphID(rawGID); err == nil {
				graphID = parsed
			}
		}
	}
	if graphID.IsZero() {
		graphID = thinkgraph.NewGraphID(thinkgraph.PrefixChat)
		if hasChatMeta {
			_ = wb.manager.UpdateChatMeta(spaceID, chatID, func(m *thinkspace.ChatMeta) {
				if m.BranchGraphIDs == nil {
					m.BranchGraphIDs = make(map[string]string)
				}
				if m.BranchGraphIDs[activeBranch] == "" {
					m.BranchGraphIDs[activeBranch] = graphID.String()
				} else if existing, err := thinkgraph.ParseGraphID(m.BranchGraphIDs[activeBranch]); err == nil {
					graphID = existing
				}
			})
		}
	}

	addr := &thinkgraph.ChatAddress{
		ProjectID: spaceID,
		ChatID:    chatID,
		SubGraph: thinkgraph.SubGraph{
			Name:    activeBranch,
			GraphID: graphID,
		},
	}
	_ = svc.SyncGraphContext(ctx, addr)
	return addr
}

func formatPipePromptContent(rawCommand, rawURI, destPath string) string {
	cmd := strings.TrimSpace(rawCommand)
	if cmd != "" {
		if destPath != "" && !strings.Contains(cmd, destPath) {
			return fmt.Sprintf("%s → %s", cmd, destPath)
		}
		return cmd
	}
	if destPath != "" {
		return fmt.Sprintf("Pipe %s → %s", rawURI, destPath)
	}
	return fmt.Sprintf("Pipe %s to workbench", rawURI)
}

func (wb *WorkbenchAPI) appendPipeUserPrompt(
	ctx context.Context,
	svc *thinkspace.Service,
	addr *thinkgraph.ChatAddress,
	rootID string,
	rawURI string,
	rawCommand string,
	destPath string,
) uuid.UUID {
	promptText := formatPipePromptContent(rawCommand, rawURI, destPath)
	ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, promptText)
	ev.GraphID = addr.GraphID
	ev.Metadata["action"] = "workbench_pipe"
	ev.Metadata["source_uri"] = rawURI
	ev.Metadata["target_root"] = rootID
	if destPath != "" {
		ev.Metadata["target_path"] = destPath
	}
	if strings.TrimSpace(rawCommand) != "" {
		ev.Metadata["command"] = strings.TrimSpace(rawCommand)
	}

	if err := svc.Dispatcher().AppendEvent(ctx, addr, ev); err != nil {
		return uuid.Nil()
	}
	if wb.broadcaster != nil {
		wb.broadcaster.BroadcastGraphEvent(addr, thinkgraph.Node{Event: ev})
	}
	return ev.ID
}

func (wb *WorkbenchAPI) patchPipePromptDeliveryStatus(
	ctx context.Context,
	svc *thinkspace.Service,
	addr *thinkgraph.ChatAddress,
	promptID uuid.UUID,
	status string,
	errMsg string,
) {
	mut := thinkgraph.MetadataMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  promptID,
			Type:      thinkgraph.MutationMetadata,
			Timestamp: time.Now().UTC(),
		},
		Metadata: map[string]string{
			"delivery_status": status,
			"delivery_error":  strings.TrimSpace(errMsg),
		},
	}
	if err := svc.SaveMutation(ctx, addr, mut); err == nil && wb.broadcaster != nil && svc.Graph() != nil {
		if updated, getErr := svc.Graph().GetNodes(ctx, addr, []string{promptID.String()}); getErr == nil && len(updated) > 0 {
			wb.broadcaster.BroadcastGraphEvent(addr, updated[0])
		}
	}
}

func (wb *WorkbenchAPI) patchPipePromptTargetPath(
	ctx context.Context,
	svc *thinkspace.Service,
	addr *thinkgraph.ChatAddress,
	promptID uuid.UUID,
	cleanPath string,
) {
	mut := thinkgraph.MetadataMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  promptID,
			Type:      thinkgraph.MutationMetadata,
			Timestamp: time.Now().UTC(),
		},
		Metadata: map[string]string{
			"target_path": cleanPath,
		},
	}
	_ = svc.SaveMutation(ctx, addr, mut)
}

func (wb *WorkbenchAPI) appendPipeOutcomeEvent(
	ctx context.Context,
	svc *thinkspace.Service,
	addr *thinkgraph.ChatAddress,
	promptID uuid.UUID,
	rootID string,
	rawCommand string,
	cleanPath string,
	fsURI string,
	commitSHA string,
	snap llmcontent.Snapshot,
	related []fileindex.RelatedFile,
) string {
	var msg strings.Builder
	fmt.Fprintf(&msg, "Piped **%s** (`%s`) to workbench at `%s` (~%d tokens", snap.Title, snap.URI, cleanPath, snap.TokenCount)
	if snap.RevisionID != "" {
		fmt.Fprintf(&msg, ", rev `%s`", snap.RevisionID)
	}
	msg.WriteString(").")
	if len(related) > 0 {
		names := make([]string, 0, len(related))
		for _, rel := range related {
			names = append(names, fmt.Sprintf("`%s`", strings.TrimPrefix(rel.Path, rootID+"/")))
		}
		fmt.Fprintf(&msg, " Connected in workbench: %s.", strings.Join(names, ", "))
	}

	ev := thinkgraph.NewEvent(thinkgraph.EventFileUpdate, msg.String())
	ev.GraphID = addr.GraphID
	if promptID != uuid.Nil() {
		ev.Edges = map[string]string{
			"parent_id": promptID.String(),
		}
	}
	ev.Metadata["action"] = "workbench_pipe"
	ev.Metadata["source_uri"] = snap.URI
	ev.Metadata["source_url"] = snap.SourceURL
	ev.Metadata["target_root"] = rootID
	ev.Metadata["target_path"] = cleanPath
	ev.Metadata["fs_uri"] = fsURI
	ev.Metadata["tokens"] = strconv.Itoa(snap.TokenCount)
	ev.Metadata["content_sha256"] = snap.ContentSHA256
	if snap.RevisionID != "" {
		ev.Metadata["revision_id"] = snap.RevisionID
	}
	if commitSHA != "" {
		ev.Metadata["commit_sha"] = commitSHA
	}
	if strings.TrimSpace(rawCommand) != "" {
		ev.Metadata["command"] = strings.TrimSpace(rawCommand)
	}
	payloadBytes, _ := json.Marshal(thinkspace.FileUpdate{
		Path:   cleanPath,
		Action: "pipe",
	})
	ev.Data = payloadBytes

	if err := svc.Dispatcher().AppendEvent(ctx, addr, ev); err != nil {
		return ""
	}
	if wb.broadcaster != nil {
		wb.broadcaster.BroadcastGraphEvent(addr, thinkgraph.Node{Event: ev})
	}
	return ev.ID.String()
}