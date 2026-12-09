package broadcast_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	. "github.com/onsi/gomega"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/broadcast"
)

func TestSubscribe(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	broadcaster := broadcast.NewDeploymentBroadcaster(t.Context())

	subscriber := broadcaster.Subscribe()
	g.Expect(subscriber.ID).NotTo(BeEmpty())

	// Give time for subscription to be processed by the subscriber goroutine
	time.Sleep(10 * time.Millisecond)

	message := broadcast.NginxAgentMessage{
		ConfigVersion: "v1",
		Type:          broadcast.ConfigApplyRequest,
	}

	sendDone := make(chan bool)
	go func() {
		result := broadcaster.Send(message)
		sendDone <- result
	}()

	// Subscriber should receive the message
	g.Eventually(subscriber.ListenCh).Should(Receive(Equal(message)))

	// Send response to complete the broadcast
	subscriber.ResponseCh <- struct{}{}

	// Send should complete and return true
	g.Eventually(sendDone).Should(Receive(BeTrue()))
}

func TestSubscribe_MultipleListeners(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	broadcaster := broadcast.NewDeploymentBroadcaster(t.Context())

	subscriber1 := broadcaster.Subscribe()
	subscriber2 := broadcaster.Subscribe()

	g.Expect(subscriber1.ID).NotTo(BeEmpty())
	g.Expect(subscriber2.ID).NotTo(BeEmpty())

	// Give time for both subscriptions to be processed by the subscriber goroutine
	time.Sleep(10 * time.Millisecond)

	message := broadcast.NginxAgentMessage{
		ConfigVersion: "v1",
		Type:          broadcast.ConfigApplyRequest,
	}

	sendDone := make(chan bool)
	go func() {
		result := broadcaster.Send(message)
		sendDone <- result
	}()

	// Both subscribers should receive the message
	g.Eventually(subscriber1.ListenCh).Should(Receive(Equal(message)))
	g.Eventually(subscriber2.ListenCh).Should(Receive(Equal(message)))

	// Send responses to complete the broadcast
	subscriber1.ResponseCh <- struct{}{}
	subscriber2.ResponseCh <- struct{}{}

	// Send should complete and return true
	g.Eventually(sendDone).Should(Receive(BeTrue()))
}

func TestSubscribe_NoListeners(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	broadcaster := broadcast.NewDeploymentBroadcaster(t.Context())

	message := broadcast.NginxAgentMessage{
		ConfigVersion: "v1",
		Type:          broadcast.ConfigApplyRequest,
	}

	result := broadcaster.Send(message)
	g.Expect(result).To(BeFalse())
}

func TestCancelSubscription(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	broadcaster := broadcast.NewDeploymentBroadcaster(t.Context())

	subscriber := broadcaster.Subscribe()
	g.Expect(subscriber.ID).NotTo(BeEmpty())

	broadcaster.CancelSubscription(subscriber.ID)

	message := broadcast.NginxAgentMessage{
		ConfigVersion: "v1",
		Type:          broadcast.ConfigApplyRequest,
	}

	result := broadcaster.Send(message)
	g.Expect(result).To(BeFalse())

	g.Consistently(subscriber.ListenCh).ShouldNot(Receive())
}

func TestShutdown_MessagesIgnoredAfterContextCancel(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	ctx, cancel := context.WithCancel(context.Background())
	broadcaster := broadcast.NewDeploymentBroadcaster(ctx)

	subscriber := broadcaster.Subscribe()
	g.Expect(subscriber.ID).NotTo(BeEmpty())

	message := broadcast.NginxAgentMessage{
		ConfigVersion: "v1",
		Type:          broadcast.ConfigApplyRequest,
	}

	// Cancel context to shut down broadcaster
	cancel()

	sendDone := make(chan bool)
	go func() {
		// Send message after shutdown
		result := broadcaster.Send(message)
		sendDone <- result
	}()

	// Send should return false because broadcaster is shut down
	g.Eventually(sendDone).Should(Receive(BeFalse()))

	// Message should NOT reach subscriber during shutdown
	g.Consistently(subscriber.ListenCh, "100ms").ShouldNot(Receive())
}

