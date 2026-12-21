package thinkgraph

import (
	"context"
	"encoding/json"
	"fmt"

	"uuid"
)

// TraversalEngine safely stitches timelines across branches by tracing graph-native
// EventBranchAnchor (fork) and EventBranchJoin (rejoin) topology nodes.
type TraversalEngine struct {
	graph GraphRepository
}

func NewTraversalEngine(graph GraphRepository) *TraversalEngine {
	return &TraversalEngine{graph: graph}
}

// ResolveSubGraphID dynamically resolves a short flow or epic alias (e.g. "flow-1234", "epic-1234")
// into its strictly mathematically indexed UUID location on the graph.
func (t *TraversalEngine) ResolveSubGraphID(ctx context.Context, c *ChatAddress, alias string) (GraphID, error) {
	if c == nil {
		return GraphID{}, fmt.Errorf("chat address is nil")
	}
	if t == nil || t.graph == nil {
		return GraphID{}, fmt.Errorf("graph repository is nil")
	}

	var targetGraphID GraphID

	err := t.WalkTimelineReverse(ctx, c, func(n Node) bool {
		if n.Type == EventFlowLifecycle {
			var config struct {
				FlowID string `json:"flow_id"`
			}
			if json.Unmarshal(n.Data, &config) == nil && config.FlowID == alias {
				prefix := PrefixFlow
				if IsEpicSubGraph(alias) {
					prefix = PrefixEpic
				}
				targetGraphID = GraphID{Prefix: prefix, UUID: n.ID}
				return false
			}
		}
		return true
	})

	if err != nil {
		return GraphID{}, err
	}

	if targetGraphID.IsZero() {
		return GraphID{}, fmt.Errorf("subgraph alias %q not found on timeline", alias)
	}

	return targetGraphID, nil
}

func (t *TraversalEngine) resolveNodeGraphID(ctx context.Context, c *ChatAddress, nodeID uuid.UUID) (GraphID, error) {
	if nodeID == uuid.Nil() {
		return GraphID{}, nil
	}
	nodes, err := t.graph.GetNodes(ctx, c, []string{nodeID.String()})
	if err != nil {
		return GraphID{}, fmt.Errorf("resolving graph ID for node %s: %w", nodeID, err)
	}
	if len(nodes) > 0 {
		return nodes[0].GraphID, nil
	}
	return GraphID{}, nil
}

// walkJoinedSegmentReverse walks strictly the local events of a joined branch (e.g. aside-<uuid>)
// from join.TipNodeID backward down to its EventBranchAnchor / join.ForkPoint, without re-walking
// the shared parent branch history before ForkPoint.
func (t *TraversalEngine) walkJoinedSegmentReverse(
	ctx context.Context,
	c *ChatAddress,
	join BranchJoin,
	visitedBranches map[string]bool,
	fn func(Node) bool,
) (bool, error) {
	if !join.Mode.SplicesJoinedBranch() || join.JoinedBranch == "" || visitedBranches[join.JoinedBranch] {
		return true, nil
	}
	visitedBranches[join.JoinedBranch] = true
	defer delete(visitedBranches, join.JoinedBranch)

	joinedGraphID := join.JoinedGraphID
	if joinedGraphID.IsZero() && join.TipNodeID != uuid.Nil() {
		resolvedGID, err := t.resolveNodeGraphID(ctx, c, join.TipNodeID)
		if err != nil {
			return false, err
		}
		joinedGraphID = resolvedGID
	}

	startCursor := ""
	if join.TipNodeID != uuid.Nil() {
		startCursor = join.TipNodeID.String()
	}

	joinedAddr := &ChatAddress{
		ChatID:    c.ChatID,
		ProjectID: c.ProjectID,
		SubGraph: SubGraph{
			Name:    join.JoinedBranch,
			GraphID: joinedGraphID,
		},
	}

	keepGoing := true
	var innerErr error

	err := t.graph.WalkSubGraphReverse(ctx, joinedAddr, joinedGraphID, startCursor, func(joinedNode Node) bool {
		if join.ForkPoint != uuid.Nil() && joinedNode.ID == join.ForkPoint {
			return false
		}
		if joinedNode.Type == EventBranchAnchor {
			return false
		}
		if joinedNode.Type == EventBranchJoin {
			var nestedJoin BranchJoin
			if unmarshalErr := json.Unmarshal(joinedNode.Data, &nestedJoin); unmarshalErr != nil {
				innerErr = fmt.Errorf("unmarshaling nested branch join on node %s: %w", joinedNode.ID, unmarshalErr)
				return false
			}
			if !fn(joinedNode) {
				keepGoing = false
				return false
			}
			cont, nestedErr := t.walkJoinedSegmentReverse(ctx, c, nestedJoin, visitedBranches, fn)
			if nestedErr != nil {
				innerErr = nestedErr
				return false
			}
			if !cont {
				keepGoing = false
				return false
			}
			return true
		}

		if !fn(joinedNode) {
			keepGoing = false
			return false
		}
		return true
	})
	if err != nil {
		return false, err
	}
	if innerErr != nil {
		return false, innerErr
	}
	return keepGoing, nil
}

