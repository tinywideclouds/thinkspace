package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
)

func TestScaffoldDefaults_FreshInstallAndVersionUpgrade(t *testing.T) {
	cfgDir := filepath.Join(t.TempDir(), "chats", "configs")

	config.ScaffoldDefaults(nil, cfgDir)

	for _, name := range []string{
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
	} {
		if _, err := os.Stat(filepath.Join(cfgDir, name)); err != nil {
			t.Fatalf("expected %s to be scaffolded: %v", name, err)
		}
	}

	fanoutPath := filepath.Join(cfgDir, "fanout.yaml")
	oldContent := "fanout:\n  version: 1\n  type: flow\n  name: Old FanOut\n"
	if err := os.WriteFile(fanoutPath, []byte(oldContent), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	config.ScaffoldDefaults(nil, cfgDir)

	bakBytes, err := os.ReadFile(fanoutPath + ".bak")
	if err != nil {
		t.Fatalf("expected backup file fanout.yaml.bak to be created: %v", err)
	}
	if string(bakBytes) != oldContent {
		t.Errorf("expected backup to preserve old content, got %q", string(bakBytes))
	}

	upgradedBytes, err := os.ReadFile(fanoutPath)
	if err != nil {
		t.Fatalf("failed reading upgraded fanout.yaml: %v", err)
	}
	if !strings.Contains(string(upgradedBytes), "synthesis_review_prompt") {
		t.Errorf("expected upgraded fanout.yaml to contain version 3 synthesis_review_prompt")
	}
}