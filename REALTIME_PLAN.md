# Realtime Admin Dashboards — MiniSource (Notifier + Auth)

Live implementation plan. Updated as work progresses (see **Status** section).

## Goal

Make the Notifier and Auth admin frontends as realtime as possible — every page and
component that shows live operational data (dashboard metrics, notification lists,
delivery state, provider health, queue stats, login/session activity, audit logs).

Use case: a handful of admins using these panels for **management and monitoring**.
No need to scale to thousands of concurrent users — the design targets low connection
count, low bandwidth, and immediate updates.

## Architecture

**Event-driven cache invalidation over React Query** — not per-widget data channels.

- The backend pushes small, typed, **sanitized** events: `notification.status_changed`,
  `delivery_control.state_changed`, `provider.health_changed`, `login.failed`, ...
  Never OTP/token/body payloads — only IDs + safe metadata. The frontend refetches the
  full record through the existing REST API (redaction stays server-side, one place).
- The frontend holds **one realtime connection per service** and a central
  `event → queryKey` invalidation registry. On an event it calls
  `queryClient.invalidateQueries(...)`; every page/component using those query keys
  updates automatically. React Query dedupes bursts and refetches in the background.
- **Transport**: SSE is the primary channel (one-way push covers ~95% of needs, simple,
  auto-reconnect). WebSocket stays where bidirectional is genuinely needed (existing
  notification-center WS for user notifications; later: live test-center / delivery
  control actions). **Polling is the degraded fallback** (existing `refetchInterval`
  hooks) whenever the realtime connection is down.
- **Gateway**: MiniSource uses the **Go gateway backend** (NOT Traefik). The proxy must
  pass `Upgrade`/`Connection` headers for WS and must not buffer SSE responses.

### Why SSE over WebSocket for this

| | SSE | WebSocket |
|---|---|---|
| Direction | Server→client (what we need) | Bidirectional |
| Reconnect | Built-in (EventSource) | Manual |
| Through proxies | Standard HTTP | Upgrade handling required |
| Payload format | text/event-stream | Frames |
| Complexity | Low | Higher |

WebSocket is already used for the user notification center and stays there.

## Current state (baseline, before Phase 1)

| Area | State |
|---|---|
| Notifier backend | User-notification WS hub exists (`internal/websocket`). No SSE, no admin event bus, no event publishing from services/worker. |
| Notifier frontend | `features/notifier/realtime/` client exists with ws/sse/polling modes but only `notification`/`unread_change` are actually wired; pages poll via `refetchInterval` (10–30s). |
| Auth backend | No realtime infra. Redis available (OTP, settings cache) — candidate for cross-instance Pub/Sub. |
| Auth frontend | No realtime, no polling; pages fetch once on load. |
| Gateway | Go Fiber proxy (no Traefik). WS/SSE proxying needs verification/configuration. |

## Event catalog (planned)

### Notifier (`event` names, `data` = sanitized JSON)

| Event | Payload (safe) | Invalidates |
|---|---|---|
| `notification.created` | `{id, tenantId, channel, status}` | notifications list, dashboard, recent failures |
| `notification.status_changed` | `{id, status, prevStatus, provider, tenantId}` | notification detail, deliveries, dashboard, attempts |
| `queue.stats_changed` | `{pending, processing, retrying, dead, throughput}` (coalesced ~5–10s) | dashboard queue, observability |
| `worker.stats_changed` | `{active, idle, failed, lastHeartbeat}` (coalesced) | observability |
| `delivery_control.state_changed` | `{state, actor, reason, version, heldCount}` | delivery-control page + banner |
| `provider.health_changed` | `{providerId, name, status, message}` | providers, dashboard provider health |
| `provider.balance_changed` | `{providerId, balanceValue, fetchedAt}` | provider balance card |
| `admin.config_changed` | `{entity: provider\|template\|setting, id}` | providers, templates, settings |

### Auth

| Event | Payload (safe) | Invalidates |
|---|---|---|
| `login.completed` / `login.failed` | `{userId?, target, reason, tenantId}` (no passwords) | login logs, users |
| `session.revoked` / `session.expired` | `{sessionId, userId}` | sessions page |
| `user.created` / `user.updated` / `user.status_changed` | `{id, status, tenantId}` | users list/detail, roles |
| `role.changed` / `permission.changed` | `{id, tenantId}` | roles, permissions |
| `tenant.membership_changed` | `{tenantId, userId, role}` | tenants, invitations |
| `settings.changed` | `{key, scope}` | settings page |
| `audit.entry_created` | `{id, actorId, action, resource}` (coalesced) | audit log |

## Phases

### Phase 1 — Foundation (Notifier)
- [ ] Backend: `internal/events` package — generic typed event bus (`Publish`/`Subscribe`),
      `Event{Type, Payload, Timestamp}`, safe payload helpers, in-process hub.
- [ ] Backend: SSE endpoint `GET /v1/admin/events` (admin auth), heartbeat every 20–30s,
      `X-Accel-Buffering: no`, flush per frame; per-connection unsubscribe on disconnect.
- [ ] Backend: wire the bus into `AppContext` + `NotificationService`; publish the first
      events (`delivery_control.state_changed`, `notification.created`).
- [ ] Frontend: realtime client (fetch-based SSE with `Authorization` header, reconnect
      backoff, heartbeat tolerance, visibility pause) + `event → queryKey` registry.
- [ ] Frontend: mount the invalidation hook once in the app shell; connection-status
      indicator; keep existing polling as fallback.

### Phase 2 — Notifier events & page wiring
- [ ] Publish notification lifecycle events from worker/handlers (status transitions only).
- [ ] Publish coalesced queue/worker stats; provider health/balance events; admin config events.
- [ ] Wire pages: dashboard, notifications, deliveries, delivery-control, observability,
      provider-logs, providers.
- [ ] e2e/unit tests + manual validation against a running stack.

### Phase 3 — Auth realtime
- [ ] Backend: `internal/events` (shared pattern) + SSE endpoint under admin auth.
- [ ] Publish login/session/user/role/tenant/settings/audit events (hook audit logger).
- [ ] Cross-instance fan-out via Redis Pub/Sub.
- [ ] Frontend: realtime client + invalidation map; wire users, roles, sessions,
      login-logs, tenants, settings, audit pages.

### Phase 4 — Gateway & production hardening
- [ ] Go gateway proxy: pass WS upgrade headers; no SSE buffering.
- [ ] Env configuration for all modes (`REALTIME_MODE=ws|sse|polling|disabled`).
- [ ] Docs + tests; update this plan's status/validation sections.

## Validation approach

- Backend: `go build ./...`, `go vet`, unit tests for the event bus + SSE handler
  (httptest), e2e where feasible.
- Frontend: `tsc --noEmit`, `eslint`, existing vitest suite (i18n parity etc.),
  manual browser check of live updates.
- Gateway: e2e request through the Go gateway for SSE and WS.

## Status

| Item | Status | Notes |
|---|---|---|
| Repos committed before start | ✅ | notifier `7fb66d9`, comment `8785075`, ticket `461c1db`, feedback `e7f812f` (go-sdk/auth/gateway were clean) |
| Phase 1 — events package | ⏳ pending | |
| Phase 1 — SSE endpoint | ⏳ pending | |
| Phase 1 — first published events | ⏳ pending | |
| Phase 1 — frontend realtime client + registry | ⏳ pending | |
| Phase 1 — app-shell mount + status indicator | ⏳ pending | |
| Phase 2 — event coverage | ⏳ pending | |
| Phase 3 — Auth | ⏳ pending | |
| Phase 4 — Gateway + hardening | ⏳ pending | |
