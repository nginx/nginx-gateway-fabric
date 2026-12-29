package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-logr/logr"
	"github.com/google/uuid"
	pb "github.com/nginx/agent/v3/api/grpc/mpi/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	grpcStatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/broadcast"
	agentgrpc "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc"
	grpcContext "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc/context"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc/messenger"
	nginxTypes "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/types"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/status"
)

const (
	connectionWaitTimeout = 30 * time.Second
	nginxContainerName    = "nginx"
	// upstreamWorkerCount is the number of goroutines that send NGINX Plus API
	// actions concurrently during the initial upstream sync in setInitialConfig.
	// 10 balances latency reduction against gRPC stream contention on the single
	// agent connection.
	upstreamWorkerCount = 10
)

//go:generate go tool moq -skip-ensure -pkg agentfakes -out agentfakes/fake_config_retry_scheduler.go . ConfigRetryScheduler

// ConfigRetryScheduler schedules retries for failed NGINX configuration applies.
type ConfigRetryScheduler interface {
	Reconcile(deployment types.NamespacedName, configErr error)
}

// commandService handles the connection and subscription to the data plane agent.
type commandService struct {
	pb.CommandServiceServer
	nginxDeployments      *DeploymentStore
	statusQueue           *status.Queue
	resetConnChan         <-chan struct{}
	connTracker           agentgrpc.ConnectionsTracker
	k8sReader             client.Reader
	configRetry           ConfigRetryScheduler
	logger                logr.Logger
	connectionTimeout     time.Duration
	upstreamRetryInterval time.Duration
	upstreamRetryTimeout  time.Duration
}

func newCommandService(
	logger logr.Logger,
	reader client.Reader,
	depStore *DeploymentStore,
	connTracker agentgrpc.ConnectionsTracker,
	statusQueue *status.Queue,
	configRetry ConfigRetryScheduler,
	resetConnChan <-chan struct{},
) *commandService {
	return &commandService{
		connectionTimeout:     connectionWaitTimeout,
		upstreamRetryInterval: 500 * time.Millisecond,
		upstreamRetryTimeout:  30 * time.Second,
		k8sReader:             reader,
		logger:                logger,
		connTracker:           connTracker,
		nginxDeployments:      depStore,
		statusQueue:           statusQueue,
		configRetry:           configRetry,
		resetConnChan:         resetConnChan,
	}
}

func (cs *commandService) Register(server *grpc.Server) {
	pb.RegisterCommandServiceServer(server, cs)
}

// CreateConnection registers a data plane agent with the control plane.
// The nginx InstanceID could be empty if the agent hasn't discovered its nginx instance yet.
// Once discovered, the agent will send an UpdateDataPlaneStatus request with the nginx InstanceID set.
func (cs *commandService) CreateConnection(
	ctx context.Context,
	req *pb.CreateConnectionRequest,
) (*pb.CreateConnectionResponse, error) {
	if req == nil {
		return nil, errors.New("empty connection request")
	}

	grpcInfo, ok := grpcContext.FromContext(ctx)
	if !ok {
		return nil, agentgrpc.ErrStatusInvalidConnection
	}

	resource := req.GetResource()
	podName := grpcInfo.PodName
	if podName == "" {
		podName = resource.GetContainerInfo().GetHostname()
	}
	cs.logger.Info(
		"Creating connection for nginx pod",
		"podName", podName,
		"correlationId", req.GetMessageMeta().GetCorrelationId(),
	)

	name, depType := getAgentDeploymentNameAndType(resource.GetInstances())
	if name == (types.NamespacedName{}) || depType == "" {
		err := errors.New("agent labels missing")
		response := &pb.CreateConnectionResponse{
			Response: &pb.CommandResponse{
				Status:  pb.CommandResponse_COMMAND_STATUS_ERROR,
				Message: "error getting pod owner",
				Error:   err.Error(),
			},
		}
		cs.logger.Error(
			err, "Error getting pod owner",
			"correlationId", req.GetMessageMeta().GetCorrelationId(),
		)
		return response, grpcStatus.Errorf(codes.InvalidArgument, "error getting pod owner: %s", err.Error())
	}

	if name.Namespace != grpcInfo.SANamespace || name.Name != grpcInfo.SAName {
		err := errors.New("claimed owner does not match authenticated identity")
		response := &pb.CreateConnectionResponse{
			Response: &pb.CommandResponse{
				Status:  pb.CommandResponse_COMMAND_STATUS_ERROR,
				Message: "error getting pod owner",
				Error:   err.Error(),
			},
		}
		cs.logger.Error(
			err, "Agent claimed an owner identity that does not match its authenticated ServiceAccount",
			"authenticatedServiceAccount", fmt.Sprintf("%s/%s", grpcInfo.SANamespace, grpcInfo.SAName),
			"claimedOwner", name.String(),
			"correlationId", req.GetMessageMeta().GetCorrelationId(),
		)
		return response, grpcStatus.Errorf(codes.PermissionDenied, "error getting pod owner: %s", err.Error())
	}

	conn := agentgrpc.Connection{
		ParentName: name,
		ParentType: depType,
		InstanceID: getNginxInstanceID(resource.GetInstances()),
		PodName:    podName,
	}
	cs.connTracker.Track(grpcInfo.ConnectionKey(), conn)

	return &pb.CreateConnectionResponse{
		Response: &pb.CommandResponse{
			Status: pb.CommandResponse_COMMAND_STATUS_OK,
		},
	}, nil
}

