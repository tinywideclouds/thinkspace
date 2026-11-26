package workbench_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestSummarizeUnifiedDiff_SingleAndMultiRepo(t *testing.T) {
	if got := workbench.SummarizeUnifiedDiff("   "); got != nil {
		t.Fatalf("expected nil for blank diff, got %+v", got)
	}

	singleRepoDiff := strings.Join([]string{
		"diff --git a/src/new.go b/src/new.go",
		"new file mode 100644",
		"--- /dev/null",
		"+++ b/src/new.go",
		"@@ -0,0 +1,3 @@",
		"+package main",
		"+",
		"+func New() {}",
		"diff --git a/src/main.go b/src/main.go",
		"index 1111111..2222222 100644",
		"--- a/src/main.go",
		"+++ b/src/main.go",
		"@@ -1,3 +1,4 @@",
		" package main",
		"-func oldCall() {}",
		"+func newCall() {}",
		"+func extraCall() {}",
		"diff --git a/src/legacy.go b/src/legacy.go",
		"deleted file mode 100644",
		"--- a/src/legacy.go",
		"+++ /dev/null",
		"@@ -1,2 +0,0 @@",
		"-package main",
		"-func Legacy() {}",
		"diff --git a/src/old_name.go b/src/new_name.go",
		"similarity index 100%",
		"rename from src/old_name.go",
		"rename to src/new_name.go",
	}, "\n")

	gotSingle := workbench.SummarizeUnifiedDiff(singleRepoDiff)
	wantSingle := []workbench.FileChangeRef{
		{Path: "src/new.go", Status: "added", Additions: 3, Deletions: 0},
		{Path: "src/main.go", Status: "modified", Additions: 2, Deletions: 1},
		{Path: "src/legacy.go", Status: "deleted", Additions: 0, Deletions: 2},
		{Path: "src/new_name.go", OldPath: "src/old_name.go", Status: "renamed", Additions: 0, Deletions: 0},
	}
	if !reflect.DeepEqual(gotSingle, wantSingle) {
		t.Errorf("single-repo summary mismatch:\ngot:  %+v\nwant: %+v", gotSingle, wantSingle)
	}

	multiRepoDiff := strings.Join([]string{
		"=== Repository: angular-view (no file diff) ===",
		"",
		"=== Repository: go-server ===",
		"diff --git a/src/handler.go b/src/handler.go",
		"--- a/src/handler.go",
		"+++ b/src/handler.go",
		"@@ -5,1 +5,2 @@",
		"-return nil",
		"+log.Println(\"ok\")",
		"+return nil",
	}, "\n")

	gotMulti := workbench.SummarizeUnifiedDiff(multiRepoDiff)
	wantMulti := []workbench.FileChangeRef{
		{Path: "go-server/src/handler.go", Status: "modified", Additions: 2, Deletions: 1},
	}
	if !reflect.DeepEqual(gotMulti, wantMulti) {
		t.Errorf("multi-repo summary mismatch:\ngot:  %+v\nwant: %+v", gotMulti, wantMulti)
	}
}
