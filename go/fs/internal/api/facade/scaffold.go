package facade

import (
	"strings"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

type ThinkStateScaffoldPreview struct {
	SpaceID                    string
	SourceRoot                 string
	ThinkState                 string
	DefaultRuntime             thinkstate.Runtime
	SpaceRuntime               thinkstate.Runtime
	LocalSafeMode              bool
	Image                      string
	ScaffoldDirectories        []string
	ConfigTargetPath           string
	ConfigExistsOnDisk         bool
	ConfigYAML                 string
	DefaultConfigYAML          string
	VerifyCommands             []string
	LocalSafeVerifyCommands    []string
	SkippedInLocalSafeCommands []string
	DockerAvailable            bool
}

type SaveThinkStateConfigInput struct {
	SourceRoot      string
	ConfigYAML      string
	SelectedRuntime thinkstate.Runtime
	LocalSafeMode   *bool
}

type ContainerReadinessStatus struct {
	SpaceID    string
	SourceRoot string
	ThinkState string
	Ready      bool
	Endpoint   string
	Image      string
	Message    string
}

func MarshalRESTScaffoldPreview(p ThinkStateScaffoldPreview) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.ThinkStateScaffoldPreview{
		SpaceId:                    p.SpaceID,
		SourceRoot:                 p.SourceRoot,
		ThinkState:                 p.ThinkState,
		DefaultRuntime:             mapRuntimeKindToProto(string(p.DefaultRuntime)),
		SpaceRuntime:               mapRuntimeKindToProto(string(p.SpaceRuntime)),
		LocalSafeMode:              p.LocalSafeMode,
		Image:                      p.Image,
		ScaffoldDirectories:        append([]string(nil), p.ScaffoldDirectories...),
		ConfigTargetPath:           p.ConfigTargetPath,
		ConfigExistsOnDisk:         p.ConfigExistsOnDisk,
		ConfigYaml:                 p.ConfigYAML,
		DefaultConfigYaml:          p.DefaultConfigYAML,
		VerifyCommands:             append([]string(nil), p.VerifyCommands...),
		LocalSafeVerifyCommands:    append([]string(nil), p.LocalSafeVerifyCommands...),
		SkippedInLocalSafeCommands: append([]string(nil), p.SkippedInLocalSafeCommands...),
		DockerAvailable:            p.DockerAvailable,
	})
}

func UnmarshalRESTScaffoldPreview(data []byte) (ThinkStateScaffoldPreview, error) {
	var msg pb.ThinkStateScaffoldPreview
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return ThinkStateScaffoldPreview{}, err
	}
	return ThinkStateScaffoldPreview{
		SpaceID:                    msg.SpaceId,
		SourceRoot:                 msg.SourceRoot,
		ThinkState:                 msg.ThinkState,
		DefaultRuntime:             mapRuntimeKindFromProto(msg.DefaultRuntime),
		SpaceRuntime:               mapRuntimeKindFromProto(msg.SpaceRuntime),
		LocalSafeMode:              msg.LocalSafeMode,
		Image:                      msg.Image,
		ScaffoldDirectories:        append([]string(nil), msg.ScaffoldDirectories...),
		ConfigTargetPath:           msg.ConfigTargetPath,
		ConfigExistsOnDisk:         msg.ConfigExistsOnDisk,
		ConfigYAML:                 msg.ConfigYaml,
		DefaultConfigYAML:          msg.DefaultConfigYaml,
		VerifyCommands:             append([]string(nil), msg.VerifyCommands...),
		LocalSafeVerifyCommands:    append([]string(nil), msg.LocalSafeVerifyCommands...),
		SkippedInLocalSafeCommands: append([]string(nil), msg.SkippedInLocalSafeCommands...),
		DockerAvailable:            msg.DockerAvailable,
	}, nil
}

func MarshalRESTSaveThinkStateConfigRequest(in SaveThinkStateConfigInput) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.SaveThinkStateConfigRequest{
		SourceRoot:      in.SourceRoot,
		ConfigYaml:      in.ConfigYAML,
		SelectedRuntime: mapRuntimeKindToProto(string(in.SelectedRuntime)),
		LocalSafeMode:   in.LocalSafeMode,
	})
}

func UnmarshalRESTSaveThinkStateConfigRequest(data []byte) (SaveThinkStateConfigInput, error) {
	var msg pb.SaveThinkStateConfigRequest
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return SaveThinkStateConfigInput{}, err
	}
	return SaveThinkStateConfigInput{
		SourceRoot:      strings.TrimSpace(msg.SourceRoot),
		ConfigYAML:      msg.ConfigYaml,
		SelectedRuntime: mapRuntimeKindFromProto(msg.SelectedRuntime),
		LocalSafeMode:   msg.LocalSafeMode,
	}, nil
}

func MarshalRESTContainerReadiness(st ContainerReadinessStatus) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.ContainerReadinessResponse{
		SpaceId:    st.SpaceID,
		SourceRoot: st.SourceRoot,
		ThinkState: st.ThinkState,
		Ready:      st.Ready,
		Endpoint:   st.Endpoint,
		Image:      st.Image,
		Message:    st.Message,
	})
}

func UnmarshalRESTContainerReadiness(data []byte) (ContainerReadinessStatus, error) {
	var msg pb.ContainerReadinessResponse
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return ContainerReadinessStatus{}, err
	}
	return ContainerReadinessStatus{
		SpaceID:    msg.SpaceId,
		SourceRoot: msg.SourceRoot,
		ThinkState: msg.ThinkState,
		Ready:      msg.Ready,
		Endpoint:   msg.Endpoint,
		Image:      msg.Image,
		Message:    msg.Message,
	}, nil
}
