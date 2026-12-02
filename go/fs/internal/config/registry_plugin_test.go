package config_test

import (
	"testing"
	"testing/fstest"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/plugin"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func TestRegistry_LoadsPluginDriverThinkStateAlongsideLocalGolang(t *testing.T) {
	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	err = reg.LoadFS(fstest.MapFS{
		"python.yaml": &fstest.MapFile{
			Data: []byte(`
python:
  version: 1
  type: "thinkstate"
  driver: "plugin"
  runtime: "container"
  name: "python"
  system_prompt: "Python & Jupyter Notebook environment."
  plugin:
    endpoint: "ts-python:50052"
    workbench_endpoint: "ts-workbenchd:50051"
    challenge_file_suffix: "_adversarial_test.py"
  challenge:
    enabled: true
  roles:
    manager:
      intention: "architect"
    worker:
      intention: "code_generation"
`),
		},
	}, ".")
	if err != nil {
		t.Fatalf("LoadFS(python.yaml) failed: %v", err)
	}

	// Default golang remains local in-process
	goCfg, ok := reg.GetConfig("golang")
	if !ok || goCfg.EffectiveRuntime() != thinkstate.RuntimeLocal {
		t.Fatalf("expected default golang RuntimeLocal, got %+v", goCfg)
	}

	// Python resolves via the "plugin" factory with RuntimeContainer and Challenger enabled
	pyTS, ok := reg.GetThinkState("python")
	if !ok || pyTS == nil {
		t.Fatalf("expected 'python' ThinkState to be registered")
	}
	if _, isPlugin := pyTS.(*plugin.ThinkStateClient); !isPlugin {
		t.Errorf("expected 'python' to instantiate *plugin.ThinkStateClient, got %T", pyTS)
	}
	if pyTS.Config().EffectiveRuntime() != thinkstate.RuntimeContainer {
		t.Errorf("expected python RuntimeContainer, got %q", pyTS.Config().EffectiveRuntime())
	}
	if pyTS.Config().Plugin.Endpoint != "ts-python:50052" {
		t.Errorf("unexpected plugin endpoint: %q", pyTS.Config().Plugin.Endpoint)
	}
	if thinkstate.ResolveChallenger(pyTS) == nil {
		t.Errorf("expected plugin ThinkState with challenge.enabled=true to expose Challenger")
	}
}
