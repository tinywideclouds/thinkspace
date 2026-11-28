package config

import (
	"embed"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

//go:embed defaults/*.yaml
var defaultConfigs embed.FS

// ConfigVersion is used to quickly peek at a block's version for migration.
type ConfigVersion struct {
	Version int `yaml:"version"`
}

// DefaultConfigsFS returns the embedded default YAML filesystem rooted at defaults/.
func DefaultConfigsFS() (fs.FS, error) {
	return fs.Sub(defaultConfigs, "defaults")
}

// ScaffoldDefaults writes default configuration files to configurationsDirectory (such as
// <spaceID>/chats/configs/) if they do not already exist, upgrading outdated versions safely with a .bak backup.
func ScaffoldDefaults(logger *slog.Logger, configurationsDirectory string) {
	if logger == nil {
		logger = slog.Default()
	}

	if err := os.MkdirAll(configurationsDirectory, 0755); err != nil {
		logger.Error("Failed to create configurations directory", "dir", configurationsDirectory, "error", err)
		return
	}

	filesToScaffold := []string{
		"golang.yaml",
		"concept.yaml",
		"intake.yaml",
		"fanout.yaml",
		"guided_epic.yaml",
		"epic.yaml",
		"digest.yaml",
		"models.yaml",
		"gemini.yaml",
	}

	for _, filename := range filesToScaffold {
		targetPath := filepath.Join(configurationsDirectory, filename)
		embedPath := path.Join("defaults", filename)

		embeddedContent, err := defaultConfigs.ReadFile(embedPath)
		if err != nil {
			logger.Error("Failed to read embedded configuration", "file", filename, "error", err)
			continue
		}

		if _, statErr := os.Stat(targetPath); errors.Is(statErr, os.ErrNotExist) {
			logger.Info("Scaffolding default configuration file", "file", filename, "dir", configurationsDirectory)
			if writeErr := os.WriteFile(targetPath, embeddedContent, 0644); writeErr != nil {
				logger.Error("Failed to write default configuration", "file", filename, "error", writeErr)
			}
			continue
		} else if statErr != nil {
			logger.Error("Failed to stat existing configuration file", "file", filename, "error", statErr)
			continue
		}

		diskContent, err := os.ReadFile(targetPath)
		if err != nil {
			logger.Error("Failed to read existing configuration file", "file", filename, "error", err)
			continue
		}

		var diskMeta map[string]ConfigVersion
		var embedMeta map[string]ConfigVersion

		if err := yaml.Unmarshal(diskContent, &diskMeta); err != nil {
			logger.Warn("Existing configuration file has invalid YAML; skipping auto-upgrade", "file", filename, "error", err)
			continue
		}
		if err := yaml.Unmarshal(embeddedContent, &embedMeta); err != nil {
			logger.Error("Failed to parse embedded configuration metadata", "file", filename, "error", err)
			continue
		}

		embedVersion := 0
		for _, v := range embedMeta {
			if v.Version > embedVersion {
				embedVersion = v.Version
			}
		}

		diskVersion := 0
		for _, v := range diskMeta {
			if v.Version > diskVersion {
				diskVersion = v.Version
			}
		}

		if embedVersion > diskVersion {
			logger.Info("Upgrading configuration file", "file", filename, "old_version", diskVersion, "new_version", embedVersion)

			backupPath := targetPath + ".bak"
			if backupErr := os.WriteFile(backupPath, diskContent, 0644); backupErr != nil {
				logger.Error("Failed to write configuration backup; aborting upgrade", "file", filename, "error", backupErr)
				continue
			}

			if writeErr := os.WriteFile(targetPath, embeddedContent, 0644); writeErr != nil {
				logger.Error("Failed to upgrade configuration", "file", filename, "error", writeErr)
			}
		}
	}
}
