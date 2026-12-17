package api

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// ContainerReadinessProber provisions or checks readiness of a containerized workbench for spaceID/thinkState.
type ContainerReadinessProber func(ctx context.Context, spaceID string, thinkState string, cfg thinkstate.Config) (endpoint string, err error)

// ScaffoldAPI serves ThinkState YAML configuration previews, edits, runtime/safe-local selection,
// and container readiness checks for the Full Scaffolding UI view.
type ScaffoldAPI struct {
	registry        *config.Registry
	manager         *thinkspace.ServiceManager
	containerProber ContainerReadinessProber
}

func NewScaffoldAPI(
	registry *config.Registry,
	manager *thinkspace.ServiceManager,
	containerProber ContainerReadinessProber,
) *ScaffoldAPI {
	return &ScaffoldAPI{
		registry:        registry,
		manager:         manager,
		containerProber: containerProber,
	}
}

func (s *ScaffoldAPI) SetContainerReadinessProber(prober ContainerReadinessProber) {
	if s != nil {
		s.containerProber = prober
	}
}

func (s *ScaffoldAPI) RegisterHandlers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/spaces/{space_id}/scaffold/{think_state}", s.handleGetPreview)
	mux.HandleFunc("PUT /api/spaces/{space_id}/scaffold/{think_state}", s.handleSaveConfig)
	mux.HandleFunc("POST /api/spaces/{space_id}/scaffold/{think_state}/readiness", s.handleCheckReadiness)
}

func (s *ScaffoldAPI) buildPreview(spaceID string, thinkStateID string) (facade.ThinkStateScaffoldPreview, int, error) {
	if s == nil || s.registry == nil || s.manager == nil {
		return facade.ThinkStateScaffoldPreview{}, http.StatusInternalServerError, fmt.Errorf("registry or workspace manager unavailable")
	}

	baseCfg, exists := s.registry.GetConfig(thinkStateID)
	if !exists {
		return facade.ThinkStateScaffoldPreview{}, http.StatusNotFound, fmt.Errorf("unknown think_state %q", thinkStateID)
	}

	defaultYAML, _ := s.registry.DefaultThinkStateYAML(thinkStateID)
	if strings.TrimSpace(defaultYAML) == "" {
		if prov, ok := s.registry.GetProvenance(thinkStateID); ok {
			defaultYAML = prov.RawYAML
		}
	}

	root := s.manager.WorkspaceRoot()
	diskPath := filepath.Join(root, spaceID, "chats", thinkspace.ConfigsLocation, thinkStateID+".yaml")
	activeYAML := defaultYAML
	existsOnDisk := false
	if rawDisk, err := os.ReadFile(diskPath); err == nil {
		existsOnDisk = true
		activeYAML = string(rawDisk)
	}

	effectiveCfg := baseCfg
	if resolved, err := s.registry.ResolveForChat(root, spaceID, ""); err == nil && resolved != nil {
		if c, ok := resolved.GetConfig(thinkStateID); ok {
			effectiveCfg = c
		}
	}

	var spaceState thinkspace.SpaceState
	if st, err := s.manager.GetSpaceState(spaceID); err == nil {
		spaceState = st
	}

	var allVerify []string
	var safeVerify []string
	for _, entry := range append(slices.Clone(effectiveCfg.Toolchain.PreVerify), effectiveCfg.Toolchain.Verify...) {
		trimmed := strings.TrimSpace(entry.Cmd)
		if trimmed == "" {
			continue
		}
		if !slices.Contains(allVerify, trimmed) {
			allVerify = append(allVerify, trimmed)
		}
		if !entry.UnsafeLocal && !slices.Contains(safeVerify, trimmed) {
			safeVerify = append(safeVerify, trimmed)
		}
	}
	skippedUnsafe := effectiveCfg.AllUnsafeLocalCommands()

	defaultRuntime := baseCfg.EffectiveRuntime()
	spaceRuntime := spaceState.NormalizedRuntime()
	localSafeMode := spaceState.SafeLocal
	if spaceRuntime == thinkstate.RuntimeUnspecified && !existsOnDisk && len(skippedUnsafe) > 0 {
		localSafeMode = true
	}

	return facade.ThinkStateScaffoldPreview{
		SpaceID:                    spaceID,
		ThinkState:                 thinkStateID,
		DefaultRuntime:             defaultRuntime,
		SpaceRuntime:               spaceRuntime,
		LocalSafeMode:              localSafeMode,
		Image:                      effectiveCfg.Plugin.Image,
		ScaffoldDirectories:        slices.Clone(effectiveCfg.ScaffoldDirectories),
		ConfigTargetPath:           filepath.ToSlash(diskPath),
		ConfigExistsOnDisk:         existsOnDisk,
		ConfigYAML:                 activeYAML,
		DefaultConfigYAML:          defaultYAML,
		VerifyCommands:             allVerify,
		LocalSafeVerifyCommands:    safeVerify,
		SkippedInLocalSafeCommands: skippedUnsafe,
		DockerAvailable:            s.containerProber != nil,
	}, http.StatusOK, nil
}

