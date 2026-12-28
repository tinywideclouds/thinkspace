package rpc

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

const MaxPluginGRPCMessageBytes = 64 * 1024 * 1024

func DefaultServerOptions() []grpc.ServerOption {
	return []grpc.ServerOption{
		grpc.MaxRecvMsgSize(MaxPluginGRPCMessageBytes),
		grpc.MaxSendMsgSize(MaxPluginGRPCMessageBytes),
	}
}

func DefaultDialCallOptions() grpc.DialOption {
	return grpc.WithDefaultCallOptions(
		grpc.MaxCallRecvMsgSize(MaxPluginGRPCMessageBytes),
		grpc.MaxCallSendMsgSize(MaxPluginGRPCMessageBytes),
	)
}

type Dialer func(endpoint string) (grpc.ClientConnInterface, error)

type ConnectionPool struct {
	mu    sync.Mutex
	conns map[string]*grpc.ClientConn
}

func NewConnectionPool() *ConnectionPool {
	return &ConnectionPool{
		conns: make(map[string]*grpc.ClientConn),
	}
}

func (p *ConnectionPool) Dial(endpoint string) (grpc.ClientConnInterface, error) {
	target := strings.TrimSpace(endpoint)
	if target == "" {
		return nil, fmt.Errorf("plugin gRPC endpoint is empty")
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if cc, exists := p.conns[target]; exists {
		return cc, nil
	}

	cc, err := grpc.NewClient(
		target,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		DefaultDialCallOptions(),
	)
	if err != nil {
		return nil, fmt.Errorf("creating gRPC client for %s: %w", target, err)
	}
	p.conns[target] = cc
	return cc, nil
}

func (p *ConnectionPool) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	var firstErr error
	for addr, cc := range p.conns {
		if err := cc.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		delete(p.conns, addr)
	}
	return firstErr
}

// UnwrapRPCError converts gRPC status errors into standard Go errors (os.ErrNotExist, context.Canceled, etc.).
func UnwrapRPCError(err error) error {
	if err == nil {
		return nil
	}
	st, ok := status.FromError(err)
	if !ok {
		return err
	}
	switch st.Code() {
	case codes.NotFound:
		return fmt.Errorf("%w: %s", os.ErrNotExist, st.Message())
	case codes.Canceled:
		return context.Canceled
	case codes.DeadlineExceeded:
		return context.DeadlineExceeded
	default:
		return fmt.Errorf("%s", st.Message())
	}
}