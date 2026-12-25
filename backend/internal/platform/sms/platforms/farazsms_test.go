package providers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestFarazSMSClient(srv *httptest.Server, apiKey, template, sender string) *FarazSMSClient {
	return &FarazSMSClient{
		apiKey:     apiKey,
		template:   template,
		sender:     sender,
		baseURL:    srv.URL,
		httpClient: srv.Client(),
	}
}

func writeFarazSMSJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

func TestFarazSMSClient_DefaultBaseURL(t *testing.T) {
	c, err := GetFarazSMSClient("key", "", "90008361")
	require.NoError(t, err)
	assert.Equal(t, "https://api.farazsms.com", c.base())
}

func TestFarazSMSClient_SimpleSend_HeadersAndPayload(t *testing.T) {
	var gotMethod, gotPath, gotAPIKey, gotContentType, gotAccept string
	var payload map[string]interface{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAPIKey = r.Header.Get("Api-Key")
		gotContentType = r.Header.Get("Content-Type")
		gotAccept = r.Header.Get("Accept")
		raw, _ := io.ReadAll(r.Body)
		require.NoError(t, json.Unmarshal(raw, &payload))
		writeFarazSMSJSON(w, http.StatusOK, `{"status":"success","message":"","data":{"id":1,"type":"simple","status":"in-queue"}}`)
	}))
	defer srv.Close()

	c := newTestFarazSMSClient(srv, "test-api-key", "", "90008361")
	err := c.SendMessage(map[string]string{"message": "Hello World"}, "+989120000000")
	require.NoError(t, err)

	assert.Equal(t, http.MethodPost, gotMethod)
	assert.Equal(t, "/ws/v1/sms/simple", gotPath)
	assert.Equal(t, "test-api-key", gotAPIKey)
	assert.Equal(t, "application/json", gotContentType)
	assert.Equal(t, "application/json", gotAccept)
	assert.Equal(t, "Hello World", payload["text"])
	assert.Equal(t, "90008361", payload["line_number"])
	assert.Equal(t, "english", payload["number_format"])
	recipients, ok := payload["recipients"].([]interface{})
	require.True(t, ok)
	require.Len(t, recipients, 1)
	assert.Equal(t, "09120000000", recipients[0])
}

func TestFarazSMSClient_SimpleSend_UsesBodyFallback(t *testing.T) {
	var gotText string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload farazSMSSimpleRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		gotText = payload.Text
		writeFarazSMSJSON(w, http.StatusOK, `{"status":"success","message":"","data":{"id":1}}`)
	}))
	defer srv.Close()

	c := newTestFarazSMSClient(srv, "key", "", "90008361")
	require.NoError(t, c.SendMessage(map[string]string{"body": "From body"}, "09120000000"))
	assert.Equal(t, "From body", gotText)
}

func TestFarazSMSClient_PatternSend_HeadersAndPayload(t *testing.T) {
	var gotPath, gotAPIKey, gotContentType, gotAccept string
	var payload map[string]interface{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAPIKey = r.Header.Get("Api-Key")
		gotContentType = r.Header.Get("Content-Type")
		gotAccept = r.Header.Get("Accept")
		raw, _ := io.ReadAll(r.Body)
		require.NoError(t, json.Unmarshal(raw, &payload))
		writeFarazSMSJSON(w, http.StatusOK, `{"status":"success","message":"","data":{"id":2,"type":"pattern","status":"in-queue"}}`)
	}))
	defer srv.Close()

	c := newTestFarazSMSClient(srv, "pattern-key", "SJ3FgPrE0C", "50002178584000")
	err := c.SendMessage(map[string]string{
		"code":  "123456",
		"token": "123456",
		"name":  "Ada",
	}, "09120000000")
	require.NoError(t, err)

	assert.Equal(t, "/ws/v1/sms/pattern", gotPath)
	assert.Equal(t, "pattern-key", gotAPIKey)
	assert.Equal(t, "application/json", gotContentType)
	assert.Equal(t, "application/json", gotAccept)
	assert.Equal(t, "SJ3FgPrE0C", payload["code"])
	assert.Equal(t, "09120000000", payload["recipient"])
	assert.Equal(t, "50002178584000", payload["line_number"])
	assert.Equal(t, "english", payload["number_format"])
	attrs, ok := payload["attributes"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "123456", attrs["code"])
	assert.Equal(t, "123456", attrs["token"])
	assert.Equal(t, "Ada", attrs["name"])
}

