package worker

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/minisource/go-common/logging"
	"github.com/minisource/notifier/config"
	"github.com/minisource/notifier/internal/events"
	"github.com/minisource/notifier/internal/models"
)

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

func newTestWorker(bus *events.Bus) *NotificationWorker {
	cfg := &config.Config{}
	cfg.Worker.QueueSize = 10
	cfg.Worker.NumWorkers = 1
	w := NewNotificationWorker(cfg, nopLogger{}, nil, nil, nil, nil, nil, nil, nil, nil)
	w.SetEventBus(bus)
	return w
}

// TestPublishStatusEmitsBusEvent verifies the worker's status publish path
// reaches the realtime bus with a sanitized payload (id + status only).
func TestPublishStatusEmitsBusEvent(t *testing.T) {
	bus := events.NewBus(nopLogger{})
	defer bus.Close()

	ch, unsubscribe := bus.Subscribe(events.TypeNotificationStatus)
	defer unsubscribe()

	w := newTestWorker(bus)
	id := uuid.New()

	w.publishStatus(id, models.NotificationStatusSent)

	select {
	case ev := <-ch:
		if ev.Type != events.TypeNotificationStatus {
			t.Fatalf("expected %s, got %s", events.TypeNotificationStatus, ev.Type)
		}
		data, ok := ev.Data.(map[string]any)
		if !ok {
			t.Fatalf("expected map payload, got %T", ev.Data)
		}
		if data["id"] != id {
			t.Fatalf("expected id %s in payload, got %v", id, data["id"])
		}
		if data["status"] != models.NotificationStatusSent {
			t.Fatalf("expected status %s, got %v", models.NotificationStatusSent, data["status"])
		}
		if _, hasBody := data["body"]; hasBody {
			t.Fatal("payload must not contain a body field")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for status_changed event")
	}
}

// TestPublishStatusNilBusSafe verifies publishStatus is a no-op without a bus.
func TestPublishStatusNilBusSafe(t *testing.T) {
	w := newTestWorker(nil)
	id := uuid.New()
	w.publishStatus(id, models.NotificationStatusSent) // must not panic
}
