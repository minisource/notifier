package events

import (
	"testing"
	"time"

	"github.com/minisource/go-common/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// nopLogger implements logging.Logger without producing any output.
type nopLogger struct{}

func (nopLogger) Init() {}
func (nopLogger) Debug(cat logging.Category, sub logging.SubCategory, msg string, extra map[logging.ExtraKey]interface{}) {
}
func (nopLogger) Debugf(template string, args ...interface{}) {}
func (nopLogger) Info(cat logging.Category, sub logging.SubCategory, msg string, extra map[logging.ExtraKey]interface{}) {
}
func (nopLogger) Infof(template string, args ...interface{}) {}
func (nopLogger) Warn(cat logging.Category, sub logging.SubCategory, msg string, extra map[logging.ExtraKey]interface{}) {
}
func (nopLogger) Warnf(template string, args ...interface{}) {}
func (nopLogger) Error(cat logging.Category, sub logging.SubCategory, msg string, extra map[logging.ExtraKey]interface{}) {
}
func (nopLogger) Errorf(template string, args ...interface{}) {}
func (nopLogger) Fatal(cat logging.Category, sub logging.SubCategory, msg string, extra map[logging.ExtraKey]interface{}) {
}
func (nopLogger) Fatalf(template string, args ...interface{}) {}

func testLogger() logging.Logger {
	return nopLogger{}
}

func TestSubscribeAllReceivesPublishedEvent(t *testing.T) {
	bus := NewBus(testLogger())
	ch, unsubscribe := bus.Subscribe()
	defer unsubscribe()

	bus.Publish(TypeNotificationCreated, map[string]any{"id": "n1"})

	select {
	case ev := <-ch:
		assert.Equal(t, TypeNotificationCreated, ev.Type)
		assert.Equal(t, "n1", ev.Data.(map[string]any)["id"])
		assert.False(t, ev.Timestamp.IsZero())
	case <-time.After(2 * time.Second):
		t.Fatal("expected event on channel")
	}
}

func TestSubscribeFilteredSkipsOtherTypes(t *testing.T) {
	bus := NewBus(testLogger())
	ch, unsubscribe := bus.Subscribe(TypeDeliveryControlState)
	defer unsubscribe()

	bus.Publish(TypeNotificationCreated, nil)
	bus.Publish(TypeDeliveryControlState, map[string]any{"state": "paused"})

	select {
	case ev := <-ch:
		assert.Equal(t, TypeDeliveryControlState, ev.Type)
	case <-time.After(2 * time.Second):
		t.Fatal("expected delivery control event on channel")
	}

	// The notification event must not arrive.
	select {
	case ev := <-ch:
		t.Fatalf("received unexpected event %q", ev.Type)
	case <-time.After(100 * time.Millisecond):
		// ok
	}
}

func TestUnsubscribeStopsDelivery(t *testing.T) {
	bus := NewBus(testLogger())
	ch, unsubscribe := bus.Subscribe()
	unsubscribe()

	bus.Publish(TypeNotificationCreated, nil)

	// After unsubscribe the channel is closed — the closed-channel zero value
	// is delivered with ok=false, which consumers must handle.
	select {
	case _, ok := <-ch:
		assert.False(t, ok, "channel should be closed after unsubscribe")
	case <-time.After(100 * time.Millisecond):
		t.Fatal("expected closed channel after unsubscribe")
	}
}

func TestMultipleSubscribers(t *testing.T) {
	bus := NewBus(testLogger())
	ch1, unsub1 := bus.Subscribe()
	defer unsub1()
	ch2, unsub2 := bus.Subscribe()
	defer unsub2()

	bus.Publish(TypeQueueStats, map[string]any{"pending": 5})

	for _, ch := range []<-chan Event{ch1, ch2} {
		select {
		case ev := <-ch:
			assert.Equal(t, TypeQueueStats, ev.Type)
		case <-time.After(2 * time.Second):
			t.Fatal("expected event on both channels")
		}
	}
}

func TestPublishDoesNotBlockWithFullBuffer(t *testing.T) {
	bus := NewBus(testLogger())
	// Subscribe but never read — fills the buffer, then Publish must not block.
	_, unsubscribe := bus.Subscribe()
	defer unsubscribe()

	done := make(chan struct{})
	go func() {
		for i := 0; i < subscriberBuffer+10; i++ {
			bus.Publish(TypeNotificationCreated, nil)
		}
		close(done)
	}()

	select {
	case <-done:
		// ok — publish never blocked
	case <-time.After(2 * time.Second):
		t.Fatal("Publish blocked with a full subscriber buffer")
	}
}

func TestEventTimestampIsUTC(t *testing.T) {
	bus := NewBus(testLogger())
	ch, unsubscribe := bus.Subscribe()
	defer unsubscribe()

	bus.Publish(TypeWorkerStats, nil)

	select {
	case ev := <-ch:
		assert.Equal(t, time.UTC, ev.Timestamp.Location())
		assert.WithinDuration(t, time.Now(), ev.Timestamp, 5*time.Second)
	case <-time.After(2 * time.Second):
		t.Fatal("expected event on channel")
	}
}

func TestPublishNilBusEventsSafe(t *testing.T) {
	// NewBus with no-op logger must never panic on any payload shape.
	bus := NewBus(testLogger())
	ch, unsubscribe := bus.Subscribe()
	defer unsubscribe()

	require.NotPanics(t, func() {
		bus.Publish(TypeNotificationCreated, nil)
		bus.Publish(TypeAdminConfig, "not-a-map")
		bus.Publish(TypeProviderHealth, map[string]any{"status": "ok"})
	})

	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("expected at least one event")
	}
}
