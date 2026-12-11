package docker

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/api/types/volume"
	"github.com/docker/go-connections/nat"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

const (
	DefaultWorkbenchImage = "thinkspace/workbench-server:latest"
	DefaultGolangImage    = "thinkspace/golang-plugin:latest"
	DefaultAngularImage   = "thinkspace/angular-plugin:latest"

	DefaultWorkspaceVolume = "thinkspace-workspace"
	DefaultGoModCacheVol   = "thinkspace-cache-gomod"
	DefaultNpmCacheVol     = "thinkspace-cache-npm"
	ContainerWorkspacePath = "/workspace"

	workbenchContainerPort = "50051/tcp"
	pluginContainerPort    = "50052/tcp"
)

// ReadinessProber waits for a bound host endpoint ("127.0.0.1:port") to accept TCP connections.
type ReadinessProber func(ctx context.Context, hostPort string) error

func defaultTCPReadinessProbe(ctx context.Context, addr string) error {
	deadlineCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var d net.Dialer
	for {
		conn, err := d.DialContext(deadlineCtx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		select {
		case <-deadlineCtx.Done():
			return fmt.Errorf("timed out waiting for container endpoint %s: %w", addr, err)
		case <-time.After(80 * time.Millisecond):
		}
	}
}

// ContainerSpec describes a managed ThinkSpace service container.
type ContainerSpec struct {
	Name          string
	Image         string
	ContainerPort nat.Port
	Cmd           []string
	Env           []string
	CacheMounts   map[string]string // volumeName -> containerTargetPath
	MemoryMB      int64
	CPUs          float64
	PidsLimit     int64
}

type runningContainer struct {
	id       string
	name     string
	endpoint string
	adopted  bool
}

// ContainerManager discovers existing ThinkSpace containers in Docker (or provisions volumes,
// pulls/builds missing images, and spins them up on demand with dynamic 127.0.0.1 ports).
type ContainerManager struct {
	logger          *slog.Logger
	client          APIClient
	images          *ImageManager
	workspaceVolume string
	workbenchImage  string
	prober          ReadinessProber
	stopOnClose     bool

	logCtx    context.Context
	logCancel context.CancelFunc

	mu           sync.Mutex
	running      map[string]runningContainer
	serviceLocks map[string]*sync.Mutex
	tailedLogs   map[string]bool
}

func NewContainerManager(
	logger *slog.Logger,
	client APIClient,
	images *ImageManager,
) *ContainerManager {
	if logger == nil {
		logger = slog.Default()
	}
	if images == nil && client != nil {
		images = NewImageManager(client, nil)
	}
	logCtx, logCancel := context.WithCancel(context.Background())
	return &ContainerManager{
		logger:          logger,
		client:          client,
		images:          images,
		workspaceVolume: DefaultWorkspaceVolume,
		workbenchImage:  DefaultWorkbenchImage,
		prober:          defaultTCPReadinessProbe,
		stopOnClose:     false,
		logCtx:          logCtx,
		logCancel:       logCancel,
		running:         make(map[string]runningContainer),
		serviceLocks:    make(map[string]*sync.Mutex),
		tailedLogs:      make(map[string]bool),
	}
}

// SetStopOnClose controls whether Close() stops and removes containers spawned during this
// process lifetime (false keeps warm plugin containers running across server restarts).
func (m *ContainerManager) SetStopOnClose(stop bool) {
	if m != nil {
		m.mu.Lock()
		m.stopOnClose = stop
		m.mu.Unlock()
	}
}

// SetReadinessProber overrides the TCP port readiness check (useful in unit tests).
func (m *ContainerManager) SetReadinessProber(prober ReadinessProber) {
	if m != nil && prober != nil {
		m.prober = prober
	}
}

// SetWorkbenchImage overrides the default workbench-server container image tag.
func (m *ContainerManager) SetWorkbenchImage(imageRef string) {
	if m != nil && strings.TrimSpace(imageRef) != "" {
		m.workbenchImage = strings.TrimSpace(imageRef)
	}
}

func (m *ContainerManager) Images() *ImageManager {
	if m == nil {
		return nil
	}
	return m.images
}

func (m *ContainerManager) serviceMutex(serviceName string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	lk, ok := m.serviceLocks[serviceName]
	if !ok {
		lk = &sync.Mutex{}
		m.serviceLocks[serviceName] = lk
	}
	return lk
}

func (m *ContainerManager) attachContainerLogsOnce(containerID string, serviceName string) {
	if strings.TrimSpace(containerID) == "" {
		return
	}
	m.mu.Lock()
	if m.tailedLogs[containerID] {
		m.mu.Unlock()
		return
	}
	m.tailedLogs[containerID] = true
	logCtx := m.logCtx
	m.mu.Unlock()

	StreamContainerLogs(logCtx, m.client, m.logger, containerID, serviceName)
}

func (m *ContainerManager) ensureVolume(ctx context.Context, volumeName string) error {
	if _, err := m.client.VolumeInspect(ctx, volumeName); err == nil {
		return nil
	}
	_, err := m.client.VolumeCreate(ctx, volume.CreateOptions{
		Name: volumeName,
		Labels: map[string]string{
			"managed-by": "thinkspace",
		},
	})
	return err
}

// EnsureWorkbenchServer discovers a running workbench-server container (or spins one up)
// and returns its loopback gRPC address ("127.0.0.1:<port>").
func (m *ContainerManager) EnsureWorkbenchServer(
	ctx context.Context,
	policy thinkspace.ImagePolicy,
	emitter telemetry.Emitter,
) (string, error) {
	return m.ensureServiceContainer(ctx, ContainerSpec{
		Name:          "thinkspace-workbench-server",
		Image:         m.workbenchImage,
		ContainerPort: workbenchContainerPort,
		MemoryMB:      1024,
		CPUs:          2.0,
		PidsLimit:     256,
	}, policy, emitter)
}

// DefaultImageForThinkState resolves the configured container image or sensible built-in default.
func DefaultImageForThinkState(cfg thinkstate.Config) string {
	if explicit := strings.TrimSpace(cfg.Plugin.Image); explicit != "" {
		return explicit
	}
	name := strings.ToLower(strings.TrimSpace(cfg.Name))
	if name == "" {
		name = "generic"
	}
	return fmt.Sprintf("thinkspace/%s-plugin:latest", name)
}

func defaultCacheMountsForThinkState(tsName string, cfg thinkstate.Config) map[string]string {
	mounts := make(map[string]string)
	switch {
	case tsName == "golang" || strings.EqualFold(cfg.Driver, "golang"):
		mounts[DefaultGoModCacheVol] = "/go/pkg/mod"
	case tsName == "angular" || tsName == "typescript" || tsName == "node":
		mounts[DefaultNpmCacheVol] = "/home/thinkspace/.npm"
	}
	for vol, target := range cfg.Plugin.CacheMounts {
		trimmedVol := strings.TrimSpace(vol)
		trimmedTarget := strings.TrimSpace(target)
		if trimmedVol != "" && trimmedTarget != "" {
			mounts[trimmedVol] = trimmedTarget
		}
	}
	return mounts
}

func compilePluginEnv(envMap map[string]string) []string {
	if len(envMap) == 0 {
		return nil
	}
	keys := make([]string, 0, len(envMap))
	for k := range envMap {
		if strings.TrimSpace(k) != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, fmt.Sprintf("%s=%s", strings.TrimSpace(k), envMap[k]))
	}
	return out
}

