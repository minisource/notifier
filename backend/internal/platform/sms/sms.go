package sms

import (
	"encoding/json"
	"fmt"
	"time"

	appcfg "github.com/minisource/notifier/config"
	"github.com/minisource/notifier/internal/platform/ismock"
	providers "github.com/minisource/notifier/internal/platform/sms/platforms"
)

// ProviderConfig holds SMS provider configuration loaded from database
type ProviderConfig struct {
	Provider  string   `json:"provider"`
	APIKey    string   `json:"apiKey"`
	AccessID  string   `json:"accessId"`
	AccessKey string   `json:"accessKey"`
	Sign      string   `json:"sign"`
	Template  string   `json:"template"`
	SenderID  string   `json:"senderId"`
	Extra     []string `json:"extra"` // Extra params like region, apiAddress, etc.

	// Telegram Gateway OTP provider setting: code TTL in seconds (30..3600).
	// Base URL/timeouts/check phone come from the process config, never from
	// user-editable provider settings.
	TTL int `json:"ttl,omitempty"`
}

// ParseProviderConfig parses JSON config string into ProviderConfig
func ParseProviderConfig(configJSON string) (*ProviderConfig, error) {
	var config ProviderConfig
	if err := json.Unmarshal([]byte(configJSON), &config); err != nil {
		return nil, fmt.Errorf("failed to parse provider config: %w", err)
	}
	return &config, nil
}

// NewClientFromConfig creates an SMS client based on the provider configuration
// Only providers with active implementations are supported
func NewClientFromConfig(config *ProviderConfig) (providers.SmsClient, error) {
	// Mock/dev providers never talk to a real gateway — they always succeed
	// and record the would-be request. Any name containing "mock" works so a
	// user-created provider (e.g. "mock-sms", "mock_email") is supported.
	if ismock.IsMock(config.Provider) {
		return providers.GetMockClient(), nil
	}

	switch config.Provider {
	case "kavenegar":
		return providers.GetKavenegarClient(config.APIKey, config.Template, config.SenderID)
	case "farazsms":
		return providers.GetFarazSMSClient(config.APIKey, config.Template, config.SenderID)
	case "twilio":
		return providers.GetTwilioClient(config.AccessID, config.AccessKey, config.Template)
	case "tencent":
		// Tencent expects: accessId, accessKey, sign, templateId, appId[]
		return providers.GetTencentClient(config.AccessID, config.AccessKey, config.Sign, config.Template, config.Extra)
	case "huawei":
		// Huawei expects: accessId, accessKey, sign, template, other[] (apiAddress, sender)
		return providers.GetHuaweiClient(config.AccessID, config.AccessKey, config.Sign, config.Template, config.Extra)
	case "infobip":
		// Infobip expects: sender, apiKey, template, baseUrl[]
		return providers.GetInfobipClient(config.SenderID, config.APIKey, config.Template, config.Extra)
	case "msg91":
		// msg91 expects: senderId, authKey, templateId
		return providers.GetMsg91Client(config.SenderID, config.APIKey, config.Template)
	case "netgsm":
		return providers.GetNetgsmClient(config.AccessID, config.AccessKey, config.SenderID, config.Template)
	case "oson":
		return providers.GetOsonClient(config.AccessID, config.AccessKey, config.SenderID, config.Template)
	case "smsbao":
		// smsbao expects: username, apikey, sign, template, other[]
		return providers.GetSmsbaoClient(config.AccessID, config.AccessKey, config.Sign, config.Template, config.Extra)
	case "submail":
		return providers.GetSubmailClient(config.AccessID, config.AccessKey, config.Template)
	case "telegram_gateway":
		// Runtime settings (base URL, timeouts, check phone) come from the
		// process config; only the token and per-provider TTL may come from the
		// provider row. The token falls back to the process token when the row
		// has none (encrypted SecretConfig takes precedence).
		tg := appcfg.GetConfig().TelegramGateway
		token := config.APIKey
		if token == "" {
			token = tg.APIToken
		}
		return providers.GetTelegramGatewayClient(token, providers.TelegramGatewayClientConfig{
			BaseURL:          tg.BaseURL,
			RequestTimeout:   time.Duration(tg.RequestTimeoutSec) * time.Second,
			ConnectTimeout:   time.Duration(tg.ConnectTimeoutSec) * time.Second,
			MaxResponseBytes: int64(tg.MaxResponseBytes),
			TTL:              config.TTL,
			CheckPhone:       tg.CheckPhone,
		})
	default:
		return nil, fmt.Errorf("unsupported or inactive SMS provider: %s (supported: mock, kavenegar, farazsms, twilio, tencent, huawei, infobip, msg91, netgsm, oson, smsbao, submail, telegram_gateway)", config.Provider)
	}
}
