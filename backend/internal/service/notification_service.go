package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/minisource/go-common/logging"
	"github.com/minisource/go-sdk/auth"
	"github.com/minisource/notifier/config"
	"github.com/minisource/notifier/internal/attemptlog"
	"github.com/minisource/notifier/internal/events"
	"github.com/minisource/notifier/internal/models"
	"github.com/minisource/notifier/internal/platform/email"
	"github.com/minisource/notifier/internal/platform/ismock"
	"github.com/minisource/notifier/internal/platform/sms"
	"github.com/minisource/notifier/internal/repository"
	"github.com/minisource/notifier/internal/websocket"
	"github.com/minisource/notifier/internal/worker"
)

type NotificationService struct {
	logger           logging.Logger
	cfg              *config.Config
	notifRepo        repository.NotificationRepository
	templateRepo     repository.NotificationTemplateRepository
	prefRepo         repository.NotificationPreferenceRepository
	logRepo          repository.NotificationLogRepository
	settingRepo      repository.SettingRepository
	smsTemplateRepo  repository.SMSTemplateRepository
	providerRepo     repository.ProviderRepository
	attemptRepo      repository.ProviderAttemptRepository
	attemptRecorder  *attemptlog.Recorder
	worker           *worker.NotificationWorker
	wsHub            *websocket.Hub
	preferenceFilter *PreferenceFilter
	AuthClient       *auth.Client
	deliveryControl  *DeliveryControlService
	events           *events.Bus
}

// NewNotificationServiceWithDeliveryControl creates the service wiring the
// global outbound delivery pause into the handler adapters (final provider
// boundary gate).
//
// NOTE: the old NewNotificationService constructor (delivery control == nil)
// was removed deliberately: a nil delivery-control would silently disable the
// final pause gate (fail-open). All wiring must go through this constructor.
func NewNotificationServiceWithDeliveryControl(
	cfg *config.Config,
	logger logging.Logger,
	notifRepo repository.NotificationRepository,
	templateRepo repository.NotificationTemplateRepository,
	prefRepo repository.NotificationPreferenceRepository,
	logRepo repository.NotificationLogRepository,
	settingRepo repository.SettingRepository,
	smsTemplateRepo repository.SMSTemplateRepository,
	providerRepo repository.ProviderRepository,
	attemptRepo repository.ProviderAttemptRepository,
	worker *worker.NotificationWorker,
	wsHub *websocket.Hub,
	authClient *auth.Client,
	deliveryControl *DeliveryControlService,
) *NotificationService {
	return newNotificationService(cfg, logger, notifRepo, templateRepo, prefRepo, logRepo, settingRepo, smsTemplateRepo, providerRepo, attemptRepo, worker, wsHub, authClient, deliveryControl)
}

// newNotificationService is the internal constructor that also accepts the
// delivery-control service (used by adapters at the final provider boundary).
func newNotificationService(
	cfg *config.Config,
	logger logging.Logger,
	notifRepo repository.NotificationRepository,
	templateRepo repository.NotificationTemplateRepository,
	prefRepo repository.NotificationPreferenceRepository,
	logRepo repository.NotificationLogRepository,
	settingRepo repository.SettingRepository,
	smsTemplateRepo repository.SMSTemplateRepository,
	providerRepo repository.ProviderRepository,
	attemptRepo repository.ProviderAttemptRepository,
	worker *worker.NotificationWorker,
	wsHub *websocket.Hub,
	authClient *auth.Client,
	deliveryControl *DeliveryControlService,
) *NotificationService {
	return &NotificationService{
		logger:           logger,
		cfg:              cfg,
		notifRepo:        notifRepo,
		templateRepo:     templateRepo,
		prefRepo:         prefRepo,
		logRepo:          logRepo,
		settingRepo:      settingRepo,
		smsTemplateRepo:  smsTemplateRepo,
		providerRepo:     providerRepo,
		attemptRepo:      attemptRepo,
		attemptRecorder: attemptlog.NewRecorder(
			attemptRepo,
			logger,
			attemptlog.RedactionOptions{
				MaxBodyBytes:   cfg.ProviderLogs.BodyCaptureMaxBytes,
				MaxPreviewChars: cfg.ProviderLogs.BodyPreviewMaxChars,
			},
			cfg.ProviderLogs.Enabled,
		),
		worker:           worker,
		wsHub:            wsHub,
		preferenceFilter: NewPreferenceFilter(prefRepo, logger),
		AuthClient:       authClient,
		deliveryControl:  deliveryControl,
	}
}