func TestShutdown_ContextCancelAfterListenerReceivedMessage(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	ctx, cancel := context.WithCancel(context.Background())
	broadcaster := broadcast.NewDeploymentBroadcaster(ctx)

	subscriber := broadcaster.Subscribe()
	g.Expect(subscriber.ID).NotTo(BeEmpty())

	// Give time for subscription to be processed by the subscriber goroutine
	time.Sleep(10 * time.Millisecond)

	message := broadcast.NginxAgentMessage{
		ConfigVersion: "v1",
		Type:          broadcast.ConfigApplyRequest,
	}

	sendDone := make(chan bool)
	go func() {
		// Start sending a message
		result := broadcaster.Send(message)
		sendDone <- result
	}()

	// Wait for message to be received
	g.Eventually(subscriber.ListenCh).Should(Receive(Equal(message)))

	// Cancel context to shut down broadcaster while publisher is waiting for response
	cancel()

	// Returns false because the broadcaster context is canceled while the
	// publisher is waiting for the response
	g.Eventually(sendDone).Should(Receive(BeFalse()))
}

func TestCancelSubscription_UnblocksPublisherListenerReceivedMessage(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	broadcaster := broadcast.NewDeploymentBroadcaster(t.Context())

	subscriber := broadcaster.Subscribe()
	g.Expect(subscriber.ID).NotTo(BeEmpty())

	// Give time for subscription to be processed by the subscriber goroutine
	time.Sleep(10 * time.Millisecond)

	message := broadcast.NginxAgentMessage{
		ConfigVersion: "v1",
		Type:          broadcast.ConfigApplyRequest,
	}

	sendDone := make(chan bool)
	go func() {
		// Start sending a message
		result := broadcaster.Send(message)
		sendDone <- result
	}()

	// Wait for message to be received
	g.Eventually(subscriber.ListenCh).Should(Receive(Equal(message)))

	// Cancel subscription while publisher is waiting for response
	broadcaster.CancelSubscription(subscriber.ID)

	// Returns false because listener context was canceled while the publisher was waiting
	// for the response (after the message was received)
	g.Eventually(sendDone).Should(Receive(BeFalse()))
}

func TestCancelSubscription_UnblocksPublisherListenerDidNotReceiveMessage(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	broadcaster := broadcast.NewDeploymentBroadcaster(t.Context())

	subscriber := broadcaster.Subscribe()
	g.Expect(subscriber.ID).NotTo(BeEmpty())

	message := broadcast.NginxAgentMessage{
		ConfigVersion: "v1",
		Type:          broadcast.ConfigApplyRequest,
	}

	sendDone := make(chan bool)
	go func() {
		// Start sending a message
		result := broadcaster.Send(message)
		sendDone <- result
	}()

	// Cancel subscription before publisher can send message to listenCh
	//
	// Note: Technically the publisher can receive the message before cancellation
	// due to goroutine scheduling, but the immediate cancellation following the
	// send should make it unlikely that the message is sent to the listenCh before cancellation.
	// However, in both situations where the message is received or not received, the cancellation
	// should unblock the publisher and allow Send to complete.
	broadcaster.CancelSubscription(subscriber.ID)

	// Returns false because listener context was canceled before message was received
	g.Eventually(sendDone).Should(Receive(BeFalse()))
}

func TestSend_TimesOutStalledListenerOnResponse(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	broadcaster := broadcast.NewDeploymentBroadcaster(t.Context(), broadcast.WithAckTimeout(100*time.Millisecond))

	stalled := broadcaster.Subscribe()
	healthy := broadcaster.Subscribe()
	time.Sleep(30 * time.Millisecond)

	// Healthy listener acknowledges every message; stalled listener reads ListenCh but never responds.
	go func() {
		for {
			select {
			case <-t.Context().Done():
				return
			case <-healthy.ListenCh:
				healthy.ResponseCh <- struct{}{}
			}
		}
	}()
	go func() {
		select {
		case <-t.Context().Done():
		case <-stalled.ListenCh:
		}
	}()

	msg := broadcast.NginxAgentMessage{
		ConfigVersion: "v1",
		Type:          broadcast.ConfigApplyRequest,
	}

	sendDone := make(chan bool, 1)
	go func() {
		sendDone <- broadcaster.Send(msg)
	}()

	// Healthy listener acks while stalled listener times out and is evicted.
	g.Eventually(sendDone, time.Second).Should(Receive(BeTrue()))
	g.Expect(stalled.TimedOut).To(BeClosed())
	g.Expect(stalled.Done).To(BeClosed())

	// Subsequent Send should complete immediately because the stalled listener was removed.
	secondDone := make(chan bool, 1)
	go func() {
		secondDone <- broadcaster.Send(broadcast.NginxAgentMessage{
			ConfigVersion: "v2",
			Type:          broadcast.ConfigApplyRequest,
		})
	}()
	g.Eventually(secondDone, time.Second).Should(Receive(BeTrue()))
}

