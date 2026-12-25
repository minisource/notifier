package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
)

const defaultFarazSMSBaseURL = "https://api.farazsms.com"

const (
	farazSMSSimplePath   = "/ws/v1/sms/simple"
	farazSMSPatternPath  = "/ws/v1/sms/pattern"
	farazSMSBalancePath  = "/ws/v1/account/balance"
	farazSMSNumberFormat = "english"
)

// FarazSMSClient talks to the official Faraz SMS web-service API
// (https://api.farazsms.com) using the Api-Key header.
type FarazSMSClient struct {
	apiKey   string
	template string
	sender   string
	// baseURL overrides the API root (used by tests; defaults to the real API).
	baseURL    string
	httpClient *http.Client
}

// FarazSMSAccountInfo is the sanitized account snapshot returned by
// GET /ws/v1/account/balance. Only safe operational fields are exposed —
// the API key is never included.
type FarazSMSAccountInfo struct {
	RemainCredit    *float64 // monetary balance reported as balanceAmount
	BalanceCount    *float64 // remaining SMS count when the API reports it
	ProviderStatus  int
	ProviderMessage string
}

// GetFarazSMSClient builds a Faraz SMS client from the provider row fields.
func GetFarazSMSClient(apiKey string, template string, sender string) (*FarazSMSClient, error) {
	return &FarazSMSClient{
		apiKey:   apiKey,
		template: template,
		sender:   sender,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
		},
	}, nil
}

func (f *FarazSMSClient) base() string {
	if f.baseURL != "" {
		return strings.TrimRight(f.baseURL, "/")
	}
	return defaultFarazSMSBaseURL
}

