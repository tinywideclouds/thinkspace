package facade

import (
	"strings"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

type SaveThinkStateConfigInput struct {
	SourceRoot      string
	SelectedRuntime thinkstate.Runtime
	LocalVerify     thinkstate.LocalVerifyLevel
	ConfigYAML      string
}

type ContainerReadinessStatus struct {
	SpaceID      string
	SourceRoot   string
	ThinkState   string
	Ready        bool
	State        thinkspace.ContainerProfileState
	Endpoint     string
	Image        string
	Message      string
	Requirements []thinkstate.RequirementCheckResult
}

func mapRequirementChecksToProto(checks []thinkstate.RequirementCheckResult) []*pb.RequirementCheck {
	if len(checks) == 0 {
		return nil
	}
	out := make([]*pb.RequirementCheck, 0, len(checks))
	for _, c := range checks {
		out = append(out, &pb.RequirementCheck{
			Id:          c.ID,
			Name:        c.Name,
			Satisfied:   c.Satisfied,
			Detail:      c.Detail,
			InstallHint: c.InstallHint,
		})
	}
	return out
}

func mapRequirementChecksFromProto(pbChecks []*pb.RequirementCheck) []thinkstate.RequirementCheckResult {
	if len(pbChecks) == 0 {
		return nil
	}
	out := make([]thinkstate.RequirementCheckResult, 0, len(pbChecks))
	for _, c := range pbChecks {
		if c == nil {
			continue
		}
		out = append(out, thinkstate.RequirementCheckResult{
			ID:          c.Id,
			Name:        c.Name,
			Satisfied:   c.Satisfied,
			Detail:      c.Detail,
			InstallHint: c.InstallHint,
		})
	}
	return out
}

func mapScaffoldSpecToProto(s thinkspace.ScaffoldSpec) *pb.ThinkStateScaffoldSpec {
	localProfiles := make([]*pb.LocalVerifyProfile, 0, len(s.LocalProfiles))
	for _, lp := range s.LocalProfiles {
		localProfiles = append(localProfiles, &pb.LocalVerifyProfile{
			Level:             mapLocalVerifyLevelToProto(lp.Level),
			Ready:             lp.Ready,
			SupportsChallenge: lp.SupportsChallenge,
			Requirements:      mapRequirementChecksToProto(lp.Requirements),
			ActiveCommands:    append([]string(nil), lp.ActiveCommands...),
			SkippedCommands:   append([]string(nil), lp.SkippedCommands...),
		})
	}

	return &pb.ThinkStateScaffoldSpec{
		SpaceId:                s.SpaceID,
		SourceRoot:             s.SourceRoot,
		ThinkState:             s.ThinkState,
		HasToolchain:           s.HasToolchain,
		RecommendedRuntime:     mapRuntimeKindToProto(string(s.RecommendedRuntime)),
		CurrentRootRuntime:     mapRuntimeKindToProto(string(s.CurrentRootRuntime)),
		RecommendedLocalVerify: mapLocalVerifyLevelToProto(s.RecommendedLocalVerify),
		CurrentLocalVerify:     mapLocalVerifyLevelToProto(s.CurrentLocalVerify),
		ScaffoldDirectories:    append([]string(nil), s.ScaffoldDirectories...),
		ConfigTargetPath:       s.ConfigTargetPath,
		ConfigExistsOnDisk:     s.ConfigExistsOnDisk,
		ConfigYaml:             s.ConfigYAML,
		DefaultConfigYaml:      s.DefaultConfigYAML,
		Container: &pb.ContainerRuntimeProfile{
			Supported:         s.Container.Supported,
			State:             mapContainerProfileStateToProto(s.Container.State),
			Ready:             s.Container.Ready,
			Image:             s.Container.Image,
			SupportsChallenge: s.Container.SupportsChallenge,
			Requirements:      mapRequirementChecksToProto(s.Container.Requirements),
			ActiveCommands:    append([]string(nil), s.Container.ActiveCommands...),
		},
		LocalProfiles: localProfiles,
	}
}

func mapScaffoldSpecFromProto(msg *pb.ThinkStateScaffoldSpec) thinkspace.ScaffoldSpec {
	if msg == nil {
		return thinkspace.ScaffoldSpec{}
	}
	var containerProf thinkspace.ContainerRuntimeProfile
	if c := msg.GetContainer(); c != nil {
		containerProf = thinkspace.ContainerRuntimeProfile{
			Supported:         c.Supported,
			State:             mapContainerProfileStateFromProto(c.State),
			Ready:             c.Ready,
			Image:             c.Image,
			SupportsChallenge: c.SupportsChallenge,
			Requirements:      mapRequirementChecksFromProto(c.Requirements),
			ActiveCommands:    append([]string(nil), c.ActiveCommands...),
		}
	}

	localProfiles := make([]thinkspace.LocalVerifyProfile, 0, len(msg.LocalProfiles))
	for _, lp := range msg.LocalProfiles {
		if lp == nil {
			continue
		}
		localProfiles = append(localProfiles, thinkspace.LocalVerifyProfile{
			Level:             mapLocalVerifyLevelFromProto(lp.Level),
			Ready:             lp.Ready,
			SupportsChallenge: lp.SupportsChallenge,
			Requirements:      mapRequirementChecksFromProto(lp.Requirements),
			ActiveCommands:    append([]string(nil), lp.ActiveCommands...),
			SkippedCommands:   append([]string(nil), lp.SkippedCommands...),
		})
	}

	return thinkspace.ScaffoldSpec{
		SpaceID:                msg.SpaceId,
		SourceRoot:             msg.SourceRoot,
		ThinkState:             msg.ThinkState,
		HasToolchain:           msg.HasToolchain,
		RecommendedRuntime:     mapRuntimeKindFromProto(msg.RecommendedRuntime),
		CurrentRootRuntime:     mapRuntimeKindFromProto(msg.CurrentRootRuntime),
		RecommendedLocalVerify: mapLocalVerifyLevelFromProto(msg.RecommendedLocalVerify),
		CurrentLocalVerify:     mapLocalVerifyLevelFromProto(msg.CurrentLocalVerify),
		ScaffoldDirectories:    append([]string(nil), msg.ScaffoldDirectories...),
		ConfigTargetPath:       msg.ConfigTargetPath,
		ConfigExistsOnDisk:     msg.ConfigExistsOnDisk,
		ConfigYAML:             msg.ConfigYaml,
		DefaultConfigYAML:      msg.DefaultConfigYaml,
		Container:              containerProf,
		LocalProfiles:          localProfiles,
	}
}

func MarshalRESTScaffoldSpec(s thinkspace.ScaffoldSpec) ([]byte, error) {
	return protoMarshaler.Marshal(mapScaffoldSpecToProto(s))
}

func UnmarshalRESTScaffoldSpec(data []byte) (thinkspace.ScaffoldSpec, error) {
	var msg pb.ThinkStateScaffoldSpec
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return thinkspace.ScaffoldSpec{}, err
	}
	return mapScaffoldSpecFromProto(&msg), nil
}