// SetEventBus wires the realtime admin event bus so notification lifecycle
// events are pushed to connected admin dashboards. Optional — nil is safe.
func (s *NotificationService) SetEventBus(bus *events.Bus) {
	s.events = bus
}

// publishNotificationCreated emits a sanitized notification.created event.
// Only IDs and safe metadata — never body, recipient, or provider secrets.
func (s *NotificationService) publishNotificationCreated(n *models.Notification) {
	if s.events == nil {
		return
	}
	s.events.Publish(events.TypeNotificationCreated, map[string]any{
		"id":       n.ID,
		"tenantId": n.TenantID,
		"channel":  n.Type,
		"status":   n.Status,
		"priority": n.Priority,
	})
}

// publishNotificationStatus emits a sanitized notification.status_changed event.
func (s *NotificationService) publishNotificationStatus(id uuid.UUID, status models.NotificationStatus) {
	if s.events == nil {
		return
	}
	s.events.Publish(events.TypeNotificationStatus, map[string]any{
		"id":     id,
		"status": status,
	})
}

// IsDeliveryPaused reports whether the global outbound delivery pause is
// active. Used by handler adapters as the FINAL gate immediately before a
// provider call.
func (s *NotificationService) IsDeliveryPaused(ctx context.Context) bool {
	if s.deliveryControl == nil {
		return false
	}
	return s.deliveryControl.IsPaused(ctx)
}

// HasActiveProvider reports whether at least one usable (enabled, non-disabled)
// provider is configured for the given channel, either from the providers table
// or from the legacy settings-based config. Callers (gRPC SendSMS/SendEmail)
// use this to fail fast with a clear "service unavailable" error instead of
// silently enqueuing a notification that can never be delivered.
func (s *NotificationService) HasActiveProvider(ctx context.Context, channel string, tenantID *uuid.UUID) bool {
	// 1. Providers table — any enabled + non-disabled provider for the channel
	providers, err := s.providerRepo.List(ctx, channel, tenantID)
	if err == nil {
		for _, p := range providers {
			if p.IsEnabled && p.Status != models.ProviderStatusDisabled {
				return true
			}
		}
	}

	// 2. Legacy settings-based config (sms.providers / email.providers)
	switch channel {
	case "sms":
		setting, err := s.settingRepo.GetByKey(ctx, models.SettingKeySMSProviders)
		if err != nil {
			return false
		}
		cfg, err := sms.ParseProviderConfig(setting.Value)
		return err == nil && cfg != nil && cfg.Provider != ""
	case "email":
		setting, err := s.settingRepo.GetByKey(ctx, models.SettingKeyEmailProviders)
		if err != nil {
			return false
		}
		cfg, err := email.ParseProviderConfig(setting.Value)
		return err == nil && cfg != nil && cfg.Provider != ""
	default:
		return false
	}
}

// HoldForPause freezes one delivery (status=held) preserving its retry budget.
func (s *NotificationService) HoldForPause(ctx context.Context, notificationID uuid.UUID, reason string) error {
	if s.deliveryControl == nil {
		return nil
	}
	return s.deliveryControl.HoldNotification(ctx, notificationID, reason)
}

