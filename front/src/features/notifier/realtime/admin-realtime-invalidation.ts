'use client';

import type { QueryClient } from '@tanstack/react-query';
import { notifierKeys } from '@/features/notifier/api/notifier-queries';
import { notificationsKeys } from '@/features/notifications/query-keys';
import { deliveriesKeys } from '@/features/deliveries/query-keys';
import { providersKeys } from '@/features/providers/query-keys';
import { templatesKeys } from '@/features/templates/query-keys';
import { remindersKeys } from '@/features/reminders/query-keys';
import { deliveryControlKeys } from '@/features/delivery-control/query-keys';
import type { AdminRealtimeEvent } from './admin-realtime-client';

/**
 * Registry mapping admin SSE event types to the React Query keys they
 * invalidate. The backend pushes only IDs + safe metadata; on each event we
 * invalidate the affected queries so the existing hooks refetch full records
 * through the REST API (redaction stays server-side).
 */

export function handleAdminRealtimeEvent(
  queryClient: QueryClient,
  event: AdminRealtimeEvent,
): void {
  const id = typeof event.data?.id === 'string' ? event.data.id : undefined;

  switch (event.type) {
    case 'notification.created':
    case 'notification.status_changed': {
      // The admin /notifications page reads through notificationsKeys (the
      // features/notifications namespace), not the notifier-api namespace.
      queryClient.invalidateQueries({ queryKey: notificationsKeys.lists() });
      queryClient.invalidateQueries({ queryKey: notificationsKeys.details() });
      queryClient.invalidateQueries({ queryKey: notifierKeys.notifications.lists() });
      queryClient.invalidateQueries({ queryKey: notifierKeys.deliveries.lists() });
      // The /deliveries page reads through the features/deliveries namespace.
      queryClient.invalidateQueries({ queryKey: deliveriesKeys.lists() });
      queryClient.invalidateQueries({ queryKey: deliveriesKeys.details() });
      queryClient.invalidateQueries({ queryKey: notifierKeys.providerAttempts.lists() });
      queryClient.invalidateQueries({ queryKey: notifierKeys.dashboard.all });
      if (id) {
        queryClient.invalidateQueries({ queryKey: notifierKeys.notifications.detail(id) });
        queryClient.invalidateQueries({ queryKey: notifierKeys.notifications.attempts(id) });
        queryClient.invalidateQueries({ queryKey: notifierKeys.notifications.deliveries(id) });
        queryClient.invalidateQueries({ queryKey: notifierKeys.providerAttempts.lists() });
      }
      break;
    }

    case 'queue.stats_changed':
      queryClient.invalidateQueries({ queryKey: notifierKeys.dashboard.queue() });
      queryClient.invalidateQueries({ queryKey: notifierKeys.dashboard.overview() });
      queryClient.invalidateQueries({ queryKey: notifierKeys.dashboard.all });
      break;

    case 'worker.stats_changed':
      queryClient.invalidateQueries({ queryKey: notifierKeys.dashboard.workers() });
      queryClient.invalidateQueries({ queryKey: notifierKeys.dashboard.all });
      break;

    case 'delivery_control.state_changed':
      queryClient.invalidateQueries({ queryKey: deliveryControlKeys.all });
      queryClient.invalidateQueries({ queryKey: notifierKeys.dashboard.all });
      queryClient.invalidateQueries({ queryKey: notifierKeys.notifications.lists() });
      break;

    case 'provider.health_changed':
      queryClient.invalidateQueries({ queryKey: notifierKeys.providers.health() });
      queryClient.invalidateQueries({ queryKey: notifierKeys.providers.all });
      // The /providers page reads through the features/providers namespace.
      queryClient.invalidateQueries({ queryKey: providersKeys.lists() });
      queryClient.invalidateQueries({ queryKey: providersKeys.details() });
      queryClient.invalidateQueries({ queryKey: ['providers', 'health'] });
      queryClient.invalidateQueries({ queryKey: notifierKeys.dashboard.all });
      break;

    case 'provider.balance_changed':
      // Balance state lives in the providers feature (separate query keys).
      // The 'balance-detail' prefix invalidation covers per-provider ids too.
      queryClient.invalidateQueries({ queryKey: ['providers', 'balance-health'] });
      queryClient.invalidateQueries({ queryKey: ['providers', 'balance-detail'] });
      queryClient.invalidateQueries({ queryKey: ['providers', 'credit-alerts'] });
      queryClient.invalidateQueries({ queryKey: notifierKeys.providers.all });
      queryClient.invalidateQueries({ queryKey: notifierKeys.dashboard.all });
      break;

    case 'admin.config_changed': {
      const entity = event.data?.entity;
      if (entity === 'provider') {
        queryClient.invalidateQueries({ queryKey: notifierKeys.providers.all });
        queryClient.invalidateQueries({ queryKey: providersKeys.lists() });
      } else if (entity === 'template') {
        queryClient.invalidateQueries({ queryKey: notifierKeys.templates.lists() });
        queryClient.invalidateQueries({ queryKey: notifierKeys.templates.details() });
        queryClient.invalidateQueries({ queryKey: templatesKeys.lists() });
        queryClient.invalidateQueries({ queryKey: templatesKeys.details() });
      } else if (entity === 'settings') {
        queryClient.invalidateQueries({ queryKey: ['settings', 'notifications'] });
      } else {
        queryClient.invalidateQueries({ queryKey: notifierKeys.providers.all });
        queryClient.invalidateQueries({ queryKey: notifierKeys.templates.lists() });
        queryClient.invalidateQueries({ queryKey: notifierKeys.templates.details() });
        queryClient.invalidateQueries({ queryKey: notifierKeys.reminders.lists() });
        queryClient.invalidateQueries({ queryKey: providersKeys.lists() });
        queryClient.invalidateQueries({ queryKey: templatesKeys.lists() });
        queryClient.invalidateQueries({ queryKey: remindersKeys.lists() });
      }
      break;
    }

    default:
      break;
  }
}
