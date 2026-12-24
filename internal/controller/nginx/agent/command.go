package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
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

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/metrics/collectors"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/broadcast"
	agentgrpc "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc"
	grpcContext "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc/context"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc/messenger"
	nginxTypes "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/types"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/status"
)

const (
	connectionWaitTimeout              = 30 * time.Second
	defaultConfigAckTimeout            = 30 * time.Second
	defaultInitialUpstreamPollInterval = 500 * time.Millisecond
	defaultSlowAckThreshold            = 10 * time.Second
	configPushPhaseInitial             = "initial"
	configPushPhaseBroadcast           = "broadcast"
	nginxContainerName                 = "nginx"
)

//go:generate go tool moq -skip-ensure -pkg agentfakes -out agentfakes/fake_config_retry_scheduler.go . ConfigRetryScheduler

// ConfigRetryScheduler schedules retries for failed NGINX configuration applies.
type ConfigRetryScheduler interface {
	Reconcile(deployment types.NamespacedName, configErr error)
}

// commandService handles the connection and subscription to the data plane agent.
type commandService struct {
	pb.CommandServiceServer
	nginxDeployments            *DeploymentStore
	statusQueue                 *status.Queue
	resetConnChan               <-chan struct{}
	connTracker                 agentgrpc.ConnectionsTracker
	k8sReader                   client.Reader
	configRetry                 ConfigRetryScheduler
	metrics                     ConfigPushMetricsCollector
	logger                      logr.Logger
	connectionTimeout           time.Duration
	configAckTimeout            time.Duration
	initialUpstreamPollInterval time.Duration
}

func newCommandService(
	logger logr.Logger,
	reader client.Reader,
	depStore *DeploymentStore,
	connTracker agentgrpc.ConnectionsTracker,
	statusQueue *status.Queue,
	configRetry ConfigRetryScheduler,
	resetConnChan <-chan struct{},
	metrics ConfigPushMetricsCollector,
) *commandService {
	if metrics == nil {
		metrics = collectors.NewControllerNoopCollector()
	}
	return &commandService{
		connectionTimeout:           connectionWaitTimeout,
		configAckTimeout:            defaultConfigAckTimeout,
		initialUpstreamPollInterval: defaultInitialUpstreamPollInterval,
		k8sReader:                   reader,
		logger:                      logger,
		connTracker:                 connTracker,
		nginxDeployments:            depStore,
		statusQueue:                 statusQueue,
		configRetry:                 configRetry,
		metrics:                     metrics,
		resetConnChan:               resetConnChan,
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
	// ensuring it doesn't miss any updates.
	deployment.FileLock.RLock()
	// subscribe to the deployment broadcaster to get file updates
	broadcaster := deployment.GetBroadcaster()
	timeoutState := &subscriptionTimeoutState{}
	channels := broadcaster.Subscribe(func() {
		// Record using this subscriber's pod key before either side wakes.
		timeoutState.recordEviction(deployment, grpcInfo.ConnectionKey())
	})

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

	return cs.serveSubscription(ctx, &grpcInfo, deployment, conn, msgr, broadcaster, channels, timeoutState)
}

// subscriptionTimeoutState arbitrates the subscription's terminal timeout and
// response handling. Only the first timeout records a failure; a late response
// cannot clear it or count as an acknowledgment.
type subscriptionTimeoutState struct {
	mu      sync.Mutex
	outcome subscriptionTimeoutOutcome
}

type subscriptionTimeoutOutcome uint8

const (
	subscriptionActive subscriptionTimeoutOutcome = iota
	subscriptionLocalTimeout
	subscriptionEvicted
	subscriptionClosed
)

func (s *subscriptionTimeoutState) recordEviction(deployment *Deployment, pod string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.outcome != subscriptionActive {
		return
	}
	s.outcome = subscriptionEvicted
	deployment.RecordPodPushTimeout(pod, errBroadcasterAckTimeout)
}

// recordLocalTimeout records the local deadline only if eviction did not win.
// It returns true when the broadcaster has already recorded the timeout.
func (s *subscriptionTimeoutState) recordLocalTimeout(deployment *Deployment, pod string, err error) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.outcome == subscriptionActive {
		s.outcome = subscriptionLocalTimeout
		deployment.SetPodErrorStatus(pod, err)
		deployment.RecordPodPushTimeout(pod, err)
	}
	return s.outcome == subscriptionEvicted
}