// CreateNotification creates and enqueues a notification
func (s *NotificationService) CreateNotification(ctx context.Context, notification *models.Notification) error {
	s.logger.Debug(logging.General, logging.Insert, "Creating notification", map[logging.ExtraKey]interface{}{
		"userId": notification.UserID,
		"type":   notification.Type,
	})

	// Check user preferences with enhanced filtering (quiet hours, categories, system bypass)
	category := ParseCategoryFromMetadata(notification.Metadata)
	result, prefErr := s.preferenceFilter.CheckPreference(ctx, notification.UserID, notification.Type, notification.Priority, category)
	if prefErr != nil {
		s.logger.Warn(logging.General, logging.Insert, "Preference check failed, continuing with defaults", map[logging.ExtraKey]interface{}{
			"userId": notification.UserID,
			"type":   notification.Type,
			"error":  prefErr.Error(),
		})
	} else if !result.Allowed {
		s.logger.Info(logging.General, logging.Insert, "Notification blocked by user preference", map[logging.ExtraKey]interface{}{
			"userId":   notification.UserID,
			"type":     notification.Type,
			"reason":   result.Reason,
			"priority": notification.Priority,
		})
		return errors.New("notification blocked by user preference: " + result.Reason)
	} else if result.Reason != "" {
		// Notification allowed but with a note (e.g., quiet hours, digest only)
		s.logger.Info(logging.General, logging.Insert, "Notification allowed with preference note", map[logging.ExtraKey]interface{}{
			"userId":   notification.UserID,
			"type":     notification.Type,
			"reason":   result.Reason,
			"priority": notification.Priority,
		})
		// Store preference bypass info in metadata for later reference
	}

	// Apply template if specified
	if notification.TemplateID != nil {
		template, err := s.templateRepo.GetByID(ctx, *notification.TemplateID)
		if err != nil {
			s.logger.Error(logging.General, logging.Select, "Failed to get template", map[logging.ExtraKey]interface{}{
				"templateId": *notification.TemplateID,
				"error":      err.Error(),
			})
			return err
		}

		// Apply template content
		if notification.Subject == "" {
			notification.Subject = template.Subject
		}
		if notification.Body == "" {
			notification.Body = template.Body
		}
		notification.Provider = template.Provider
	}

	// Handle digest-only preference
	isDigest := false
	if result != nil && result.Reason == "digest_only" {
		isDigest = true
	}

	// Set defaults
	if notification.Status == "" {
		if isDigest {
			notification.Status = models.NotificationStatusDigested
		} else {
			notification.Status = models.NotificationStatusPending
		}
	}
	if notification.Priority == "" {
		notification.Priority = models.NotificationPriorityNormal
	}
	if notification.MaxRetries == 0 {
		notification.MaxRetries = 3
	}

	// Save to database
	if err := s.notifRepo.Create(ctx, notification); err != nil {
		s.logger.Error(logging.General, logging.Insert, "Failed to create notification", map[logging.ExtraKey]interface{}{
			"userId": notification.UserID,
			"error":  err.Error(),
		})
		return err
	}

	s.logger.Info(logging.General, logging.Insert, "Notification created successfully", map[logging.ExtraKey]interface{}{
		"notificationId": notification.ID,
		"userId":         notification.UserID,
		"type":           notification.Type,
		"isDigest":       isDigest,
	})

	s.publishNotificationCreated(notification)

	// For digest-only notifications, skip enqueue — they accumulate for batch delivery
	if isDigest {
		s.logger.Debug(logging.General, logging.Insert, "Notification queued for digest, skipping immediate enqueue", map[logging.ExtraKey]interface{}{
			"notificationId": notification.ID,
			"userId":         notification.UserID,
			"type":           notification.Type,
		})
		return nil
	}

	// Enqueue for processing
	if err := s.worker.EnqueueNotification(notification); err != nil {
		s.logger.Error(logging.Internal, logging.Api, "Failed to enqueue notification", map[logging.ExtraKey]interface{}{
			"notificationId": notification.ID,
			"error":          err.Error(),
		})
		return err
	}

	// For in-app notifications, broadcast via WebSocket
	if notification.Type == models.NotificationTypeInApp {
		s.wsHub.BroadcastToUser(notification.UserID, notification)
	}

	return nil
}

