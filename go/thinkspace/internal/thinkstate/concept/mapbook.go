package concept

import (
	"context"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
	"gopkg.in/yaml.v3"
)

type ConceptMapbook struct{}

var _ thinkstate.TieredMapbook = (*ConceptMapbook)(nil)

func NewConceptMapbook() *ConceptMapbook {
	return &ConceptMapbook{}
}

type Frontmatter struct {
	Title    string   `yaml:"title"`
	Overview string   `yaml:"overview"`
	Tags     []string `yaml:"tags"`
}

func isIgnoredConceptPath(slashPath string) bool {
	parts := strings.Split(slashPath, "/")
	for i := 0; i < len(parts)-1; i++ {
		seg := parts[i]
		if seg == "chats" || strings.HasPrefix(seg, ".") {
			return true
		}
	}
	base := parts[len(parts)-1]
	return strings.HasPrefix(base, ".")
}

func (m *ConceptMapbook) GenerateLayers(ctx context.Context, workspace workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	return m.GenerateLayersForTier(ctx, workspace, thinkstate.MapbookTierFull)
}

func (m *ConceptMapbook) GenerateLayersForTier(
	ctx context.Context,
	workspace workbench.WorkspaceFS,
	tier thinkstate.MapbookTier,
) (map[thinkstate.MapbookLayer]string, error) {
	normTier := thinkstate.NormalizeMapbookTier(tier)
	if normTier == thinkstate.MapbookTierNone {
		return nil, nil
	}
	isCompact := normTier == thinkstate.MapbookTierCompact

	layers := make(map[thinkstate.MapbookLayer]string)

	var tocBuilder strings.Builder
	tocBuilder.WriteString("Table of Contents:\n")

	conceptIndex := make(map[string][]string)

	if workspace != nil {
		entries, err := workspace.ListTree(ctx)
		if err != nil {
			return nil, fmt.Errorf("walking workspace for concept mapbook: %w", err)
		}

		sort.Slice(entries, func(i, j int) bool {
			return entries[i].Path < entries[j].Path
		})

		for _, entry := range entries {
			slashPath := strings.TrimPrefix(entry.Path, "./")
			name := entry.Name
			if name == "" {
				name = path.Base(slashPath)
			}
			if entry.IsDir || !strings.HasSuffix(name, ".md") {
				continue
			}
			if isIgnoredConceptPath(slashPath) {
				continue
			}

			content, readErr := workspace.ReadFile(ctx, slashPath)
			if readErr != nil {
				return nil, fmt.Errorf("reading markdown file %s: %w", slashPath, readErr)
			}

			var fm Frontmatter
			if fmData := m.extractFrontmatter(string(content)); fmData != "" {
				if unmarshalErr := yaml.Unmarshal([]byte(fmData), &fm); unmarshalErr != nil {
					return nil, fmt.Errorf("parsing frontmatter in %s: %w", slashPath, unmarshalErr)
				}
			}

			title := strings.TrimSpace(fm.Title)
			if title == "" {
				title = path.Base(slashPath)
			}

			fmt.Fprintf(&tocBuilder, "- %s (%s)\n", slashPath, title)
			if !isCompact {
				if overview := strings.TrimSpace(fm.Overview); overview != "" {
					fmt.Fprintf(&tocBuilder, "  Overview: %s\n", overview)
				}

				for _, tag := range fm.Tags {
					trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(tag), "#"))
					if trimmed != "" && !slices.Contains(conceptIndex[trimmed], slashPath) {
						conceptIndex[trimmed] = append(conceptIndex[trimmed], slashPath)
					}
				}
			}
		}
	}

	layers[thinkstate.LayerStructural] = tocBuilder.String()

	if !isCompact {
		var indexBuilder strings.Builder
		indexBuilder.WriteString("Conceptual Index (Tags to Files):\n")
		if len(conceptIndex) == 0 {
			indexBuilder.WriteString("No tagged files found yet.\n")
		} else {
			tags := make([]string, 0, len(conceptIndex))
			for tag := range conceptIndex {
				tags = append(tags, tag)
			}
			sort.Strings(tags)
			for _, tag := range tags {
				fmt.Fprintf(&indexBuilder, "#%s -> %s\n", tag, strings.Join(conceptIndex[tag], ", "))
			}
		}
		layers[thinkstate.LayerConceptual] = indexBuilder.String()
	}

	return layers, nil
}

// extractFrontmatter extracts YAML frontmatter strictly when line 1 is `---` and a closing `---`
// line appears before any Markdown heading or blank-line-separated prose block.
func (m *ConceptMapbook) extractFrontmatter(content string) string {
	norm := strings.ReplaceAll(content, "\r\n", "\n")
	norm = strings.TrimPrefix(norm, "\uFEFF")
	if !strings.HasPrefix(norm, "---\n") {
		return ""
	}

	rest := norm[4:]
	lines := strings.Split(rest, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "---" || trimmed == "..." {
			candidate := strings.TrimSpace(strings.Join(lines[:i], "\n"))
			if candidate == "" || !strings.Contains(candidate, ":") {
				return ""
			}
			return candidate
		}
		if strings.HasPrefix(trimmed, "# ") || strings.HasPrefix(trimmed, "## ") {
			return ""
		}
	}
	return ""
}