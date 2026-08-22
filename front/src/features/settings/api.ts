import { http } from '@/shared/api/http-client';

export interface NotificationSettings {
  defaultEmailProviderId?: string | null;
  defaultSmsProviderId?: string | null;
  defaultPushProviderId?: string | null;
  defaultWebhookProviderId?: string | null;
  enabledChannels: {
    email: boolean;
    sms: boolean;
    push: boolean;
    webhook: boolean;
    inApp: boolean;
  };
  retryPolicy: {
    enabled: boolean;
    maxAttempts: number;
    backoffStrategy: 'fixed' | 'linear' | 'exponential';
    initialDelaySeconds: number;
    maxDelaySeconds: number;
  };
  rateLimit: {
    enabled: boolean;
    perMinute: number;
    perHour: number;
  };
  quietHours?: {
    enabled: boolean;
    timezone: string;
    start: string;
    end: string;
  } | null;
  retentionDays: number;
  /**
   * Controls redaction of sensitive content (OTP codes, tokens, message params)
   * in provider logs and recipient display:
   *  - auto   (default): redact real providers, keep mock providers visible
   *  - always: redact everything
   *  - never : keep everything visible
   */
  contentRedactMode: 'auto' | 'always' | 'never';
}

export async function fetchNotificationSettings(): Promise<NotificationSettings> {
  return http.get<NotificationSettings>('/admin/notifications/settings/notifications');
}

export async function updateNotificationSettings(
  input: Partial<NotificationSettings>,
): Promise<NotificationSettings> {
  return http.patch<NotificationSettings>('/admin/notifications/settings/notifications', input);
}