// Subscribe is a decoupled communication mechanism between the data plane agent and control plane.
// The series of events are as follows:
// - Wait for the agent to register its nginx instance with the control plane.
// - Grab the most recent deployment configuration for itself, and attempt to apply it.
// - Subscribe to any future updates from the NginxUpdater and start a loop to listen for those updates.
// If any connection or unrecoverable errors occur, return and agent should re-establish a subscription.
// If errors occur with applying the config, log and put those errors into the status queue to be written
// to the Gateway status.
//
//nolint:gocyclo // could be room for improvement here
func (cs *commandService) Subscribe(in pb.CommandService_SubscribeServer) error {
	ctx := in.Context()

	grpcInfo, ok := grpcContext.FromContext(ctx)
	if !ok {
		return agentgrpc.ErrStatusInvalidConnection
	}

	// generation guards RemoveConnection against evicting a live connection if the agent reconnects with the same
	// connection key.
	var generation uint64
	defer func() {
		cs.connTracker.RemoveConnection(grpcInfo.ConnectionKey(), generation)
	}()

	// wait for the agent to report itself and nginx
	conn, deployment, connGeneration, err := cs.waitForConnection(ctx, grpcInfo)
	generation = connGeneration
	if err != nil {
		cs.logger.Error(
			err, "Error waiting for connection",
			"uuid", grpcInfo.UUID,
		)
		return err
	}
	defer deployment.RemovePodStatus(grpcInfo.ConnectionKey())

	cs.logger.Info(
		"Successfully connected to nginx agent",
		"connectionParentType", conn.ParentType,
		"connectionParentName", conn.ParentName,
		"uuid", grpcInfo.UUID,
	)

	msgr := messenger.New(in)
	go msgr.Run(ctx)

	// Subscribe to broadcaster first, then apply current config before starting event loop
	// Lock deployment for entire subscription + initial config process to prevent race conditions.
	// Without this lock, the following race condition could occur:
	// 1. New agent calls Subscribe() and starts setInitialConfig()
	// 2. Concurrently, event handler calls broadcaster.Send() with a config update (file lock is held through
	//    the entire broadcast transaction)
	// 3. New agent gets stale config from setInitialConfig(), then subscribes
	// 4. New agent misses the concurrent config update, leading to configuration drift
	//
	// By holding the lock across both broadcaster.Subscribe() and setInitialConfig(), we ensure atomicity:
	// either the new subscriber gets the lock, subscribes and applies the latest config,
	// then applies any concurrent updates that come in after the lock is released, or the subscriber gets the lock
	// after the concurrent update, and applies that latest config in setInitialConfig() after subscribing,
	// ensuring it doesn't miss any updates. Subscribing first also gives more time for the async subscription
	// registration to complete before the lock is released.
	deployment.FileLock.RLock()
	// subscribe to the deployment broadcaster to get file updates
	broadcaster := deployment.GetBroadcaster()
	channels := broadcaster.Subscribe()

	if err := cs.setInitialConfig(ctx, &grpcInfo, deployment, conn, msgr); err != nil {
		// Cancel subscription BEFORE releasing lock, this should help in cleaning
		// up any channels or goroutines that are waiting on this subscription.
		// This should also help in preventing the broadcaster from sending messages to this
		// subscriber while we're trying to clean up and return due to the error.
		broadcaster.CancelSubscription(channels.ID)
		deployment.FileLock.RUnlock()
		return err
	}

	deployment.FileLock.RUnlock()
	defer broadcaster.CancelSubscription(channels.ID)

	// pendingCorrelationID tracks the correlation ID of the in-flight broadcast request so that
	// a stray or duplicate response (e.g. a delayed response from a previous request) can be
	// distinguished from the actual response to the current request. Without this check, a stray
	// response could be misattributed as the ack for a different/later request, causing the
	// retry logic to resend an action that was already applied.
	//
	// An empty value means there is no broadcast request currently in flight.
	var pendingCorrelationID string

	for {
		// When a message is received over the ListenCh, it is assumed and required that the
		// deployment object is already LOCKED. This lock is acquired by the event handler before calling
		// `updateNginxConfig`. The entire transaction (as described in above in the function comment)
		// must be locked to prevent the deployment files from changing during the transaction.
		// This means that the lock is held until we receive either an error or response from agent
		// (via msgr.Errors() or msgr.Messages()) and respond back, finally returning to the event handler
		// which releases the lock.
		select {
		case <-ctx.Done():
			if pendingCorrelationID != "" {
				trySignalBroadcastResponse(channels.ResponseCh)
			}
			return grpcStatus.Error(codes.Canceled, context.Cause(ctx).Error())
		case <-cs.resetConnChan:
			if pendingCorrelationID != "" {
				trySignalBroadcastResponse(channels.ResponseCh)
			}
			return grpcStatus.Error(codes.Unavailable, "TLS files updated")
		case msg := <-channels.ListenCh:
			var req *pb.ManagementPlaneRequest
			switch msg.Type {
			case broadcast.ConfigApplyRequest:
				req = buildRequest(msg.FileOverviews, conn.InstanceID, msg.ConfigVersion)
				cs.logger.V(1).Info(
					"Sending configuration to agent",
					"requestType", msg.Type,
					"uuid", grpcInfo.UUID,
					"correlationId", req.GetMessageMeta().GetCorrelationId(),
					"numberOfFiles", len(msg.FileOverviews),
				)
			case broadcast.ContentUpdateRequest:
				req = buildContentUpdateRequest(msg.FileOverviews, conn.InstanceID)
				cs.logger.V(1).Info(
					"Sending file content update to agent",
					"requestType", msg.Type,
					"uuid", grpcInfo.UUID,
					"correlationId", req.GetMessageMeta().GetCorrelationId(),
					"numberOfFiles", len(msg.FileOverviews),
				)
			case broadcast.APIRequest:
				req = buildPlusAPIRequest(msg.NGINXPlusAction, conn.InstanceID)
				cs.logger.V(1).Info(
					"Sending configuration to agent",
					"requestType", msg.Type,
					"uuid", grpcInfo.UUID,
					"correlationId", req.GetMessageMeta().GetCorrelationId(),
				)
			default:
				panic(fmt.Sprintf("unknown request type %d", msg.Type))
			}

			if err := msgr.Send(ctx, req); err != nil {
				cs.logger.Error(err, "Error sending request to agent")
				deployment.SetPodErrorStatus(grpcInfo.ConnectionKey(), err)
				trySignalBroadcastResponse(channels.ResponseCh)

				return grpcStatus.Error(codes.Internal, err.Error())
			}

			// Track this broadcast request to distinguish it from initial config operations.
			// Only broadcast operations should signal ResponseCh for coordination.
			pendingCorrelationID = req.GetMessageMeta().GetCorrelationId()
		case err = <-msgr.Errors():
			cs.logger.Error(err, "Connection error",
				"connectionParentType", conn.ParentType, "connectionParentName", conn.ParentName,
				"uuid", grpcInfo.UUID)
			deployment.SetPodErrorStatus(grpcInfo.ConnectionKey(), err)
			if pendingCorrelationID != "" {
				trySignalBroadcastResponse(channels.ResponseCh)
				cs.logger.V(1).Info(
					"Connection error during pending request, operation failed",
					"uuid", grpcInfo.UUID,
				)
			}

			if errors.Is(err, io.EOF) {
				return grpcStatus.Error(codes.Aborted, err.Error())
			}
			return grpcStatus.Error(codes.Internal, err.Error())
		case msg := <-msgr.Messages():
			correlationID := msg.GetMessageMeta().GetCorrelationId()
			if pendingCorrelationID != "" && correlationID != "" && correlationID != pendingCorrelationID {
				cs.logger.V(1).Info(
					"Ignoring response with unexpected correlation id, likely stale or duplicate",
					"wantCorrelationId", pendingCorrelationID,
					"gotCorrelationId", correlationID,
					"uuid", grpcInfo.UUID,
				)
				continue
			}

			res := msg.GetCommandResponse()
			if res.GetStatus() != pb.CommandResponse_COMMAND_STATUS_OK {
				if isRollbackMessage(res.GetMessage()) {
					// we don't care about these messages, so ignore them
					continue
				}
				err := fmt.Errorf("msg: %s; error: %s", res.GetMessage(), res.GetError())
				deployment.SetPodErrorStatus(grpcInfo.ConnectionKey(), err)
			} else {
				deployment.SetPodErrorStatus(grpcInfo.ConnectionKey(), nil)
			}

			// Signal broadcast completion only for tracked broadcast operations.
			// Initial config responses are ignored to prevent spurious success messages.
			if pendingCorrelationID != "" {
				signalBroadcastResponse(ctx, channels.ResponseCh)
				pendingCorrelationID = ""
			} else {
				cs.logger.V(1).Info(
					"Received response for non-broadcast request (likely initial config)",
					"connectionParentType", conn.ParentType, "connectionParentName", conn.ParentName,
					"uuid", grpcInfo.UUID,
				)
			}
		}
	}
}

