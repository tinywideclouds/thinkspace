package candidate_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dgraph-io/badger/v4"

	"github.com/tinywideclouds.com/thinkspace/internal/db"
	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestDetectCandidateFileConflictsAndCanMechanicallyMerge(t *testing.T) {
	disjoint := []flows.Candidate{
		{ID: "cand-1", Passed: true, Files: map[string]string{"docs/part-1.md": "# Part 1"}},
		{ID: "cand-2", Passed: true, Files: map[string]string{"docs/part-2.md": "# Part 2"}},
	}
	if !candidate.CanMechanicallyMergeCandidates(disjoint, nil) {
		t.Errorf("expected disjoint candidates to report CanMechanicallyMergeCandidates=true")
	}
	conflicts, count, allKnown := candidate.DetectCandidateFileConflicts(disjoint, nil, nil)
	if count != 2 || !allKnown || len(conflicts) != 0 {
		t.Errorf("expected 0 conflicts across disjoint candidates, got count=%d known=%v conflicts=%+v", count, allKnown, conflicts)
	}

	overlapping := []flows.Candidate{
		{ID: "cand-a", Passed: true, Files: map[string]string{"src/server.go": "package a"}},
		{ID: "cand-b", Passed: true, Files: map[string]string{"src/server.go": "package b"}},
	}
	if candidate.CanMechanicallyMergeCandidates(overlapping, nil) {
		t.Errorf("expected overlapping candidates with distinct content to report CanMechanicallyMergeCandidates=false")
	}
	ovConflicts, _, _ := candidate.DetectCandidateFileConflicts(overlapping, nil, []string{"cand-a", "cand-b"})
	if len(ovConflicts) != 1 || ovConflicts[0].Path != "src/server.go" {
		t.Errorf("expected conflict on src/server.go, got %+v", ovConflicts)
	}
}

func TestParseAdoptFilesEnvelope(t *testing.T) {
	fenced := strings.Join([]string{
		"```json",
		`{`,
		`  "thought": "Adopt clean handler from cand-1 and add one helper patch.",`,
		`  "adopt_files": [`,
		`    { "candidate_id": "candidate/cand-1", "paths": ["src/handler.go"] }`,
		`  ],`,
		`  "patches": [`,
		`    { "file": "src/handler.go", "action": "add_code", "code": "func Extra() {}" }`,
		`  ]`,
		`}`,
		"```",
	}, "\n")

	selections, hasPatches, ok := candidate.ParseAdoptFilesEnvelope(fenced)
	if !ok || !hasPatches || len(selections) != 1 || selections[0].CandidateID != "candidate/cand-1" {
		t.Fatalf("unexpected ParseAdoptFilesEnvelope result: ok=%v hasPatches=%v selections=%+v", ok, hasPatches, selections)
	}

	zeroTokenOnly := `{"thought":"Use cand-2 verbatim","adopt_files":[{"candidate_id":"cand-2","paths":["*"]}],"patches":[]}`
	sel2, hasPatches2, ok2 := candidate.ParseAdoptFilesEnvelope(zeroTokenOnly)
	if !ok2 || hasPatches2 || len(sel2) != 1 || sel2[0].Paths[0] != "*" {
		t.Fatalf("expected hasPatches=false for empty patches array, got ok=%v hasPatches=%v sel=%+v", ok2, hasPatches2, sel2)
	}

	if _, _, okPlain := candidate.ParseAdoptFilesEnvelope(`{"thought":"Standard patch","patches":[]}`); okPlain {
		t.Errorf("expected ok=false when adopt_files is absent")
	}
}

