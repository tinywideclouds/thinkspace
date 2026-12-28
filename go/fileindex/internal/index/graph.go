package index

import (
	"context"
	"sort"
	"strings"
)

// RelationKind describes why two workbench files are connected in the local Information AST.
type RelationKind string

const (
	RelationOutbound RelationKind = "outbound_link"
	RelationBacklink RelationKind = "backlink"
	RelationSibling  RelationKind = "same_work"
	RelationTopic    RelationKind = "shared_topic"
)

// RelatedFile summarizes a connected file already present in the workbench.
type RelatedFile struct {
	Path         string       `json:"path"`
	URI          string       `json:"uri"`
	CanonicalURI string       `json:"canonicalUri,omitempty"`
	Title        string       `json:"title"`
	Relation     RelationKind `json:"relation"`
	Tokens       int          `json:"tokens,omitempty"`
	Headings     []string     `json:"headings,omitempty"`
	SharedTopics []string     `json:"sharedTopics,omitempty"`
	Score        float64      `json:"score"`
}

// normalizeGraphRef canonicalizes scheme URIs ("wiki://en/Cuneiform.md" -> "wiki://en/cuneiform")
// so outbound links without format extensions match piped snapshot files cleanly.
func normalizeGraphRef(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	base, frag, hasFrag := strings.Cut(s, "#")
	for _, ext := range []string{".md", ".xml", ".html"} {
		if strings.Contains(base, "://") && strings.HasSuffix(base, ext) {
			base = strings.TrimSuffix(base, ext)
			break
		}
	}
	base = strings.ReplaceAll(base, " ", "_")
	if hasFrag && frag != "" {
		return base + "#" + strings.ReplaceAll(frag, " ", "_")
	}
	return base
}

func hasGraphLink(links map[string]struct{}, exact, base string) bool {
	if len(links) == 0 {
		return false
	}
	if exact != "" {
		if _, ok := links[exact]; ok {
			return true
		}
	}
	if base != "" {
		if _, ok := links[base]; ok {
			return true
		}
	}
	return false
}

// Related resolves the local Information AST neighborhood for target (accepting a relative path,
// `fs://` URI, or canonical external URI such as `wiki://en/Epic_of_Gilgamesh`), returning
// connected files actually present in scope ranked by outbound link, backlink, sibling work, or shared tags.
func (s *Service) Related(ctx context.Context, scope string, target string, limit int) ([]RelatedFile, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = DefaultLimit
	} else if limit > MaxLimit {
		limit = MaxLimit
	}

	cleanScope := strings.TrimSpace(scope)
	rawTarget := strings.TrimSpace(target)
	if cleanScope == "" || rawTarget == "" {
		return []RelatedFile{}, nil
	}

	targetRelPath := normalizeRelPath(rawTarget)
	if parsedFS, ok := ParseURI(rawTarget); ok {
		targetRelPath = parsedFS
	}
	normTargetRef := normalizeGraphRef(rawTarget)

	s.mu.RLock()
	sc, exists := s.scopes[cleanScope]
	var docs []indexedDoc
	var anchor *indexedDoc
	if exists {
		docs = make([]indexedDoc, 0, len(sc.docs))
		for _, d := range sc.docs {
			docs = append(docs, d)
			if anchor == nil {
				if (targetRelPath != "" && (d.record.Path == targetRelPath || strings.HasSuffix(d.record.Path, "/"+targetRelPath))) ||
					(normTargetRef != "" && d.normCanon != "" && d.normCanon == normTargetRef) {
					cp := d
					anchor = &cp
				}
			}
		}
	}
	s.mu.RUnlock()

	if anchor == nil || len(docs) <= 1 {
		return []RelatedFile{}, nil
	}

	anchorTags := make(map[string]string, len(anchor.record.Tags))
	for _, t := range anchor.record.Tags {
		clean := strings.ToLower(strings.TrimSpace(t))
		if clean != "" {
			anchorTags[clean] = t
		}
	}

	anchorCanonBase, _, _ := strings.Cut(anchor.normCanon, "#")
	out := make([]RelatedFile, 0)

	for _, cand := range docs {
		if cand.record.Path == anchor.record.Path {
			continue
		}

		candCanonBase, _, _ := strings.Cut(cand.normCanon, "#")

		var rel RelationKind
		score := 0.0

		// 1. Outbound link from anchor -> cand
		if (cand.normCanon != "" && hasGraphLink(anchor.normLinks, cand.normCanon, candCanonBase)) ||
			hasGraphLink(anchor.normLinks, normalizeGraphRef(cand.record.Path), "") {
			rel = RelationOutbound
			score += 10.0
		}

		// 2. Backlink from cand -> anchor
		if (anchor.normCanon != "" && hasGraphLink(cand.normLinks, anchor.normCanon, anchorCanonBase)) ||
			hasGraphLink(cand.normLinks, normalizeGraphRef(anchor.record.Path), "") {
			if rel == "" {
				rel = RelationBacklink
			}
			score += 8.0
		}

		// 3. Sibling sections piped from the same parent book/article
		if anchor.normParent != "" && (cand.normParent == anchor.normParent || cand.normCanon == anchor.normParent) {
			if rel == "" {
				rel = RelationSibling
			}
			score += 7.0
		} else if cand.normParent != "" && cand.normParent == anchor.normCanon {
			if rel == "" {
				rel = RelationSibling
			}
			score += 7.0
		}

		// 4. Shared topics/tags
		var shared []string
		for _, ct := range cand.record.Tags {
			key := strings.ToLower(strings.TrimSpace(ct))
			if orig, ok := anchorTags[key]; ok {
				shared = append(shared, orig)
			}
		}
		if len(shared) > 0 {
			if rel == "" {
				rel = RelationTopic
			}
			score += float64(len(shared)) * 2.5
		}

		if score <= 0 {
			continue
		}

		out = append(out, RelatedFile{
			Path:         cand.record.Path,
			URI:          cand.uri,
			CanonicalURI: cand.record.CanonicalURI,
			Title:        cand.record.Title,
			Relation:     rel,
			Tokens:       cand.record.Tokens,
			Headings:     append([]string(nil), cand.record.Headings...),
			SharedTopics: shared,
			Score:        score,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Path < out[j].Path
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}