func trySignalBroadcastResponse(responseCh chan<- struct{}) {
	select {
	case responseCh <- struct{}{}:
	default:
	}
}

func signalBroadcastResponse(ctx context.Context, responseCh chan<- struct{}) {
	select {
	case responseCh <- struct{}{}:
	case <-ctx.Done():
	}
}

func (cs *commandService) waitForConnection(
	ctx context.Context,
	grpcInfo grpcContext.GrpcInfo,
) (*agentgrpc.Connection, *Deployment, uint64, error) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	timer := time.NewTimer(cs.connectionTimeout)
	defer timer.Stop()

	agentConnectErr := errors.New("timed out waiting for agent to register nginx")
	deploymentStoreErr := errors.New("timed out waiting for nginx deployment to be added to store")

	var err error
	for {
		select {
		case <-ctx.Done():
			return nil, nil, cs.connTracker.Generation(grpcInfo.ConnectionKey()), ctx.Err()
		case <-timer.C:
			return nil, nil, cs.connTracker.Generation(grpcInfo.ConnectionKey()), err
		case <-ticker.C:
			if conn := cs.connTracker.GetConnection(grpcInfo.ConnectionKey()); conn.Ready() {
				// The connection key is scoped to the authenticated ServiceAccount; also check that the
				// connection's owner matches it before using its deployment.
				if !grpcInfo.IsAuthenticatedAs(conn.ParentName) {
					return nil, nil, cs.connTracker.Generation(grpcInfo.ConnectionKey()), grpcStatus.Error(
						codes.PermissionDenied,
						"connection does not belong to the authenticated identity",
					)
				}

				// connection has been established, now ensure that the deployment exists in the store
				if deployment := cs.nginxDeployments.Get(conn.ParentName); deployment != nil {
					return &conn, deployment, cs.connTracker.Generation(grpcInfo.ConnectionKey()), nil
				}
				err = deploymentStoreErr
				continue
			}
			err = agentConnectErr
		}
	}
}

