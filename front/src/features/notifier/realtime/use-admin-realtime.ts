'use client';

import { useEffect, useRef } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { adminRealtimeClient, type AdminRealtimeEvent } from './admin-realtime-client';
import { handleAdminRealtimeEvent } from './admin-realtime-invalidation';
import { authAdapter } from '@/shared/auth/auth-adapter';
import { notifierRuntimeConfig } from '@/features/notifier/config/notifier-config';
import { useAdminAuth } from '@/features/auth/admin-auth-context';

const EVENT_TYPES = [
  'notification.created',
  'notification.status_changed',
  'queue.stats_changed',
  'worker.stats_changed',
  'delivery_control.state_changed',
  'provider.health_changed',
  'provider.balance_changed',
  'admin.config_changed',
];

/**
 * Connects the admin SSE stream while the user is authenticated and routes
 * every event through the query-key invalidation registry. Existing hooks
 * with refetchInterval keep working as a polling fallback.
 *
 * Reconnects on visibility change (the client pauses while hidden).
 */
export function useAdminRealtime(): void {
  const queryClient = useQueryClient();
  const urlRef = useRef<string | null>(null);
  // Subscribe to auth state so the connection starts/stops with login state.
  // Without this, a stale/expired token at mount leaves the stream dead
  // forever — re-logging in never reconnects until a full page reload.
  const { isAuthenticated, isAdmin } = useAdminAuth();

  useEffect(() => {
    if (!isAuthenticated) return;
    if (!isAdmin) return;
    if (notifierRuntimeConfig.realtimeMode === 'disabled') return;

    // Through the gateway the notifier SSE lives at /v1/notifier/admin/events
    // (rewritten upstream to /v1/admin/events) so it cannot collide with the
    // auth service's /v1/admin/events stream. apiBaseUrl is '/v1' relative by
    // default (gateway topology). When NEXT_PUBLIC_NOTIFIER_API_URL points at
    // the notifier backend directly, the backend only serves the native path
    // /v1/admin/events — set it to the gateway URL for the stream to work.
    const url = `${notifierRuntimeConfig.apiBaseUrl}/notifier/admin/events`;
    urlRef.current = url;

    const unsubscribes = EVENT_TYPES.map((type) =>
      adminRealtimeClient.on(type, (event: AdminRealtimeEvent) => {
        handleAdminRealtimeEvent(queryClient, event);
      }),
    );

    adminRealtimeClient.connect(url, () => authAdapter.getAccessToken());

    const handleVisibility = () => {
      if (document.hidden) {
        // Pause the stream while the tab is hidden; polling fallbacks keep
        // the data fresh, and we reconnect when the tab is visible again.
        adminRealtimeClient.disconnect();
      } else if (urlRef.current) {
        adminRealtimeClient.connect(urlRef.current, () => authAdapter.getAccessToken());
      }
    };
    document.addEventListener('visibilitychange', handleVisibility);

    return () => {
      document.removeEventListener('visibilitychange', handleVisibility);
      unsubscribes.forEach((unsub) => unsub());
      adminRealtimeClient.disconnect();
    };
  }, [queryClient, isAuthenticated, isAdmin]);
}