// CreateNotificationSync creates and sends notification synchronously
// This method waits for the actual send operation to complete and returns real errors
// Use this for critical operations like OTP where you need to know if it actually sent
func (s *NotificationService) CreateNotificationSync(ctx context.Context, notification *models.Notification) error {
	s.logger.Debug(logging.General, logging.Insert, "Creating notification (sync)", map[logging.ExtraKey]interface{}{
		"userId": notification.UserID,
		"type":   notification.Type,
	})

	// Check user preferences with enhanced filtering (quiet hours, categories, system bypass)
	category := ParseCategoryFromMetadata(notification.Metadata)
	result, prefErr := s.preferenceFilter.CheckPreference(ctx, notification.UserID, notification.Type, notification.Priority, category)
	if prefErr != nil {
		s.logger.Warn(logging.General, logging.Insert, "Preference check failed, continuing with defaults", map[logging.ExtraKey]interface{}{
			"userId": notification.UserID,
			"type":   notification.Type,
			"error":  prefErr.Error(),
		})
	} else if !result.Allowed {
		s.logger.Info(logging.General, logging.Insert, "Notification blocked by user preference", map[logging.ExtraKey]interface{}{
			"userId":   notification.UserID,
			"type":     notification.Type,
			"reason":   result.Reason,
			"priority": notification.Priority,
		})
		return errors.New("notification blocked by user preference: " + result.Reason)
	}

	// Set defaults
	if notification.Status == "" {
		notification.Status = models.NotificationStatusPending
	}
	if notification.Priority == "" {
		notification.Priority = models.NotificationPriorityNormal
	}
	if notification.MaxRetries == 0 {
		notification.MaxRetries = 3
	}

	// Save to database
	if err := s.notifRepo.Create(ctx, notification); err != nil {
		s.logger.Error(logging.General, logging.Insert, "Failed to create notification", map[logging.ExtraKey]interface{}{
			"error": err.Error(),
		})
		return err
	}

	s.publishNotificationCreated(notification)

	// Send synchronously using worker's direct send capability
	// The worker has access to all handlers and can send immediately
	notification.Status = models.NotificationStatusSending
	s.notifRepo.UpdateStatus(ctx, notification.ID, models.NotificationStatusSending)
	s.publishNotificationStatus(notification.ID, models.NotificationStatusSending)

	sendErr := s.worker.SendNotificationSync(ctx, notification)

	if sendErr != nil {
		// Pause control errors are NOT provider failures — the worker already
		// marked the delivery held, so never overwrite it with failed.
		if errors.Is(sendErr, worker.ErrDeliveryPaused) {
			return fmt.Errorf("delivery held: %w", sendErr)
		}
		s.logger.Error(logging.General, logging.Api, "Failed to send notification (sync)", map[logging.ExtraKey]interface{}{
			"notificationId": notification.ID,
			"error":          sendErr.Error(),
		})
		notification.Status = models.NotificationStatusFailed
		notification.ErrorMessage = sendErr.Error()
		s.notifRepo.UpdateStatus(ctx, notification.ID, models.NotificationStatusFailed)
		s.publishNotificationStatus(notification.ID, models.NotificationStatusFailed)
		return fmt.Errorf("failed to send %s: %w", notification.Type, sendErr)
	}

	s.logger.Info(logging.General, logging.Api, "Notification sent successfully (sync)", map[logging.ExtraKey]interface{}{
		"notificationId": notification.ID,
	})
	notification.Status = models.NotificationStatusSent
	s.notifRepo.UpdateStatus(ctx, notification.ID, models.NotificationStatusSent)
	s.publishNotificationStatus(notification.ID, models.NotificationStatusSent)
	return nil
}

