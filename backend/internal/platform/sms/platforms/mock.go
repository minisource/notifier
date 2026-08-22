package providers

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// MockClient is a no-op SMS client for local development and testing. Every
// send succeeds immediately — nothing ever leaves the process. Sent messages
// are kept in a small in-memory ring buffer (MockSent) so operators can
// verify what the provider would have received.
//
// Unlike real providers, MockClient implements RequestDescriber with the REAL
// values (recipient, OTP codes, tokens — nothing redacted). Combined with the
// content-redaction setting (default: mock providers are never redacted),
// provider-attempt logs therefore show the actual message content when the
// mock provider is used.
type MockClient struct {
	mu   sync.Mutex
	sent []MockSentMessage
}

// MockSentMessage is one message accepted by the mock client.
type MockSentMessage struct {
	To     string
	Params map[string]string
	At     time.Time
}

// mockSink is the package-level retention buffer shared by all mock clients
// (bounded, oldest dropped first). Tests and future tooling can read it via
// MockSent.
var (
	mockSink     = make([]MockSentMessage, 0, 100)
	mockSinkMu   sync.Mutex
	mockSinkMax  = 100
)

// GetMockClient creates a new mock SMS client.
func GetMockClient() *MockClient {
	return &MockClient{}
}

// SendMessage implements providers.SmsClient. It always succeeds and records
// the message for later inspection.
func (c *MockClient) SendMessage(param map[string]string, targetPhoneNumber ...string) error {
	record := MockSentMessage{
		To:     "",
		Params: cloneParams(param),
		At:     time.Now().UTC(),
	}
	if len(targetPhoneNumber) > 0 {
		record.To = targetPhoneNumber[0]
	}

	c.mu.Lock()
	c.sent = append(c.sent, record)
	if len(c.sent) > mockSinkMax {
		c.sent = c.sent[len(c.sent)-mockSinkMax:]
	}
	c.mu.Unlock()

	mockSinkMu.Lock()
	mockSink = append(mockSink, record)
	if len(mockSink) > mockSinkMax {
		mockSink = mockSink[len(mockSink)-mockSinkMax:]
	}
	mockSinkMu.Unlock()
	return nil
}

// Sent returns messages accepted by this client instance.
func (c *MockClient) Sent() []MockSentMessage {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]MockSentMessage, len(c.sent))
	copy(out, c.sent)
	return out
}

// MockSent returns the messages accepted by every mock client since the
// process started (most recent last, bounded to the last 100).
func MockSent() []MockSentMessage {
	mockSinkMu.Lock()
	defer mockSinkMu.Unlock()
	out := make([]MockSentMessage, len(mockSink))
	copy(out, mockSink)
	return out
}

// Check implements providers.HealthCheckable — a mock is always healthy.
func (c *MockClient) Check(ctx context.Context) error {
	return nil
}

// DescribeRequest implements providers.RequestDescriber. It returns the REAL
// outbound request the mock would "send" — method, URL, and form-encoded body
// with the actual values (OTP codes/tokens included, nothing redacted). The
// provider-attempt logger surfaces this verbatim so mock sends are fully
// observable.
func (c *MockClient) DescribeRequest(param map[string]string, targetPhoneNumber ...string) (method, requestURL, requestBody string) {
	method = "POST"

	v := url.Values{}
	keys := make([]string, 0, len(param))
	for k := range param {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v.Set(k, param[k])
	}
	if len(targetPhoneNumber) > 0 && targetPhoneNumber[0] != "" {
		v.Set("receptor", targetPhoneNumber[0])
	}

	return method, "mock://sms/send", v.Encode()
}

var (
	_ SmsClient        = (*MockClient)(nil)
	_ HealthCheckable  = (*MockClient)(nil)
	_ RequestDescriber = (*MockClient)(nil)
)

// cloneParams copies a params map so retained records never alias caller maps.
func cloneParams(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// String renders a sent message for logs/tests.
func (m MockSentMessage) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "to=%s", m.To)
	keys := make([]string, 0, len(m.Params))
	for k := range m.Params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, " %s=%q", k, m.Params[k])
	}
	return b.String()
}
