package agent

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	pb "github.com/nginx/agent/v3/api/grpc/mpi/v1"
	. "github.com/onsi/gomega"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	grpcStatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/broadcast"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/broadcast/broadcastfakes"
	agentgrpc "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc"
	grpcContext "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc/context"
	agentgrpcfakes "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc/grpcfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc/messenger/messengerfakes"
	nginxTypes "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/types"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/status"
)

type mockSubscribeServer struct {
	grpc.ServerStream
	ctx      context.Context
	recvChan chan *pb.DataPlaneResponse
	sendChan chan *pb.ManagementPlaneRequest
}

func newMockSubscribeServer(ctx context.Context) *mockSubscribeServer {
	return &mockSubscribeServer{
		ctx:      ctx,
		recvChan: make(chan *pb.DataPlaneResponse, 1),
		sendChan: make(chan *pb.ManagementPlaneRequest, 1),
	}
}

func (m *mockSubscribeServer) Send(msg *pb.ManagementPlaneRequest) error {
	m.sendChan <- msg
	return nil
}

func (m *mockSubscribeServer) Recv() (*pb.DataPlaneResponse, error) {
	req, ok := <-m.recvChan
	if !ok {
		return nil, io.EOF
	}
	return req, nil
}

func (m *mockSubscribeServer) Context() context.Context {
	return m.ctx
}

func createFakeK8sClient(initObjs ...runtime.Object) (client.Client, error) {
	fakeClient := fake.NewFakeClient(initObjs...)
	if err := fake.AddIndex(fakeClient, &v1.Pod{}, "metadata.name", func(obj client.Object) []string {
		return []string{obj.GetName()}
	}); err != nil {
		return nil, err
	}

	return fakeClient, nil
}

// createGrpcContext returns a context whose authenticated identity (SANamespace/SAName) matches
// the "test_nginx-deployment" owner-name label used by the default AgentConfig fixtures below, so
// that the CreateConnection owner-identity check passes for the "happy path" test cases.
func createGrpcContext(t *testing.T) context.Context {
	t.Helper()
	return grpcContext.NewGrpcContext(t.Context(), grpcContext.GrpcInfo{
		UUID:        "1234567",
		SANamespace: "test",
		SAName:      "nginx-deployment",
	})
}

func createGrpcContextWithCancel(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	return grpcContext.NewGrpcContext(ctx, grpcContext.GrpcInfo{
		UUID:        "1234567",
		SANamespace: "test",
		SAName:      "nginx-deployment",
	}), cancel
}

func getDefaultResources() []runtime.Object {
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nginx-deployment",
			Namespace: "test",
		},
		Spec: appsv1.DeploymentSpec{
			Template: v1.PodTemplateSpec{
				Spec: v1.PodSpec{
					Containers: []v1.Container{
						{
							Name:  nginxContainerName,
							Image: "nginx:v1.0.0",
						},
					},
				},
			},
		},
	}

	pod := &v1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nginx-pod",
			Namespace: "test",
		},
		Spec: v1.PodSpec{
			Containers: []v1.Container{
				{
					Name:  nginxContainerName,
					Image: "nginx:v1.0.0",
				},
			},
		},
	}

	return []runtime.Object{deployment, pod}
}

