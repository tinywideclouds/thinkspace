package runtime_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/docker/docker/api/types/build"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/api/types/volume"
	"github.com/docker/go-connections/nat"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/runtime"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

type containerMockClient struct {
	listErr           error
	pullCalls         int
	preexisting       map[string]container.InspectResponse
	createdVolumes    []string
	createdContainers map[string]*container.Config
	hostConfigs       map[string]*container.HostConfig
	startedContainers []string
	stoppedContainers []string
}

func (m *containerMockClient) ImageInspectWithRaw(_ context.Context, _ string) (image.InspectResponse, []byte, error) {
	return image.InspectResponse{ID: "sha256:cached"}, nil, nil
}
func (m *containerMockClient) ImagePull(_ context.Context, _ string, _ image.PullOptions) (io.ReadCloser, error) {
	m.pullCalls++
	return io.NopCloser(strings.NewReader("")), nil
}
func (m *containerMockClient) ImageBuild(_ context.Context, _ io.Reader, _ build.ImageBuildOptions) (build.ImageBuildResponse, error) {
	return build.ImageBuildResponse{Body: io.NopCloser(strings.NewReader(""))}, nil
}
func (m *containerMockClient) VolumeCreate(_ context.Context, opts volume.CreateOptions) (volume.Volume, error) {
	m.createdVolumes = append(m.createdVolumes, opts.Name)
	return volume.Volume{Name: opts.Name}, nil
}
func (m *containerMockClient) VolumeInspect(_ context.Context, name string) (volume.Volume, error) {
	for _, v := range m.createdVolumes {
		if v == name {
			return volume.Volume{Name: name}, nil
		}
	}
	return volume.Volume{}, errors.New("volume not found")
}
func (m *containerMockClient) ContainerCreate(_ context.Context, cfg *container.Config, hc *container.HostConfig, _ *network.NetworkingConfig, _ *ocispec.Platform, name string) (container.CreateResponse, error) {
	if m.createdContainers == nil {
		m.createdContainers = make(map[string]*container.Config)
	}
	if m.hostConfigs == nil {
		m.hostConfigs = make(map[string]*container.HostConfig)
	}
	id := "cid-" + name
	m.createdContainers[id] = cfg
	m.hostConfigs[id] = hc
	return container.CreateResponse{ID: id}, nil
}
func (m *containerMockClient) ContainerStart(_ context.Context, id string, _ container.StartOptions) error {
	m.startedContainers = append(m.startedContainers, id)
	return nil
}
func (m *containerMockClient) ContainerStop(_ context.Context, id string, _ container.StopOptions) error {
	m.stoppedContainers = append(m.stoppedContainers, id)
	return nil
}
func (m *containerMockClient) ContainerRemove(_ context.Context, _ string, _ container.RemoveOptions) error {
	return nil
}
func (m *containerMockClient) ContainerLogs(_ context.Context, _ string, _ container.LogsOptions) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("")), nil
}
func (m *containerMockClient) ContainerList(_ context.Context, _ container.ListOptions) ([]container.Summary, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	return nil, nil
}
func (m *containerMockClient) ContainerInspect(_ context.Context, idOrName string) (container.InspectResponse, error) {
	if m.preexisting != nil {
		if pre, ok := m.preexisting[idOrName]; ok {
			return pre, nil
		}
	}
	if m.createdContainers == nil {
		return container.InspectResponse{}, errors.New("not found")
	}
	if _, ok := m.createdContainers[idOrName]; !ok {
		return container.InspectResponse{}, errors.New("not found")
	}

	port := "55101"
	portKey := nat.Port("50051/tcp")
	if idOrName == "cid-thinkspace-plugin-golang" {
		port = "55102"
		portKey = nat.Port("50052/tcp")
	}
	return container.InspectResponse{
		ContainerJSONBase: &container.ContainerJSONBase{
			ID:    idOrName,
			State: &container.State{Running: true},
		},
		Config: &container.Config{
			Image: m.createdContainers[idOrName].Image,
		},
		NetworkSettings: &container.NetworkSettings{
			NetworkSettingsBase: container.NetworkSettingsBase{
				Ports: nat.PortMap{
					portKey: []nat.PortBinding{{HostIP: "127.0.0.1", HostPort: port}},
				},
			},
		},
	}, nil
}