// CreateBatchNotifications creates multiple notifications
func (s *NotificationService) CreateBatchNotifications(ctx context.Context, notifications []*models.Notification) ([]uuid.UUID, []error) {
	s.logger.Info(logging.General, logging.Insert, "Creating batch notifications", map[logging.ExtraKey]interface{}{
		"count": len(notifications),
	})

	successIDs := make([]uuid.UUID, 0)
	errors := make([]error, 0)

	for _, notification := range notifications {
		if err := s.CreateNotification(ctx, notification); err != nil {
			errors = append(errors, err)
		} else {
			successIDs = append(successIDs, notification.ID)
		}
	}

	s.logger.Info(logging.General, logging.Insert, "Batch notifications created", map[logging.ExtraKey]interface{}{
		"total":   len(notifications),
		"success": len(successIDs),
		"failed":  len(errors),
	})

	return successIDs, errors
}

// GetProviderByID returns a provider row by ID (used to validate explicit
// provider selection on notification creation).
func (s *NotificationService) GetProviderByID(ctx context.Context, id uuid.UUID) (*models.Provider, error) {
	return s.providerRepo.GetByID(ctx, id)
}

// GetNotification retrieves a notification by ID
func (s *NotificationService) GetNotification(ctx context.Context, notificationID uuid.UUID) (*models.Notification, error) {
	s.logger.Debug(logging.General, logging.Select, "Getting notification", map[logging.ExtraKey]interface{}{
		"notificationId": notificationID,
	})

	return s.notifRepo.GetByID(ctx, notificationID)
}

// GetUnreadCount returns the count of unread notifications for a user
func (s *NotificationService) GetUnreadCount(ctx context.Context, userID uuid.UUID) (int64, error) {
	s.logger.Debug(logging.General, logging.Select, "Getting unread notification count", map[logging.ExtraKey]interface{}{
		"userId": userID,
	})

	return s.notifRepo.GetUnreadCountByUserID(ctx, userID)
}

// MarkAllAsRead marks all unread notifications as read for a user, returns count of updated rows
func (s *NotificationService) MarkAllAsRead(ctx context.Context, userID uuid.UUID) (int64, error) {
	s.logger.Debug(logging.General, logging.Update, "Marking all notifications as read", map[logging.ExtraKey]interface{}{
		"userId": userID,
	})

	return s.notifRepo.MarkAllAsReadByUserID(ctx, userID)
}

// GetUserNotifications retrieves notifications for a user
func (s *NotificationService) GetUserNotifications(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*models.Notification, int64, error) {
	return s.GetUserNotificationsInTenant(ctx, userID, uuid.Nil, limit, offset)
}

// GetUserNotificationsInTenant retrieves paginated notifications for a user,
// optionally scoped to a tenant. Pass uuid.Nil as tenantID to skip filtering.
func (s *NotificationService) GetUserNotificationsInTenant(ctx context.Context, userID, tenantID uuid.UUID, limit, offset int) ([]*models.Notification, int64, error) {
	s.logger.Debug(logging.General, logging.Select, "Getting user notifications", map[logging.ExtraKey]interface{}{
		"userId":   userID,
		"tenantId": tenantID,
		"limit":    limit,
		"offset":   offset,
	})

	return s.notifRepo.GetByUserIDInTenant(ctx, userID, tenantID, limit, offset)
}

// GetUserNotificationsFiltered retrieves paginated notifications for a user
// with optional tenant scope, read-status, type and text-search filters.
// readOnly: nil = all, true = unread only, false = read only.
func (s *NotificationService) GetUserNotificationsFiltered(ctx context.Context, userID, tenantID uuid.UUID, readOnly *bool, typeFilter, search string, limit, offset int) ([]*models.Notification, int64, error) {
	s.logger.Debug(logging.General, logging.Select, "Getting user notifications (filtered)", map[logging.ExtraKey]interface{}{
		"userId":   userID,
		"tenantId": tenantID,
		"limit":    limit,
		"offset":   offset,
	})

	return s.notifRepo.GetByUserIDFiltered(ctx, userID, tenantID, readOnly, typeFilter, search, limit, offset)
}

