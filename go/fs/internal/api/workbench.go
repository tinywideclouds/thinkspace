package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

// WorkbenchAPI provides read-only inspection endpoints for workbench status,
// directory trees, and file snapshots at a target ref.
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

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(status); err != nil {
		http.Error(w, "Failed to encode workbench status", http.StatusInternalServerError)
	}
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

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(entries); err != nil {
		http.Error(w, "Failed to encode workbench tree", http.StatusInternalServerError)
	}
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

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(preview); err != nil {
		http.Error(w, "Failed to encode file preview", http.StatusInternalServerError)
	}
}
