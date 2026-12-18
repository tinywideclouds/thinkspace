package schema

import (
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

const DefaultDelimiter = ":"

type ValueEncoding string

const (
	EncodingAuto    ValueEncoding = "auto"
	EncodingJSON    ValueEncoding = "json"
	EncodingKeyOnly ValueEncoding = "key_only"
	EncodingText    ValueEncoding = "text"
	EncodingBinary  ValueEncoding = "binary"
)

type EdgeSourceKind string

const (
	EdgeFromJSONMap            EdgeSourceKind = "json_map"
	EdgeFromJSONStringSlice    EdgeSourceKind = "json_string_slice"
	EdgeFromJSONField          EdgeSourceKind = "json_field"
	EdgeFromTrailingKeySegment EdgeSourceKind = "trailing_key_segment"
)

type EdgeRule struct {
	Name           string         `yaml:"name" json:"name"`
	SourceKind     EdgeSourceKind `yaml:"source_kind" json:"sourceKind"`
	JSONField      string         `yaml:"json_field,omitempty" json:"jsonField,omitempty"`
	TargetPrefixes []string       `yaml:"target_prefixes,omitempty" json:"targetPrefixes,omitempty"`
	ScopeSegments  int            `yaml:"scope_segments,omitempty" json:"scopeSegments,omitempty"`
	Dashed         bool           `yaml:"dashed,omitempty" json:"dashed,omitempty"`
}

// SequenceEdgeRule projects ordered secondary-index keys into sequential edges between
// consecutive target primary records within the same partition (GroupSegments).
type SequenceEdgeRule struct {
	Label          string   `yaml:"label,omitempty" json:"label,omitempty"`
	GroupSegments  int      `yaml:"group_segments" json:"groupSegments"`
	TargetSegment  int      `yaml:"target_segment,omitempty" json:"targetSegment,omitempty"` // 0 or negative = trailing segment
	TargetPrefixes []string `yaml:"target_prefixes" json:"targetPrefixes"`
	ScopeSegments  int      `yaml:"scope_segments,omitempty" json:"scopeSegments,omitempty"`
	OnlyIfUnlinked bool     `yaml:"only_if_unlinked,omitempty" json:"onlyIfUnlinked,omitempty"`
	Dashed         bool     `yaml:"dashed,omitempty" json:"dashed,omitempty"`
}

type NamespaceSpec struct {
	Prefix         string            `yaml:"prefix" json:"prefix"`
	Label          string            `yaml:"label" json:"label"`
	Description    string            `yaml:"description,omitempty" json:"description,omitempty"`
	Delimiter      string            `yaml:"delimiter,omitempty" json:"delimiter,omitempty"`
	Segments       []string          `yaml:"segments,omitempty" json:"segments,omitempty"`
	ValueEncoding  ValueEncoding     `yaml:"value_encoding,omitempty" json:"valueEncoding,omitempty"`
	IsIndex        bool              `yaml:"is_index,omitempty" json:"isIndex,omitempty"`
	IncludeInGraph *bool             `yaml:"include_in_graph,omitempty" json:"includeInGraph,omitempty"`
	Priority       int               `yaml:"priority,omitempty" json:"priority,omitempty"`
	TitleField     string            `yaml:"title_field,omitempty" json:"titleField,omitempty"`
	SubtitleField  string            `yaml:"subtitle_field,omitempty" json:"subtitleField,omitempty"`
	KindField      string            `yaml:"kind_field,omitempty" json:"kindField,omitempty"`
	TagsField      string            `yaml:"tags_field,omitempty" json:"tagsField,omitempty"`
	Accent         string            `yaml:"accent,omitempty" json:"accent,omitempty"`
	Edges          []EdgeRule        `yaml:"edges,omitempty" json:"edges,omitempty"`
	SequenceEdge   *SequenceEdgeRule `yaml:"sequence_edge,omitempty" json:"sequenceEdge,omitempty"`
}

func (n NamespaceSpec) GraphEnabled() bool {
	if n.IncludeInGraph == nil {
		return true
	}
	return *n.IncludeInGraph
}

type Descriptor struct {
	Version    int             `yaml:"version" json:"version"`
	Store      string          `yaml:"store,omitempty" json:"store,omitempty"`
	Delimiter  string          `yaml:"delimiter,omitempty" json:"delimiter,omitempty"`
	Namespaces []NamespaceSpec `yaml:"namespaces" json:"namespaces"`
}

// ParseYAML decodes and normalizes a navigator YAML descriptor, ordering namespaces
// from longest prefix to shortest so specific prefixes match before broader ones.
func ParseYAML(raw []byte) (Descriptor, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return Descriptor{}, nil
	}

	var desc Descriptor
	if err := yaml.Unmarshal(raw, &desc); err != nil {
		return Descriptor{}, fmt.Errorf("badgerview schema: invalid YAML: %w", err)
	}

	rootDelim := desc.Delimiter
	if rootDelim == "" {
		rootDelim = DefaultDelimiter
	}
	desc.Delimiter = rootDelim

	seen := make(map[string]bool, len(desc.Namespaces))
	normalized := make([]NamespaceSpec, 0, len(desc.Namespaces))

	for _, ns := range desc.Namespaces {
		delim := ns.Delimiter
		if delim == "" {
			delim = rootDelim
		}
		cleanPrefix := strings.Trim(strings.TrimSpace(ns.Prefix), delim)
		if cleanPrefix == "" {
			return Descriptor{}, fmt.Errorf("badgerview schema: namespace entry missing 'prefix'")
		}
		if seen[cleanPrefix] {
			return Descriptor{}, fmt.Errorf("badgerview schema: duplicate namespace prefix %q", cleanPrefix)
		}
		seen[cleanPrefix] = true

		ns.Prefix = cleanPrefix
		ns.Delimiter = delim
		if strings.TrimSpace(ns.Label) == "" {
			ns.Label = cleanPrefix
		}
		if ns.ValueEncoding == "" {
			if ns.IsIndex {
				ns.ValueEncoding = EncodingKeyOnly
			} else {
				ns.ValueEncoding = EncodingAuto
			}
		}
		if ns.SequenceEdge != nil && strings.TrimSpace(ns.SequenceEdge.Label) == "" {
			ns.SequenceEdge.Label = "next"
		}
		normalized = append(normalized, ns)
	}

	sort.Slice(normalized, func(i, j int) bool {
		return len(normalized[i].Prefix) > len(normalized[j].Prefix)
	})
	desc.Namespaces = normalized
	return desc, nil
}
