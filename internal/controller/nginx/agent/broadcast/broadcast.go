package broadcast

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/nginx/agent/v3/api/grpc/mpi/v1"
	"k8s.io/apimachinery/pkg/util/uuid"
)

//go:generate go tool moq -skip-ensure -pkg broadcastfakes -out broadcastfakes/fake_broadcaster.go . Broadcaster

// Broadcaster defines an interface for consumers to subscribe to File updates.
type Broadcaster interface {
	Subscribe(onTimeout func()) SubscriberChannels
	Send(NginxAgentMessage) bool
	CancelSubscription(string)
}

// SubscriberChannels are the channels sent to the subscriber to listen and respond on.
// The ID is used for map lookup to delete a subscriber when it's gone.
type SubscriberChannels struct {
	ListenCh   <-chan NginxAgentMessage
	ResponseCh chan<- struct{}
	Done       <-chan struct{}
	TimedOut   <-chan struct{}
	ID         string
}

// storedChannels are the same channels used in the SubscriberChannels, but reverse direction.
// These are used to store the channels for the broadcaster to send and listen on,
// and can be looked up in the map using the same ID.
type storedChannels struct {
	listenCh chan<- NginxAgentMessage
	// registered is closed after this subscription is visible to the publisher.
	registered chan struct{}
	// responseCh is only received from by the broadcaster; subscribers send on it to signal completion.
	responseCh <-chan struct{}
	timedOut   chan struct{}
	// listenerCtx is used to unblock the publisher if a listener unsubscribes or if the broadcaster is shutting
	// down. It is a child of the broadcaster context, so it will also be canceled on shutdown.
	listenerCtx context.Context
	cancel      context.CancelFunc
	onTimeout   func()
	id          string
}

// DeploymentBroadcaster sends out a signal when an nginx Deployment has updated
// configuration files. The signal is received by any agent Subscription that cares
// about this Deployment. The agent Subscription will then send a response of whether or not
// the configuration was successfully applied.
type DeploymentBroadcaster struct {
	publishCh chan NginxAgentMessage
	subCh     chan storedChannels
	unsubCh   chan string
	listeners map[string]storedChannels
	// doneCh carries the number of listeners that acknowledged the in-flight message once
	// publishing completes
	doneCh chan int32
	// broadcasterCtx is the main context for the broadcaster, which is canceled on shutdown.
	// It is the parent context for all listener contexts.
	broadcasterCtx    context.Context
	broadcasterCancel context.CancelFunc
	ackTimeout        time.Duration
	// mu protects the listeners map. It is needed for concurrent access to
	// the listeners map in the publisher and subscriber goroutines.
	mu sync.RWMutex
}

const defaultAckTimeout = 35 * time.Second

// BroadcasterOption configures a DeploymentBroadcaster.
type BroadcasterOption func(*DeploymentBroadcaster)

// WithAckTimeout configures the maximum time the broadcaster waits for each listener
// to receive and acknowledge a message before canceling that listener's subscription.
func WithAckTimeout(timeout time.Duration) BroadcasterOption {
	return func(b *DeploymentBroadcaster) {
		if timeout > 0 {
			b.ackTimeout = timeout
		}
	}
}

// NewDeploymentBroadcaster returns a new instance of a DeploymentBroadcaster.
func NewDeploymentBroadcaster(ctx context.Context, opts ...BroadcasterOption) *DeploymentBroadcaster {
	broadcasterCtx, broadcasterCancel := context.WithCancel(ctx)

	broadcaster := &DeploymentBroadcaster{
		listeners:         make(map[string]storedChannels),
		publishCh:         make(chan NginxAgentMessage),
		subCh:             make(chan storedChannels),
		unsubCh:           make(chan string),
		doneCh:            make(chan int32),
		broadcasterCtx:    broadcasterCtx,
		broadcasterCancel: broadcasterCancel,
		ackTimeout:        defaultAckTimeout,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(broadcaster)
		}
	}

	go broadcaster.subscriber()
	go broadcaster.publisher()

	return broadcaster
}

func (b *DeploymentBroadcaster) cancelAndRemoveListener(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if channels, exists := b.listeners[id]; exists {
		channels.cancel()
		delete(b.listeners, id)
	}
}

