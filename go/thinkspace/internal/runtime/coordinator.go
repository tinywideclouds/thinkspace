package runtime

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/tinywideclouds.com/docker/pkg/docker"
	"github.com/tinywideclouds.com/thinkspace/internal/runtime/rpc"
	rtthinkstate "github.com/tinywideclouds.com/thinkspace/internal/runtime/thinkstate"
	rtworkbench "github.com/tinywideclouds.com/thinkspace/internal/runtime/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	domainthinkstate "github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// ConfigStore abstracts config.Registry operations needed by Coordinator without creating a package cycle.
type ConfigStore interface {
	GetConfig(id string) (domainthinkstate.Config, bool)
	RegisterAdvertisedPluginYAML(rawYAML []byte, endpoint string, challengeSuffix string) ([]string, error)
}

// ContainerBuildHint aliases rtthinkstate.ContainerBuildHint for convenience on Coordinator methods.
type ContainerBuildHint = rtthinkstate.ContainerBuildHint

// PluginRegistrationReport summarizes what was registered and what runtimes are immediately usable.
type PluginRegistrationReport struct {
	RegisteredThinkStates []string                         `json:"registered_think_states"`
	ContainerState        thinkspace.ContainerProfileState `json:"container_state"`
	ContainerDetail       string                           `json:"container_detail,omitempty"`
	LocalSafeReady        bool                             `json:"local_safe_ready"`
	LocalFullReady        bool                             `json:"local_full_ready"`
}

// Coordinator is the single runtime authority unifying external ThinkState plugin registration,
// Docker container inspection/provisioning, and local vs. container readiness reporting.
type Coordinator struct {
	logger     *slog.Logger
	configs    ConfigStore
	containers *ContainerManager
	pool       *rpc.ConnectionPool
	dialer     rpc.Dialer
}

var _ rtthinkstate.PluginRegistrar = (*Coordinator)(nil)

func NewCoordinator(
	logger *slog.Logger,
	configs ConfigStore,
	containers *ContainerManager,
	pool *rpc.ConnectionPool,
) *Coordinator {
	if logger == nil {
		logger = slog.Default()
	}
	if pool == nil {
		pool = rpc.NewConnectionPool()
	}
	return &Coordinator{
		logger:     logger,
		configs:    configs,
		containers: containers,
		pool:       pool,
		dialer:     pool.Dial,
	}
}

// SetDialer overrides the gRPC dialer (useful for bufconn unit tests).
func (c *Coordinator) SetDialer(dialer rpc.Dialer) {
	if c != nil && dialer != nil {
		c.dialer = dialer
	}
}

func (c *Coordinator) Containers() *ContainerManager {
	if c == nil {
		return nil
	}
	return c.containers
}

func (c *Coordinator) Pool() *rpc.ConnectionPool {
	if c == nil {
		return nil
	}
	return c.pool
}

// ProbeRemoteRequirements checks ThinkState toolchain requirements against a containerized
// plugin endpoint via CheckRequirements RPC, falling back to WorkbenchFSService.ExecuteCommand
// on wbEndpoint when pluginEndpoint is empty.
func (c *Coordinator) ProbeRemoteRequirements(
	ctx context.Context,
	pluginEndpoint string,
	wbEndpoint string,
	containerSpaceID string,
	thinkStateID string,
	reqs []domainthinkstate.ToolchainRequirement,
	perCheckTimeout time.Duration,
) ([]domainthinkstate.RequirementCheckResult, bool, error) {
	if len(reqs) == 0 {
		return nil, true, nil
	}
	if c == nil || c.dialer == nil {
		return nil, false, fmt.Errorf("runtime coordinator gRPC dialer is not initialized")
	}
	if perCheckTimeout <= 0 {
		perCheckTimeout = domainthinkstate.DefaultRequirementProbeTimeout
	}

	if strings.TrimSpace(pluginEndpoint) != "" {
		return rtthinkstate.ProbePluginRequirements(
			ctx,
			c.dialer,
			pluginEndpoint,
			containerSpaceID,
			thinkStateID,
			reqs,
			perCheckTimeout,
		)
	}

	if trimmedWB := strings.TrimSpace(wbEndpoint); trimmedWB != "" {
		cc, err := c.dialer(trimmedWB)
		if err != nil {
			return nil, false, err
		}
		wbCli := rtworkbench.NewClient(containerSpaceID, cc)
		return domainthinkstate.ProbeRequirementsWithRunner(ctx, wbCli, reqs, perCheckTimeout), true, nil
	}

	return nil, false, nil
}

// ContainerInspector returns a thinkspace.ContainerInspector backed by this Coordinator's
// ContainerManager and remote requirement prober, shared by both ChatSession and ScaffoldAPI.
func (c *Coordinator) ContainerInspector() thinkspace.ContainerInspector {
	if c == nil || c.containers == nil {
		return nil
	}
	return func(
		ctx context.Context,
		spaceID string,
		rootID string,
		thinkStateID string,
		cfg domainthinkstate.Config,
	) thinkspace.ContainerRuntimeProfile {
		return c.InspectContainerProfileForRoot(ctx, spaceID, rootID, thinkStateID, cfg)
	}
}