// GetTimelinePage returns up to limit chronological nodes ending at cursor (inclusive when non-empty,
// or from the latest branch tail when cursor is empty), seamlessly traversing both EventBranchJoin
// splices and EventBranchAnchor forks.
func (t *TraversalEngine) GetTimelinePage(
	ctx context.Context,
	c *ChatAddress,
	cursor string,
	limit int,
) ([]Node, string, bool, error) {
	if c == nil {
		return nil, "", false, fmt.Errorf("chat address is nil")
	}
	if t == nil || t.graph == nil {
		return nil, "", false, fmt.Errorf("graph repository is nil")
	}
	if limit <= 0 {
		return nil, "", false, nil
	}

	var reversed []Node
	var nextCursor string
	hasMore := false

	err := t.WalkTimelineReverseFrom(ctx, c, cursor, func(node Node) bool {
		if len(reversed) >= limit {
			hasMore = true
			nextCursor = node.ID.String()
			return false
		}
		reversed = append(reversed, node)
		return true
	})
	if err != nil {
		return nil, "", false, err
	}

	for i, j := 0, len(reversed)-1; i < j; i, j = i+1, j-1 {
		reversed[i], reversed[j] = reversed[j], reversed[i]
	}
	return reversed, nextCursor, hasMore, nil
}

func (t *TraversalEngine) WalkTimelineReverse(
	ctx context.Context,
	c *ChatAddress,
	fn func(Node) bool,
) error {
	return t.WalkTimelineReverseFrom(ctx, c, "", fn)
}

func belongsToDifferentSubGraph(currentName string, currentGraphID GraphID, cursorGraphID GraphID) bool {
	if cursorGraphID.IsZero() {
		return false
	}
	if !currentGraphID.IsZero() {
		return cursorGraphID != currentGraphID
	}
	// Even when caller omitted currentGraphID (Zero), an aside/flow/epic GraphID prefix cannot live on "main".
	if !IsAsideSubGraph(currentName) && cursorGraphID.Prefix == PrefixAside {
		return true
	}
	if !IsFlowSubGraph(currentName) && cursorGraphID.Prefix == PrefixFlow {
		return true
	}
	if !IsEpicSubGraph(currentName) && cursorGraphID.Prefix == PrefixEpic {
		return true
	}
	return false
}