// Subscribe allows a listener to subscribe to broadcast messages. It returns the channel
// to listen on for messages, as well as a channel to respond on. The timeout
// callback runs synchronously before eviction is reported to the subscriber or sender.
func (b *DeploymentBroadcaster) Subscribe(onTimeout func()) SubscriberChannels {
	listenCh := make(chan NginxAgentMessage)
	responseCh := make(chan struct{})
	timedOut := make(chan struct{})
	id := string(uuid.NewUUID())
	// Create listener context as child of broadcaster context

	listenerCtx, cancel := context.WithCancel(b.broadcasterCtx)

	subscriberChans := SubscriberChannels{
		ID:         id,
		ListenCh:   listenCh,
		ResponseCh: responseCh,
		Done:       listenerCtx.Done(),
		TimedOut:   timedOut,
	}
	storedChans := storedChannels{
		id:          id,
		listenCh:    listenCh,
		responseCh:  responseCh,
		timedOut:    timedOut,
		registered:  make(chan struct{}),
		listenerCtx: listenerCtx,
		cancel:      cancel,
		onTimeout:   onTimeout,
	}

	select {
	case <-b.broadcasterCtx.Done():
		// Broadcaster is shutting down or already shut down. Returns channels so the caller
		// can still interact with them while shutting down.
		return subscriberChans
	case b.subCh <- storedChans:
	}

	// Receiving the registration request does not mean the subscriber
	// goroutine has inserted it into the map yet. Do not let the caller start
	// a broadcast until that subscription is visible.
	select {
	case <-storedChans.registered:
	case <-b.broadcasterCtx.Done():
	}

	return subscriberChans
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

// CancelSubscription removes a Subscriber from the channel list.
func (b *DeploymentBroadcaster) CancelSubscription(id string) {
	select {
	case b.unsubCh <- id:
	case <-b.broadcasterCtx.Done():
		// Broadcaster is shutting down or already shut down; avoid blocking send.
		return
	}
}

// subscriber handles subscription management and stop conditions. It is responsible for cleaning up resources
// on shutdown/function return, specifically by canceling the broadcaster context (and thus all listener
// contexts) to unblock any pending publisher goroutines.
func (b *DeploymentBroadcaster) subscriber() {
	// Canceling the broadcaster context will cancel all listener contexts since they are children,
	// which will unblock any publishers waiting on those contexts.
	defer b.broadcasterCancel()

	for {
		select {
		case <-b.broadcasterCtx.Done():
			return
		case channels := <-b.subCh:
			b.mu.Lock()
			b.listeners[channels.id] = channels
			b.mu.Unlock()
			close(channels.registered)
		case id := <-b.unsubCh:
			b.cancelAndRemoveListener(id)
		}
	}
}

// publisher handles message publishing.
func (b *DeploymentBroadcaster) publisher() {
	// Due to the split between the subscription management and publishing,
	// every blocking select in this function needs a way to be unblocked
	// by the subscriber function.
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
	timer := time.NewTimer(b.ackTimeout)
	defer timer.Stop()

	select {
	case <-channels.listenerCtx.Done():
		return
	case <-b.broadcasterCtx.Done():
		return
	case <-timer.C:
		b.evictTimedOutListener(channels)
		return
	case channels.listenCh <- msg:
		// Message sent successfully, now wait for response in next select
	}

	select {
	case <-channels.listenerCtx.Done():
		return
	case <-b.broadcasterCtx.Done():
		return
	case <-timer.C:
		b.evictTimedOutListener(channels)
		return
	case <-channels.responseCh:
		// Response received, count as acknowledged
		acked.Add(1)
	}
}

func (b *DeploymentBroadcaster) evictTimedOutListener(channels storedChannels) {
	var evicted storedChannels
	var ok bool
	b.mu.Lock()
	if b.broadcasterCtx.Err() == nil {
		if evicted, ok = b.listeners[channels.id]; ok {
			delete(b.listeners, channels.id)
		}
	}
	b.mu.Unlock()

	if !ok {
		return
	}

	// Record the timeout before notifying the subscriber so the subscriber immediately
	// observes the timeout record upon waking from TimedOut or Done.
	if evicted.onTimeout != nil {
		evicted.onTimeout()
	}

	close(evicted.timedOut)
	evicted.cancel()
}
