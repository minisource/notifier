'use client';

import { useEffect, useState } from 'react';
import { useTranslations } from 'next-intl';
import {
  adminRealtimeClient,
  type AdminRealtimeStatus,
} from './admin-realtime-client';
import { useAdminRealtime } from './use-admin-realtime';
import { notifierRuntimeConfig } from '@/features/notifier/config/notifier-config';
import { authAdapter } from '@/shared/auth/auth-adapter';

const STATUS_DOT: Record<AdminRealtimeStatus, string> = {
  idle: 'bg-muted-foreground/40',
  connecting: 'bg-amber-500 animate-pulse',
  connected: 'bg-emerald-500',
  reconnecting: 'bg-amber-500 animate-pulse',
  offline: 'bg-red-500',
};

const STATUS_TITLE: Record<AdminRealtimeStatus, string> = {
  idle: 'realtime.status.idle',
  connecting: 'realtime.status.connecting',
  connected: 'realtime.status.connected',
  reconnecting: 'realtime.status.reconnecting',
  offline: 'realtime.status.offline',
};

/**
 * Small live-connection dot rendered in the topbar. It also mounts the admin
 * realtime subscription while authenticated (auth-disabled/local sessions
 * connect too, since the backend serves admin routes publicly in that mode).
 */
export function RealtimeStatusIndicator() {
  const t = useTranslations();
  useAdminRealtime();

  const [status, setStatus] = useState<AdminRealtimeStatus>(() =>
    adminRealtimeClient.getStatus(),
  );

  useEffect(() => {
    return adminRealtimeClient.onStatus(setStatus);
  }, []);

  const visible =
    notifierRuntimeConfig.realtimeMode !== 'disabled' &&
    authAdapter.isAuthenticated();

  if (!visible) return null;

  return (
    <span
      title={t(STATUS_TITLE[status])}
      className="inline-flex items-center gap-1.5 rounded-full border border-border/60 px-2 py-0.5 text-[10px] font-medium text-muted-foreground"
      role="status"
      aria-live="polite"
    >
      <span
        className={`h-2 w-2 rounded-full transition-colors ${STATUS_DOT[status]}`}
        aria-hidden="true"
      />
      {t(`realtime.status.${status === 'connected' ? 'live' : 'sync'}`)}
    </span>
  );
}
