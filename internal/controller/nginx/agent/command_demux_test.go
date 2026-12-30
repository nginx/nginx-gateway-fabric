package agent

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-logr/logr"
	pb "github.com/nginx/agent/v3/api/grpc/mpi/v1"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/types"

	agentgrpc "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc"
	agentgrpcfakes "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc/grpcfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc/messenger/messengerfakes"
	nginxTypes "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/types"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/status"
)

func makeHTTPUpstreamActions(n int) []*pb.NGINXPlusAction {
	actions := make([]*pb.NGINXPlusAction, n)
	for i := range n {
		actions[i] = &pb.NGINXPlusAction{
			Action: &pb.NGINXPlusAction_UpdateHttpUpstreamServers{
				UpdateHttpUpstreamServers: &pb.UpdateHTTPUpstreamServers{
					HttpUpstreamName: fmt.Sprintf("upstream-%d", i),
				},
			},
		}
	}
	return actions
}

func makeOKAck(corrID string) *pb.DataPlaneResponse {
	return &pb.DataPlaneResponse{
		MessageMeta: &pb.MessageMeta{CorrelationId: corrID},
		CommandResponse: &pb.CommandResponse{
			Status: pb.CommandResponse_COMMAND_STATUS_OK,
		},
	}
}

func makeErrAck(corrID, msg string) *pb.DataPlaneResponse {
	return &pb.DataPlaneResponse{
		MessageMeta: &pb.MessageMeta{CorrelationId: corrID},
		CommandResponse: &pb.CommandResponse{
			Status:  pb.CommandResponse_COMMAND_STATUS_FAILURE,
			Message: msg,
			Error:   msg,
		},
	}
}

func newTestCS(t *testing.T) *commandService {
	t.Helper()
	connTracker := &agentgrpcfakes.ConnectionsTrackerMock{}
	fakeClient, err := createFakeK8sClient(getDefaultResources()...)
	if err != nil {
		t.Fatalf("failed to create fake client: %v", err)
	}
	cs := newCommandService(
		logr.Discard(),
		fakeClient,
		NewDeploymentStore(connTracker),
		connTracker,
		status.NewQueue(),
		nil,
		nil,
	)
	cs.upstreamRetryInterval = 0
	cs.upstreamRetryTimeout = 5 * time.Second
	return cs
}

func newTestConn() *agentgrpc.Connection {
	return &agentgrpc.Connection{
		ParentName: types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
		InstanceID: "nginx-id",
		ParentType: nginxTypes.DeploymentType,
		PodName:    "nginx-pod",
	}
}

// newEchoMessenger returns a messenger mock whose SendFunc captures each request
// into sentReqs and whose MessagesFunc returns msgCh. The caller is responsible
// for driving msgCh with appropriate acks.
func newEchoMessenger(
	sentReqs chan<- *pb.ManagementPlaneRequest,
	msgCh <-chan *pb.DataPlaneResponse,
	errCh <-chan error,
) *messengerfakes.MessengerMock {
	return &messengerfakes.MessengerMock{
		SendFunc: func(_ context.Context, req *pb.ManagementPlaneRequest) error {
			sentReqs <- req
			return nil
		},
		MessagesFunc: func() <-chan *pb.DataPlaneResponse { return msgCh },
		ErrorsFunc:   func() <-chan error { return errCh },
	}
}

// runParallel is a test helper that runs applyUpstreamActionsParallel with the
// given actions and a respond function that maps each request to an ack.
func runParallel(
	t *testing.T,
	actions []*pb.NGINXPlusAction,
	respond func(req *pb.ManagementPlaneRequest) *pb.DataPlaneResponse,
) (applyErrs []error, sendCount int, connErr error) {
	t.Helper()

	n := len(actions)
	sentReqs := make(chan *pb.ManagementPlaneRequest, n*2)
	msgCh := make(chan *pb.DataPlaneResponse, n*2)
	errCh := make(chan error)

	msgr := newEchoMessenger(sentReqs, msgCh, errCh)

	go func() {
		for req := range sentReqs {
			msgCh <- respond(req)
		}
	}()

	cs := newTestCS(t)
	applyErrs, connErr = cs.applyUpstreamActionsParallel(t.Context(), newTestConn(), msgr, actions)
	close(sentReqs)

	return applyErrs, len(msgr.SendCalls()), connErr
}