// InspectContainerProfile performs a fast, read-only Docker readiness check for (thinkStateID, cfg).
func (c *Coordinator) InspectContainerProfile(
	ctx context.Context,
	thinkStateID string,
	cfg domainthinkstate.Config,
) thinkspace.ContainerRuntimeProfile {
	return c.InspectContainerProfileForRoot(ctx, "", "", thinkStateID, cfg)
}

// InspectContainerProfileForRoot performs a fast, read-only Docker readiness check and (when
// containers are already warm) verifies container-side toolchain alignment.
func (c *Coordinator) InspectContainerProfileForRoot(
	ctx context.Context,
	spaceID string,
	rootID string,
	thinkStateID string,
	cfg domainthinkstate.Config,
) thinkspace.ContainerRuntimeProfile {
	img := thinkspace.DefaultContainerImage(thinkStateID, cfg)
	activeCmds, _ := cfg.CommandsForLevel(domainthinkstate.VerifyLevelFull)

	if c == nil || c.containers == nil {
		return thinkspace.ContainerRuntimeProfile{
			Supported: true,
			State:     thinkspace.ContainerStateUnavailable,
			Ready:     false,
			Image:     img,
			Requirements: []domainthinkstate.RequirementCheckResult{
				{
					ID:          "docker",
					Name:        "Docker Engine",
					Satisfied:   false,
					Detail:      "Container runtime is not enabled on this server",
					InstallHint: "Start Docker Desktop or enable container support",
				},
			},
			ActiveCommands: activeCmds,
		}
	}

	insp := c.containers.InspectThinkStateContainers(ctx, cfg)
	daemonCheck := domainthinkstate.RequirementCheckResult{
		ID:          "docker",
		Name:        "Docker Engine",
		Satisfied:   insp.DaemonReachable,
		Detail:      insp.DaemonDetail,
		InstallHint: "Start Docker Desktop or ensure your user can access the Docker socket",
	}
	if !insp.DaemonReachable {
		if daemonCheck.Detail == "" {
			daemonCheck.Detail = "could not connect to Docker — is it running?"
		}
		return thinkspace.ContainerRuntimeProfile{
			Supported:      true,
			State:          thinkspace.ContainerStateUnavailable,
			Ready:          false,
			Image:          insp.Image,
			Requirements:   []domainthinkstate.RequirementCheckResult{daemonCheck},
			ActiveCommands: activeCmds,
		}
	}

	checks := []domainthinkstate.RequirementCheckResult{daemonCheck}
	if !insp.Warm() || c.dialer == nil {
		return thinkspace.ContainerRuntimeProfile{
			Supported:      true,
			State:          thinkspace.ContainerStateNeedsProvision,
			Ready:          true,
			Image:          insp.Image,
			Requirements:   checks,
			ActiveCommands: activeCmds,
		}
	}

	if len(cfg.Toolchain.Requirements) > 0 && strings.TrimSpace(spaceID) != "" {
		containerSpaceID := rtworkbench.ContainerSpaceID(spaceID, rootID)
		remoteChecks, supported, err := c.ProbeRemoteRequirements(
			ctx,
			insp.PluginEndpoint,
			insp.WorkbenchEndpoint,
			containerSpaceID,
			thinkStateID,
			cfg.Toolchain.Requirements,
			domainthinkstate.DefaultRequirementProbeTimeout,
		)
		if err == nil && supported {
			checks = append(checks, remoteChecks...)
			if !domainthinkstate.AllRequirementsSatisfied(remoteChecks) {
				return thinkspace.ContainerRuntimeProfile{
					Supported:      true,
					State:          thinkspace.ContainerStateMisaligned,
					Ready:          false,
					Image:          insp.Image,
					Requirements:   checks,
					ActiveCommands: activeCmds,
				}
			}
		}
	}

	return thinkspace.ContainerRuntimeProfile{
		Supported:      true,
		State:          thinkspace.ContainerStateReady,
		Ready:          true,
		Image:          insp.Image,
		Requirements:   checks,
		ActiveCommands: activeCmds,
	}
}

// RegisterPlugin implements rtthinkstate.PluginRegistrar for ControlServer.
func (c *Coordinator) RegisterPlugin(ctx context.Context, req rtthinkstate.RegistrationRequest) ([]string, error) {
	report, err := c.RegisterExternalPlugin(ctx, req.Endpoint, req.ThinkState, req.ContainerBuild)
	if err != nil {
		return nil, err
	}
	return report.RegisteredThinkStates, nil
}