func TestContainerManager_InspectThinkStateContainersWithoutMutatingOrPulling(t *testing.T) {
	ctx := context.Background()
	tsCfg := thinkstate.Config{
		Name:    "typescript",
		Driver:  "plugin",
		Runtime: thinkstate.RuntimeContainer,
		Plugin:  thinkstate.PluginConfig{Image: "thinkspace/typescript-plugin:latest"},
	}

	offlineCli := &containerMockClient{
		listErr: errors.New(`error during connect: open //./pipe/docker_engine: The system cannot find the file specified.`),
	}
	offlineMgr := runtime.NewContainerManager(nil, offlineCli, nil)
	inspOffline := offlineMgr.InspectThinkStateContainers(ctx, tsCfg)
	if inspOffline.DaemonReachable || inspOffline.Warm() || inspOffline.DaemonDetail != "could not connect to Docker — is it running?" {
		t.Fatalf("unexpected offline inspection: %+v", inspOffline)
	}

	coldCli := &containerMockClient{}
	coldMgr := runtime.NewContainerManager(nil, coldCli, nil)
	inspCold := coldMgr.InspectThinkStateContainers(ctx, tsCfg)
	if !inspCold.DaemonReachable || inspCold.Warm() || len(coldCli.createdContainers) != 0 || coldCli.pullCalls != 0 {
		t.Fatalf("expected cold non-mutating inspection, got %+v", inspCold)
	}

	warmCli := &containerMockClient{
		preexisting: map[string]container.InspectResponse{
			"thinkspace-workbench-server": {
				ContainerJSONBase: &container.ContainerJSONBase{ID: "wb-1", State: &container.State{Running: true}},
				Config:            &container.Config{Image: runtime.DefaultWorkbenchImage},
				NetworkSettings: &container.NetworkSettings{
					NetworkSettingsBase: container.NetworkSettingsBase{
						Ports: nat.PortMap{"50051/tcp": []nat.PortBinding{{HostIP: "127.0.0.1", HostPort: "55051"}}},
					},
				},
			},
			"thinkspace-plugin-typescript": {
				ContainerJSONBase: &container.ContainerJSONBase{ID: "ts-1", State: &container.State{Running: true}},
				Config:            &container.Config{Image: "thinkspace/typescript-plugin:latest"},
				NetworkSettings: &container.NetworkSettings{
					NetworkSettingsBase: container.NetworkSettingsBase{
						Ports: nat.PortMap{"50052/tcp": []nat.PortBinding{{HostIP: "127.0.0.1", HostPort: "55052"}}},
					},
				},
			},
		},
	}
	warmMgr := runtime.NewContainerManager(nil, warmCli, nil)
	inspWarm := warmMgr.InspectThinkStateContainers(ctx, tsCfg)
	if !inspWarm.Warm() || inspWarm.WorkbenchEndpoint != "127.0.0.1:55051" || inspWarm.PluginEndpoint != "127.0.0.1:55052" {
		t.Fatalf("expected Warm() == true with both endpoints, got %+v", inspWarm)
	}
}

func TestContainerManager_AdoptsExistingAndSpinsUpWhenMissing(t *testing.T) {
	ctx := context.Background()
	mockCli := &containerMockClient{}

	mgr := runtime.NewContainerManager(nil, mockCli, nil)
	mgr.SetStopOnClose(true)
	mgr.SetReadinessProber(func(_ context.Context, _ string) error { return nil })

	wbEndpoint, err := mgr.EnsureWorkbenchServer(ctx, thinkspace.PullAlways, nil)
	if err != nil || wbEndpoint != "127.0.0.1:55101" {
		t.Fatalf("EnsureWorkbenchServer = %q, err=%v", wbEndpoint, err)
	}

	goCfg := thinkstate.Config{
		Name:    "golang",
		Driver:  "golang",
		Runtime: thinkstate.RuntimeContainer,
		Plugin: thinkstate.PluginConfig{
			MemoryMB: 1536,
			CPUs:     1.5,
		},
	}
	goEndpoint, err := mgr.EnsurePlugin(ctx, goCfg, thinkspace.PullAlways, nil)
	if err != nil || goEndpoint != "127.0.0.1:55102" {
		t.Fatalf("EnsurePlugin(golang) = %q, err=%v", goEndpoint, err)
	}

	if err := mgr.Close(ctx); err != nil {
		t.Fatalf("Close(SetStopOnClose=true) failed: %v", err)
	}
	if len(mockCli.stoppedContainers) != 2 {
		t.Errorf("expected both containers stopped when SetStopOnClose(true), stopped=%v", mockCli.stoppedContainers)
	}
}