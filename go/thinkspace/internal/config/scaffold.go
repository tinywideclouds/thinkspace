package config

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

//go:embed defaults/*.yaml
var defaultConfigs embed.FS

// ConfigVersion is used to quickly peek at a block's version for migration.
type ConfigVersion struct {
	Version int `yaml:"version"`
}

// ScaffoldAction describes whether a scaffolded YAML file was newly created, upgraded (with .bak), or left untouched.
type ScaffoldAction string

const (
	ScaffoldActionCreated   ScaffoldAction = "created"
	ScaffoldActionUpgraded  ScaffoldAction = "upgraded"
	ScaffoldActionUnchanged ScaffoldAction = "unchanged"
)

// ScaffoldResult reports the exact disk location and action taken when scaffolding a YAML configuration file.
type ScaffoldResult struct {
	Path       string
	BackupPath string
	Action     ScaffoldAction
}

// DefaultConfigsFS returns the embedded default YAML filesystem rooted at defaults/.
func DefaultConfigsFS() (fs.FS, error) {
	return fs.Sub(defaultConfigs, "defaults")
}

func writeConfigFileAtomic(destPath string, data []byte) error {
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(dir, ".cfg-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmpFile.Name()
	if _, writeErr := tmpFile.Write(data); writeErr != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpName)
		return writeErr
	}
	if closeErr := tmpFile.Close(); closeErr != nil {
		_ = os.Remove(tmpName)
		return closeErr
	}

	maxRetries := 1
	if runtime.GOOS == "windows" {
		maxRetries = 10
	}
	var renameErr error
	for attempt := 0; attempt < maxRetries; attempt++ {
		renameErr = os.Rename(tmpName, destPath)
		if renameErr == nil {
			return nil
		}
		time.Sleep(time.Duration(attempt+1) * time.Millisecond)
	}
	_ = os.Remove(tmpName)
	return renameErr
}

func maxBlockVersion(meta map[string]ConfigVersion) int {
	maxVer := 0
	for _, v := range meta {
		if v.Version > maxVer {
			maxVer = v.Version
		}
	}
	return maxVer
}

