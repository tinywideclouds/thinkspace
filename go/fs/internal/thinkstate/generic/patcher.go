package generic

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

func init() {
	thinkstate.DefaultPatcherRegistry().Register(thinkstate.PatchFormatSearchReplace, func(instructions string) workspace.Patcher {
		return NewSearchReplacePatcher(instructions)
	})
}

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
	IsNew    bool
	Search   string
	Replace  string
}

// parseLLMBlocks parses both in-place SEARCH/REPLACE blocks and NEW FILE creation blocks
// using exact string indexing so literal delimiters inside replacement text never truncate matches.
func parseLLMBlocks(output string) []parsedPatch {
	var patches []parsedPatch
	rem := output

	for {
		idxFile := strings.Index(rem, "### ")
		if idxFile == -1 {
			break
		}
		rem = rem[idxFile+4:]

		idxNew := strings.Index(rem, "\n<<<< NEW FILE\n")
		idxSearch := strings.Index(rem, "\n<<<< SEARCH\n")
		if idxNew == -1 && idxSearch == -1 {
			break
		}

		if idxNew != -1 && (idxSearch == -1 || idxNew < idxSearch) {
			filePath := strings.TrimSpace(rem[:idxNew])
			rem = rem[idxNew+15:]

			idxEnd := strings.Index(rem, "\n>>>> END FILE")
			if idxEnd == -1 {
				break
			}
			content := rem[:idxEnd]
			rem = rem[idxEnd+14:]

			patches = append(patches, parsedPatch{
				FilePath: filePath,
				IsNew:    true,
				Replace:  content,
			})
			continue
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
		return fmt.Errorf("no valid SEARCH/REPLACE or NEW FILE blocks found in output")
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

		if match.IsNew {
			if _, exists := fileModifications[cleanPath]; !exists {
				fileOrder = append(fileOrder, cleanPath)
			}
			fileModifications[cleanPath] = match.Replace
			continue
		}

		if strings.TrimSpace(match.Search) == "" {
			return fmt.Errorf("empty SEARCH block is not allowed for %s", cleanPath)
		}

		content, exists := fileModifications[cleanPath]
		if !exists {
			rawBytes, err := fs.ReadFile(ctx, cleanPath)
			if err != nil {
				return fmt.Errorf("cannot patch missing or unreadable file %s (use NEW FILE to create files): %w", cleanPath, err)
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
