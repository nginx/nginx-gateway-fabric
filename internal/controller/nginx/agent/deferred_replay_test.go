package agent

import (
	"context"
	"testing"
	"time"

	"github.com/go-logr/logr"
	pb "github.com/nginx/agent/v3/api/grpc/mpi/v1"
	. "github.com/onsi/gomega"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/broadcast"
	grpcContext "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc/context"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
)

func TestSubscribe_DeferredReplayBusinessErrorDoesNotRearmConfigRetry(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	scheduler := &recordingRetryScheduler{}
	cs, d := newDefaultSubscribeDeployment(t, broadcast.NewDeploymentBroadcaster(t.Context()), nil, scheduler)
	cs.configAckTimeout = 2 * time.Second
	cs.initialConfigTimeout = 400 * time.Millisecond
	newSub := func(id string) *mockSubscribeServer {
		ctx, cancel := context.WithCancel(t.Context())
		s := newMockSubscribeServer(grpcContext.NewGrpcContext(ctx, grpcContext.GrpcInfo{
			UUID: id, SANamespace: "test", SAName: "nginx-deployment",
		}))
		go func() { _ = cs.Subscribe(s) }()
		t.Cleanup(func() { cancel(); close(s.recvChan) })
		return s
	}
	take := func(s *mockSubscribeServer, want string) *pb.ManagementPlaneRequest {
		t.Helper()
		var req *pb.ManagementPlaneRequest
		g.Eventually(s.sendChan, 3*time.Second).Should(Receive(&req))
		if want == "apply" {
			g.Expect(req.GetConfigApplyRequest()).ToNot(BeNil())
		} else {
			g.Expect(req.GetActionRequest().GetNginxPlusAction().GetUpdateHttpUpstreamServers().
				GetHttpUpstreamName()).To(Equal(want))
		}
		return req
	}
	reply := func(s *mockSubscribeServer, r *pb.ManagementPlaneRequest, err string) {
		stat := pb.CommandResponse_COMMAND_STATUS_OK
		if err != "" {
			stat = pb.CommandResponse_COMMAND_STATUS_ERROR
		}
		s.recvChan <- &pb.DataPlaneResponse{
			MessageMeta:     &pb.MessageMeta{CorrelationId: r.GetMessageMeta().GetCorrelationId()},
			CommandResponse: &pb.CommandResponse{Status: stat, Error: err},
		}
	}
	finishInitial := func() error {
		t.Helper()
		ctx, stop := context.WithTimeout(t.Context(), 2*time.Second)
		defer stop()
		item := cs.statusQueue.Dequeue(ctx)
		g.Expect(item).ToNot(BeNil())
		// Establish that the publisher callback and its retry callback both finished.
		d.FileLock.Lock()
		defer d.FileLock.Unlock()
		return item.Error
	}
	u := &NginxUpdaterImpl{plus: true, retryTimeout: 70 * time.Millisecond, logger: logr.Discard()}
	file := File{Meta: &pb.FileMeta{Name: "nginx.conf", Hash: "unchanged"}, Contents: []byte("worker_processes 1;")}
	old := dataplane.Configuration{Upstreams: []dataplane.Upstream{{Name: "old-one"}, {Name: "old-two"}}}
	desired := dataplane.Configuration{Upstreams: []dataplane.Upstream{{Name: "desired"}}}
	push := func(config bool, upstream *dataplane.Configuration) <-chan bool {
		out := make(chan bool, 1)
		go func() {
			d.FileLock.Lock()
			defer d.FileLock.Unlock()
			pushed := false
			if config {
				pushed = u.UpdateConfig(d, []File{file}, nil, nil, nil)
			}
			if upstream != nil {
				u.UpdateUpstreamServers(d, *upstream)
			}
			out <- pushed
		}()
		return out
	}
	wait := func(out <-chan bool) bool {
		t.Helper()
		var pushed bool
		g.Eventually(out, 3*time.Second).Should(Receive(&pushed))
		return pushed
	}

	first := newSub("first")
	reply(first, take(first, "apply"), "")
	g.Expect(finishInitial()).To(Succeed())
	out := push(true, nil)
	reply(first, take(first, "apply"), "")
	g.Expect(wait(out)).To(BeTrue())
	out = push(false, &old)
	reply(first, take(first, "old-one"), "")
	reply(first, take(first, "old-two"), "")
	wait(out)

	out = push(false, &desired)
	reply(first, take(first, "desired"), "ordinary Plus rejection")
	wait(out)
	g.Expect(d.GetLatestConfigError()).To(Succeed())
	g.Expect(d.GetLatestUpstreamError()).To(HaveOccurred())
	before := len(scheduler.snapshot())

	second := newSub("second")
	reply(second, take(second, "apply"), "")
	slow := take(second, "old-one")
	time.Sleep(570 * time.Millisecond) // only admission elapsed; its actual ACK is timely
	reply(second, slow, "")
	g.Expect(finishInitial()).To(HaveOccurred())
	calls := scheduler.snapshot()
	g.Expect(calls).To(HaveLen(before + 1))
	g.Expect(calls[len(calls)-1].configErr).To(HaveOccurred())
	for attempt := 1; attempt <= 3; attempt++ {
		out = push(true, &desired) // no K8s event: just mirror the normal updater invoked by this timer
		reply(first, take(first, "desired"), "ordinary Plus rejection")
		reply(second, take(second, "desired"), "ordinary Plus rejection")
		g.Expect(wait(out)).To(BeFalse())
		g.Expect(d.GetLatestConfigError()).To(Succeed(), "timer pass %d", attempt)
		g.Expect(d.GetLatestUpstreamError()).To(MatchError(ContainSubstring("ordinary Plus rejection")))
	}
}

