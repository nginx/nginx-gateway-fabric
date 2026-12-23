package agent

import (
	"context"
	"testing"
	"time"

	"github.com/go-logr/logr"
	pb "github.com/nginx/agent/v3/api/grpc/mpi/v1"
	. "github.com/onsi/gomega"
	"google.golang.org/grpc/codes"
	grpcStatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	agentgrpc "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc"
	grpcContext "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc/context"
	agentgrpcfakes "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc/grpcfakes"
	nginxTypes "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/types"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/status"
)

// These tests check that agent connections are isolated by the agent's authenticated ServiceAccount: an
// agent that sends the uuid of another agent's connection gets none of that connection's state, and
// cannot change or remove it.

const (
	sharedUUID       = "agent-uuid"
	agentAInstanceID = "agent-a-nginx-id"
	agentAFile       = "/etc/nginx/conf.d/agent-a.conf"
)

var (
	agentAParent   = types.NamespacedName{Namespace: "ns-a", Name: "gateway-a-nginx"}
	agentBParent   = types.NamespacedName{Namespace: "ns-b", Name: "gateway-b-nginx"}
	agentAFileMeta = &pb.FileMeta{Name: agentAFile, Hash: "agent-a-hash", Size: int64(len(agentAContents))}
	agentAContents = []byte("agent a contents")
)

func identityContext(ctx context.Context, sa types.NamespacedName) context.Context {
	return grpcContext.NewGrpcContext(ctx, grpcContext.GrpcInfo{
		UUID:        sharedUUID,
		SANamespace: sa.Namespace,
		SAName:      sa.Name,
	})
}