func (s *ScaffoldAPI) handleGetPreview(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	thinkStateID := strings.TrimSpace(r.PathValue("think_state"))
	if !isValidPathSegment(spaceID) || !isValidPathSegment(thinkStateID) {
		http.Error(w, "Invalid space_id or think_state", http.StatusBadRequest)
		return
	}

	preview, status, err := s.buildPreview(spaceID, thinkStateID)
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}

	data, err := facade.MarshalRESTScaffoldPreview(preview)
	if err != nil {
		http.Error(w, "Failed to encode scaffold preview", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (s *ScaffoldAPI) handleSaveConfig(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	thinkStateID := strings.TrimSpace(r.PathValue("think_state"))
	if !isValidPathSegment(spaceID) || !isValidPathSegment(thinkStateID) {
		http.Error(w, "Invalid space_id or think_state", http.StatusBadRequest)
		return
	}
	if s.registry == nil || s.manager == nil {
		http.Error(w, "Server unavailable", http.StatusInternalServerError)
		return
	}
	if _, exists := s.registry.GetConfig(thinkStateID); !exists {
		http.Error(w, fmt.Sprintf("unknown think_state %q", thinkStateID), http.StatusNotFound)
		return
	}

	body, err := readRequestBody(r)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}
	req, err := facade.UnmarshalRESTSaveThinkStateConfigRequest(body)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}

	configsDir := filepath.Join(s.manager.WorkspaceRoot(), spaceID, "chats", thinkspace.ConfigsLocation)
	if trimmedYAML := strings.TrimSpace(req.ConfigYAML); trimmedYAML != "" {
		parsed, parseErr := config.ParseConfigBytes([]byte(trimmedYAML))
		if parseErr != nil {
			http.Error(w, "Invalid ThinkState YAML: "+parseErr.Error(), http.StatusBadRequest)
			return
		}
		if _, ok := parsed.ThinkStates[thinkStateID]; !ok {
			http.Error(w, fmt.Sprintf("YAML must define top-level ThinkState block %q", thinkStateID), http.StatusBadRequest)
			return
		}
		if err := os.MkdirAll(configsDir, 0755); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		payload := trimmedYAML
		if !strings.HasSuffix(payload, "\n") {
			payload += "\n"
		}
		if err := os.WriteFile(filepath.Join(configsDir, thinkStateID+".yaml"), []byte(payload), 0644); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	} else {
		if _, _, scErr := s.registry.ScaffoldThinkStateConfig(nil, configsDir, thinkStateID); scErr != nil {
			http.Error(w, scErr.Error(), http.StatusInternalServerError)
			return
		}
	}

	if req.SelectedRuntime != thinkstate.RuntimeUnspecified || req.LocalSafeMode != nil {
		if err := s.manager.UpdateSpaceState(spaceID, func(st *thinkspace.SpaceState) {
			if req.SelectedRuntime != thinkstate.RuntimeUnspecified {
				st.Runtime = req.SelectedRuntime
			}
			if req.SelectedRuntime == thinkstate.RuntimeContainer {
				st.SafeLocal = false
			} else if req.LocalSafeMode != nil {
				st.SafeLocal = *req.LocalSafeMode
			}
		}); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	preview, status, err := s.buildPreview(spaceID, thinkStateID)
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	data, err := facade.MarshalRESTScaffoldPreview(preview)
	if err != nil {
		http.Error(w, "Failed to encode updated scaffold preview", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (s *ScaffoldAPI) handleCheckReadiness(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	thinkStateID := strings.TrimSpace(r.PathValue("think_state"))
	if !isValidPathSegment(spaceID) || !isValidPathSegment(thinkStateID) {
		http.Error(w, "Invalid space_id or think_state", http.StatusBadRequest)
		return
	}
	if s.registry == nil || s.manager == nil {
		http.Error(w, "Server unavailable", http.StatusInternalServerError)
		return
	}

	effectiveReg := s.registry
	if resolved, err := s.registry.ResolveForChat(s.manager.WorkspaceRoot(), spaceID, ""); err == nil && resolved != nil {
		effectiveReg = resolved
	}
	cfg, exists := effectiveReg.GetConfig(thinkStateID)
	if !exists {
		http.Error(w, fmt.Sprintf("unknown think_state %q", thinkStateID), http.StatusNotFound)
		return
	}

	status := facade.ContainerReadinessStatus{
		SpaceID:    spaceID,
		ThinkState: thinkStateID,
		Image:      cfg.Plugin.Image,
	}

	if s.containerProber == nil {
		status.Ready = false
		status.Message = "Container runtime is not enabled on this host (use local or safe local mode)."
	} else {
		ep, err := s.containerProber(r.Context(), spaceID, thinkStateID, cfg)
		if err != nil {
			status.Ready = false
			status.Message = err.Error()
		} else {
			status.Ready = true
			status.Endpoint = ep
			status.Message = "Workbench container is ready."
		}
	}

	data, err := facade.MarshalRESTContainerReadiness(status)
	if err != nil {
		http.Error(w, "Failed to encode container readiness", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}