// GetUnreadNotifications retrieves unread notifications for a user
func (s *NotificationService) GetUnreadNotifications(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*models.Notification, int64, error) {
	s.logger.Debug(logging.General, logging.Select, "Getting unread notifications", map[logging.ExtraKey]interface{}{
		"userId": userID,
	})

	return s.notifRepo.GetUnreadByUserID(ctx, userID, limit, offset)
}

// MarkAsRead marks a notification as read
func (s *NotificationService) MarkAsRead(ctx context.Context, notificationID uuid.UUID) error {
	s.logger.Debug(logging.General, logging.Update, "Marking notification as read", map[logging.ExtraKey]interface{}{
		"notificationId": notificationID,
	})

	return s.notifRepo.MarkAsRead(ctx, notificationID)
}

// GetNotificationLogs retrieves logs for a notification
func (s *NotificationService) GetNotificationLogs(ctx context.Context, notificationID uuid.UUID) ([]*models.NotificationLog, error) {
	return s.logRepo.GetByNotificationID(ctx, notificationID)
}

// ListAllNotifications retrieves paginated notifications with admin-level filters
func (s *NotificationService) ListAllNotifications(ctx context.Context, filter repository.NotificationListFilter) ([]*models.Notification, int64, error) {
	return s.notifRepo.ListAll(ctx, filter)
}

// logManualRetry writes an audit entry to notification_logs so operator
// retries are visible on the notification timeline (same table the worker
// uses for created/sending/sent/retrying/dead_letter events). Failures are
// logged but never block the retry itself.
func (s *NotificationService) logManualRetry(ctx context.Context, notificationID uuid.UUID) {
	if s.logRepo == nil {
		return
	}
	log := &models.NotificationLog{
		NotificationID: notificationID,
		Action:         "manual_retry",
		Status:         models.NotificationStatusPending,
		Message:        "Manually requeued for one more delivery attempt",
	}
	if err := s.logRepo.Create(ctx, log); err != nil {
		s.logger.Warn(logging.General, logging.Update, "Failed to record manual retry audit log", map[logging.ExtraKey]interface{}{
			"notificationId": notificationID,
			"error":          err.Error(),
		})
	}
}

// RetryNotification retries a failed/dead notification.
//
// A manual retry re-queues the SAME notification for exactly ONE more delivery
// attempt. It never resets retry_count to zero and never grants a fresh
// automatic-retry budget: retry_count is pinned to max_retries so the worker's
// handleFailure sees RetryCount >= MaxRetries and goes straight to dead-letter
// on the next failure. This matches the product rule "just retry the same
// notification once" — an exhausted notification must not get 3 more retries.
// The update is atomic (conditional UPDATE), so a concurrent worker write can
// never be lost, and the audit log entry is written after a successful requeue.
func (s *NotificationService) RetryNotification(ctx context.Context, notificationID uuid.UUID) error {
	notif, err := s.notifRepo.GetByID(ctx, notificationID)
	if err != nil {
		return fmt.Errorf("notification not found: %w", err)
	}

	// Validate state: only terminal states failed/dead can be manually retried.
	// retrying notifications are already being processed by the worker.
	switch notif.Status {
	case models.NotificationStatusFailed, models.NotificationStatusDead:
		// Valid for manual retry
	default:
		return fmt.Errorf("cannot retry notification with status '%s': only failed/dead statuses can be retried", notif.Status)
	}

	// Atomic conditional update — status must still be failed/dead at write
	// time, so this is safe against concurrent worker updates.
	updated, err := s.notifRepo.RetryByID(ctx, notificationID)
	if err != nil {
		return fmt.Errorf("failed to retry notification: %w", err)
	}
	if !updated {
		return fmt.Errorf("notification is no longer in a retryable state")
	}

	s.logManualRetry(ctx, notificationID)
	s.publishNotificationStatus(notificationID, models.NotificationStatusPending)
	return nil
}