func TestCreateConnection(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		request   *pb.CreateConnectionRequest
		response  *pb.CreateConnectionResponse
		ctx       context.Context
		errString string
	}{
		{
			name: "successfully tracks a connection",
			ctx:  createGrpcContext(t),
			request: &pb.CreateConnectionRequest{
				Resource: &pb.Resource{
					Info: &pb.Resource_ContainerInfo{
						ContainerInfo: &pb.ContainerInfo{
							Hostname: "nginx-pod",
						},
					},
					Instances: []*pb.Instance{
						{
							InstanceMeta: &pb.InstanceMeta{
								InstanceId:   "nginx-id",
								InstanceType: pb.InstanceMeta_INSTANCE_TYPE_NGINX,
							},
						},
						{
							InstanceMeta: &pb.InstanceMeta{
								InstanceType: pb.InstanceMeta_INSTANCE_TYPE_AGENT,
							},
							InstanceConfig: &pb.InstanceConfig{
								Config: &pb.InstanceConfig_AgentConfig{
									AgentConfig: &pb.AgentConfig{
										Labels: []*structpb.Struct{
											{
												Fields: map[string]*structpb.Value{
													nginxTypes.AgentOwnerNameLabel: {
														Kind: &structpb.Value_StringValue{
															StringValue: "test_nginx-deployment",
														},
													},
													nginxTypes.AgentOwnerTypeLabel: {
														Kind: &structpb.Value_StringValue{
															StringValue: nginxTypes.DeploymentType,
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			response: &pb.CreateConnectionResponse{
				Response: &pb.CommandResponse{
					Status: pb.CommandResponse_COMMAND_STATUS_OK,
				},
			},
		},
		{
			name:      "request is nil",
			request:   nil,
			response:  nil,
			errString: "empty connection request",
		},
		{
			name:      "context is missing data",
			ctx:       t.Context(),
			request:   &pb.CreateConnectionRequest{},
			response:  nil,
			errString: agentgrpc.ErrStatusInvalidConnection.Error(),
		},
		{
			name: "error getting pod owner",
			ctx:  createGrpcContext(t),
			request: &pb.CreateConnectionRequest{
				Resource: &pb.Resource{
					Info: &pb.Resource_ContainerInfo{
						ContainerInfo: &pb.ContainerInfo{
							Hostname: "nginx-pod",
						},
					},
				},
			},
			response: &pb.CreateConnectionResponse{
				Response: &pb.CommandResponse{
					Status:  pb.CommandResponse_COMMAND_STATUS_ERROR,
					Message: "error getting pod owner",
					Error:   "agent labels missing",
				},
			},
			errString: "error getting pod owner",
		},
		{
			name: "success when labels are split across structs in the same instance",
			ctx:  createGrpcContext(t),
			request: &pb.CreateConnectionRequest{
				Resource: &pb.Resource{
					Info: &pb.Resource_ContainerInfo{
						ContainerInfo: &pb.ContainerInfo{
							Hostname: "nginx-pod",
						},
					},
					Instances: []*pb.Instance{
						{
							InstanceMeta: &pb.InstanceMeta{
								InstanceId:   "nginx-id",
								InstanceType: pb.InstanceMeta_INSTANCE_TYPE_NGINX,
							},
						},
						{
							InstanceMeta: &pb.InstanceMeta{
								InstanceType: pb.InstanceMeta_INSTANCE_TYPE_AGENT,
							},
							InstanceConfig: &pb.InstanceConfig{
								Config: &pb.InstanceConfig_AgentConfig{
									AgentConfig: &pb.AgentConfig{
										Labels: []*structpb.Struct{
											{
												Fields: map[string]*structpb.Value{
													nginxTypes.AgentOwnerNameLabel: {
														Kind: &structpb.Value_StringValue{StringValue: "test_nginx-deployment"},
													},
												},
											},
											{
												Fields: map[string]*structpb.Value{
													nginxTypes.AgentOwnerTypeLabel: {
														Kind: &structpb.Value_StringValue{StringValue: nginxTypes.DeploymentType},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			response: &pb.CreateConnectionResponse{
				Response: &pb.CommandResponse{
					Status: pb.CommandResponse_COMMAND_STATUS_OK,
				},
			},
		},
		{
			name: "error getting pod owner when labels have conflicting owner name",
			ctx:  createGrpcContext(t),
			request: &pb.CreateConnectionRequest{
				Resource: &pb.Resource{
					Info: &pb.Resource_ContainerInfo{
						ContainerInfo: &pb.ContainerInfo{
							Hostname: "nginx-pod",
						},
					},
					Instances: []*pb.Instance{
						{
							InstanceMeta: &pb.InstanceMeta{
								InstanceId:   "nginx-id",
								InstanceType: pb.InstanceMeta_INSTANCE_TYPE_NGINX,
							},
						},
						{
							InstanceMeta: &pb.InstanceMeta{
								InstanceType: pb.InstanceMeta_INSTANCE_TYPE_AGENT,
							},
							InstanceConfig: &pb.InstanceConfig{
								Config: &pb.InstanceConfig_AgentConfig{
									AgentConfig: &pb.AgentConfig{
										Labels: []*structpb.Struct{
											{
												Fields: map[string]*structpb.Value{
													nginxTypes.AgentOwnerNameLabel: {
														Kind: &structpb.Value_StringValue{StringValue: "test_nginx-deployment"},
													},
													nginxTypes.AgentOwnerTypeLabel: {
														Kind: &structpb.Value_StringValue{StringValue: nginxTypes.DeploymentType},
													},
												},
											},
											{
												Fields: map[string]*structpb.Value{
													nginxTypes.AgentOwnerNameLabel: {
														Kind: &structpb.Value_StringValue{StringValue: "test_other-deployment"},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			response: &pb.CreateConnectionResponse{
				Response: &pb.CommandResponse{
					Status:  pb.CommandResponse_COMMAND_STATUS_ERROR,
					Message: "error getting pod owner",
					Error:   "agent labels missing",
				},
			},
			errString: "error getting pod owner",
		},
		{
			name: "error getting pod owner when owner labels are split across instances",
			ctx:  createGrpcContext(t),
			request: &pb.CreateConnectionRequest{
				Resource: &pb.Resource{
					Info: &pb.Resource_ContainerInfo{
						ContainerInfo: &pb.ContainerInfo{
							Hostname: "nginx-pod",
						},
					},
					Instances: []*pb.Instance{
						{
							InstanceMeta: &pb.InstanceMeta{
								InstanceId:   "nginx-id",
								InstanceType: pb.InstanceMeta_INSTANCE_TYPE_NGINX,
							},
						},
						{
							InstanceMeta: &pb.InstanceMeta{
								InstanceType: pb.InstanceMeta_INSTANCE_TYPE_AGENT,
							},
							InstanceConfig: &pb.InstanceConfig{
								Config: &pb.InstanceConfig_AgentConfig{
									AgentConfig: &pb.AgentConfig{
										Labels: []*structpb.Struct{
											{
												Fields: map[string]*structpb.Value{
													nginxTypes.AgentOwnerNameLabel: {
														Kind: &structpb.Value_StringValue{StringValue: "test_nginx-deployment"},
													},
												},
											},
										},
									},
								},
							},
						},
						{
							InstanceMeta: &pb.InstanceMeta{
								InstanceType: pb.InstanceMeta_INSTANCE_TYPE_AGENT,
							},
							InstanceConfig: &pb.InstanceConfig{
								Config: &pb.InstanceConfig_AgentConfig{
									AgentConfig: &pb.AgentConfig{
										Labels: []*structpb.Struct{
											{
												Fields: map[string]*structpb.Value{
													nginxTypes.AgentOwnerTypeLabel: {
														Kind: &structpb.Value_StringValue{StringValue: nginxTypes.DeploymentType},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			response: &pb.CreateConnectionResponse{
				Response: &pb.CommandResponse{
					Status:  pb.CommandResponse_COMMAND_STATUS_ERROR,
					Message: "error getting pod owner",
					Error:   "agent labels missing",
				},
			},
			errString: "error getting pod owner",
		},
		{
			name: "error getting pod owner when claimed owner does not match authenticated identity",
			ctx: grpcContext.NewGrpcContext(t.Context(), grpcContext.GrpcInfo{
				UUID:        "1234567",
				SANamespace: "attacker-ns",
				SAName:      "attacker-sa",
			}),
			request: &pb.CreateConnectionRequest{
				Resource: &pb.Resource{
					Info: &pb.Resource_ContainerInfo{
						ContainerInfo: &pb.ContainerInfo{
							Hostname: "nginx-pod",
						},
					},
					Instances: []*pb.Instance{
						{
							InstanceMeta: &pb.InstanceMeta{
								InstanceId:   "nginx-id",
								InstanceType: pb.InstanceMeta_INSTANCE_TYPE_NGINX,
							},
						},
						{
							InstanceMeta: &pb.InstanceMeta{
								InstanceType: pb.InstanceMeta_INSTANCE_TYPE_AGENT,
							},
							InstanceConfig: &pb.InstanceConfig{
								Config: &pb.InstanceConfig_AgentConfig{
									AgentConfig: &pb.AgentConfig{
										Labels: []*structpb.Struct{
											{
												Fields: map[string]*structpb.Value{
													nginxTypes.AgentOwnerNameLabel: {
														Kind: &structpb.Value_StringValue{
															StringValue: "test_nginx-deployment",
														},
													},
													nginxTypes.AgentOwnerTypeLabel: {
														Kind: &structpb.Value_StringValue{
															StringValue: nginxTypes.DeploymentType,
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			response: &pb.CreateConnectionResponse{
				Response: &pb.CommandResponse{
					Status:  pb.CommandResponse_COMMAND_STATUS_ERROR,
					Message: "error getting pod owner",
					Error:   "claimed owner does not match authenticated identity",
				},
			},
			errString: "error getting pod owner",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			connTracker := agentgrpcfakes.ConnectionsTrackerMock{
				TrackFunc: func(string, agentgrpc.Connection) uint64 { return 0 },
			}

			var objs []runtime.Object
			if test.errString != "error getting pod owner" {
				objs = getDefaultResources()
			}
			fakeClient, err := createFakeK8sClient(objs...)
			g.Expect(err).ToNot(HaveOccurred())

			cs := newCommandService(
				logr.Discard(),
				fakeClient,
				NewDeploymentStore(&connTracker),
				&connTracker,
				status.NewQueue(),
				nil,
				nil,
				nil,
			)

			resp, err := cs.CreateConnection(test.ctx, test.request)
			g.Expect(resp).To(Equal(test.response))

			if test.errString != "" {
				g.Expect(err).To(HaveOccurred())
				g.Expect(err.Error()).To(ContainSubstring(test.errString))

				return
			}

			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(connTracker.TrackCalls()).To(HaveLen(1))

			expConn := agentgrpc.Connection{
				ParentName: types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
				ParentType: nginxTypes.DeploymentType,
				InstanceID: "nginx-id",
				PodName:    "nginx-pod",
			}

			trackCall := connTracker.TrackCalls()[0]
			g.Expect(trackCall.Key).To(Equal("test/nginx-deployment/1234567"))
			g.Expect(trackCall.Conn).To(Equal(expConn))
		})
	}
}

func ensureFileWasSent(
	g *WithT,
	server *mockSubscribeServer,
	expFile *pb.File,
) {
	var req *pb.ManagementPlaneRequest
	g.Eventually(func() *pb.ManagementPlaneRequest {
		req = <-server.sendChan
		return req
	}).ShouldNot(BeNil())

	g.Expect(req.GetConfigApplyRequest()).ToNot(BeNil())
	overview := req.GetConfigApplyRequest().GetOverview()
	g.Expect(overview).ToNot(BeNil())
	g.Expect(overview.Files).To(ContainElement(expFile))
}

func ensureContentUpdateRequestWasSent(
	g *WithT,
	server *mockSubscribeServer,
	expFile *pb.File,
) {
	var req *pb.ManagementPlaneRequest
	g.Eventually(func() *pb.ManagementPlaneRequest {
		req = <-server.sendChan
		return req
	}).ShouldNot(BeNil())

	g.Expect(req.GetContentUpdateRequest()).ToNot(BeNil())
	overview := req.GetContentUpdateRequest().GetOverview()
	g.Expect(overview).ToNot(BeNil())
	g.Expect(overview.Files).To(ContainElement(expFile))
}

func ensureAPIRequestWasSent(
	g *WithT,
	server *mockSubscribeServer,
	expAction *pb.NGINXPlusAction,
) {
	var req *pb.ManagementPlaneRequest
	g.Eventually(func() *pb.ManagementPlaneRequest {
		req = <-server.sendChan
		return req
	}).ShouldNot(BeNil())

	g.Expect(req.GetActionRequest()).ToNot(BeNil())
	action := req.GetActionRequest().GetNginxPlusAction()
	g.Expect(action).To(Equal(expAction))
}

func verifyResponse(
	g *WithT,
	server *mockSubscribeServer,
	responseCh chan struct{},
) {
	server.recvChan <- &pb.DataPlaneResponse{
		CommandResponse: &pb.CommandResponse{
			Status: pb.CommandResponse_COMMAND_STATUS_OK,
		},
	}

	g.Eventually(func() struct{} {
		return <-responseCh
	}).Should(Equal(struct{}{}))
}

type configRetryCall struct {
	err        error
	deployment types.NamespacedName
}

type fakeConfigRetryScheduler struct {
	calls []configRetryCall
}

func (f *fakeConfigRetryScheduler) Reconcile(deployment types.NamespacedName, configErr error) {
	f.calls = append(f.calls, configRetryCall{deployment: deployment, err: configErr})
}

// newDefaultSubscribeDeployment creates the shared fixtures for normal subscription tests.
func newDefaultSubscribeDeployment(
	t *testing.T,
	broadcaster broadcast.Broadcaster,
	metrics ConfigPushMetricsCollector,
	retry ConfigRetryScheduler,
) (*commandService, *Deployment) {
	t.Helper()
	g := NewWithT(t)

	connTracker := agentgrpcfakes.ConnectionsTrackerMock{
		GenerationFunc:       func(string) uint64 { return 0 },
		RemoveConnectionFunc: func(string, uint64) {},
	}
	conn := agentgrpc.Connection{
		ParentName: types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
		ParentType: nginxTypes.DeploymentType,
		InstanceID: "nginx-id",
		PodName:    "nginx-pod",
	}
	connTracker.GetConnectionFunc = func(string) agentgrpc.Connection { return conn }

	fakeClient, err := createFakeK8sClient(getDefaultResources()...)
	g.Expect(err).ToNot(HaveOccurred())

	store := NewDeploymentStore(&connTracker)
	cs := newCommandService(
		logr.Discard(),
		fakeClient,
		store,
		&connTracker,
		status.NewQueue(),
		retry,
		nil,
		metrics,
	)

	// set the initial files to be applied by the subscription
	deployment := store.StoreWithBroadcaster(conn.ParentName, broadcaster, "gateway")
	files := []File{
		{
			Meta: &pb.FileMeta{
				Name: "nginx.conf",
				Hash: "12345",
			},
			Contents: []byte("file contents"),
		},
	}
	deployment.SetFiles(files, nil, []v1.VolumeMount{}, nil)
	deployment.SetImageVersion("nginx:v1.0.0")

	return cs, deployment
}

func TestSubscribe(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	broadcaster := &broadcastfakes.BroadcasterMock{
		CancelSubscriptionFunc: func(string) {},
	}
	responseCh := make(chan struct{})
	listenCh := make(chan broadcast.NginxAgentMessage, 2)
	subChannels := broadcast.SubscriberChannels{
		ListenCh:   listenCh,
		ResponseCh: responseCh,
	}
	broadcaster.SubscribeFunc = func() broadcast.SubscriberChannels { return subChannels }

	cs, deployment := newDefaultSubscribeDeployment(t, broadcaster, nil, nil)

	initialAction := &pb.NGINXPlusAction{
		Action: &pb.NGINXPlusAction_UpdateHttpUpstreamServers{},
	}
	deployment.SetNGINXPlusActions([]*pb.NGINXPlusAction{initialAction})

	ctx, cancel := createGrpcContextWithCancel(t)
	defer cancel()

	mockServer := newMockSubscribeServer(ctx)

	// Define the broadcast messages to be sent later
	loopFile := &pb.File{
		FileMeta: &pb.FileMeta{
			Name: "some-other.conf",
			Hash: "56789",
		},
	}
	loopAction := &pb.NGINXPlusAction{
		Action: &pb.NGINXPlusAction_UpdateStreamServers{},
	}

	// start the Subscriber
	errCh := make(chan error)
	go func() {
		errCh <- cs.Subscribe(mockServer)
	}()

	// PHASE 1: Initial config is sent by setInitialConfig() BEFORE the event loop starts
	// These should NOT signal ResponseCh as they're not broadcast operations

	// ensure that the initial config file was sent when the Subscription connected
	expFile := &pb.File{
		FileMeta: &pb.FileMeta{
			Name: "nginx.conf",
			Hash: "12345",
		},
	}
	ensureFileWasSent(g, mockServer, expFile)
	// Respond to initial config - this should NOT signal ResponseCh
	mockServer.recvChan <- &pb.DataPlaneResponse{
		CommandResponse: &pb.CommandResponse{
			Status: pb.CommandResponse_COMMAND_STATUS_OK,
		},
	}

	// ensure that the initial API request was sent when the Subscription connected
	ensureAPIRequestWasSent(g, mockServer, initialAction)
	// Respond to initial API request - this should NOT signal ResponseCh
	mockServer.recvChan <- &pb.DataPlaneResponse{
		CommandResponse: &pb.CommandResponse{
			Status: pb.CommandResponse_COMMAND_STATUS_OK,
		},
	}

	// Wait for status queue to be updated after initial config completes
	g.Eventually(func() string {
		obj := cs.statusQueue.Dequeue(ctx)
		return obj.Deployment.NamespacedName.Name
	}).Should(Equal("nginx-deployment"))

	// PHASE 2: Now send broadcast operations to the event loop
	// Put the broadcast requests on the listenCh for the Subscription loop to pick up
	listenCh <- broadcast.NginxAgentMessage{
		Type:          broadcast.ConfigApplyRequest,
		FileOverviews: []*pb.File{loopFile},
	}

	// PHASE 2: Broadcast operations from the event loop
	// These SHOULD signal ResponseCh as they are broadcast operations

	// ensure the broadcast file was sent in the loop
	ensureFileWasSent(g, mockServer, loopFile)
	verifyResponse(g, mockServer, responseCh)

	// Send second broadcast operation
	listenCh <- broadcast.NginxAgentMessage{
		Type:            broadcast.APIRequest,
		NGINXPlusAction: loopAction,
	}

	// ensure the broadcast action was sent in the loop
	ensureAPIRequestWasSent(g, mockServer, loopAction)
	verifyResponse(g, mockServer, responseCh)

	// Send third broadcast operation: ContentUpdateRequest
	contentUpdateFile := &pb.File{
		FileMeta: &pb.FileMeta{
			Name: "/etc/nginx/secrets/cert.pem",
			Hash: "pem-hash",
		},
	}
	listenCh <- broadcast.NginxAgentMessage{
		Type:          broadcast.ContentUpdateRequest,
		FileOverviews: []*pb.File{contentUpdateFile},
	}

	// ensure the file contents update request was sent in the loop
	ensureContentUpdateRequestWasSent(g, mockServer, contentUpdateFile)
	verifyResponse(g, mockServer, responseCh)

	g.Eventually(func() map[string]error {
		return deployment.podStatuses
	}).Should(HaveKey("test/nginx-deployment/1234567"))

	cancel()

	g.Eventually(func() error {
		return <-errCh
	}).Should(MatchError(ContainSubstring("context canceled")))

	g.Expect(deployment.podStatuses).ToNot(HaveKey("test/nginx-deployment/1234567"))
}

func TestSubscribe_Reset(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	connTracker := agentgrpcfakes.ConnectionsTrackerMock{
		GenerationFunc:       func(string) uint64 { return 0 },
		RemoveConnectionFunc: func(string, uint64) {},
	}
	conn := agentgrpc.Connection{
		ParentName: types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
		ParentType: nginxTypes.DeploymentType,
		InstanceID: "nginx-id",
		PodName:    "nginx-pod",
	}
	connTracker.GetConnectionFunc = func(string) agentgrpc.Connection { return conn }

	fakeClient, err := createFakeK8sClient(getDefaultResources()...)
	g.Expect(err).ToNot(HaveOccurred())

	store := NewDeploymentStore(&connTracker)
	resetChan := make(chan struct{})
	cs := newCommandService(
		logr.Discard(),
		fakeClient,
		store,
		&connTracker,
		status.NewQueue(),
		nil,
		resetChan,
		nil,
	)

	broadcaster := &broadcastfakes.BroadcasterMock{
		CancelSubscriptionFunc: func(string) {},
	}
	responseCh := make(chan struct{})
	listenCh := make(chan broadcast.NginxAgentMessage, 2)
	subChannels := broadcast.SubscriberChannels{
		ListenCh:   listenCh,
		ResponseCh: responseCh,
	}
	broadcaster.SubscribeFunc = func() broadcast.SubscriberChannels { return subChannels }

	// set the initial files to be applied by the Subscription
	deployment := store.StoreWithBroadcaster(conn.ParentName, broadcaster, "gateway")
	files := []File{
		{
			Meta: &pb.FileMeta{
				Name: "nginx.conf",
				Hash: "12345",
			},
			Contents: []byte("file contents"),
		},
	}
	deployment.SetFiles(files, nil, []v1.VolumeMount{}, nil)
	deployment.SetImageVersion("nginx:v1.0.0")

	ctx, cancel := createGrpcContextWithCancel(t)
	defer cancel()

	mockServer := newMockSubscribeServer(ctx)

	// start the Subscriber
	errCh := make(chan error)
	go func() {
		errCh <- cs.Subscribe(mockServer)
	}()

	// ensure initial config is read to unblock read channel
	mockServer.recvChan <- &pb.DataPlaneResponse{
		CommandResponse: &pb.CommandResponse{
			Status: pb.CommandResponse_COMMAND_STATUS_OK,
		},
	}

	resetChan <- struct{}{}

	g.Eventually(func() error {
		err := <-errCh
		g.Expect(err).To(HaveOccurred())
		return err
	}).Should(MatchError(ContainSubstring("TLS files updated")))
}

func TestSubscribe_Errors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		setup func(
			cs *commandService,
			ct *agentgrpcfakes.ConnectionsTrackerMock,
		)
		check func(
			g *WithT,
			ct *agentgrpcfakes.ConnectionsTrackerMock,
		)
		ctx       context.Context
		errString string
	}{
		{
			name:      "context is missing data",
			ctx:       t.Context(),
			errString: agentgrpc.ErrStatusInvalidConnection.Error(),
			check:     func(_ *WithT, _ *agentgrpcfakes.ConnectionsTrackerMock) {},
		},
		{
			name: "error waiting for connection; not connected",
			setup: func(
				cs *commandService,
				_ *agentgrpcfakes.ConnectionsTrackerMock,
			) {
				cs.connectionTimeout = 1100 * time.Millisecond
			},
			errString: "timed out waiting for agent to register nginx",
			check:     func(_ *WithT, _ *agentgrpcfakes.ConnectionsTrackerMock) {},
		},
		{
			name: "error waiting for connection; cleans up tracked connection on timeout",
			setup: func(
				cs *commandService,
				ct *agentgrpcfakes.ConnectionsTrackerMock,
			) {
				ct.GenerationFunc = func(string) uint64 { return 7 }
				cs.connectionTimeout = 1100 * time.Millisecond
			},
			check: func(g *WithT, ct *agentgrpcfakes.ConnectionsTrackerMock) {
				removeCall := ct.RemoveConnectionCalls()[0]
				g.Expect(removeCall.Key).ToNot(BeEmpty())
				g.Expect(removeCall.Generation).To(Equal(uint64(7)))
			},
			errString: "timed out waiting for agent to register nginx",
		},
		{
			name: "error waiting for connection; deployment not tracked",
			setup: func(
				cs *commandService,
				ct *agentgrpcfakes.ConnectionsTrackerMock,
			) {
				ct.GetConnectionFunc = func(string) agentgrpc.Connection {
					return agentgrpc.Connection{
						InstanceID: "nginx-id",
						ParentName: types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
					}
				}
				cs.connectionTimeout = 1100 * time.Millisecond
			},
			errString: "timed out waiting for nginx deployment to be added to store",
			check:     func(_ *WithT, _ *agentgrpcfakes.ConnectionsTrackerMock) {},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			connTracker := agentgrpcfakes.ConnectionsTrackerMock{
				GetConnectionFunc:    func(string) agentgrpc.Connection { return agentgrpc.Connection{} },
				GenerationFunc:       func(string) uint64 { return 0 },
				RemoveConnectionFunc: func(string, uint64) {},
			}

			cs := newCommandService(
				logr.Discard(),
				fake.NewFakeClient(),
				NewDeploymentStore(&connTracker),
				&connTracker,
				status.NewQueue(),
				nil,
				nil,
				nil,
			)

			if test.setup != nil {
				test.setup(cs, &connTracker)
			}

			var ctx context.Context
			var cancel context.CancelFunc

			if test.ctx != nil {
				ctx = test.ctx
			} else {
				ctx, cancel = createGrpcContextWithCancel(t)
				defer cancel()
			}

			mockServer := newMockSubscribeServer(ctx)

			// start the Subscriber
			errCh := make(chan error)
			go func() {
				errCh <- cs.Subscribe(mockServer)
			}()

			g.Eventually(func() error {
				err := <-errCh
				g.Expect(err).To(HaveOccurred())
				return err
			}).Should(MatchError(ContainSubstring(test.errString)))

			test.check(g, &connTracker)
		})
	}
}

func TestSetInitialConfig_Errors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		setup     func(msgr *messengerfakes.MessengerMock, deployment *Deployment)
		name      string
		errString string
	}{
		{
			name: "error sending initial config",
			setup: func(msgr *messengerfakes.MessengerMock, _ *Deployment) {
				msgr.SendFunc = func(context.Context, *pb.ManagementPlaneRequest) error {
					return errors.New("send error")
				}
			},
			errString: "send error",
		},
		{
			name: "error waiting for initial config apply",
			setup: func(msgr *messengerfakes.MessengerMock, _ *Deployment) {
				errCh := make(chan error, 1)
				msgr.ErrorsFunc = func() <-chan error {
					return errCh
				}
				errCh <- errors.New("apply error")
			},
			errString: "apply error",
		},
		{
			name: "error sending initial API request",
			setup: func(msgr *messengerfakes.MessengerMock, deployment *Deployment) {
				deployment.SetNGINXPlusActions([]*pb.NGINXPlusAction{
					{
						Action: &pb.NGINXPlusAction_UpdateHttpUpstreamServers{},
					},
				})
				msgCh := make(chan *pb.DataPlaneResponse, 1)
				msgr.MessagesFunc = func() <-chan *pb.DataPlaneResponse {
					return msgCh
				}
				msgCh <- &pb.DataPlaneResponse{
					CommandResponse: &pb.CommandResponse{
						Status: pb.CommandResponse_COMMAND_STATUS_OK,
					},
				}
				errCh := make(chan error)
				msgr.ErrorsFunc = func() <-chan error {
					return errCh
				}

				sendCalls := 0
				msgr.SendFunc = func(context.Context, *pb.ManagementPlaneRequest) error {
					sendCalls++
					if sendCalls == 2 {
						return errors.New("api send error")
					}
					return nil
				}
			},
			errString: "api send error",
		},
		{
			name: "error waiting for initial API request apply",
			setup: func(msgr *messengerfakes.MessengerMock, deployment *Deployment) {
				deployment.SetNGINXPlusActions([]*pb.NGINXPlusAction{
					{
						Action: &pb.NGINXPlusAction_UpdateHttpUpstreamServers{},
					},
				})
				msgCh := make(chan *pb.DataPlaneResponse, 1)
				msgr.MessagesFunc = func() <-chan *pb.DataPlaneResponse {
					return msgCh
				}
				msgCh <- &pb.DataPlaneResponse{
					CommandResponse: &pb.CommandResponse{
						Status: pb.CommandResponse_COMMAND_STATUS_OK,
					},
				}

				errCh := make(chan error, 1)
				msgr.ErrorsFunc = func() <-chan error {
					return errCh
				}
				errCh <- errors.New("api apply error")
			},
			errString: "api apply error",
		},
		{
			name: "old pod tries to reconnects during rolling upgrade, image mismatch rejected",
			setup: func(_ *messengerfakes.MessengerMock, deployment *Deployment) {
				deployment.SetImageVersion("nginx:v2.0.0")
			},
			errString: "nginx image version mismatch: has \"nginx:v1.0.0\" but expected \"nginx:v2.0.0\"",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			connTracker := agentgrpcfakes.ConnectionsTrackerMock{}
			msgr := &messengerfakes.MessengerMock{}
			msgr.SendFunc = func(context.Context, *pb.ManagementPlaneRequest) error {
				return nil
			}
			msgr.ErrorsFunc = func() <-chan error {
				return make(chan error)
			}
			msgr.MessagesFunc = func() <-chan *pb.DataPlaneResponse {
				return make(chan *pb.DataPlaneResponse)
			}

			fakeClient, err := createFakeK8sClient(getDefaultResources()...)
			g.Expect(err).ToNot(HaveOccurred())

			cs := newCommandService(
				logr.Discard(),
				fakeClient,
				NewDeploymentStore(&connTracker),
				&connTracker,
				status.NewQueue(),
				nil,
				nil,
				nil,
			)

			conn := &agentgrpc.Connection{
				ParentName: types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
				InstanceID: "nginx-id",
				ParentType: nginxTypes.DeploymentType,
				PodName:    "nginx-pod",
			}

			deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "gateway")
			deployment.SetImageVersion("nginx:v1.0.0")

			if test.setup != nil {
				test.setup(msgr, deployment)
			}

			err = cs.setInitialConfig(t.Context(), &grpcContext.GrpcInfo{}, deployment, conn, msgr, "nginx:v1.0.0")

			g.Expect(err).To(HaveOccurred())
			g.Expect(err.Error()).To(ContainSubstring(test.errString))
		})
	}
}

func TestSetInitialConfig_ConfigApplyRetry(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		hasExistingError bool
		applyFailed      bool
		hasUpstreamError bool
	}{
		{
			name:        "failed initial config schedules a retry and invalidates applied version",
			applyFailed: true,
		},
		{
			name: "successful initial config clears the retry",
		},
		{
			name:             "successful initial config does not clear an existing config error",
			hasExistingError: true,
		},
		{
			name:             "successful initial config does not clear a retry while an upstream error remains",
			hasUpstreamError: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			connTracker := agentgrpcfakes.ConnectionsTrackerMock{}
			retry := &fakeConfigRetryScheduler{}

			msgr := &messengerfakes.MessengerMock{
				ErrorsFunc: func() <-chan error {
					return make(chan error)
				},
				SendFunc: func(context.Context, *pb.ManagementPlaneRequest) error {
					return nil
				},
			}

			msgCh := make(chan *pb.DataPlaneResponse, 1)
			msgr.MessagesFunc = func() <-chan *pb.DataPlaneResponse {
				return msgCh
			}

			respStatus := pb.CommandResponse_COMMAND_STATUS_OK
			response := &pb.CommandResponse{Status: respStatus}
			if test.applyFailed {
				respStatus = pb.CommandResponse_COMMAND_STATUS_ERROR
				response = &pb.CommandResponse{
					Status:  respStatus,
					Message: "apply failed",
					Error:   "config validation failed",
				}
			}
			msgCh <- &pb.DataPlaneResponse{CommandResponse: response}

			fakeClient, err := createFakeK8sClient(getDefaultResources()...)
			g.Expect(err).ToNot(HaveOccurred())

			cs := newCommandService(
				logr.Discard(),
				fakeClient,
				NewDeploymentStore(&connTracker),
				&connTracker,
				status.NewQueue(),
				retry,
				nil,
				nil,
			)

			deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "gateway")
			deployment.SetImageVersion("nginx:v1.0.0")
			files := []File{
				{
					Meta: &pb.FileMeta{
						Name: "nginx.conf",
						Hash: "12345",
					},
					Contents: []byte("file contents"),
				},
			}
			msg := deployment.SetFiles(files, nil, []v1.VolumeMount{}, nil)
			g.Expect(deployment.RecordConfigApplyResult(msg.ConfigVersion)).To(Succeed())
			g.Expect(deployment.appliedConfigVersion).To(Equal(msg.ConfigVersion))

			if test.hasExistingError {
				deployment.SetPodErrorStatus("other-pod", errors.New("existing config error"))
			}
			if test.hasUpstreamError {
				deployment.SetLatestUpstreamError(errors.New("existing upstream error"))
			}

			conn := &agentgrpc.Connection{
				ParentName: types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
				InstanceID: "nginx-id",
				ParentType: nginxTypes.DeploymentType,
				PodName:    "nginx-pod",
			}

			err = cs.setInitialConfig(t.Context(), &grpcContext.GrpcInfo{
				UUID:        "1234567",
				SANamespace: "test",
				SAName:      "nginx-deployment",
			}, deployment, conn, msgr, "nginx:v1.0.0")
			g.Expect(err).ToNot(HaveOccurred())

			calls := retry.calls
			switch {
			case test.applyFailed:
				g.Expect(calls).To(HaveLen(1))
				g.Expect(calls[0].deployment).To(Equal(conn.ParentName))
				g.Expect(calls[0].err).To(MatchError(ContainSubstring("config validation failed")))
				g.Expect(deployment.GetLatestConfigError()).To(MatchError(ContainSubstring("config validation failed")))
				g.Expect(deployment.appliedConfigVersion).To(BeEmpty())
			case test.hasUpstreamError:
				g.Expect(calls).To(BeEmpty())
				g.Expect(deployment.GetLatestConfigError()).ToNot(HaveOccurred())
			case test.hasExistingError:
				g.Expect(calls).To(BeEmpty())
				g.Expect(deployment.GetLatestConfigError()).To(MatchError("existing config error"))
				g.Expect(deployment.appliedConfigVersion).To(Equal(msg.ConfigVersion))
			default:
				g.Expect(calls).To(HaveLen(1))
				g.Expect(calls[0].deployment).To(Equal(conn.ParentName))
				g.Expect(calls[0].err).ToNot(HaveOccurred())
				g.Expect(deployment.GetLatestConfigError()).ToNot(HaveOccurred())
				g.Expect(deployment.appliedConfigVersion).To(Equal(msg.ConfigVersion))
			}
		})
	}
}

func TestValidatePodImageVersion(t *testing.T) {
	t.Parallel()

	defaultDeployment := func(image string) *appsv1.Deployment {
		return &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: "nginx-deployment", Namespace: "test"},
			Spec: appsv1.DeploymentSpec{
				Template: v1.PodTemplateSpec{
					Spec: v1.PodSpec{
						Containers: []v1.Container{{Name: nginxContainerName, Image: image}},
					},
				},
			},
		}
	}

	defaultParent := types.NamespacedName{Namespace: "test", Name: "nginx-deployment"}

	tests := []struct {
		name          string
		podName       types.NamespacedName
		parent        types.NamespacedName
		parentType    string
		expectedImage string
		errString     string
		objects       []runtime.Object
	}{
		{
			name:          "pod image matches versions -- passes",
			podName:       types.NamespacedName{Namespace: "test", Name: "nginx-pod"},
			parent:        defaultParent,
			parentType:    nginxTypes.DeploymentType,
			expectedImage: "nginx:v1.0.0",
			objects: []runtime.Object{
				defaultDeployment("nginx:v1.0.0"),
				&v1.Pod{
					ObjectMeta: metav1.ObjectMeta{Name: "nginx-pod", Namespace: "test"},
					Spec: v1.PodSpec{
						Containers: []v1.Container{{Name: nginxContainerName, Image: "nginx:v1.0.0"}},
					},
				},
			},
		},
		{
			name:          "during rolling upgrade old pod has v1.0.0 but control plane expects v2.0.0, fails validation",
			podName:       types.NamespacedName{Namespace: "test", Name: "nginx-pod"},
			parent:        defaultParent,
			parentType:    nginxTypes.DeploymentType,
			expectedImage: "nginx:v2.0.0",
			objects: []runtime.Object{
				defaultDeployment("nginx:v2.0.0"), // spec already updated
				&v1.Pod{
					ObjectMeta: metav1.ObjectMeta{Name: "nginx-pod", Namespace: "test"},
					Spec: v1.PodSpec{
						Containers: []v1.Container{{Name: nginxContainerName, Image: "nginx:v1.0.0"}},
					},
				},
			},
			errString: "nginx image version mismatch: has \"nginx:v1.0.0\" but expected \"nginx:v2.0.0\"",
		},
		{
			name:          "pod image rewritten by a webhook but its template image matches, passes",
			podName:       types.NamespacedName{Namespace: "test", Name: "nginx-pod"},
			parent:        defaultParent,
			parentType:    nginxTypes.DeploymentType,
			expectedImage: "nginx:v1.0.0",
			objects: []runtime.Object{
				defaultDeployment("nginx:v1.0.0"),
				&v1.Pod{
					ObjectMeta: metav1.ObjectMeta{
						Name:        "nginx-pod",
						Namespace:   "test",
						Annotations: map[string]string{nginxTypes.NginxImageAnnotation: "nginx:v1.0.0"},
					},
					Spec: v1.PodSpec{
						Containers: []v1.Container{{Name: nginxContainerName, Image: "mirror.local/nginx:v1.0.0-zarf-1234"}},
					},
				},
			},
		},
		{
			name:          "pod image changed by a workload patch matches the patched expected image, passes",
			podName:       types.NamespacedName{Namespace: "test", Name: "nginx-pod"},
			parent:        defaultParent,
			parentType:    nginxTypes.DeploymentType,
			expectedImage: "patched-nginx:1.0.0",
			objects: []runtime.Object{
				defaultDeployment("patched-nginx:1.0.0"),
				&v1.Pod{
					ObjectMeta: metav1.ObjectMeta{
						Name:        "nginx-pod",
						Namespace:   "test",
						Annotations: map[string]string{nginxTypes.NginxImageAnnotation: "patched-nginx:1.0.0"},
					},
					Spec: v1.PodSpec{
						Containers: []v1.Container{{Name: nginxContainerName, Image: "patched-nginx:1.0.0"}},
					},
				},
			},
		},
		{
			name: "during rolling upgrade old pod with a rewritten image has v1.0.0 template image " +
				"but control plane expects v2.0.0, fails validation",
			podName:       types.NamespacedName{Namespace: "test", Name: "nginx-pod"},
			parent:        defaultParent,
			parentType:    nginxTypes.DeploymentType,
			expectedImage: "nginx:v2.0.0",
			objects: []runtime.Object{
				defaultDeployment("nginx:v2.0.0"),
				&v1.Pod{
					ObjectMeta: metav1.ObjectMeta{
						Name:        "nginx-pod",
						Namespace:   "test",
						Annotations: map[string]string{nginxTypes.NginxImageAnnotation: "nginx:v1.0.0"},
					},
					Spec: v1.PodSpec{
						Containers: []v1.Container{{Name: nginxContainerName, Image: "mirror.local/nginx:v1.0.0-zarf-1234"}},
					},
				},
			},
			errString: "nginx image version mismatch: has \"nginx:v1.0.0\" but expected \"nginx:v2.0.0\"",
		},
		{
			name:          "empty template image annotation falls back to the pod image, fails validation",
			podName:       types.NamespacedName{Namespace: "test", Name: "nginx-pod"},
			parent:        defaultParent,
			parentType:    nginxTypes.DeploymentType,
			expectedImage: "nginx:v1.0.0",
			objects: []runtime.Object{
				defaultDeployment("nginx:v1.0.0"),
				&v1.Pod{
					ObjectMeta: metav1.ObjectMeta{
						Name:        "nginx-pod",
						Namespace:   "test",
						Annotations: map[string]string{nginxTypes.NginxImageAnnotation: ""},
					},
					Spec: v1.PodSpec{
						Containers: []v1.Container{{Name: nginxContainerName, Image: "mirror.local/nginx:v1.0.0-zarf-1234"}},
					},
				},
			},
			errString: "nginx image version mismatch: has \"mirror.local/nginx:v1.0.0-zarf-1234\"",
		},
		{
			name:          "if pod name is empty it falls back to spec check, spec version matches",
			podName:       types.NamespacedName{Namespace: "test", Name: ""},
			parent:        defaultParent,
			parentType:    nginxTypes.DeploymentType,
			expectedImage: "nginx:v1.0.0",
			objects:       []runtime.Object{defaultDeployment("nginx:v1.0.0")},
		},
		{
			name:          "if pod name is empty it falls back to spec check, spec version mismatches, fails validation",
			podName:       types.NamespacedName{Namespace: "test", Name: ""},
			parent:        defaultParent,
			parentType:    nginxTypes.DeploymentType,
			expectedImage: "nginx:v2.0.0",
			objects:       []runtime.Object{defaultDeployment("nginx:v1.0.0")},
			errString:     "nginx image version mismatch",
		},
		{
			name:          "fails when pod is not found",
			podName:       types.NamespacedName{Namespace: "test", Name: "missing-pod"},
			parent:        defaultParent,
			parentType:    nginxTypes.DeploymentType,
			expectedImage: "nginx:v1.0.0",
			objects:       []runtime.Object{defaultDeployment("nginx:v1.0.0")},
			errString:     "failed to get Pod",
		},
		{
			name:          "fails when nginx container not found in pod",
			podName:       types.NamespacedName{Namespace: "test", Name: "nginx-pod"},
			parent:        defaultParent,
			parentType:    nginxTypes.DeploymentType,
			expectedImage: "nginx:v1.0.0",
			objects: []runtime.Object{
				defaultDeployment("nginx:v1.0.0"),
				&v1.Pod{
					ObjectMeta: metav1.ObjectMeta{Name: "nginx-pod", Namespace: "test"},
					Spec: v1.PodSpec{
						Containers: []v1.Container{{Name: "other", Image: "other:v1.0.0"}},
					},
				},
			},
			errString: "nginx container not found in Pod",
		},
		{
			name:          "with hostNetwork enabled DaemonSet spec image matches expected",
			podName:       types.NamespacedName{Namespace: "test", Name: "rke2-server-01"}, // node name
			parent:        types.NamespacedName{Namespace: "test", Name: "nginx-daemonset"},
			parentType:    nginxTypes.DaemonSetType,
			expectedImage: "nginx:v1.0.0",
			objects: []runtime.Object{
				&appsv1.DaemonSet{
					ObjectMeta: metav1.ObjectMeta{Name: "nginx-daemonset", Namespace: "test"},
					Spec: appsv1.DaemonSetSpec{
						Template: v1.PodTemplateSpec{
							Spec: v1.PodSpec{
								HostNetwork: true,
								Containers:  []v1.Container{{Name: nginxContainerName, Image: "nginx:v1.0.0"}},
							},
						},
					},
				},
			},
		},
		{
			name:          "with hostNetwork enabled DaemonSet spec image mismatches expected",
			podName:       types.NamespacedName{Namespace: "test", Name: "rke2-server-01"},
			parent:        types.NamespacedName{Namespace: "test", Name: "nginx-daemonset"},
			parentType:    nginxTypes.DaemonSetType,
			expectedImage: "nginx:v2.0.0",
			objects: []runtime.Object{
				&appsv1.DaemonSet{
					ObjectMeta: metav1.ObjectMeta{Name: "nginx-daemonset", Namespace: "test"},
					Spec: appsv1.DaemonSetSpec{
						Template: v1.PodTemplateSpec{
							Spec: v1.PodSpec{
								HostNetwork: true,
								Containers:  []v1.Container{{Name: nginxContainerName, Image: "nginx:v1.0.0"}},
							},
						},
					},
				},
			},
			errString: "nginx image version mismatch: has \"nginx:v1.0.0\" but expected \"nginx:v2.0.0\"",
		},
		{
			name:          "with hostNetwork and bound token -- pod found, image matches",
			podName:       types.NamespacedName{Namespace: "test", Name: "nginx-pod-abc"},
			parent:        types.NamespacedName{Namespace: "test", Name: "nginx-daemonset"},
			parentType:    nginxTypes.DaemonSetType,
			expectedImage: "nginx:v1.0.0",
			objects: []runtime.Object{
				&appsv1.DaemonSet{
					ObjectMeta: metav1.ObjectMeta{Name: "nginx-daemonset", Namespace: "test"},
					Spec: appsv1.DaemonSetSpec{
						Template: v1.PodTemplateSpec{
							Spec: v1.PodSpec{
								HostNetwork: true,
								Containers:  []v1.Container{{Name: nginxContainerName, Image: "nginx:v1.0.0"}},
							},
						},
					},
				},
				&v1.Pod{
					ObjectMeta: metav1.ObjectMeta{Name: "nginx-pod-abc", Namespace: "test"},
					Spec: v1.PodSpec{
						Containers: []v1.Container{{Name: nginxContainerName, Image: "nginx:v1.0.0"}},
					},
				},
			},
		},
		{
			name:          "with hostNetwork and bound token - rolling upgrade caught, fails validation",
			podName:       types.NamespacedName{Namespace: "test", Name: "nginx-pod-old"},
			parent:        types.NamespacedName{Namespace: "test", Name: "nginx-daemonset"},
			parentType:    nginxTypes.DaemonSetType,
			expectedImage: "nginx:v2.0.0",
			objects: []runtime.Object{
				&appsv1.DaemonSet{
					ObjectMeta: metav1.ObjectMeta{Name: "nginx-daemonset", Namespace: "test"},
					Spec: appsv1.DaemonSetSpec{
						Template: v1.PodTemplateSpec{
							Spec: v1.PodSpec{
								HostNetwork: true,
								Containers:  []v1.Container{{Name: nginxContainerName, Image: "nginx:v2.0.0"}},
							},
						},
					},
				},
				&v1.Pod{
					ObjectMeta: metav1.ObjectMeta{Name: "nginx-pod-old", Namespace: "test"},
					Spec: v1.PodSpec{
						Containers: []v1.Container{{Name: nginxContainerName, Image: "nginx:v1.0.0"}},
					},
				},
			},
			errString: "nginx image version mismatch: has \"nginx:v1.0.0\" but expected \"nginx:v2.0.0\"",
		},
		{
			name:          "unknown parentType",
			podName:       types.NamespacedName{Namespace: "test", Name: "nginx-pod"},
			parent:        defaultParent,
			parentType:    "unknown",
			expectedImage: "nginx:v1.0.0",
			objects:       []runtime.Object{},
			errString:     "unknown parentType",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			connTracker := agentgrpcfakes.ConnectionsTrackerMock{}
			fakeClient, err := createFakeK8sClient(test.objects...)
			g.Expect(err).ToNot(HaveOccurred())

			cs := newCommandService(
				logr.Discard(),
				fakeClient,
				NewDeploymentStore(&connTracker),
				&connTracker,
				status.NewQueue(),
				nil,
				nil,
				nil,
			)

			image, err := cs.getPodImageVersion(t.Context(), test.podName, test.parent, test.parentType)
			if err == nil {
				err = cs.validatePodImageVersion(test.parent, image, test.expectedImage)
			}

			if test.errString != "" {
				g.Expect(err).To(HaveOccurred())
				g.Expect(err.Error()).To(ContainSubstring(test.errString))
			} else {
				g.Expect(err).ToNot(HaveOccurred())
			}
		})
	}
}

func TestUpdateDataPlaneStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		request   *pb.UpdateDataPlaneStatusRequest
		response  *pb.UpdateDataPlaneStatusResponse
		ctx       context.Context
		errString string
		expID     string
		name      string
	}{
		{
			name: "successfully sets the status",
			ctx:  createGrpcContext(t),
			request: &pb.UpdateDataPlaneStatusRequest{
				Resource: &pb.Resource{
					Instances: []*pb.Instance{
						{
							InstanceMeta: &pb.InstanceMeta{
								InstanceId:   "nginx-id",
								InstanceType: pb.InstanceMeta_INSTANCE_TYPE_NGINX,
							},
						},
					},
				},
			},
			expID:    "nginx-id",
			response: &pb.UpdateDataPlaneStatusResponse{},
		},
		{
			name: "successfully sets the status using plus",
			ctx:  createGrpcContext(t),
			request: &pb.UpdateDataPlaneStatusRequest{
				Resource: &pb.Resource{
					Instances: []*pb.Instance{
						{
							InstanceMeta: &pb.InstanceMeta{
								InstanceId:   "nginx-plus-id",
								InstanceType: pb.InstanceMeta_INSTANCE_TYPE_NGINX_PLUS,
							},
						},
					},
				},
			},
			expID:    "nginx-plus-id",
			response: &pb.UpdateDataPlaneStatusResponse{},
		},
		{
			name:      "request is nil",
			request:   nil,
			response:  nil,
			errString: "empty UpdateDataPlaneStatus request",
		},
		{
			name:      "context is missing data",
			ctx:       t.Context(),
			request:   &pb.UpdateDataPlaneStatusRequest{},
			response:  nil,
			errString: agentgrpc.ErrStatusInvalidConnection.Error(),
		},
		{
			name:      "request does not contain ID",
			ctx:       createGrpcContext(t),
			request:   &pb.UpdateDataPlaneStatusRequest{},
			response:  nil,
			errString: "request does not contain nginx instanceID",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			connTracker := agentgrpcfakes.ConnectionsTrackerMock{}
			connTracker.SetInstanceIDFunc = func(string, string) {}

			cs := newCommandService(
				logr.Discard(),
				fake.NewFakeClient(),
				NewDeploymentStore(&connTracker),
				&connTracker,
				status.NewQueue(),
				nil,
				nil,
				nil,
			)

			resp, err := cs.UpdateDataPlaneStatus(test.ctx, test.request)

			if test.errString != "" {
				g.Expect(err).To(HaveOccurred())
				g.Expect(err.Error()).To(ContainSubstring(test.errString))
				g.Expect(resp).To(BeNil())

				g.Expect(connTracker.SetInstanceIDCalls()).To(BeEmpty())

				return
			}

			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(resp).To(Equal(test.response))

			g.Expect(connTracker.SetInstanceIDCalls()).To(HaveLen(1))

			setInstanceIDCall := connTracker.SetInstanceIDCalls()[0]
			g.Expect(setInstanceIDCall.Key).To(Equal("test/nginx-deployment/1234567"))
			g.Expect(setInstanceIDCall.ID).To(Equal(test.expID))
		})
	}
}

func TestUpdateDataPlaneHealth(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	connTracker := agentgrpcfakes.ConnectionsTrackerMock{}

	cs := newCommandService(
		logr.Discard(),
		fake.NewFakeClient(),
		NewDeploymentStore(&connTracker),
		&connTracker,
		status.NewQueue(),
		nil,
		nil,
		nil,
	)

	resp, err := cs.UpdateDataPlaneHealth(t.Context(), &pb.UpdateDataPlaneHealthRequest{})

	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(resp).To(Equal(&pb.UpdateDataPlaneHealthResponse{}))
}

type retryCall struct {
	configErr  error
	deployment types.NamespacedName
}

type recordingRetryScheduler struct {
	calls []retryCall
	mu    sync.Mutex
}

func (r *recordingRetryScheduler) Reconcile(dep types.NamespacedName, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, retryCall{deployment: dep, configErr: err})
}

func (r *recordingRetryScheduler) snapshot() []retryCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]retryCall(nil), r.calls...)
}

type recordingConfigPushMetrics struct {
	durations []time.Duration
	timeouts  []string
	ackPhases []string
	mu        sync.Mutex
}

func (r *recordingConfigPushMetrics) ObserveConfigAckDuration(phase string, d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.durations = append(r.durations, d)
	r.ackPhases = append(r.ackPhases, phase)
}

func (r *recordingConfigPushMetrics) IncConfigPushTimeout(phase string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.timeouts = append(r.timeouts, phase)
}

func (r *recordingConfigPushMetrics) snapshot() ([]time.Duration, []string, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := append([]time.Duration(nil), r.durations...)
	t := append([]string(nil), r.timeouts...)
	s := append([]string(nil), r.ackPhases...)
	return d, t, s
}

// acknowledgeInitialConfig completes the initial configuration handshake.
func acknowledgeInitialConfig(t *testing.T, mockServer *mockSubscribeServer, queue *status.Queue) {
	t.Helper()
	g := NewWithT(t)
	var initReq *pb.ManagementPlaneRequest
	g.Eventually(mockServer.sendChan, 3*time.Second).Should(Receive(&initReq))
	mockServer.recvChan <- &pb.DataPlaneResponse{
		MessageMeta:     &pb.MessageMeta{CorrelationId: initReq.GetMessageMeta().GetCorrelationId()},
		CommandResponse: &pb.CommandResponse{Status: pb.CommandResponse_COMMAND_STATUS_OK},
	}
	item := queue.Dequeue(t.Context())
	g.Expect(item).ToNot(BeNil())
}

func TestSubscribe_InitialConfigTimeout(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	retryScheduler := &recordingRetryScheduler{}
	metricsRec := &recordingConfigPushMetrics{}

	canceledSub := make(chan string, 1)
	broadcaster := &broadcastfakes.BroadcasterMock{
		SubscribeFunc: func() broadcast.SubscriberChannels {
			return broadcast.SubscriberChannels{
				ID:         "sub-1",
				ListenCh:   make(chan broadcast.NginxAgentMessage, 1),
				ResponseCh: make(chan struct{}, 1),
			}
		},
		CancelSubscriptionFunc: func(id string) {
			canceledSub <- id
		},
	}

	cs, deployment := newDefaultSubscribeDeployment(t, broadcaster, metricsRec, retryScheduler)
	cs.configAckTimeout = 500 * time.Millisecond
	statusQueue := cs.statusQueue

	ctx, cancel := createGrpcContextWithCancel(t)
	defer cancel()
	mockServer := newMockSubscribeServer(ctx)

	errCh := make(chan error, 1)
	go func() {
		errCh <- cs.Subscribe(mockServer)
	}()

	// Consume the initial config request but never send an ack.
	g.Eventually(mockServer.sendChan, 3*time.Second).Should(Receive())

	var subErr error
	g.Eventually(errCh, 3*time.Second).Should(Receive(&subErr))
	g.Expect(grpcStatus.Code(subErr)).To(Equal(codes.DeadlineExceeded))
	g.Eventually(canceledSub, time.Second).Should(Receive(Equal("sub-1")))

	// Verify FileLock was released after timeout.
	g.Expect(deployment.FileLock.TryLock()).To(BeTrue())
	deployment.FileLock.Unlock()

	// Verify status queue and retry scheduler were notified.
	queued := statusQueue.Dequeue(t.Context())
	g.Expect(queued).ToNot(BeNil())
	g.Expect(queued.Error).To(HaveOccurred())
	g.Expect(retryScheduler.snapshot()).To(HaveLen(1))
	g.Expect(retryScheduler.snapshot()[0].deployment).To(Equal(
		types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
	))
	g.Expect(retryScheduler.snapshot()[0].configErr).To(HaveOccurred())

	durations, timeouts, _ := metricsRec.snapshot()
	g.Expect(durations).To(BeEmpty())
	g.Expect(timeouts).To(Equal([]string{configPushPhaseInitial}))
}

func TestSubscribe_BroadcastAckTimeout(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	retryScheduler := &recordingRetryScheduler{}
	metricsRec := &recordingConfigPushMetrics{}

	realBroadcaster := broadcast.NewDeploymentBroadcaster(t.Context())
	cs, _ := newDefaultSubscribeDeployment(t, realBroadcaster, metricsRec, retryScheduler)
	cs.configAckTimeout = 500 * time.Millisecond
	statusQueue := cs.statusQueue

	ctx, cancel := createGrpcContextWithCancel(t)
	defer cancel()
	mockServer := newMockSubscribeServer(ctx)

	errCh := make(chan error, 1)
	go func() {
		errCh <- cs.Subscribe(mockServer)
	}()

	// Complete initial config handshake.
	var initReq *pb.ManagementPlaneRequest
	g.Eventually(mockServer.sendChan, 3*time.Second).Should(Receive(&initReq))
	mockServer.recvChan <- &pb.DataPlaneResponse{
		MessageMeta: &pb.MessageMeta{CorrelationId: initReq.GetMessageMeta().GetCorrelationId()},
		CommandResponse: &pb.CommandResponse{
			Status: pb.CommandResponse_COMMAND_STATUS_OK,
		},
	}
	// Drain initial status queue entry.
	initialStatus := statusQueue.Dequeue(t.Context())
	g.Expect(initialStatus).ToNot(BeNil())
	g.Expect(initialStatus.Error).ToNot(HaveOccurred())

	// Push a broadcast config update and never respond.
	sendDone := make(chan bool, 1)
	go func() {
		sendDone <- realBroadcaster.Send(broadcast.NginxAgentMessage{
			Type:          broadcast.ConfigApplyRequest,
			ConfigVersion: "v2",
			FileOverviews: []*pb.File{{FileMeta: &pb.FileMeta{Name: "nginx.conf", Hash: "67890"}}},
		})
	}()

	// Consume broadcast request without replying.
	g.Eventually(mockServer.sendChan, 3*time.Second).Should(Receive())

	// Subscribe should time out and cancel subscription, unblocking broadcaster.Send with false.
	var subErr error
	g.Eventually(errCh, 3*time.Second).Should(Receive(&subErr))
	g.Expect(grpcStatus.Code(subErr)).To(Equal(codes.DeadlineExceeded))
	g.Eventually(sendDone, 3*time.Second).Should(Receive(BeFalse()))

	timeoutStatus := statusQueue.Dequeue(t.Context())
	g.Expect(timeoutStatus).ToNot(BeNil())
	g.Expect(timeoutStatus.Error).To(HaveOccurred())
	g.Expect(retryScheduler.snapshot()).To(HaveLen(2))
	g.Expect(retryScheduler.snapshot()[1].configErr).To(HaveOccurred())

	durations, timeouts, _ := metricsRec.snapshot()
	g.Expect(durations).To(HaveLen(1))
	g.Expect(timeouts).To(Equal([]string{configPushPhaseBroadcast}))
}

func TestSubscribe_ConfigAckMetricsByPhase(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	metricsRec := &recordingConfigPushMetrics{}
	realBroadcaster := broadcast.NewDeploymentBroadcaster(t.Context())
	cs, _ := newDefaultSubscribeDeployment(t, realBroadcaster, metricsRec, nil)

	// Both acknowledgments are successful; keep ample time for them on a loaded CI runner.
	cs.configAckTimeout = 5 * time.Second

	ctx, cancel := createGrpcContextWithCancel(t)
	defer cancel()
	mockServer := newMockSubscribeServer(ctx)

	errCh := make(chan error, 1)
	go func() {
		errCh <- cs.Subscribe(mockServer)
	}()

	// Acknowledge the initial configuration.
	var initReq *pb.ManagementPlaneRequest
	g.Eventually(mockServer.sendChan, 8*time.Second).Should(Receive(&initReq))
	mockServer.recvChan <- &pb.DataPlaneResponse{
		MessageMeta: &pb.MessageMeta{CorrelationId: initReq.GetMessageMeta().GetCorrelationId()},
		CommandResponse: &pb.CommandResponse{
			Status: pb.CommandResponse_COMMAND_STATUS_OK,
		},
	}
	g.Expect(cs.statusQueue.Dequeue(t.Context())).ToNot(BeNil())

	// Send and acknowledge a broadcast request.
	sendDone := make(chan bool, 1)
	go func() {
		sendDone <- realBroadcaster.Send(broadcast.NginxAgentMessage{
			Type:          broadcast.ConfigApplyRequest,
			ConfigVersion: "v2",
			FileOverviews: []*pb.File{{FileMeta: &pb.FileMeta{Name: "nginx.conf", Hash: "67890"}}},
		})
	}()

	var bcastReq *pb.ManagementPlaneRequest
	g.Eventually(mockServer.sendChan, 8*time.Second).Should(Receive(&bcastReq))
	mockServer.recvChan <- &pb.DataPlaneResponse{
		MessageMeta: &pb.MessageMeta{CorrelationId: bcastReq.GetMessageMeta().GetCorrelationId()},
		CommandResponse: &pb.CommandResponse{
			Status: pb.CommandResponse_COMMAND_STATUS_OK,
		},
	}

	g.Eventually(sendDone, 8*time.Second).Should(Receive(BeTrue()))

	cancel()
	g.Eventually(errCh, 8*time.Second).Should(Receive())

	durations, timeouts, ackPhases := metricsRec.snapshot()
	g.Expect(durations).To(HaveLen(2))
	g.Expect(timeouts).To(BeEmpty())
	g.Expect(ackPhases).To(Equal([]string{configPushPhaseInitial, configPushPhaseBroadcast}))
}

func TestSendAndWaitInitialConfig_SendTimeout(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	connTracker := agentgrpcfakes.ConnectionsTrackerMock{}
	statusQueue := status.NewQueue()
	retryScheduler := &recordingRetryScheduler{}
	metricsRec := &recordingConfigPushMetrics{}
	store := NewDeploymentStore(&connTracker)
	cs := newCommandService(
		logr.Discard(),
		fake.NewFakeClient(),
		store,
		&connTracker,
		statusQueue,
		retryScheduler,
		nil,
		metricsRec,
	)
	cs.configAckTimeout = 60 * time.Millisecond

	deployment := store.StoreWithBroadcaster(
		types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
		nil,
		"gateway",
	)
	conn := &agentgrpc.Connection{
		ParentName: types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
		ParentType: nginxTypes.DeploymentType,
		InstanceID: "nginx-id",
		PodName:    "nginx-pod",
	}
	grpcInfo := &grpcContext.GrpcInfo{
		UUID:        "pod-uuid",
		SANamespace: "test",
		SAName:      "nginx-deployment",
	}

	msgr := &messengerfakes.MessengerMock{
		SendFunc: func(ctx context.Context, _ *pb.ManagementPlaneRequest) error {
			<-ctx.Done()
			return ctx.Err()
		},
	}

	req := buildRequest(nil, conn.InstanceID, "v1")
	_, connErr := cs.sendAndWaitInitialConfig(t.Context(), grpcInfo, deployment, conn, msgr, req)
	g.Expect(grpcStatus.Code(connErr)).To(Equal(codes.DeadlineExceeded))
	g.Expect(deployment.GetConfigurationStatus()).To(HaveOccurred())
	g.Expect(retryScheduler.snapshot()).To(HaveLen(1))
	_, timeouts, _ := metricsRec.snapshot()
	g.Expect(timeouts).To(Equal([]string{configPushPhaseInitial}))
}

func TestSetInitialConfig_PhaseBudgetDefersBusinessErrorReplay(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	connTracker := agentgrpcfakes.ConnectionsTrackerMock{}
	fakeClient, err := createFakeK8sClient(getDefaultResources()...)
	g.Expect(err).ToNot(HaveOccurred())
	retry := &recordingRetryScheduler{}
	metricsRec := &recordingConfigPushMetrics{}
	cs := newCommandService(
		logr.Discard(), fakeClient, NewDeploymentStore(&connTracker), &connTracker,
		status.NewQueue(), retry, nil, metricsRec,
	)
	cs.configAckTimeout = 500 * time.Millisecond
	cs.initialConfigTimeout = 150 * time.Millisecond

	deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "gateway")
	deployment.SetImageVersion("nginx:v1.0.0")
	deployment.SetNGINXPlusActions([]*pb.NGINXPlusAction{
		{Action: &pb.NGINXPlusAction_UpdateHttpUpstreamServers{}},
		{Action: &pb.NGINXPlusAction_UpdateHttpUpstreamServers{}},
	})
	conn := &agentgrpc.Connection{
		ParentName: types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
		ParentType: nginxTypes.DeploymentType,
		PodName:    "nginx-pod",
		InstanceID: "nginx-id",
	}
	grpcInfo := &grpcContext.GrpcInfo{
		UUID: "pod-uuid", SANamespace: "test", SAName: "nginx-deployment",
	}

	msgCh := make(chan *pb.DataPlaneResponse, 1)
	errCh := make(chan error)
	sendCalls := 0
	msgr := &messengerfakes.MessengerMock{
		SendFunc: func(_ context.Context, req *pb.ManagementPlaneRequest) error {
			sendCalls++
			resp := &pb.CommandResponse{Status: pb.CommandResponse_COMMAND_STATUS_OK}
			if sendCalls > 1 {
				resp = &pb.CommandResponse{
					Status: pb.CommandResponse_COMMAND_STATUS_ERROR,
					Error:  "nginx not ready",
				}
			}
			msgCh <- &pb.DataPlaneResponse{
				MessageMeta:     &pb.MessageMeta{CorrelationId: req.GetMessageMeta().GetCorrelationId()},
				CommandResponse: resp,
			}
			return nil
		},
		MessagesFunc: func() <-chan *pb.DataPlaneResponse { return msgCh },
		ErrorsFunc:   func() <-chan error { return errCh },
	}

	err = cs.setInitialConfig(t.Context(), grpcInfo, deployment, conn, msgr, "nginx:v1.0.0")
	// The acknowledged business error exhausts the first action's retry
	// budget. The next action is deferred to a normal retry, not a reconnect.
	g.Expect(sendCalls).To(Equal(2))
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(deployment.GetConfigurationStatus()).ToNot(HaveOccurred())
	g.Expect(deployment.GetLatestUpstreamError()).To(HaveOccurred())
	g.Expect(retry.snapshot()).To(HaveLen(1))
	_, timeouts, _ := metricsRec.snapshot()
	g.Expect(timeouts).To(BeEmpty())
}

func TestApplyInitialNGINXPlusActions_BusinessErrorExhaustionNotTreatedAsAckTimeout(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	connTracker := agentgrpcfakes.ConnectionsTrackerMock{}
	statusQueue := status.NewQueue()
	metricsRec := &recordingConfigPushMetrics{}
	store := NewDeploymentStore(&connTracker)
	cs := newCommandService(
		logr.Discard(),
		fake.NewFakeClient(),
		store,
		&connTracker,
		statusQueue,
		nil,
		nil,
		metricsRec,
	)
	cs.configAckTimeout = 150 * time.Millisecond

	deployment := store.StoreWithBroadcaster(
		types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
		nil,
		"gateway",
	)
	deployment.SetNGINXPlusActions([]*pb.NGINXPlusAction{{
		Action: &pb.NGINXPlusAction_UpdateHttpUpstreamServers{},
	}})
	conn := &agentgrpc.Connection{
		ParentName: types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
		ParentType: nginxTypes.DeploymentType,
		InstanceID: "nginx-id",
		PodName:    "nginx-pod",
	}
	grpcInfo := &grpcContext.GrpcInfo{
		UUID:        "pod-uuid",
		SANamespace: "test",
		SAName:      "nginx-deployment",
	}

	msgCh := make(chan *pb.DataPlaneResponse, 4)
	errCh := make(chan error)
	msgr := &messengerfakes.MessengerMock{
		SendFunc: func(_ context.Context, req *pb.ManagementPlaneRequest) error {
			msgCh <- &pb.DataPlaneResponse{
				MessageMeta: &pb.MessageMeta{CorrelationId: req.GetMessageMeta().GetCorrelationId()},
				CommandResponse: &pb.CommandResponse{
					Status:  pb.CommandResponse_COMMAND_STATUS_ERROR,
					Message: "upstream update failed",
					Error:   "zone out of memory",
				},
			}
			return nil
		},
		MessagesFunc: func() <-chan *pb.DataPlaneResponse { return msgCh },
		ErrorsFunc:   func() <-chan error { return errCh },
	}

	errs, connErr := cs.applyInitialNGINXPlusActions(
		t.Context(), grpcInfo, deployment, conn, msgr, time.Now().Add(cs.initialConfigTimeout),
	)
	g.Expect(connErr).ToNot(HaveOccurred())
	g.Expect(errs).To(HaveLen(1))
	g.Expect(errs[0].Error()).To(ContainSubstring("zone out of memory"))
	_, timeouts, _ := metricsRec.snapshot()
	g.Expect(timeouts).To(BeEmpty())
}

type configRetrySchedulerFunc func(types.NamespacedName, error)

func (f configRetrySchedulerFunc) Reconcile(deployment types.NamespacedName, err error) {
	f(deployment, err)
}

func TestFinishInitialConfig_DoesNotCancelConcurrentPodTimeout(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	d := newDeployment(nil, "gateway")
	conn := &agentgrpc.Connection{ParentName: types.NamespacedName{Namespace: "test", Name: "gateway"}}
	healthy := &grpcContext.GrpcInfo{UUID: "healthy", SANamespace: "test", SAName: "gateway"}
	stalled := &grpcContext.GrpcInfo{UUID: "stalled", SANamespace: "test", SAName: "gateway"}
	nilStarted := make(chan struct{})
	allowNil := make(chan struct{})
	retry := &recordingRetryScheduler{}
	scheduler := configRetrySchedulerFunc(func(dep types.NamespacedName, err error) {
		if err == nil {
			close(nilStarted)
			select {
			case <-allowNil:
			case <-ctx.Done():
			}
		}
		retry.Reconcile(dep, err)
	})
	cs := newCommandService(logr.Discard(), fake.NewFakeClient(), nil, nil, status.NewQueue(), scheduler, nil, nil)
	healthyDone, stalledDone := make(chan struct{}), make(chan struct{})
	go func() {
		cs.finishInitialConfig(healthy, d, conn, nil, nil, nil)
		close(healthyDone)
	}()
	g.Eventually(nilStarted).Should(BeClosed())

	// If the successful reconnect released errLock before clearing the retry,
	// force the other pod's failure to publish before the delayed nil call.
	unlocked := d.errLock.TryLock()
	if unlocked {
		d.errLock.Unlock()
	}
	go func() {
		cs.recordConfigPushTimeout(stalled, d, conn, errors.New("second pod timed out"))
		close(stalledDone)
	}()
	if unlocked {
		g.Eventually(stalledDone).Should(BeClosed())
	}
	close(allowNil)
	g.Eventually(healthyDone).Should(BeClosed())
	g.Eventually(stalledDone).Should(BeClosed())
	g.Expect(d.GetLatestConfigError()).To(MatchError(ContainSubstring("second pod timed out")))
	calls := retry.snapshot()
	g.Expect(calls).To(HaveLen(2))
	g.Expect(calls[1].configErr).To(MatchError(ContainSubstring("second pod timed out")))
}

func TestRecordSubscriptionResponse_ClearsOnlyPriorOwnTimeout(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	grpcInfo := &grpcContext.GrpcInfo{UUID: "pod", SANamespace: "test", SAName: "gateway"}
	d := newDeployment(nil, "gateway")
	d.RecordPodPushTimeout(grpcInfo.ConnectionKey(), errors.New("prior timeout"))
	otherErr := errors.New("other pod timeout")
	d.RecordPodPushTimeout("test/gateway/other-pod", otherErr)
	cs := newCommandService(logr.Discard(), fake.NewFakeClient(), nil, nil, nil, nil, nil, nil)
	res := &pb.CommandResponse{Status: pb.CommandResponse_COMMAND_STATUS_OK}
	g.Expect(cs.recordSubscriptionResponse(
		grpcInfo, d, "request", res, "request", broadcast.ConfigApplyRequest,
	)).To(BeTrue())
	g.Expect(d.GetConfigurationStatus()).To(MatchError(otherErr))
}

func TestRecordSubscriptionResponse_ConfigAndUpstreamErrorsAreIndependent(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	info := &grpcContext.GrpcInfo{UUID: "pod", SANamespace: "test", SAName: "gateway"}
	d := newDeployment(nil, "gateway")
	cs := newCommandService(logr.Discard(), nil, nil, nil, nil, nil, nil, nil)
	reply := func(kind broadcast.MessageType, message string) {
		res := &pb.CommandResponse{Status: pb.CommandResponse_COMMAND_STATUS_OK}
		if message != "" {
			res.Status = pb.CommandResponse_COMMAND_STATUS_ERROR
			res.Error = message
		}
		g.Expect(cs.recordSubscriptionResponse(info, d, "request", res, "request", kind)).To(BeTrue())
	}
	reply(broadcast.ConfigApplyRequest, "invalid static config")
	reply(broadcast.APIRequest, "")
	g.Expect(d.GetConfigurationStatus()).To(MatchError(ContainSubstring("invalid static config")))
	g.Expect(d.getAPIRequestStatus(d.getTimeoutSeq())).To(Succeed())

	reply(broadcast.APIRequest, "upstream rejected")
	reply(broadcast.ContentUpdateRequest, "")
	g.Expect(d.GetConfigurationStatus()).To(Succeed())
	g.Expect(d.getAPIRequestStatus(d.getTimeoutSeq())).To(MatchError(ContainSubstring("upstream rejected")))

	d.RemovePodStatus(info.ConnectionKey())
	g.Expect(d.GetConfigurationStatus()).To(Succeed())
	g.Expect(d.getAPIRequestStatus(d.getTimeoutSeq())).To(Succeed())
}

func TestFinishInitialConfig_UpstreamBusinessErrorRemainsVisibleWithoutConfigRetry(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	d := newDeployment(nil, "gateway")
	q := status.NewQueue()
	retry := &recordingRetryScheduler{}
	cs := newCommandService(logr.Discard(), nil, nil, nil, q, retry, nil, nil)
	info := &grpcContext.GrpcInfo{UUID: "pod", SANamespace: "test", SAName: "gateway"}
	conn := &agentgrpc.Connection{ParentName: types.NamespacedName{Namespace: "test", Name: "gateway"}}
	businessErr := errors.New("upstream rejected")
	cs.finishInitialConfig(info, d, conn, nil, businessErr, nil)
	g.Expect(q.Dequeue(t.Context()).Error).To(MatchError(businessErr))
	g.Expect(d.GetLatestConfigError()).To(Succeed())
	g.Expect(d.GetLatestUpstreamError()).To(MatchError(businessErr))
	g.Expect(retry.snapshot()).To(Equal([]retryCall{{deployment: conn.ParentName}}))
	other := &grpcContext.GrpcInfo{UUID: "other", SANamespace: "test", SAName: "gateway"}
	cs.finishInitialConfig(other, d, conn, nil, nil, nil)
	g.Expect(q.Dequeue(t.Context()).Error).To(MatchError(businessErr))

	// Replaying the same cached actions on this pod successfully clears the
	// initial-only failure, but not a prior failed desired update.
	cs.finishInitialConfig(info, d, conn, nil, nil, nil)
	g.Expect(q.Dequeue(t.Context()).Error).To(Succeed())
	g.Expect(d.GetLatestUpstreamError()).To(Succeed())
	desiredErr := errors.New("desired upstream update rejected")
	d.SetLatestUpstreamError(desiredErr)
	cs.finishInitialConfig(info, d, conn, nil, businessErr, nil)
	g.Expect(q.Dequeue(t.Context()).Error).To(MatchError(ContainSubstring(businessErr.Error())))
	cs.finishInitialConfig(info, d, conn, nil, nil, nil)
	g.Expect(q.Dequeue(t.Context()).Error).To(MatchError(desiredErr))
	g.Expect(d.GetLatestUpstreamError()).To(MatchError(desiredErr))
}

func TestSubscribe_BroadcasterDoneWithoutTimeoutReturnsAborted(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	metricsRec := &recordingConfigPushMetrics{}

	closedDone := make(chan struct{})
	close(closedDone)

	broadcaster := &broadcastfakes.BroadcasterMock{
		SubscribeFunc: func() broadcast.SubscriberChannels {
			return broadcast.SubscriberChannels{
				ID:         "sub-canceled",
				ListenCh:   make(chan broadcast.NginxAgentMessage),
				ResponseCh: make(chan struct{}),
				Done:       closedDone,
			}
		},
		CancelSubscriptionFunc: func(string) {},
	}
	cs, _ := newDefaultSubscribeDeployment(t, broadcaster, metricsRec, nil)
	statusQueue := cs.statusQueue

	ctx, cancel := createGrpcContextWithCancel(t)
	defer cancel()
	mockServer := newMockSubscribeServer(ctx)

	errCh := make(chan error, 1)
	go func() {
		errCh <- cs.Subscribe(mockServer)
	}()

	acknowledgeInitialConfig(t, mockServer, statusQueue)

	var subErr error
	g.Eventually(errCh, 3*time.Second).Should(Receive(&subErr))
	g.Expect(grpcStatus.Code(subErr)).To(Equal(codes.Aborted))
	_, timeouts, _ := metricsRec.snapshot()
	g.Expect(timeouts).To(BeEmpty())
}

func TestApplyInitialNGINXPlusActions_AckTimeout(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	connTracker := agentgrpcfakes.ConnectionsTrackerMock{}
	statusQueue := status.NewQueue()
	retryScheduler := &recordingRetryScheduler{}
	metricsRec := &recordingConfigPushMetrics{}
	store := NewDeploymentStore(&connTracker)
	cs := newCommandService(
		logr.Discard(),
		fake.NewFakeClient(),
		store,
		&connTracker,
		statusQueue,
		retryScheduler,
		nil,
		metricsRec,
	)
	cs.configAckTimeout = 100 * time.Millisecond

	deployment := store.StoreWithBroadcaster(
		types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
		nil,
		"gateway",
	)
	deployment.SetNGINXPlusActions([]*pb.NGINXPlusAction{{
		Action: &pb.NGINXPlusAction_UpdateHttpUpstreamServers{},
	}})
	conn := &agentgrpc.Connection{
		ParentName: types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
		ParentType: nginxTypes.DeploymentType,
		InstanceID: "nginx-id",
		PodName:    "nginx-pod",
	}
	grpcInfo := &grpcContext.GrpcInfo{
		UUID:        "pod-uuid",
		SANamespace: "test",
		SAName:      "nginx-deployment",
	}

	// Never send a response so waitForInitialConfigApply hits timeoutCtx deadline.
	msgCh := make(chan *pb.DataPlaneResponse)
	errCh := make(chan error)
	msgr := &messengerfakes.MessengerMock{
		SendFunc:     func(context.Context, *pb.ManagementPlaneRequest) error { return nil },
		MessagesFunc: func() <-chan *pb.DataPlaneResponse { return msgCh },
		ErrorsFunc:   func() <-chan error { return errCh },
	}

	_, connErr := cs.applyInitialNGINXPlusActions(
		t.Context(), grpcInfo, deployment, conn, msgr, time.Now().Add(cs.initialConfigTimeout),
	)
	g.Expect(grpcStatus.Code(connErr)).To(Equal(codes.DeadlineExceeded))
	g.Expect(deployment.GetConfigurationStatus()).To(HaveOccurred())
	g.Expect(retryScheduler.snapshot()).To(HaveLen(1))
	_, timeouts, _ := metricsRec.snapshot()
	g.Expect(timeouts).To(Equal([]string{configPushPhaseInitial}))
}

func TestSubscribe_BroadcastSendTimeout(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	retryScheduler := &recordingRetryScheduler{}
	metricsRec := &recordingConfigPushMetrics{}

	listenCh := make(chan broadcast.NginxAgentMessage, 2)
	responseCh := make(chan struct{}, 1)
	broadcaster := &broadcastfakes.BroadcasterMock{
		SubscribeFunc: func() broadcast.SubscriberChannels {
			return broadcast.SubscriberChannels{
				ID:         "sub-send-timeout",
				ListenCh:   listenCh,
				ResponseCh: responseCh,
				Done:       make(chan struct{}),
			}
		},
		CancelSubscriptionFunc: func(string) {},
	}
	cs, deployment := newDefaultSubscribeDeployment(t, broadcaster, metricsRec, retryScheduler)
	cs.configAckTimeout = 500 * time.Millisecond
	statusQueue := cs.statusQueue

	ctx, cancel := createGrpcContextWithCancel(t)
	defer cancel()
	mockServer := newMockSubscribeServer(ctx)

	errCh := make(chan error, 1)
	go func() {
		errCh <- cs.Subscribe(mockServer)
	}()

	// Complete initial config sync.
	acknowledgeInitialConfig(t, mockServer, statusQueue)

	// Fill sendChan so handleSend blocks inside mockServer.Send on msg1, then ack msg1
	// with an empty correlation ID so Subscribe advances to msg2 while handleSend is still
	// stuck in mockServer.Send; msgr.Send(sendCtx, req2) must then hit sendCtx deadline.
	mockServer.sendChan <- &pb.ManagementPlaneRequest{}
	listenCh <- broadcast.NginxAgentMessage{
		ConfigVersion: "v2",
		Type:          broadcast.ConfigApplyRequest,
	}
	mockServer.recvChan <- &pb.DataPlaneResponse{
		CommandResponse: &pb.CommandResponse{Status: pb.CommandResponse_COMMAND_STATUS_OK},
	}
	// Wait for Subscribe to signal ResponseCh for msg1 before queuing msg2.
	g.Eventually(responseCh, 3*time.Second).Should(Receive())

	listenCh <- broadcast.NginxAgentMessage{
		ConfigVersion: "v3",
		Type:          broadcast.ConfigApplyRequest,
	}

	var subErr error
	g.Eventually(errCh, 3*time.Second).Should(Receive(&subErr))
	g.Expect(grpcStatus.Code(subErr)).To(Equal(codes.DeadlineExceeded))
	g.Expect(deployment.GetConfigurationStatus()).To(HaveOccurred())
	g.Expect(mockServer.sendChan).To(HaveLen(1))
	_, timeouts, _ := metricsRec.snapshot()
	g.Expect(timeouts).To(Equal([]string{configPushPhaseBroadcast}))
}

func TestSetInitialConfig_ConnectionKeyScopedClearPodPushTimeout(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	connTracker := agentgrpcfakes.ConnectionsTrackerMock{}
	fakeClient, err := createFakeK8sClient(getDefaultResources()...)
	g.Expect(err).ToNot(HaveOccurred())

	store := NewDeploymentStore(&connTracker)
	retryScheduler := &recordingRetryScheduler{}
	cs := newCommandService(
		logr.Discard(),
		fakeClient,
		store,
		&connTracker,
		status.NewQueue(),
		retryScheduler,
		nil,
		nil,
	)

	deployment := store.StoreWithBroadcaster(
		types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
		nil,
		"gateway",
	)
	deployment.SetFiles([]File{{
		Meta:     &pb.FileMeta{Name: "nginx.conf", Hash: "12345"},
		Contents: []byte("file contents"),
	}}, nil, []v1.VolumeMount{}, nil)
	deployment.SetImageVersion("nginx:v1.0.0")

	conn := &agentgrpc.Connection{
		ParentName: types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
		ParentType: nginxTypes.DeploymentType,
		InstanceID: "nginx-id",
		PodName:    "nginx-pod",
	}

	grpcInfoA := &grpcContext.GrpcInfo{
		UUID:        "pod-a",
		SANamespace: "test",
		SAName:      "nginx-deployment",
	}
	grpcInfoB := &grpcContext.GrpcInfo{
		UUID:        "pod-b",
		SANamespace: "test",
		SAName:      "nginx-deployment",
	}

	timeoutErr := errors.New("pod-a timed out")
	deployment.RecordPodPushTimeout(grpcInfoA.ConnectionKey(), timeoutErr)

	newOKMessenger := func() *messengerfakes.MessengerMock {
		msgCh := make(chan *pb.DataPlaneResponse, 1)
		errCh := make(chan error)
		return &messengerfakes.MessengerMock{
			SendFunc: func(_ context.Context, req *pb.ManagementPlaneRequest) error {
				msgCh <- &pb.DataPlaneResponse{
					MessageMeta:     &pb.MessageMeta{CorrelationId: req.GetMessageMeta().GetCorrelationId()},
					CommandResponse: &pb.CommandResponse{Status: pb.CommandResponse_COMMAND_STATUS_OK},
				}
				return nil
			},
			MessagesFunc: func() <-chan *pb.DataPlaneResponse { return msgCh },
			ErrorsFunc:   func() <-chan error { return errCh },
		}
	}

	// Pod B completing initial config cleanly must not clear Pod A's ConnectionKey timeout.
	g.Expect(cs.setInitialConfig(t.Context(), grpcInfoB, deployment, conn, newOKMessenger(), "nginx:v1.0.0")).To(Succeed())
	g.Expect(deployment.GetConfigurationStatus()).To(MatchError(timeoutErr))

	// An acknowledged replay of cached upstream actions does not acknowledge the failed desired update.
	deployment.SetNGINXPlusActions([]*pb.NGINXPlusAction{{
		Action: &pb.NGINXPlusAction_UpdateHttpUpstreamServers{
			UpdateHttpUpstreamServers: &pb.UpdateHTTPUpstreamServers{HttpUpstreamName: "cached"},
		},
	}})
	deployment.SetLatestUpstreamError(timeoutErr)
	msg := newOKMessenger()
	g.Expect(cs.setInitialConfig(t.Context(), grpcInfoA, deployment, conn, msg, "nginx:v1.0.0")).To(Succeed())
	g.Expect(msg.SendCalls()).To(HaveLen(2))
	g.Expect(deployment.GetConfigurationStatus()).To(MatchError(timeoutErr))
	g.Expect(retryScheduler.snapshot()).To(BeEmpty())

	deployment.SetLatestUpstreamError(nil)

	// Pod A completing initial config cleanly must clear its own ConnectionKey timeout.
	g.Expect(cs.setInitialConfig(t.Context(), grpcInfoA, deployment, conn, newOKMessenger(), "nginx:v1.0.0")).To(Succeed())
	g.Expect(deployment.GetConfigurationStatus()).ToNot(HaveOccurred())
	g.Expect(retryScheduler.snapshot()).To(Equal([]retryCall{{deployment: conn.ParentName}}))
}

func TestApplyInitialNGINXPlusActions_BusinessErrorThenStallTreatedAsAckTimeout(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	connTracker := agentgrpcfakes.ConnectionsTrackerMock{}
	statusQueue := status.NewQueue()
	retryScheduler := &recordingRetryScheduler{}
	metricsRec := &recordingConfigPushMetrics{}
	store := NewDeploymentStore(&connTracker)
	cs := newCommandService(
		logr.Discard(),
		fake.NewFakeClient(),
		store,
		&connTracker,
		statusQueue,
		retryScheduler,
		nil,
		metricsRec,
	)
	// Inject a short poll interval so the retry has ample time to start before the deadline.
	cs.initialUpstreamPollInterval = 10 * time.Millisecond
	cs.configAckTimeout = 500 * time.Millisecond

	deployment := store.StoreWithBroadcaster(
		types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
		nil,
		"gateway",
	)
	// Configure two actions so we also verify the loop stops immediately on stall
	// instead of continuing to hold FileLock.RLock across subsequent actions.
	deployment.SetNGINXPlusActions([]*pb.NGINXPlusAction{
		{Action: &pb.NGINXPlusAction_UpdateHttpUpstreamServers{}},
		{Action: &pb.NGINXPlusAction_UpdateHttpUpstreamServers{}},
	})
	conn := &agentgrpc.Connection{
		ParentName: types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
		ParentType: nginxTypes.DeploymentType,
		InstanceID: "nginx-id",
		PodName:    "nginx-pod",
	}
	grpcInfo := &grpcContext.GrpcInfo{
		UUID:        "pod-uuid",
		SANamespace: "test",
		SAName:      "nginx-deployment",
	}

	msgCh := make(chan *pb.DataPlaneResponse, 4)
	errCh := make(chan error)
	sendCalls := 0
	msgr := &messengerfakes.MessengerMock{
		SendFunc: func(_ context.Context, req *pb.ManagementPlaneRequest) error {
			sendCalls++
			if sendCalls == 1 {
				// First attempt returns a business error; subsequent retry stalls without response.
				msgCh <- &pb.DataPlaneResponse{
					MessageMeta: &pb.MessageMeta{CorrelationId: req.GetMessageMeta().GetCorrelationId()},
					CommandResponse: &pb.CommandResponse{
						Status:  pb.CommandResponse_COMMAND_STATUS_ERROR,
						Message: "upstream update failed",
						Error:   "nginx not ready",
					},
				}
			}
			return nil
		},
		MessagesFunc: func() <-chan *pb.DataPlaneResponse { return msgCh },
		ErrorsFunc:   func() <-chan error { return errCh },
	}

	_, connErr := cs.applyInitialNGINXPlusActions(
		t.Context(), grpcInfo, deployment, conn, msgr, time.Now().Add(cs.initialConfigTimeout),
	)
	g.Expect(grpcStatus.Code(connErr)).To(Equal(codes.DeadlineExceeded))
	// Must have stopped after the stalled retry of action 1 without sending action 2.
	g.Expect(sendCalls).To(Equal(2))
	g.Expect(deployment.GetConfigurationStatus()).To(HaveOccurred())
	g.Expect(retryScheduler.snapshot()).To(HaveLen(1))
	_, timeouts, _ := metricsRec.snapshot()
	g.Expect(timeouts).To(Equal([]string{configPushPhaseInitial}))
}

// slowInitialConfigReader exercises an API operation that exceeds an agent
// acknowledgment deadline but completes within the API validation timeout.
type slowInitialConfigReader struct {
	client.Reader
	delay time.Duration
}

func (r slowInitialConfigReader) Get(
	ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption,
) error {
	timer := time.NewTimer(r.delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return r.Reader.Get(ctx, key, obj, opts...)
	}
}

func TestSubscribe_ImageValidationHasOwnDeadline(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	b := broadcast.NewDeploymentBroadcaster(t.Context())
	metrics := &recordingConfigPushMetrics{}
	retry := &recordingRetryScheduler{}
	cs, deployment := newDefaultSubscribeDeployment(t, b, metrics, retry)
	cs.configAckTimeout = 500 * time.Millisecond
	cs.k8sReader = slowInitialConfigReader{Reader: cs.k8sReader, delay: 750 * time.Millisecond}

	ctx, cancel := createGrpcContextWithCancel(t)
	defer cancel()
	server := newMockSubscribeServer(ctx)
	defer close(server.recvChan)
	done := make(chan error, 1)
	go func() { done <- cs.Subscribe(server) }()
	acknowledgeInitialConfig(t, server, cs.statusQueue)
	g.Expect(deployment.GetConfigurationStatus()).To(Succeed())
	durations, timeouts, _ := metrics.snapshot()
	g.Expect(durations).To(HaveLen(1))
	g.Expect(timeouts).To(BeEmpty())
	cancel()
	g.Eventually(done, 3*time.Second).Should(Receive(HaveOccurred()))
}

func TestSetInitialConfig_PhaseAllowsSeveralSuccessfulAcknowledgments(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	cs, deployment := newDefaultSubscribeDeployment(t, &broadcastfakes.BroadcasterMock{}, nil, nil)
	cs.configAckTimeout = time.Second
	deployment.SetNGINXPlusActions([]*pb.NGINXPlusAction{
		{Action: &pb.NGINXPlusAction_UpdateHttpUpstreamServers{}},
		{Action: &pb.NGINXPlusAction_UpdateHttpUpstreamServers{}},
	})
	info := &grpcContext.GrpcInfo{UUID: "pod", SANamespace: "test", SAName: "nginx-deployment"}
	conn := &agentgrpc.Connection{
		ParentName: types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
		ParentType: nginxTypes.DeploymentType, InstanceID: "nginx-id", PodName: "nginx-pod",
	}
	msgCh := make(chan *pb.DataPlaneResponse, 1)
	msgr := &messengerfakes.MessengerMock{
		SendFunc: func(ctx context.Context, req *pb.ManagementPlaneRequest) error {
			timer := time.NewTimer(600 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
				msgCh <- &pb.DataPlaneResponse{
					MessageMeta:     &pb.MessageMeta{CorrelationId: req.GetMessageMeta().GetCorrelationId()},
					CommandResponse: &pb.CommandResponse{Status: pb.CommandResponse_COMMAND_STATUS_OK},
				}
				return nil
			}
		},
		MessagesFunc: func() <-chan *pb.DataPlaneResponse { return msgCh },
		ErrorsFunc:   func() <-chan error { return nil },
	}
	deployment.FileLock.RLock()
	defer deployment.FileLock.RUnlock()
	g.Expect(cs.setInitialConfig(t.Context(), info, deployment, conn, msgr, "nginx:v1.0.0")).To(Succeed())
	g.Expect(msgr.SendCalls()).To(HaveLen(3))
	g.Expect(deployment.GetConfigurationStatus()).ToNot(HaveOccurred())
}

// The command service owns the only acknowledgment deadline. A stalled
// listener must not hold the deployment lock or prevent another listener
// from receiving subsequent configuration pushes.
func TestSubscribe_StalledPodDoesNotBlockHealthyPod(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	b := broadcast.NewDeploymentBroadcaster(t.Context())
	metrics := &recordingConfigPushMetrics{}
	retry := &recordingRetryScheduler{}
	cs, d := newDefaultSubscribeDeployment(t, b, metrics, retry)
	cs.configAckTimeout = time.Second

	start := func(uuid string) (*mockSubscribeServer, <-chan error) {
		ctx, cancel := context.WithCancel(t.Context())
		info := grpcContext.GrpcInfo{UUID: uuid, SANamespace: "test", SAName: "nginx-deployment"}
		server := newMockSubscribeServer(grpcContext.NewGrpcContext(ctx, info))
		t.Cleanup(func() {
			cancel()
			close(server.recvChan)
		})
		done := make(chan error, 1)
		go func() { done <- cs.Subscribe(server) }()
		acknowledgeInitialConfig(t, server, cs.statusQueue)
		return server, done
	}
	healthy, healthyDone := start("healthy")
	stalled, stalledDone := start("stalled")

	push := func(version string) <-chan bool {
		result := make(chan bool, 1)
		go func() {
			d.FileLock.Lock()
			defer d.FileLock.Unlock()
			result <- d.SendConfig(broadcast.NginxAgentMessage{Type: broadcast.ConfigApplyRequest, ConfigVersion: version})
		}()
		return result
	}
	ack := func(server *mockSubscribeServer) {
		var req *pb.ManagementPlaneRequest
		g.Eventually(server.sendChan, 3*time.Second).Should(Receive(&req))
		server.recvChan <- &pb.DataPlaneResponse{
			MessageMeta:     &pb.MessageMeta{CorrelationId: req.GetMessageMeta().GetCorrelationId()},
			CommandResponse: &pb.CommandResponse{Status: pb.CommandResponse_COMMAND_STATUS_OK},
		}
	}
	first := push("v2")
	ack(healthy)
	g.Eventually(stalled.sendChan, 3*time.Second).Should(Receive())
	var subErr error
	g.Eventually(stalledDone, 3*time.Second).Should(Receive(&subErr))
	g.Expect(grpcStatus.Code(subErr)).To(Equal(codes.DeadlineExceeded))
	g.Eventually(first, 3*time.Second).Should(Receive(BeTrue()))
	g.Expect(d.GetConfigurationStatus()).To(HaveOccurred())
	g.Expect(retry.snapshot()[len(retry.snapshot())-1].configErr).To(HaveOccurred())
	g.Eventually(d.FileLock.TryLock).Should(BeTrue())
	d.FileLock.Unlock()

	second := push("v3")
	ack(healthy)
	g.Eventually(second, 3*time.Second).Should(Receive(BeTrue()))
	g.Expect(d.GetConfigurationStatus()).ToNot(HaveOccurred())
	g.Consistently(healthyDone, 100*time.Millisecond).ShouldNot(Receive())
	g.Eventually(func() []string { _, _, phases := metrics.snapshot(); return phases }).Should(Equal(
		[]string{configPushPhaseInitial, configPushPhaseInitial, configPushPhaseBroadcast, configPushPhaseBroadcast},
	))
	_, timeouts, _ := metrics.snapshot()
	g.Expect(timeouts).To(Equal([]string{configPushPhaseBroadcast}))
}

// A connection that acknowledged every request it received remains available
// when the initial replay budget ends. The normal retry must re-send cached
// upstream actions, not mistake equality with the cache for completed replay.
func TestSubscribe_PhaseBudgetDefersCachedActionsToNormalRetry(t *testing.T) {
	t.Parallel()
	t.Run("replay succeeds", func(t *testing.T) {
		t.Parallel()
		testSubscribeDeferredReplay(t, false)
	})
	t.Run("config recovers but upstream rejects", func(t *testing.T) {
		t.Parallel()
		testSubscribeDeferredReplay(t, true)
	})
}

func testSubscribeDeferredReplay(t *testing.T, businessError bool) {
	t.Helper()
	g := NewWithT(t)
	b := broadcast.NewDeploymentBroadcaster(t.Context())
	metrics := &recordingConfigPushMetrics{}
	retry := &recordingRetryScheduler{}
	cs, d := newDefaultSubscribeDeployment(t, b, metrics, retry)
	cs.configAckTimeout = 2 * time.Second
	cs.initialConfigTimeout = 500 * time.Millisecond

	conf := dataplane.Configuration{
		Upstreams: []dataplane.Upstream{{Name: "one"}, {Name: "two"}},
	}
	var actions []*pb.NGINXPlusAction
	for _, upstream := range conf.Upstreams {
		actions = append(actions, &pb.NGINXPlusAction{
			Action: &pb.NGINXPlusAction_UpdateHttpUpstreamServers{
				UpdateHttpUpstreamServers: buildHTTPUpstreamServers(upstream),
			},
		})
	}
	d.SetNGINXPlusActions(actions)

	ctx, cancel := createGrpcContextWithCancel(t)
	defer cancel()
	server := newMockSubscribeServer(ctx)
	defer close(server.recvChan)
	subDone := make(chan error, 1)
	go func() { subDone <- cs.Subscribe(server) }()
	var req *pb.ManagementPlaneRequest
	g.Eventually(server.sendChan, 4*time.Second).Should(Receive(&req))
	g.Expect(req.GetConfigApplyRequest()).ToNot(BeNil())
	ack := func(req *pb.ManagementPlaneRequest) {
		server.recvChan <- &pb.DataPlaneResponse{
			MessageMeta:     &pb.MessageMeta{CorrelationId: req.GetMessageMeta().GetCorrelationId()},
			CommandResponse: &pb.CommandResponse{Status: pb.CommandResponse_COMMAND_STATUS_OK},
		}
	}
	ack(req)
	g.Eventually(server.sendChan, 4*time.Second).Should(Receive(&req))
	action := req.GetActionRequest().GetNginxPlusAction().GetUpdateHttpUpstreamServers()
	g.Expect(action.GetHttpUpstreamName()).To(Equal("one"))
	// Let the overall budget elapse while the current request still has ample
	// time to acknowledge. It must not be classified as a stalled connection.
	time.Sleep(750 * time.Millisecond)
	ack(req)
	queueCtx, stopQueue := context.WithTimeout(t.Context(), 3*time.Second)
	defer stopQueue()
	result := cs.statusQueue.Dequeue(queueCtx)
	g.Expect(result).ToNot(BeNil())
	g.Expect(result.Error).To(HaveOccurred())
	g.Expect(d.GetLatestUpstreamError()).To(HaveOccurred())
	g.Expect(retry.snapshot()).To(HaveLen(1))
	g.Expect(retry.snapshot()[0].configErr).To(HaveOccurred())
	g.Consistently(subDone, 100*time.Millisecond).ShouldNot(Receive())

	// Exercise the real updater, the same path used after ConfigRetryEvent.
	// The action list still equals the cache, but both must now be broadcast
	// and acknowledged before the upstream error is cleared.
	updater := &NginxUpdaterImpl{plus: true, retryTimeout: 2 * time.Second, logger: logr.Discard()}
	if businessError {
		updater.retryTimeout = 200 * time.Millisecond
	}
	retryDone := make(chan struct{})
	go func() {
		d.FileLock.Lock()
		defer d.FileLock.Unlock()
		if businessError {
			updater.UpdateConfig(d, []File{{
				Meta:     &pb.FileMeta{Name: "nginx.conf", Hash: "new-config"},
				Contents: []byte("new config"),
			}}, nil, nil, nil)
		}
		updater.UpdateUpstreamServers(d, conf)
		close(retryDone)
	}()
	if businessError {
		g.Eventually(server.sendChan, 4*time.Second).Should(Receive(&req))
		g.Expect(req.GetConfigApplyRequest()).ToNot(BeNil())
		ack(req)
	}
	for _, name := range []string{"one", "two"} {
		g.Eventually(server.sendChan, 4*time.Second).Should(Receive(&req))
		action := req.GetActionRequest().GetNginxPlusAction().GetUpdateHttpUpstreamServers()
		g.Expect(action.GetHttpUpstreamName()).To(Equal(name))
		if businessError {
			server.recvChan <- &pb.DataPlaneResponse{
				MessageMeta: &pb.MessageMeta{CorrelationId: req.GetMessageMeta().GetCorrelationId()},
				CommandResponse: &pb.CommandResponse{
					Status: pb.CommandResponse_COMMAND_STATUS_ERROR,
					Error:  "upstream rejected",
				},
			}
		} else {
			ack(req)
		}
	}
	g.Eventually(retryDone, 4*time.Second).Should(BeClosed())
	if businessError {
		// The handler must see a successful configuration and the real
		// upstream business response, not an unfinished replay/ACK timeout.
		g.Expect(d.GetLatestConfigError()).ToNot(HaveOccurred())
		g.Expect(d.GetLatestUpstreamError()).To(MatchError(ContainSubstring("upstream rejected")))
		g.Expect(errors.Is(d.GetLatestUpstreamError(), errInitialConfigDeadline)).To(BeFalse())
		_, timeouts, _ := metrics.snapshot()
		g.Expect(timeouts).To(BeEmpty())
		return
	}
	g.Expect(d.GetLatestUpstreamError()).ToNot(HaveOccurred())
	g.Expect(d.GetConfigurationStatus()).ToNot(HaveOccurred())
	g.Expect(actionsEqual(d.GetNGINXPlusActions(), actions)).To(BeTrue())

	// With all actions now acknowledged, an identical update is again a no-op.
	noChangeDone := make(chan struct{})
	go func() {
		d.FileLock.Lock()
		defer d.FileLock.Unlock()
		updater.UpdateUpstreamServers(d, conf)
		close(noChangeDone)
	}()
	g.Eventually(noChangeDone).Should(BeClosed())
	g.Expect(server.sendChan).To(BeEmpty())
	g.Consistently(subDone, 100*time.Millisecond).ShouldNot(Receive())
	_, timeouts, _ := metrics.snapshot()
	g.Expect(timeouts).To(BeEmpty())
}

func TestFinishInitialConfig_DeferredReplayPreservesOtherErrors(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	d := newDeployment(nil, "gateway")
	otherConfigErr := errors.New("another pod failed to apply its config")
	otherUpstreamErr := errors.New("previous desired upstream update failed")
	otherTimeout := errors.New("another pod timed out")
	d.SetPodErrorStatus("other", otherConfigErr)
	d.SetLatestUpstreamError(otherUpstreamErr)
	d.RecordPodPushTimeout("timed-out", otherTimeout)
	retry := &recordingRetryScheduler{}
	cs := newCommandService(logr.Discard(), fake.NewFakeClient(), nil, nil, status.NewQueue(), retry, nil, nil)
	info := &grpcContext.GrpcInfo{UUID: "deferred", SANamespace: "test", SAName: "gateway"}
	conn := &agentgrpc.Connection{ParentName: types.NamespacedName{Namespace: "test", Name: "gateway"}}

	cs.finishInitialConfig(info, d, conn, nil, nil, errInitialConfigDeadline)
	g.Expect(errors.Is(d.GetConfigurationStatus(), otherConfigErr)).To(BeTrue())
	g.Expect(errors.Is(d.GetConfigurationStatus(), otherTimeout)).To(BeTrue())
	g.Expect(errors.Is(d.GetConfigurationStatus(), errInitialConfigDeadline)).To(BeFalse())
	g.Expect(errors.Is(d.GetLatestUpstreamError(), otherUpstreamErr)).To(BeTrue())
	g.Expect(errors.Is(d.GetLatestUpstreamError(), errInitialConfigDeadline)).To(BeTrue())
	g.Expect(retry.snapshot()).To(HaveLen(1))

	// Another healthy reconnect must not cancel the pending upstream replay.
	healthy := &grpcContext.GrpcInfo{UUID: "healthy", SANamespace: "test", SAName: "gateway"}
	cs.finishInitialConfig(healthy, d, conn, nil, nil, nil)
	g.Expect(retry.snapshot()).To(HaveLen(1))
	g.Expect(errors.Is(d.GetLatestUpstreamError(), errInitialConfigDeadline)).To(BeTrue())
}

// The last retry can be sent near the end of the polling budget but still
// acknowledge within its own per-request deadline.
func TestApplyInitialNGINXPlusActions_LastRetryHasOwnAckTimeout(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	metrics := &recordingConfigPushMetrics{}
	cs, deployment := newDefaultSubscribeDeployment(t, &broadcastfakes.BroadcasterMock{}, metrics, nil)
	cs.configAckTimeout = 600 * time.Millisecond
	cs.initialUpstreamPollInterval = 400 * time.Millisecond
	deployment.SetNGINXPlusActions([]*pb.NGINXPlusAction{{
		Action: &pb.NGINXPlusAction_UpdateHttpUpstreamServers{},
	}})
	info := &grpcContext.GrpcInfo{UUID: "pod", SANamespace: "test", SAName: "nginx-deployment"}
	conn := &agentgrpc.Connection{
		ParentName: types.NamespacedName{Namespace: "test", Name: "nginx-deployment"},
		ParentType: nginxTypes.DeploymentType, InstanceID: "nginx-id", PodName: "nginx-pod",
	}

	responses := make(chan *pb.DataPlaneResponse, 2)
	attempts := 0
	msgr := &messengerfakes.MessengerMock{
		SendFunc: func(_ context.Context, req *pb.ManagementPlaneRequest) error {
			attempts++
			response := &pb.DataPlaneResponse{
				MessageMeta:     &pb.MessageMeta{CorrelationId: req.GetMessageMeta().GetCorrelationId()},
				CommandResponse: &pb.CommandResponse{Status: pb.CommandResponse_COMMAND_STATUS_OK},
			}
			if attempts == 1 {
				response.CommandResponse.Status = pb.CommandResponse_COMMAND_STATUS_ERROR
				response.CommandResponse.Error = "nginx not ready"
				responses <- response
			} else {
				go func() {
					timer := time.NewTimer(350 * time.Millisecond)
					defer timer.Stop()
					select {
					case <-t.Context().Done():
					case <-timer.C:
						responses <- response
					}
				}()
			}
			return nil
		},
		MessagesFunc: func() <-chan *pb.DataPlaneResponse { return responses },
		ErrorsFunc:   func() <-chan error { return nil },
	}
	errs, connErr := cs.applyInitialNGINXPlusActions(
		t.Context(), info, deployment, conn, msgr, time.Now().Add(5*time.Second),
	)
	g.Expect(connErr).ToNot(HaveOccurred())
	g.Expect(errs).To(BeEmpty())
	g.Expect(attempts).To(Equal(2))
	_, timeouts, _ := metrics.snapshot()
	g.Expect(timeouts).To(BeEmpty())
}

// Observe the departing pod status at the exact point cancellation releases
// a blocked publisher, rather than relying on which goroutine runs first.
type observingCancelBroadcaster struct {
	broadcast.Broadcaster
	beforeCancel func()
}

func (b *observingCancelBroadcaster) CancelSubscription(id string) {
	b.beforeCancel()
	b.Broadcaster.CancelSubscription(id)
}

func TestSubscribe_OrdinaryDisconnectDoesNotScheduleConfigRetry(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	b := &observingCancelBroadcaster{Broadcaster: broadcast.NewDeploymentBroadcaster(t.Context())}
	cs, d := newDefaultSubscribeDeployment(t, b, nil, &recordingRetryScheduler{})
	cs.configAckTimeout = 3 * time.Second
	departingStatus := make(chan error, 1)
	b.beforeCancel = func() { departingStatus <- d.GetConfigurationStatus() }

	ctx, cancel := createGrpcContextWithCancel(t)
	defer cancel()
	server := newMockSubscribeServer(ctx)
	subDone := make(chan error, 1)
	go func() { subDone <- cs.Subscribe(server) }()
	acknowledgeInitialConfig(t, server, cs.statusQueue)

	updater := &NginxUpdaterImpl{logger: logr.Discard()}
	pushDone := make(chan bool, 1)
	go func() {
		d.FileLock.Lock()
		defer d.FileLock.Unlock()
		pushDone <- updater.UpdateConfig(d, []File{{
			Meta:     &pb.FileMeta{Name: "nginx.conf", Hash: "new-config"},
			Contents: []byte("new config"),
		}}, nil, nil, nil)
	}()
	g.Eventually(server.sendChan, 3*time.Second).Should(Receive())
	close(server.recvChan)
	g.Eventually(departingStatus).Should(Receive(BeNil()))
	g.Eventually(pushDone).Should(Receive(BeFalse()))
	g.Eventually(subDone).Should(Receive(HaveOccurred()))
	g.Expect(d.GetLatestConfigError()).ToNot(HaveOccurred())
	g.Expect(d.appliedConfigVersion).To(BeEmpty())
}

// Cancellation is not an agent acknowledgment. The publisher must unblock
// without recording a successful config apply or erasing a previous timeout.
func TestSubscribe_DisconnectDoesNotAcknowledgePendingConfig(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		code codes.Code
	}{
		{"cancel", codes.Canceled},
		{"TLS reset", codes.Unavailable},
		{"stream EOF", codes.Aborted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			b := broadcast.NewDeploymentBroadcaster(t.Context())
			cs, d := newDefaultSubscribeDeployment(t, b, nil, nil)
			cs.configAckTimeout = 3 * time.Second
			resetCh := make(chan struct{})
			cs.resetConnChan = resetCh
			ctx, cancel := createGrpcContextWithCancel(t)
			defer cancel()
			server := newMockSubscribeServer(ctx)
			if tc.name != "stream EOF" {
				defer close(server.recvChan)
			}

			subDone := make(chan error, 1)
			go func() { subDone <- cs.Subscribe(server) }()
			acknowledgeInitialConfig(t, server, cs.statusQueue)

			priorTimeout := errors.New("previous pod timed out")
			d.RecordPodPushTimeout("previous", priorTimeout)
			updater := &NginxUpdaterImpl{logger: logr.Discard()}
			pushDone := make(chan bool, 1)
			go func() {
				d.FileLock.Lock()
				defer d.FileLock.Unlock()
				pushDone <- updater.UpdateConfig(d, []File{{
					Meta:     &pb.FileMeta{Name: "nginx.conf", Hash: "new-config"},
					Contents: []byte("new config"),
				}}, nil, nil, nil)
			}()
			g.Eventually(server.sendChan, 3*time.Second).Should(Receive())
			g.Consistently(pushDone, 50*time.Millisecond).ShouldNot(Receive())

			switch tc.name {
			case "cancel":
				cancel()
			case "TLS reset":
				close(resetCh)
			case "stream EOF":
				close(server.recvChan)
			}
			var subErr error
			g.Eventually(subDone, 3*time.Second).Should(Receive(&subErr))
			g.Expect(grpcStatus.Code(subErr)).To(Equal(tc.code))
			g.Eventually(pushDone, 3*time.Second).Should(Receive(BeFalse()))
			g.Expect(errors.Is(d.GetConfigurationStatus(), priorTimeout)).To(BeTrue())
			g.Expect(d.appliedConfigVersion).To(BeEmpty())
		})
	}
}

// A queue item from a later healthy pod must not hide another pod's
// incomplete initial replay while the desired upstream retry remains pending.
func TestFinishInitialConfig_HealthyReconnectKeepsDeferredStatus(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	d := newDeployment(nil, "gateway")
	q := status.NewQueue()
	retry := &recordingRetryScheduler{}
	cs := newCommandService(logr.Discard(), nil, nil, nil, q, retry, nil, nil)
	conn := &agentgrpc.Connection{ParentName: types.NamespacedName{Namespace: "test", Name: "gateway"}}
	one := &grpcContext.GrpcInfo{UUID: "replay-deferred", SANamespace: "test", SAName: "gateway"}
	two := &grpcContext.GrpcInfo{UUID: "healthy-reconnect", SANamespace: "test", SAName: "gateway"}

	cs.finishInitialConfig(one, d, conn, nil, nil, errInitialConfigDeadline)
	first := q.Dequeue(t.Context())
	g.Expect(first).ToNot(BeNil())
	g.Expect(errors.Is(first.Error, errInitialConfigDeadline)).To(BeTrue())
	g.Expect(d.GetLatestConfigError()).ToNot(HaveOccurred())

	cs.finishInitialConfig(two, d, conn, nil, nil, nil)
	second := q.Dequeue(t.Context())
	g.Expect(second).ToNot(BeNil())
	g.Expect(errors.Is(second.Error, errInitialConfigDeadline)).To(BeTrue())
	g.Expect(errors.Is(d.GetLatestUpstreamError(), errInitialConfigDeadline)).To(BeTrue())
	g.Expect(retry.snapshot()).To(HaveLen(1))
}

func TestWaitForInitialConfigApply_ExpiredDeadlineRejectsReadyAck(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	cs := newCommandService(logr.Discard(), nil, nil, nil, nil, nil, nil, nil)
	for range 64 {
		// Construct both ready select arms without relying on real timers.
		ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		msgCh := make(chan *pb.DataPlaneResponse, 1)
		msgCh <- &pb.DataPlaneResponse{
			MessageMeta:     &pb.MessageMeta{CorrelationId: "current"},
			CommandResponse: &pb.CommandResponse{Status: pb.CommandResponse_COMMAND_STATUS_OK},
		}
		msgr := &messengerfakes.MessengerMock{
			MessagesFunc: func() <-chan *pb.DataPlaneResponse { return msgCh },
			ErrorsFunc:   func() <-chan error { return nil },
		}
		applyErr, connErr := cs.waitForInitialConfigApply(ctx, msgr, "current")
		cancel()
		g.Expect(applyErr).ToNot(HaveOccurred())
		g.Expect(grpcStatus.Code(connErr)).To(Equal(codes.DeadlineExceeded))
	}
}

// blockedInitialImageReader lets a writer progress while a pod image lookup
// is in flight, without relying on real API latency.
type blockedInitialImageReader struct {
	client.Reader
	started chan struct{}
	release chan struct{}
}

func (r blockedInitialImageReader) Get(
	ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption,
) error {
	err := r.Reader.Get(ctx, key, obj, opts...)
	close(r.started)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-r.release:
		return err
	}
}

func TestSubscribe_InitialImageLookupDoesNotHoldFileLock(t *testing.T) {
	t.Parallel()

	for _, upgrade := range []bool{false, true} {
		name := "latest configuration"
		if upgrade {
			name = "rolling upgrade rejects old image"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			cs, d := newDefaultSubscribeDeployment(t, broadcast.NewDeploymentBroadcaster(t.Context()), nil, nil)
			started, release := make(chan struct{}), make(chan struct{})
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			defer unblock()
			cs.k8sReader = blockedInitialImageReader{Reader: cs.k8sReader, started: started, release: release}

			ctx, cancel := createGrpcContextWithCancel(t)
			defer cancel()
			server := newMockSubscribeServer(ctx)
			defer close(server.recvChan)
			done := make(chan error, 1)
			go func() { done <- cs.Subscribe(server) }()

			g.Eventually(started, 5*time.Second).Should(BeClosed())
			writerDone := make(chan struct{})
			go func() {
				defer close(writerDone)
				if upgrade {
					d.SetImageVersion("nginx:v2.0.0")
					return
				}
				d.FileLock.Lock()
				defer d.FileLock.Unlock()
				d.SetFiles([]File{{
					Meta:     &pb.FileMeta{Name: "nginx.conf", Hash: "updated-during-lookup"},
					Contents: []byte("updated config"),
				}}, nil, nil, nil)
			}()
			g.Eventually(writerDone, 2*time.Second).Should(BeClosed(), "a Kubernetes image lookup must not hold FileLock")
			unblock()
			if upgrade {
				var subErr error
				g.Eventually(done, 3*time.Second).Should(Receive(&subErr))
				g.Expect(grpcStatus.Code(subErr)).To(Equal(codes.FailedPrecondition))
				g.Expect(subErr).To(MatchError(ContainSubstring("nginx image version mismatch")))
				g.Expect(server.sendChan).To(BeEmpty())
				return
			}

			ensureFileWasSent(g, server, &pb.File{FileMeta: &pb.FileMeta{
				Name: "nginx.conf", Hash: "updated-during-lookup",
			}})
			server.recvChan <- &pb.DataPlaneResponse{CommandResponse: &pb.CommandResponse{
				Status: pb.CommandResponse_COMMAND_STATUS_OK,
			}}
			statusCtx, stop := context.WithTimeout(ctx, 3*time.Second)
			defer stop()
			g.Expect(cs.statusQueue.Dequeue(statusCtx)).ToNot(BeNil())
			cancel()
			g.Eventually(done, 3*time.Second).Should(Receive(HaveOccurred()))
		})
	}
}

func TestSubscribe_ZeroSubscribersRetainsTimeoutUntilReconnect(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	retry := &recordingRetryScheduler{}
	cs, d := newDefaultSubscribeDeployment(t, broadcast.NewDeploymentBroadcaster(t.Context()), nil, retry)
	cs.configAckTimeout = 500 * time.Millisecond

	start := func() (*mockSubscribeServer, <-chan error, context.CancelFunc) {
		ctx, cancel := createGrpcContextWithCancel(t)
		server := newMockSubscribeServer(ctx)
		done := make(chan error, 1)
		go func() { done <- cs.Subscribe(server) }()
		return server, done, cancel
	}
	first, done, cancel := start()
	defer cancel()
	defer close(first.recvChan)
	acknowledgeInitialConfig(t, first, cs.statusQueue)

	updater := &NginxUpdaterImpl{logger: logr.Discard()}
	update := func() bool {
		d.FileLock.Lock()
		defer d.FileLock.Unlock()
		return updater.UpdateConfig(d, []File{{
			Meta:     &pb.FileMeta{Name: "nginx.conf", Hash: "new-config"},
			Contents: []byte("new config"),
		}}, nil, nil, nil)
	}
	pushed := make(chan bool, 1)
	go func() { pushed <- update() }()
	g.Eventually(first.sendChan, 3*time.Second).Should(Receive())
	// The sole connection times out, so no agent can confirm delivery.
	g.Eventually(done, 3*time.Second).Should(Receive(HaveOccurred()))
	g.Eventually(pushed, 3*time.Second).Should(Receive(BeFalse()))
	statusCtx, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	timeoutStatus := cs.statusQueue.Dequeue(statusCtx)
	g.Expect(timeoutStatus).ToNot(BeNil())
	g.Expect(timeoutStatus.Error).To(HaveOccurred())

	// The retry path with zero subscribers must not record a successful apply
	// or discard evidence of a missed configuration. A scaled-down Gateway is
	// indistinguishable from a temporarily disconnected post-timeout Gateway here.
	for range 2 {
		g.Expect(update()).To(BeFalse())
		g.Expect(d.GetLatestConfigError()).To(MatchError(ContainSubstring("timed out")))
		g.Expect(d.GetConfigurationStatus()).To(MatchError(ContainSubstring("timed out")))
	}
	g.Expect(d.appliedConfigVersion).To(BeEmpty())
	calls := retry.snapshot()
	g.Expect(calls[len(calls)-1].configErr).To(HaveOccurred())

	second, secondDone, secondCancel := start()
	defer secondCancel()
	defer close(second.recvChan)
	ensureFileWasSent(g, second, &pb.File{FileMeta: &pb.FileMeta{Name: "nginx.conf", Hash: "new-config"}})
	second.recvChan <- &pb.DataPlaneResponse{CommandResponse: &pb.CommandResponse{
		Status: pb.CommandResponse_COMMAND_STATUS_OK,
	}}
	recovered := cs.statusQueue.Dequeue(statusCtx)
	g.Expect(recovered).ToNot(BeNil())
	g.Expect(recovered.Error).To(Succeed())
	// Wait for the initial subscription's retry reconciliation as well as status.
	d.FileLock.Lock()
	calls = retry.snapshot()
	d.FileLock.Unlock()
	g.Expect(d.GetConfigurationStatus()).To(Succeed())
	g.Expect(d.GetLatestConfigError()).To(Succeed())
	g.Expect(calls[len(calls)-1].configErr).To(Succeed())
	secondCancel()
	g.Eventually(secondDone, 3*time.Second).Should(Receive(HaveOccurred()))
}

type apiSendErrorServer struct {
	*mockSubscribeServer
}

func (s *apiSendErrorServer) Send(msg *pb.ManagementPlaneRequest) error {
	if msg.GetActionRequest() != nil {
		return errors.New("stream send failed")
	}
	return s.mockSubscribeServer.Send(msg)
}

func TestSubscribe_PlusTransportFailureReplaysDesiredActionsOnReconnect(t *testing.T) {
	t.Parallel()
	for _, sendFails := range []bool{false, true} {
		name := "connection EOF"
		if sendFails {
			name = "stream send error"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			b := &observingCancelBroadcaster{Broadcaster: broadcast.NewDeploymentBroadcaster(t.Context())}
			retry := &recordingRetryScheduler{}
			cs, d := newDefaultSubscribeDeployment(t, b, nil, retry)
			cs.configAckTimeout = 3 * time.Second
			statusAtCancel := make(chan error, 2)
			b.beforeCancel = func() { statusAtCancel <- d.GetConfigurationStatus() }
			ctx, cancel := createGrpcContextWithCancel(t)
			defer cancel()
			first := newMockSubscribeServer(ctx)
			if sendFails {
				defer close(first.recvChan)
			}
			done := make(chan error, 1)
			go func() {
				if sendFails {
					done <- cs.Subscribe(&apiSendErrorServer{first})
				} else {
					done <- cs.Subscribe(first)
				}
			}()
			acknowledgeInitialConfig(t, first, cs.statusQueue)
			u := &NginxUpdaterImpl{plus: true, retryTimeout: time.Second, logger: logr.Discard()}
			desired := dataplane.Configuration{Upstreams: []dataplane.Upstream{{Name: "desired"}}}
			updateDone := make(chan struct{})
			go func() {
				d.FileLock.Lock()
				defer d.FileLock.Unlock()
				u.UpdateUpstreamServers(d, desired)
				close(updateDone)
			}()
			if !sendFails {
				g.Eventually(first.sendChan, 3*time.Second).Should(Receive())
				close(first.recvChan)
			}
			g.Eventually(statusAtCancel, 3*time.Second).Should(Receive(BeNil()))
			g.Eventually(done, 3*time.Second).Should(Receive(HaveOccurred()))
			g.Eventually(updateDone, 3*time.Second).Should(BeClosed())
			g.Expect(d.GetConfigurationStatus()).To(Succeed())
			g.Expect(d.GetLatestConfigError()).To(Succeed())
			g.Expect(d.GetLatestUpstreamError()).To(Succeed())
			g.Expect(d.GetNGINXPlusActions()).To(HaveLen(1))
			cancel()

			newCtx, newCancel := createGrpcContextWithCancel(t)
			defer newCancel()
			second := newMockSubscribeServer(newCtx)
			defer close(second.recvChan)
			secondDone := make(chan error, 1)
			go func() { secondDone <- cs.Subscribe(second) }()
			var req *pb.ManagementPlaneRequest
			g.Eventually(second.sendChan, 3*time.Second).Should(Receive(&req))
			g.Expect(req.GetConfigApplyRequest()).ToNot(BeNil())
			second.recvChan <- &pb.DataPlaneResponse{
				MessageMeta:     &pb.MessageMeta{CorrelationId: req.GetMessageMeta().GetCorrelationId()},
				CommandResponse: &pb.CommandResponse{Status: pb.CommandResponse_COMMAND_STATUS_OK},
			}
			g.Eventually(second.sendChan, 3*time.Second).Should(Receive(&req))
			g.Expect(req.GetActionRequest().GetNginxPlusAction().GetUpdateHttpUpstreamServers().
				GetHttpUpstreamName()).To(Equal("desired"))
			second.recvChan <- &pb.DataPlaneResponse{
				MessageMeta:     &pb.MessageMeta{CorrelationId: req.GetMessageMeta().GetCorrelationId()},
				CommandResponse: &pb.CommandResponse{Status: pb.CommandResponse_COMMAND_STATUS_OK},
			}
			statusCtx, stop := context.WithTimeout(newCtx, 3*time.Second)
			defer stop()
			result := cs.statusQueue.Dequeue(statusCtx)
			g.Expect(result).ToNot(BeNil())
			g.Expect(result.Error).To(Succeed())
			newCancel()
			g.Eventually(secondDone, 3*time.Second).Should(Receive(HaveOccurred()))
		})
	}
}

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
