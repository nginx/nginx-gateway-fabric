package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"

	pb "github.com/nginx/agent/v3/api/grpc/mpi/v1"
	"google.golang.org/grpc/codes"
	grpcStatus "google.golang.org/grpc/status"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc/messenger"
)

// ackResult carries the outcome of a single NGINX Plus API action as routed by responseRouter.
// At most one field is non-nil: applyErr when the agent rejected the action but the stream is
// healthy (retryable), connErr when the stream itself is broken (fatal).
type ackResult struct {
	applyErr error
	connErr  error
}

// responseRouter demultiplexes DataPlaneResponse messages from a single gRPC stream to the
// individual goroutines that sent each request. It is safe for concurrent use.
type responseRouter struct {
	closeErr error
	pending  map[string]chan ackResult
	cancelFn func()
	mu       sync.Mutex
	closed   bool
}

func newResponseRouter(cancelFn func()) *responseRouter {
	return &responseRouter{
		pending:  make(map[string]chan ackResult),
		cancelFn: cancelFn,
	}
}

// register allocates a 1-buffered reply channel for corrID and returns it.
// If the router is already closed (stream broken), the channel is pre-loaded
// with the fatal error so the caller never blocks.
func (r *responseRouter) register(corrID string) <-chan ackResult {
	ch := make(chan ackResult, 1)

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		ch <- ackResult{connErr: r.closeErr}
		return ch
	}

	r.pending[corrID] = ch
	return ch
}

// streamErr returns the fatal error if the router has been closed by cancelAll,
// or nil if it is still open. Workers use this to surface the specific stream
// error when their Send fails due to a context cancellation.
func (r *responseRouter) streamErr() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.closeErr
}

// unregister removes corrID from the map without delivering a result.
// Used when a send fails before the ack can arrive so deliver does not
// write to an abandoned channel.
func (r *responseRouter) unregister(corrID string) {
	r.mu.Lock()
	delete(r.pending, corrID)
	r.mu.Unlock()
}

// deliver routes result to the goroutine waiting on corrID and reports whether a
// matching registration was found. Unknown corrIDs return false (stale ack from
// a previous retry attempt).
func (r *responseRouter) deliver(corrID string, result ackResult) bool {
	r.mu.Lock()
	ch, ok := r.pending[corrID]
	if ok {
		delete(r.pending, corrID)
	}
	r.mu.Unlock()

	if ok {
		ch <- result // never blocks: channel is buffered with capacity 1
	}
	return ok
}

// cancelAll marks the router closed, cancels the pool context, and delivers
// connErr to every goroutine still waiting for an ack. Any register call
// after cancelAll returns a pre-loaded channel so callers never block.
func (r *responseRouter) cancelAll(connErr error) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	r.closeErr = connErr

	pending := r.pending
	r.pending = make(map[string]chan ackResult)
	r.mu.Unlock()

	// Write to channels before canceling the context so workers always
	// see the specific stream error rather than a generic "context canceled".
	for _, ch := range pending {
		ch <- ackResult{connErr: connErr}
	}

	r.cancelFn()
}

// runDemux is the sole reader of msgr.Messages() and msgr.Errors() during the
// parallel upstream-action phase. It routes each ack to the correct worker via
// router and propagates stream errors to all waiting workers.
func runDemux(ctx context.Context, msgr messenger.Messenger, router *responseRouter) {
	for {
		select {
		case <-ctx.Done():
			return
		case err, ok := <-msgr.Errors():
			if !ok {
				err = io.EOF
			}
			var connErr error
			if errors.Is(err, io.EOF) {
				connErr = grpcStatus.Error(codes.Aborted, err.Error())
			} else {
				connErr = grpcStatus.Error(codes.Internal, err.Error())
			}
			router.cancelAll(connErr)
			return
		case msg, ok := <-msgr.Messages():
			if !ok {
				router.cancelAll(grpcStatus.Error(codes.Internal, "stream closed"))
				return
			}
			corrID := msg.GetMessageMeta().GetCorrelationId()
			res := msg.GetCommandResponse()
			result := ackResult{}
			if res.GetStatus() != pb.CommandResponse_COMMAND_STATUS_OK {
				result.applyErr = fmt.Errorf("msg: %s; error: %s", res.GetMessage(), res.GetError())
			}
			if !router.deliver(corrID, result) {
				slog.DebugContext(ctx, "Dropped response with unregistered correlation ID",
					"correlationId", corrID)
			}
		}
	}
}