// BulkRetryNotifications retries multiple failed/dead notifications by ID.
// Each is re-queued for exactly one more attempt (same semantics as
// RetryNotification). Returns the number of notifications actually requeued;
// IDs that are not in a retryable state are skipped. Audit log entries are
// written only for IDs that actually qualified for retry.
func (s *NotificationService) BulkRetryNotifications(ctx context.Context, ids []uuid.UUID) (int64, error) {
	if len(ids) == 0 {
		return 0, fmt.Errorf("no notification ids provided")
	}
	s.logger.Debug(logging.General, logging.Update, "Bulk retrying notifications", map[logging.ExtraKey]interface{}{
		"count": len(ids),
	})

	// Resolve which ids are currently retryable BEFORE the update (the update
	// flips them to pending, so they would no longer match afterwards). This
	// also drives the audit log: only actually-requeued ids get an entry.
	retryable, err := s.notifRepo.GetRetryableIDs(ctx, ids)
	if err != nil {
		return 0, err
	}
	if len(retryable) == 0 {
		return 0, nil
	}

	retried, err := s.notifRepo.BulkRetry(ctx, retryable)
	if err != nil {
		return 0, err
	}

	for _, id := range retryable {
		s.logManualRetry(ctx, id)
		s.publishNotificationStatus(id, models.NotificationStatusPending)
	}
	return retried, nil
}

// RetryAllFailedNotifications re-queues every failed and dead-letter
// notification for one more attempt each. Returns the number requeued.
// Capped at 500 notifications per invocation to bound the size of a single
// administrative action.
func (s *NotificationService) RetryAllFailedNotifications(ctx context.Context) (int64, error) {
	s.logger.Debug(logging.General, logging.Update, "Retrying all failed notifications", nil)

	const maxBatch = 500
	ids, err := s.notifRepo.GetAllRetryableIDs(ctx, maxBatch)
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	retried, err := s.notifRepo.BulkRetry(ctx, ids)
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		s.logManualRetry(ctx, id)
		s.publishNotificationStatus(id, models.NotificationStatusPending)
	}
	return retried, nil
}

// CancelNotification cancels a pending/queued/retrying notification
func (s *NotificationService) CancelNotification(ctx context.Context, notificationID uuid.UUID) error {
	notif, err := s.notifRepo.GetByID(ctx, notificationID)
	if err != nil {
		return fmt.Errorf("notification not found: %w", err)
	}

	// Validate state: only pending, queued, retrying can be cancelled
	switch notif.Status {
	case models.NotificationStatusPending, models.NotificationStatusQueued, models.NotificationStatusRetrying:
		// Valid for cancel
	case models.NotificationStatusProcessing:
		// Allow cancel if processing but not sent yet
	default:
		return fmt.Errorf("cannot cancel notification with status '%s': only pending/queued/retrying statuses can be cancelled", notif.Status)
	}

	now := time.Now()
	notif.Status = models.NotificationStatusCancelled
	notif.CancelledAt = &now
	notif.UpdatedAt = now

	if err := s.notifRepo.Update(ctx, notif); err != nil {
		return err
	}
	s.publishNotificationStatus(notificationID, models.NotificationStatusCancelled)
	return nil
}

// MarkAsSeen marks a notification as seen
func (s *NotificationService) MarkAsSeen(ctx context.Context, notificationID uuid.UUID) error {
	return s.notifRepo.MarkAsSeen(ctx, notificationID)
}

// MarkAsClicked marks a notification as clicked
func (s *NotificationService) MarkAsClicked(ctx context.Context, notificationID uuid.UUID) error {
	return s.notifRepo.MarkAsClicked(ctx, notificationID)
}

// GetProviderAttemptRecorder returns the shared attempt recorder (provider
// request lifecycle logging). It is non-nil even when the feature is disabled
// (Recorder.Enabled gates persistence).
func (s *NotificationService) GetProviderAttemptRecorder() *attemptlog.Recorder {
	return s.attemptRecorder
}

// GetProviderAttemptRepository returns the provider attempt repository for
// admin/API read access.
func (s *NotificationService) GetProviderAttemptRepository() repository.ProviderAttemptRepository {
	return s.attemptRepo
}

