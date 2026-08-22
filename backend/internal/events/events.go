// Package events provides a small in-process publish/subscribe bus for
// sanitized admin realtime events.
//
// The bus is intentionally minimal: it is a typed fan-out hub used by the
// SSE admin-events endpoint. Services publish lightweight, sanitized payloads
// (IDs + safe metadata — never OTP/token/body/recipient). The frontend
// invalidates React Query keys on these events and refetches full records
// through the existing REST API.
//
// Cross-instance fan-out (Postgres LISTEN/NOTIFY or Redis Pub/Sub) is a
// follow-up phase; the in-process bus covers single-instance deployments.
package events

import (
	"sync"
	"time"

	"github.com/minisource/go-common/logging"
)

// Event types — keep stable, the frontend registry maps them to query keys.
const (
	TypeNotificationCreated  = "notification.created"
	TypeNotificationStatus   = "notification.status_changed"
	TypeQueueStats           = "queue.stats_changed"
	TypeWorkerStats          = "worker.stats_changed"
	TypeDeliveryControlState = "delivery_control.state_changed"
	TypeProviderHealth       = "provider.health_changed"
	TypeProviderBalance      = "provider.balance_changed"
	TypeAdminConfig          = "admin.config_changed"
)

// Event is a sanitized admin event pushed to connected SSE clients.
type Event struct {
	Type      string    `json:"type"`
	Data      any       `json:"data,omitempty"`
	Timestamp time.Time `json:"time"`
}

const subscriberBuffer = 128

type subscriber struct {
	ch    chan Event
	types map[string]struct{} // empty = all types
}

// Bus is a non-blocking in-process fan-out hub.
type Bus struct {
	mu     sync.RWMutex
	subs   map[*subscriber]struct{}
	logger logging.Logger
}

// NewBus creates an empty bus.
func NewBus(logger logging.Logger) *Bus {
	return &Bus{
		subs:   make(map[*subscriber]struct{}),
		logger: logger,
	}
}

// Subscribe registers a subscriber for the given event types. An empty
// types list subscribes to all events. Returns a receive-only channel and an
// unsubscribe function that must be called when the subscriber is done.
func (b *Bus) Subscribe(types ...string) (<-chan Event, func()) {
	s := &subscriber{
		ch:    make(chan Event, subscriberBuffer),
		types: make(map[string]struct{}, len(types)),
	}
	for _, t := range types {
		s.types[t] = struct{}{}
	}

	b.mu.Lock()
	b.subs[s] = struct{}{}
	b.mu.Unlock()

	return s.ch, func() {
		b.mu.Lock()
		if _, ok := b.subs[s]; ok {
			delete(b.subs, s)
			close(s.ch)
		}
		b.mu.Unlock()
	}
}

// Publish broadcasts an event to all matching subscribers without blocking
// the caller. Subscribers whose buffer is full are dropped (slow consumer)
// rather than stalling the hot path (worker, provider sends).
func (b *Bus) Publish(typ string, data any) {
	ev := Event{
		Type:      typ,
		Data:      data,
		Timestamp: time.Now().UTC(),
	}

	b.mu.RLock()
	for s := range b.subs {
		if len(s.types) > 0 {
			if _, ok := s.types[typ]; !ok {
				continue
			}
		}
		select {
		case s.ch <- ev:
		default:
			b.logger.Warn(logging.Internal, logging.Api, "Realtime subscriber buffer full, dropping event", map[logging.ExtraKey]interface{}{
				"type": typ,
			})
		}
	}
	b.mu.RUnlock()
}

// Close terminates every subscriber (closing their channels) so blocked SSE
// handlers exit promptly during shutdown. Safe to call multiple times.
func (b *Bus) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for s := range b.subs {
		delete(b.subs, s)
		close(s.ch)
	}
}

// Len returns the number of active subscribers (mainly for tests).
func (b *Bus) Len() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subs)
}
