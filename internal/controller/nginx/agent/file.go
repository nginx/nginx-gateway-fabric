package agent

import (
	"bytes"
	"context"
	"errors"
	"math"

	"github.com/go-logr/logr"
	pb "github.com/nginx/agent/v3/api/grpc/mpi/v1"
	"github.com/nginx/agent/v3/pkg/files"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	agentgrpc "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc"
	grpcContext "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc/context"
)

const defaultChunkSize uint32 = 2097152 // 2MB

// File is an nginx configuration file that the nginx agent gets from the control plane
// after a ConfigApplyRequest or ContentUpdateRequest.
type File struct {
	Meta     *pb.FileMeta
	Contents []byte
}

// fileService handles file management between the control plane and the agent.
type fileService struct {
	pb.FileServiceServer
	nginxDeployments     *DeploymentStore
	connTracker          agentgrpc.ConnectionsTracker
	logger               logr.Logger
	topologyAwareRouting bool
}

func newFileService(
	logger logr.Logger,
	depStore *DeploymentStore,
	connTracker agentgrpc.ConnectionsTracker,
) *fileService {
	return &fileService{
		logger:           logger,
		nginxDeployments: depStore,
		connTracker:      connTracker,
	}
}

func (fs *fileService) Register(server *grpc.Server) {
	pb.RegisterFileServiceServer(server, fs)
}

// GetFile is called by the agent when it needs to download a file for a ConfigApplyRequest.
// The deployment object used to get the files is already LOCKED when this function is called,
// before the ConfigApply transaction is started.
func (fs *fileService) GetFile(
	ctx context.Context,
	req *pb.GetFileRequest,
) (*pb.GetFileResponse, error) {
	grpcInfo, ok := grpcContext.FromContext(ctx)
	if !ok {
		return nil, agentgrpc.ErrStatusInvalidConnection
	}

	if req.GetFileMeta() == nil {
		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}

	contents, err := fs.getFileContents(req, grpcInfo)
	if err != nil {
		return nil, err
	}

	return &pb.GetFileResponse{
		Contents: &pb.FileContents{
			Contents: contents,
		},
	}, nil
}

// GetFileStream is called by the agent when it needs to download a file in chunks for a ConfigApplyRequest.
// The deployment object used to get the files is already LOCKED when this function is called,
// before the ConfigApply transaction is started.
func (fs *fileService) GetFileStream(
	req *pb.GetFileRequest,
	server grpc.ServerStreamingServer[pb.FileDataChunk],
) error {
	grpcInfo, ok := grpcContext.FromContext(server.Context())
	if !ok {
		return agentgrpc.ErrStatusInvalidConnection
	}

	if req.GetFileMeta() == nil || req.GetMessageMeta() == nil {
		return status.Error(codes.InvalidArgument, "invalid request")
	}

	contents, err := fs.getFileContents(req, grpcInfo)
	if err != nil {
		return err
	}

	size := req.GetFileMeta().GetSize()
	if size < 0 {
		return status.Error(codes.InvalidArgument, "file size cannot be negative")
	}

	if size != int64(len(contents)) {
		return status.Error(codes.InvalidArgument, "file size does not match content length")
	}

	var sizeUint32 uint32
	if size > math.MaxUint32 {
		return status.Error(codes.InvalidArgument, "file size is too large and cannot be converted to uint32")
	}
	sizeUint32 = uint32(size)
	hash := req.GetFileMeta().GetHash()

	fs.logger.V(1).Info(
		"Sending chunked file to agent",
		"file", req.GetFileMeta().GetName(),
		"correlation_id", req.GetMessageMeta().GetCorrelationId(),
	)

	if err := files.SendChunkedFile(
		req.GetMessageMeta(),
		pb.FileDataChunk_Header{
			Header: &pb.FileDataChunkHeader{
				ChunkSize: defaultChunkSize,
				Chunks:    calculateChunks(sizeUint32, defaultChunkSize),
				FileMeta: &pb.FileMeta{
					Name:        req.GetFileMeta().GetName(),
					Hash:        hash,
					Permissions: req.GetFileMeta().GetPermissions(),
					Size:        size,
				},
			},
		},
		bytes.NewReader(contents),
		server,
	); err != nil {
		return status.Error(codes.Aborted, err.Error())
	}

	return nil
}

