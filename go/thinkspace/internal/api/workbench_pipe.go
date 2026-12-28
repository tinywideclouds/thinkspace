package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/tinywideclouds.com/content/llmcontent/pkg/llmcontent"
	"github.com/tinywideclouds.com/fileindex/pkg/fileindex"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// ContentSnapshotter is satisfied by *llmcontent.Service.
type ContentSnapshotter interface {
	PrepareSnapshot(ctx context.Context, rawURI string) (llmcontent.Snapshot, error)
}

// GraphEventBroadcaster is satisfied by *api.Server so deterministic pipe turns live-stream to active WS clients.
type GraphEventBroadcaster interface {
	BroadcastGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node)
}

type PipeWorkbenchRequest struct {
	URI        string `json:"uri"`                  // Required: e.g. "wiki://en/Epic_of_Gilgamesh" or "gutenberg://84#letter-1"
	Command    string `json:"command,omitempty"`    // Optional raw bang expression for audit display, e.g. "!w epic_of_gilgamesh | wb"
	SourceRoot string `json:"sourceRoot,omitempty"` // Optional SourceRoot (defaults to chat's bound root or "main")
	Path       string `json:"path,omitempty"`       // Optional destination path override inside SourceRoot
	ChatID     string `json:"chatId,omitempty"`     // Optional chat ID to record a deterministic pipe turn
	RecordTurn *bool  `json:"recordTurn,omitempty"` // Defaults to true when ChatID is non-empty
}

type PipeWorkbenchResponse struct {
	SpaceID       string                  `json:"spaceId"`
	SourceRoot    string                  `json:"sourceRoot"`
	Path          string                  `json:"path"`
	FSURI         string                  `json:"fsUri"`
	SourceURI     string                  `json:"sourceUri"`
	SourceURL     string                  `json:"sourceUrl"`
	Title         string                  `json:"title"`
	RevisionID    string                  `json:"revisionId,omitempty"`
	AccessedAt    string                  `json:"accessedAt"`
	ContentSHA256 string                  `json:"contentSha256"`
	CommitSHA     string                  `json:"commitSha,omitempty"`
	TokenCount    int                     `json:"tokenCount"`
	Truncated     bool                    `json:"truncated,omitempty"`
	OutboundLinks int                     `json:"outboundLinks"`
	RelatedLocal  []fileindex.RelatedFile `json:"relatedLocal,omitempty"`
	TurnEventID   string                  `json:"turnEventId,omitempty"`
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
	var req PipeWorkbenchRequest
	if err := json.Unmarshal(rawBody, &req); err != nil {
		http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.URI) == "" {
		http.Error(w, "uri is required", http.StatusBadRequest)
		return
	}

	chatID := strings.TrimSpace(req.ChatID)
	if chatID != "" && (!isValidPathSegment(chatID) || chatID == thinkspace.ConfigsLocation || strings.HasPrefix(chatID, ".")) {
		http.Error(w, "Invalid chatId", http.StatusBadRequest)
		return
	}

	// Resolve target SourceRoot (explicit req.SourceRoot -> chat's bound root -> "main")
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

	snap, err := wb.snapshotter.PrepareSnapshot(r.Context(), req.URI)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}

	destRelPath := strings.TrimSpace(req.Path)
	if destRelPath == "" {
		destRelPath = snap.SuggestedPath
	}
	cleanPath, err := workbench.SanitizeRelativePath(destRelPath)
	if err != nil {
		http.Error(w, fmt.Sprintf("invalid destination path %q: %v", destRelPath, err), http.StatusBadRequest)
		return
	}

	if err := svc.WorkspaceFS(spaceID).WriteFile(r.Context(), cleanPath, []byte(snap.Markdown)); err != nil {
		http.Error(w, fmt.Sprintf("writing snapshot to workbench: %v", err), http.StatusInternalServerError)
		return
	}

	// Immediately index into fileindex in O(1) so RelatedWorkbenchFiles and !f see it right away
	wb.manager.NotifyFileUpserted(spaceID, normRoot, cleanPath, []byte(snap.Markdown))

	// Record a Git checkpoint on the root's base branch when a Versioner is present
	var commitSHA string
	checkpointAddr := &thinkgraph.ChatAddress{ProjectID: spaceID, ChatID: chatID}
	if sha, cpErr := svc.Checkpoint(r.Context(), checkpointAddr, fmt.Sprintf("pipe %s -> %s", snap.URI, cleanPath)); cpErr == nil {
		commitSHA = sha
	}

	fsURI, _ := workbench.FormatFSURI(normRoot, cleanPath)
	related := wb.manager.RelatedWorkbenchFiles(r.Context(), spaceID, path.Join(normRoot, cleanPath), 6)

	var turnEventID string
	shouldRecordTurn := chatID != "" && (req.RecordTurn == nil || *req.RecordTurn)
	if shouldRecordTurn && svc.Dispatcher() != nil {
		turnEventID = wb.appendDeterministicPipeTurn(r.Context(), svc, spaceID, normRoot, chatID, chatMeta, hasChatMeta, req.Command, cleanPath, fsURI, commitSHA, snap, related)
	}

	resp := PipeWorkbenchResponse{
		SpaceID:       spaceID,
		SourceRoot:    normRoot,
		Path:          cleanPath,
		FSURI:         fsURI,
		SourceURI:     snap.URI,
		SourceURL:     snap.SourceURL,
		Title:         snap.Title,
		RevisionID:    snap.RevisionID,
		AccessedAt:    snap.AccessedAt.UTC().Format("2006-01-02T15:04:05Z07:00"),
		ContentSHA256: snap.ContentSHA256,
		CommitSHA:     commitSHA,
		TokenCount:    snap.TokenCount,
		Truncated:     snap.Truncated,
		OutboundLinks: len(snap.Links),
		RelatedLocal:  related,
		TurnEventID:   turnEventID,
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(resp)
}

func (wb *WorkbenchAPI) appendDeterministicPipeTurn(
	ctx context.Context,
	svc *thinkspace.Service,
	spaceID string,
	rootID string,
	chatID string,
	chatMeta thinkspace.ChatMeta,
	hasChatMeta bool,
	rawCommand string,
	cleanPath string,
	fsURI string,
	commitSHA string,
	snap llmcontent.Snapshot,
	related []fileindex.RelatedFile,
) string {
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
	ev.GraphID = graphID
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