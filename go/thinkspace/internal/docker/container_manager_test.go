package docker_test

import (
	"context"
	"errors"
	"testing"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/go-connections/nat"
	"github.com/tinywideclouds.com/thinkspace/internal/docker"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

type containerMockClient struct {
	fakeDockerClient
	listErr     error
	preexisting map[string]container.InspectResponse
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

	// 1. Offline daemon reports friendly error and zero pulls/builds/creates.
	offlineCli := &containerMockClient{
		listErr: errors.New(`error during connect: open //./pipe/docker_engine: The system cannot find the file specified.`),
	}
	offlineMgr := docker.NewContainerManager(nil, offlineCli, nil)
	inspOffline := offlineMgr.InspectThinkStateContainers(ctx, tsCfg)
	if inspOffline.DaemonReachable || inspOffline.Warm() || inspOffline.DaemonDetail != "could not connect to Docker — is it running?" {
		t.Fatalf("unexpected offline inspection: %+v", inspOffline)
	}

	// 2. Reachable daemon with cold containers reports DaemonReachable=true, Warm=false, and triggers 0 pulls/starts.
	coldCli := &containerMockClient{}
	coldMgr := docker.NewContainerManager(nil, coldCli, nil)
	inspCold := coldMgr.InspectThinkStateContainers(ctx, tsCfg)
	if !inspCold.DaemonReachable || inspCold.Warm() || len(coldCli.createdContainers) != 0 || coldCli.pullCalls != 0 {
		t.Fatalf("expected cold non-mutating inspection, got %+v", inspCold)
	}

	// 3. Both workbench-server and plugin container running -> Warm() == true with resolved loopback endpoints!
	warmCli := &containerMockClient{
		preexisting: map[string]container.InspectResponse{
			"thinkspace-workbench-server": {
				ContainerJSONBase: &container.ContainerJSONBase{ID: "wb-1", State: &container.State{Running: true}},
				Config:            &container.Config{Image: docker.DefaultWorkbenchImage},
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
	warmMgr := docker.NewContainerManager(nil, warmCli, nil)
	inspWarm := warmMgr.InspectThinkStateContainers(ctx, tsCfg)
	if !inspWarm.Warm() || inspWarm.WorkbenchEndpoint != "127.0.0.1:55051" || inspWarm.PluginEndpoint != "127.0.0.1:55052" {
		t.Fatalf("expected Warm() == true with both endpoints, got %+v", inspWarm)
	}
}

func TestContainerManager_AdoptsExistingRunningPluginBeforeSpinningUpNewOne(t *testing.T) {
	ctx := context.Background()
	mockCli := &containerMockClient{
		preexisting: map[string]container.InspectResponse{
			"thinkspace-plugin-golang": {
				ContainerJSONBase: &container.ContainerJSONBase{
					ID:    "existing-warm-go-1",
					State: &container.State{Running: true},
				},
				Config: &container.Config{
					Image: docker.DefaultGolangImage,
				},
				NetworkSettings: &container.NetworkSettings{
					NetworkSettingsBase: container.NetworkSettingsBase{
						Ports: nat.PortMap{
							"50052/tcp": []nat.PortBinding{{HostIP: "127.0.0.1", HostPort: "59999"}},
						},
					},
				},
			},
		},
	}

	mgr := docker.NewContainerManager(nil, mockCli, nil)
	mgr.SetReadinessProber(func(_ context.Context, _ string) error { return nil })

	goCfg := thinkstate.Config{
		Name:    "golang",
		Runtime: thinkstate.RuntimeContainer,
	}

	// Must adopt existing-warm-go-1 on 127.0.0.1:59999 with ZERO ContainerCreate or ContainerStart calls!
	ep, err := mgr.EnsurePlugin(ctx, goCfg, thinkspace.PullNever, nil)
	if err != nil {
		t.Fatalf("EnsurePlugin(adopt warm container) failed: %v", err)
	}
	if ep != "127.0.0.1:59999" {
		t.Errorf("expected adopted endpoint 127.0.0.1:59999, got %q", ep)
	}
	if len(mockCli.startedContainers) != 0 || len(mockCli.createdContainers) != 0 {
		t.Errorf("expected zero new container creations when adopting warm plugin, started=%v created=%v",
			mockCli.startedContainers, mockCli.createdContainers)
	}

	// Default Close() leaves warm containers running across server restarts
	if err := mgr.Close(ctx); err != nil {
		t.Fatalf("Close() failed: %v", err)
	}
	if len(mockCli.stoppedContainers) != 0 {
		t.Errorf("expected default Close() to leave warm containers running, stopped=%v", mockCli.stoppedContainers)
	}
}

func TestContainerManager_SpinsUpWhenMissingAndStopsWhenConfigured(t *testing.T) {
	ctx := context.Background()
	mockCli := &containerMockClient{}

	mgr := docker.NewContainerManager(nil, mockCli, nil)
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

	// Second call hits in-memory fast path
	goEndpoint2, err := mgr.EnsurePlugin(ctx, goCfg, thinkspace.PullAlways, nil)
	if err != nil || goEndpoint2 != goEndpoint || len(mockCli.startedContainers) != 2 {
		t.Errorf("expected running container reuse, started=%v", mockCli.startedContainers)
	}

	hc := mockCli.hostConfigs["cid-thinkspace-plugin-golang"]
	if hc == nil || hc.Resources.Memory != 1536*1024*1024 || len(hc.Mounts) != 2 {
		t.Errorf("expected memory cap and 2 volume mounts (/workspace + /go/pkg/mod), got %+v", hc)
	}

	if err := mgr.Close(ctx); err != nil {
		t.Fatalf("Close(SetStopOnClose=true) failed: %v", err)
	}
	if len(mockCli.stoppedContainers) != 2 {
		t.Errorf("expected both containers stopped when SetStopOnClose(true), stopped=%v", mockCli.stoppedContainers)
	}
}