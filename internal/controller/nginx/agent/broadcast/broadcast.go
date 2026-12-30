package broadcast

import (
	"context"
	"sync"
	"sync/atomic"

	pb "github.com/nginx/agent/v3/api/grpc/mpi/v1"
	"k8s.io/apimachinery/pkg/util/uuid"
)

//go:generate go tool moq -skip-ensure -pkg broadcastfakes -out broadcastfakes/fake_broadcaster.go . Broadcaster

// Broadcaster defines an interface for consumers to subscribe to File updates.
type Broadcaster interface {
	Subscribe() SubscriberChannels
	Send(NginxAgentMessage) bool
	CancelSubscription(string)
}

// SubscriberChannels are the channels sent to the subscriber to listen and respond on.
// The ID is used for map lookup to delete a subscriber when it's gone.
type SubscriberChannels struct {
	ListenCh   <-chan NginxAgentMessage
	ResponseCh chan<- struct{}
	Done       <-chan struct{}
	ID         string
}

// storedChannels are the same channels used in the SubscriberChannels, but reverse direction.
// These are used to store the channels for the broadcaster to send and listen on,
// and can be looked up in the map using the same ID.
type storedChannels struct {
	listenCh chan<- NginxAgentMessage
	// responseCh is only received from by the broadcaster; subscribers send on it to signal completion.
	responseCh <-chan struct{}
	// listenerCtx is used to unblock the publisher if a listener unsubscribes or if the broadcaster is shutting
	// down. It is a child of the broadcaster context, so it will also be canceled on shutdown.
	listenerCtx context.Context
	cancel      context.CancelFunc
}

// DeploymentBroadcaster sends out a signal when an nginx Deployment has updated
// configuration files. The signal is received by any agent Subscription that cares
// about this Deployment. The agent Subscription will then send a response of whether or not
// the configuration was successfully applied.
type DeploymentBroadcaster struct {
	publishCh chan NginxAgentMessage
	listeners map[string]storedChannels
	// doneCh carries the number of listeners that acknowledged the in-flight message once
	// publishing completes
	doneCh chan int32
	// broadcasterCtx is the main context for the broadcaster, which is canceled on shutdown.
	// It is the parent context for all listener contexts.
	broadcasterCtx context.Context
	// mu protects the listeners map. It is needed for concurrent access to
	// the listeners map in the publisher and subscription handlers.
	mu sync.RWMutex
}

// NewDeploymentBroadcaster returns a new instance of a DeploymentBroadcaster.
func NewDeploymentBroadcaster(ctx context.Context) *DeploymentBroadcaster {
	broadcaster := &DeploymentBroadcaster{
		listeners:      make(map[string]storedChannels),
		publishCh:      make(chan NginxAgentMessage),
		doneCh:         make(chan int32),
		broadcasterCtx: ctx,
	}
	go broadcaster.publisher()
	return broadcaster
}

// CancelSubscription removes a Subscriber and unblocks a pending publisher.
func (b *DeploymentBroadcaster) CancelSubscription(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if channels, exists := b.listeners[id]; exists {
		channels.cancel()
		delete(b.listeners, id)
	}
}

// Subscribe returns channels for receiving messages and acknowledging each message.
// Registration is synchronous so an initial configuration apply cannot finish
// before the subscriber is visible to the next publisher.
func (b *DeploymentBroadcaster) Subscribe() SubscriberChannels {
	listenCh := make(chan NginxAgentMessage)
	responseCh := make(chan struct{})
	id := string(uuid.NewUUID())
	listenerCtx, cancel := context.WithCancel(b.broadcasterCtx)

	channels := SubscriberChannels{
		ID: id, ListenCh: listenCh, ResponseCh: responseCh, Done: listenerCtx.Done(),
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if listenerCtx.Err() == nil {
		b.listeners[id] = storedChannels{
			listenCh: listenCh, responseCh: responseCh, listenerCtx: listenerCtx, cancel: cancel,
		}
	} else {
		cancel()
	}
	return channels
}

// Send the message to all listeners. Wait for all listeners to respond.
// Returns true if at least one listener received and acknowledged the message.
func (b *DeploymentBroadcaster) Send(message NginxAgentMessage) bool {
	// Try to send message, but can be interrupted by shutdown
	select {
	case b.publishCh <- message:
	case <-b.broadcasterCtx.Done():
		return false
	}

	// Wait for completion, but can be interrupted by shutdown
	select {
	case acked := <-b.doneCh:
		return acked > 0
	case <-b.broadcasterCtx.Done():
		return false
	}
}

// publisher handles message publishing.
func (b *DeploymentBroadcaster) publisher() {
	// Cancellation must unblock every pending publisher.
	for {
		select {
		case <-b.broadcasterCtx.Done():
			return
		case msg := <-b.publishCh:
			b.mu.RLock()
			currentListeners := make(map[string]storedChannels, len(b.listeners))
			for k, v := range b.listeners {
				currentListeners[k] = v
			}
			b.mu.RUnlock()

			// Send to all listeners, tracking how many actually acknowledge the message
			var acked atomic.Int32
			var wg sync.WaitGroup
			for _, channels := range currentListeners {
				wg.Go(func() {
					b.sendToListener(channels, msg, &acked)
				})
			}
			wg.Wait()

			select {
			// If the broadcaster context is done, there may be nothing to receive
			// the done signal, so we return to avoid blocking.
			case <-b.broadcasterCtx.Done():
				return
			case b.doneCh <- acked.Load():
				// Signal that publishing is done and report how many listeners acknowledged
			}
		}
	}
}

// MessageType is the type of message to be sent.
type MessageType int

const (
	// ConfigApplyRequest sends files to update nginx configuration.
	ConfigApplyRequest MessageType = iota
	// APIRequest sends an NGINX Plus API request to update configuration.
	APIRequest
	// ContentUpdateRequest sends a content update request for files on disk.
	ContentUpdateRequest
)

// NginxAgentMessage is sent to all subscribers to send to the nginx agents for either a ConfigApplyRequest
// or an APIActionRequest.
type NginxAgentMessage struct {
	// ConfigVersion is the hashed configuration version of the included files.
	ConfigVersion string
	// NGINXPlusAction is an NGINX Plus API action to be sent.
	NGINXPlusAction *pb.NGINXPlusAction
	// FileOverviews contain the overviews of all files to be sent.
	FileOverviews []*pb.File
	// Type defines the type of message to be sent.
	Type MessageType
}

func (b *DeploymentBroadcaster) sendToListener(
	channels storedChannels,
	msg NginxAgentMessage,
	acked *atomic.Int32,
) {
	select {
	case <-channels.listenerCtx.Done():
		return
	case <-b.broadcasterCtx.Done():
		return
	case channels.listenCh <- msg:
		// Message sent successfully, now wait for response in next select
	}

	select {
	case <-channels.listenerCtx.Done():
		return
	case <-b.broadcasterCtx.Done():
		return
	case <-channels.responseCh:
		// Response received, count as acknowledged
		acked.Add(1)
	}
}
