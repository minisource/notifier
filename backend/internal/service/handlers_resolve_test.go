package service

import (
	"testing"

	"github.com/google/uuid"
	"github.com/minisource/notifier/internal/models"
)

// mustTenant parses a tenant UUID or fails the test.
func mustTenant(t *testing.T, s string) *uuid.UUID {
	t.Helper()
	id, err := uuid.Parse(s)
	if err != nil {
		t.Fatalf("invalid tenant uuid %q: %v", s, err)
	}
	return &id
}

func tenantString(t *testing.T, s string) string {
	t.Helper()
	return mustTenant(t, s).String()
}

// newMappedTemplate builds a NotificationTemplate with the given provider
// template mappings (the mapper rows).
func newMappedTemplate(t *testing.T, name, key string, maps []models.ProviderTemplateMap) *models.NotificationTemplate {
	t.Helper()
	tpl := &models.NotificationTemplate{Name: name, Key: key}
	if err := tpl.SetProviderTemplates(maps); err != nil {
		t.Fatalf("SetProviderTemplates: %v", err)
	}
	return tpl
}

func TestResolveProviderTemplateKey(t *testing.T) {
	tenantA := tenantString(t, "11111111-1111-1111-1111-111111111111")
	tenantB := tenantString(t, "22222222-2222-2222-2222-222222222222")

	tests := []struct {
		name     string
		template *models.NotificationTemplate
		provider string
		tenantID *uuid.UUID
		want     string
	}{
		{
			name:     "nil template returns empty",
			template: nil,
			provider: "kavenegar",
			tenantID: nil,
			want:     "",
		},
		{
			name:     "no mappings falls back to Name",
			template: &models.NotificationTemplate{Name: "verify", Key: "verify-key"},
			provider: "kavenegar",
			tenantID: nil,
			want:     "verify",
		},
		{
			name:     "no mappings and empty Name falls back to Key",
			template: &models.NotificationTemplate{Key: "verify-key"},
			provider: "kavenegar",
			tenantID: nil,
			want:     "verify-key",
		},
		{
			name: "global mapping for the provider wins",
			template: newMappedTemplate(t, "verify", "verify-key", []models.ProviderTemplateMap{
				{Provider: "kavenegar", TemplateKey: "verify"},
			}),
			provider: "kavenegar",
			tenantID: nil,
			want:     "verify",
		},
		{
			name: "mapping for another provider is ignored",
			template: newMappedTemplate(t, "verify", "verify-key", []models.ProviderTemplateMap{
				{Provider: "twilio", TemplateKey: "twilio-verify"},
			}),
			provider: "kavenegar",
			tenantID: nil,
			want:     "verify",
		},
		{
			name: "tenant-scoped mapping wins over global for matching tenant",
			template: newMappedTemplate(t, "verify", "verify-key", []models.ProviderTemplateMap{
				{Provider: "kavenegar", TemplateKey: "verify"},
				{Provider: "kavenegar", TemplateKey: "verify_new", TenantID: tenantA},
			}),
			provider: "kavenegar",
			tenantID: mustTenant(t, tenantA),
			want:     "verify_new",
		},
		{
			name: "tenant-scoped mapping for another tenant falls back to global",
			template: newMappedTemplate(t, "verify", "verify-key", []models.ProviderTemplateMap{
				{Provider: "kavenegar", TemplateKey: "verify"},
				{Provider: "kavenegar", TemplateKey: "verify_new", TenantID: tenantA},
			}),
			provider: "kavenegar",
			tenantID: mustTenant(t, tenantB),
			want:     "verify",
		},
		{
			name: "tenant-only mapping with no global uses it for that tenant",
			template: newMappedTemplate(t, "verify", "verify-key", []models.ProviderTemplateMap{
				{Provider: "kavenegar", TemplateKey: "verify_new", TenantID: tenantA},
			}),
			provider: "kavenegar",
			tenantID: mustTenant(t, tenantA),
			want:     "verify_new",
		},
		{
			name: "tenant-only mapping for other tenant falls back to name",
			template: newMappedTemplate(t, "verify", "verify-key", []models.ProviderTemplateMap{
				{Provider: "kavenegar", TemplateKey: "verify_new", TenantID: tenantA},
			}),
			provider: "kavenegar",
			tenantID: mustTenant(t, tenantB),
			want:     "verify",
		},
		{
			name: "nil tenant ignores tenant-scoped entries and uses global",
			template: newMappedTemplate(t, "verify", "verify-key", []models.ProviderTemplateMap{
				{Provider: "kavenegar", TemplateKey: "verify"},
				{Provider: "kavenegar", TemplateKey: "verify_new", TenantID: tenantA},
			}),
			provider: "kavenegar",
			tenantID: nil,
			want:     "verify",
		},
		{
			name: "picks the right provider among several",
			template: newMappedTemplate(t, "order_placed", "order-key", []models.ProviderTemplateMap{
				{Provider: "twilio", TemplateKey: "orderplaced_tw"},
				{Provider: "kavenegar", TemplateKey: "orderplaced"},
			}),
			provider: "kavenegar",
			tenantID: nil,
			want:     "orderplaced",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveProviderTemplateKey(tt.template, tt.provider, tt.tenantID)
			if got != tt.want {
				t.Errorf("resolveProviderTemplateKey() = %q, want %q", got, tt.want)
			}
		})
	}
}