// EnsurePlugin discovers an already-running container for a runtime: "container" ThinkState
// (or starts/builds one if none is running) and returns its loopback gRPC address ("127.0.0.1:<port>").
func (m *ContainerManager) EnsurePlugin(
	ctx context.Context,
	cfg thinkstate.Config,
	policy thinkspace.ImagePolicy,
	emitter telemetry.Emitter,
) (string, error) {
	if explicitEndpoint := strings.TrimSpace(cfg.Plugin.Endpoint); explicitEndpoint != "" {
		return explicitEndpoint, nil
	}

	tsName := strings.ToLower(strings.TrimSpace(cfg.Name))
	if tsName == "" {
		return "", fmt.Errorf("thinkstate config name is empty")
	}

	memMB := cfg.Plugin.MemoryMB
	if memMB <= 0 {
		memMB = 2048
	}
	cpus := cfg.Plugin.CPUs
	if cpus <= 0 {
		cpus = 2.0
	}

	return m.ensureServiceContainer(ctx, ContainerSpec{
		Name:          "thinkspace-plugin-" + tsName,
		Image:         DefaultImageForThinkState(cfg),
		ContainerPort: pluginContainerPort,
		Env:           compilePluginEnv(cfg.Plugin.Env),
		CacheMounts:   defaultCacheMountsForThinkState(tsName, cfg),
		MemoryMB:      memMB,
		CPUs:          cpus,
		PidsLimit:     512,
	}, policy, emitter)
}

func containerImageMatches(insp container.InspectResponse, expectedImage string) bool {
	if insp.Config == nil || strings.TrimSpace(insp.Config.Image) == "" {
		return true
	}
	return strings.TrimSpace(insp.Config.Image) == strings.TrimSpace(expectedImage)
}