func createConnectionRequestFor(owner types.NamespacedName, instanceID string) *pb.CreateConnectionRequest {
	return &pb.CreateConnectionRequest{
		Resource: &pb.Resource{
			Instances: []*pb.Instance{
				{
					InstanceMeta: &pb.InstanceMeta{
						InstanceId:   instanceID,
						InstanceType: pb.InstanceMeta_INSTANCE_TYPE_NGINX,
					},
				},
				{
					InstanceMeta: &pb.InstanceMeta{InstanceType: pb.InstanceMeta_INSTANCE_TYPE_AGENT},
					InstanceConfig: &pb.InstanceConfig{
						Config: &pb.InstanceConfig_AgentConfig{
							AgentConfig: &pb.AgentConfig{
								Labels: []*structpb.Struct{
									{
										Fields: map[string]*structpb.Value{
											nginxTypes.AgentOwnerNameLabel: structpb.NewStringValue(
												owner.Namespace + "_" + owner.Name,
											),
											nginxTypes.AgentOwnerTypeLabel: structpb.NewStringValue(nginxTypes.DeploymentType),
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}

type identityFixture struct {
	connTracker agentgrpc.ConnectionsTracker
	cs          *commandService
	fs          *fileService
	agentADep   *Deployment
}

// newIdentityFixture connects agent A and stores the files of its deployment.
func newIdentityFixture(t *testing.T, g *WithT) identityFixture {
	t.Helper()

	connTracker := agentgrpc.NewConnectionsTracker()
	store := NewDeploymentStore(connTracker)
	cs := newCommandService(logr.Discard(), fake.NewFakeClient(), store, connTracker, status.NewQueue(), nil, nil, nil)
	fs := newFileService(logr.Discard(), store, connTracker)

	agentADep := store.LoadOrStore(t.Context(), agentAParent, "gateway-a")
	agentADep.configApplyFiles = []File{{Meta: agentAFileMeta, Contents: agentAContents}}
	agentADep.latestFileNames = []string{agentAFile}

	_, err := cs.CreateConnection(
		identityContext(t.Context(), agentAParent),
		createConnectionRequestFor(agentAParent, agentAInstanceID),
	)
	g.Expect(err).ToNot(HaveOccurred())

	return identityFixture{connTracker: connTracker, cs: cs, fs: fs, agentADep: agentADep}
}

// agentAFileContents reads agent A's file as agent A.
func (f identityFixture) agentAFileContents(ctx context.Context) ([]byte, error) {
	resp, err := f.fs.GetFile(identityContext(ctx, agentAParent), &pb.GetFileRequest{FileMeta: agentAFileMeta})
	return resp.GetContents().GetContents(), err
}

func TestAgentIdentity_AgentCanReadOwnFiles(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	f := newIdentityFixture(t, g)

	contents, err := f.agentAFileContents(t.Context())
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(contents).To(Equal(agentAContents))
}

func TestAgentIdentity_OtherIdentityWithSameUUIDCannotGetFile(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	f := newIdentityFixture(t, g)

	resp, err := f.fs.GetFile(
		identityContext(t.Context(), agentBParent),
		&pb.GetFileRequest{FileMeta: agentAFileMeta},
	)

	g.Expect(err).To(HaveOccurred())
	g.Expect(resp.GetContents().GetContents()).To(BeEmpty())
}

func TestAgentIdentity_OtherIdentityWithSameUUIDCannotGetFileStream(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	f := newIdentityFixture(t, g)

	server := newMockServerStreamingServer(identityContext(t.Context(), agentBParent))
	err := f.fs.GetFileStream(
		&pb.GetFileRequest{FileMeta: agentAFileMeta, MessageMeta: &pb.MessageMeta{CorrelationId: "c"}},
		server,
	)

	g.Expect(err).To(HaveOccurred())
	g.Expect(server.sentChunks).To(BeEmpty())
}

func TestAgentIdentity_OtherIdentityWithSameUUIDCannotUpdateOverview(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	f := newIdentityFixture(t, g)

	_, err := f.fs.UpdateOverview(
		identityContext(t.Context(), agentBParent),
		&pb.UpdateOverviewRequest{
			Overview: &pb.FileOverview{Files: []*pb.File{{FileMeta: &pb.FileMeta{Name: "/etc/nginx/other.conf"}}}},
		},
	)

	g.Expect(err).To(HaveOccurred())
	g.Expect(f.agentADep.latestFileNames).To(Equal([]string{agentAFile}))
}

func TestAgentIdentity_OtherIdentityWithSameUUIDCannotChangeInstanceID(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	f := newIdentityFixture(t, g)

	_, err := f.cs.UpdateDataPlaneStatus(
		identityContext(t.Context(), agentBParent),
		&pb.UpdateDataPlaneStatusRequest{
			Resource: &pb.Resource{
				Instances: []*pb.Instance{
					{
						InstanceMeta: &pb.InstanceMeta{
							InstanceId:   "agent-b-nginx-id",
							InstanceType: pb.InstanceMeta_INSTANCE_TYPE_NGINX,
						},
					},
				},
			},
		},
	)
	g.Expect(err).ToNot(HaveOccurred())

	// Agent A's connection still works and still has its own instance ID.
	contents, err := f.agentAFileContents(t.Context())
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(contents).To(Equal(agentAContents))

	f.cs.connectionTimeout = 1100 * time.Millisecond
	ctx, cancel := context.WithCancel(identityContext(t.Context(), agentAParent))
	defer cancel()
	conn, _, _, err := f.cs.waitForConnection(ctx, grpcInfoFrom(ctx, g))
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(conn.InstanceID).To(Equal(agentAInstanceID))
}

func TestAgentIdentity_OtherIdentityWithSameUUIDCannotSubscribeOrRemoveConnection(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	f := newIdentityFixture(t, g)
	f.cs.connectionTimeout = 1100 * time.Millisecond

	ctx, cancel := context.WithCancel(identityContext(t.Context(), agentBParent))
	defer cancel()
	server := newMockSubscribeServer(ctx)

	errCh := make(chan error, 1)
	go func() { errCh <- f.cs.Subscribe(server) }()

	// Agent B does not find agent A's connection, so it is not sent any files.
	var subscribeErr error
	g.Eventually(errCh).WithTimeout(5 * time.Second).Should(Receive(&subscribeErr))
	g.Expect(subscribeErr).To(MatchError(ContainSubstring("timed out waiting for agent to register nginx")))
	g.Expect(server.sendChan).To(BeEmpty())

	// Agent B's subscription ending does not remove agent A's connection.
	contents, err := f.agentAFileContents(t.Context())
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(contents).To(Equal(agentAContents))
}

func TestAgentIdentity_SameUUIDDifferentIdentitiesAreIsolated(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	f := newIdentityFixture(t, g)

	// Agent B registers its own connection with the same uuid.
	_, err := f.cs.CreateConnection(
		identityContext(t.Context(), agentBParent),
		createConnectionRequestFor(agentBParent, "agent-b-nginx-id"),
	)
	g.Expect(err).ToNot(HaveOccurred())

	// That neither replaces agent A's connection nor gives agent B agent A's files.
	contents, err := f.agentAFileContents(t.Context())
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(contents).To(Equal(agentAContents))

	_, err = f.fs.GetFile(identityContext(t.Context(), agentBParent), &pb.GetFileRequest{FileMeta: agentAFileMeta})
	g.Expect(grpcStatus.Code(err)).To(Equal(codes.Internal), "agent B deployment is not in the store")
}

// TestAgentIdentity_FileServiceRejectsConnectionOfOtherIdentity checks that the file service does not serve
// the files of a connection that belongs to a different ServiceAccount.
func TestAgentIdentity_FileServiceRejectsConnectionOfOtherIdentity(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	connTracker := &agentgrpcfakes.ConnectionsTrackerMock{
		GetConnectionFunc: func(string) agentgrpc.Connection {
			return agentgrpc.Connection{InstanceID: agentAInstanceID, ParentName: agentAParent}
		},
	}
	store := NewDeploymentStore(connTracker)
	dep := store.LoadOrStore(t.Context(), agentAParent, "gateway-a")
	dep.configApplyFiles = []File{{Meta: agentAFileMeta, Contents: agentAContents}}
	fs := newFileService(logr.Discard(), store, connTracker)

	ctx := identityContext(t.Context(), agentBParent)

	resp, err := fs.GetFile(ctx, &pb.GetFileRequest{FileMeta: agentAFileMeta})
	g.Expect(grpcStatus.Code(err)).To(Equal(codes.PermissionDenied))
	g.Expect(resp).To(BeNil())

	_, err = fs.UpdateOverview(ctx, &pb.UpdateOverviewRequest{})
	g.Expect(grpcStatus.Code(err)).To(Equal(codes.PermissionDenied))
}

func grpcInfoFrom(ctx context.Context, g *WithT) grpcContext.GrpcInfo {
	info, ok := grpcContext.FromContext(ctx)
	g.Expect(ok).To(BeTrue())
	return info
}

// TestAgentIdentity_SubscribeRejectsConnectionOfOtherIdentity checks that Subscribe does not use a connection
// that belongs to a different ServiceAccount.
func TestAgentIdentity_SubscribeRejectsConnectionOfOtherIdentity(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	connTracker := &agentgrpcfakes.ConnectionsTrackerMock{
		GetConnectionFunc: func(string) agentgrpc.Connection {
			return agentgrpc.Connection{InstanceID: agentAInstanceID, ParentName: agentAParent}
		},
		GenerationFunc:       func(string) uint64 { return 1 },
		RemoveConnectionFunc: func(string, uint64) {},
	}
	store := NewDeploymentStore(connTracker)
	store.LoadOrStore(t.Context(), agentAParent, "gateway-a")
	cs := newCommandService(logr.Discard(), fake.NewFakeClient(), store, connTracker, status.NewQueue(), nil, nil, nil)

	ctx, cancel := context.WithCancel(identityContext(t.Context(), agentBParent))
	defer cancel()
	server := newMockSubscribeServer(ctx)

	errCh := make(chan error, 1)
	go func() { errCh <- cs.Subscribe(server) }()

	var err error
	g.Eventually(errCh).WithTimeout(5 * time.Second).Should(Receive(&err))
	g.Expect(grpcStatus.Code(err)).To(Equal(codes.PermissionDenied))
	g.Expect(server.sendChan).To(BeEmpty())
}

// TestAgentIdentity_ReplicasOfOneGatewayStaySeparate checks that replicas of the same data plane, which share
// a ServiceAccount but have their own uuids, keep their own connections.
func TestAgentIdentity_ReplicasOfOneGatewayStaySeparate(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	connTracker := agentgrpc.NewConnectionsTracker()
	store := NewDeploymentStore(connTracker)
	cs := newCommandService(logr.Discard(), fake.NewFakeClient(), store, connTracker, status.NewQueue(), nil, nil, nil)

	replica := func(uuid string) grpcContext.GrpcInfo {
		return grpcContext.GrpcInfo{UUID: uuid, SANamespace: agentAParent.Namespace, SAName: agentAParent.Name}
	}
	first, second := replica("replica-1"), replica("replica-2")

	for _, info := range []grpcContext.GrpcInfo{first, second} {
		_, err := cs.CreateConnection(
			grpcContext.NewGrpcContext(t.Context(), info),
			createConnectionRequestFor(agentAParent, info.UUID+"-nginx"),
		)
		g.Expect(err).ToNot(HaveOccurred())
	}

	connTracker.RemoveConnection(first.ConnectionKey(), connTracker.Generation(first.ConnectionKey()))

	g.Expect(connTracker.GetConnection(first.ConnectionKey()).InstanceID).To(BeEmpty())
	g.Expect(connTracker.GetConnection(second.ConnectionKey()).InstanceID).To(Equal("replica-2-nginx"))
}
