package docker

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/docker/docker/api/types/build"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/api/types/volume"
	dockerclient "github.com/docker/docker/client"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// APIClient abstracts the Docker Engine operations used by ThinkSpace's container manager
// so unit tests can mock daemon responses without requiring a live Docker socket.
type APIClient interface {
	ImageInspectWithRaw(ctx context.Context, imageID string) (image.InspectResponse, []byte, error)
	ImagePull(ctx context.Context, refStr string, options image.PullOptions) (io.ReadCloser, error)
	ImageBuild(ctx context.Context, buildContext io.Reader, options build.ImageBuildOptions) (build.ImageBuildResponse, error)
	VolumeCreate(ctx context.Context, options volume.CreateOptions) (volume.Volume, error)
	VolumeInspect(ctx context.Context, volumeID string) (volume.Volume, error)
	ContainerCreate(
		ctx context.Context,
		config *container.Config,
		hostConfig *container.HostConfig,
		networkingConfig *network.NetworkingConfig,
		platform *ocispec.Platform,
		containerName string,
	) (container.CreateResponse, error)
	ContainerStart(ctx context.Context, containerID string, options container.StartOptions) error
	ContainerStop(ctx context.Context, containerID string, options container.StopOptions) error
	ContainerRemove(ctx context.Context, containerID string, options container.RemoveOptions) error
	ContainerInspect(ctx context.Context, containerID string) (container.InspectResponse, error)
	ContainerLogs(ctx context.Context, containerID string, options container.LogsOptions) (io.ReadCloser, error)
	ContainerList(ctx context.Context, options container.ListOptions) ([]container.Summary, error)
}

// Pinger is optionally implemented by APIClient adapters to report the Docker daemon version cleanly.
type Pinger interface {
	PingDaemon(ctx context.Context) (string, error)
}

type sdkClientAdapter struct {
	raw *dockerclient.Client
}

func (a *sdkClientAdapter) PingDaemon(ctx context.Context) (string, error) {
	ping, err := a.raw.Ping(ctx)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(ping.APIVersion) != "" {
		return "Docker API v" + strings.TrimSpace(ping.APIVersion), nil
	}
	return "Docker Engine reachable", nil
}

func (a *sdkClientAdapter) ImageInspectWithRaw(ctx context.Context, imageID string) (image.InspectResponse, []byte, error) {
	return a.raw.ImageInspectWithRaw(ctx, imageID)
}

func (a *sdkClientAdapter) ImagePull(ctx context.Context, refStr string, options image.PullOptions) (io.ReadCloser, error) {
	return a.raw.ImagePull(ctx, refStr, options)
}

func (a *sdkClientAdapter) ImageBuild(ctx context.Context, buildContext io.Reader, options build.ImageBuildOptions) (build.ImageBuildResponse, error) {
	return a.raw.ImageBuild(ctx, buildContext, options)
}

func (a *sdkClientAdapter) VolumeCreate(ctx context.Context, options volume.CreateOptions) (volume.Volume, error) {
	return a.raw.VolumeCreate(ctx, options)
}

func (a *sdkClientAdapter) VolumeInspect(ctx context.Context, volumeID string) (volume.Volume, error) {
	return a.raw.VolumeInspect(ctx, volumeID)
}

func (a *sdkClientAdapter) ContainerCreate(
	ctx context.Context,
	config *container.Config,
	hostConfig *container.HostConfig,
	networkingConfig *network.NetworkingConfig,
	platform *ocispec.Platform,
	containerName string,
) (container.CreateResponse, error) {
	return a.raw.ContainerCreate(ctx, config, hostConfig, networkingConfig, platform, containerName)
}

func (a *sdkClientAdapter) ContainerStart(ctx context.Context, containerID string, options container.StartOptions) error {
	return a.raw.ContainerStart(ctx, containerID, options)
}

func (a *sdkClientAdapter) ContainerStop(ctx context.Context, containerID string, options container.StopOptions) error {
	return a.raw.ContainerStop(ctx, containerID, options)
}

func (a *sdkClientAdapter) ContainerRemove(ctx context.Context, containerID string, options container.RemoveOptions) error {
	return a.raw.ContainerRemove(ctx, containerID, options)
}

func (a *sdkClientAdapter) ContainerInspect(ctx context.Context, containerID string) (container.InspectResponse, error) {
	return a.raw.ContainerInspect(ctx, containerID)
}

func (a *sdkClientAdapter) ContainerLogs(ctx context.Context, containerID string, options container.LogsOptions) (io.ReadCloser, error) {
	return a.raw.ContainerLogs(ctx, containerID, options)
}

func (a *sdkClientAdapter) ContainerList(ctx context.Context, options container.ListOptions) ([]container.Summary, error) {
	return a.raw.ContainerList(ctx, options)
}

// NewClientFromEnv creates an APIClient connected to the local Docker daemon via standard environment/socket defaults.
func NewClientFromEnv() (APIClient, error) {
	raw, err := dockerclient.NewClientWithOpts(dockerclient.FromEnv, dockerclient.WithAPIVersionNegotiation())
	if err != nil {
		return nil, err
	}
	return &sdkClientAdapter{raw: raw}, nil
}

// IsDaemonConnectionError reports whether err indicates an unreachable or stopped Docker Engine daemon.
func IsDaemonConnectionError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "error during connect") ||
		strings.Contains(lower, "docker_engine") ||
		strings.Contains(lower, "docker.sock") ||
		strings.Contains(lower, "cannot connect to the docker daemon") ||
		strings.Contains(lower, "is the docker daemon running")
}

// FriendlyError converts raw Docker daemon socket/pipe connection errors into a concise,
// user-facing message while leaving other errors unchanged.
func FriendlyError(err error) error {
	if err == nil {
		return nil
	}
	if IsDaemonConnectionError(err) {
		return errors.New("could not connect to Docker — is it running?")
	}
	return err
}