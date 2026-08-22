package providers

import (
	"context"
	"net/url"
	"testing"

	"github.com/minisource/notifier/internal/platform/ismock"
)

func TestMockClientSendSucceedsAndRecords(t *testing.T) {
	c := GetMockClient()
	params := map[string]string{"code": "123456", "message": "Your code is 123456"}

	if err := c.SendMessage(params, "+989121234567"); err != nil {
		t.Fatalf("mock send must never fail, got: %v", err)
	}

	sent := c.Sent()
	if len(sent) != 1 {
		t.Fatalf("expected 1 recorded message, got %d", len(sent))
	}
	if sent[0].To != "+989121234567" {
		t.Errorf("recorded recipient = %q, want +989121234567", sent[0].To)
	}
	if sent[0].Params["code"] != "123456" {
		t.Errorf("recorded params missing the OTP code: %v", sent[0].Params)
	}
}

func TestMockClientDescribeRequestReturnsRealValues(t *testing.T) {
	c := GetMockClient()
	params := map[string]string{"code": "4321", "token": "4321"}

	method, reqURL, reqBody := c.DescribeRequest(params, "+989121234567")
	if method != "POST" {
		t.Errorf("method = %q, want POST", method)
	}
	if reqURL != "mock://sms/send" {
		t.Errorf("url = %q, want mock://sms/send", reqURL)
	}

	vals, err := url.ParseQuery(reqBody)
	if err != nil {
		t.Fatalf("body is not a valid query string: %v", err)
	}
	// Mock request descriptions are NEVER redacted — OTP values stay visible.
	if vals.Get("code") != "4321" {
		t.Errorf("code = %q, want the real value 4321", vals.Get("code"))
	}
	if vals.Get("receptor") != "+989121234567" {
		t.Errorf("receptor = %q, want the real recipient", vals.Get("receptor"))
	}
}

func TestMockClientHealthCheckAlwaysHealthy(t *testing.T) {
	c := GetMockClient()
	if err := c.Check(context.Background()); err != nil {
		t.Fatalf("mock health check must always pass, got: %v", err)
	}
}

func TestIsMockNameMatching(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"mock", true},
		{"mock-sms", true},
		{"mock_email", true},
		{"Mock SMS", true},
		{"MOCK", true},
		{"kavenegar", false},
		{"smtp", false},
		{"", false},
	}
	for _, tc := range cases {
		got := ismock.IsMock(tc.name)
		if got != tc.want {
			t.Errorf("ismock.IsMock(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}