// discoverOrRestartExisting checks the Docker daemon for an existing container named spec.Name.
// If it is already running (or stopped with a matching image and can be started), it returns its ready endpoint.
func (m *ContainerManager) discoverOrRestartExisting(
	ctx context.Context,
	spec ContainerSpec,
	reporter *ProgressReporter,
) (endpoint string, found bool) {
	insp, err := m.client.ContainerInspect(ctx, spec.Name)
	if err != nil || insp.ContainerJSONBase == nil || !containerImageMatches(insp, spec.Image) {
		return "", false
	}

	// 1. Container already running in Docker daemon -> adopt it directly.
	if insp.State != nil && insp.State.Running {
		hostPort, portErr := extractBoundHostPort(insp, spec.ContainerPort)
		if portErr == nil {
			ep := net.JoinHostPort("127.0.0.1", hostPort)
			if m.prober == nil || m.prober(ctx, ep) == nil {
				m.attachContainerLogsOnce(insp.ID, spec.Name)
				m.mu.Lock()
				m.running[spec.Name] = runningContainer{
					id:       insp.ID,
					name:     spec.Name,
					endpoint: ep,
					adopted:  true,
				}
				m.mu.Unlock()
				m.logger.InfoContext(ctx, "Adopted running Docker plugin container", "service", spec.Name, "endpoint", ep)
				return ep, true
			}
		}
	}

	// 2. Stopped container exists with matching image -> start it without rebuilding.
	if insp.State != nil && !insp.State.Running {
		if startErr := m.client.ContainerStart(ctx, insp.ID, container.StartOptions{}); startErr == nil {
			if startedInsp, reErr := m.client.ContainerInspect(ctx, insp.ID); reErr == nil {
				if hostPort, portErr := extractBoundHostPort(startedInsp, spec.ContainerPort); portErr == nil {
					ep := net.JoinHostPort("127.0.0.1", hostPort)
					if m.prober == nil || m.prober(ctx, ep) == nil {
						m.attachContainerLogsOnce(insp.ID, spec.Name)
						m.mu.Lock()
						m.running[spec.Name] = runningContainer{
							id:       insp.ID,
							name:     spec.Name,
							endpoint: ep,
							adopted:  false,
						}
						m.mu.Unlock()
						reporter.EmitStatus("container_status", fmt.Sprintf("Resumed existing container %s on %s", spec.Name, ep), true)
						return ep, true
					}
				}
			}
		}
	}

	return "", false
}

