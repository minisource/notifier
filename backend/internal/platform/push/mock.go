package push

import (
	"context"
	"sync"
)

// MockClient is a no-op push client for local development and testing. Every
// send succeeds immediately — nothing ever leaves the process. Sent pushes are
// retained in a small in-memory ring buffer (MockPushSent) so operators can
// verify what the provider would have sent.
type MockClient struct {
	mu   sync.Mutex
	sent []MockPushMessage
}

// MockPushMessage is one push accepted by the mock push client.
type MockPushMessage struct {
	DeviceToken string
	Title       string
	Body        string
	Data        map[string]string
}

const mockPushMax = 100

var (
	mockPushSink   = make([]MockPushMessage, 0, mockPushMax)
	mockPushSinkMu sync.Mutex
)

// NewMockPushClient creates a new mock push client.
func NewMockPushClient() *MockClient {
	return &MockClient{}
}

// SendPush implements PushClient. It always succeeds and records the message.
func (c *MockClient) SendPush(deviceToken, title, body string, data map[string]string) error {
	record := MockPushMessage{DeviceToken: deviceToken, Title: title, Body: body, Data: data}

	c.mu.Lock()
	c.sent = append(c.sent, record)
	if len(c.sent) > mockPushMax {
		c.sent = c.sent[len(c.sent)-mockPushMax:]
	}
	c.mu.Unlock()

	mockPushSinkMu.Lock()
	mockPushSink = append(mockPushSink, record)
	if len(mockPushSink) > mockPushMax {
		mockPushSink = mockPushSink[len(mockPushSink)-mockPushMax:]
	}
	mockPushSinkMu.Unlock()
	return nil
}

// Sent returns messages accepted by this client instance.
func (c *MockClient) Sent() []MockPushMessage {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]MockPushMessage, len(c.sent))
	copy(out, c.sent)
	return out
}

// MockPushSent returns pushes accepted by every mock push client since the
// process started (most recent last, bounded to the last 100).
func MockPushSent() []MockPushMessage {
	mockPushSinkMu.Lock()
	defer mockPushSinkMu.Unlock()
	out := make([]MockPushMessage, len(mockPushSink))
	copy(out, mockPushSink)
	return out
}

// Check implements HealthCheckable — a mock is always healthy.
func (c *MockClient) Check(ctx context.Context) error {
	return nil
}

var (
	_ PushClient     = (*MockClient)(nil)
	_ HealthCheckable = (*MockClient)(nil)
)
