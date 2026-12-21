package plugin

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const maxRegistrationBodyBytes = 64 * 1024

// YAMLRegistrar registers a plugin's self-advertised ThinkState YAML and live gRPC endpoint
// into the host configuration registry without coupling internal/plugin to internal/config.
type YAMLRegistrar func(rawYAML []byte, endpoint string, challengeSuffix string) ([]string, error)

// ContainerBuildHint allows a self-registering host plugin daemon to advertise how to build
// its containerized counterpart locally when promoted from Safe Local to Container runtime.
type ContainerBuildHint struct {
	Image      string `json:"image,omitempty"`
	ContextDir string `json:"context_dir"`
	Dockerfile string `json:"dockerfile"`
}

// ContainerBuildRegistrar registers a plugin-advertised local Docker build context with the host ImageManager.
type ContainerBuildRegistrar func(imageRef string, contextDir string, dockerfile string)

type RegistrationRequest struct {
	Endpoint       string              `json:"endpoint"`
	ThinkState     string              `json:"think_state,omitempty"`
	ContainerBuild *ContainerBuildHint `json:"container_build,omitempty"`
}

type RegistrationResponse struct {
	InstanceID            string   `json:"instance_id"`
	RegisteredThinkStates []string `json:"registered_think_states"`
}

// ControlServer runs a dedicated loopback-only (127.0.0.1) HTTP control plane for host
// plugin discovery and self-registration, isolated from the public/frontend API server.
type ControlServer struct {
	logger       *slog.Logger
	lease        ServerLease
	leasePath    string
	cleanupLease func()
	listener     net.Listener
	httpServer   *http.Server
	dialer       Dialer
	registrar    YAMLRegistrar

	mu             sync.RWMutex
	buildRegistrar ContainerBuildRegistrar
}

// StartControlServer binds an ephemeral 127.0.0.1:0 listener, writes the atomic server.json
// runtime lease pointing to this loopback control port, and serves /plugins/ping and /plugins/register.
func StartControlServer(
	logger *slog.Logger,
	leasePath string,
	dialer Dialer,
	registrar YAMLRegistrar,
) (*ControlServer, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if dialer == nil {
		return nil, fmt.Errorf("plugin control server requires a non-nil gRPC Dialer")
	}
	if registrar == nil {
		return nil, fmt.Errorf("plugin control server requires a non-nil YAMLRegistrar")
	}

	ln, controlPort, err := ListenPreferredOrDynamic("127.0.0.1", 0)
	if err != nil {
		return nil, fmt.Errorf("binding loopback plugin control listener: %w", err)
	}

	resolvedPath := strings.TrimSpace(leasePath)
	if resolvedPath == "" {
		resolvedPath, err = DefaultRuntimeFilePath()
		if err != nil {
			_ = ln.Close()
			return nil, err
		}
	}

	lease, cleanupLease, err := writeControlLease(resolvedPath, controlPort)
	if err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("writing plugin control lease: %w", err)
	}

	cs := &ControlServer{
		logger:       logger,
		lease:        lease,
		leasePath:    resolvedPath,
		cleanupLease: cleanupLease,
		listener:     ln,
		dialer:       dialer,
		registrar:    registrar,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /plugins/ping", cs.handlePing)
	mux.HandleFunc("POST /plugins/register", cs.handleRegister)

	cs.httpServer = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		if serveErr := cs.httpServer.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			logger.Warn("Plugin control server stopped with error", "error", serveErr)
		}
	}()

	return cs, nil
}

func writeControlLease(path string, controlPort int) (ServerLease, func(), error) {
	lease, cleanup, err := WriteServerLease(path, controlPort)
	if err != nil {
		return ServerLease{}, nil, err
	}
	return lease, cleanup, nil
}

// SetContainerBuildRegistrar attaches an optional callback that records plugin-advertised
// Docker build contexts whenever a host plugin self-registers.
func (c *ControlServer) SetContainerBuildRegistrar(fn ContainerBuildRegistrar) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.buildRegistrar = fn
	c.mu.Unlock()
}

func (c *ControlServer) Lease() ServerLease {
	return c.lease
}

func (c *ControlServer) LeasePath() string {
	return c.leasePath
}

func (c *ControlServer) Close(ctx context.Context) error {
	if c == nil {
		return nil
	}
	if c.cleanupLease != nil {
		c.cleanupLease()
	}
	if c.httpServer != nil {
		return c.httpServer.Shutdown(ctx)
	}
	return nil
}

func (c *ControlServer) authorize(w http.ResponseWriter, r *http.Request) bool {
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	const prefix = "Bearer "
	if !strings.HasPrefix(authHeader, prefix) {
		http.Error(w, "Missing Bearer token", http.StatusUnauthorized)
		return false
	}
	provided := strings.TrimSpace(strings.TrimPrefix(authHeader, prefix))
	if subtle.ConstantTimeCompare([]byte(provided), []byte(c.lease.Token)) != 1 {
		http.Error(w, "Invalid registration token", http.StatusUnauthorized)
		return false
	}
	return true
}

func (c *ControlServer) handlePing(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"instance_id": c.lease.InstanceID,
		"status":      "ok",
	})
}

func (c *ControlServer) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !c.authorize(w, r) {
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxRegistrationBodyBytes))
	if err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	var req RegistrationRequest
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
		return
	}

	endpoint := strings.TrimSpace(req.Endpoint)
	host, port, splitErr := net.SplitHostPort(endpoint)
	if splitErr != nil || host == "" || port == "" {
		http.Error(w, "Invalid plugin endpoint (expected host:port)", http.StatusBadRequest)
		return
	}

	caps, probeErr := ProbeCapabilities(r.Context(), c.dialer, endpoint, req.ThinkState)
	if probeErr != nil {
		c.logger.WarnContext(r.Context(), "Failed probing registering plugin over gRPC",
			"endpoint", endpoint,
			"error", probeErr,
		)
		http.Error(w, "Failed probing plugin gRPC endpoint: "+probeErr.Error(), http.StatusBadGateway)
		return
	}

	yamlText := strings.TrimSpace(caps.DefaultConfigYAML)
	if yamlText == "" {
		http.Error(w, "Plugin capabilities did not advertise default_config_yaml", http.StatusUnprocessableEntity)
		return
	}

	registered, regErr := c.registrar([]byte(yamlText), endpoint, caps.ChallengeFileSuffix)
	if regErr != nil {
		http.Error(w, "Invalid advertised plugin YAML: "+regErr.Error(), http.StatusUnprocessableEntity)
		return
	}

	if req.ContainerBuild != nil {
		ctxDir := strings.TrimSpace(req.ContainerBuild.ContextDir)
		dfPath := strings.TrimSpace(req.ContainerBuild.Dockerfile)
		imgRef := strings.TrimSpace(req.ContainerBuild.Image)
		if imgRef == "" && len(registered) > 0 {
			imgRef = fmt.Sprintf("thinkspace/%s-plugin:latest", strings.ToLower(registered[0]))
		}
		c.mu.RLock()
		buildReg := c.buildRegistrar
		c.mu.RUnlock()
		if buildReg != nil && imgRef != "" && ctxDir != "" && dfPath != "" {
			buildReg(imgRef, ctxDir, dfPath)
		}
	}

	c.logger.InfoContext(r.Context(), "🔌 Registered external ThinkState plugin",
		"think_states", registered,
		"endpoint", endpoint,
	)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(RegistrationResponse{
		InstanceID:            c.lease.InstanceID,
		RegisteredThinkStates: registered,
	})
}