// setInitialConfig gets the initial configuration for this connection and applies it.
// The deployment FileLock MUST already be locked before calling this function.
func (cs *commandService) setInitialConfig(
	ctx context.Context,
	grpcInfo *grpcContext.GrpcInfo,
	deployment *Deployment,
	conn *agentgrpc.Connection,
	msgr messenger.Messenger,
) error {
	podName := types.NamespacedName{Namespace: conn.ParentName.Namespace, Name: conn.PodName}
	if err := cs.validatePodImageVersion(
		ctx,
		podName,
		conn.ParentName,
		conn.ParentType,
		deployment.imageVersion,
	); err != nil {
		cs.logAndSendErrorStatus(grpcInfo, deployment, conn, err)
		return grpcStatus.Errorf(codes.FailedPrecondition, "nginx image version validation failed: %s", err.Error())
	}

	fileOverviews, configVersion := deployment.GetFileOverviews()

	cs.logger.Info(
		"Sending initial configuration to agent",
		"connectionParentType", conn.ParentType,
		"connectionParentName", conn.ParentName,
		"uuid", grpcInfo.UUID,
		"configVersion", configVersion,
	)

	initialConfigReq := buildRequest(fileOverviews, conn.InstanceID, configVersion)
	if err := msgr.Send(ctx, initialConfigReq); err != nil {
		cs.logAndSendErrorStatus(grpcInfo, deployment, conn, err)

		return grpcStatus.Error(codes.Internal, err.Error())
	}

	applyErr, connErr := cs.waitForInitialConfigApply(ctx, msgr, initialConfigReq.GetMessageMeta().GetCorrelationId())
	if connErr != nil {
		cs.logger.Error(
			connErr, "Error setting initial configuration",
			"uuid", grpcInfo.UUID,
		)

		return connErr
	}

	errs := []error{applyErr}
	actions := deployment.GetNGINXPlusActions()
	start := time.Now()
	cs.logger.Info(
		"Applying initial upstream actions",
		"count", len(actions),
		"workers", min(upstreamWorkerCount, len(actions)),
		"uuid", grpcInfo.UUID,
	)
	upstreamErrs, connErr := cs.applyUpstreamActionsParallel(ctx, conn, msgr, actions)
	cs.logger.Info(
		"Finished applying initial upstream actions",
		"count", len(actions),
		"duration", time.Since(start).String(),
		"errors", len(upstreamErrs),
		"uuid", grpcInfo.UUID,
	)
	if connErr != nil {
		cs.logger.Error(connErr, "Error setting initial configuration", "uuid", grpcInfo.UUID)
		cs.logAndSendErrorStatus(grpcInfo, deployment, conn, connErr)
		return connErr
	}
	errs = append(errs, upstreamErrs...)
	// send the status (error or nil) to the status queue
	cs.logAndSendErrorStatus(grpcInfo, deployment, conn, errors.Join(errs...))

	configErr := deployment.GetConfigurationStatus()
	deployment.SetLatestConfigError(configErr)

	if applyErr != nil {
		deployment.InvalidateAppliedConfigVersion()

		if cs.configRetry != nil {
			cs.configRetry.Reconcile(conn.ParentName, applyErr)
		}
	} else if configErr == nil && cs.configRetry != nil {
		cs.configRetry.Reconcile(conn.ParentName, nil)
	}

	return nil
}

