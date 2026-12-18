package engine

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/badgerview/pkg/schema"
)

const binaryCheckWindow = 4096

type EntryRecord struct {
	Key            string            `json:"key"`
	Namespace      string            `json:"namespace,omitempty"`
	Segments       map[string]string `json:"segments,omitempty"`
	SizeBytes      int               `json:"sizeBytes"`
	Version        uint64            `json:"version"`
	ExpiresAt      uint64            `json:"expiresAt,omitempty"`
	UserMeta       byte              `json:"userMeta,omitempty"`
	Encoding       string            `json:"encoding"` // "empty", "deferred", "json", "text", "hex"
	Truncated      bool              `json:"truncated,omitempty"`
	ValuePreview   string            `json:"valuePreview,omitempty"`
	JSONValue      any               `json:"jsonValue,omitempty"`
	ExtractedEdges []EdgeRef         `json:"extractedEdges,omitempty"`
}

type RecordDecoder struct {
	delimiter       string
	maxPreviewBytes int
	extractor       *EdgeExtractor
}

func NewRecordDecoder(
	delimiter string,
	maxPreviewBytes int,
	extractor *EdgeExtractor,
) *RecordDecoder {
	if delimiter == "" {
		delimiter = schema.DefaultDelimiter
	}
	if maxPreviewBytes <= 0 {
		maxPreviewBytes = DefaultMaxPreviewBytes
	}
	return &RecordDecoder{
		delimiter:       delimiter,
		maxPreviewBytes: maxPreviewBytes,
		extractor:       extractor,
	}
}

func (d *RecordDecoder) Decode(
	txn *badger.Txn,
	specs []schema.NamespaceSpec,
	item *badger.Item,
	decodeValue bool,
) (EntryRecord, error) {
	keyStr := string(item.Key())
	sp, remainder := matchNamespace(specs, keyStr)

	rec := EntryRecord{
		Key:       keyStr,
		SizeBytes: int(item.ValueSize()),
		Version:   item.Version(),
		ExpiresAt: item.ExpiresAt(),
		UserMeta:  item.UserMeta(),
		Encoding:  "empty",
	}

	var scopeParts []string
	if sp != nil {
		rec.Namespace = sp.Prefix
		delim := sp.Delimiter
		if delim == "" {
			delim = d.delimiter
		}
		if remainder != "" {
			parts := strings.Split(remainder, delim)
			scopeParts = parts
			if len(sp.Segments) > 0 {
				segMap := make(map[string]string, len(sp.Segments))
				for idx, segName := range sp.Segments {
					if idx < len(parts) {
						if idx == len(sp.Segments)-1 && len(parts) > len(sp.Segments) {
							segMap[segName] = strings.Join(parts[idx:], delim)
						} else {
							segMap[segName] = parts[idx]
						}
					}
				}
				rec.Segments = segMap
			}
		}
	} else {
		scopeParts = strings.Split(keyStr, d.delimiter)
	}

	if !decodeValue {
		if rec.SizeBytes > 0 {
			rec.Encoding = "deferred"
		}
		rec.ExtractedEdges = d.extractor.ExtractKeyOnly(txn, keyStr, sp, scopeParts)
		return rec, nil
	}

	var parsedMap map[string]any
	err := item.Value(func(val []byte) error {
		rec.SizeBytes = len(val)
		if len(val) == 0 {
			rec.Encoding = "empty"
			return nil
		}

		sample := val
		if len(sample) > d.maxPreviewBytes {
			sample = sample[:d.maxPreviewBytes]
			rec.Truncated = true
		}

		if isBinaryBytes(sample) {
			rec.Encoding = "hex"
			hexCap := min(len(sample), 512)
			rec.ValuePreview = hex.EncodeToString(sample[:hexCap])
			if len(val) > hexCap {
				rec.Truncated = true
			}
			return nil
		}

		trimmed := bytes.TrimSpace(val)
		if !rec.Truncated && len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
			var genericJSON any
			if jsonErr := json.Unmarshal(trimmed, &genericJSON); jsonErr == nil {
				rec.Encoding = "json"
				rec.JSONValue = genericJSON
				if m, ok := genericJSON.(map[string]any); ok {
					parsedMap = m
				}
				if pretty, pErr := json.MarshalIndent(genericJSON, "", "  "); pErr == nil {
					if len(pretty) > d.maxPreviewBytes {
						rec.ValuePreview = string(trimValidUTF8(pretty[:d.maxPreviewBytes]))
						rec.Truncated = true
					} else {
						rec.ValuePreview = string(pretty)
					}
				}
				return nil
			}
		}

		rec.Encoding = "text"
		rec.ValuePreview = string(trimValidUTF8(sample))
		return nil
	})
	if err != nil {
		return EntryRecord{}, err
	}

	rec.ExtractedEdges = d.extractor.ExtractAll(txn, keyStr, sp, scopeParts, parsedMap)
	return rec, nil
}

