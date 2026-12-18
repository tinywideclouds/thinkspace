package config

import (
	"embed"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"

	internalcfg "github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

//go:embed skeleton.yaml navigator.yaml
var skeletonFS embed.FS

// DevSkeleton defines the local developer environment seeding parameters.
type DevSkeleton struct {
	Space      string `yaml:"space"`
	Chat       string `yaml:"chat"`
	ThinkState string `yaml:"think_state"`
}

// GetEmbeddedSkeleton returns the embedded skeleton configuration for dev bootstrapping.
func GetEmbeddedSkeleton() (DevSkeleton, error) {
	var skeleton DevSkeleton
	content, err := skeletonFS.ReadFile("skeleton.yaml")
	if err != nil {
		return skeleton, err
	}
	err = yaml.Unmarshal(content, &skeleton)
	return skeleton, err
}

// EnsureNavigatorYAML materializes the default static navigator.yaml at destPath if missing
// so developers can customize Badger explorer display rules on disk without recompiling.
func EnsureNavigatorYAML(destPath string) error {
	if _, err := os.Stat(destPath); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	raw, err := skeletonFS.ReadFile("navigator.yaml")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(destPath, raw, 0o644)
}

// ApplyDevSkeleton provisions the physical directory structure, space-scoped Git configs,
// and initial chat metadata directly via the ServiceManager.
func ApplyDevSkeleton(logger *slog.Logger, manager *thinkspace.ServiceManager) {
	if manager == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}

	skeleton, err := GetEmbeddedSkeleton()
	if err != nil {
		logger.Error("Failed to parse embedded skeleton file", "error", err)
		return
	}

	logger.Info("🌱 Seeding developer skeleton", "space", skeleton.Space, "chat", skeleton.Chat, "think_state", skeleton.ThinkState)

	spaceDir := filepath.Join(manager.WorkspaceRoot(), skeleton.Space)
	chatsDir := filepath.Join(spaceDir, "chats")
	chatDir := filepath.Join(chatsDir, skeleton.Chat)

	if err := os.MkdirAll(chatDir, 0755); err != nil {
		logger.Error("Failed to seed skeleton directories", "error", err)
		return
	}

	internalcfg.ScaffoldDefaults(logger, filepath.Join(chatsDir, thinkspace.ConfigsLocation))

	metaPath := filepath.Join(chatDir, "meta.json")
	if _, statErr := os.Stat(metaPath); errors.Is(statErr, os.ErrNotExist) {
		meta := thinkspace.ChatMeta{
			ID:               skeleton.Chat,
			Name:             skeleton.Chat,
			CreatedAt:        time.Now().UTC(),
			ActiveThinkState: skeleton.ThinkState,
			ActiveBranch:     thinkgraph.MainSubGraphName,
		}

		if metaBytes, marshalErr := json.MarshalIndent(meta, "", "  "); marshalErr == nil {
			if writeErr := os.WriteFile(metaPath, metaBytes, 0644); writeErr != nil {
				logger.Error("Failed to write skeleton meta.json", "error", writeErr)
			}
		} else {
			logger.Error("Failed to marshal skeleton meta.json", "error", marshalErr)
		}
	} else if statErr != nil {
		logger.Error("Failed checking skeleton meta.json", "error", statErr)
	}

	settingsPath := filepath.Join(spaceDir, "settings.json")
	if _, statErr := os.Stat(settingsPath); errors.Is(statErr, os.ErrNotExist) {
		settings := thinkspace.SpaceSettings{
			ReviewPolicy: thinkspace.ReviewPolicySettings{
				Active:    true,
				MinTokens: 200,
			},
			WorkerReviewPolicy: thinkspace.ReviewPolicySettings{
				Active:    true,
				MinTokens: 200,
			},
		}

		if settingsBytes, marshalErr := json.MarshalIndent(settings, "", "  "); marshalErr == nil {
			if writeErr := os.WriteFile(settingsPath, settingsBytes, 0644); writeErr != nil {
				logger.Error("Failed to write skeleton settings.json", "error", writeErr)
			}
		} else {
			logger.Error("Failed to marshal skeleton settings.json", "error", marshalErr)
		}
	} else if statErr != nil {
		logger.Error("Failed checking skeleton settings.json", "error", statErr)
	}

	if err := manager.UpdateSpaceState(skeleton.Space, func(state *thinkspace.SpaceState) {
		state.ThinkState = skeleton.ThinkState
	}); err != nil {
		logger.Error("Failed to set skeleton state", "error", err)
	}
}