func (m *ContainerManager) ensureServiceContainer(
	ctx context.Context,
	spec ContainerSpec,
	policy thinkspace.ImagePolicy,
	emitter telemetry.Emitter,
) (string, error) {
	if m == nil || m.client == nil {
		return "", fmt.Errorf("docker container manager is not initialized")
	}

	// Serialize spin-up per service name so concurrent parallel workers never race on ContainerRemove/ContainerCreate.
	svcLk := m.serviceMutex(spec.Name)
	svcLk.Lock()
	defer svcLk.Unlock()

	// Fast path: check in-memory cache first and verify container is still alive.
	m.mu.Lock()
	if existing, ok := m.running[spec.Name]; ok {
		existingID := existing.id
		ep := existing.endpoint
		m.mu.Unlock()
		if insp, err := m.client.ContainerInspect(ctx, existingID); err == nil && insp.State != nil && insp.State.Running {
			return ep, nil
		}
		m.mu.Lock()
		delete(m.running, spec.Name)
		delete(m.tailedLogs, existingID)
		m.mu.Unlock()
	} else {
		m.mu.Unlock()
	}

	reporter := NewProgressReporter(emitter, 250*time.Millisecond)

	// Daemon discovery: check if Docker already has spec.Name running (or stopped & startable).
	if ep, ok := m.discoverOrRestartExisting(ctx, spec, reporter); ok {
		return ep, nil
	}

	// Slow path: ensure image exists (pull/build per policy), ensure volumes, and create container.
	if err := m.images.EnsureImage(ctx, spec.Image, policy, reporter); err != nil {
		return "", err
	}

	if err := m.ensureVolume(ctx, m.workspaceVolume); err != nil {
		return "", fmt.Errorf("ensuring workspace volume %q: %w", m.workspaceVolume, err)
	}

	mounts := []mount.Mount{
		{
			Type:   mount.TypeVolume,
			Source: m.workspaceVolume,
			Target: ContainerWorkspacePath,
		},
	}
	volNames := make([]string, 0, len(spec.CacheMounts))
	for volName := range spec.CacheMounts {
		volNames = append(volNames, volName)
	}
	sort.Strings(volNames)
	for _, volName := range volNames {
		targetPath := spec.CacheMounts[volName]
		if err := m.ensureVolume(ctx, volName); err != nil {
			return "", fmt.Errorf("ensuring cache volume %q: %w", volName, err)
		}
		mounts = append(mounts, mount.Mount{
			Type:   mount.TypeVolume,
			Source: volName,
			Target: targetPath,
		})
	}

	// Clean up any stale or mismatched container with the same name before creating a fresh one.
	_ = m.client.ContainerRemove(ctx, spec.Name, container.RemoveOptions{Force: true})

	pidsLimit := spec.PidsLimit
	if pidsLimit <= 0 {
		pidsLimit = 512
	}

	containerCfg := &container.Config{
		Image: spec.Image,
		Cmd:   spec.Cmd,
		Env:   spec.Env,
		ExposedPorts: nat.PortSet{
			spec.ContainerPort: struct{}{},
		},
		Labels: map[string]string{
			"managed-by":         "thinkspace",
			"thinkspace.service": spec.Name,
		},
	}

	hostCfg := &container.HostConfig{
		PortBindings: nat.PortMap{
			spec.ContainerPort: []nat.PortBinding{
				{
					HostIP:   "127.0.0.1",
					HostPort: "0",
				},
			},
		},
		Mounts:      mounts,
		SecurityOpt: []string{"no-new-privileges:true"},
		Resources: container.Resources{
			Memory:    spec.MemoryMB * 1024 * 1024,
			NanoCPUs:  int64(spec.CPUs * 1e9),
			PidsLimit: &pidsLimit,
		},
	}

	reporter.EmitStatus("container_status", fmt.Sprintf("Starting container %s...", spec.Name), true)

	created, err := m.client.ContainerCreate(ctx, containerCfg, hostCfg, nil, nil, spec.Name)
	if err != nil {
		return "", fmt.Errorf("creating container %s: %w", spec.Name, err)
	}

	if err := m.client.ContainerStart(ctx, created.ID, container.StartOptions{}); err != nil {
		_ = m.client.ContainerRemove(ctx, created.ID, container.RemoveOptions{Force: true})
		return "", fmt.Errorf("starting container %s: %w", spec.Name, err)
	}

	inspected, err := m.client.ContainerInspect(ctx, created.ID)
	if err != nil {
		return "", fmt.Errorf("inspecting started container %s: %w", spec.Name, err)
	}

	hostPort, err := extractBoundHostPort(inspected, spec.ContainerPort)
	if err != nil {
		return "", fmt.Errorf("resolving host port for %s: %w", spec.Name, err)
	}
	endpoint := net.JoinHostPort("127.0.0.1", hostPort)

	m.attachContainerLogsOnce(created.ID, spec.Name)

	if m.prober != nil {
		if probeErr := m.prober(ctx, endpoint); probeErr != nil {
			return "", probeErr
		}
	}

	m.mu.Lock()
	m.running[spec.Name] = runningContainer{
		id:       created.ID,
		name:     spec.Name,
		endpoint: endpoint,
		adopted:  false,
	}
	m.mu.Unlock()

	reporter.EmitStatus("container_status", fmt.Sprintf("Container %s ready on %s", spec.Name, endpoint), true)
	return endpoint, nil
}

func extractBoundHostPort(insp container.InspectResponse, port nat.Port) (string, error) {
	if insp.NetworkSettings == nil {
		return "", fmt.Errorf("container NetworkSettings is nil")
	}
	bindings := insp.NetworkSettings.Ports[port]
	if len(bindings) == 0 || strings.TrimSpace(bindings[0].HostPort) == "" {
		return "", fmt.Errorf("no host port bound for %s", port)
	}
	return strings.TrimSpace(bindings[0].HostPort), nil
}

// StopAll explicitly stops and removes all tracked containers managed by this instance.
func (m *ContainerManager) StopAll(ctx context.Context) error {
	if m == nil || m.client == nil {
		return nil
	}
	if m.logCancel != nil {
		m.logCancel()
	}
	m.mu.Lock()
	snapshot := make([]runningContainer, 0, len(m.running))
	for _, rc := range m.running {
		snapshot = append(snapshot, rc)
	}
	m.running = make(map[string]runningContainer)
	m.tailedLogs = make(map[string]bool)
	m.mu.Unlock()

	timeoutSec := 5
	var firstErr error
	for _, rc := range snapshot {
		if err := m.client.ContainerStop(ctx, rc.id, container.StopOptions{Timeout: &timeoutSec}); err != nil && firstErr == nil {
			firstErr = err
		}
		_ = m.client.ContainerRemove(ctx, rc.id, container.RemoveOptions{Force: true})
	}
	return firstErr
}

// Close stops containers on shutdown only when SetStopOnClose(true) is configured;
// otherwise it detaches host log tailers and leaves warm plugin containers running for instant adoption on next boot.
func (m *ContainerManager) Close(ctx context.Context) error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	shouldStop := m.stopOnClose
	m.mu.Unlock()
	if !shouldStop {
		if m.logCancel != nil {
			m.logCancel()
		}
		return nil
	}
	return m.StopAll(ctx)
}