func TestResponseRouter(t *testing.T) {
	t.Parallel()

	t.Run("delivers result to the registered channel", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		router := newResponseRouter(func() {})
		ch := router.register("corr-1")
		router.deliver("corr-1", errors.New("nginx rejected"))

		err := <-ch
		g.Expect(err).To(MatchError("nginx rejected"))
	})

	t.Run("cancelAll calls cancelFn once and records the error", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		calls := 0
		router := newResponseRouter(func() { calls++ })

		router.register("corr-1")
		router.register("corr-2")
		router.cancelAll(errors.New("stream broken"))

		g.Expect(router.streamErr()).To(MatchError("stream broken"))
		g.Expect(calls).To(Equal(1))
	})

	t.Run("cancelAll is idempotent", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		calls := 0
		router := newResponseRouter(func() { calls++ })

		router.register("corr-1")
		router.cancelAll(errors.New("first"))
		router.cancelAll(errors.New("second"))

		g.Expect(router.streamErr()).To(MatchError("first"))
		g.Expect(calls).To(Equal(1))
	})

	t.Run("unregister before deliver returns false", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		router := newResponseRouter(func() {})
		router.register("corr-x")
		router.unregister("corr-x")
		g.Expect(router.deliver("corr-x", errors.New("should not arrive"))).To(BeFalse())
	})

	t.Run("deliver with an unknown corrID returns false", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		router := newResponseRouter(func() {})
		g.Expect(router.deliver("unknown", errors.New("dropped"))).To(BeFalse())
	})
}

func TestApplyUpstreamActionsParallel_AllSucceedAndWorkerCap(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	// Use more actions than upstreamWorkerCount to verify the cap.
	const n = upstreamWorkerCount + 5
	actions := makeHTTPUpstreamActions(n)

	sentReqs := make(chan *pb.ManagementPlaneRequest, n)
	msgCh := make(chan *pb.DataPlaneResponse, n)
	errCh := make(chan error)

	var inFlight atomic.Int32
	var maxInFlight atomic.Int32

	// Track in-flight in SendFunc (called from worker goroutines concurrently).
	msgr := &messengerfakes.MessengerMock{
		SendFunc: func(_ context.Context, req *pb.ManagementPlaneRequest) error {
			cur := inFlight.Add(1)
			for {
				old := maxInFlight.Load()
				if cur <= old || maxInFlight.CompareAndSwap(old, cur) {
					break
				}
			}
			sentReqs <- req
			return nil
		},
		MessagesFunc: func() <-chan *pb.DataPlaneResponse { return msgCh },
		ErrorsFunc:   func() <-chan error { return errCh },
	}

	// Hold acks until upstreamWorkerCount sends have arrived to prove
	// the pool reaches the cap.
	go func() {
		batch := make([]*pb.ManagementPlaneRequest, 0, upstreamWorkerCount)
		for range n {
			req := <-sentReqs
			batch = append(batch, req)
			if len(batch) == upstreamWorkerCount {
				for _, r := range batch {
					inFlight.Add(-1)
					msgCh <- makeOKAck(r.GetMessageMeta().GetCorrelationId())
				}
				batch = batch[:0]
			}
		}
		for _, r := range batch {
			inFlight.Add(-1)
			msgCh <- makeOKAck(r.GetMessageMeta().GetCorrelationId())
		}
	}()

	cs := newTestCS(t)
	applyErrs, connErr := cs.applyUpstreamActionsParallel(t.Context(), newTestConn(), msgr, actions)
	close(sentReqs)

	g.Expect(connErr).ToNot(HaveOccurred())
	g.Expect(applyErrs).To(BeEmpty())
	g.Expect(msgr.SendCalls()).To(HaveLen(n))
	g.Expect(int(maxInFlight.Load())).To(BeNumerically("<=", upstreamWorkerCount))
	g.Expect(int(maxInFlight.Load())).To(BeNumerically(">=", upstreamWorkerCount),
		"pool should reach the worker count cap")
}

