package facade

import (
	"strings"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

type SpaceShortcutsCatalog struct {
	SourceRoot                string
	ThinkState                string
	HasChatRole               bool
	SupportsChallenge         bool
	DefaultChallengeTrigger   string
	DefaultChallengeRetention string
	Shortcuts                 []thinkstate.ShortcutConfig
	Commands                  []flows.SlashCommand
	ModePresets               []ComposerModePreset
}

type SpaceModelsCatalog struct {
	AvailableModels []thinkstate.AvailableModel
	DefaultRouter   string
}

func MarshalRESTAppConfig(cfg thinkspace.AppConfig) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.AppConfig{
		SupportedThinkStates: append([]string(nil), cfg.SupportedThinkStates...),
	})
}

func UnmarshalRESTAppConfig(data []byte) (thinkspace.AppConfig, error) {
	var msg pb.AppConfig
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return thinkspace.AppConfig{}, err
	}
	return thinkspace.AppConfig{
		SupportedThinkStates: append([]string(nil), msg.SupportedThinkStates...),
	}, nil
}

func MarshalRESTSpaceSettings(s thinkspace.SpaceSettings) ([]byte, error) {
	msg := &pb.SpaceSettings{
		ReviewPolicy: &pb.ReviewPolicySettings{
			Active:         s.ReviewPolicy.Active,
			MinTokens:      int32(s.ReviewPolicy.MinTokens),
			IncludePersona: s.ReviewPolicy.IncludePersona,
		},
		WorkerReviewPolicy: &pb.ReviewPolicySettings{
			Active:         s.WorkerReviewPolicy.Active,
			MinTokens:      int32(s.WorkerReviewPolicy.MinTokens),
			IncludePersona: s.WorkerReviewPolicy.IncludePersona,
		},
		Bundle: &pb.BundleSettings{
			MaxWorkingMemoryEvents: int32(s.Bundle.MaxWorkingMemoryEvents),
			IncludeMapbookOnBoot:   s.Bundle.IncludeMapbookOnBoot,
		},
		LlmFallback: &pb.LLMFallbackSettings{
			Disabled: s.LLMFallback.Disabled,
			Policy:   mapLlmFallbackPolicyToProto(s.LLMFallback.Policy),
			Until:    s.LLMFallback.Until,
		},
		AllowGuidedEpic:           s.AllowGuidedEpic,
		AllowAgenticEpic:          s.AllowAgenticEpic,
		GuidedAutoContinueSeconds: int32(s.GuidedAutoContinueSeconds),
		ChallengeTrigger:          mapChallengeTriggerToProto(s.ChallengeTrigger),
		ChallengeRetention:        mapChallengeRetentionToProto(s.ChallengeRetention),
		ImagePolicy:               mapImagePolicyToProto(s.ImagePolicy),
	}
	return protoMarshaler.Marshal(msg)
}

func UnmarshalRESTSpaceSettings(data []byte) (thinkspace.SpaceSettings, error) {
	var msg pb.SpaceSettings
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return thinkspace.SpaceSettings{}, err
	}
	var out thinkspace.SpaceSettings
	if msg.ReviewPolicy != nil {
		out.ReviewPolicy = thinkspace.ReviewPolicySettings{
			Active:         msg.ReviewPolicy.Active,
			MinTokens:      int(msg.ReviewPolicy.MinTokens),
			IncludePersona: msg.ReviewPolicy.IncludePersona,
		}
	}
	if msg.WorkerReviewPolicy != nil {
		out.WorkerReviewPolicy = thinkspace.ReviewPolicySettings{
			Active:         msg.WorkerReviewPolicy.Active,
			MinTokens:      int(msg.WorkerReviewPolicy.MinTokens),
			IncludePersona: msg.WorkerReviewPolicy.IncludePersona,
		}
	}
	if msg.Bundle != nil {
		out.Bundle = thinkspace.BundleSettings{
			MaxWorkingMemoryEvents: int(msg.Bundle.MaxWorkingMemoryEvents),
			IncludeMapbookOnBoot:   msg.Bundle.IncludeMapbookOnBoot,
		}
	}
	if msg.LlmFallback != nil {
		out.LLMFallback = thinkspace.LLMFallbackSettings{
			Disabled: msg.LlmFallback.Disabled,
			Policy:   mapLlmFallbackPolicyFromProto(msg.LlmFallback.Policy),
			Until:    msg.LlmFallback.Until,
		}
	}
	out.AllowGuidedEpic = msg.AllowGuidedEpic
	out.AllowAgenticEpic = msg.AllowAgenticEpic
	out.GuidedAutoContinueSeconds = int(msg.GuidedAutoContinueSeconds)
	out.ChallengeTrigger = mapChallengeTriggerFromProto(msg.ChallengeTrigger)
	out.ChallengeRetention = mapChallengeRetentionFromProto(msg.ChallengeRetention)
	out.ImagePolicy = mapImagePolicyFromProto(msg.ImagePolicy)
	return out, nil
}