func (s *subscriptionTimeoutState) isEvicted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.outcome == subscriptionEvicted
}

// closeOrEvicted claims an ordinary terminal exit unless a timeout has already
// been recorded. A subsequent eviction callback must not report a closed stream.
func (s *subscriptionTimeoutState) closeOrEvicted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.outcome == subscriptionActive {
		s.outcome = subscriptionClosed
	}
	return s.outcome == subscriptionEvicted
}

func (s *subscriptionTimeoutState) recordResponse(
	deployment *Deployment, pod string, err error, clearTimeout bool,
) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.outcome != subscriptionActive {
		return false
	}
	deployment.SetPodErrorStatus(pod, err)
	if clearTimeout && err == nil {
		deployment.ClearPodPushTimeout(pod)
	}
	return true
}

func (cs *commandService) serveSubscription(
	ctx context.Context,
	grpcInfo *grpcContext.GrpcInfo,
	deployment *Deployment,
	conn *agentgrpc.Connection,
	msgr messenger.Messenger,
	broadcaster broadcast.Broadcaster,
	channels broadcast.SubscriberChannels,
	timeoutState *subscriptionTimeoutState,
) error {
	// pendingCorrelationID tracks the correlation ID of the in-flight broadcast request so that
	// a stray or duplicate response (e.g. a delayed response from a previous request) can be
	// distinguished from the actual response to the current request. Without this check, a stray
	// response could be misattributed as the ack for a different/later request, causing the
	// retry logic to resend an action that was already applied.
	//
	// An empty value means there is no broadcast request currently in flight.
	var pendingCorrelationID string
	var pendingMsgType broadcast.MessageType
	var ackStart time.Time
	var ackTimer subscriptionAckTimer
	defer ackTimer.stop()

	handleEvictionTimeout := func() error {
		elapsed := evictionElapsed(cs.configAckTimeout, pendingCorrelationID, ackStart)
		return cs.handleBroadcasterEvictionTimeout(
			grpcInfo,
			deployment,
			conn,
			pendingCorrelationID,
			elapsed,
			broadcaster,
			channels.ID,
		)
	}

	finishOrdinary := func(finish func() error) error {
		if timeoutState.closeOrEvicted() {
			return handleEvictionTimeout()
		}
		return finish()
	}

	for {
		if timeoutState.isEvicted() {
			return handleEvictionTimeout()
		}
		// When a message is received over the ListenCh, it is assumed and required that the
		// deployment object is already LOCKED. This lock is acquired by the event handler before calling
		// `updateNginxConfig`. The entire transaction (as described in above in the function comment)
		// must be locked to prevent the deployment files from changing during the transaction.
		// This means that the lock is held until we receive either an error or response from agent
		// (via msgr.Errors() or msgr.Messages()) and respond back, finally returning to the event handler
		// which releases the lock.
		select {
		case <-ctx.Done():
			return finishOrdinary(func() error {
				signalPendingSubscriptionResponse(pendingCorrelationID, channels.ResponseCh)
				return grpcStatus.Error(codes.Canceled, context.Cause(ctx).Error())
			})
		case <-cs.resetConnChan:
			return finishOrdinary(func() error {
				signalPendingSubscriptionResponse(pendingCorrelationID, channels.ResponseCh)
				return grpcStatus.Error(codes.Unavailable, "TLS files updated")
			})
		case <-channels.TimedOut:
			ackTimer.stop()
			return handleEvictionTimeout()
		case <-channels.Done:
			ackTimer.stop()
			select {
			case <-channels.TimedOut:
				return handleEvictionTimeout()
			default:
			}
			return finishOrdinary(func() error {
				return grpcStatus.Error(codes.Aborted, "broadcaster subscription canceled")
			})
		case msg := <-channels.ListenCh:
			correlationID, started, remaining, err := cs.sendSubscriptionBroadcast(
				ctx, grpcInfo, deployment, conn, msgr, broadcaster, channels, msg, timeoutState,
			)
			if err != nil {
				return err
			}
			pendingCorrelationID, pendingMsgType, ackStart = correlationID, msg.Type, started
			ackTimer.start(remaining)
		case <-ackTimer.ch:
			ackTimer.stop()
			return cs.handleBroadcastTimeout(
				grpcInfo,
				deployment,
				conn,
				pendingCorrelationID,
				time.Since(ackStart),
				broadcaster,
				channels.ID,
				timeoutState,
			)
		case err := <-msgr.Errors():
			return finishOrdinary(func() error {
				return cs.subscriptionConnectionError(grpcInfo, deployment, conn, channels, pendingCorrelationID, err)
			})
		case msg := <-msgr.Messages():
			if !cs.recordSubscriptionResponse(
				grpcInfo, deployment, msg.GetMessageMeta().GetCorrelationId(), msg.GetCommandResponse(),
				pendingCorrelationID, pendingMsgType, timeoutState,
			) {
				continue
			}

			// Signal broadcast completion only for tracked broadcast operations.
			// Initial config responses are ignored to prevent spurious success messages.
			if pendingCorrelationID != "" {
				ackTimer.stop()
				// An eviction can race with response delivery. Count an ACK only
				// when the broadcaster actually receives it.
				if !signalBroadcastResponse(ctx, channels.ResponseCh, channels.Done) {
					continue
				}
				cs.observeConfigAck(
					configPushPhaseBroadcast,
					conn,
					grpcInfo,
					pendingCorrelationID,
					time.Since(ackStart),
				)
				pendingCorrelationID = ""
				ackStart = time.Time{}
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

// subscriptionAckTimer keeps a select case disabled when no acknowledgment is pending.
type subscriptionAckTimer struct {
	timer *time.Timer
	ch    <-chan time.Time
}

func (t *subscriptionAckTimer) start(timeout time.Duration) {
	t.stop()
	t.timer = time.NewTimer(timeout)
	t.ch = t.timer.C
}

func (t *subscriptionAckTimer) stop() {
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
	t.ch = nil
}

func signalPendingSubscriptionResponse(correlationID string, ch chan<- struct{}) {
	if correlationID != "" {
		trySignalBroadcastResponse(ch)
	}
}

func evictionElapsed(ackTimeout time.Duration, correlationID string, started time.Time) time.Duration {
	if correlationID == "" || started.IsZero() {
		return ackTimeout
	}
	return time.Since(started)
}

func (cs *commandService) sendSubscriptionBroadcast(
	ctx context.Context,
	grpcInfo *grpcContext.GrpcInfo,
	deployment *Deployment,
	conn *agentgrpc.Connection,
	msgr messenger.Messenger,
	broadcaster broadcast.Broadcaster,
	channels broadcast.SubscriberChannels,
	msg broadcast.NginxAgentMessage,
	timeoutState *subscriptionTimeoutState,
) (string, time.Time, time.Duration, error) {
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

	ackStart := time.Now()
	sendCtx, sendCancel := context.WithTimeout(ctx, cs.configAckTimeout)
	err := msgr.Send(sendCtx, req)
	sendCancel()
	correlationID := req.GetMessageMeta().GetCorrelationId()
	if timeoutState.isEvicted() {
		return "", time.Time{}, 0, cs.handleBroadcasterEvictionTimeout(
			grpcInfo, deployment, conn, correlationID, time.Since(ackStart), broadcaster, channels.ID,
		)
	}
	if err != nil {
		if ctx.Err() == nil && errors.Is(sendCtx.Err(), context.DeadlineExceeded) {
			return "", time.Time{}, 0, cs.handleBroadcastTimeout(
				grpcInfo,
				deployment,
				conn,
				req.GetMessageMeta().GetCorrelationId(),
				time.Since(ackStart),
				broadcaster,
				channels.ID,
				timeoutState,
			)
		}
		if timeoutState.closeOrEvicted() {
			return "", time.Time{}, 0, cs.handleBroadcasterEvictionTimeout(
				grpcInfo, deployment, conn, correlationID, time.Since(ackStart), broadcaster, channels.ID,
			)
		}
		cs.logger.Error(err, "Error sending request to agent")
		deployment.SetPodErrorStatus(grpcInfo.ConnectionKey(), err)
		trySignalBroadcastResponse(channels.ResponseCh)

		return "", time.Time{}, 0, grpcStatus.Error(codes.Internal, err.Error())
	}

	// Track this broadcast request to distinguish it from initial config operations.
	// Only broadcast operations should signal ResponseCh for coordination.
	remaining := cs.configAckTimeout - time.Since(ackStart)
	if remaining <= 0 {
		return "", time.Time{}, 0, cs.handleBroadcastTimeout(
			grpcInfo,
			deployment,
			conn,
			correlationID,
			time.Since(ackStart),
			broadcaster,
			channels.ID,
			timeoutState,
		)
	}
	return correlationID, ackStart, remaining, nil
}

func (cs *commandService) subscriptionConnectionError(
	grpcInfo *grpcContext.GrpcInfo,
	deployment *Deployment,
	conn *agentgrpc.Connection,
	channels broadcast.SubscriberChannels,
	pendingCorrelationID string,
	err error,
) error {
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
}

func (cs *commandService) recordSubscriptionResponse(
	grpcInfo *grpcContext.GrpcInfo,
	deployment *Deployment,
	correlationID string,
	res *pb.CommandResponse,
	pendingCorrelationID string,
	pendingMsgType broadcast.MessageType,
	timeoutState *subscriptionTimeoutState,
) bool {
	if pendingCorrelationID != "" && correlationID != "" && correlationID != pendingCorrelationID {
		cs.logger.V(1).Info(
			"Ignoring response with unexpected correlation id, likely stale or duplicate",
			"wantCorrelationId", pendingCorrelationID,
			"gotCorrelationId", correlationID,
			"uuid", grpcInfo.UUID,
		)
		return false
	}

	var err error
	if res.GetStatus() != pb.CommandResponse_COMMAND_STATUS_OK {
		if isRollbackMessage(res.GetMessage()) {
			// we don't care about these messages, so ignore them
			return false
		}
		err = fmt.Errorf("msg: %s; error: %s", res.GetMessage(), res.GetError())
	}
	clearTimeout := pendingCorrelationID != "" && pendingMsgType != broadcast.APIRequest
	return timeoutState.recordResponse(deployment, grpcInfo.ConnectionKey(), err, clearTimeout)
}

type configAckTimeoutSource int

const (
	configAckTimeoutBroadcast configAckTimeoutSource = iota
	configAckTimeoutEviction
	configAckTimeoutInitial
)

func (cs *commandService) handleBroadcastTimeout(
	grpcInfo *grpcContext.GrpcInfo,
	deployment *Deployment,
	conn *agentgrpc.Connection,
	correlationID string,
	elapsed time.Duration,
	broadcaster broadcast.Broadcaster,
	subscriptionID string,
	timeoutState *subscriptionTimeoutState,
) error {
	timeoutErr := fmt.Errorf("timed out waiting for agent configuration acknowledgment after %s", cs.configAckTimeout)
	if timeoutState.recordLocalTimeout(deployment, grpcInfo.ConnectionKey(), timeoutErr) {
		return cs.handleBroadcasterEvictionTimeout(
			grpcInfo, deployment, conn, correlationID, elapsed, broadcaster, subscriptionID,
		)
	}
	err := cs.handleConfigAckTimeout(
		grpcInfo, deployment, conn, correlationID, elapsed, configAckTimeoutBroadcast, timeoutErr,
	)
	// Do not count the timed-out pod as acknowledged.
	broadcaster.CancelSubscription(subscriptionID)
	return err
}

func (cs *commandService) handleBroadcasterEvictionTimeout(
	grpcInfo *grpcContext.GrpcInfo,
	deployment *Deployment,
	conn *agentgrpc.Connection,
	correlationID string,
	elapsed time.Duration,
	broadcaster broadcast.Broadcaster,
	subscriptionID string,
) error {
	err := cs.handleConfigAckTimeout(
		grpcInfo, deployment, conn, correlationID, elapsed, configAckTimeoutEviction, errBroadcasterAckTimeout,
	)
	broadcaster.CancelSubscription(subscriptionID)
	return err
}

func (cs *commandService) handleInitialConfigTimeout(
	grpcInfo *grpcContext.GrpcInfo,
	deployment *Deployment,
	conn *agentgrpc.Connection,
	correlationID string,
	elapsed time.Duration,
) error {
	timeoutErr := fmt.Errorf(
		"timed out waiting for initial agent configuration acknowledgment within %s initial phase budget",
		cs.configAckTimeout,
	)
	return cs.handleConfigAckTimeout(
		grpcInfo, deployment, conn, correlationID, elapsed, configAckTimeoutInitial, timeoutErr,
	)
}

func (cs *commandService) handleConfigAckTimeout(
	grpcInfo *grpcContext.GrpcInfo,
	deployment *Deployment,
	conn *agentgrpc.Connection,
	correlationID string,
	elapsed time.Duration,
	source configAckTimeoutSource,
	timeoutErr error,
) error {
	phase := configPushPhaseBroadcast
	if source == configAckTimeoutInitial {
		phase = configPushPhaseInitial
	}
	cs.logger.Error(
		timeoutErr,
		"Timed out waiting for nginx agent configuration acknowledgment",
		"phase", phase,
		"connectionParentType", conn.ParentType,
		"connectionParentName", conn.ParentName,
		"uuid", grpcInfo.UUID,
		"correlationId", correlationID,
		"elapsed", elapsed.String(),
	)
	cs.observeConfigPushTimeout(phase, elapsed)

	if source == configAckTimeoutInitial {
		cs.recordConfigPushTimeout(grpcInfo, deployment, conn, timeoutErr)
	} else {
		// The subscription gate recorded the winning broadcast timeout. Do not
		// record it again: the affected pod could have recovered in the meantime.
		cs.publishConfigPushTimeout(deployment, conn)
	}
	return grpcStatus.Error(codes.DeadlineExceeded, timeoutErr.Error())
}

func (cs *commandService) observeConfigPushTimeout(phase string, elapsed time.Duration) {
	cs.metrics.ObserveConfigAckDuration(phase, elapsed)
	cs.metrics.IncConfigPushTimeout(phase)
}

func (cs *commandService) recordConfigPushTimeout(
	grpcInfo *grpcContext.GrpcInfo,
	deployment *Deployment,
	conn *agentgrpc.Connection,
	timeoutErr error,
) {
	deployment.SetPodErrorStatus(grpcInfo.ConnectionKey(), timeoutErr)
	deployment.RecordPodPushTimeout(grpcInfo.ConnectionKey(), timeoutErr)
	cs.publishConfigPushTimeout(deployment, conn)
}

func (cs *commandService) publishConfigPushTimeout(deployment *Deployment, conn *agentgrpc.Connection) {
	// Keep the error snapshot and publication together so a successful reconnect
	// cannot clear the timeout and publish success before this queued error.
	deployment.errLock.Lock()
	defer deployment.errLock.Unlock()
	configErr := deployment.getConfigurationStatus()
	if configErr == nil {
		// A reconnect or clean broadcast has already superseded this notification.
		return
	}
	deployment.latestConfigError = configErr

	cs.enqueueConfigStatus(deployment, conn, configErr)

	if cs.configRetry != nil {
		cs.configRetry.Reconcile(conn.ParentName, configErr)
	}
}

func (cs *commandService) enqueueConfigStatus(deployment *Deployment, conn *agentgrpc.Connection, configErr error) {
	if cs.statusQueue != nil {
		cs.statusQueue.Enqueue(&status.QueueObject{
			Deployment: status.Deployment{
				NamespacedName: conn.ParentName,
				GatewayName:    deployment.gatewayName,
			},
			Error:             configErr,
			UpdateType:        status.UpdateAll,
			NginxConfigPushed: true,
		})
	}
}

func (cs *commandService) observeConfigAck(
	phase string,
	conn *agentgrpc.Connection,
	grpcInfo *grpcContext.GrpcInfo,
	correlationID string,
	elapsed time.Duration,
) {
	cs.metrics.ObserveConfigAckDuration(phase, elapsed)
	if elapsed >= defaultSlowAckThreshold {
		cs.logger.Info(
			"Slow nginx agent configuration acknowledgment",
			"phase", phase,
			"connectionParentType", conn.ParentType,
			"connectionParentName", conn.ParentName,
			"uuid", grpcInfo.UUID,
			"correlationId", correlationID,
			"elapsed", elapsed.String(),
			"threshold", defaultSlowAckThreshold.String(),
		)
	}
}

func trySignalBroadcastResponse(responseCh chan<- struct{}) {
	select {
	case responseCh <- struct{}{}:
	default:
	}
}

func signalBroadcastResponse(ctx context.Context, responseCh chan<- struct{}, done <-chan struct{}) bool {
	select {
	case responseCh <- struct{}{}:
		return true
	case <-done:
		return false
	case <-ctx.Done():
		return false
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
	// Subscribe holds FileLock.RLock throughout this phase. Share one deadline
	// across the configuration apply and all initial upstream actions.
	ctx, cancel := context.WithTimeoutCause(ctx, cs.configAckTimeout, errInitialConfigDeadline)
	defer cancel()

	podName := types.NamespacedName{Namespace: conn.ParentName.Namespace, Name: conn.PodName}
	if err := cs.validatePodImageVersion(
		ctx,
		podName,
		conn.ParentName,
		conn.ParentType,
		deployment.imageVersion,
	); err != nil {
		if errors.Is(context.Cause(ctx), errInitialConfigDeadline) {
			return cs.handleInitialPhaseTimeout(grpcInfo, deployment, conn, err)
		}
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
	applyErr, connErr := cs.sendAndWaitInitialConfig(ctx, grpcInfo, deployment, conn, msgr, initialConfigReq)
	if connErr != nil {
		return connErr
	}

	errs := []error{applyErr}
	upstreamErrs, upstreamConnErr := cs.applyInitialNGINXPlusActions(ctx, grpcInfo, deployment, conn, msgr)
	errs = append(errs, upstreamErrs...)
	allErr := errors.Join(errs...)
	if upstreamConnErr != nil {
		if errors.Is(upstreamConnErr, errInitialConfigDeadline) {
			return cs.handleInitialPhaseTimeout(grpcInfo, deployment, conn, allErr)
		}
		return upstreamConnErr
	}
	if allErr != nil && errors.Is(context.Cause(ctx), errInitialConfigDeadline) {
		return cs.handleInitialPhaseTimeout(grpcInfo, deployment, conn, allErr)
	}
	cs.finishInitialConfig(grpcInfo, deployment, conn, applyErr, allErr)
	return nil
}

func (cs *commandService) finishInitialConfig(
	grpcInfo *grpcContext.GrpcInfo,
	deployment *Deployment,
	conn *agentgrpc.Connection,
	applyErr, allErr error,
) {
	cs.logInitialConfigResult(grpcInfo, conn, allErr)

	// Publish the aggregate status and reconcile the retry atomically with
	// timeout recording. A healthy reconnect must not cancel another pod's retry.
	deployment.errLock.Lock()
	defer deployment.errLock.Unlock()
	// Initial configuration only replays the last cached upstream actions. If a desired update
	// failed, keep the timeout so its scheduled retry cannot be cancelled by this reconnect.
	if allErr == nil && deployment.latestUpstreamError == nil {
		delete(deployment.timedOutPods, grpcInfo.ConnectionKey())
	}
	deployment.podStatuses[grpcInfo.ConnectionKey()] = allErr
	configErr := deployment.getConfigurationStatus()
	deployment.latestConfigError = configErr
	cs.enqueueConfigStatus(deployment, conn, configErr)

	if applyErr != nil {
		deployment.config.appliedVersion = ""

		if cs.configRetry != nil {
			cs.configRetry.Reconcile(conn.ParentName, applyErr)
		}
	} else if configErr == nil && deployment.latestUpstreamError == nil && cs.configRetry != nil {
		cs.configRetry.Reconcile(conn.ParentName, nil)
	}
}

var errInitialConfigDeadline = errors.New("initial configuration phase deadline exceeded")

// initialAckTimedOut distinguishes a control-plane deadline from remote cancellation.
func initialAckTimedOut(ctx, ackCtx context.Context) bool {
	return errors.Is(context.Cause(ctx), errInitialConfigDeadline) ||
		(ctx.Err() == nil && errors.Is(ackCtx.Err(), context.DeadlineExceeded))
}

// A phase deadline can expire between acknowledged actions. Record the failed
// initial configuration and retry it, but do not count it as a missing ACK.
func (cs *commandService) handleInitialPhaseTimeout(
	grpcInfo *grpcContext.GrpcInfo,
	deployment *Deployment,
	conn *agentgrpc.Connection,
	err error,
) error {
	timeoutErr := errors.Join(errInitialConfigDeadline, err)
	cs.logger.Error(timeoutErr, "Timed out setting initial nginx agent configuration", "uuid", grpcInfo.UUID)
	cs.recordConfigPushTimeout(grpcInfo, deployment, conn, timeoutErr)
	return grpcStatus.Error(codes.DeadlineExceeded, timeoutErr.Error())
}

func (cs *commandService) sendAndWaitInitialConfig(
	ctx context.Context,
	grpcInfo *grpcContext.GrpcInfo,
	deployment *Deployment,
	conn *agentgrpc.Connection,
	msgr messenger.Messenger,
	req *pb.ManagementPlaneRequest,
) (applyErr error, connErr error) {
	if errors.Is(context.Cause(ctx), errInitialConfigDeadline) {
		return nil, cs.handleInitialPhaseTimeout(grpcInfo, deployment, conn, nil)
	}
	correlationID := req.GetMessageMeta().GetCorrelationId()
	initialCtx, cancel := context.WithTimeout(ctx, cs.configAckTimeout)
	defer cancel()
	start := time.Now()

	if err := msgr.Send(initialCtx, req); err != nil {
		if initialAckTimedOut(ctx, initialCtx) {
			return nil, cs.handleInitialConfigTimeout(grpcInfo, deployment, conn, correlationID, time.Since(start))
		}
		cs.logAndSendErrorStatus(grpcInfo, deployment, conn, err)

		return nil, grpcStatus.Error(codes.Internal, err.Error())
	}

	applyErr, connErr = cs.waitForInitialConfigApply(initialCtx, msgr, correlationID)
	if connErr != nil {
		if initialAckTimedOut(ctx, initialCtx) {
			return nil, cs.handleInitialConfigTimeout(grpcInfo, deployment, conn, correlationID, time.Since(start))
		}
		cs.logger.Error(
			connErr, "Error setting initial configuration",
			"uuid", grpcInfo.UUID,
		)

		return nil, connErr
	}

	cs.observeConfigAck(configPushPhaseInitial, conn, grpcInfo, correlationID, time.Since(start))
	return applyErr, nil
}

func (cs *commandService) applyInitialNGINXPlusActions(
	ctx context.Context,
	grpcInfo *grpcContext.GrpcInfo,
	deployment *Deployment,
	conn *agentgrpc.Connection,
	msgr messenger.Messenger,
) ([]error, error) {
	var errs []error
	for _, action := range deployment.GetNGINXPlusActions() {
		// A per-action timer may wake just before the phase context's timer
		// goroutine runs. Do not start another action after its deadline.
		if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
			<-ctx.Done()
		}
		if ctx.Err() != nil {
			if errors.Is(context.Cause(ctx), errInitialConfigDeadline) {
				return errs, errInitialConfigDeadline
			}
			return errs, grpcStatus.FromContextError(ctx.Err()).Err()
		}
		applyErr, connErr := cs.applyInitialNGINXPlusAction(ctx, grpcInfo, deployment, conn, msgr, action)
		if connErr != nil {
			return nil, connErr
		}
		if applyErr != nil {
			errs = append(errs, applyErr)
		}
	}
	return errs, nil
}

func (cs *commandService) applyInitialNGINXPlusAction(
	ctx context.Context,
	grpcInfo *grpcContext.GrpcInfo,
	deployment *Deployment,
	conn *agentgrpc.Connection,
	msgr messenger.Messenger,
	action *pb.NGINXPlusAction,
) (error, error) {
	// retry the API update request because sometimes nginx isn't quite ready after the config apply reload
	timeoutCtx, cancel := context.WithTimeout(ctx, cs.configAckTimeout)
	defer cancel()

	start := time.Now()
	var overallUpstreamApplyErr error
	var lastCorrelationID string
	var ackTimedOut bool

	err := wait.PollUntilContextCancel(
		timeoutCtx,
		cs.initialUpstreamPollInterval,
		true, // poll immediately
		func(pollCtx context.Context) (bool, error) {
			if err := pollCtx.Err(); err != nil {
				return false, err
			}
			plusReq := buildPlusAPIRequest(action, conn.InstanceID)
			lastCorrelationID = plusReq.GetMessageMeta().GetCorrelationId()
			if err := msgr.Send(pollCtx, plusReq); err != nil {
				if initialAckTimedOut(ctx, timeoutCtx) {
					ackTimedOut = true
					return false, grpcStatus.Error(codes.DeadlineExceeded, err.Error())
				}
				cs.logAndSendErrorStatus(grpcInfo, deployment, conn, err)

				return false, grpcStatus.Error(codes.Internal, err.Error())
			}

			upstreamApplyErr, connErr := cs.waitForInitialConfigApply(
				pollCtx, msgr, lastCorrelationID,
			)
			if connErr != nil {
				if initialAckTimedOut(ctx, timeoutCtx) {
					ackTimedOut = true
				}
				return false, connErr
			}

			if upstreamApplyErr != nil {
				overallUpstreamApplyErr = errors.Join(overallUpstreamApplyErr, upstreamApplyErr)
				return false, nil
			}
			return true, nil
		},
	)
	if err == nil {
		return nil, nil //nolint:nilnil // both nil indicates the action succeeded
	}

	// Treat deadline exhaustion as an ack timeout whenever the final attempt did not receive a response.
	if ackTimedOut {
		return nil, cs.handleInitialConfigTimeout(
			grpcInfo, deployment, conn, lastCorrelationID, time.Since(start),
		)
	}
	if overallUpstreamApplyErr != nil && initialAckTimedOut(ctx, timeoutCtx) {
		return overallUpstreamApplyErr, nil
	}
	cs.logger.Error(
		err, "Error setting initial configuration",
		"uuid", grpcInfo.UUID,
	)
	return nil, err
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
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, grpcStatus.Error(codes.DeadlineExceeded, context.Cause(ctx).Error())
			}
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
	cs.logInitialConfigResult(grpcInfo, conn, err)
	deployment.errLock.Lock()
	defer deployment.errLock.Unlock()
	deployment.podStatuses[grpcInfo.ConnectionKey()] = err
	cs.enqueueConfigStatus(deployment, conn, deployment.getConfigurationStatus())
}

func (cs *commandService) logInitialConfigResult(
	grpcInfo *grpcContext.GrpcInfo,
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