func MarshalRESTSaveThinkStateConfigRequest(in SaveThinkStateConfigInput) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.SaveThinkStateConfigRequest{
		SourceRoot:      in.SourceRoot,
		SelectedRuntime: mapRuntimeKindToProto(string(in.SelectedRuntime)),
		LocalVerify:     mapLocalVerifyLevelToProto(in.LocalVerify),
		ConfigYaml:      in.ConfigYAML,
	})
}

func UnmarshalRESTSaveThinkStateConfigRequest(data []byte) (SaveThinkStateConfigInput, error) {
	var msg pb.SaveThinkStateConfigRequest
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return SaveThinkStateConfigInput{}, err
	}
	return SaveThinkStateConfigInput{
		SourceRoot:      strings.TrimSpace(msg.SourceRoot),
		SelectedRuntime: mapRuntimeKindFromProto(msg.SelectedRuntime),
		LocalVerify:     mapLocalVerifyLevelFromProto(msg.LocalVerify),
		ConfigYAML:      msg.ConfigYaml,
	}, nil
}

func MarshalRESTContainerReadiness(st ContainerReadinessStatus) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.ContainerReadinessResponse{
		SpaceId:      st.SpaceID,
		SourceRoot:   st.SourceRoot,
		ThinkState:   st.ThinkState,
		Ready:        st.Ready,
		State:        mapContainerProfileStateToProto(st.State),
		Endpoint:     st.Endpoint,
		Image:        st.Image,
		Message:      st.Message,
		Requirements: mapRequirementChecksToProto(st.Requirements),
	})
}

func UnmarshalRESTContainerReadiness(data []byte) (ContainerReadinessStatus, error) {
	var msg pb.ContainerReadinessResponse
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return ContainerReadinessStatus{}, err
	}
	return ContainerReadinessStatus{
		SpaceID:      msg.SpaceId,
		SourceRoot:   msg.SourceRoot,
		ThinkState:   msg.ThinkState,
		Ready:        msg.Ready,
		State:        mapContainerProfileStateFromProto(msg.State),
		Endpoint:     msg.Endpoint,
		Image:        msg.Image,
		Message:      msg.Message,
		Requirements: mapRequirementChecksFromProto(msg.Requirements),
	}, nil
}