// waitForInitialConfigApply waits for the nginx agent to respond after a Subscriber attempts
// to apply its initial config. It ignores any response whose correlation ID doesn't match
// expectedCorrelationID.
// Two errors are returned
// - applyErr is an error applying the configuration
// - connectionErr is an error with the connection or sending the configuration
// The caller treats a connectionErr as unrecoverable, while the applyErr is used
// to set the status on the Gateway resources.
func (cs *commandService) waitForInitialConfigApply(
	ctx context.Context,
	msgr messenger.Messenger,
	expectedCorrelationID string,
) (applyErr error, connectionErr error) {
	for {
		select {
		case <-ctx.Done():
			return nil, grpcStatus.Error(codes.Canceled, context.Cause(ctx).Error())
		case err := <-msgr.Errors():
			if errors.Is(err, io.EOF) {
				return nil, grpcStatus.Error(codes.Aborted, err.Error())
			}
			return nil, grpcStatus.Error(codes.Internal, err.Error())
		case msg := <-msgr.Messages():
			correlationID := msg.GetMessageMeta().GetCorrelationId()
			if correlationID != "" && correlationID != expectedCorrelationID {
				cs.logger.V(1).Info(
					"Ignoring response with unexpected correlation id, likely stale or duplicate",
					"wantCorrelationId", expectedCorrelationID,
					"gotCorrelationId", correlationID,
				)
				continue
			}

			res := msg.GetCommandResponse()
			if res.GetStatus() != pb.CommandResponse_COMMAND_STATUS_OK {
				applyErr := fmt.Errorf("msg: %s; error: %s", res.GetMessage(), res.GetError())
				cs.logger.Error(applyErr, "Received initial config response with error")
				return applyErr, nil
			}

			cs.logger.V(1).Info("Received successful initial config response")
			return applyErr, connectionErr
		}
	}
}

// applyUpstreamActionsParallel sends all NGINX Plus upstream actions concurrently using a worker
// pool of upstreamWorkerCount goroutines. A single demux goroutine reads all acks from the gRPC
// stream and routes each one to the correct worker by correlationID via responseRouter.
//
// Two categories of error are returned:
//   - applyErrs: the agent rejected one or more actions (non-fatal, aggregated from all workers)
//   - connErr:   the gRPC stream broke (fatal, callers should return immediately)
func (cs *commandService) applyUpstreamActionsParallel(
	ctx context.Context,
	conn *agentgrpc.Connection,
	msgr messenger.Messenger,
	actions []*pb.NGINXPlusAction,
) (applyErrs []error, connErr error) {
	if len(actions) == 0 {
		return nil, nil
	}

	// poolCtx inherits from ctx, which is the per-connection gRPC stream context.
	// Canceling it stops all workers and the demux without affecting anything outside
	// this call; the stream context itself is owned by Subscribe.
	poolCtx, cancelPool := context.WithCancel(ctx)
	defer cancelPool()

	router := newResponseRouter(cancelPool)

	var demuxWg sync.WaitGroup
	demuxWg.Add(1)
	go func() {
		defer demuxWg.Done()
		runDemux(poolCtx, msgr, router)
	}()
	// Always wait for the demux to exit so it does not outlive this call.
	defer func() {
		cancelPool()
		demuxWg.Wait()
	}()

	// Pre-load a closed channel so workers pull actions without synchronization.
	actionCh := make(chan *pb.NGINXPlusAction, len(actions))
	for _, a := range actions {
		actionCh <- a
	}
	close(actionCh)

	workers := min(upstreamWorkerCount, len(actions))

	var (
		mu        sync.Mutex
		errList   []error
		fatal     error
		workerWg  sync.WaitGroup
		completed atomic.Int64
	)
	total := len(actions)

	workerWg.Add(workers)
	for range workers {
		go func() {
			defer workerWg.Done()
			for action := range actionCh {
				ae, ce := cs.applyOneUpstreamAction(poolCtx, conn, msgr, router, action)
				if ce != nil {
					mu.Lock()
					if fatal == nil {
						fatal = ce
					}
					mu.Unlock()
					cancelPool()
					return
				}
				n := completed.Add(1)
				cs.logger.V(1).Info("Applied upstream action",
					"completed", n,
					"total", total,
					"podName", conn.PodName,
				)
				if ae != nil {
					mu.Lock()
					errList = append(errList, ae)
					mu.Unlock()
				}
			}
		}()
	}
	workerWg.Wait()

	return errList, fatal
}

