package engine

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/badgerview/pkg/schema"
)

type GraphNode struct {
	ID        string            `json:"id"`
	Key       string            `json:"key"`
	Namespace string            `json:"namespace,omitempty"`
	Kind      string            `json:"kind"`
	Title     string            `json:"title"`
	Subtitle  string            `json:"subtitle,omitempty"`
	Accent    string            `json:"accent,omitempty"`
	IsIndex   bool              `json:"isIndex,omitempty"`
	SizeBytes int               `json:"sizeBytes"`
	Tags      []string          `json:"tags,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
}

type GraphQuery struct {
	Prefix         string
	Filter         string
	SeedKey        string
	Hops           int
	Limit          int
	IncludeIndexes bool
}

type GraphSnapshot struct {
	Store     string      `json:"store"`
	Prefix    string      `json:"prefix,omitempty"`
	SeedKey   string      `json:"seedKey,omitempty"`
	Truncated bool        `json:"truncated,omitempty"`
	Nodes     []GraphNode `json:"nodes"`
	Edges     []EdgeRef   `json:"edges"`
}

type GraphBuilder struct {
	storeName    string
	db           *badger.DB
	delimiter    string
	specs        []schema.NamespaceSpec
	defaultLimit int
	decoder      *RecordDecoder
}

func NewGraphBuilder(
	storeName string,
	db *badger.DB,
	delimiter string,
	specs []schema.NamespaceSpec,
	defaultLimit int,
	decoder *RecordDecoder,
) *GraphBuilder {
	return &GraphBuilder{
		storeName:    storeName,
		db:           db,
		delimiter:    delimiter,
		specs:        specs,
		defaultLimit: defaultLimit,
		decoder:      decoder,
	}
}

func (g *GraphBuilder) Build(ctx context.Context, q GraphQuery) (GraphSnapshot, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = g.defaultLimit
	} else if limit > MaxGraphNodeLimit {
		limit = MaxGraphNodeLimit
	}
	hops := q.Hops
	if hops <= 0 {
		hops = 1
	} else if hops > 4 {
		hops = 4
	}

	snap := GraphSnapshot{
		Store:   g.storeName,
		Prefix:  q.Prefix,
		SeedKey: q.SeedKey,
		Nodes:   []GraphNode{},
		Edges:   []EdgeRef{},
	}

	lowerFilter := strings.ToLower(strings.TrimSpace(q.Filter))
	nodesByKey := make(map[string]GraphNode)
	var nodeOrder []string
	edgesByID := make(map[string]EdgeRef)
	var edgeOrder []string

	addEdge := func(e EdgeRef) {
		if e.SourceKey == "" || e.TargetKey == "" || e.SourceKey == e.TargetKey {
			return
		}
		if _, exists := edgesByID[e.ID]; !exists {
			edgesByID[e.ID] = e
			edgeOrder = append(edgeOrder, e.ID)
		}
	}

	err := g.db.View(func(txn *badger.Txn) error {
		queue := make([]string, 0, 64)
		depthByKey := make(map[string]int)

		enqueue := func(k string, depth int) {
			if k == "" {
				return
			}
			if _, seen := depthByKey[k]; seen {
				return
			}
			depthByKey[k] = depth
			queue = append(queue, k)
		}

		prefixSpec, prefixRem := matchNamespace(g.specs, strings.TrimSuffix(q.Prefix, g.delimiter))
		projectingSequenceIndexDirectly := q.SeedKey == "" &&
			prefixSpec != nil &&
			prefixSpec.SequenceEdge != nil &&
			!q.IncludeIndexes

		if strings.TrimSpace(q.SeedKey) != "" {
			enqueue(strings.TrimSpace(q.SeedKey), 0)
		} else if projectingSequenceIndexDirectly {
			targets, trunc, seqErr := g.collectSequenceIndexTargets(
				ctx, txn, prefixSpec, q.Prefix, "", lowerFilter, limit,
			)
			if seqErr != nil {
				return seqErr
			}
			if trunc {
				snap.Truncated = true
			}
			for _, tk := range targets {
				enqueue(tk, 0)
			}
		} else {
			for i := range g.specs {
				if len(queue) >= limit {
					break
				}
				seqSpec := &g.specs[i]
				if seqSpec.SequenceEdge == nil {
					continue
				}
				delim := seqSpec.Delimiter
				if delim == "" {
					delim = g.delimiter
				}

				var indexScanPrefix string
				var targetFilter string

				if q.Prefix == "" {
					indexScanPrefix = seqSpec.Prefix + delim
				} else if prefixSpec != nil && slices.Contains(seqSpec.SequenceEdge.TargetPrefixes, prefixSpec.Prefix) {
					indexScanPrefix = seqSpec.Prefix + delim
					if prefixRem != "" && seqSpec.SequenceEdge.ScopeSegments > 0 {
						remParts := strings.Split(strings.TrimSuffix(prefixRem, delim), delim)
						take := min(len(remParts), seqSpec.SequenceEdge.ScopeSegments)
						if take > 0 {
							indexScanPrefix += strings.Join(remParts[:take], delim) + delim
						}
					}
					targetFilter = q.Prefix
				} else {
					continue
				}

				remaining := limit - len(queue)
				targets, trunc, seqErr := g.collectSequenceIndexTargets(
					ctx, txn, seqSpec, indexScanPrefix, targetFilter, lowerFilter, remaining,
				)
				if seqErr != nil {
					return seqErr
				}
				if trunc {
					snap.Truncated = true
				}
				for _, tk := range targets {
					enqueue(tk, 0)
				}
			}

			if len(queue) < limit {
				type candidateKey struct {
					key      string
					priority int
					seq      int
				}
				var candidates []candidateKey
				const maxCandidateWindow = MaxGraphNodeLimit * 8

				prefixBytes := []byte(q.Prefix)
				itOpts := badger.DefaultIteratorOptions
				itOpts.PrefetchValues = false
				it := txn.NewIterator(itOpts)
				seq := 0
				for it.Seek(prefixBytes); it.ValidForPrefix(prefixBytes); it.Next() {
					if ctx != nil && ctx.Err() != nil {
						it.Close()
						return ctx.Err()
					}
					kStr := string(it.Item().Key())
					if _, alreadyQueued := depthByKey[kStr]; alreadyQueued {
						continue
					}
					if lowerFilter != "" && !strings.Contains(strings.ToLower(kStr), lowerFilter) {
						continue
					}
					sp, _ := matchNamespace(g.specs, kStr)
					if sp != nil {
						explicitBrowse := isExplicitNamespaceMatch(q.Prefix, sp, g.delimiter)
						if !sp.GraphEnabled() && !explicitBrowse {
							continue
						}
						if !q.IncludeIndexes && sp.IsIndex && !explicitBrowse {
							continue
						}
					}

					prio := 0
					if sp != nil {
						prio = sp.Priority
					}
					candidates = append(candidates, candidateKey{key: kStr, priority: prio, seq: seq})
					seq++
					if len(candidates) >= maxCandidateWindow {
						snap.Truncated = true
						break
					}
				}
				it.Close()

				sort.SliceStable(candidates, func(i, j int) bool {
					if candidates[i].priority != candidates[j].priority {
						return candidates[i].priority > candidates[j].priority
					}
					return candidates[i].seq < candidates[j].seq
				})

				remaining := limit - len(queue)
				if len(candidates) > remaining {
					snap.Truncated = true
					candidates = candidates[:remaining]
				}
				for _, c := range candidates {
					enqueue(c.key, 0)
				}
			}
		}

		for len(queue) > 0 {
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			currKey := queue[0]
			queue = queue[1:]
			currDepth := depthByKey[currKey]

			if _, alreadyBuilt := nodesByKey[currKey]; alreadyBuilt {
				continue
			}
			if len(nodesByKey) >= limit {
				snap.Truncated = true
				break
			}

			item, getErr := txn.Get([]byte(currKey))
			if errors.Is(getErr, badger.ErrKeyNotFound) {
				continue
			}
			if getErr != nil {
				return getErr
			}

			rec, decErr := g.decoder.Decode(txn, g.specs, item, true)
			if decErr != nil {
				return decErr
			}

			sp, _ := matchNamespace(g.specs, currKey)
			explicitBrowse := isExplicitNamespaceMatch(q.Prefix, sp, g.delimiter)
			if !q.IncludeIndexes && sp != nil && sp.IsIndex && currKey != q.SeedKey && !explicitBrowse {
				continue
			}

			gNode := g.decoder.ProjectGraphNode(rec, sp)
			nodesByKey[currKey] = gNode
			nodeOrder = append(nodeOrder, currKey)

			for _, edge := range rec.ExtractedEdges {
				if !q.IncludeIndexes {
					if targetSp, _ := matchNamespace(g.specs, edge.TargetKey); targetSp != nil && targetSp.IsIndex && !isExplicitNamespaceMatch(q.Prefix, targetSp, g.delimiter) {
						continue
					}
				}
				addEdge(edge)
				if currDepth < hops && len(nodesByKey)+len(queue) < limit*2 {
					enqueue(edge.TargetKey, currDepth+1)
				}
			}
		}

		g.projectSequenceIndexEdges(ctx, txn, nodesByKey, edgesByID, addEdge)
		return nil
	})
	if err != nil {
		return GraphSnapshot{}, err
	}

	for _, k := range nodeOrder {
		snap.Nodes = append(snap.Nodes, nodesByKey[k])
	}
	for _, eid := range edgeOrder {
		e := edgesByID[eid]
		if _, hasSrc := nodesByKey[e.SourceKey]; !hasSrc {
			continue
		}
		if _, hasDst := nodesByKey[e.TargetKey]; !hasDst {
			continue
		}
		snap.Edges = append(snap.Edges, e)
	}
	return snap, nil
}

func (g *GraphBuilder) collectSequenceIndexTargets(
	ctx context.Context,
	txn *badger.Txn,
	seqSpec *schema.NamespaceSpec,
	indexScanPrefix string,
	targetPrefixFilter string,
	lowerFilter string,
	limit int,
) ([]string, bool, error) {
	seqRule := seqSpec.SequenceEdge
	if seqRule == nil || len(seqRule.TargetPrefixes) == 0 || limit <= 0 {
		return nil, false, nil
	}

	delim := seqSpec.Delimiter
	if delim == "" {
		delim = g.delimiter
	}

	var targets []string
	seen := make(map[string]bool, min(limit, 64))
	truncated := false

	prefBytes := []byte(indexScanPrefix)
	itOpts := badger.DefaultIteratorOptions
	itOpts.PrefetchValues = false
	it := txn.NewIterator(itOpts)
	defer it.Close()

	for it.Seek(prefBytes); it.ValidForPrefix(prefBytes); it.Next() {
		if ctx != nil && ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		fullIdxKey := string(it.Item().Key())
		if lowerFilter != "" && !strings.Contains(strings.ToLower(fullIdxKey), lowerFilter) {
			continue
		}

		_, rem := matchNamespace([]schema.NamespaceSpec{*seqSpec}, fullIdxKey)
		if rem == "" {
			continue
		}
		parts := strings.Split(rem, delim)
		if seqRule.GroupSegments > 0 && len(parts) <= seqRule.GroupSegments {
			continue
		}

		targetIdx := len(parts) - 1
		if seqRule.TargetSegment > 0 && seqRule.TargetSegment-1 < len(parts) {
			targetIdx = seqRule.TargetSegment - 1
		}
		targetID := parts[targetIdx]

		var scopePrefix string
		if seqRule.ScopeSegments > 0 && len(parts) >= seqRule.ScopeSegments {
			scopePrefix = strings.Join(parts[:seqRule.ScopeSegments], delim)
		}

		resolved := ""
		for _, tp := range seqRule.TargetPrefixes {
			cand := tp + delim + targetID
			if scopePrefix != "" {
				cand = tp + delim + scopePrefix + delim + targetID
			}
			if targetPrefixFilter != "" && !strings.HasPrefix(cand, targetPrefixFilter) {
				continue
			}
			if lowerFilter != "" && !strings.Contains(strings.ToLower(cand), lowerFilter) {
				continue
			}
			if keyExists(txn, cand) {
				resolved = cand
				break
			}
		}
		if resolved == "" || seen[resolved] {
			continue
		}

		if len(targets) >= limit {
			truncated = true
			break
		}
		seen[resolved] = true
		targets = append(targets, resolved)
	}

	return targets, truncated, nil
}

func (g *GraphBuilder) projectSequenceIndexEdges(
	ctx context.Context,
	txn *badger.Txn,
	nodesByKey map[string]GraphNode,
	existingEdges map[string]EdgeRef,
	addEdge func(EdgeRef),
) {
	if len(nodesByKey) < 2 {
		return
	}

	hasOutboundParent := make(map[string]bool)
	linkedPair := make(map[string]bool)
	for _, e := range existingEdges {
		if _, hasSrc := nodesByKey[e.SourceKey]; !hasSrc {
			continue
		}
		if _, hasDst := nodesByKey[e.TargetKey]; !hasDst {
			continue
		}
		spSrc, _ := matchNamespace(g.specs, e.SourceKey)
		spDst, _ := matchNamespace(g.specs, e.TargetKey)
		if spSrc != nil && spDst != nil && spSrc.Prefix == spDst.Prefix {
			hasOutboundParent[e.SourceKey] = true
		}
		linkedPair[e.SourceKey+"->"+e.TargetKey] = true
		linkedPair[e.TargetKey+"->"+e.SourceKey] = true
	}

	for i := range g.specs {
		sp := &g.specs[i]
		seqRule := sp.SequenceEdge
		if seqRule == nil || len(seqRule.TargetPrefixes) == 0 {
			continue
		}

		delim := sp.Delimiter
		if delim == "" {
			delim = g.delimiter
		}

		targetSet := make(map[string]bool, len(seqRule.TargetPrefixes))
		for _, tp := range seqRule.TargetPrefixes {
			targetSet[tp] = true
		}

		scanPrefixes := make(map[string]bool)
		for nodeKey := range nodesByKey {
			nodeSp, rem := matchNamespace(g.specs, nodeKey)
			if nodeSp == nil || !targetSet[nodeSp.Prefix] {
				continue
			}
			if seqRule.ScopeSegments > 0 && rem != "" {
				parts := strings.Split(rem, delim)
				if len(parts) >= seqRule.ScopeSegments {
					scopeStr := strings.Join(parts[:seqRule.ScopeSegments], delim)
					scanPrefixes[sp.Prefix+delim+scopeStr+delim] = true
					continue
				}
			}
			scanPrefixes[sp.Prefix+delim] = true
		}

		if len(scanPrefixes) == 0 {
			continue
		}

		sortedScanPrefixes := make([]string, 0, len(scanPrefixes))
		for p := range scanPrefixes {
			sortedScanPrefixes = append(sortedScanPrefixes, p)
		}
		sort.Strings(sortedScanPrefixes)

		itOpts := badger.DefaultIteratorOptions
		itOpts.PrefetchValues = false
		it := txn.NewIterator(itOpts)

		for _, scanPref := range sortedScanPrefixes {
			prefBytes := []byte(scanPref)
			lastByGroup := make(map[string]string)

			for it.Seek(prefBytes); it.ValidForPrefix(prefBytes); it.Next() {
				if ctx != nil && ctx.Err() != nil {
					it.Close()
					return
				}
				fullIdxKey := string(it.Item().Key())
				_, rem := matchNamespace([]schema.NamespaceSpec{*sp}, fullIdxKey)
				if rem == "" {
					continue
				}
				parts := strings.Split(rem, delim)
				if seqRule.GroupSegments > 0 && len(parts) <= seqRule.GroupSegments {
					continue
				}

				groupKey := ""
				if seqRule.GroupSegments > 0 {
					groupKey = strings.Join(parts[:seqRule.GroupSegments], delim)
				}

				targetIdx := len(parts) - 1
				if seqRule.TargetSegment > 0 && seqRule.TargetSegment-1 < len(parts) {
					targetIdx = seqRule.TargetSegment - 1
				}
				targetID := parts[targetIdx]

				var scopePrefix string
				if seqRule.ScopeSegments > 0 && len(parts) >= seqRule.ScopeSegments {
					scopePrefix = strings.Join(parts[:seqRule.ScopeSegments], delim)
				}

				resolvedTarget := ""
				for _, tp := range seqRule.TargetPrefixes {
					cand := tp + delim + targetID
					if scopePrefix != "" {
						cand = tp + delim + scopePrefix + delim + targetID
					}
					if _, loaded := nodesByKey[cand]; loaded {
						resolvedTarget = cand
						break
					}
				}
				if resolvedTarget == "" {
					continue
				}

				prevTarget := lastByGroup[groupKey]
				lastByGroup[groupKey] = resolvedTarget

				if prevTarget == "" || prevTarget == resolvedTarget {
					continue
				}
				if linkedPair[resolvedTarget+"->"+prevTarget] {
					continue
				}
				if seqRule.OnlyIfUnlinked && hasOutboundParent[resolvedTarget] {
					continue
				}

				addEdge(makeEdgeRef(resolvedTarget, prevTarget, seqRule.Label, seqRule.Dashed))
				linkedPair[resolvedTarget+"->"+prevTarget] = true
				hasOutboundParent[resolvedTarget] = true
			}
		}
		it.Close()
	}
}
