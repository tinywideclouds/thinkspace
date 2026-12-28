package api

import (
	"net/http"
	"slices"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// WorkbenchAPI provides multi-root SourceRoot management and read-only inspection endpoints
// for workbench status, directory trees, file snapshots, and on-demand candidate diffs.
type WorkbenchAPI struct {
	manager     *thinkspace.ServiceManager
	snapshotter ContentSnapshotter
	broadcaster GraphEventBroadcaster
}

func NewWorkbenchAPI(manager *thinkspace.ServiceManager) *WorkbenchAPI {
	return &WorkbenchAPI{
		manager: manager,
	}
}

func (wb *WorkbenchAPI) RegisterHandlers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/spaces/{space_id}/workbench/roots", wb.handleListRoots)
	mux.HandleFunc("POST /api/spaces/{space_id}/workbench/roots", wb.handleCreateOrCloneRoot)
	mux.HandleFunc("PATCH /api/spaces/{space_id}/workbench/roots/{root_id}", wb.handleUpdateRoot)

	mux.HandleFunc("GET /api/spaces/{space_id}/workbench/status", wb.handleGetStatus)
	mux.HandleFunc("GET /api/spaces/{space_id}/workbench/tree", wb.handleGetTree)
	mux.HandleFunc("GET /api/spaces/{space_id}/workbench/file", wb.handleGetFile)
	mux.HandleFunc("GET /api/spaces/{space_id}/workbench/diff", wb.handleGetCandidateDiff)
	mux.HandleFunc("POST /api/spaces/{space_id}/workbench/pipe", wb.handlePipeToWorkbench)
}

func resolveQueryRootID(r *http.Request) (string, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get("root"))
	if raw == "" {
		raw = strings.TrimSpace(r.URL.Query().Get("source_root"))
	}
	norm := thinkspace.NormalizeSourceRootID(raw)
	if !isValidPathSegment(norm) || norm == "chats" || strings.HasPrefix(norm, ".") {
		return "", false
	}
	return norm, true
}

func (wb *WorkbenchAPI) resolveExplorerRootAndBaseBranch(
	w http.ResponseWriter,
	r *http.Request,
) (*thinkspace.ServiceManager, string, string, string, bool) {
	spaceID := r.PathValue("space_id")
	if !isValidPathSegment(spaceID) {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
		return nil, "", "", "", false
	}
	if wb.manager == nil {
		http.Error(w, "Service manager is not initialized", http.StatusInternalServerError)
		return nil, "", "", "", false
	}
	rootID, ok := resolveQueryRootID(r)
	if !ok {
		http.Error(w, "Invalid root query parameter", http.StatusBadRequest)
		return nil, "", "", "", false
	}
	if wb.manager.WorkbenchExplorerForRoot(spaceID, rootID) == nil {
		http.Error(w, "Invalid space_id or root", http.StatusBadRequest)
		return nil, "", "", "", false
	}

	baseBranch := strings.TrimSpace(r.URL.Query().Get("base_branch"))
	if baseBranch == "" {
		baseBranch = wb.baseBranchForRoot(spaceID, rootID)
	}
	return wb.manager, spaceID, rootID, baseBranch, true
}

func (wb *WorkbenchAPI) baseBranchForRoot(spaceID string, rootID string) string {
	if wb.manager != nil {
		if svc := wb.manager.GetServiceForRoot(spaceID, rootID); svc != nil {
			if branch := strings.TrimSpace(svc.DefaultBranch()); branch != "" {
				return branch
			}
		}
		if state, err := wb.manager.GetSpaceState(spaceID); err == nil {
			if branch := strings.TrimSpace(state.EffectiveRoot(rootID).DefaultBranch); branch != "" {
				return branch
			}
		}
	}
	return "main"
}

