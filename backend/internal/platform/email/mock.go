package email

import (
	"context"
	"sync"
)

// MockClient is a no-op email client for local development and testing. Every
// send succeeds immediately — nothing ever leaves the process. Sent messages
// are retained in a small in-memory ring buffer (MockEmailSent) so operators
// can verify what the provider would have sent.
type MockClient struct {
	mu   sync.Mutex
	sent []MockEmailMessage
}

// MockEmailMessage is one message accepted by the mock email client.
type MockEmailMessage struct {
	To      string
	Subject string
	Body    string
	IsHTML  bool
}

const mockEmailMax = 100

var (
	mockEmailSink   = make([]MockEmailMessage, 0, mockEmailMax)
	mockEmailSinkMu sync.Mutex
)

// NewMockEmailClient creates a new mock email client.
func NewMockEmailClient() *MockClient {
	return &MockClient{}
}

// SendEmail implements EmailClient. It always succeeds and records the message.
func (c *MockClient) SendEmail(to, subject, body string, isHTML bool) error {
	record := MockEmailMessage{To: to, Subject: subject, Body: body, IsHTML: isHTML}

	c.mu.Lock()
	c.sent = append(c.sent, record)
	if len(c.sent) > mockEmailMax {
		c.sent = c.sent[len(c.sent)-mockEmailMax:]
	}
	c.mu.Unlock()

	mockEmailSinkMu.Lock()
	mockEmailSink = append(mockEmailSink, record)
	if len(mockEmailSink) > mockEmailMax {
		mockEmailSink = mockEmailSink[len(mockEmailSink)-mockEmailMax:]
	}
	mockEmailSinkMu.Unlock()
	return nil
}

// Sent returns messages accepted by this client instance.
func (c *MockClient) Sent() []MockEmailMessage {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]MockEmailMessage, len(c.sent))
	copy(out, c.sent)
	return out
}

// MockEmailSent returns messages accepted by every mock email client since the
// process started (most recent last, bounded to the last 100).
func MockEmailSent() []MockEmailMessage {
	mockEmailSinkMu.Lock()
	defer mockEmailSinkMu.Unlock()
	out := make([]MockEmailMessage, len(mockEmailSink))
	copy(out, mockEmailSink)
	return out
}

// Check implements HealthCheckable — a mock is always healthy.
func (c *MockClient) Check(ctx context.Context) error {
	return nil
}

var (
	_ EmailClient     = (*MockClient)(nil)
	_ HealthCheckable = (*MockClient)(nil)
)
