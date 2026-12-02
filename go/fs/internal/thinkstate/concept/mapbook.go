package concept

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
	"gopkg.in/yaml.v3"
)

type ConceptMapbook struct{}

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
	layers := make(map[thinkstate.MapbookLayer]string)

	var tocBuilder strings.Builder
	tocBuilder.WriteString("Table of Contents:\n")

	conceptIndex := make(map[string][]string)

	if workspace != nil {
		entries, err := workspace.ListTree(ctx)
		if err != nil {
			return nil, fmt.Errorf("walking workspace for concept mapbook: %w", err)
		}

		for _, entry := range entries {
			if entry.IsDir || !strings.HasSuffix(entry.Name, ".md") {
				continue
			}
			slashPath := entry.Path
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

			title := fm.Title
			if title == "" {
				title = path.Base(slashPath)
			}

			fmt.Fprintf(&tocBuilder, "- %s (%s)\n", slashPath, title)
			if fm.Overview != "" {
				fmt.Fprintf(&tocBuilder, "  Overview: %s\n", fm.Overview)
			}

			for _, tag := range fm.Tags {
				if trimmed := strings.TrimSpace(tag); trimmed != "" {
					conceptIndex[trimmed] = append(conceptIndex[trimmed], slashPath)
				}
			}
		}
	}

	layers[thinkstate.LayerStructural] = tocBuilder.String()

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

	return layers, nil
}

func (m *ConceptMapbook) extractFrontmatter(content string) string {
	if !strings.HasPrefix(content, "---") {
		return ""
	}
	parts := strings.SplitN(content, "---", 3)
	if len(parts) >= 3 {
		return strings.TrimSpace(parts[1])
	}
	return ""
}
