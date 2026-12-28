package generic

import (
	"context"
	"fmt"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// DefaultSearchReplaceInstructions provides canonical patch formatting rules whenever a generic
// ThinkState YAML omits roles.worker.patcher_instructions, ensuring workers are never dispatched
// without the grammar required by SearchReplacePatcher.Apply.
const DefaultSearchReplaceInstructions = `Modify existing files or create new files using structured patch blocks.
Every file block MUST be preceded by a level-3 Markdown header specifying the exact relative file path:

1. To create or completely replace a file, use <<<< NEW FILE and >>>> END FILE:
### path/to/file.ext
<<<< NEW FILE
<full file contents>
>>>> END FILE

2. To update part of an existing file, use <<<< SEARCH, ====, and >>>> REPLACE:
### path/to/file.ext
<<<< SEARCH
<exact existing lines>
====
<replacement lines>
>>>> REPLACE`

func init() {
	thinkstate.DefaultPatcherRegistry().Register(thinkstate.PatchFormatSearchReplace, func(instructions string) workbench.Patcher {
		return NewSearchReplacePatcher(instructions)
	})
}

type SearchReplacePatcher struct {
	instructions string
}

func NewSearchReplacePatcher(instructions string) *SearchReplacePatcher {
	if strings.TrimSpace(instructions) == "" {
		instructions = DefaultSearchReplaceInstructions
	}
	return &SearchReplacePatcher{
		instructions: instructions,
	}
}

func (p *SearchReplacePatcher) SystemInstructions() string {
	if p == nil || strings.TrimSpace(p.instructions) == "" {
		return DefaultSearchReplaceInstructions
	}
	return p.instructions
}

type parsedPatch struct {
	FilePath string
	IsNew    bool
	Search   string
	Replace  string
}

func normalizeLF(s string) string {
	if !strings.Contains(s, "\r") {
		return s
	}
	return strings.ReplaceAll(s, "\r\n", "\n")
}

// parseLLMBlocks parses both in-place SEARCH/REPLACE blocks and NEW FILE creation blocks
// line-by-line after CRLF normalization so prose `### Heading` lines never hijack file headers
// and unclosed/truncated blocks surface explicit errors.
func parseLLMBlocks(output string) ([]parsedPatch, error) {
	norm := normalizeLF(output)
	lines := strings.Split(norm, "\n")

	var patches []parsedPatch
	currentFile := ""

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)

		if strings.HasPrefix(trimmed, "### ") {
			candidatePath := strings.TrimSpace(strings.TrimPrefix(trimmed, "### "))
			candidatePath = strings.Trim(candidatePath, "`")
			if candidatePath != "" {
				currentFile = candidatePath
			}
			continue
		}

		if trimmed == "<<<< NEW FILE" {
			start := i + 1
			end := -1
			for j := start; j < len(lines); j++ {
				if strings.TrimSpace(lines[j]) == ">>>> END FILE" {
					end = j
					break
				}
			}
			if end == -1 {
				return nil, fmt.Errorf("unclosed <<<< NEW FILE block for %q (missing >>>> END FILE)", currentFile)
			}
			patches = append(patches, parsedPatch{
				FilePath: currentFile,
				IsNew:    true,
				Replace:  strings.Join(lines[start:end], "\n"),
			})
			i = end
			continue
		}

		if trimmed == "<<<< SEARCH" {
			searchStart := i + 1
			divider := -1
			replaceEnd := -1
			for j := searchStart; j < len(lines); j++ {
				t := strings.TrimSpace(lines[j])
				if divider == -1 && t == "====" {
					divider = j
					continue
				}
				if divider != -1 && t == ">>>> REPLACE" {
					replaceEnd = j
					break
				}
			}
			if divider == -1 || replaceEnd == -1 {
				return nil, fmt.Errorf("malformed <<<< SEARCH block for %q (missing ==== or >>>> REPLACE)", currentFile)
			}
			patches = append(patches, parsedPatch{
				FilePath: currentFile,
				Search:   strings.Join(lines[searchStart:divider], "\n"),
				Replace:  strings.Join(lines[divider+1:replaceEnd], "\n"),
			})
			i = replaceEnd
		}
	}

	return patches, nil
}

func (p *SearchReplacePatcher) Apply(ctx context.Context, fs workbench.FileWorkspace, llmOutput string) error {
	if fs == nil {
		return fmt.Errorf("target file workspace is nil")
	}

	matches, parseErr := parseLLMBlocks(llmOutput)
	if parseErr != nil {
		return parseErr
	}
	if len(matches) == 0 {
		return fmt.Errorf("no valid SEARCH/REPLACE or NEW FILE blocks found in output")
	}

	fileModifications := make(map[string]string)
	var fileOrder []string

	for _, match := range matches {
		if strings.TrimSpace(match.FilePath) == "" {
			return fmt.Errorf("patch block is missing target file path header (### path/to/file)")
		}

		cleanPath, sanitizeErr := workbench.SanitizeRelativePath(match.FilePath)
		if sanitizeErr != nil || cleanPath == "" {
			return fmt.Errorf("invalid or escaping target file path %q: %w", match.FilePath, sanitizeErr)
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
			content = normalizeLF(string(rawBytes))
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