// applyOneUpstreamAction sends a single NGINX Plus API action to the agent and waits for its ack
// via the responseRouter. It preserves the existing retry semantics: a 30-second timeout with a
// 500 ms poll interval, retrying when the agent returns an error (NGINX Plus may not be ready
// immediately after a config reload).
//
// Two errors are returned, mirroring waitForInitialConfigApply:
//   - applyErr:  the action failed after all retries (non-fatal for the stream)
//   - connErr:   the gRPC stream broke (fatal)
func (cs *commandService) applyOneUpstreamAction(
	ctx context.Context,
	conn *agentgrpc.Connection,
	msgr messenger.Messenger,
	router *responseRouter,
	action *pb.NGINXPlusAction,
) (applyErr, connErr error) {
	timeoutCtx, cancel := context.WithTimeout(ctx, cs.upstreamRetryTimeout)
	defer cancel()

	var overallApplyErr error
	// connErrSeen is set when the poll function returns a fatal stream error so the
	// outer guard can distinguish a stream break from a plain timeout, even when
	// overallApplyErr is non-nil from earlier retries.
	var connErrSeen bool

	if err := wait.PollUntilContextCancel(
		timeoutCtx,
		cs.upstreamRetryInterval,
		true, // poll immediately
		func(ctx context.Context) (bool, error) {
			plusReq := buildPlusAPIRequest(action, conn.InstanceID)
			corrID := plusReq.GetMessageMeta().GetCorrelationId()

			// Register before Send: the ack could arrive before the select below
			// if the agent is very fast, so the channel must exist in the map first.
			replyCh := router.register(corrID)

			if err := msgr.Send(ctx, plusReq); err != nil {
				router.unregister(corrID)
				connErrSeen = true
				// When the stream breaks, cancelAll stores the specific error and
				// cancels the pool context. Workers blocked in Send see ctx.Err()
				// which is a generic "context canceled". Prefer the router's stream
				// error so the caller sees the real cause (e.g. EOF → Aborted).
				if se := router.streamErr(); se != nil {
					return false, se
				}
				return false, grpcStatus.Error(codes.Internal, err.Error())
			}

			select {
			case <-ctx.Done():
				router.unregister(corrID)
				// cancelAll writes to replyCh before canceling the context, so drain
				// it here to surface the specific stream error rather than a generic
				// "context canceled".
				select {
				case result := <-replyCh:
					if result.connErr != nil {
						connErrSeen = true
						return false, result.connErr
					}
				default:
				}
				return false, grpcStatus.Error(codes.Canceled, context.Cause(ctx).Error())
			case result := <-replyCh:
				if result.connErr != nil {
					connErrSeen = true
					return false, result.connErr
				}
				if result.applyErr != nil {
					cs.logger.V(1).Info("Upstream action apply error, retrying",
						"error", result.applyErr,
						"podName", conn.PodName,
					)
					overallApplyErr = errors.Join(overallApplyErr, result.applyErr)
					// applyErr is accumulated in overallApplyErr; returning nil signals PollUntilContextCancel to retry
					return false, nil //nolint:nilerr
				}
				return true, nil
			}
		},
	); err != nil {
		// A stream break must always be treated as fatal even when earlier retries
		// accumulated a non-nil overallApplyErr (e.g. NGINX Plus was not ready).
		// Without this guard the stream error would be swallowed and misclassified
		// as a non-fatal apply failure.
		if overallApplyErr != nil && !connErrSeen {
			return overallApplyErr, nil
		}
		return nil, err
	}

	return nil, nil
}

// logAndSendErrorStatus logs an error, sets it on the Deployment object for that Pod, and then sends
// the full Deployment error status to the status queue. This ensures that any other Pod errors that already
// exist on the Deployment are not overwritten.
// If the error is nil, then we just enqueue the nil value and don't log it, which indicates success.
func (cs *commandService) logAndSendErrorStatus(
	grpcInfo *grpcContext.GrpcInfo,
	deployment *Deployment,
	conn *agentgrpc.Connection,
	err error,
) {
	if err != nil {
		cs.logger.Error(
			err, "Error sending request to agent",
			"uuid", grpcInfo.UUID,
		)
	} else {
		cs.logger.Info(
			"Successfully configured nginx for new subscription",
			"connectionParentType", conn.ParentType,
			"connectionParentName", conn.ParentName,
			"uuid", grpcInfo.UUID,
		)
	}
	deployment.SetPodErrorStatus(grpcInfo.ConnectionKey(), err)

	queueObj := &status.QueueObject{
		Deployment: status.Deployment{
			NamespacedName: conn.ParentName,
			GatewayName:    deployment.gatewayName,
		},
		Error:             deployment.GetConfigurationStatus(),
		UpdateType:        status.UpdateAll,
		NginxConfigPushed: true,
	}
	cs.statusQueue.Enqueue(queueObj)
}

func buildRequest(fileOverviews []*pb.File, instanceID, version string) *pb.ManagementPlaneRequest {
	return &pb.ManagementPlaneRequest{
		MessageMeta: &pb.MessageMeta{
			MessageId:     uuid.NewString(),
			CorrelationId: uuid.NewString(),
			Timestamp:     timestamppb.Now(),
		},
		Request: &pb.ManagementPlaneRequest_ConfigApplyRequest{
			ConfigApplyRequest: &pb.ConfigApplyRequest{
				Overview: &pb.FileOverview{
					Files: fileOverviews,
					ConfigVersion: &pb.ConfigVersion{
						InstanceId: instanceID,
						Version:    version,
					},
				},
			},
		},
	}
}

