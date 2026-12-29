package agent

import (
	"context"
	"errors"
	"fmt"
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

// --- helpers ---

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

// --- responseRouter unit tests ---

func TestResponseRouter(t *testing.T) {
	t.Parallel()

	t.Run("delivers result to the registered channel", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		router := newResponseRouter(func() {})
		ch := router.register("corr-1")
		router.deliver("corr-1", ackResult{applyErr: errors.New("nginx rejected")})

		result := <-ch
		g.Expect(result.applyErr).To(MatchError("nginx rejected"))
		g.Expect(result.connErr).ToNot(HaveOccurred())
	})

	t.Run("cancelAll delivers the error to every waiting channel and calls cancelFn once", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		calls := 0
		router := newResponseRouter(func() { calls++ })

		ch1 := router.register("corr-1")
		ch2 := router.register("corr-2")
		ch3 := router.register("corr-3")
		router.cancelAll(errors.New("stream broken"))

		for _, ch := range []<-chan ackResult{ch1, ch2, ch3} {
			result := <-ch
			g.Expect(result.connErr).To(MatchError("stream broken"))
			g.Expect(result.applyErr).ToNot(HaveOccurred())
		}
		g.Expect(calls).To(Equal(1))
	})

	t.Run("cancelAll is idempotent", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		calls := 0
		router := newResponseRouter(func() { calls++ })

		ch := router.register("corr-1")
		router.cancelAll(errors.New("first"))
		router.cancelAll(errors.New("second"))

		result := <-ch
		g.Expect(result.connErr).To(MatchError("first"))
		g.Expect(calls).To(Equal(1))
	})

	t.Run("register after cancelAll returns a pre-loaded channel", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		router := newResponseRouter(func() {})
		router.cancelAll(errors.New("already dead"))

		ch := router.register("corr-late")
		result := <-ch
		g.Expect(result.connErr).To(MatchError("already dead"))
	})

	t.Run("unregister before deliver prevents the result from arriving", func(t *testing.T) {
		t.Parallel()

		router := newResponseRouter(func() {})
		router.register("corr-x")
		router.unregister("corr-x")
		router.deliver("corr-x", ackResult{applyErr: errors.New("should not arrive")})
		// If deliver blocked or panicked the test would not reach this point.
	})

	t.Run("deliver with an unknown corrID is a no-op", func(t *testing.T) {
		t.Parallel()

		router := newResponseRouter(func() {})
		router.deliver("unknown", ackResult{applyErr: errors.New("dropped")})
		// If deliver blocked or panicked the test would not reach this point.
	})
}

// --- applyUpstreamActionsParallel integration tests ---

func TestApplyUpstreamActionsParallel_AllSucceed(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	const n = 20
	actions := makeHTTPUpstreamActions(n)

	sentReqs := make(chan *pb.ManagementPlaneRequest, n)
	msgCh := make(chan *pb.DataPlaneResponse, n)
	errCh := make(chan error)

	msgr := newEchoMessenger(sentReqs, msgCh, errCh)

	// Simulator: for every upstream send, echo an OK ack with the matching corrID.
	go func() {
		for range n {
			req := <-sentReqs
			msgCh <- makeOKAck(req.GetMessageMeta().GetCorrelationId())
		}
	}()

	cs := newTestCS(t)
	applyErrs, connErr := cs.applyUpstreamActionsParallel(t.Context(), newTestConn(), msgr, actions)
	close(sentReqs)

	g.Expect(connErr).ToNot(HaveOccurred())
	g.Expect(applyErrs).To(BeEmpty())
}

func TestApplyUpstreamActionsParallel_EmptyActionsIsNoop(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	msgr := &messengerfakes.MessengerMock{}
	cs := newTestCS(t)

	applyErrs, connErr := cs.applyUpstreamActionsParallel(t.Context(), newTestConn(), msgr, nil)

	g.Expect(connErr).ToNot(HaveOccurred())
	g.Expect(applyErrs).To(BeEmpty())
	g.Expect(msgr.SendCalls()).To(BeEmpty())
}

func TestApplyUpstreamActionsParallel_SomeRetry(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	const n = 5
	const failFirst = 2 // fail the first 2 upstream sends

	actions := makeHTTPUpstreamActions(n)

	// Use extra capacity: n actions + failFirst retries.
	sentReqs := make(chan *pb.ManagementPlaneRequest, n+failFirst)
	msgCh := make(chan *pb.DataPlaneResponse, n+failFirst)
	errCh := make(chan error)

	var sendCount atomic.Int32
	msgr := &messengerfakes.MessengerMock{
		SendFunc: func(_ context.Context, req *pb.ManagementPlaneRequest) error {
			sendCount.Add(1)
			sentReqs <- req
			return nil
		},
		MessagesFunc: func() <-chan *pb.DataPlaneResponse { return msgCh },
		ErrorsFunc:   func() <-chan error { return errCh },
	}

	// Simulator: fail the first failFirst sends, succeed the rest.
	var ackedCount atomic.Int32
	go func() {
		for req := range sentReqs {
			corrID := req.GetMessageMeta().GetCorrelationId()
			if ackedCount.Add(1) <= int32(failFirst) {
				msgCh <- makeErrAck(corrID, "nginx not ready yet")
			} else {
				msgCh <- makeOKAck(corrID)
			}
		}
	}()

	cs := newTestCS(t)
	applyErrs, connErr := cs.applyUpstreamActionsParallel(t.Context(), newTestConn(), msgr, actions)
	close(sentReqs)

	g.Expect(connErr).ToNot(HaveOccurred())
	g.Expect(applyErrs).To(BeEmpty())
	// n actions plus failFirst retries.
	g.Expect(int(sendCount.Load())).To(Equal(n + failFirst))
}