func (fs *fileService) getFileContents(req *pb.GetFileRequest, grpcInfo grpcContext.GrpcInfo) ([]byte, error) {
	deployment, err := fs.getDeploymentForAgent(grpcInfo)
	if err != nil {
		return nil, err
	}

	filename := req.GetFileMeta().GetName()
	var contents []byte
	var fileFoundHash string
	var found bool

	if fs.topologyAwareRouting {
		conn := fs.connTracker.GetConnection(grpcInfo.ConnectionKey())
		contents, fileFoundHash, found = deployment.GetVariantFile(
			conn.NodeName,
			conn.Zone,
			filename,
			req.GetFileMeta().GetHash(),
		)
	} else {
		contents, fileFoundHash, found = deployment.GetFile(filename, req.GetFileMeta().GetHash())
	}

	if !found {
		fs.logger.V(1).Info(
			"Error getting file for agent",
			"file", filename,
			"correlation_id", req.GetMessageMeta().GetCorrelationId(),
		)
		if fileFoundHash != "" {
			fs.logger.V(1).Info(
				"File found had wrong hash",
				"hash_wanted", req.GetFileMeta().GetHash(),
				"hash_found", fileFoundHash,
				"correlation_id", req.GetMessageMeta().GetCorrelationId(),
			)
		}
		return nil, status.Errorf(codes.NotFound, "file not found")
	}

	fs.logger.V(1).Info(
		"Getting file for agent",
		"file", filename,
		"file_hash", fileFoundHash,
		"correlation_id", req.GetMessageMeta().GetCorrelationId(),
	)

	return contents, nil
}

// getDeploymentForAgent returns the nginx Deployment or DaemonSet that the calling agent belongs to.
//
// The connection is looked up under a key scoped to the agent's authenticated ServiceAccount. The
// deployment is only returned if the agent authenticated as the ServiceAccount of that deployment, the
// same check CreateConnection applies to the owner an agent reports.
func (fs *fileService) getDeploymentForAgent(grpcInfo grpcContext.GrpcInfo) (*Deployment, error) {
	conn := fs.connTracker.GetConnection(grpcInfo.ConnectionKey())
	if conn.InstanceID == "" {
		return nil, status.Errorf(codes.Internal, "connection not found")
	}

	if !grpcInfo.IsAuthenticatedAs(conn.ParentName) {
		fs.logger.Error(
			errors.New("connection owner does not match authenticated identity"),
			"Agent connection does not belong to the authenticated ServiceAccount",
			"authenticatedServiceAccount", grpcInfo.SANamespace+"/"+grpcInfo.SAName,
			"connectionParentName", conn.ParentName.String(),
			"uuid", grpcInfo.UUID,
		)
		return nil, status.Errorf(codes.PermissionDenied, "connection does not belong to the authenticated identity")
	}

	deployment := fs.nginxDeployments.Get(conn.ParentName)
	if deployment == nil {
		return nil, status.Errorf(codes.Internal, "deployment not found in store")
	}

	return deployment, nil
}

func calculateChunks(fileSize uint32, chunkSize uint32) uint32 {
	remainder, divide := fileSize%chunkSize, fileSize/chunkSize
	if remainder > 0 {
		return divide + 1
	}
	// if fileSize is divisible by chunkSize without remainder
	// then we don't need the extra chunk for the remainder
	return divide
}

// GetOverview gets the overview of files for a particular configuration version of an instance.
// At the moment it doesn't appear to be used by the agent.
func (*fileService) GetOverview(context.Context, *pb.GetOverviewRequest) (*pb.GetOverviewResponse, error) {
	return &pb.GetOverviewResponse{}, nil
}

// UpdateOverview is called by agent on startup and whenever any files change on the instance.
// Since directly changing nginx configuration on the instance is not supported, NGF will send back an empty response.
// However, we do use this call to gather the list of referenced files in the nginx configuration in order to
// mark user mounted files as unmanaged so the agent does not attempt to modify them.
func (fs *fileService) UpdateOverview(
	ctx context.Context,
	req *pb.UpdateOverviewRequest,
) (*pb.UpdateOverviewResponse, error) {
	grpcInfo, ok := grpcContext.FromContext(ctx)
	if !ok {
		return &pb.UpdateOverviewResponse{}, agentgrpc.ErrStatusInvalidConnection
	}

	deployment, err := fs.getDeploymentForAgent(grpcInfo)
	if err != nil {
		return &pb.UpdateOverviewResponse{}, err
	}

	requestFiles := req.GetOverview().GetFiles()

	fileNames := make([]string, 0, len(requestFiles))
	for _, f := range requestFiles {
		fileNames = append(fileNames, f.GetFileMeta().GetName())
	}

	deployment.FileLock.Lock()
	deployment.latestFileNames = fileNames
	deployment.FileLock.Unlock()

	return &pb.UpdateOverviewResponse{}, nil
}

// UpdateFile is called by agent whenever any files change on the instance.
// Since directly changing nginx configuration on the instance is not supported, this is a no-op for NGF.
func (*fileService) UpdateFile(context.Context, *pb.UpdateFileRequest) (*pb.UpdateFileResponse, error) {
	return &pb.UpdateFileResponse{}, nil
}

// UpdateFileStream is called by agent whenever any files change on the instance.
// Since directly changing nginx configuration on the instance is not supported, this is a no-op for NGF.
func (*fileService) UpdateFileStream(grpc.ClientStreamingServer[pb.FileDataChunk, pb.UpdateFileResponse]) error {
	return nil
}