func (wb *WorkbenchAPI) handleListRoots(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	if !isValidPathSegment(spaceID) {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
		return
	}
	if wb.manager == nil {
		http.Error(w, "Service manager is not initialized", http.StatusInternalServerError)
		return
	}

	roots, err := wb.manager.ListRoots(spaceID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	data, err := facade.MarshalRESTSourceRootList(roots)
	if err != nil {
		http.Error(w, "Failed to encode workbench roots", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (wb *WorkbenchAPI) handleCreateOrCloneRoot(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	if !isValidPathSegment(spaceID) {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
		return
	}
	if wb.manager == nil {
		http.Error(w, "Service manager is not initialized", http.StatusInternalServerError)
		return
	}

	body, err := readRequestBody(r)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}
	incoming, err := facade.UnmarshalRESTSourceRoot(body)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}

	created, err := wb.manager.CreateOrCloneRoot(r.Context(), spaceID, incoming)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	data, err := facade.MarshalRESTSourceRoot(created)
	if err != nil {
		http.Error(w, "Failed to encode created source root", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusCreated, data)
}

func (wb *WorkbenchAPI) handleUpdateRoot(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	rootID := strings.TrimSpace(r.PathValue("root_id"))
	if !isValidPathSegment(spaceID) || !isValidPathSegment(rootID) || rootID == "chats" || strings.HasPrefix(rootID, ".") {
		http.Error(w, "Invalid space_id or root_id", http.StatusBadRequest)
		return
	}
	if wb.manager == nil {
		http.Error(w, "Service manager is not initialized", http.StatusInternalServerError)
		return
	}

	body, err := readRequestBody(r)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}
	patch, err := facade.UnmarshalRESTUpdateSourceRootRequest(body)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}

	updated, err := wb.manager.UpdateRoot(spaceID, rootID, func(cur *thinkspace.SourceRoot) {
		if patch.Name != nil {
			cur.Name = strings.TrimSpace(*patch.Name)
		}
		if patch.Runtime != thinkstate.RuntimeUnspecified {
			cur.Runtime = patch.Runtime
		}
		if patch.DefaultBranch != nil {
			cur.DefaultBranch = strings.TrimSpace(*patch.DefaultBranch)
		}
		if patch.ReplaceThinkStates {
			cur.ThinkStates = slices.Clone(patch.ThinkStates)
		} else if len(patch.ThinkStates) > 0 {
			for _, ts := range patch.ThinkStates {
				trimmed := strings.TrimSpace(ts)
				if trimmed != "" && !slices.Contains(cur.ThinkStates, trimmed) {
					cur.ThinkStates = append(cur.ThinkStates, trimmed)
				}
			}
		}
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	data, err := facade.MarshalRESTSourceRoot(updated)
	if err != nil {
		http.Error(w, "Failed to encode updated source root", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (wb *WorkbenchAPI) handleGetStatus(w http.ResponseWriter, r *http.Request) {
	mgr, spaceID, rootID, baseBranch, ok := wb.resolveExplorerRootAndBaseBranch(w, r)
	if !ok {
		return
	}

	status, err := mgr.WorkbenchExplorerForRoot(spaceID, rootID).Status(r.Context(), baseBranch)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	data, err := facade.MarshalRESTWorkbenchStatusForRoot(rootID, status)
	if err != nil {
		http.Error(w, "Failed to encode workbench status", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (wb *WorkbenchAPI) handleGetTree(w http.ResponseWriter, r *http.Request) {
	mgr, spaceID, rootID, baseBranch, ok := wb.resolveExplorerRootAndBaseBranch(w, r)
	if !ok {
		return
	}

	ref := strings.TrimSpace(r.URL.Query().Get("ref"))
	entries, err := mgr.WorkbenchExplorerForRoot(spaceID, rootID).ListTree(r.Context(), baseBranch, ref)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	effectiveRef := ref
	if effectiveRef == "" {
		effectiveRef = baseBranch
	}
	data, err := facade.MarshalRESTWorkbenchTreeForRoot(rootID, effectiveRef, entries)
	if err != nil {
		http.Error(w, "Failed to encode workbench tree", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (wb *WorkbenchAPI) handleGetFile(w http.ResponseWriter, r *http.Request) {
	filePath := r.URL.Query().Get("path")
	if strings.TrimSpace(filePath) == "" {
		http.Error(w, "Missing path query parameter", http.StatusBadRequest)
		return
	}

	mgr, spaceID, rootID, baseBranch, ok := wb.resolveExplorerRootAndBaseBranch(w, r)
	if !ok {
		return
	}

	ref := strings.TrimSpace(r.URL.Query().Get("ref"))
	preview, err := mgr.WorkbenchExplorerForRoot(spaceID, rootID).InspectFile(r.Context(), baseBranch, ref, filePath)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	data, err := facade.MarshalRESTFilePreviewForRoot(rootID, preview)
	if err != nil {
		http.Error(w, "Failed to encode file preview", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (wb *WorkbenchAPI) handleGetCandidateDiff(w http.ResponseWriter, r *http.Request) {
	candidateID := strings.TrimSpace(r.URL.Query().Get("candidate_id"))
	if candidateID == "" {
		candidateID = strings.TrimSpace(r.URL.Query().Get("ref"))
	}
	if candidateID == "" {
		http.Error(w, "Missing candidate_id query parameter", http.StatusBadRequest)
		return
	}

	mgr, spaceID, rootID, baseBranch, ok := wb.resolveExplorerRootAndBaseBranch(w, r)
	if !ok {
		return
	}

	diffText, files, err := mgr.WorkbenchExplorerForRoot(spaceID, rootID).InspectCandidateChanges(r.Context(), baseBranch, candidateID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	data, err := facade.MarshalRESTCandidateDiffForRoot(rootID, candidateID, baseBranch, diffText, files)
	if err != nil {
		http.Error(w, "Failed to encode candidate diff", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}
