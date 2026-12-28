package docker

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/docker/docker/api/types/build"
	"github.com/docker/docker/api/types/image"
)

// ImagePolicy controls how missing Docker images are obtained.
type ImagePolicy string

const (
	ImagePolicyUnspecified ImagePolicy = ""
	PullAlways             ImagePolicy = "always"
	PullOnApprove          ImagePolicy = "on_approve"
	PullNever              ImagePolicy = "never"
)

func NormalizeImagePolicy(raw ImagePolicy) ImagePolicy {
	switch ImagePolicy(strings.ToLower(strings.TrimSpace(string(raw)))) {
	case PullAlways:
		return PullAlways
	case PullOnApprove:
		return PullOnApprove
	case PullNever:
		return PullNever
	default:
		return ImagePolicyUnspecified
	}
}

// ImageAction describes whether an image operation is pulling from a registry or building locally.
type ImageAction string

const (
	ActionPull  ImageAction = "pull"
	ActionBuild ImageAction = "build"
)

// Approver is an optional gate for ImagePolicy == PullOnApprove.
// Returning false (or an error) aborts image acquisition cleanly.
type Approver interface {
	ApproveImageAction(ctx context.Context, imageRef string, action ImageAction) (bool, error)
}

// BuildSource provides a tar build context reader and Dockerfile path for local image builds.
type BuildSource func(ctx context.Context, imageRef string) (buildContext io.Reader, dockerfile string, err error)

// ImageManager checks local Docker image availability and pulls or builds images
// according to ImagePolicy while streaming progress via ProgressReporter.
type ImageManager struct {
	client       APIClient
	approver     Approver
	buildSources map[string]BuildSource
	mu           sync.RWMutex
}

func NewImageManager(client APIClient, approver Approver) *ImageManager {
	return &ImageManager{
		client:       client,
		approver:     approver,
		buildSources: make(map[string]BuildSource),
	}
}

func (m *ImageManager) RegisterBuildSource(imageRef string, src BuildSource) {
	key := strings.TrimSpace(imageRef)
	if key == "" || src == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.buildSources[key] = src
}

func (m *ImageManager) HasBuildSource(imageRef string) bool {
	_, ok := m.getBuildSource(imageRef)
	return ok
}

func (m *ImageManager) getBuildSource(imageRef string) (BuildSource, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	src, ok := m.buildSources[strings.TrimSpace(imageRef)]
	return src, ok
}

// EnsureImage guarantees imageRef is present locally, honoring policy and emitting progress updates.
func (m *ImageManager) EnsureImage(
	ctx context.Context,
	imageRef string,
	policy ImagePolicy,
	reporter *ProgressReporter,
) error {
	ref := strings.TrimSpace(imageRef)
	if ref == "" {
		return fmt.Errorf("docker image reference is empty")
	}
	if m == nil || m.client == nil {
		return fmt.Errorf("docker client is nil")
	}

	if _, _, err := m.client.ImageInspectWithRaw(ctx, ref); err == nil {
		return nil
	}

	effectivePolicy := NormalizeImagePolicy(policy)
	if effectivePolicy == ImagePolicyUnspecified {
		effectivePolicy = PullAlways
	}

	if effectivePolicy == PullNever {
		msg := fmt.Sprintf("Docker image %q is not present locally and image_policy is set to 'never'", ref)
		reporter.EmitStatus("container_error", msg, true)
		return fmt.Errorf("%s", msg)
	}

	buildSrc, hasBuildSrc := m.getBuildSource(ref)
	action := ActionPull
	if hasBuildSrc {
		action = ActionBuild
	}

	if effectivePolicy == PullOnApprove {
		if m.approver == nil {
			return fmt.Errorf("docker image %q is missing and image_policy is 'on_approve' with no approver configured", ref)
		}
		approved, appErr := m.approver.ApproveImageAction(ctx, ref, action)
		if appErr != nil {
			return fmt.Errorf("image approval check for %q: %w", ref, appErr)
		}
		if !approved {
			return fmt.Errorf("docker %s for %q declined by user", action, ref)
		}
	}

	if hasBuildSrc {
		buildCtxReader, dockerfilePath, srcErr := buildSrc(ctx, ref)
		if srcErr != nil {
			return fmt.Errorf("preparing build context for %q: %w", ref, srcErr)
		}
		reporter.EmitStatus("container_status", fmt.Sprintf("Building Docker image %s...", ref), true)

		buildResp, buildErr := m.client.ImageBuild(ctx, buildCtxReader, build.ImageBuildOptions{
			Tags:       []string{ref},
			Dockerfile: dockerfilePath,
			Remove:     true,
		})
		if buildErr != nil {
			return fmt.Errorf("building Docker image %q: %w", ref, buildErr)
		}
		if streamErr := reporter.ConsumeStream(buildResp.Body, ref, "build"); streamErr != nil {
			return streamErr
		}
		reporter.EmitStatus("container_status", fmt.Sprintf("Built Docker image %s", ref), true)
		return nil
	}

	reporter.EmitStatus("container_status", fmt.Sprintf("Pulling Docker image %s...", ref), true)
	pullStream, pullErr := m.client.ImagePull(ctx, ref, image.PullOptions{})
	if pullErr != nil {
		return fmt.Errorf("pulling Docker image %q: %w", ref, pullErr)
	}
	if streamErr := reporter.ConsumeStream(pullStream, ref, "pull"); streamErr != nil {
		return streamErr
	}
	reporter.EmitStatus("container_status", fmt.Sprintf("Pulled Docker image %s", ref), true)
	return nil
}