// A business failure while replaying cached actions for a new connection is
// transient to that pod. Reconnecting and applying the same cached actions
// successfully must clear the error without waiting for another K8s event.
func TestSubscribe_InitialCachedBusinessErrorClearsAfterSuccessfulReconnect(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	scheduler := &recordingRetryScheduler{}
	cs, d := newDefaultSubscribeDeployment(t, broadcast.NewDeploymentBroadcaster(t.Context()), nil, scheduler)
	cs.configAckTimeout = 500 * time.Millisecond
	cs.initialConfigTimeout = 3 * time.Second
	cs.initialUpstreamPollInterval = 2 * time.Second
	action := &pb.NGINXPlusAction{Action: &pb.NGINXPlusAction_UpdateHttpUpstreamServers{
		UpdateHttpUpstreamServers: buildHTTPUpstreamServers(dataplane.Upstream{Name: "cached"}),
	}}
	d.SetNGINXPlusActions([]*pb.NGINXPlusAction{action})
	start := func() (*mockSubscribeServer, <-chan error) {
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		server := newMockSubscribeServer(grpcContext.NewGrpcContext(ctx, grpcContext.GrpcInfo{
			UUID: "pod", SANamespace: "test", SAName: "nginx-deployment",
		}))
		done := make(chan error, 1)
		go func() { done <- cs.Subscribe(server) }()
		return server, done
	}
	reply := func(server *mockSubscribeServer, isAPI bool, business string) {
		t.Helper()
		var r *pb.ManagementPlaneRequest
		g.Eventually(server.sendChan, 3*time.Second).Should(Receive(&r))
		g.Expect(r.GetActionRequest() != nil).To(Equal(isAPI))
		stat := pb.CommandResponse_COMMAND_STATUS_OK
		if business != "" {
			stat = pb.CommandResponse_COMMAND_STATUS_ERROR
		}
		server.recvChan <- &pb.DataPlaneResponse{
			MessageMeta:     &pb.MessageMeta{CorrelationId: r.GetMessageMeta().GetCorrelationId()},
			CommandResponse: &pb.CommandResponse{Status: stat, Error: business},
		}
	}
	publishedStatus := func() error {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		obj := cs.statusQueue.Dequeue(ctx)
		g.Expect(obj).ToNot(BeNil())
		// Wait for both the status publication and retry reconciliation.
		d.FileLock.Lock()
		defer d.FileLock.Unlock()
		return obj.Error
	}

	first, done := start()
	reply(first, false, "")
	reply(first, true, "temporary cached replay rejection")
	g.Expect(publishedStatus()).To(MatchError(ContainSubstring("temporary cached replay rejection")))
	g.Expect(d.GetLatestConfigError()).To(Succeed())
	g.Expect(d.GetLatestUpstreamError()).To(HaveOccurred())
	close(first.recvChan)
	g.Eventually(done, 2*time.Second).Should(Receive(HaveOccurred()))
	g.Expect(d.GetLatestUpstreamError()).To(Succeed())

	second, done := start()
	reply(second, false, "")
	reply(second, true, "")
	g.Expect(publishedStatus()).To(Succeed())
	g.Expect(d.GetLatestConfigError()).To(Succeed())
	g.Expect(d.GetLatestUpstreamError()).To(Succeed())
	close(second.recvChan)
	g.Eventually(done, 2*time.Second).Should(Receive(HaveOccurred()))
}