func MarshalRESTSpaceShortcuts(cat SpaceShortcutsCatalog) ([]byte, error) {
	pbShortcuts := make([]*pb.ThinkStateShortcut, 0, len(cat.Shortcuts))
	for _, sc := range cat.Shortcuts {
		pbShortcuts = append(pbShortcuts, &pb.ThinkStateShortcut{
			Id:          sc.ID,
			Slash:       sc.Slash,
			Label:       sc.Label,
			Description: sc.Description,
			Role:        sc.Role,
			Flow:        sc.Flow,
			Prompt:      sc.Prompt,
		})
	}

	pbCommands := make([]*pb.ComposerCommand, 0, len(cat.Commands))
	for _, cmd := range cat.Commands {
		pbCommands = append(pbCommands, &pb.ComposerCommand{
			Id:          cmd.ID,
			Slash:       cmd.Slash,
			Aliases:     append([]string(nil), cmd.Aliases...),
			Label:       cmd.Label,
			Description: cmd.Description,
			Placeholder: cmd.Placeholder,
			Kind:        mapComposerCommandKindToProto(cmd.Kind),
			Role:        cmd.RoleOverride,
			Flow:        cmd.FlowOverride,
			Prompt:      cmd.Prompt,
			RequireArg:  cmd.RequireArg,
		})
	}

	pbPresets := make([]*pb.ComposerModePreset, 0, len(cat.ModePresets))
	for _, preset := range cat.ModePresets {
		pbPresets = append(pbPresets, &pb.ComposerModePreset{
			Id:              preset.ID,
			Label:           preset.Label,
			Description:     preset.Description,
			Role:            preset.Role,
			Model:           preset.Model,
			Thinking:        preset.Thinking,
			DefaultStrategy: mapContextStrategyToProto(preset.DefaultStrategy),
		})
	}

	return protoMarshaler.Marshal(&pb.SpaceShortcutsCatalog{
		SourceRoot:                cat.SourceRoot,
		ThinkState:                cat.ThinkState,
		HasChatRole:               cat.HasChatRole,
		SupportsChallenge:         cat.SupportsChallenge,
		DefaultChallengeTrigger:   mapChallengeTriggerToProto(cat.DefaultChallengeTrigger),
		DefaultChallengeRetention: mapChallengeRetentionToProto(cat.DefaultChallengeRetention),
		Shortcuts:                 pbShortcuts,
		Commands:                  pbCommands,
		ModePresets:               pbPresets,
	})
}

func UnmarshalRESTSpaceShortcuts(data []byte) (SpaceShortcutsCatalog, error) {
	var msg pb.SpaceShortcutsCatalog
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return SpaceShortcutsCatalog{}, err
	}
	shortcuts := make([]thinkstate.ShortcutConfig, 0, len(msg.Shortcuts))
	for _, sc := range msg.Shortcuts {
		if sc == nil {
			continue
		}
		shortcuts = append(shortcuts, thinkstate.ShortcutConfig{
			ID:          sc.Id,
			Slash:       sc.Slash,
			Label:       sc.Label,
			Description: sc.Description,
			Role:        sc.Role,
			Flow:        sc.Flow,
			Prompt:      sc.Prompt,
		})
	}
	commands := make([]flows.SlashCommand, 0, len(msg.Commands))
	for _, cmd := range msg.Commands {
		if cmd == nil {
			continue
		}
		commands = append(commands, flows.SlashCommand{
			ID:           cmd.Id,
			Slash:        cmd.Slash,
			Aliases:      append([]string(nil), cmd.Aliases...),
			Label:        cmd.Label,
			Description:  cmd.Description,
			Placeholder:  cmd.Placeholder,
			Kind:         mapComposerCommandKindFromProto(cmd.Kind),
			RoleOverride: cmd.Role,
			FlowOverride: cmd.Flow,
			Prompt:       cmd.Prompt,
			RequireArg:   cmd.RequireArg,
		})
	}
	presets := make([]ComposerModePreset, 0, len(msg.ModePresets))
	for _, p := range msg.ModePresets {
		if p == nil {
			continue
		}
		presets = append(presets, ComposerModePreset{
			ID:              p.Id,
			Label:           p.Label,
			Description:     p.Description,
			Role:            p.Role,
			Model:           p.Model,
			Thinking:        p.Thinking,
			DefaultStrategy: mapContextStrategyFromProto(p.DefaultStrategy),
		})
	}
	return SpaceShortcutsCatalog{
		SourceRoot:                msg.SourceRoot,
		ThinkState:                msg.ThinkState,
		HasChatRole:               msg.HasChatRole,
		SupportsChallenge:         msg.SupportsChallenge,
		DefaultChallengeTrigger:   mapChallengeTriggerFromProto(msg.DefaultChallengeTrigger),
		DefaultChallengeRetention: mapChallengeRetentionFromProto(msg.DefaultChallengeRetention),
		Shortcuts:                 shortcuts,
		Commands:                  commands,
		ModePresets:               presets,
	}, nil
}

func MarshalRESTSpaceModels(cat SpaceModelsCatalog) ([]byte, error) {
	pbModels := make([]*pb.AvailableModel, 0, len(cat.AvailableModels))
	for _, m := range cat.AvailableModels {
		pbModels = append(pbModels, &pb.AvailableModel{
			Id:          m.ID,
			Family:      m.Family,
			Name:        m.Name,
			Description: m.Description,
		})
	}
	return protoMarshaler.Marshal(&pb.SpaceModelsCatalog{
		AvailableModels: pbModels,
		DefaultRouter:   strings.TrimSpace(cat.DefaultRouter),
	})
}

func UnmarshalRESTSpaceModels(data []byte) (SpaceModelsCatalog, error) {
	var msg pb.SpaceModelsCatalog
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return SpaceModelsCatalog{}, err
	}
	models := make([]thinkstate.AvailableModel, 0, len(msg.AvailableModels))
	for _, m := range msg.AvailableModels {
		if m == nil {
			continue
		}
		models = append(models, thinkstate.AvailableModel{
			ID:          m.Id,
			Family:      m.Family,
			Name:        m.Name,
			Description: m.Description,
		})
	}
	return SpaceModelsCatalog{
		AvailableModels: models,
		DefaultRouter:   strings.TrimSpace(msg.DefaultRouter),
	}, nil
}