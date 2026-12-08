package api

import (
	"net/http"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

// WorkbenchAPI provides read-only inspection endpoints for workbench status,
// directory trees, file snapshots, and on-demand candidate diffs serialized strictly via Protobuf JSON.
type WorkbenchAPI struct {
	manager *thinkspace.ServiceManager
}

func NewWorkbenchAPI(manager *thinkspace.ServiceManager) *WorkbenchAPI {
	return &WorkbenchAPI{
		manager: manager,
	}
}

func (wb *WorkbenchAPI) RegisterHandlers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/spaces/{space_id}/workbench/status", wb.handleGetStatus)
	mux.HandleFunc("GET /api/spaces/{space_id}/workbench/tree", wb.handleGetTree)
	mux.HandleFunc("GET /api/spaces/{space_id}/workbench/file", wb.handleGetFile)
	mux.HandleFunc("GET /api/spaces/{space_id}/workbench/diff", wb.handleGetCandidateDiff)
}

func (wb *WorkbenchAPI) resolveExplorerAndBaseBranch(w http.ResponseWriter, r *http.Request) (*thinkspace.ServiceManager, string, string, bool) {
	spaceID := r.PathValue("space_id")
	if spaceID == "" {
		http.Error(w, "Missing space_id", http.StatusBadRequest)
		return nil, "", "", false
	}
	if wb.manager == nil {
		http.Error(w, "Service manager is not initialized", http.StatusInternalServerError)
		return nil, "", "", false
	}
	if wb.manager.WorkbenchExplorer(spaceID) == nil {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
		return nil, "", "", false
	}

	baseBranch := strings.TrimSpace(r.URL.Query().Get("base_branch"))
	if baseBranch == "" {
		baseBranch = wb.baseBranchForSpace(spaceID)
	}
	return wb.manager, spaceID, baseBranch, true
}

func (wb *WorkbenchAPI) baseBranchForSpace(spaceID string) string {
	if wb.manager != nil {
		if svc := wb.manager.GetService(spaceID); svc != nil {
			if branch := strings.TrimSpace(svc.DefaultBranch()); branch != "" {
				return branch
			}
		}
		if state, err := wb.manager.GetSpaceState(spaceID); err == nil && strings.TrimSpace(state.DefaultBranch) != "" {
			return strings.TrimSpace(state.DefaultBranch)
		}
	}
	return "main"
}

func (wb *WorkbenchAPI) handleGetStatus(w http.ResponseWriter, r *http.Request) {
	mgr, spaceID, baseBranch, ok := wb.resolveExplorerAndBaseBranch(w, r)
	if !ok {
		return
	}

	status, err := mgr.WorkbenchExplorer(spaceID).Status(r.Context(), baseBranch)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	data, err := facade.MarshalRESTWorkbenchStatus(status)
	if err != nil {
		http.Error(w, "Failed to encode workbench status", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (wb *WorkbenchAPI) handleGetTree(w http.ResponseWriter, r *http.Request) {
	mgr, spaceID, baseBranch, ok := wb.resolveExplorerAndBaseBranch(w, r)
	if !ok {
		return
	}

	ref := strings.TrimSpace(r.URL.Query().Get("ref"))
	entries, err := mgr.WorkbenchExplorer(spaceID).ListTree(r.Context(), baseBranch, ref)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	effectiveRef := ref
	if effectiveRef == "" {
		effectiveRef = baseBranch
	}
	data, err := facade.MarshalRESTWorkbenchTree(effectiveRef, entries)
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

	mgr, spaceID, baseBranch, ok := wb.resolveExplorerAndBaseBranch(w, r)
	if !ok {
		return
	}

	ref := strings.TrimSpace(r.URL.Query().Get("ref"))
	preview, err := mgr.WorkbenchExplorer(spaceID).InspectFile(r.Context(), baseBranch, ref, filePath)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	data, err := facade.MarshalRESTFilePreview(preview)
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

	mgr, spaceID, baseBranch, ok := wb.resolveExplorerAndBaseBranch(w, r)
	if !ok {
		return
	}

	diffText, files, err := mgr.WorkbenchExplorer(spaceID).InspectCandidateChanges(r.Context(), baseBranch, candidateID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	data, err := facade.MarshalRESTCandidateDiff(candidateID, baseBranch, diffText, files)
	if err != nil {
		http.Error(w, "Failed to encode candidate diff", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}
