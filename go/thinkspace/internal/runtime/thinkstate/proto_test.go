package thinkstate_test

import (
	"reflect"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	rtthinkstate "github.com/tinywideclouds.com/thinkspace/internal/runtime/thinkstate"
	domainthinkstate "github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func TestProtoMappers_CapabilitiesRequirementsOptionsFilesAndMutations(t *testing.T) {
	caps := rtthinkstate.Capabilities{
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
	gotCaps := rtthinkstate.MapCapabilitiesFromProto(rtthinkstate.MapCapabilitiesToProto(caps))
	if !reflect.DeepEqual(gotCaps, caps) {
		t.Errorf("Capabilities round-trip mismatch: got %+v, want %+v", gotCaps, caps)
	}

	reqs := []domainthinkstate.ToolchainRequirement{
		{ID: "node", Name: "Node.js", CheckCmd: "node --version", RequiredFor: domainthinkstate.VerifyLevelSafe, InstallHint: "Install Node"},
		{ID: "vitest", Name: "Vitest", CheckCmd: "vitest --version", RequiredFor: domainthinkstate.VerifyLevelFull, InstallHint: "npm i -D vitest"},
	}
	gotReqs := rtthinkstate.MapRequirementsFromProto(rtthinkstate.MapRequirementsToProto(reqs))
	if !reflect.DeepEqual(gotReqs, reqs) {
		t.Errorf("ToolchainRequirement round-trip mismatch: got %+v, want %+v", gotReqs, reqs)
	}

	res := []domainthinkstate.RequirementCheckResult{
		{ID: "node", Name: "Node.js", Satisfied: true, Detail: "v22.11.0", InstallHint: "Install Node"},
	}
	gotRes := rtthinkstate.MapRequirementResultsFromProto(rtthinkstate.MapRequirementResultsToProto(res))
	if !reflect.DeepEqual(gotRes, res) {
		t.Errorf("RequirementCheckResult round-trip mismatch: got %+v, want %+v", gotRes, res)
	}

	rawOpts := map[string]any{
		"format_imports": true,
		"tab_width":      4,
		"style":          "pep8",
	}
	decodedOpts := rtthinkstate.OptionsFromStringMap(rtthinkstate.OptionsToStringMap(rawOpts))
	if decodedOpts["format_imports"] != true || decodedOpts["tab_width"] != 4 || decodedOpts["style"] != "pep8" {
		t.Errorf("unexpected decoded options: %+v", decodedOpts)
	}

	items := []cognition.WorkbenchItem{
		{Path: "src/go.mod", Content: "module demo\n", TokenCount: 3},
	}
	gotItems := rtthinkstate.MapWorkbenchItemsFromProto(rtthinkstate.MapWorkbenchItemsToProto(items))
	if !reflect.DeepEqual(gotItems, items) {
		t.Errorf("WorkbenchItem round-trip mismatch: got %+v, want %+v", gotItems, items)
	}

	muts := []rtthinkstate.FileMutation{
		{Path: "src/new.go", Content: []byte("package main\n")},
		{Path: "src/old.go", Deleted: true},
	}
	gotMuts := rtthinkstate.MapFileMutationsFromProto(rtthinkstate.MapFileMutationsToProto(muts))
	if !reflect.DeepEqual(gotMuts, muts) {
		t.Errorf("FileMutation round-trip mismatch: got %+v, want %+v", gotMuts, muts)
	}
}