func TestApplyUpstreamActionsParallel_EmptyActionsAndSomeRetry(t *testing.T) {
	t.Parallel()

	t.Run("empty actions is noop", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		msgr := &messengerfakes.MessengerMock{}
		cs := newTestCS(t)

		applyErrs, connErr := cs.applyUpstreamActionsParallel(t.Context(), newTestConn(), msgr, nil)
		g.Expect(connErr).ToNot(HaveOccurred())
		g.Expect(applyErrs).To(BeEmpty())
		g.Expect(msgr.SendCalls()).To(BeEmpty())
	})

	t.Run("retries succeed after transient errors", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		const n = 5
		const failFirst = 2

		var acked atomic.Int32
		applyErrs, sendCount, connErr := runParallel(t, makeHTTPUpstreamActions(n),
			func(req *pb.ManagementPlaneRequest) *pb.DataPlaneResponse {
				corrID := req.GetMessageMeta().GetCorrelationId()
				if acked.Add(1) <= int32(failFirst) {
					return makeErrAck(corrID, "nginx not ready yet")
				}
				return makeOKAck(corrID)
			},
		)

		g.Expect(connErr).ToNot(HaveOccurred())
		g.Expect(applyErrs).To(BeEmpty())
		g.Expect(sendCount).To(Equal(n + failFirst))
	})
}

func TestApplyUpstreamActionsParallel_AllAcksFail(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	actions := makeHTTPUpstreamActions(3)

	cs := newTestCS(t)
	cs.upstreamRetryTimeout = 100 * time.Millisecond
	cs.upstreamRetryInterval = 10 * time.Millisecond

	sentReqs := make(chan *pb.ManagementPlaneRequest, 100)
	msgCh := make(chan *pb.DataPlaneResponse, 100)
	errCh := make(chan error)
	msgr := newEchoMessenger(sentReqs, msgCh, errCh)

	go func() {
		for req := range sentReqs {
			msgCh <- makeErrAck(req.GetMessageMeta().GetCorrelationId(), "permanent failure")
		}
	}()

	applyErrs, connErr := cs.applyUpstreamActionsParallel(t.Context(), newTestConn(), msgr, actions)
	close(sentReqs)

	g.Expect(connErr).ToNot(HaveOccurred())
	g.Expect(applyErrs).To(HaveLen(3))
	for _, ae := range applyErrs {
		g.Expect(ae.Error()).To(ContainSubstring("permanent failure"))
	}
}

func TestApplyUpstreamActionsParallel_NoCorrIDCrossContamination(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	const n = upstreamWorkerCount
	actions := makeHTTPUpstreamActions(n)

	sentReqs := make(chan *pb.ManagementPlaneRequest, n)
	msgCh := make(chan *pb.DataPlaneResponse, n)
	errCh := make(chan error)

	msgr := newEchoMessenger(sentReqs, msgCh, errCh)

	// Collect all n requests, then deliver acks in reverse order.
	go func() {
		reqs := make([]*pb.ManagementPlaneRequest, 0, n)
		for range n {
			reqs = append(reqs, <-sentReqs)
		}
		for i := len(reqs) - 1; i >= 0; i-- {
			msgCh <- makeOKAck(reqs[i].GetMessageMeta().GetCorrelationId())
		}
	}()

	cs := newTestCS(t)
	applyErrs, connErr := cs.applyUpstreamActionsParallel(t.Context(), newTestConn(), msgr, actions)
	close(sentReqs)

	g.Expect(connErr).ToNot(HaveOccurred())
	g.Expect(applyErrs).To(BeEmpty())
}

func TestApplyUpstreamActionsParallel_StreamErrorUnblocksAllWorkers(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	const n = 5
	actions := makeHTTPUpstreamActions(n)

	sentReqs := make(chan *pb.ManagementPlaneRequest, n)
	msgCh := make(chan *pb.DataPlaneResponse, n)
	errCh := make(chan error, 1)

	msgr := newEchoMessenger(sentReqs, msgCh, errCh)

	go func() {
		<-sentReqs
		errCh <- errors.New("stream broken")
	}()

	cs := newTestCS(t)
	applyErrs, connErr := cs.applyUpstreamActionsParallel(t.Context(), newTestConn(), msgr, actions)
	close(sentReqs)

	g.Expect(connErr).To(HaveOccurred())
	g.Expect(connErr.Error()).To(ContainSubstring("stream broken"))
	g.Expect(applyErrs).To(BeEmpty())
}

