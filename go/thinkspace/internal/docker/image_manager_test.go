package docker_test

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
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/docker"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

type fakeDockerClient struct {
	inspectErr  error
	pullCalls   int
	buildCalls  int
	pullStream  string
	buildStream string

	createdVolumes    []string
	createdContainers map[string]*container.Config
	hostConfigs       map[string]*container.HostConfig
	startedContainers []string
	stoppedContainers []string
	removedContainers []string
	assignedPorts     map[string]string
}

func (f *fakeDockerClient) ImageInspectWithRaw(_ context.Context, _ string) (image.InspectResponse, []byte, error) {
	if f.inspectErr != nil {
		return image.InspectResponse{}, nil, f.inspectErr
	}
	return image.InspectResponse{ID: "sha256:cached"}, nil, nil
}

func (f *fakeDockerClient) ImagePull(_ context.Context, _ string, _ image.PullOptions) (io.ReadCloser, error) {
	f.pullCalls++
	return io.NopCloser(strings.NewReader(f.pullStream)), nil
}

func (f *fakeDockerClient) ImageBuild(_ context.Context, _ io.Reader, _ build.ImageBuildOptions) (build.ImageBuildResponse, error) {
	f.buildCalls++
	return build.ImageBuildResponse{
		Body: io.NopCloser(strings.NewReader(f.buildStream)),
	}, nil
}

func (f *fakeDockerClient) VolumeCreate(_ context.Context, opts volume.CreateOptions) (volume.Volume, error) {
	f.createdVolumes = append(f.createdVolumes, opts.Name)
	return volume.Volume{Name: opts.Name}, nil
}

func (f *fakeDockerClient) VolumeInspect(_ context.Context, name string) (volume.Volume, error) {
	for _, v := range f.createdVolumes {
		if v == name {
			return volume.Volume{Name: name}, nil
		}
	}
	return volume.Volume{}, errors.New("volume not found")
}

func (f *fakeDockerClient) ContainerCreate(_ context.Context, cfg *container.Config, hc *container.HostConfig, _ *network.NetworkingConfig, _ *ocispec.Platform, name string) (container.CreateResponse, error) {
	if f.createdContainers == nil {
		f.createdContainers = make(map[string]*container.Config)
	}
	if f.hostConfigs == nil {
		f.hostConfigs = make(map[string]*container.HostConfig)
	}
	id := "cid-" + name
	f.createdContainers[id] = cfg
	f.hostConfigs[id] = hc
	return container.CreateResponse{ID: id}, nil
}

func (f *fakeDockerClient) ContainerStart(_ context.Context, id string, _ container.StartOptions) error {
	f.startedContainers = append(f.startedContainers, id)
	return nil
}

func (f *fakeDockerClient) ContainerStop(_ context.Context, id string, _ container.StopOptions) error {
	f.stoppedContainers = append(f.stoppedContainers, id)
	return nil
}

func (f *fakeDockerClient) ContainerRemove(_ context.Context, id string, _ container.RemoveOptions) error {
	f.removedContainers = append(f.removedContainers, id)
	return nil
}

func (f *fakeDockerClient) ContainerInspect(_ context.Context, id string) (container.InspectResponse, error) {
	if _, ok := f.createdContainers[id]; !ok {
		return container.InspectResponse{}, errors.New("not found")
	}
	port := "55001"
	if f.assignedPorts != nil && f.assignedPorts[id] != "" {
		port = f.assignedPorts[id]
	}
	return container.InspectResponse{
		ContainerJSONBase: &container.ContainerJSONBase{
			ID: id,
			State: &container.State{
				Running: true,
			},
		},
		NetworkSettings: &container.NetworkSettings{
			NetworkSettingsBase: container.NetworkSettingsBase{},
		},
	}, portInspectOverride(id, port)
}

func portInspectOverride(_ string, _ string) error { return nil }

func (f *fakeDockerClient) ContainerLogs(_ context.Context, _ string, _ container.LogsOptions) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("")), nil
}

func (f *fakeDockerClient) ContainerList(_ context.Context, _ container.ListOptions) ([]container.Summary, error) {
	return nil, nil
}

type stubApprover struct {
	allow bool
	calls int
}

func (a *stubApprover) ApproveImageAction(_ context.Context, _ string, _ docker.ImageAction) (bool, error) {
	a.calls++
	return a.allow, nil
}

func TestImageManager_PoliciesPullAndLocalBuild(t *testing.T) {
	ctx := context.Background()
	imgRef := "thinkspace/golang-plugin:latest"

	cachedClient := &fakeDockerClient{}
	cachedMgr := docker.NewImageManager(cachedClient, nil)
	if err := cachedMgr.EnsureImage(ctx, imgRef, thinkspace.PullAlways, nil); err != nil {
		t.Fatalf("EnsureImage(cached) failed: %v", err)
	}
	if cachedClient.pullCalls != 0 || cachedClient.buildCalls != 0 {
		t.Errorf("expected no pull or build when image is already cached")
	}

	missingClient := &fakeDockerClient{
		inspectErr: errors.New("not found"),
		pullStream: `{"status":"Pulling fs layer","id":"abc"}`,
	}
	neverMgr := docker.NewImageManager(missingClient, nil)
	if err := neverMgr.EnsureImage(ctx, imgRef, thinkspace.PullNever, nil); err == nil {
		t.Fatalf("expected error for PullNever when image is missing")
	}

	app := &stubApprover{allow: false}
	approveMgr := docker.NewImageManager(missingClient, app)
	if err := approveMgr.EnsureImage(ctx, imgRef, thinkspace.PullOnApprove, nil); err == nil || app.calls != 1 {
		t.Fatalf("expected approver to decline missing image (calls=%d, err=%v)", app.calls, err)
	}

	em := &recordingEmitter{}
	rep := docker.NewProgressReporter(em, 0)
	if err := approveMgr.EnsureImage(ctx, imgRef, thinkspace.PullAlways, rep); err != nil {
		t.Fatalf("EnsureImage(PullAlways) failed: %v", err)
	}
	if missingClient.pullCalls != 1 {
		t.Errorf("expected 1 pull call, got %d", missingClient.pullCalls)
	}

	missingClient.buildStream = `{"stream":"Step 1/2 : FROM golang:1.27\n"}`
	approveMgr.RegisterBuildSource(imgRef, func(_ context.Context, _ string) (io.Reader, string, error) {
		return strings.NewReader("tar-bytes"), "Dockerfile.golang-plugin", nil
	})
	if err := approveMgr.EnsureImage(ctx, imgRef, thinkspace.PullAlways, rep); err != nil {
		t.Fatalf("EnsureImage(local build) failed: %v", err)
	}
	if missingClient.buildCalls != 1 {
		t.Errorf("expected 1 local build call, got %d", missingClient.buildCalls)
	}
}