// ScaffoldYAMLFile writes templateBytes to filepath.Join(configurationsDirectory, filename) if missing,
// or upgrades it (preserving a .bak backup) ONLY when templateBytes carries a strictly higher version
// than the user's on-disk file. User edits at the same or higher version are preserved untouched.
func ScaffoldYAMLFile(
	logger *slog.Logger,
	configurationsDirectory string,
	filename string,
	templateBytes []byte,
) (ScaffoldResult, error) {
	if logger == nil {
		logger = slog.Default()
	}
	cleanName := strings.TrimSpace(filename)
	if cleanName == "" || strings.ContainsAny(cleanName, `/\`) || strings.Contains(cleanName, "..") {
		return ScaffoldResult{}, fmt.Errorf("invalid config filename %q", filename)
	}
	if !strings.HasSuffix(cleanName, ".yaml") {
		cleanName += ".yaml"
	}

	if err := os.MkdirAll(configurationsDirectory, 0755); err != nil {
		return ScaffoldResult{}, fmt.Errorf("creating configurations directory %s: %w", configurationsDirectory, err)
	}

	targetPath := filepath.Join(configurationsDirectory, cleanName)
	if _, statErr := os.Stat(targetPath); errors.Is(statErr, os.ErrNotExist) {
		logger.Info("Scaffolding configuration file", "file", cleanName, "path", targetPath)
		if writeErr := writeConfigFileAtomic(targetPath, templateBytes); writeErr != nil {
			return ScaffoldResult{}, fmt.Errorf("writing configuration %s: %w", cleanName, writeErr)
		}
		return ScaffoldResult{
			Path:   targetPath,
			Action: ScaffoldActionCreated,
		}, nil
	} else if statErr != nil {
		return ScaffoldResult{}, fmt.Errorf("stat existing configuration %s: %w", cleanName, statErr)
	}

	diskContent, err := os.ReadFile(targetPath)
	if err != nil {
		return ScaffoldResult{}, fmt.Errorf("reading existing configuration %s: %w", cleanName, err)
	}

	var diskMeta map[string]ConfigVersion
	if err := yaml.Unmarshal(diskContent, &diskMeta); err != nil {
		logger.Warn("Existing configuration file has invalid YAML; skipping auto-upgrade", "file", cleanName, "error", err)
		return ScaffoldResult{
			Path:   targetPath,
			Action: ScaffoldActionUnchanged,
		}, nil
	}

	var templateMeta map[string]ConfigVersion
	if err := yaml.Unmarshal(templateBytes, &templateMeta); err != nil {
		return ScaffoldResult{}, fmt.Errorf("parsing template configuration metadata for %s: %w", cleanName, err)
	}

	templateVer := maxBlockVersion(templateMeta)
	diskVer := maxBlockVersion(diskMeta)

	if templateVer > diskVer {
		backupPath := targetPath + ".bak"
		logger.Info("Upgrading configuration file",
			"file", cleanName,
			"path", targetPath,
			"old_version", diskVer,
			"new_version", templateVer,
		)
		if backupErr := writeConfigFileAtomic(backupPath, diskContent); backupErr != nil {
			return ScaffoldResult{}, fmt.Errorf("writing configuration backup %s: %w", backupPath, backupErr)
		}
		if writeErr := writeConfigFileAtomic(targetPath, templateBytes); writeErr != nil {
			return ScaffoldResult{}, fmt.Errorf("upgrading configuration %s: %w", cleanName, writeErr)
		}
		return ScaffoldResult{
			Path:       targetPath,
			BackupPath: backupPath,
			Action:     ScaffoldActionUpgraded,
		}, nil
	}

	return ScaffoldResult{
		Path:   targetPath,
		Action: ScaffoldActionUnchanged,
	}, nil
}

func scaffoldEmbeddedFiles(logger *slog.Logger, configurationsDirectory string, files []string) {
	if logger == nil {
		logger = slog.Default()
	}
	if err := os.MkdirAll(configurationsDirectory, 0755); err != nil {
		logger.Error("Failed to create configurations directory", "dir", configurationsDirectory, "error", err)
		return
	}
	for _, filename := range files {
		embedPath := path.Join("defaults", filename)
		embeddedContent, err := defaultConfigs.ReadFile(embedPath)
		if err != nil {
			logger.Error("Failed to read embedded configuration", "file", filename, "error", err)
			continue
		}
		if _, scErr := ScaffoldYAMLFile(logger, configurationsDirectory, filename, embeddedContent); scErr != nil {
			logger.Error("Failed to scaffold embedded configuration", "file", filename, "error", scErr)
		}
	}
}

// ScaffoldCoreDefaults writes ONLY core, provider, flow, and universal non-toolchain ThinkState
// configs (intake, concept) into configurationsDirectory, leaving specialized toolchain/plugin
// ThinkState YAMLs (such as golang.yaml or typescript.yaml) to be scaffolded lazily when used.
func ScaffoldCoreDefaults(logger *slog.Logger, configurationsDirectory string) {
	scaffoldEmbeddedFiles(logger, configurationsDirectory, []string{
		"concept.yaml",
		"intake.yaml",
		"fanout.yaml",
		"guided_epic.yaml",
		"epic.yaml",
		"digest.yaml",
		"models.yaml",
		"thinkstates.yaml",
		"gemini.yaml",
	})
}

// ScaffoldDefaults writes all embedded default configuration files (including golang.yaml)
// to configurationsDirectory if they do not already exist, upgrading outdated versions with a .bak backup.
func ScaffoldDefaults(logger *slog.Logger, configurationsDirectory string) {
	scaffoldEmbeddedFiles(logger, configurationsDirectory, []string{
		"golang.yaml",
		"concept.yaml",
		"intake.yaml",
		"fanout.yaml",
		"guided_epic.yaml",
		"epic.yaml",
		"digest.yaml",
		"models.yaml",
		"thinkstates.yaml",
		"gemini.yaml",
	})
}
