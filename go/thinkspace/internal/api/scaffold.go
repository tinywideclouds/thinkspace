package api

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/plugin"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// ContainerReadinessProber provisions or checks readiness of a containerized workbench for containerSpaceID/thinkState.
type ContainerReadinessProber func(ctx context.Context, containerSpaceID string, thinkState string, cfg thinkstate.Config) (endpoint string, err error)

// ContainerRequirementsProber optionally checks ThinkState toolchain requirements against a provisioned container target.
type ContainerRequirementsProber func(
	ctx context.Context,
	containerSpaceID string,
	thinkState string,
	endpoint string,
	cfg thinkstate.Config,
) ([]thinkstate.RequirementCheckResult, bool, error)

// ScaffoldAPI serves unified ThinkStateScaffoldSpec previews, YAML edits, per-root runtime selection,
// per-ThinkState LocalVerifyLevel policy, and container readiness/alignment checks.
type ScaffoldAPI struct {
	registry               *config.Registry
	manager                *thinkspace.ServiceManager
	containerProber        ContainerReadinessProber
	containerInspector     thinkspace.ContainerInspector
	containerReqProber     ContainerRequirementsProber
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

func (s *ScaffoldAPI) SetContainerInspector(inspector thinkspace.ContainerInspector) {
	if s != nil {
		s.containerInspector = inspector
	}
}

func (s *ScaffoldAPI) SetContainerRequirementsProber(prober ContainerRequirementsProber) {
	if s != nil {
		s.containerReqProber = prober
	}
}

func (s *ScaffoldAPI) RegisterHandlers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/spaces/{space_id}/scaffold/{think_state}", s.handleGetSpec)
	mux.HandleFunc("PUT /api/spaces/{space_id}/scaffold/{think_state}", s.handleSaveConfig)
	mux.HandleFunc("POST /api/spaces/{space_id}/scaffold/{think_state}/readiness", s.handleCheckReadiness)
}

func resolveScaffoldRootID(r *http.Request, explicitBodyRoot string, mgr *thinkspace.ServiceManager, spaceID string) (string, bool) {
	candidate := strings.TrimSpace(explicitBodyRoot)
	if candidate == "" {
		candidate = strings.TrimSpace(r.URL.Query().Get("root"))
	}
	if candidate == "" {
		candidate = strings.TrimSpace(r.URL.Query().Get("source_root"))
	}
	if candidate == "" && mgr != nil {
		if chatID := strings.TrimSpace(r.URL.Query().Get("chat_id")); isValidPathSegment(chatID) {
			if meta, err := mgr.GetChatMeta(spaceID, chatID); err == nil {
				candidate = meta.EffectiveSourceRoot()
			}
		}
	}
	norm := thinkspace.NormalizeSourceRootID(candidate)
	if !isValidPathSegment(norm) || norm == "chats" || strings.HasPrefix(norm, ".") {
		return "", false
	}
	return norm, true
}

func (s *ScaffoldAPI) defaultContainerInspector() thinkspace.ContainerInspector {
	if s.containerInspector != nil {
		return s.containerInspector
	}
	if s.containerProber == nil {
		return nil
	}
	return func(_ context.Context, _ string, _ string, thinkStateID string, cfg thinkstate.Config) thinkspace.ContainerRuntimeProfile {
		return thinkspace.ContainerRuntimeProfile{
			Supported: true,
			State:     thinkspace.ContainerStateNeedsProvision,
			Ready:     true,
			Image:     thinkspace.DefaultContainerImage(thinkStateID, cfg),
			Requirements: []thinkstate.RequirementCheckResult{
				{
					ID:        "docker",
					Name:      "Docker Engine",
					Satisfied: true,
					Detail:    "Container runtime enabled (provision on demand)",
				},
			},
		}
	}
}

func (s *ScaffoldAPI) buildSpec(ctx context.Context, spaceID string, rootID string, thinkStateID string) (thinkspace.ScaffoldSpec, int, error) {
	if s == nil || s.registry == nil || s.manager == nil {
		return thinkspace.ScaffoldSpec{}, http.StatusInternalServerError, fmt.Errorf("registry or workspace manager unavailable")
	}

	normRoot := thinkspace.NormalizeSourceRootID(rootID)
	baseCfg, exists := s.registry.GetConfig(thinkStateID)
	if !exists {
		return thinkspace.ScaffoldSpec{}, http.StatusNotFound, fmt.Errorf("unknown think_state %q", thinkStateID)
	}

	defaultYAML, _ := s.registry.DefaultThinkStateYAML(thinkStateID)
	if strings.TrimSpace(defaultYAML) == "" {
		if prov, ok := s.registry.GetProvenance(thinkStateID); ok {
			defaultYAML = prov.RawYAML
		}
	}

	wsRoot := s.manager.WorkspaceRoot()
	effectiveReg := s.registry
	if resolved, err := s.registry.ResolveForChat(wsRoot, spaceID, ""); err == nil && resolved != nil {
		effectiveReg = resolved
	}

	effectiveCfg := baseCfg
	if c, ok := effectiveReg.GetConfig(thinkStateID); ok {
		effectiveCfg = c
	}

	supportsChallenger := false
	if ts, ok := effectiveReg.GetThinkState(thinkStateID); ok && thinkstate.ResolveChallenger(ts) != nil {
		supportsChallenger = true
	}

	var spaceState thinkspace.SpaceState
	if st, err := s.manager.GetSpaceState(spaceID); err == nil {
		spaceState = st
	}

	spec := thinkspace.EvaluateScaffoldSpec(ctx, thinkspace.EvaluateScaffoldInput{
		WorkspaceRoot:      wsRoot,
		SpaceID:            spaceID,
		SourceRoot:         normRoot,
		ThinkState:         thinkStateID,
		BaseConfig:         baseCfg,
		EffectiveConfig:    effectiveCfg,
		DefaultConfigYAML:  defaultYAML,
		SpaceState:         spaceState,
		SupportsChallenger: supportsChallenger,
		InspectContainer:   s.defaultContainerInspector(),
	})

	return spec, http.StatusOK, nil
}