// RegisterExternalPlugin probes a registering plugin's gRPC GetCapabilities endpoint,
// registers its advertised ThinkState YAML and optional local Docker build context,
// and immediately logs a read-only container + local toolchain readiness summary.
func (c *Coordinator) RegisterExternalPlugin(
	ctx context.Context,
	endpoint string,
	thinkStateHint string,
	buildHint *ContainerBuildHint,
) (PluginRegistrationReport, error) {
	if c == nil || c.configs == nil {
		return PluginRegistrationReport{}, fmt.Errorf("runtime coordinator config store is not initialized")
	}
	if c.dialer == nil {
		return PluginRegistrationReport{}, fmt.Errorf("runtime coordinator gRPC dialer is not initialized")
	}

	ep := strings.TrimSpace(endpoint)
	caps, probeErr := rtthinkstate.ProbeCapabilities(ctx, c.dialer, ep, thinkStateHint)
	if probeErr != nil {
		c.logger.WarnContext(ctx, "Failed probing registering plugin over gRPC", "endpoint", ep, "error", probeErr)
		return PluginRegistrationReport{}, &rtthinkstate.RegistrationError{
			StatusCode: http.StatusBadGateway,
			Message:    "Failed probing plugin gRPC endpoint: " + probeErr.Error(),
		}
	}

	yamlText := strings.TrimSpace(caps.DefaultConfigYAML)
	if yamlText == "" {
		return PluginRegistrationReport{}, &rtthinkstate.RegistrationError{
			StatusCode: http.StatusUnprocessableEntity,
			Message:    "Plugin capabilities did not advertise default_config_yaml",
		}
	}

	registered, regErr := c.configs.RegisterAdvertisedPluginYAML([]byte(yamlText), ep, caps.ChallengeFileSuffix)
	if regErr != nil {
		return PluginRegistrationReport{}, &rtthinkstate.RegistrationError{
			StatusCode: http.StatusUnprocessableEntity,
			Message:    "Invalid advertised plugin YAML: " + regErr.Error(),
		}
	}

	if buildHint != nil && c.containers != nil && c.containers.Images() != nil {
		ctxDir := strings.TrimSpace(buildHint.ContextDir)
		dfPath := strings.TrimSpace(buildHint.Dockerfile)
		imgRef := strings.TrimSpace(buildHint.Image)
		if imgRef == "" && len(registered) > 0 {
			imgRef = fmt.Sprintf("thinkspace/%s-plugin:latest", strings.ToLower(registered[0]))
		}
		if imgRef != "" && ctxDir != "" && dfPath != "" {
			c.containers.Images().RegisterBuildSource(imgRef, docker.NewDirectoryBuildSource(ctxDir, dfPath))
			c.logger.InfoContext(ctx, "🐳 Registered plugin-advertised container build source",
				"image", imgRef,
				"context_dir", ctxDir,
				"dockerfile", dfPath,
			)
		}
	}

	report := PluginRegistrationReport{
		RegisteredThinkStates: registered,
		ContainerState:        thinkspace.ContainerStateUnsupported,
	}

	if len(registered) > 0 {
		primaryID := registered[0]
		if cfg, ok := c.configs.GetConfig(primaryID); ok {
			if cfg.SupportsContainerRuntime() {
				prof := c.InspectContainerProfile(ctx, primaryID, cfg)
				report.ContainerState = prof.State
				if len(prof.Requirements) > 0 {
					report.ContainerDetail = prof.Requirements[0].Detail
				}
			}

			if len(cfg.Toolchain.Requirements) > 0 {
				checks := domainthinkstate.ProbeLocalRequirements(ctx, "", cfg.Toolchain.Requirements, domainthinkstate.DefaultRequirementProbeTimeout)
				safeChecks := domainthinkstate.FilterRequirementChecksForLevel(cfg.Toolchain.Requirements, checks, domainthinkstate.VerifyLevelSafe)
				fullChecks := domainthinkstate.FilterRequirementChecksForLevel(cfg.Toolchain.Requirements, checks, domainthinkstate.VerifyLevelFull)
				report.LocalSafeReady = domainthinkstate.AllRequirementsSatisfied(safeChecks)
				report.LocalFullReady = domainthinkstate.AllRequirementsSatisfied(fullChecks)
			} else {
				report.LocalSafeReady = true
				report.LocalFullReady = true
			}
		}
	}

	c.logger.InfoContext(ctx, "🔌 Registered external ThinkState plugin",
		"think_states", report.RegisteredThinkStates,
		"endpoint", ep,
		"containers", report.ContainerState,
		"container_detail", report.ContainerDetail,
		"local_safe_ready", report.LocalSafeReady,
		"local_full_ready", report.LocalFullReady,
	)

	return report, nil
}

// EnsureContainerReady starts or adopts the shared workbench-server and plugin containers for tsCfg.
func (c *Coordinator) EnsureContainerReady(
	ctx context.Context,
	tsCfg domainthinkstate.Config,
	policy thinkspace.ImagePolicy,
	emitter telemetry.Emitter,
) (wbEndpoint string, pluginEndpoint string, err error) {
	if c == nil || c.containers == nil {
		return "", "", fmt.Errorf("container runtime is not enabled on this server")
	}
	return c.containers.EnsureThinkStateEndpoints(ctx, tsCfg, policy, emitter)
}