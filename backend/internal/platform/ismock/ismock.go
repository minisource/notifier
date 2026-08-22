// Package ismock provides a tiny shared predicate for detecting mock/dev
// provider names. It is imported by the platform client factories (sms/email/
// push), the send adapters, and the health checker — a leaf package so none of
// those create an import cycle.
package ismock

import "strings"

// IsMock reports whether a provider name refers to a mock/dev provider
// (e.g. "mock", "mock-sms", "mock_email", "mock-sms-provider"). Matching is
// case-insensitive and substring-based so any naming a user picks works.
func IsMock(name string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(name)), "mock")
}
