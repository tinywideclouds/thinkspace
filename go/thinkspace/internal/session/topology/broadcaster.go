package topology

import (
	"context"
	"log/slog"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

// GraphStreamer is the minimal non-blocking sink capability needed to push graph node updates.
type GraphStreamer = signals.GraphStreamer

// Broadcaster coordinates dual-write graph persistence (FileLedger + BadgerGraph)
// with immediate outbound streaming to a GraphStreamer.
type Broadcaster struct {
	logger     *slog.Logger
	dispatcher *thinkgraph.Dispatcher
	graph      thinkgraph.GraphRepository
}

func NewBroadcaster(
	logger *slog.Logger,
	dispatcher *thinkgraph.Dispatcher,
	graph thinkgraph.GraphRepository,
) *Broadcaster {
	return &Broadcaster{
		logger:     logger,
		dispatcher: dispatcher,
		graph:      graph,
	}
}

func NewBroadcasterFromService(logger *slog.Logger, svc *thinkspace.Service) *Broadcaster {
	if svc == nil {
		return &Broadcaster{logger: logger}
	}
	return &Broadcaster{
		logger:     logger,
		dispatcher: svc.Dispatcher(),
		graph:      svc.Graph(),
	}
}

func (b *Broadcaster) Graph() thinkgraph.GraphRepository {
	if b == nil {
		return nil
	}
	return b.graph
}

// AppendAndStream persists an event via the dispatcher and immediately streams the resulting node.
func (b *Broadcaster) AppendAndStream(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	ev thinkgraph.Event,
	streamer GraphStreamer,
) error {
	return b.AppendWithStateAndStream(ctx, address, ev, nil, streamer)
}

// AppendWithStateAndStream persists an event, applies any initial MaterializedState mutation
// to the read graph and ledger, and streams the hydrated node.
func (b *Broadcaster) AppendWithStateAndStream(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	ev thinkgraph.Event,
	stateBytes []byte,
	streamer GraphStreamer,
) error {
	if ev.GraphID.IsZero() && address != nil && !address.GraphID.IsZero() {
		ev.GraphID = address.GraphID
	}

	if b != nil && b.dispatcher != nil {
		if err := b.dispatcher.AppendEvent(ctx, address, ev); err != nil {
			return err
		}
		if len(stateBytes) > 0 {
			stateMut := thinkgraph.StateMutation{
				BaseMutation: thinkgraph.BaseMutation{
					TargetID:  ev.ID,
					Type:      thinkgraph.MutationState,
					Timestamp: time.Now().UTC(),
				},
				State: stateBytes,
			}
			if err := b.dispatcher.SaveMutation(ctx, address, stateMut); err != nil {
				return err
			}
		}
	}

	if streamer != nil {
		streamer.StreamGraphEvent(address, thinkgraph.Node{
			Event:             ev,
			MaterializedState: stateBytes,
		})
	}
	return nil
}

// MutateAndStream applies a graph mutation, re-fetches the materialized node, and streams it.
func (b *Broadcaster) MutateAndStream(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	mut thinkgraph.Mutator,
	targetID uuid.UUID,
	streamer GraphStreamer,
) error {
	if b != nil && b.dispatcher != nil {
		if err := b.dispatcher.SaveMutation(ctx, address, mut); err != nil {
			if b.logger != nil {
				b.logger.ErrorContext(ctx, "failed to save graph mutation", "error", err, "target_id", targetID)
			}
			return err
		}
	}

	b.StreamNode(ctx, address, targetID, streamer)
	return nil
}

// StreamNode fetches the current materialized node from the read graph and forwards it.
func (b *Broadcaster) StreamNode(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	nodeID uuid.UUID,
	streamer GraphStreamer,
) {
	if b == nil || streamer == nil || b.graph == nil || nodeID == uuid.Nil() {
		return
	}

	nodes, err := b.graph.GetNodes(ctx, address, []string{nodeID.String()})
	if err != nil {
		if b.logger != nil {
			b.logger.WarnContext(ctx, "failed to fetch node for UI streaming", "node_id", nodeID, "error", err)
		}
		return
	}
	if len(nodes) > 0 {
		streamer.StreamGraphEvent(address, nodes[0])
	}
}