func TestFarazSMSClient_PatternSend_ParamTemplateOverridesConfig(t *testing.T) {
	var gotCode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload farazSMSPatternRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		gotCode = payload.Code
		writeFarazSMSJSON(w, http.StatusOK, `{"status":"success","message":""}`)
	}))
	defer srv.Close()

	c := newTestFarazSMSClient(srv, "key", "default-pattern", "90008361")
	err := c.SendMessage(map[string]string{"template": "otp-pattern", "code": "999111"}, "09120000000")
	require.NoError(t, err)
	assert.Equal(t, "otp-pattern", gotCode)
}

func TestFarazSMSClient_CheckAndBalance_Success(t *testing.T) {
	var gotMethod, gotPath, gotAPIKey, gotAccept, gotContentType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAPIKey = r.Header.Get("Api-Key")
		gotAccept = r.Header.Get("Accept")
		gotContentType = r.Header.Get("Content-Type")
		writeFarazSMSJSON(w, http.StatusOK, `{
			"status":"success",
			"message":null,
			"data":{"balanceAmount":5000,"balanceCount":25,"details":[{"count":25,"rate":200,"amount":5000}]}
		}`)
	}))
	defer srv.Close()

	c := newTestFarazSMSClient(srv, "balance-key", "", "90008361")
	require.NoError(t, c.Check(context.Background()))

	info, err := c.AccountInfo(context.Background())
	require.NoError(t, err)
	require.NotNil(t, info)
	require.NotNil(t, info.RemainCredit)
	assert.Equal(t, 5000.0, *info.RemainCredit)
	require.NotNil(t, info.BalanceCount)
	assert.Equal(t, 25.0, *info.BalanceCount)

	assert.Equal(t, http.MethodGet, gotMethod)
	assert.Equal(t, "/ws/v1/account/balance", gotPath)
	assert.Equal(t, "balance-key", gotAPIKey)
	assert.Equal(t, "application/json", gotAccept)
	assert.Equal(t, "application/json", gotContentType)
}

func TestFarazSMSClient_AccountInfo_MissingBalanceIsNil(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeFarazSMSJSON(w, http.StatusOK, `{"status":"success","message":"","data":{}}`)
	}))
	defer srv.Close()

	c := newTestFarazSMSClient(srv, "key", "", "")
	info, err := c.AccountInfo(context.Background())
	require.NoError(t, err)
	assert.Nil(t, info.RemainCredit, "absent balance must be nil, never zero")
}

func TestFarazSMSClient_Check_Unauthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeFarazSMSJSON(w, http.StatusUnauthorized, `{"status":"error","data":null,"message":"Unauthorized"}`)
	}))
	defer srv.Close()

	c := newTestFarazSMSClient(srv, "bad-key", "", "")
	err := c.Check(context.Background())
	require.Error(t, err)

	kind, code, msg := NormalizeFarazSMSBalanceError(err)
	assert.Equal(t, "authentication", kind)
	assert.Equal(t, "farazsms_401", code)
	assert.NotContains(t, msg, "bad-key")
}

func TestFarazSMSClient_SimpleSend_APIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeFarazSMSJSON(w, http.StatusUnprocessableEntity, `{"status":"error","message":"line_number is invalid","data":null}`)
	}))
	defer srv.Close()

	c := newTestFarazSMSClient(srv, "key", "", "90008361")
	err := c.SendMessage(map[string]string{"message": "Hello"}, "09120000000")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "farazsms")
	assert.Contains(t, err.Error(), "line_number is invalid")
}

func TestFarazSMSClient_SimpleSend_ErrorStatusOnHTTP200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeFarazSMSJSON(w, http.StatusOK, `{"status":"error","message":"insufficient credit","data":null}`)
	}))
	defer srv.Close()

	c := newTestFarazSMSClient(srv, "key", "", "90008361")
	err := c.SendMessage(map[string]string{"message": "Hello"}, "09120000000")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "insufficient credit")
}

func TestFarazSMSClient_AccountInfo_Malformed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeFarazSMSJSON(w, http.StatusOK, `{not json`)
	}))
	defer srv.Close()

	c := newTestFarazSMSClient(srv, "super-secret-api-key-xyz", "", "")
	_, err := c.AccountInfo(context.Background())
	require.Error(t, err)
	kind, _, msg := NormalizeFarazSMSBalanceError(err)
	assert.Equal(t, "malformed", kind)
	assert.NotContains(t, msg, "super-secret-api-key-xyz")
}

func TestFarazSMSClient_Send_MissingLineNumber(t *testing.T) {
	c := &FarazSMSClient{apiKey: "key"}
	err := c.SendMessage(map[string]string{"message": "Hello"}, "09120000000")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "line_number")
}

