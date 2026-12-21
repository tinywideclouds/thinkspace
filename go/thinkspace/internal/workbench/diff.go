package workbench

import (
	"path/filepath"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/fileutils"
)

// FileChangeRef is a lightweight pointer summary for a single file modified by a candidate,
// safe to persist in graph ledger events without storing raw diff text.
type FileChangeRef struct {
	Path      string                  `json:"path"`
	OldPath   string                  `json:"old_path,omitempty"`
	Status    string                  `json:"status"` // "added", "modified", "deleted", "renamed"
	Additions int                     `json:"additions"`
	Deletions int                     `json:"deletions"`
	Blocks    []fileutils.ChangeBlock `json:"blocks,omitempty"`
}

const (
	repoSectionPrefix = "=== Repository: "
	repoSectionSuffix = " ==="
)

func cleanDiffFilePath(raw string, repoPrefix string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "/dev/null" {
		return ""
	}
	trimmed = strings.TrimPrefix(trimmed, "a/")
	trimmed = strings.TrimPrefix(trimmed, "b/")
	clean := filepath.ToSlash(filepath.Clean(trimmed))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return ""
	}
	if repoPrefix != "" && clean != repoPrefix && !strings.HasPrefix(clean, repoPrefix+"/") {
		return repoPrefix + "/" + clean
	}
	return clean
}

func parseRepoHeader(line string) (repoName string, isHeader bool, hasDiff bool) {
	if !strings.HasPrefix(line, repoSectionPrefix) || !strings.HasSuffix(line, repoSectionSuffix) {
		return "", false, false
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(line, repoSectionPrefix), repoSectionSuffix)
	if strings.HasSuffix(inner, "(no file diff)") {
		name := strings.TrimSpace(strings.TrimSuffix(inner, "(no file diff)"))
		return name, true, false
	}
	return strings.TrimSpace(inner), true, true
}

func parseDiffGitPaths(line string) (oldPath string, newPath string, ok bool) {
	if !strings.HasPrefix(line, "diff --git ") {
		return "", "", false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(line, "diff --git "))
	idx := strings.Index(rest, " b/")
	if idx <= 0 || !strings.HasPrefix(rest, "a/") {
		return "", "", false
	}
	return strings.TrimPrefix(rest[:idx], "a/"), strings.TrimPrefix(rest[idx+1:], "b/"), true
}

// SummarizeUnifiedDiff extracts per-file paths, change statuses, and +/- line counts
// from single-repo or CompositeVersioner multi-repo unified diffs.
func SummarizeUnifiedDiff(diff string) []FileChangeRef {
	if strings.TrimSpace(diff) == "" {
		return nil
	}

	lines := strings.Split(strings.ReplaceAll(diff, "\r\n", "\n"), "\n")
	var results []FileChangeRef
	var current *FileChangeRef
	repoPrefix := ""
	inHunk := false

	flush := func() {
		if current == nil {
			return
		}
		if current.Path == "" && current.OldPath != "" {
			current.Path = current.OldPath
			current.OldPath = ""
		}
		if current.Path != "" {
			if current.Status == "" {
				current.Status = "modified"
			}
			if current.Status != "renamed" {
				current.OldPath = ""
			}
			results = append(results, *current)
		}
		current = nil
		inHunk = false
	}

	for _, line := range lines {
		if repoName, isHeader, hasDiff := parseRepoHeader(line); isHeader {
			flush()
			if hasDiff {
				repoPrefix = repoName
			} else {
				repoPrefix = ""
			}
			continue
		}

		if oldRaw, newRaw, ok := parseDiffGitPaths(line); ok {
			flush()
			oldClean := cleanDiffFilePath(oldRaw, repoPrefix)
			newClean := cleanDiffFilePath(newRaw, repoPrefix)
			status := "modified"
			if oldClean != "" && newClean != "" && oldClean != newClean {
				status = "renamed"
			}
			current = &FileChangeRef{
				Path:    newClean,
				OldPath: oldClean,
				Status:  status,
			}
			continue
		}

		if strings.HasPrefix(line, "new file mode ") {
			if current != nil {
				current.Status = "added"
			}
			continue
		}

		if strings.HasPrefix(line, "deleted file mode ") {
			if current != nil {
				current.Status = "deleted"
				if current.Path == "" && current.OldPath != "" {
					current.Path = current.OldPath
				}
			}
			continue
		}

		if strings.HasPrefix(line, "rename from ") {
			fromClean := cleanDiffFilePath(strings.TrimPrefix(line, "rename from "), repoPrefix)
			if current == nil {
				current = &FileChangeRef{}
			}
			current.OldPath = fromClean
			current.Status = "renamed"
			continue
		}

		if strings.HasPrefix(line, "rename to ") {
			toClean := cleanDiffFilePath(strings.TrimPrefix(line, "rename to "), repoPrefix)
			if current == nil {
				current = &FileChangeRef{}
			}
			current.Path = toClean
			current.Status = "renamed"
			continue
		}

		if strings.HasPrefix(line, "--- ") {
			inHunk = false
			rawOld := strings.TrimSpace(strings.TrimPrefix(line, "--- "))
			if rawOld == "/dev/null" {
				if current == nil {
					current = &FileChangeRef{}
				}
				current.Status = "added"
			} else {
				oldClean := cleanDiffFilePath(rawOld, repoPrefix)
				if current == nil && oldClean != "" {
					current = &FileChangeRef{
						Path:    oldClean,
						OldPath: oldClean,
						Status:  "modified",
					}
				} else if current != nil && current.OldPath == "" {
					current.OldPath = oldClean
				}
			}
			continue
		}

		if strings.HasPrefix(line, "+++ ") {
			inHunk = false
			rawNew := strings.TrimSpace(strings.TrimPrefix(line, "+++ "))
			if rawNew == "/dev/null" {
				if current != nil {
					current.Status = "deleted"
					if current.Path == "" && current.OldPath != "" {
						current.Path = current.OldPath
					}
				}
			} else {
				newClean := cleanDiffFilePath(rawNew, repoPrefix)
				if current == nil && newClean != "" {
					current = &FileChangeRef{
						Path:   newClean,
						Status: "modified",
					}
				} else if current != nil && newClean != "" {
					current.Path = newClean
					if current.OldPath != "" && current.OldPath != newClean && current.Status == "modified" {
						current.Status = "renamed"
					}
				}
			}
			continue
		}

		if strings.HasPrefix(line, "@@ ") {
			inHunk = true
			continue
		}

		if !inHunk || current == nil {
			continue
		}

		if strings.HasPrefix(line, "+") {
			current.Additions++
		} else if strings.HasPrefix(line, "-") {
			current.Deletions++
		}
	}

	flush()
	return results
}
