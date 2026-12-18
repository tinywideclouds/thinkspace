package engine

import (
	"fmt"
	"sort"
	"strings"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/badgerview/pkg/schema"
)

type EdgeRef struct {
	ID        string `json:"id"`
	SourceKey string `json:"sourceKey"`
	TargetKey string `json:"targetKey"`
	Label     string `json:"label"`
	Dashed    bool   `json:"dashed,omitempty"`
}

type EdgeExtractor struct {
	defaultDelim string
}

func NewEdgeExtractor(defaultDelim string) *EdgeExtractor {
	if defaultDelim == "" {
		defaultDelim = schema.DefaultDelimiter
	}
	return &EdgeExtractor{defaultDelim: defaultDelim}
}

func (e *EdgeExtractor) ExtractKeyOnly(
	txn *badger.Txn,
	sourceKey string,
	sp *schema.NamespaceSpec,
	scopeParts []string,
) []EdgeRef {
	if sp == nil || len(scopeParts) == 0 {
		return nil
	}
	var out []EdgeRef
	for _, rule := range sp.Edges {
		if rule.SourceKind != schema.EdgeFromTrailingKeySegment {
			continue
		}
		trailingID := scopeParts[len(scopeParts)-1]
		targetKey := e.resolveTargetKey(txn, sp, scopeParts, rule, trailingID)
		if targetKey != "" && targetKey != sourceKey {
			out = append(out, makeEdgeRef(sourceKey, targetKey, rule.Name, rule.Dashed))
		}
	}
	return out
}

func (e *EdgeExtractor) ExtractAll(
	txn *badger.Txn,
	sourceKey string,
	sp *schema.NamespaceSpec,
	scopeParts []string,
	jsonMap map[string]any,
) []EdgeRef {
	edges := e.ExtractKeyOnly(txn, sourceKey, sp, scopeParts)
	seen := make(map[string]bool, len(edges))
	for _, ref := range edges {
		seen[ref.ID] = true
	}

	addEdge := func(targetKey, label string, dashed bool) {
		if targetKey == "" || targetKey == sourceKey {
			return
		}
		ref := makeEdgeRef(sourceKey, targetKey, label, dashed)
		if !seen[ref.ID] {
			seen[ref.ID] = true
			edges = append(edges, ref)
		}
	}

	if sp != nil && jsonMap != nil {
		for _, rule := range sp.Edges {
			val, found := resolveJSONPath(jsonMap, rule.JSONField)
			if !found {
				continue
			}
			switch rule.SourceKind {
			case schema.EdgeFromJSONMap:
				if rawSub, ok := coerceToJSONObject(val); ok {
					keys := make([]string, 0, len(rawSub))
					for k := range rawSub {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					for _, mapKey := range keys {
						if targetID, isStr := rawSub[mapKey].(string); isStr && strings.TrimSpace(targetID) != "" {
							tk := e.resolveTargetKey(txn, sp, scopeParts, rule, strings.TrimSpace(targetID))
							lbl := mapKey
							if rule.Name != "" && rule.Name != "edges" {
								lbl = rule.Name + ":" + mapKey
							}
							addEdge(tk, lbl, rule.Dashed)
						}
					}
				}
			case schema.EdgeFromJSONStringSlice:
				if rawList, ok := val.([]any); ok {
					for _, elem := range rawList {
						if targetID, isStr := elem.(string); isStr && strings.TrimSpace(targetID) != "" {
							tk := e.resolveTargetKey(txn, sp, scopeParts, rule, strings.TrimSpace(targetID))
							addEdge(tk, rule.Name, rule.Dashed)
						}
					}
				}
			case schema.EdgeFromJSONField:
				if targetID, ok := val.(string); ok && strings.TrimSpace(targetID) != "" {
					tk := e.resolveTargetKey(txn, sp, scopeParts, rule, strings.TrimSpace(targetID))
					addEdge(tk, rule.Name, rule.Dashed)
				}
			}
		}
		return edges
	}

	if sp == nil && jsonMap != nil && len(scopeParts) >= 2 {
		parentPrefix := strings.Join(scopeParts[:len(scopeParts)-1], e.defaultDelim)
		if rawEdges, ok := jsonMap["edges"].(map[string]any); ok {
			keys := make([]string, 0, len(rawEdges))
			for k := range rawEdges {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if tid, isStr := rawEdges[k].(string); isStr && tid != "" {
					candKey := parentPrefix + e.defaultDelim + tid
					if keyExists(txn, candKey) {
						addEdge(candKey, k, false)
					} else if keyExists(txn, tid) {
						addEdge(tid, k, false)
					}
				}
			}
		}
	}

	return edges
}

func (e *EdgeExtractor) resolveTargetKey(
	txn *badger.Txn,
	sp *schema.NamespaceSpec,
	scopeParts []string,
	rule schema.EdgeRule,
	targetID string,
) string {
	delim := e.defaultDelim
	if sp != nil && sp.Delimiter != "" {
		delim = sp.Delimiter
	}

	if strings.Contains(targetID, delim) && keyExists(txn, targetID) {
		return targetID
	}

	var scopePrefix string
	if rule.ScopeSegments > 0 && len(scopeParts) >= rule.ScopeSegments {
		scopePrefix = strings.Join(scopeParts[:rule.ScopeSegments], delim)
	}

	for _, targetNS := range rule.TargetPrefixes {
		var cand string
		if scopePrefix != "" {
			cand = targetNS + delim + scopePrefix + delim + targetID
		} else {
			cand = targetNS + delim + targetID
		}
		if keyExists(txn, cand) {
			return cand
		}
	}
	return ""
}

func keyExists(txn *badger.Txn, key string) bool {
	_, err := txn.Get([]byte(key))
	return err == nil
}

func makeEdgeRef(sourceKey, targetKey, label string, dashed bool) EdgeRef {
	if label == "" {
		label = "ref"
	}
	return EdgeRef{
		ID:        fmt.Sprintf("%s->%s#%s", sourceKey, targetKey, label),
		SourceKey: sourceKey,
		TargetKey: targetKey,
		Label:     label,
		Dashed:    dashed,
	}
}