func TestFarazSMSClient_Send_NoRecipient(t *testing.T) {
	c := &FarazSMSClient{apiKey: "key", sender: "90008361"}
	err := c.SendMessage(map[string]string{"message": "Hello"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no target phone number")
}

func TestFarazSMSClient_Send_NoMessageText(t *testing.T) {
	c := &FarazSMSClient{apiKey: "key", sender: "90008361"}
	err := c.SendMessage(map[string]string{}, "09120000000")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no message text")
}

func TestFarazSMSClient_Pattern_UnresolvedPlaceholderGuard(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		writeFarazSMSJSON(w, http.StatusOK, `{"status":"success"}`)
	}))
	defer srv.Close()

	c := newTestFarazSMSClient(srv, "key", "otp-pattern", "90008361")
	err := c.SendMessage(map[string]string{"code": "Your verification code is: {{code}}"}, "09120000000")
	require.Error(t, err)
	assert.False(t, hit)
	assert.Contains(t, err.Error(), "template variables not resolved")
}

func TestFarazSMSClient_DescribeRequest_SimpleSend(t *testing.T) {
	c := &FarazSMSClient{apiKey: "secret-api-key", sender: "90008361"}
	method, reqURL, body := c.DescribeRequest(map[string]string{"message": "Hello World"}, "+989120000000")
	assert.Equal(t, "POST", method)
	assert.Equal(t, "https://api.farazsms.com/ws/v1/sms/simple", reqURL)
	assert.NotContains(t, reqURL, "secret-api-key")
	assert.NotContains(t, body, "secret-api-key")
	assert.Contains(t, body, `"text":"Hello World"`)
	assert.Contains(t, body, `"line_number":"90008361"`)
	assert.Contains(t, body, `"number_format":"english"`)
	assert.NotContains(t, body, "09120000000")
	assert.NotContains(t, body, "989120000000")
}

func TestFarazSMSClient_DescribeRequest_SimpleSend_OTPRedacts(t *testing.T) {
	c := &FarazSMSClient{apiKey: "secret-api-key", sender: "90008361"}
	_, _, body := c.DescribeRequest(map[string]string{"message": "123456"}, "09120000000")
	assert.Contains(t, body, `[REDACTED]`)
	assert.NotContains(t, body, "123456")
}

func TestFarazSMSClient_DescribeRequest_Pattern(t *testing.T) {
	c := &FarazSMSClient{apiKey: "secret-api-key", template: "SJ3FgPrE0C", sender: "90008361"}
	method, reqURL, body := c.DescribeRequest(
		map[string]string{"code": "123456", "token": "123456"},
		"+989120000000",
	)
	assert.Equal(t, "POST", method)
	assert.Equal(t, "https://api.farazsms.com/ws/v1/sms/pattern", reqURL)
	assert.Contains(t, body, `"code":"SJ3FgPrE0C"`)
	assert.Contains(t, body, `[REDACTED]`)
	assert.NotContains(t, body, "123456")
	assert.NotContains(t, body, "secret-api-key")
	assert.NotContains(t, body, "09120000000")
}

func TestNormalizeFarazRecipient(t *testing.T) {
	assert.Equal(t, "09120000000", normalizeFarazRecipient("+989120000000"))
	assert.Equal(t, "09120000000", normalizeFarazRecipient("989120000000"))
	assert.Equal(t, "09120000000", normalizeFarazRecipient("9120000000"))
	assert.Equal(t, "09120000000", normalizeFarazRecipient("09120000000"))
}

func TestNormalizeFarazSMSBalanceError_Network(t *testing.T) {
	kind, code, msg := NormalizeFarazSMSBalanceError(assert.AnError)
	assert.Equal(t, "network", kind)
	assert.Equal(t, "farazsms_network", code)
	assert.NotContains(t, strings.ToLower(msg), "api-key")
}

func TestFarazSMSClient_SimpleSend_MultipleRecipients(t *testing.T) {
	var recipients []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload farazSMSSimpleRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		recipients = payload.Recipients
		writeFarazSMSJSON(w, http.StatusCreated, `{"status":"success","message":""}`)
	}))
	defer srv.Close()

	c := newTestFarazSMSClient(srv, "key", "", "90008361")
	err := c.SendMessage(map[string]string{"message": "Hi"}, "+989120000000", "09120000002")
	require.NoError(t, err)
	assert.Equal(t, []string{"09120000000", "09120000002"}, recipients)
}