func (d *RecordDecoder) ProjectGraphNode(rec EntryRecord, sp *schema.NamespaceSpec) GraphNode {
	node := GraphNode{
		ID:        rec.Key,
		Key:       rec.Key,
		Namespace: rec.Namespace,
		Kind:      rec.Namespace,
		Title:     trailingSegment(rec.Key, d.delimiter),
		Accent:    "slate",
		SizeBytes: rec.SizeBytes,
	}
	if node.Kind == "" {
		node.Kind = rec.Encoding
	}
	if sp != nil {
		node.IsIndex = sp.IsIndex
		if sp.Accent != "" {
			node.Accent = sp.Accent
		} else if sp.IsIndex {
			node.Accent = "cyan"
		}
	}

	if len(rec.Segments) > 0 {
		node.Metadata = make(map[string]string, len(rec.Segments))
		for k, v := range rec.Segments {
			node.Metadata[k] = v
		}
	}

	m, isObj := rec.JSONValue.(map[string]any)
	if !isObj {
		if rec.Encoding == "text" && rec.ValuePreview != "" {
			node.Subtitle = truncateOneLine(rec.ValuePreview, 120)
		}
		return node
	}

	if sp != nil && sp.KindField != "" {
		if rawVal, ok := resolveJSONPath(m, sp.KindField); ok {
			if rawKind, isStr := rawVal.(string); isStr && strings.TrimSpace(rawKind) != "" {
				node.Kind = strings.TrimSpace(rawKind)
			}
		}
	} else if rawKind, ok := m["type"].(string); ok && strings.TrimSpace(rawKind) != "" {
		node.Kind = strings.TrimSpace(rawKind)
	}

	var titleCandidates []string
	if sp != nil && sp.TitleField != "" {
		titleCandidates = append(titleCandidates, sp.TitleField)
	}
	titleCandidates = append(titleCandidates, "title", "name", "path", "active_shard")
	for _, field := range titleCandidates {
		if rawVal, ok := resolveJSONPath(m, field); ok {
			if s, isStr := rawVal.(string); isStr && strings.TrimSpace(s) != "" {
				node.Title = truncateOneLine(s, 80)
				break
			}
		}
	}

	var subCandidates []string
	if sp != nil && sp.SubtitleField != "" {
		subCandidates = append(subCandidates, sp.SubtitleField)
	}
	subCandidates = append(subCandidates, "content", "summary", "overview", "description")
	for _, field := range subCandidates {
		if rawVal, ok := resolveJSONPath(m, field); ok {
			if s, isStr := rawVal.(string); isStr && strings.TrimSpace(s) != "" {
				line := truncateOneLine(s, 140)
				if line != node.Title {
					node.Subtitle = line
					break
				}
			}
		}
	}

	tagsField := "tags"
	if sp != nil && sp.TagsField != "" {
		tagsField = sp.TagsField
	}
	if rawVal, ok := resolveJSONPath(m, tagsField); ok {
		if rawTags, isSlice := rawVal.([]any); isSlice {
			for _, t := range rawTags {
				if ts, isStr := t.(string); isStr && strings.TrimSpace(ts) != "" {
					node.Tags = append(node.Tags, strings.TrimSpace(ts))
				}
			}
		}
	}

	if rawMeta, ok := m["metadata"].(map[string]any); ok && len(rawMeta) > 0 {
		if node.Metadata == nil {
			node.Metadata = make(map[string]string)
		}
		for k, v := range rawMeta {
			if sv, isStr := v.(string); isStr && sv != "" && len(sv) <= 96 {
				node.Metadata["meta."+k] = sv
			}
		}
	}

	return node
}

// resolveJSONPath traverses a dot-separated field path (e.g. "edges" or "data.fork_point"),
// transparently decoding embedded JSON strings or base64-encoded JSON byte slices.
func resolveJSONPath(root map[string]any, dotPath string) (any, bool) {
	if root == nil || strings.TrimSpace(dotPath) == "" {
		return nil, false
	}
	segments := strings.Split(strings.TrimSpace(dotPath), ".")
	var current any = root

	for i, seg := range segments {
		m, ok := coerceToJSONObject(current)
		if !ok {
			return nil, false
		}
		val, exists := m[seg]
		if !exists || val == nil {
			return nil, false
		}
		if i == len(segments)-1 {
			return val, true
		}
		current = val
	}
	return current, true
}

func coerceToJSONObject(v any) (map[string]any, bool) {
	if m, ok := v.(map[string]any); ok {
		return m, true
	}
	s, isStr := v.(string)
	if !isStr {
		return nil, false
	}
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return nil, false
	}
	if strings.HasPrefix(trimmed, "{") {
		var parsed map[string]any
		if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
			return parsed, true
		}
	}
	if decoded, err := base64.StdEncoding.DecodeString(trimmed); err == nil {
		decTrim := bytes.TrimSpace(decoded)
		if len(decTrim) > 0 && decTrim[0] == '{' {
			var parsed map[string]any
			if jErr := json.Unmarshal(decTrim, &parsed); jErr == nil {
				return parsed, true
			}
		}
	}
	return nil, false
}

func trailingSegment(key string, delim string) string {
	idx := strings.LastIndex(key, delim)
	if idx >= 0 && idx+1 < len(key) {
		return key[idx+1:]
	}
	return key
}

func truncateOneLine(s string, maxRunes int) string {
	clean := strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	runes := []rune(clean)
	if len(runes) <= maxRunes {
		return clean
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}

func isBinaryBytes(sample []byte) bool {
	if len(sample) == 0 {
		return false
	}
	check := sample
	if len(check) > binaryCheckWindow {
		check = check[:binaryCheckWindow]
	}
	if bytes.IndexByte(check, 0) != -1 {
		return true
	}
	check = trimValidUTF8(check)
	return !utf8.Valid(check)
}

func trimValidUTF8(b []byte) []byte {
	for i := 0; i < utf8.UTFMax && len(b) > 0; i++ {
		r, width := utf8.DecodeLastRune(b)
		if r != utf8.RuneError || width != 1 {
			return b
		}
		b = b[:len(b)-1]
	}
	return b
}
