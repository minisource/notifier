'use client';

import { useTranslations } from 'next-intl';
import { useParams } from 'next/navigation';
import { Card, CardContent } from '@minisource/ui';
import { StatusBadge } from '@/components/shared/status-badge';
import { Badge } from '@minisource/ui';
import { formatRelativeTime } from '@/lib/utils/date';
import { formatMilliseconds, isMockProvider } from '@/lib/utils/format';
import { cn } from '@/lib/utils';
import { AlertTriangle, Timer, RotateCcw, Server, FileText } from 'lucide-react';
import type { NotificationDelivery } from '../types';
import type { Delivery as DeliveryFeatureDelivery } from '@/features/deliveries/types';
import { ProviderErrorHelp } from '@/features/providers/components/provider-error-help';

interface NotificationAttemptsListProps {
  deliveries: NotificationDelivery[] | DeliveryFeatureDelivery[];
  loading?: boolean;
}

export function NotificationAttemptsList({ deliveries, loading }: NotificationAttemptsListProps) {
  const t = useTranslations();
  const params = useParams();
  const locale = (params?.locale as string) || 'en';
  const isRtl = locale === 'fa';

  if (loading) {
    return (
      <div className="space-y-3">
        {Array.from({ length: 3 }).map((_, i) => (
          <div key={i} className="h-20 animate-pulse rounded-lg bg-muted" />
        ))}
      </div>
    );
  }

  if (deliveries.length === 0) {
    return (
      <div className="flex flex-col items-center justify-center py-12 text-center">
        <Timer className="h-10 w-10 text-muted-foreground/50" />
        <p className="mt-3 text-sm text-muted-foreground">{t('notifications.attempts.no_attempts')}</p>
      </div>
    );
  }

  return (
    <div className="space-y-4">
      {deliveries.map((delivery) => (
        <Card key={delivery.id} className="overflow-hidden">
          <CardContent className="p-4">
            {/* Delivery header */}
            <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <Server className="h-4 w-4 text-muted-foreground" />
                <span className="text-sm font-medium">{delivery.provider}</span>
                <StatusBadge status={delivery.status} size="sm" />
              </div>
              <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                {(delivery.subject || delivery.body) && (
                  <Badge variant="outline" className="gap-1">
                    <FileText className="h-3 w-3" />
                    {t('notifications.payload')}
                  </Badge>
                )}
              </div>
              <div className="flex items-center gap-2 text-xs text-muted-foreground">
                <span>{delivery.attemptCount}/{delivery.maxAttempts} {t('deliveries.attempts')}</span>
                {delivery.nextRetryAt && (
                  <Badge variant="outline" className="gap-1 text-xs">
                    <RotateCcw className="h-3 w-3" />
                    {formatRelativeTime(delivery.nextRetryAt, locale)}
                  </Badge>
                )}
              </div>
            </div>

            {/* Message content (subject + body) — the actual payload this
                delivery sent. Shown only for mock providers (real providers
                keep message content redacted per the content-redaction policy). */}
            {isMockProvider(delivery.provider) && (delivery.subject || delivery.body) && (
              <div className="mb-3 rounded-lg border bg-muted/30 p-3 text-sm" dir={isRtl ? 'rtl' : 'ltr'}>
                {delivery.subject && (
                  <div className="flex items-start gap-2">
                    <FileText className="mt-0.5 h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                    <div className="min-w-0">
                      <span className="text-xs text-muted-foreground">{t('notifications.subject')}: </span>
                      <span className="font-medium break-words">{delivery.subject}</span>
                    </div>
                  </div>
                )}
                {delivery.body && (
                  <div className="mt-1 flex items-start gap-2">
                    <FileText className="mt-0.5 h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                    <div className="min-w-0">
                      <span className="text-xs text-muted-foreground">{t('notifications.body')}: </span>
                      <p className="mt-0.5 whitespace-pre-wrap break-words text-sm">{delivery.body}</p>
                    </div>
                  </div>
                )}
              </div>
            )}

            {/* Attempts list */}
            <div className="space-y-1.5" dir={isRtl ? 'rtl' : 'ltr'}>
              {delivery.attempts.map((attempt) => (
                <div
                  key={attempt.id}
                  className={cn(
                    'flex flex-wrap items-center justify-between gap-2 rounded-md border p-2.5 text-sm',
                    attempt.status === 'failed' || attempt.status === 'dead'
                      ? 'border-red-200 bg-red-50/50 dark:border-red-900/50 dark:bg-red-950/10'
                      : attempt.status === 'delivered'
                        ? 'border-green-200 bg-green-50/50 dark:border-green-900/50 dark:bg-green-950/10'
                        : 'border-border bg-muted/20'
                  )}
                >
                  <div className="flex items-center gap-2">
                    <span className="text-xs font-medium text-muted-foreground">
                      #{attempt.attemptNumber}
                    </span>
                    <StatusBadge status={attempt.status} size="sm" />
                    {attempt.errorCode && (
                      <code className="rounded bg-muted px-1.5 py-0.5 text-[10px] font-mono text-red-600 dark:text-red-400">
                        {attempt.errorCode}
                      </code>
                    )}
                  </div>
                  <div className="flex items-center gap-3 text-xs text-muted-foreground">
                    <span className="flex items-center gap-1">
                      <Timer className="h-3 w-3" />
                      {formatMilliseconds(attempt.processingTimeMs)}
                    </span>
                    <span>{formatRelativeTime(attempt.createdAt, locale)}</span>
                  </div>

                  {/* Error details */}
                  {attempt.errorMessage && (
                    <div className="w-full mt-1 text-xs">
                      <div className="flex items-start gap-1.5">
                        <AlertTriangle className="mt-0.5 h-3 w-3 shrink-0 text-red-500" />
                        <span className="text-red-600 dark:text-red-400">{attempt.errorMessage}</span>
                      </div>
                      <ProviderErrorHelp message={attempt.errorMessage} provider={delivery.provider} notificationId={delivery.notificationId} />
                    </div>
                  )}

                  {/* Provider response */}
                  {attempt.providerResponse && (
                    <div className="w-full mt-1 text-xs text-green-600 dark:text-green-400">
                      <span className="font-medium">{t('notifications.attempts.provider_response')}:</span>{' '}
                      {attempt.providerResponse}
                    </div>
                  )}
                </div>
              ))}
            </div>
          </CardContent>
        </Card>
      ))}
    </div>
  );
}