// WalkTimelineReverseFrom walks the stitched branch timeline backward starting inclusively
// at startCursor (or from the latest tail when startCursor is empty).
func (t *TraversalEngine) WalkTimelineReverseFrom(
	ctx context.Context,
	c *ChatAddress,
	startCursor string,
	fn func(Node) bool,
) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}
	if t == nil || t.graph == nil {
		return fmt.Errorf("graph repository is nil")
	}

	currentName := c.Name
	if currentName == "" {
		currentName = MainSubGraphName
	}
	currentGraphID := c.GraphID
	currentCursor := startCursor
	emitGate := fn

	if startCursor != "" {
		cursorUUID, parseErr := uuid.Parse(startCursor)
		if parseErr == nil {
			cursorNodes, getErr := t.graph.GetNodes(ctx, c, []string{cursorUUID.String()})
			if getErr != nil {
				return fmt.Errorf("resolving start cursor %s: %w", startCursor, getErr)
			}
			if len(cursorNodes) > 0 && belongsToDifferentSubGraph(currentName, currentGraphID, cursorNodes[0].GraphID) {
				currentCursor = ""
				reachedCursor := false
				emitGate = func(n Node) bool {
					if !reachedCursor {
						if n.ID == cursorUUID {
							reachedCursor = true
						} else {
							return true
						}
					}
					return fn(n)
				}
			}
		}
	}

	visitedJoins := make(map[string]bool)

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		continueWalk := true
		var parentBranch string
		var forkPoint uuid.UUID
		var walkErr error

		branchAddr := &ChatAddress{
			ChatID:    c.ChatID,
			ProjectID: c.ProjectID,
			SubGraph:  SubGraph{Name: currentName, GraphID: currentGraphID},
		}

		err := t.graph.WalkSubGraphReverse(ctx, branchAddr, currentGraphID, currentCursor, func(node Node) bool {
			if node.Type == EventBranchAnchor {
				var anchor BranchAnchor
				if unmarshalErr := json.Unmarshal(node.Data, &anchor); unmarshalErr != nil {
					walkErr = fmt.Errorf("unmarshaling branch anchor on node %s: %w", node.ID, unmarshalErr)
					return false
				}
				parentBranch = anchor.ParentBranch
				forkPoint = anchor.ForkPoint
			}

			if node.Type == EventBranchJoin {
				var join BranchJoin
				if unmarshalErr := json.Unmarshal(node.Data, &join); unmarshalErr != nil {
					walkErr = fmt.Errorf("unmarshaling branch join on node %s: %w", node.ID, unmarshalErr)
					return false
				}
				if !emitGate(node) {
					continueWalk = false
					return false
				}
				cont, spliceErr := t.walkJoinedSegmentReverse(ctx, c, join, visitedJoins, emitGate)
				if spliceErr != nil {
					walkErr = spliceErr
					return false
				}
				if !cont {
					continueWalk = false
					return false
				}
				return true
			}

			if !emitGate(node) {
				continueWalk = false
				return false
			}
			return true
		})
		if err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}

		// When forkPoint is uuid.Nil() (e.g. an Aside branched at root before any completed parent turn),
		// do NOT hop onto parentBranch with an empty cursor (which would erroneously pull parentBranch's latest tail!).
		if !continueWalk || parentBranch == "" || forkPoint == uuid.Nil() {
			break
		}

		parentGraphID, err := t.resolveNodeGraphID(ctx, c, forkPoint)
		if err != nil {
			return err
		}

		currentName = parentBranch
		currentGraphID = parentGraphID
		currentCursor = forkPoint.String()
	}

	return nil
}

func (t *TraversalEngine) GetFullTimeline(ctx context.Context, c *ChatAddress) ([]Node, error) {
	if c == nil {
		return nil, fmt.Errorf("chat address is nil")
	}
	if t == nil || t.graph == nil {
		return nil, fmt.Errorf("graph repository is nil")
	}

	var allNodes []Node
	err := t.WalkTimelineReverse(ctx, c, func(node Node) bool {
		allNodes = append(allNodes, node)
		return true
	})
	if err != nil {
		return nil, err
	}

	for i, j := 0, len(allNodes)-1; i < j; i, j = i+1, j-1 {
		allNodes[i], allNodes[j] = allNodes[j], allNodes[i]
	}
	return allNodes, nil
}