func TestApplyUpstreamActionsParallel_StreamErrorAfterRetryIsFatal(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	actions := makeHTTPUpstreamActions(1)

	sentReqs := make(chan *pb.ManagementPlaneRequest, 4)
	msgCh := make(chan *pb.DataPlaneResponse, 4)
	errCh := make(chan error, 1)

	msgr := newEchoMessenger(sentReqs, msgCh, errCh)

	var mu sync.Mutex
	firstSeen := false
	go func() {
		for req := range sentReqs {
			mu.Lock()
			seen := firstSeen
			firstSeen = true
			mu.Unlock()

			if !seen {
				msgCh <- makeErrAck(req.GetMessageMeta().GetCorrelationId(), "nginx not ready yet")
			} else {
				errCh <- errors.New("stream broken after retry")
				return
			}
		}
	}()

	cs := newTestCS(t)
	applyErrs, connErr := cs.applyUpstreamActionsParallel(t.Context(), newTestConn(), msgr, actions)
	close(sentReqs)

	g.Expect(connErr).To(HaveOccurred())
	g.Expect(connErr.Error()).To(ContainSubstring("stream broken after retry"))
	g.Expect(applyErrs).To(BeEmpty())
}

func TestApplyUpstreamActionsParallel_TimeoutIsNonFatal(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	// Two actions: action-0 always fails (ack never arrives), action-1 succeeds immediately.
	// With a very short timeout, action-0 should time out as a non-fatal applyErr
	// while action-1 completes normally.
	actions := makeHTTPUpstreamActions(2)

	sentReqs := make(chan *pb.ManagementPlaneRequest, 10)
	msgCh := make(chan *pb.DataPlaneResponse, 10)
	errCh := make(chan error)

	msgr := newEchoMessenger(sentReqs, msgCh, errCh)

	// Track which action each corrID belongs to by send order.
	// errgroup with SetLimit processes actions in order, so the first send is action-0.
	var sendCount atomic.Int32
	go func() {
		for req := range sentReqs {
			corrID := req.GetMessageMeta().GetCorrelationId()
			n := sendCount.Add(1)
			if n == 1 {
				// First send is action-0 — never ack it, let it time out.
				continue
			}
			msgCh <- makeOKAck(corrID)
		}
	}()

	cs := newTestCS(t)
	cs.upstreamRetryTimeout = 200 * time.Millisecond
	cs.upstreamRetryInterval = 50 * time.Millisecond

	applyErrs, connErr := cs.applyUpstreamActionsParallel(t.Context(), newTestConn(), msgr, actions)
	close(sentReqs)

	// Timeout must NOT be treated as fatal — other workers should complete.
	g.Expect(connErr).ToNot(HaveOccurred())
	g.Expect(applyErrs).To(HaveLen(1))
	g.Expect(applyErrs[0].Error()).To(ContainSubstring("DeadlineExceeded"))
}

func TestApplyUpstreamActionsParallel_ParentContextCanceled(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	actions := makeHTTPUpstreamActions(5)

	sentReqs := make(chan *pb.ManagementPlaneRequest, 10)
	msgCh := make(chan *pb.DataPlaneResponse, 10)
	errCh := make(chan error)

	msgr := newEchoMessenger(sentReqs, msgCh, errCh)

	ctx, cancel := context.WithCancel(t.Context())

	// Let one send through, then cancel the parent context.
	go func() {
		<-sentReqs
		cancel()
	}()

	cs := newTestCS(t)
	_, connErr := cs.applyUpstreamActionsParallel(ctx, newTestConn(), msgr, actions)
	close(sentReqs)

	g.Expect(connErr).To(HaveOccurred())
	g.Expect(connErr.Error()).To(ContainSubstring("Canceled"))
}
