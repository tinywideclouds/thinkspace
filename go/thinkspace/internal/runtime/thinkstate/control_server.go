package thinkstate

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
	"time"
)

const maxRegistrationBodyBytes = 64 * 1024

// ContainerBuildHint allows a self-registering host plugin daemon to advertise how to build
// its containerized counterpart locally when promoted from Safe Local to Container runtime.
type ContainerBuildHint struct {
	Image      string `json:"image,omitempty"`
	ContextDir string `json:"context_dir"`
	Dockerfile string `json:"dockerfile"`
}

type RegistrationRequest struct {
	Endpoint       string              `json:"endpoint"`
	ThinkState     string              `json:"think_state,omitempty"`
	ContainerBuild *ContainerBuildHint `json:"container_build,omitempty"`
}

type RegistrationResponse struct {
	InstanceID            string   `json:"instance_id"`
	RegisteredThinkStates []string `json:"registered_think_states"`
}

// PluginRegistrar handles domain registration of an external ThinkState plugin
// (implemented by internal/runtime.Coordinator).
type PluginRegistrar interface {
	RegisterPlugin(ctx context.Context, req RegistrationRequest) ([]string, error)
}

// PluginRegistrarFunc adapts a function to PluginRegistrar.
type PluginRegistrarFunc func(ctx context.Context, req RegistrationRequest) ([]string, error)

func (f PluginRegistrarFunc) RegisterPlugin(ctx context.Context, req RegistrationRequest) ([]string, error) {
	return f(ctx, req)
}

// RegistrationError carries an HTTP status code when plugin probing or YAML validation fails.
type RegistrationError struct {
	StatusCode int
	Message    string
}

func (e *RegistrationError) Error() string {
	return e.Message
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
	registrar    PluginRegistrar
}

// StartControlServer binds an ephemeral 127.0.0.1:0 listener, writes the atomic server.json
// runtime lease pointing to this loopback control port, and serves /plugins/ping and /plugins/register.
func StartControlServer(
	logger *slog.Logger,
	leasePath string,
	registrar PluginRegistrar,
) (*ControlServer, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if registrar == nil {
		return nil, fmt.Errorf("plugin control server requires a non-nil PluginRegistrar")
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

	lease, cleanupLease, err := WriteServerLease(resolvedPath, controlPort)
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
	req.Endpoint = endpoint

	registered, regErr := c.registrar.RegisterPlugin(r.Context(), req)
	if regErr != nil {
		var statusErr *RegistrationError
		if errors.As(regErr, &statusErr) && statusErr.StatusCode > 0 {
			http.Error(w, statusErr.Message, statusErr.StatusCode)
			return
		}
		http.Error(w, regErr.Error(), http.StatusUnprocessableEntity)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(RegistrationResponse{
		InstanceID:            c.lease.InstanceID,
		RegisteredThinkStates: registered,
	})
}