package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/go-logr/logr"
	pb "github.com/nginx/agent/v3/api/grpc/mpi/v1"
	"google.golang.org/grpc/codes"
	grpcStatus "google.golang.org/grpc/status"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc/messenger"
)

// responseRouter demultiplexes DataPlaneResponse messages from a single gRPC stream to the
// individual goroutines that sent each request. It is safe for concurrent use.
type responseRouter struct {
	closeErr error
	pending  map[string]chan error
	cancelFn func()
	mu       sync.Mutex
	closed   bool
}

func newResponseRouter(cancelFn func()) *responseRouter {
	return &responseRouter{
		pending:  make(map[string]chan error),
		cancelFn: cancelFn,
	}
}

// register allocates a 1-buffered reply channel for corrID and returns it.
// If the router is already closed (stream broken), the channel is returned
// without being added to the pending map; the caller will see ctx.Done()
// and check streamErr().
func (r *responseRouter) register(corrID string) <-chan error {
	ch := make(chan error, 1)

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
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

// deliver routes err to the goroutine waiting on corrID and reports whether a
// matching registration was found. Unknown corrIDs return false (stale ack from
// a previous retry attempt).
func (r *responseRouter) deliver(corrID string, err error) bool {
	r.mu.Lock()
	ch, ok := r.pending[corrID]
	if ok {
		delete(r.pending, corrID)
	}
	r.mu.Unlock()

	if ok {
		ch <- err // never blocks: channel is buffered with capacity 1
	}
	return ok
}

// cancelAll marks the router closed, records the stream error, clears the
// pending map, and cancels the pool context. Workers will see ctx.Done()
// and check streamErr().
func (r *responseRouter) cancelAll(connErr error) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	r.closeErr = connErr
	r.pending = make(map[string]chan error)
	r.mu.Unlock()

	r.cancelFn()
}

// streamErrToStatus converts a stream error to a gRPC status error.
// EOF is mapped to Aborted; everything else to Internal.
func streamErrToStatus(err error) error {
	if errors.Is(err, io.EOF) {
		return grpcStatus.Error(codes.Aborted, err.Error())
	}
	return grpcStatus.Error(codes.Internal, err.Error())
}

// ackError extracts an error from a CommandResponse that does not have OK status.
// Returns nil if the response status is OK.
func ackError(res *pb.CommandResponse) error {
	if res.GetStatus() == pb.CommandResponse_COMMAND_STATUS_OK {
		return nil
	}
	return fmt.Errorf("msg: %s; error: %s", res.GetMessage(), res.GetError())
}

// runDemux is the sole reader of msgr.Messages() and msgr.Errors() during the
// parallel upstream-action phase. It routes each ack to the correct worker via
// router and propagates stream errors to all waiting workers.
func runDemux(ctx context.Context, msgr messenger.Messenger, router *responseRouter, logger logr.Logger) {
	for {
		select {
		case <-ctx.Done():
			return
		case err := <-msgr.Errors():
			router.cancelAll(streamErrToStatus(err))
			return
		case msg, ok := <-msgr.Messages():
			if !ok {
				router.cancelAll(grpcStatus.Error(codes.Internal, "stream closed"))
				return
			}
			corrID := msg.GetMessageMeta().GetCorrelationId()
			res := msg.GetCommandResponse()
			if !router.deliver(corrID, ackError(res)) {
				logger.V(1).Info("Dropped response with unregistered correlation ID",
					"correlationId", corrID)
			}
		}
	}
}
