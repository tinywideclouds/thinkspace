package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
)

func TestRegistry_LazyPluginYAMLScaffoldingUserEditsAndVersionUpgrade(t *testing.T) {
	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	pluginV1 := `
typescript:
  version: 1
  type: "thinkstate"
  driver: "plugin"
  runtime: "container"
  name: "typescript"
  system_prompt: "Default TypeScript plugin v1 rules."
  roles:
    manager:
      intention: "architect"
    worker:
      intention: "code_generation"
`
	registered, err := reg.RegisterAdvertisedPluginYAML([]byte(pluginV1), "127.0.0.1:54321", ".adversarial.spec.ts")
	if err != nil || len(registered) != 1 || registered[0] != "typescript" {
		t.Fatalf("RegisterAdvertisedPluginYAML failed: registered=%v err=%v", registered, err)
	}

	workspaceRoot := t.TempDir()
	spaceID := "web-space"
	cfgDir := filepath.Join(workspaceRoot, spaceID, "chats", "configs")

	// 1. ScaffoldCoreDefaults must NOT dump golang.yaml or typescript.yaml into a brand-new space
	config.ScaffoldCoreDefaults(nil, cfgDir)
	if _, err := os.Stat(filepath.Join(cfgDir, "intake.yaml")); err != nil {
		t.Fatalf("expected intake.yaml to be eagerly scaffolded: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfgDir, "typescript.yaml")); !os.IsNotExist(err) {
		t.Fatalf("expected typescript.yaml NOT to exist before lazy ThinkState activation")
	}
	if _, err := os.Stat(filepath.Join(cfgDir, "golang.yaml")); !os.IsNotExist(err) {
		t.Fatalf("expected golang.yaml NOT to exist in ScaffoldCoreDefaults before golang is used")
	}

	// 2. Lazy ScaffoldThinkStateConfig writes clean typescript.yaml (without ephemeral port) and returns exact path
	res1, found, err := reg.ScaffoldThinkStateConfig(nil, cfgDir, "typescript")
	if err != nil || !found {
		t.Fatalf("ScaffoldThinkStateConfig(v1) failed: found=%v err=%v", found, err)
	}
	expectedPath := filepath.Join(cfgDir, "typescript.yaml")
	if res1.Path != expectedPath || res1.Action != config.ScaffoldActionCreated {
		t.Fatalf("expected Created at %s, got %+v", expectedPath, res1)
	}
	diskV1, _ := os.ReadFile(expectedPath)
	if strings.Contains(string(diskV1), "54321") {
		t.Errorf("expected scaffolded typescript.yaml not to hardcode ephemeral localhost port, got:\n%s", string(diskV1))
	}

	// 3. User edits typescript.yaml at version 1 -> re-scaffolding v1 preserves user edits AND ResolveForChat keeps live plugin endpoint!
	userEditedV1 := strings.Replace(string(diskV1), "Default TypeScript plugin v1 rules.", "Custom user TypeScript rules.", 1)
	if err := os.WriteFile(expectedPath, []byte(userEditedV1), 0644); err != nil {
		t.Fatalf("WriteFile(userEditedV1) failed: %v", err)
	}
	resUnchanged, _, err := reg.ScaffoldThinkStateConfig(nil, cfgDir, "typescript")
	if err != nil || resUnchanged.Action != config.ScaffoldActionUnchanged {
		t.Fatalf("expected Unchanged on same version, got %+v (err=%v)", resUnchanged, err)
	}

	resolvedReg, err := reg.ResolveForChat(workspaceRoot, spaceID, "chat-1")
	if err != nil {
		t.Fatalf("ResolveForChat failed: %v", err)
	}
	effCfg, ok := resolvedReg.GetConfig("typescript")
	if !ok {
		t.Fatalf("expected resolved typescript config")
	}
	if effCfg.SystemPrompt != "Custom user TypeScript rules." {
		t.Errorf("expected user's edited prompt to win in space tier, got %q", effCfg.SystemPrompt)
	}
	if effCfg.Plugin.Endpoint != "127.0.0.1:54321" {
		t.Errorf("expected live registered plugin endpoint preserved across space YAML override, got %q", effCfg.Plugin.Endpoint)
	}

	// 4. Plugin upgrades to version 2 on a new port -> re-scaffolding backs up user's v1 to .bak and writes v2
	pluginV2 := strings.Replace(strings.Replace(pluginV1, "version: 1", "version: 2", 1), "v1 rules.", "v2 rules.", 1)
	if _, err := reg.RegisterAdvertisedPluginYAML([]byte(pluginV2), "127.0.0.1:59999", ".adversarial.spec.ts"); err != nil {
		t.Fatalf("RegisterAdvertisedPluginYAML(v2) failed: %v", err)
	}
	resUpgraded, _, err := reg.ScaffoldThinkStateConfig(nil, cfgDir, "typescript")
	if err != nil || resUpgraded.Action != config.ScaffoldActionUpgraded || resUpgraded.BackupPath != expectedPath+".bak" {
		t.Fatalf("expected Upgraded with .bak backup, got %+v (err=%v)", resUpgraded, err)
	}
	bakBytes, err := os.ReadFile(expectedPath + ".bak")
	if err != nil || !strings.Contains(string(bakBytes), "Custom user TypeScript rules.") {
		t.Errorf("expected .bak file to preserve user's customized v1 YAML, got %q (err=%v)", string(bakBytes), err)
	}
}