func TestSend_TimesOutSoleStalledListenerReturnsFalse(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	broadcaster := broadcast.NewDeploymentBroadcaster(t.Context(), broadcast.WithAckTimeout(100*time.Millisecond))

	// Subscriber never reads ListenCh.
	stalled := broadcaster.Subscribe()
	time.Sleep(30 * time.Millisecond)

	sendDone := make(chan bool, 1)
	go func() {
		sendDone <- broadcaster.Send(broadcast.NginxAgentMessage{
			ConfigVersion: "v1",
			Type:          broadcast.ConfigApplyRequest,
		})
	}()

	g.Eventually(sendDone, time.Second).Should(Receive(BeFalse()))
	g.Expect(stalled.TimedOut).To(BeClosed())
	g.Expect(stalled.Done).To(BeClosed())
}

func TestSend_OnTimeoutSynchronousAndNotCalledOnUnsubscribe(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	var timeoutCalls atomic.Int32
	broadcaster := broadcast.NewDeploymentBroadcaster(
		t.Context(),
		broadcast.WithAckTimeout(80*time.Millisecond),
		broadcast.WithOnTimeout(func(string) {
			timeoutCalls.Add(1)
		}),
	)

	// Subscribed listener that never reads ListenCh should be evicted synchronously before Send returns.
	stalled := broadcaster.Subscribe()
	// Subscribed listener that unsubscribes before Send must not trigger onTimeout.
	unsubbed := broadcaster.Subscribe()
	time.Sleep(25 * time.Millisecond)
	broadcaster.CancelSubscription(unsubbed.ID)
	g.Eventually(unsubbed.Done, time.Second).Should(BeClosed())

	applied := broadcaster.Send(broadcast.NginxAgentMessage{
		ConfigVersion: "v1",
		Type:          broadcast.ConfigApplyRequest,
	})
	g.Expect(applied).To(BeFalse())
	// onTimeout must already have run synchronously before Send returned.
	g.Expect(timeoutCalls.Load()).To(Equal(int32(1)))
	g.Expect(stalled.TimedOut).To(BeClosed())
	g.Expect(stalled.Done).To(BeClosed())
	g.Expect(unsubbed.TimedOut).ToNot(BeClosed())
}

func TestSend_OnTimeoutRunsBeforeSubscriberNotified(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	var recorded atomic.Bool
	broadcaster := broadcast.NewDeploymentBroadcaster(
		t.Context(),
		broadcast.WithAckTimeout(60*time.Millisecond),
		broadcast.WithOnTimeout(func(string) {
			// Delay slightly so any buggy notify-before-record ordering fails deterministically.
			time.Sleep(25 * time.Millisecond)
			recorded.Store(true)
		}),
	)

	stalled := broadcaster.Subscribe()
	time.Sleep(25 * time.Millisecond)

	seenRecorded := make(chan bool, 1)
	go func() {
		select {
		case <-stalled.TimedOut:
			seenRecorded <- recorded.Load()
		case <-stalled.Done:
			seenRecorded <- recorded.Load()
		}
	}()

	applied := broadcaster.Send(broadcast.NginxAgentMessage{
		ConfigVersion: "v1",
		Type:          broadcast.ConfigApplyRequest,
	})
	g.Expect(applied).To(BeFalse())
	g.Eventually(seenRecorded, time.Second).Should(Receive(BeTrue()))
	g.Expect(stalled.TimedOut).To(BeClosed())
	g.Expect(stalled.Done).To(BeClosed())
}