func TestApplyUpstreamActionsParallel_NoCorrIDCrossContamination(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	// Use exactly upstreamWorkerCount actions so all workers are busy simultaneously.
	const n = upstreamWorkerCount
	actions := makeHTTPUpstreamActions(n)

	sentReqs := make(chan *pb.ManagementPlaneRequest, n)
	msgCh := make(chan *pb.DataPlaneResponse, n)
	errCh := make(chan error)

	msgr := newEchoMessenger(sentReqs, msgCh, errCh)

	// Simulator: collect all n requests, then deliver acks in reverse order.
	// If the demux routes by corrID correctly every worker gets its own ack.
	// If there is cross-contamination some workers will time out waiting for a
	// corrID that never arrives for them.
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

	// Simulator: let one worker send its request, then inject a stream error.
	// All other workers must also unblock — none may deadlock.
	go func() {
		<-sentReqs // consume one send to ensure at least one worker is waiting
		errCh <- errors.New("stream broken")
	}()

	cs := newTestCS(t)
	applyErrs, connErr := cs.applyUpstreamActionsParallel(t.Context(), newTestConn(), msgr, actions)
	close(sentReqs)

	g.Expect(connErr).To(HaveOccurred())
	g.Expect(connErr.Error()).To(ContainSubstring("stream broken"))
	g.Expect(applyErrs).To(BeEmpty())
}

func TestApplyUpstreamActionsParallel_WorkersRespectWorkerCountCap(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	// Use more actions than upstreamWorkerCount to verify the cap.
	const n = upstreamWorkerCount + 5
	actions := makeHTTPUpstreamActions(n)

	sentReqs := make(chan *pb.ManagementPlaneRequest, n)
	msgCh := make(chan *pb.DataPlaneResponse, n)
	errCh := make(chan error)

	msgr := newEchoMessenger(sentReqs, msgCh, errCh)

	var maxInFlight atomic.Int32
	var inFlight atomic.Int32

	go func() {
		for range n {
			req := <-sentReqs
			cur := inFlight.Add(1)
			for {
				old := maxInFlight.Load()
				if cur <= old || maxInFlight.CompareAndSwap(old, cur) {
					break
				}
			}
			inFlight.Add(-1)
			msgCh <- makeOKAck(req.GetMessageMeta().GetCorrelationId())
		}
	}()

	cs := newTestCS(t)
	applyErrs, connErr := cs.applyUpstreamActionsParallel(t.Context(), newTestConn(), msgr, actions)
	close(sentReqs)

	g.Expect(connErr).ToNot(HaveOccurred())
	g.Expect(applyErrs).To(BeEmpty())
	g.Expect(msgr.SendCalls()).To(HaveLen(n))
	g.Expect(int(maxInFlight.Load())).To(BeNumerically("<=", upstreamWorkerCount))
}

func TestApplyUpstreamActionsParallel_StreamErrorAfterRetryIsFatal(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	// Single action: first attempt returns an applyErr (NGINX Plus not ready),
	// then a stream error arrives on the retry. The result must be classified as
	// fatal (connErr), not swallowed as a non-fatal apply error.
	actions := makeHTTPUpstreamActions(1)

	sentReqs := make(chan *pb.ManagementPlaneRequest, 4)
	msgCh := make(chan *pb.DataPlaneResponse, 4)
	errCh := make(chan error, 1)

	msgr := newEchoMessenger(sentReqs, msgCh, errCh)

	go func() {
		// First send: respond with an applyErr to trigger a retry.
		req := <-sentReqs
		msgCh <- makeErrAck(req.GetMessageMeta().GetCorrelationId(), "nginx not ready yet")

		// Second send (retry): inject a stream error instead of an ack.
		<-sentReqs
		errCh <- errors.New("stream broken after retry")
	}()

	cs := newTestCS(t)
	applyErrs, connErr := cs.applyUpstreamActionsParallel(t.Context(), newTestConn(), msgr, actions)
	close(sentReqs)

	g.Expect(connErr).To(HaveOccurred())
	g.Expect(connErr.Error()).To(ContainSubstring("stream broken after retry"))
	g.Expect(applyErrs).To(BeEmpty())
}