func (s *ScaffoldAPI) handleGetSpec(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	thinkStateID := strings.TrimSpace(r.PathValue("think_state"))
	if !isValidPathSegment(spaceID) || !isValidPathSegment(thinkStateID) {
		http.Error(w, "Invalid space_id or think_state", http.StatusBadRequest)
		return
	}
	rootID, ok := resolveScaffoldRootID(r, "", s.manager, spaceID)
	if !ok {
		http.Error(w, "Invalid root parameter", http.StatusBadRequest)
		return
	}

	spec, status, err := s.buildSpec(r.Context(), spaceID, rootID, thinkStateID)
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}

	data, err := facade.MarshalRESTScaffoldSpec(spec)
	if err != nil {
		http.Error(w, "Failed to encode scaffold spec", http.StatusInternalServerError)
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

	rootID, ok := resolveScaffoldRootID(r, req.SourceRoot, s.manager, spaceID)
	if !ok {
		http.Error(w, "Invalid source_root parameter", http.StatusBadRequest)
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

	if req.SelectedRuntime != thinkstate.RuntimeUnspecified {
		if _, err := s.manager.UpdateRoot(spaceID, rootID, func(cur *thinkspace.SourceRoot) {
			cur.Runtime = req.SelectedRuntime
		}); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	normLocalVerify := thinkstate.NormalizeVerifyLevel(req.LocalVerify)
	if err := s.manager.UpdateSpaceState(spaceID, func(st *thinkspace.SpaceState) {
		st.AddThinkStateToRoot(rootID, thinkStateID)
		if strings.TrimSpace(st.ThinkState) == "" || st.ThinkState == "intake" {
			st.ThinkState = thinkStateID
		}
		if normLocalVerify != thinkstate.VerifyLevelUnspecified && req.SelectedRuntime != thinkstate.RuntimeContainer {
			st.SetThinkStateLocalVerify(thinkStateID, normLocalVerify)
		}
	}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	spec, status, err := s.buildSpec(r.Context(), spaceID, rootID, thinkStateID)
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	data, err := facade.MarshalRESTScaffoldSpec(spec)
	if err != nil {
		http.Error(w, "Failed to encode updated scaffold spec", http.StatusInternalServerError)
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
	rootID, ok := resolveScaffoldRootID(r, "", s.manager, spaceID)
	if !ok {
		http.Error(w, "Invalid root parameter", http.StatusBadRequest)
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
		SourceRoot: rootID,
		ThinkState: thinkStateID,
		Image:      thinkspace.DefaultContainerImage(thinkStateID, cfg),
	}

	if s.containerProber == nil {
		status.Ready = false
		status.State = thinkspace.ContainerStateUnavailable
		status.Message = "Container runtime is not enabled on this host (use local mode)."
	} else {
		containerKey := plugin.ContainerWorkbenchSpaceID(spaceID, rootID)
		ep, err := s.containerProber(r.Context(), containerKey, thinkStateID, cfg)
		if err != nil {
			status.Ready = false
			status.State = thinkspace.ContainerStateUnavailable
			status.Message = err.Error()
			status.Requirements = []thinkstate.RequirementCheckResult{
				{ID: "docker", Name: "Docker Engine", Satisfied: false, Detail: err.Error()},
			}
		} else {
			checks := []thinkstate.RequirementCheckResult{
				{ID: "docker", Name: "Docker Engine", Satisfied: true, Detail: ep},
			}
			aligned := true
			if s.containerReqProber != nil && len(cfg.Toolchain.Requirements) > 0 {
				remoteChecks, supported, reqErr := s.containerReqProber(r.Context(), containerKey, thinkStateID, ep, cfg)
				if reqErr != nil {
					aligned = false
					checks = append(checks, thinkstate.RequirementCheckResult{
						ID:        "container-probe",
						Name:      "Container Toolchain Probe",
						Satisfied: false,
						Detail:    reqErr.Error(),
					})
				} else if supported {
					checks = append(checks, remoteChecks...)
					aligned = thinkstate.AllRequirementsSatisfied(remoteChecks)
				}
			}

			status.Endpoint = ep
			status.Requirements = checks
			if aligned {
				status.Ready = true
				status.State = thinkspace.ContainerStateReady
				status.Message = "Workbench container is ready and aligned with ThinkState requirements."
			} else {
				status.Ready = false
				status.State = thinkspace.ContainerStateMisaligned
				status.Message = fmt.Sprintf("Container image %s is missing required toolchain tools declared in %s.yaml.", status.Image, thinkStateID)
			}
		}
	}

	data, err := facade.MarshalRESTContainerReadiness(status)
	if err != nil {
		http.Error(w, "Failed to encode container readiness", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}