// GetAttemptsFromLogs maps notification logs to attempt-style responses
func (s *NotificationService) GetAttemptsFromLogs(ctx context.Context, notificationID uuid.UUID) ([]*models.NotificationLog, error) {
	return s.logRepo.GetByNotificationID(ctx, notificationID)
}	// GetPushConfig retrieves push provider config from database
func (s *NotificationService) GetPushConfig(ctx context.Context) (map[string]string, error) {
	setting, err := s.settingRepo.GetByKey(ctx, SettingKeyPushProviders)
	if err != nil {
		return nil, fmt.Errorf("push provider config not found in database")
	}

	// Parse the JSON config value to extract the provider name
	var cfg map[string]interface{}
	if err := json.Unmarshal([]byte(setting.Value), &cfg); err != nil {
		return nil, fmt.Errorf("invalid push provider config JSON: %w", err)
	}

	providerName := ""
	if p, ok := cfg["provider"].(string); ok {
		providerName = p
	}

	return map[string]string{
		"provider": providerName,
	}, nil
}

// GetByIDempotencyKey finds a notification by idempotency key
func (s *NotificationService) GetByIDempotencyKey(ctx context.Context, key string) (*models.Notification, error) {
	return s.notifRepo.GetByIDempotencyKey(ctx, key)
}

// GetRepository returns the underlying notification repository for direct access
func (s *NotificationService) GetRepository() repository.NotificationRepository {
	return s.notifRepo
}

// ContentRedactMode returns the configured content-redaction mode for provider
// attempt logs ("auto" | "always" | "never"). Defaults to "auto". Unknown
// stored values fall back to the default; read failures never block sends.
func (s *NotificationService) ContentRedactMode(ctx context.Context) string {
	if s.settingRepo == nil {
		return models.RedactModeAuto
	}
	setting, err := s.settingRepo.GetByKey(ctx, models.SettingKeyProviderLogsRedactMode)
	if err != nil || setting == nil || setting.Value == "" {
		return models.RedactModeAuto
	}
	switch setting.Value {
	case models.RedactModeAuto, models.RedactModeAlways, models.RedactModeNever:
		return setting.Value
	default:
		return models.RedactModeAuto
	}
}

// ShouldRedactContent reports whether sensitive content (OTP codes, tokens,
// message params, recipients) must be redacted for a given provider.
//   - always → redact everything
//   - never  → keep everything visible
//   - auto (default) → redact real providers, keep mock providers visible
func (s *NotificationService) ShouldRedactContent(ctx context.Context, provider string) bool {
	switch s.ContentRedactMode(ctx) {
	case models.RedactModeAlways:
		return true
	case models.RedactModeNever:
		return false
	default:
		return !ismock.IsMock(provider)
	}
}

// GetConfig returns the service configuration
func (s *NotificationService) GetConfig() *config.Config {
	return s.cfg
}

// MaskEmail masks an email address for PII protection
func MaskEmail(email string) string {
	if email == "" {
		return ""
	}
	parts := strings.Split(email, "@")
	if len(parts) != 2 {
		return "***@***"
	}
	local := parts[0]
	domain := parts[1]
	if len(local) <= 2 {
		return local[:1] + "***@" + domain
	}
	return local[:1] + "***" + local[len(local)-1:] + "@" + domain
}

// MaskPhone masks a phone number for PII protection
func MaskPhone(phone string) string {
	if phone == "" || len(phone) < 4 {
		return phone
	}
	masked := phone[:2] + strings.Repeat("*", len(phone)-4) + phone[len(phone)-2:]
	return masked
}

// MaskRecipient returns a masked recipient string based on type heuristic
func MaskRecipient(email, phone, userID string) string {
	if email != "" {
		return MaskEmail(email)
	}
	if phone != "" {
		return MaskPhone(phone)
	}
	if userID != "" {
		if len(userID) > 8 {
			return userID[:8] + "***"
		}
		return userID
	}
	return ""
}