func (f *FarazSMSClient) client() *http.Client {
	if f.httpClient != nil {
		return f.httpClient
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (f *FarazSMSClient) applyHeaders(req *http.Request) {
	req.Header.Set("Api-Key", f.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
}

// farazSMSAPIResponse is the common JSON envelope used by the Faraz SMS API.
type farazSMSAPIResponse struct {
	Status  string          `json:"status"`
	Message json.RawMessage `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func farazSMSMessageText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return strings.TrimSpace(string(raw))
}

// farazSMSBalanceErr is a typed Faraz SMS API error classified by
// NormalizeFarazSMSBalanceError.
type farazSMSBalanceErr struct {
	HTTP    int
	Status  string
	Message string
}

func (e *farazSMSBalanceErr) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("farazsms rejected request: %s (HTTP %d)", e.Message, e.HTTP)
	}
	return fmt.Sprintf("farazsms account balance returned HTTP %d", e.HTTP)
}

// NormalizeFarazSMSBalanceError classifies a Faraz SMS balance error into a
// safe error kind + code. Messages never contain the API key.
func NormalizeFarazSMSBalanceError(err error) (kind, code, sanitizedMessage string) {
	var be *farazSMSBalanceErr
	if errors.As(err, &be) {
		switch be.HTTP {
		case http.StatusUnauthorized, http.StatusForbidden:
			return "authentication", fmt.Sprintf("farazsms_%d", be.HTTP), "Faraz SMS rejected the API key or the account is restricted"
		case http.StatusTooManyRequests:
			return "rate_limited", "farazsms_429", "Faraz SMS rate limit exceeded"
		case http.StatusOK:
			if strings.EqualFold(be.Status, "error") {
				return "unknown", "farazsms_error", be.Message
			}
			return "malformed", "farazsms_malformed", "Faraz SMS returned an invalid API response"
		default:
			if be.HTTP >= 500 {
				return "network", fmt.Sprintf("farazsms_%d", be.HTTP), "Faraz SMS service is unavailable"
			}
			if be.Message != "" {
				return "unknown", fmt.Sprintf("farazsms_%d", be.HTTP), be.Message
			}
			return "unknown", fmt.Sprintf("farazsms_%d", be.HTTP), be.Error()
		}
	}
	if err == nil {
		return "", "", ""
	}
	msg := err.Error()
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "timeout") || strings.Contains(lower, "deadline exceeded"):
		return "timeout", "farazsms_timeout", "Faraz SMS request timed out"
	case strings.Contains(lower, "malformed"):
		return "malformed", "farazsms_malformed", "Faraz SMS returned an invalid API response"
	default:
		return "network", "farazsms_network", "Faraz SMS connection failed"
	}
}

func (f *FarazSMSClient) doJSON(ctx context.Context, method, path string, payload any) (int, []byte, error) {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, fmt.Errorf("farazsms encode request failed: %w", err)
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, f.base()+path, body)
	if err != nil {
		return 0, nil, fmt.Errorf("farazsms request failed: %w", err)
	}
	f.applyHeaders(req)
	resp, err := f.client().Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("farazsms request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("farazsms response read failed: %w", err)
	}
	return resp.StatusCode, raw, nil
}

func farazSMSSuccess(httpStatus int, envelope farazSMSAPIResponse) bool {
	if httpStatus < 200 || httpStatus >= 300 {
		return false
	}
	if envelope.Status == "" {
		return true
	}
	return strings.EqualFold(envelope.Status, "success")
}

func farazSMSRejectError(httpStatus int, raw []byte) error {
	var envelope farazSMSAPIResponse
	_ = json.Unmarshal(raw, &envelope)
	msg := farazSMSMessageText(envelope.Message)
	if msg == "" && len(raw) > 0 && !json.Valid(raw) {
		msg = "invalid response"
	}
	if httpStatus == http.StatusUnauthorized || httpStatus == http.StatusForbidden {
		if msg == "" {
			msg = "Unauthorized"
		}
		return fmt.Errorf("farazsms rejected API key: %s (HTTP %d)", msg, httpStatus)
	}
	if msg != "" {
		return fmt.Errorf("farazsms rejected request: %s (HTTP %d)", msg, httpStatus)
	}
	return fmt.Errorf("farazsms request returned HTTP %d", httpStatus)
}

// AccountInfo calls GET /ws/v1/account/balance and returns a sanitized snapshot.
func (f *FarazSMSClient) AccountInfo(ctx context.Context) (*FarazSMSAccountInfo, error) {
	if f.apiKey == "" {
		return nil, fmt.Errorf("farazsms api key is not configured")
	}

	httpStatus, raw, err := f.doJSON(ctx, http.MethodGet, farazSMSBalancePath, nil)
	if err != nil {
		return nil, err
	}

	var envelope farazSMSAPIResponse
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("farazsms account balance: malformed response: %w", err)
	}
	if !farazSMSSuccess(httpStatus, envelope) {
		return nil, &farazSMSBalanceErr{
			HTTP:    httpStatus,
			Status:  envelope.Status,
			Message: farazSMSMessageText(envelope.Message),
		}
	}

	info := &FarazSMSAccountInfo{
		ProviderStatus:  httpStatus,
		ProviderMessage: farazSMSMessageText(envelope.Message),
	}
	if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
		return info, nil
	}

	var data map[string]interface{}
	if err := json.Unmarshal(envelope.Data, &data); err != nil {
		return nil, fmt.Errorf("farazsms account balance: malformed data: %w", err)
	}
	if amount, ok := toFloat64(data["balanceAmount"]); ok {
		info.RemainCredit = &amount
	} else if amount, ok := toFloat64(data["balance"]); ok {
		info.RemainCredit = &amount
	}
	if count, ok := toFloat64(data["balanceCount"]); ok {
		info.BalanceCount = &count
	}
	return info, nil
}

// Check verifies the API key and connectivity by calling the live balance endpoint.
func (f *FarazSMSClient) Check(ctx context.Context) error {
	if f.apiKey == "" {
		return fmt.Errorf("farazsms api key is not configured")
	}
	_, err := f.AccountInfo(ctx)
	return err
}

func (f *FarazSMSClient) lineNumber(param map[string]string) string {
	if param != nil {
		if s := strings.TrimSpace(param["sender"]); s != "" {
			return s
		}
		if s := strings.TrimSpace(param["line_number"]); s != "" {
			return s
		}
	}
	return strings.TrimSpace(f.sender)
}

func (f *FarazSMSClient) patternCode(param map[string]string) string {
	if param != nil {
		if t := strings.TrimSpace(param["template"]); t != "" {
			return t
		}
	}
	return strings.TrimSpace(f.template)
}

// normalizeFarazRecipient converts common Iranian phone formats to 09xxxxxxxxx,
// which the Faraz SMS API expects in recipients/recipient fields.
func normalizeFarazRecipient(phone string) string {
	var b strings.Builder
	for _, r := range phone {
		if unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	digits := b.String()
	switch {
	case strings.HasPrefix(digits, "0098") && len(digits) == 14:
		return "0" + digits[4:]
	case strings.HasPrefix(digits, "98") && len(digits) == 12:
		return "0" + digits[2:]
	case strings.HasPrefix(digits, "9") && len(digits) == 10:
		return "0" + digits
	case strings.HasPrefix(digits, "09") && len(digits) == 11:
		return digits
	default:
		if digits != "" {
			return digits
		}
		return phone
	}
}

func farazSMSReservedParam(key string) bool {
	switch strings.ToLower(key) {
	case "template", "sender", "senderid", "line_number", "message", "body", "pattern", "code_pattern":
		return true
	default:
		return false
	}
}

func looksLikePlaceholder(s string) bool {
	return strings.Contains(s, "{{") || strings.Contains(s, "}}")
}

func (f *FarazSMSClient) patternAttributes(param map[string]string) (map[string]string, error) {
	attrs := make(map[string]string)
	if param == nil {
		param = map[string]string{}
	}
	for k, v := range param {
		if farazSMSReservedParam(k) || v == "" {
			continue
		}
		if looksLikePlaceholder(v) {
			excerpt := v
			if len(excerpt) > 60 {
				excerpt = excerpt[:60] + "..."
			}
			return nil, fmt.Errorf("template variables not resolved: the value still contains placeholders (%q) — pass the template variables when creating a template-based notification", excerpt)
		}
		attrs[k] = v
	}
	// OTP pipelines commonly pass token/code. Keep both names so pattern
	// variables named "code" or "token" resolve without extra mapping.
	if token := param["token"]; token != "" {
		if _, ok := attrs["token"]; !ok {
			attrs["token"] = token
		}
		if _, ok := attrs["code"]; !ok {
			attrs["code"] = token
		}
	}
	if code := param["code"]; code != "" {
		if _, ok := attrs["code"]; !ok {
			attrs["code"] = code
		}
	}
	if len(attrs) == 0 {
		if msg := param["message"]; msg != "" {
			attrs["code"] = msg
		} else if body := param["body"]; body != "" {
			attrs["code"] = body
		}
	}
	if code, ok := attrs["code"]; ok && looksLikePlaceholder(code) {
		excerpt := code
		if len(excerpt) > 60 {
			excerpt = excerpt[:60] + "..."
		}
		return nil, fmt.Errorf("template variables not resolved: the value still contains placeholders (%q) — pass the template variables when creating a template-based notification", excerpt)
	}
	return attrs, nil
}

type farazSMSSimpleRequest struct {
	Text         string   `json:"text"`
	Recipients   []string `json:"recipients"`
	LineNumber   string   `json:"line_number"`
	NumberFormat string   `json:"number_format"`
}

type farazSMSPatternRequest struct {
	Code         string            `json:"code"`
	Attributes   map[string]string `json:"attributes"`
	Recipient    string            `json:"recipient"`
	LineNumber   string            `json:"line_number"`
	NumberFormat string            `json:"number_format"`
}

func (f *FarazSMSClient) sendSimple(ctx context.Context, text, line string, recipients []string) error {
	payload := farazSMSSimpleRequest{
		Text:         text,
		Recipients:   recipients,
		LineNumber:   line,
		NumberFormat: farazSMSNumberFormat,
	}
	httpStatus, raw, err := f.doJSON(ctx, http.MethodPost, farazSMSSimplePath, payload)
	if err != nil {
		return err
	}
	var envelope farazSMSAPIResponse
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("farazsms simple send: malformed response: %w", err)
	}
	if !farazSMSSuccess(httpStatus, envelope) {
		return farazSMSRejectError(httpStatus, raw)
	}
	return nil
}

func (f *FarazSMSClient) sendPattern(ctx context.Context, pattern, recipient, line string, attrs map[string]string) error {
	payload := farazSMSPatternRequest{
		Code:         pattern,
		Attributes:   attrs,
		Recipient:    recipient,
		LineNumber:   line,
		NumberFormat: farazSMSNumberFormat,
	}
	httpStatus, raw, err := f.doJSON(ctx, http.MethodPost, farazSMSPatternPath, payload)
	if err != nil {
		return err
	}
	var envelope farazSMSAPIResponse
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("farazsms pattern send: malformed response: %w", err)
	}
	if !farazSMSSuccess(httpStatus, envelope) {
		return farazSMSRejectError(httpStatus, raw)
	}
	return nil
}

// SendMessage implements SmsClient.
//
// When a pattern code is available (provider template or the "template" param)
// it uses POST /ws/v1/sms/pattern. Otherwise it falls back to
// POST /ws/v1/sms/simple so a provider configured with an API key and sender
// line can still send free-text SMS.
func (f *FarazSMSClient) SendMessage(param map[string]string, targetPhoneNumber ...string) error {
	if f.apiKey == "" {
		return fmt.Errorf("farazsms api key is not configured")
	}
	if len(targetPhoneNumber) == 0 {
		return fmt.Errorf("no target phone number provided")
	}
	if param == nil {
		param = map[string]string{}
	}

	line := f.lineNumber(param)
	if line == "" {
		return fmt.Errorf("farazsms line_number is required (set senderId in the provider config)")
	}

	ctx := context.Background()
	pattern := f.patternCode(param)
	if pattern == "" {
		text := param["message"]
		if text == "" {
			text = param["body"]
		}
		if text == "" {
			return fmt.Errorf("no message text provided (set a template or pass message/body)")
		}
		if looksLikePlaceholder(text) {
			excerpt := text
			if len(excerpt) > 60 {
				excerpt = excerpt[:60] + "..."
			}
			return fmt.Errorf("template variables not resolved: the message still contains placeholders (%q)", excerpt)
		}
		recipients := make([]string, 0, len(targetPhoneNumber))
		for _, phone := range targetPhoneNumber {
			recipients = append(recipients, normalizeFarazRecipient(phone))
		}
		if err := f.sendSimple(ctx, text, line, recipients); err != nil {
			return fmt.Errorf("farazsms send failed: %w", err)
		}
		return nil
	}

	attrs, err := f.patternAttributes(param)
	if err != nil {
		return err
	}
	if len(attrs) == 0 {
		return fmt.Errorf("pattern attributes are required (pass code/token or template variables)")
	}

	for _, phone := range targetPhoneNumber {
		recipient := normalizeFarazRecipient(phone)
		if err := f.sendPattern(ctx, pattern, recipient, line, attrs); err != nil {
			return fmt.Errorf("farazsms pattern send failed for %s: %w", maskPhone(phone), err)
		}
	}
	return nil
}

func redactFarazAttributes(attrs map[string]string) map[string]string {
	out := make(map[string]string, len(attrs))
	for k, v := range attrs {
		if v == "" {
			continue
		}
		out[k] = redactionMarker
	}
	return out
}

// DescribeRequest implements RequestDescriber. The API key is never included,
// recipients are masked, and OTP/attribute values are replaced with [REDACTED].
func (f *FarazSMSClient) DescribeRequest(param map[string]string, targetPhoneNumber ...string) (method, requestURL, requestBody string) {
	if len(targetPhoneNumber) == 0 {
		return "", "", ""
	}
	if param == nil {
		param = map[string]string{}
	}
	method = http.MethodPost
	line := f.lineNumber(param)
	pattern := f.patternCode(param)

	if pattern == "" {
		text := param["message"]
		if text == "" {
			text = param["body"]
		}
		if text == "" {
			return "", "", ""
		}
		if looksLikeOTP(text) {
			text = redactionMarker
		}
		recipients := make([]string, 0, len(targetPhoneNumber))
		for _, phone := range targetPhoneNumber {
			recipients = append(recipients, maskPhone(normalizeFarazRecipient(phone)))
		}
		payload := farazSMSSimpleRequest{
			Text:         text,
			Recipients:   recipients,
			LineNumber:   line,
			NumberFormat: farazSMSNumberFormat,
		}
		body, _ := json.Marshal(payload)
		return method, defaultFarazSMSBaseURL + farazSMSSimplePath, string(body)
	}

	attrs, err := f.patternAttributes(param)
	if err != nil {
		attrs = map[string]string{}
	}
	payload := farazSMSPatternRequest{
		Code:         pattern,
		Attributes:   redactFarazAttributes(attrs),
		Recipient:    maskPhone(normalizeFarazRecipient(targetPhoneNumber[0])),
		LineNumber:   line,
		NumberFormat: farazSMSNumberFormat,
	}
	body, _ := json.Marshal(payload)
	return method, defaultFarazSMSBaseURL + farazSMSPatternPath, string(body)
}

var _ SmsClient = (*FarazSMSClient)(nil)
var _ HealthCheckable = (*FarazSMSClient)(nil)
var _ RequestDescriber = (*FarazSMSClient)(nil)
