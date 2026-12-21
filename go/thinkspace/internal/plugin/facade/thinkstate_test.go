package facade_test

import (
	"reflect"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/plugin/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func TestThinkState_CapabilitiesRequirementsOptionsFilesAndMutations(t *testing.T) {
	caps := facade.PluginCapabilities{
		Name:                      "golang",
		Extensions:                []string{".go", ".mod"},
		MarkerFiles:               []string{"go.mod"},
		DefaultPatchFormat:        "ast_json",
		ChallengeFileSuffix:       "_adversarial_test.go",
		SupportsInitialize:        true,
		SupportsMapbook:           true,
		SupportsEnrichBundle:      true,
		SupportsApplyPatch:        true,
		SupportsProjectCandidate:  true,
		SupportsPublicSurface:     true,
		SupportsVerify:            true,
		SupportsChallenge:         true,
		SupportsCheckRequirements: true,
	}
	gotCaps := facade.MapCapabilitiesFromProto(facade.MapCapabilitiesToProto(caps))
	if !reflect.DeepEqual(gotCaps, caps) {
		t.Errorf("PluginCapabilities round-trip mismatch: got %+v, want %+v", gotCaps, caps)
	}

	reqs := []thinkstate.ToolchainRequirement{
		{ID: "node", Name: "Node.js", CheckCmd: "node --version", RequiredFor: thinkstate.VerifyLevelSafe, InstallHint: "Install Node"},
		{ID: "vitest", Name: "Vitest", CheckCmd: "vitest --version", RequiredFor: thinkstate.VerifyLevelFull, InstallHint: "npm i -D vitest"},
	}
	gotReqs := facade.MapRequirementsFromProto(facade.MapRequirementsToProto(reqs))
	if !reflect.DeepEqual(gotReqs, reqs) {
		t.Errorf("ToolchainRequirement round-trip mismatch: got %+v, want %+v", gotReqs, reqs)
	}

	res := []thinkstate.RequirementCheckResult{
		{ID: "node", Name: "Node.js", Satisfied: true, Detail: "v22.11.0", InstallHint: "Install Node"},
	}
	gotRes := facade.MapRequirementResultsFromProto(facade.MapRequirementResultsToProto(res))
	if !reflect.DeepEqual(gotRes, res) {
		t.Errorf("RequirementCheckResult round-trip mismatch: got %+v, want %+v", gotRes, res)
	}

	rawOpts := map[string]any{
		"format_imports": true,
		"tab_width":      4,
		"style":          "pep8",
		"tags":           []any{"notebook", "pedagogy"},
	}
	decodedOpts := facade.OptionsFromStringMap(facade.OptionsToStringMap(rawOpts))
	if decodedOpts["format_imports"] != true || decodedOpts["tab_width"] != 4 || decodedOpts["style"] != "pep8" {
		t.Errorf("unexpected decoded options: %+v", decodedOpts)
	}

	layers := map[thinkstate.MapbookLayer]string{
		thinkstate.LayerStructural: "Directory Tree:\n- src/",
		thinkstate.LayerConceptual: "Standard Go layout",
	}
	gotLayers := facade.MapMapbookLayersFromProto(facade.MapMapbookLayersToProto(layers))
	if !reflect.DeepEqual(gotLayers, layers) {
		t.Errorf("Mapbook layers mismatch: got %+v, want %+v", gotLayers, layers)
	}

	items := []cognition.WorkbenchItem{
		{Path: "src/go.mod", Content: "module demo\n", TokenCount: 3},
	}
	gotItems := facade.MapWorkbenchItemsFromProto(facade.MapWorkbenchItemsToProto(items))
	if !reflect.DeepEqual(gotItems, items) {
		t.Errorf("WorkbenchItem round-trip mismatch: got %+v, want %+v", gotItems, items)
	}

	strFiles := map[string]string{"b.go": "pkg b", "a.go": "pkg a"}
	pbFiles := facade.MapStringFilesToProto(strFiles)
	if len(pbFiles) != 2 || pbFiles[0].Path != "a.go" || pbFiles[1].Path != "b.go" {
		t.Errorf("expected deterministic lexicographical FileSnapshot ordering, got %+v", pbFiles)
	}
	if gotStrFiles := facade.MapStringFilesFromProto(pbFiles); !reflect.DeepEqual(gotStrFiles, strFiles) {
		t.Errorf("string files mismatch: got %+v, want %+v", gotStrFiles, strFiles)
	}

	muts := []facade.FileMutation{
		{Path: "src/new.go", Content: []byte("package main\n")},
		{Path: "src/old.go", Deleted: true},
	}
	gotMuts := facade.MapFileMutationsFromProto(facade.MapFileMutationsToProto(muts))
	if !reflect.DeepEqual(gotMuts, muts) {
		t.Errorf("FileMutation round-trip mismatch: got %+v, want %+v", gotMuts, muts)
	}
}