func buildContentUpdateRequest(fileOverviews []*pb.File, instanceID string) *pb.ManagementPlaneRequest {
	return &pb.ManagementPlaneRequest{
		MessageMeta: &pb.MessageMeta{
			MessageId:     uuid.NewString(),
			CorrelationId: uuid.NewString(),
			Timestamp:     timestamppb.Now(),
		},
		Request: &pb.ManagementPlaneRequest_ContentUpdateRequest{
			ContentUpdateRequest: &pb.ContentUpdateRequest{
				Overview: &pb.FileOverview{
					Files: fileOverviews,
					ConfigVersion: &pb.ConfigVersion{
						InstanceId: instanceID,
					},
				},
			},
		},
	}
}

func isRollbackMessage(msg string) bool {
	msgToLower := strings.ToLower(msg)
	return strings.Contains(msgToLower, "rollback successful") ||
		strings.Contains(msgToLower, "rollback failed")
}

func buildPlusAPIRequest(action *pb.NGINXPlusAction, instanceID string) *pb.ManagementPlaneRequest {
	return &pb.ManagementPlaneRequest{
		MessageMeta: &pb.MessageMeta{
			MessageId:     uuid.NewString(),
			CorrelationId: uuid.NewString(),
			Timestamp:     timestamppb.Now(),
		},
		Request: &pb.ManagementPlaneRequest_ActionRequest{
			ActionRequest: &pb.APIActionRequest{
				InstanceId: instanceID,
				Action: &pb.APIActionRequest_NginxPlusAction{
					NginxPlusAction: action,
				},
			},
		},
	}
}

// validatePodImageVersion checks that the connecting pod's nginx image matches the expected version.
// Uses the Pod's image when the pod name is known, preferring the image recorded in the Pod's
// NginxImageAnnotation, and falls back to the DaemonSet/Deployment spec when it is not.
func (cs *commandService) validatePodImageVersion(
	ctx context.Context,
	podName types.NamespacedName,
	parent types.NamespacedName,
	parentType string,
	expectedImage string,
) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var nginxImage string

	if podName.Name != "" {
		pod := &v1.Pod{}
		err := cs.k8sReader.Get(ctx, podName, pod)
		switch {
		case err == nil:
			var found bool
			for _, c := range pod.Spec.Containers {
				if c.Name == nginxContainerName {
					nginxImage = c.Image
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("nginx container not found in Pod %q", podName.Name)
			}
			if templateImage := pod.Annotations[nginxTypes.NginxImageAnnotation]; templateImage != "" {
				nginxImage = templateImage
			}
		case client.IgnoreNotFound(err) != nil:
			return fmt.Errorf("failed to get Pod %s: %w", podName.String(), err)
		default:
			hostNetwork, specImage, specErr := cs.getParentHostNetworkAndImage(ctx, parent, parentType)
			if specErr != nil {
				return specErr
			}
			if !hostNetwork {
				return fmt.Errorf("failed to get Pod %s: %w", podName.String(), err)
			}
			nginxImage = specImage
		}
	} else {
		_, specImage, err := cs.getParentHostNetworkAndImage(ctx, parent, parentType)
		if err != nil {
			return err
		}
		nginxImage = specImage
	}

	if nginxImage != expectedImage {
		return fmt.Errorf("nginx image version mismatch: has %q but expected %q", nginxImage, expectedImage)
	}

	cs.logger.V(1).Info("Nginx image version validated successfully", "parent", parent.String(), "image", nginxImage)

	return nil
}

func (cs *commandService) getParentHostNetworkAndImage(
	ctx context.Context,
	parent types.NamespacedName,
	parentType string,
) (hostNetwork bool, nginxImage string, err error) {
	getNginxImage := func(containers []v1.Container) (string, bool) {
		for _, c := range containers {
			if c.Name == nginxContainerName {
				return c.Image, true
			}
		}
		return "", false
	}

	switch parentType {
	case nginxTypes.DaemonSetType:
		ds := &appsv1.DaemonSet{}
		if err := cs.k8sReader.Get(ctx, parent, ds); err != nil {
			return false, "", fmt.Errorf("failed to get DaemonSet %s: %w", parent.String(), err)
		}
		image, found := getNginxImage(ds.Spec.Template.Spec.Containers)
		if !found {
			return false, "", fmt.Errorf("nginx container not found in DaemonSet %q", parent.Name)
		}
		return ds.Spec.Template.Spec.HostNetwork, image, nil
	case nginxTypes.DeploymentType:
		deploy := &appsv1.Deployment{}
		if err := cs.k8sReader.Get(ctx, parent, deploy); err != nil {
			return false, "", fmt.Errorf("failed to get Deployment %s: %w", parent.String(), err)
		}
		image, found := getNginxImage(deploy.Spec.Template.Spec.Containers)
		if !found {
			return false, "", fmt.Errorf("nginx container not found in Deployment %q", parent.Name)
		}
		return deploy.Spec.Template.Spec.HostNetwork, image, nil
	default:
		return false, "", fmt.Errorf("unknown parentType: %s", parentType)
	}
}

