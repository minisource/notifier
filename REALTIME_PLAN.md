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
- [x] Publish notification lifecycle events from worker/handlers (status transitions only).
- [x] Publish coalesced queue/worker stats; provider health/balance events; admin config events.
- [x] Wire pages: dashboard, notifications, deliveries, delivery-control, observability,
      provider-logs, providers (via invalidation registry — hooks refetch REST).
- [x] Unit tests for the new publish paths; full backend suite green. Manual runtime
      validation of live SSE updates is still pending (needs a running stack).

### Phase 3 — Auth realtime
- [x] Backend: `internal/events` (bus + **Redis Pub/Sub relay** for cross-instance fan-out) + SSE endpoint `GET /v1/admin/events` (admin JWT group, both `/v1` and `/api/v1`).
- [x] Publish login/session/user/role/tenant/settings/audit events — `logLoginAttempt` choke point (login.completed/login.failed/session.revoked), admin handlers, and a `PublishingAuditLogger` wrapper (audit.entry_created on every persisted audit entry).
- [x] Cross-instance fan-out via Redis Pub/Sub (echo-guard by instance ID).
- [x] Frontend: realtime client + invalidation map; wired via `useAdminRealtime` (connects only for admins), status dot in topbar; users, roles, sessions, login-logs, tenants, settings, audit pages covered by the registry.
- [ ] Known coverage gaps: OAuth-provider and service-client mutations publish no event (other admins see changes on next poll/refetch).

### Phase 4 — Gateway & production hardening
- [x] Go gateway proxy: pass WS upgrade headers; no SSE buffering (hijack tunnel).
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
| Phase 1 — events package | ✅ | `internal/events` — typed fan-out bus, 128-buffer, non-blocking publish, slow-consumer drop, `Close()` for shutdown, `Len()` for tests |
| Phase 1 — SSE endpoint | ✅ | `GET /v1/admin/events` under admin group (jwt + RequireAdmin). `text/event-stream` + `X-Accel-Buffering: no`, 25s heartbeat comment, per-frame flush, exits + unsubscribes on flush failure (no leak) |
| Phase 1 — first published events | ✅ | `delivery_control.state_changed` (pause/resume, sanitized) + `notification.created` (id/tenant/channel/status/priority only). Bus wired via `SetEventBus` in `services.go`; `Services.Events` + `AppContext.Events`; `Events.Close()` on shutdown in `main.go` |
| Phase 1 — frontend realtime client + registry | ✅ | `admin-realtime-client.ts` — fetch-based SSE with `Authorization` header, exponential backoff + jitter, 60s heartbeat tolerance, 401 → offline (no infinite retry), visibility pause, single-connection guard. `admin-realtime-invalidation.ts` — event→queryKey registry (notifications, deliveries, providerAttempts, dashboard, delivery-control, providers, templates, reminders) |
| Phase 1 — app-shell mount + status indicator | ✅ | `RealtimeStatusIndicator` in topbar (green/amber/red dot + live/sync label, tooltip), mounts `useAdminRealtime()` |
| Phase 1 — validation | ✅ | `go build` ok; 9 unit tests (bus 6 + SSE 3 incl. disconnect-leak) pass; `tsc --noEmit` clean for all new files; locales parity 2/2. Pre-existing: eslint config crash + 16 `React` unused errors from uncommitted `tsconfig.json` (`jsx: react-jsx`) — not from this change |
| Phase 2 — event coverage | ✅ | Worker publishes `notification.status_changed` (sending/sent/retrying/canceled/held) + coalesced `queue.stats_changed`/`worker.stats_changed` (10s ticker, busy counter, bounded DB read). Service publishes status changes on sync-send, manual retry (single + bulk + all), cancel. `BalanceService` publishes `provider.balance_changed` after every refresh (manual + scheduler). Handlers publish `admin.config_changed` (provider/template/settings) and `provider.health_changed` (POST health-check + test only). Frontend registry invalidates balance-health/detail/alerts + settings keys |
| Phase 2 — validation | ✅ | `go build ./...` ok; full `go test ./...` green (worker/service/handlers/events included); 2 new worker publish tests pass; frontend `tsc --noEmit` clean for touched files; locales parity 2/2. Code review fixes applied (bulk-retry publish, balance settings/ack publish, bounded stats DB read) |
| Phase 3 — Auth backend | ✅ | `internal/events` (bus + Redis relay with instance-ID echo guard); SSE `GET /v1/admin/events` under admin group (jwt + RequireRoles); login/logout events from `logLoginAttempt` (login.completed / login.failed / session.revoked); admin handler publishes (users/roles/permissions/tenants/members/settings/sessions); `PublishingAuditLogger` wraps `audit.NewService` → audit.entry_created; bus wired in services.go/handlers.go/router.go, `Events.Close()` on shutdown |
| Phase 3 — Auth frontend | ✅ | `features/realtime/`: fetch-based SSE client (Authorization header, backoff, heartbeat tolerance, visibility pause, 401→offline), invalidation registry over `QUERY_KEYS` (login-logs, sessions, users, roles, permissions, tenants, settings, audit), `useAdminRealtime` (admin-only to avoid 403 retry loops), status dot in topbar, fa/en i18n keys |
| Phase 3 — validation | ✅ | Auth: `go build ./...` ok, full `go test ./...` green (8 new events-bus tests incl. nil-redis degradation), gofmt clean, `tsc --noEmit` clean for touched files. Review fixes: audit.entry_created implemented (was dead), OTPVerify mapping removed (unused action), relay closure warn log, store-selector subscriptions. Manual runtime validation of live SSE updates still pending (needs a running stack) |
| Phase 4 — Gateway streaming | ✅ | `internal/proxy` hijack tunnel: `isStreamingRequest` (WS upgrade OR `Accept: text/event-stream`) → `forwardStream` serializes the upstream request, `HijackSetNoResponse(true)` + `Hijack` → `runTunnel` (dial 10s, handshake 30s, then unbounded stream; relays upstream status line + headers verbatim via `ResponseHeader.WriteTo`; bidirectional `io.Copy`, closes both ends when one direction ends). Buffered path unchanged. Gateway routes: `notifier-admin-events` at `/v1/notifier/admin/events` (strip `/v1/notifier`, prefix `/v1`) so notifier SSE can't collide with auth's `/v1/admin/events` (auth-admin catch-all). Notifier frontend SSE URL → `${notifierRuntimeConfig.apiBaseUrl}/notifier/admin/events`. Tests: SSE streams chunk-by-chunk (500ms gap proves no buffering), WS 101 handshake + bidirectional echo through the tunnel, buffered JSON path unchanged; health tests re-derived from `healthFailThreshold`. Gateway `go build ./...` + full `go test ./...` green; notifier frontend `tsc --noEmit` clean. Known limits: non-streaming responses on SSE paths hold the tunnel until upstream closes; direct-backend `NEXT_PUBLIC_NOTIFIER_API_URL` needs the gateway URL for the stream; auth/notifier WS endpoints still need runtime validation against a running stack |
