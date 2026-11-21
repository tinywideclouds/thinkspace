package generic

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

type SearchReplacePatcher struct {
	instructions string
}

func NewSearchReplacePatcher(instructions string) *SearchReplacePatcher {
	return &SearchReplacePatcher{
		instructions: instructions,
	}
}

func (p *SearchReplacePatcher) SystemInstructions() string {
	return p.instructions
}

type parsedPatch struct {
	FilePath string
	Search   string
	Replace  string
}

// parseLLMBlocks uses exact string indexing rather than regex to prevent non-greedy match failures
// if the replacement block happens to contain string literals matching the delimiters.
func parseLLMBlocks(output string) []parsedPatch {
	var patches []parsedPatch
	rem := output

	for {
		idxFile := strings.Index(rem, "### ")
		if idxFile == -1 {
			break
		}
		rem = rem[idxFile+4:]

		idxSearch := strings.Index(rem, "\n<<<< SEARCH\n")
		if idxSearch == -1 {
			break
		}
		filePath := strings.TrimSpace(rem[:idxSearch])
		rem = rem[idxSearch+13:]

		idxDivider := strings.Index(rem, "\n====\n")
		if idxDivider == -1 {
			break
		}
		searchBlock := rem[:idxDivider]
		rem = rem[idxDivider+6:]

		idxReplace := strings.Index(rem, "\n>>>> REPLACE")
		if idxReplace == -1 {
			break
		}
		replaceBlock := rem[:idxReplace]
		rem = rem[idxReplace+13:]

		patches = append(patches, parsedPatch{
			FilePath: filePath,
			Search:   searchBlock,
			Replace:  replaceBlock,
		})
	}
	return patches
}

func (p *SearchReplacePatcher) Apply(ctx context.Context, fs workspace.FileWorkspace, llmOutput string) error {
	matches := parseLLMBlocks(llmOutput)
	if len(matches) == 0 {
		return fmt.Errorf("no valid SEARCH/REPLACE blocks found in output")
	}

	fileModifications := make(map[string]string)
	var fileOrder []string

	for _, match := range matches {
		if match.FilePath == "" {
			return fmt.Errorf("patch block is missing target file path")
		}

		cleanPath := filepath.ToSlash(filepath.Clean(match.FilePath))
		if filepath.IsAbs(cleanPath) || cleanPath == "." || cleanPath == ".." || strings.HasPrefix(cleanPath, "../") {
			return fmt.Errorf("invalid or escaping target file path: %q", match.FilePath)
		}

		if strings.TrimSpace(match.Search) == "" {
			return fmt.Errorf("empty SEARCH block is not allowed for %s", cleanPath)
		}

		content, exists := fileModifications[cleanPath]
		if !exists {
			rawBytes, err := fs.ReadFile(ctx, cleanPath)
			if err != nil {
				return fmt.Errorf("cannot patch missing or unreadable file %s: %w", cleanPath, err)
			}
			content = string(rawBytes)
			fileOrder = append(fileOrder, cleanPath)
		}

		if !strings.Contains(content, match.Search) {
			return fmt.Errorf("search block not found in %s:\n%s", cleanPath, match.Search)
		}

		fileModifications[cleanPath] = strings.Replace(content, match.Search, match.Replace, 1)
	}

	for _, filePath := range fileOrder {
		if err := fs.WriteFile(ctx, filePath, []byte(fileModifications[filePath])); err != nil {
			return fmt.Errorf("writing patched file %s: %w", filePath, err)
		}
	}

	return nil
}