// UpdateDataPlaneStatus is called by agent on startup and upon any change in agent metadata,
// instance metadata, or configurations. InstanceID may not be set on an initial CreateConnection,
// and will instead be set on a call to UpdateDataPlaneStatus once the agent discovers its nginx instance.
func (cs *commandService) UpdateDataPlaneStatus(
	ctx context.Context,
	req *pb.UpdateDataPlaneStatusRequest,
) (*pb.UpdateDataPlaneStatusResponse, error) {
	if req == nil {
		return nil, errors.New("empty UpdateDataPlaneStatus request")
	}

	grpcInfo, ok := grpcContext.FromContext(ctx)
	if !ok {
		return nil, agentgrpc.ErrStatusInvalidConnection
	}

	instanceID := getNginxInstanceID(req.GetResource().GetInstances())
	if instanceID == "" {
		return nil, grpcStatus.Errorf(codes.InvalidArgument, "request does not contain nginx instanceID")
	}

	cs.connTracker.SetInstanceID(grpcInfo.ConnectionKey(), instanceID)

	return &pb.UpdateDataPlaneStatusResponse{}, nil
}

func getNginxInstanceID(instances []*pb.Instance) string {
	for _, instance := range instances {
		instanceType := instance.GetInstanceMeta().GetInstanceType()
		if instanceType == pb.InstanceMeta_INSTANCE_TYPE_NGINX ||
			instanceType == pb.InstanceMeta_INSTANCE_TYPE_NGINX_PLUS {
			return instance.GetInstanceMeta().GetInstanceId()
		}
	}

	return ""
}

func getAgentDeploymentNameAndType(instances []*pb.Instance) (types.NamespacedName, string) {
	selected, found := agentOwner{}, false

	for _, instance := range instances {
		candidate, candidateFound, err := getAgentOwnerFromInstance(instance)
		if err != nil {
			return types.NamespacedName{}, ""
		}
		if !candidateFound {
			continue
		}

		if !found {
			selected = candidate
			found = true
			continue
		}

		if selected != candidate {
			return types.NamespacedName{}, ""
		}
	}

	if !found {
		return types.NamespacedName{}, ""
	}

	return selected.name, selected.ownerType
}

type agentOwner struct {
	name      types.NamespacedName
	ownerType string
}

func getAgentOwnerFromInstance(instance *pb.Instance) (agentOwner, bool, error) {
	if instance.GetInstanceMeta().GetInstanceType() != pb.InstanceMeta_INSTANCE_TYPE_AGENT {
		return agentOwner{}, false, nil
	}

	ownerName, ownerType, hasName, hasType, err := collectOwnerLabels(instance)
	if err != nil {
		return agentOwner{}, false, err
	}

	if hasName != hasType {
		return agentOwner{}, false, errors.New("incomplete owner labels")
	}

	if !hasName {
		return agentOwner{}, false, nil
	}

	ownerNSName, ok := parseOwnerName(ownerName)
	if !ok || ownerType == "" {
		return agentOwner{}, false, errors.New("invalid owner labels")
	}

	return agentOwner{name: ownerNSName, ownerType: ownerType}, true, nil
}

func collectOwnerLabels(instance *pb.Instance) (string, string, bool, bool, error) {
	labels := instance.GetInstanceConfig().GetAgentConfig().GetLabels()

	ownerName, ownerType := "", ""
	hasName, hasType := false, false

	for _, label := range labels {
		fields := label.GetFields()

		if nameVal, ok := fields[nginxTypes.AgentOwnerNameLabel]; ok {
			if hasName {
				return "", "", false, false, errors.New("duplicate owner-name label")
			}
			ownerName = nameVal.GetStringValue()
			hasName = true
		}

		if typeVal, ok := fields[nginxTypes.AgentOwnerTypeLabel]; ok {
			if hasType {
				return "", "", false, false, errors.New("duplicate owner-type label")
			}
			ownerType = typeVal.GetStringValue()
			hasType = true
		}
	}

	return ownerName, ownerType, hasName, hasType, nil
}

func parseOwnerName(ownerName string) (types.NamespacedName, bool) {
	parts := strings.SplitN(ownerName, "_", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return types.NamespacedName{}, false
	}

	return types.NamespacedName{Namespace: parts[0], Name: parts[1]}, true
}

// UpdateDataPlaneHealth includes full health information about the data plane as reported by the agent.
func (*commandService) UpdateDataPlaneHealth(
	context.Context,
	*pb.UpdateDataPlaneHealthRequest,
) (*pb.UpdateDataPlaneHealthResponse, error) {
	return &pb.UpdateDataPlaneHealthResponse{}, nil
}