func TestAssembleCandidatesIntoBranch_CherryPicksAndVerifiesCombinedGoTree(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(repoRoot string) workbench.Versioner {
		return gitwb.NewGoGitEngine(repoRoot, true)
	}, graphDB)
	svcManager.SetInspectorFactory(func(repoRoot string) workbench.Inspector {
		return gitwb.NewGoGitInspector(repoRoot)
	})
	svc := svcManager.GetService("golang")

	chatAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-assemble",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, chatAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	wbDir := svc.WorkbenchDirectory("golang")
	if err := os.MkdirAll(filepath.Join(wbDir, "src"), 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	modPath := "thinkspace" + "/assembled"
	goModContent := strings.Join([]string{
		"module " + modPath,
		"",
		"go 1.24",
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(wbDir, "src", "go.mod"), []byte(goModContent), 0644); err != nil {
		t.Fatalf("WriteFile(go.mod) failed: %v", err)
	}
	if _, err := svc.Checkpoint(ctx, chatAddr, "seed go.mod"); err != nil {
		t.Fatalf("Checkpoint failed: %v", err)
	}

	tasksGoSrc := strings.Join([]string{
		"package tasks",
		"",
		"func Count() int { return 42 }",
		"",
	}, "\n")
	scratchGoSrc := strings.Join([]string{
		"package tasks",
		"",
		"func Unused() {}",
		"",
	}, "\n")
	tasksTestGoSrc := strings.Join([]string{
		"package tasks_test",
		"",
		"import (",
		`	"testing"`,
		`	"` + modPath + `/tasks"`,
		")",
		"",
		"func TestCount(t *testing.T) {",
		"	if tasks.Count() != 42 {",
		`		t.Fatal("bad count")`,
		"	}",
		"}",
		"",
	}, "\n")

	candidates := []flows.Candidate{
		{
			ID:      "cand-1101",
			AgentID: "wp-tasks",
			Passed:  true,
			Files: map[string]string{
				"src/tasks/tasks.go":   tasksGoSrc,
				"src/tasks/scratch.go": scratchGoSrc,
			},
		},
		{
			ID:      "cand-1102",
			AgentID: "wp-tasks-test",
			Passed:  true,
			Files: map[string]string{
				"src/tasks/tasks_test.go": tasksTestGoSrc,
			},
		},
	}

	cfg := thinkstate.Config{
		Name: "golang",
		Toolchain: thinkstate.ToolchainConfig{
			MarkerFiles: []string{"go.mod"},
			Verify: []thinkstate.VerifyCommand{
				{Cmd: "go build ./..."},
				{Cmd: "go test ./..."},
			},
		},
		Timeouts: thinkstate.TimeoutsConfig{VerifySeconds: 15},
	}
	cfg.ApplyDefaults()
	goSpace := golang.New(cfg)

	assembled, rec, err := candidate.AssembleCandidatesIntoBranch(
		ctx,
		svc,
		chatAddr,
		"cand-wave-1-combined",
		"wave_reviewer",
		candidates,
		[]flows.CandidateFileSelection{
			{CandidateID: "candidate/cand-1101", Paths: []string{"candidate/cand-1101/src/tasks/tasks.go"}},
			{CandidateID: "cand-1102", Paths: []string{"*"}},
		},
		goSpace,
		"feat(wave-1): assemble tasks and tests",
	)
	if err != nil {
		t.Fatalf("AssembleCandidatesIntoBranch failed: %v", err)
	}
	if !assembled.Passed || rec.VerificationTrace != "" {
		t.Fatalf("expected combined Go build+test verification to pass, got passed=%v trace=%q", assembled.Passed, rec.VerificationTrace)
	}
	if len(rec.Files) != 2 {
		t.Fatalf("expected exactly 2 cherry-picked files (excluding scratch.go), got %+v", rec.Files)
	}

	if err := svc.ResolveCandidate(ctx, chatAddr, assembled.ID, true, "Accept wave 1"); err != nil {
		t.Fatalf("ResolveCandidate failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(wbDir, "src", "tasks", "tasks.go")); err != nil {
		t.Errorf("expected src/tasks/tasks.go on main after accept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wbDir, "src", "tasks", "tasks_test.go")); err != nil {
		t.Errorf("expected src/tasks/tasks_test.go on main after accept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wbDir, "src", "tasks", "scratch.go")); !os.IsNotExist(err) {
		t.Errorf("expected unchosen scratch.go to be excluded from assembled branch")
	}

	_, _, badErr := candidate.AssembleCandidatesIntoBranch(
		ctx,
		svc,
		chatAddr,
		"cand-bad",
		"wave_reviewer",
		candidates,
		[]flows.CandidateFileSelection{{CandidateID: "cand-9999", Paths: []string{"*"}}},
		nil,
		"bad",
	)
	if badErr == nil || !strings.Contains(badErr.Error(), "cand-1101") {
		t.Errorf("expected unknown candidate error listing available candidates, got: %v", badErr)
	}
}
