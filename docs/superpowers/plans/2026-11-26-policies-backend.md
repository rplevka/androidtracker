# Backend Policy API Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Persist schedules, zone policy fields, the safety cap, and manual overrides; expose them through the device config, admin API, MQTT, and telemetry.

**Architecture:** Extend the existing `domain` types and Postgres repository, then add API routes and MQTT command topics. The phone remains the policy resolver; the backend stores policy and reports it in the config payload.

**Tech Stack:** Go, pgx/PostgreSQL/PostGIS, Paho MQTT, existing `net/http` router.

**Spec:** `docs/design-schedules-zones-overrides.md`

## Global Constraints

- `config/set` updates **base config only**. Override fields must never be accepted by `ConfigPatch`.
- Retained MQTT commands are ignored, including retained override commands.
- Any base-config, schedule, safety-cap, or override mutation increments `devices.config_version`.
- Zone policy/priority changes increment `zones.version` so `ZonesETag` changes.
- Defaults: safety cap 30 s / 60 s enabled; zone cooldown 300 s; override default 30 min, max 4 h.
- Zone priority is zone-wide, stored in `zones.priority`.
- Old clients must keep working: new config fields are optional and additive.
- No secrets, tokens, real addresses, or device identifiers in tests or fixtures.

## Review Focus

- A `config/set` payload containing `manual_override`, `schedules`, or `safety_cap` must be rejected by `DisallowUnknownFields`, not silently applied.
- A retained override command must not re-apply after reconnect.
- An override whose `override_until` is in the past must be omitted from `/v1/config` and shown inactive.
- A zone policy/priority update must bump the zone version, or the phone will keep the old zones ETag and never refetch.
- A config payload with policy fields must still parse on an old app and on a new app receiving an old backend payload.

---

## File Structure

- `internal/domain/types.go` — schedules, safety cap, override, zone policy fields, telemetry fields, config payload.
- `internal/domain/types_test.go` — pure type/default tests.
- `internal/store/migrations/009_policies.sql` — schema and defaults.
- `internal/store/store.go` — repository interface additions.
- `internal/store/postgres.go` — queries, hydration, version bumps.
- `internal/store/postgres_integration_test.go` — Postgres/PostGIS round trips.
- `internal/api/api.go` — routes, payloads, validation, config ETag.
- `internal/api/api_test.go` — fake repository + HTTP tests.
- `internal/mqtt/manager.go` — override command topic and controller.
- `internal/mqtt/discovery.go` — topics and optional state.
- `internal/mqtt/manager_test.go` — command decoding/retained behavior.
- `internal/mqtt/discovery_test.go` — topic/payload tests.

---

### Task 1: Policy domain types and defaults

**Files:**
- Modify: `internal/domain/types.go`
- Test: `internal/domain/types_test.go`

**Interfaces:**
- Consumes: existing `Zone`, `Config`, `Device`.
- Produces:
  - `type Schedule struct { ID string; Name string; Enabled bool; Days []int; Start string; End string; Priority int; LocationIntervalSeconds int; SyncIntervalSeconds int; Version int64; CreatedAt time.Time; UpdatedAt time.Time }`
  - `type ScheduleInput struct { Name string; Enabled bool; Days []int; Start string; End string; Priority int; LocationIntervalSeconds int; SyncIntervalSeconds int }`
  - `type SafetyCap struct { Enabled bool; LocationIntervalSeconds int; SyncIntervalSeconds int }`
  - `func DefaultSafetyCap() SafetyCap`
  - `type ManualOverride struct { LocationIntervalSeconds int; SyncIntervalSeconds int; OverrideUntil time.Time; CreatedAt time.Time; CreatedBy string; Source string }`
  - `func (o ManualOverride) ActiveAt(now time.Time) bool`
  - `type DevicePolicy struct { Schedules []Schedule; SafetyCap SafetyCap; ManualOverride *ManualOverride }`
  - `type ZonePresence struct { ZoneID string; State string; Since time.Time; LastEvent string; LastEventAt *time.Time }`
  - `type DeviceConfig struct { Config; Schedules []Schedule; SafetyCap SafetyCap; ManualOverride *ManualOverride; PolicyCapabilities []string }`
  - `type ZoneSteadyState struct { Mode string; LocationIntervalSeconds *int; SyncIntervalSeconds *int }`
  - `type ZoneBoost struct { Enabled bool; Seconds int; LocationIntervalSeconds int; SyncIntervalSeconds int }`

- [ ] **Step 1: Write the failing tests**

Add to `internal/domain/types_test.go`:

```go
func TestDefaultSafetyCap(t *testing.T) {
    cap := DefaultSafetyCap()
    if !cap.Enabled || cap.LocationIntervalSeconds != 30 || cap.SyncIntervalSeconds != 60 {
        t.Fatalf("unexpected defaults: %#v", cap)
    }
}

func TestManualOverrideActiveAt(t *testing.T) {
    until := time.Date(2026, 11, 26, 14, 15, 0, 0, time.UTC)
    override := ManualOverride{OverrideUntil: until}
    if !override.ActiveAt(until.Add(-time.Second)) {
        t.Fatal("override should be active before the deadline")
    }
    if override.ActiveAt(until) {
        t.Fatal("override should be inactive at the deadline")
    }
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/domain -run 'TestDefaultSafetyCap|TestManualOverrideActiveAt' -v`  
Expected: FAIL with undefined `DefaultSafetyCap` / `ManualOverride`.

- [ ] **Step 3: Implement the types and defaults**

Use JSON tags matching the spec: `location_interval_seconds`, `sync_interval_seconds`, `override_until`, `created_at`, `created_by`, `source`, `schedules`, `safety_cap`, `manual_override`, `policy_capabilities`, `allowed_area`, `steady_state`, `on_enter`, `on_exit`, `cooldown_seconds`.

`DefaultSafetyCap()` returns `{Enabled: true, LocationIntervalSeconds: 30, SyncIntervalSeconds: 60}`. `ActiveAt` returns `now.Before(o.OverrideUntil)`.

`Zone.Priority` already exists; keep it. Add the remaining zone policy fields:

```go
AllowedArea     bool            `json:"allowed_area"`
SteadyState     ZoneSteadyState `json:"steady_state"`
OnEnter         ZoneBoost       `json:"on_enter"`
OnExit          ZoneBoost       `json:"on_exit"`
CooldownSeconds int             `json:"cooldown_seconds"`
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/domain -run 'TestDefaultSafetyCap|TestManualOverrideActiveAt' -v`  
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/domain/types.go internal/domain/types_test.go
git commit -m "feat: add policy domain types"
```

---

### Task 2: Policy schema and zone storage

**Files:**
- Create: `internal/store/migrations/009_policies.sql`
- Modify: `internal/store/postgres.go`
- Test: `internal/store/postgres_integration_test.go`

**Interfaces:**
- Consumes: `Zone`, `ZoneInput`, `ZonePatch`, `SafetyCap`, `Schedule`, `ManualOverride`.
- Produces: zone queries that read/write `z.priority`, `allowed_area`, steady-state, enter/exit boosts, and `cooldown_seconds`; `zones.version` bumps on any policy/priority change.

- [ ] **Step 1: Write the migration**

Use the exact columns from the spec section 10.6. Add `zones.priority`, `allowed_area`, steady-state columns, enter/exit boost columns, and `cooldown_seconds`. Add `device_schedules`, `devices` safety-cap columns, and `device_overrides`. Copy legacy priority:

```sql
UPDATE zones z
SET priority = COALESCE((
    SELECT MAX(dz.priority) FROM device_zones dz WHERE dz.zone_id = z.id
), 0);
```

- [ ] **Step 2: Write the failing integration test**

Add `TestPostgresZonePolicyRoundTrip` to `postgres_integration_test.go` (skip when `DATABASE_URL` is unset). It should:
1. Migrate.
2. Create a zone with `priority=20`, `allowed_area=true`, custom steady state, enter/exit boosts, cooldown 300.
3. Read it back and assert every field.
4. Update only `allowed_area` and `priority`, then assert `version` increased and `domain.ZonesETag` changed.

- [ ] **Step 3: Run the test to verify it fails**

Run: `go test ./internal/store -run TestPostgresZonePolicyRoundTrip -v`  
Expected: FAIL because the columns/scans do not exist. (Without `DATABASE_URL` it skips; run with the integration database when available.)

- [ ] **Step 4: Implement zone reads/writes**

Update `scanZone`, `ListZones`, `GetZone`, `CreateZone`, `UpdateZone`, `ListDeviceZones`, `allDeviceZones`, and the zone query in `RecordLocations`:

- Read `z.priority` for the zone priority.
- Read `allowed_area`, steady-state, boost, and cooldown columns.
- Insert/update all new columns.
- Treat any policy or priority change as `zoneChanged` so `version = version + 1`.
- Keep `device_zones` for assignment only; do not use `dz.priority` for policy.

- [ ] **Step 5: Run the tests to verify they pass**

Run: `go test ./internal/store -run TestPostgresZonePolicyRoundTrip -v`  
Expected: PASS with `DATABASE_URL`; SKIP without it.

- [ ] **Step 6: Commit**

```bash
git add internal/store/migrations/009_policies.sql internal/store/postgres.go internal/store/postgres_integration_test.go
git commit -m "feat: store zone policy fields"
```

---

### Task 3: Zone policy API and validation

**Files:**
- Modify: `internal/domain/types.go`
- Modify: `internal/api/api.go`
- Test: `internal/api/api_test.go`

**Interfaces:**
- Consumes: `ZoneInput`, `ZonePatch`, new zone fields.
- Produces: `POST/PATCH /api/admin/zones` accepts `priority`, `allowed_area`, `steady_state`, `on_enter`, `on_exit`, `cooldown_seconds`; rejects invalid values.

- [ ] **Step 1: Write the failing HTTP tests**

Add to `api_test.go`:

```go
func TestAdminCanCreateZoneWithPolicy(t *testing.T) {
    repo := &fakeRepository{}
    server := New(repo, "admin-secret")
    body := `{"name":"School","kind":"school","geometry":{"type":"Polygon","coordinates":[[[0,0],[0,1],[1,1],[0,0]]]},"priority":20,"allowed_area":true,"cooldown_seconds":300,"on_enter":{"boost_enabled":true,"boost_seconds":600,"location_interval_seconds":10,"sync_interval_seconds":30}}`
    // assert 201, priority 20, allowed area true, boost values
}
```

Also test: priority 1001 rejected; negative cooldown rejected; custom steady state without intervals rejected; boost enabled with zero seconds rejected.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/api -run 'TestAdminCanCreateZoneWithPolicy|TestZonePolicyValidation' -v`  
Expected: FAIL.

- [ ] **Step 3: Implement input normalization and validation**

Extend `ZoneInput`/`ZonePatch` with pointer fields. In `normalizeZoneInput`/`normalizeZonePatch`:
- Priority default 0, range 0..1000.
- `allowed_area` default false.
- `steady_state.mode` default `inherit`; `custom` requires both intervals in 1..86400.
- `on_enter`/`on_exit` default disabled; if enabled, seconds 1..86400 and intervals 1..86400.
- `cooldown_seconds` default 300, range 0..86400.
- Keep existing geometry/name/color/hysteresis/dwell checks.

Update the fake repository's `CreateZone`/`UpdateZone` to copy the new fields.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/api -run 'TestAdminCanCreateZoneWithPolicy|TestZonePolicyValidation' -v`  
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/domain/types.go internal/api/api.go internal/api/api_test.go
git commit -m "feat: validate zone policy fields"
```

---

### Task 4: Schedules store and API

**Files:**
- Modify: `internal/store/store.go`
- Modify: `internal/store/postgres.go`
- Modify: `internal/api/api.go`
- Test: `internal/store/postgres_integration_test.go`
- Test: `internal/api/api_test.go`

**Interfaces:**
- Produces repository methods:
  - `ListSchedules(ctx context.Context, deviceID string) ([]domain.Schedule, error)`
  - `CreateSchedule(ctx context.Context, id, deviceID string, input domain.ScheduleInput) (domain.Schedule, error)`
  - `UpdateSchedule(ctx context.Context, deviceID, scheduleID string, input domain.ScheduleInput) (domain.Schedule, error)`
  - `DeleteSchedule(ctx context.Context, deviceID, scheduleID string) error`
- Produces routes:
  - `GET/POST /api/admin/devices/{id}/schedules`
  - `PUT/DELETE /api/admin/devices/{id}/schedules/{scheduleID}`

- [ ] **Step 1: Write the failing store test**

Add `TestPostgresScheduleRoundTrip` (skip without `DATABASE_URL`): create, list, update, delete; assert `config_version` increments on each mutation.

- [ ] **Step 2: Write the failing API tests**

Add `TestAdminCanCRUDSchedules`: create a weekday 14:45–15:30 schedule at 10/30 priority 10; list; update to 15/45; delete. Assert validation rejects empty days, `start == end`, intervals outside 1..86400, and priority outside 0..1000.

- [ ] **Step 3: Run tests to verify they fail**

Run: `go test ./internal/store ./internal/api -run 'TestPostgresScheduleRoundTrip|TestAdminCanCRUDSchedules' -v`  
Expected: FAIL.

- [ ] **Step 4: Implement store methods**

Use `device_schedules`. In each mutation transaction, update `devices.config_version = config_version + 1`, `updated_at = now()`. Parse `start`/`end` into minutes for storage or store strings; the API contract uses `HH:MM`. Return `ErrNotFound` for wrong device/schedule ID.

- [ ] **Step 5: Implement API routes and validation**

Add routes. Decode with `DisallowUnknownFields`. Validate:
- name 1..80 characters,
- days non-empty, unique, 1..7,
- `HH:MM` format and `start != end`,
- intervals 1..86400,
- priority 0..1000.

Use `principalFromContext` only if the schedule stores a creator; not required.

- [ ] **Step 6: Run tests to verify they pass**

Run: `go test ./internal/store ./internal/api -run 'TestPostgresScheduleRoundTrip|TestAdminCanCRUDSchedules' -v`  
Expected: PASS / SKIP without DB.

- [ ] **Step 7: Commit**

```bash
git add internal/store/store.go internal/store/postgres.go internal/store/postgres_integration_test.go internal/api/api.go internal/api/api_test.go
git commit -m "feat: add schedule storage and endpoints"
```

---

### Task 5: Safety cap and manual override store + API

**Files:**
- Modify: `internal/store/store.go`
- Modify: `internal/store/postgres.go`
- Modify: `internal/api/api.go`
- Test: `internal/store/postgres_integration_test.go`
- Test: `internal/api/api_test.go`

**Interfaces:**
- Produces repository methods:
  - `GetDevicePolicy(ctx context.Context, deviceID string) (domain.DevicePolicy, error)`
  - `ListDeviceZoneStates(ctx context.Context, deviceID string) ([]domain.ZonePresence, error)`
  - `UpdateSafetyCap(ctx context.Context, deviceID string, cap domain.SafetyCap) (domain.Device, error)`
  - `SetOverride(ctx context.Context, deviceID string, override domain.ManualOverride) (domain.Device, error)`
  - `ClearOverride(ctx context.Context, deviceID string) (domain.Device, error)`
- Produces routes:
  - `GET /api/admin/devices/{id}/policy` returning `schedules`, `safety_cap`, `manual_override`, and `zone_states`
  - `PUT /api/admin/devices/{id}/policy/safety-cap`
  - `POST /api/admin/devices/{id}/override`
  - `DELETE /api/admin/devices/{id}/override`

- [ ] **Step 1: Write the failing store test**

Add `TestPostgresPolicySettingsRoundTrip`: update cap, set override, read active override, clear it, assert `config_version` increments and expired overrides are not returned as active. Also seed a `device_zone_state` row and assert `ListDeviceZoneStates` returns its state/since.

- [ ] **Step 2: Write the failing API tests**

Add `TestAdminCanSetSafetyCapAndOverride`:
- cap 45/90 returns 200 and increments version,
- override `ttl_seconds: 1800` sets `override_until` about 30 min ahead,
- `ttl_seconds: 20000` is rejected,
- `override_until` in the past is rejected,
- `DELETE` clears it.

Add `TestAdminCanReadDevicePolicy`: seed one schedule, a cap, an active override, and a zone presence; `GET /policy` returns all four sections.

- [ ] **Step 3: Run tests to verify they fail**

Run: `go test ./internal/store ./internal/api -run 'TestPostgresPolicySettingsRoundTrip|TestAdminCanSetSafetyCapAndOverride' -v`  
Expected: FAIL.

- [ ] **Step 4: Implement store methods**

- Cap columns on `devices`; update and bump `config_version`.
- `device_overrides` upsert; `created_by = principalFromContext(r).Username`, `source` from request or `"web"`.
- `ClearOverride` deletes the row and bumps version.
- A read of an override with `override_until <= now()` returns `nil` (inactive) but does not require a background job.
- `GetDevicePolicy` reads schedules, cap, and the active override; `DeviceByToken`/`ListDevices` use it.
- `ListDeviceZoneStates` reads `device_zone_state` for the device.
- Hydrate the returned `domain.Device` with schedules, cap, and active override.

- [ ] **Step 5: Implement API routes and validation**

`GET /policy` uses `userAuth` (read-only users can view) and returns `{"schedules": [...], "safety_cap": {...}, "manual_override": ..., "zone_states": [...]}`.
Cap: `enabled` bool, intervals 1..86400 when enabled.
Override: either `ttl_seconds` (60..14400) or `override_until` (future, at most 4 h ahead), intervals 1..86400; reject both supplied with conflicting values. Publish config to MQTT after mutation.

- [ ] **Step 6: Run tests to verify they pass**

Run: `go test ./internal/store ./internal/api -run 'TestPostgresPolicySettingsRoundTrip|TestAdminCanSetSafetyCapAndOverride' -v`  
Expected: PASS / SKIP without DB.

- [ ] **Step 7: Commit**

```bash
git add internal/store/store.go internal/store/postgres.go internal/store/postgres_integration_test.go internal/api/api.go internal/api/api_test.go
git commit -m "feat: add safety cap and manual override API"
```

---

### Task 6: Device config payload, ETag, and hydration

**Files:**
- Modify: `internal/domain/types.go`
- Modify: `internal/store/postgres.go`
- Modify: `internal/api/api.go`
- Test: `internal/api/api_test.go`

**Interfaces:**
- Produces `GET /v1/config` returning base fields plus `schedules`, `safety_cap`, `manual_override`, and `policy_capabilities`.
- Produces `configETag(domain.DeviceConfig)` hashing the full payload.
- Produces `GET /api/admin/devices` entries including `schedules`, `safety_cap`, and `manual_override`.

- [ ] **Step 1: Write the failing API test**

Add `TestConfigEndpointIncludesPolicyAndHashedETag`:
- Fake device with one schedule, cap 30/60, and active override.
- `GET /v1/config` includes all fields.
- ETag changes when the schedule or override changes.
- An expired override is omitted.
- A second request with `If-None-Match` returns 304.
- Unmarshalling the response into `domain.Config` still yields the base fields, proving old clients are unaffected by the additive fields.

- [ ] **Step 2: Run the test to verify it fails**

Run: `go test ./internal/api -run TestConfigEndpointIncludesPolicyAndHashedETag -v`  
Expected: FAIL.

- [ ] **Step 3: Implement hydration**

- Add `Schedules`, `SafetyCap`, `ManualOverride` to `domain.Device`.
- Add `devicePolicy(ctx, deviceID)` helper in Postgres; call it from `DeviceByToken`, `ListDevices`, `CreateDevice`, `Enroll`, `UpdateConfig`, and the policy mutation methods.
- `getConfig` builds `domain.DeviceConfig` from the authenticated device.
- `configETag` marshals the full `DeviceConfig` and hashes it with CRC32; keep the `W/"cfg-<version>-<hash>"` shape.
- `getConfig` continues to set `X-Zones-ETag` separately.

- [ ] **Step 4: Update the fake repository and tests**

`fakeRepository` must implement the new methods and return policy fields. Existing config tests should continue to pass.

- [ ] **Step 5: Run the tests to verify they pass**

Run: `go test ./internal/api -run 'TestConfigEndpoint|TestAdminCanUpdateValidConfiguration' -v`  
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/domain/types.go internal/store/postgres.go internal/api/api.go internal/api/api_test.go
git commit -m "feat: expose policy in device config"
```

---

### Task 7: MQTT override commands

**Files:**
- Modify: `internal/mqtt/manager.go`
- Modify: `internal/mqtt/discovery.go`
- Modify: `internal/api/api.go` (exported `SetOverride`/`ClearOverride` controller methods used by both HTTP and MQTT)
- Test: `internal/mqtt/manager_test.go`
- Test: `internal/mqtt/discovery_test.go`
- Test: `internal/api/api_test.go` (if the refactor changes handler behavior)

**Interfaces:**
- Produces topics `OverrideSet` and `OverrideClear` from `TopicsFor`.
- Extends the controller interface with:
  - `SetOverride(ctx context.Context, deviceID string, override domain.ManualOverride) (domain.Device, error)`
  - `ClearOverride(ctx context.Context, deviceID string) (domain.Device, error)`
- Queues override commands separately from `config/set`.

- [ ] **Step 1: Write the failing tests**

Add `TestManagerHandlesOverrideCommands`:
- `override/set` payload `{"location_interval_seconds":15,"sync_interval_seconds":30,"ttl_seconds":1800}` queues the right device and values.
- `override/clear` payload `{"mode":"auto"}` queues a clear.
- Retained messages are ignored.
- `config/set` with `{"manual_override":{}}` is rejected by `DisallowUnknownFields`.

Add discovery topic assertions.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/mqtt -run 'TestManagerHandlesOverrideCommands|TestDiscovery.*Override' -v`  
Expected: FAIL.

- [ ] **Step 3: Implement topics and command routing**

- Add `OverrideSet`/`OverrideClear` to `Topics`.
- Replace `commandTopics map[string]string` with a map of topic → `{deviceID, kind}` or add a second map.
- Subscribe in `subscribeCommands`.
- Decode override payloads with `DisallowUnknownFields`.
- Add exported `func (s *Server) SetOverride(ctx, deviceID string, override domain.ManualOverride) (domain.Device, error)` and `ClearOverride(...)` to `api.Server`; validate `override_until` is in the future and at most 4 h ahead, then call the repository. Make the HTTP override handlers use these methods so MQTT and HTTP share the validation.
- For `override/set`, compute `override_until` from `ttl_seconds` or parse the supplied timestamp; cap at 4 h.
- For `override/clear`, call `ClearOverride`.
- Publish config after each successful command.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/mqtt -run 'TestManagerHandlesOverrideCommands|TestDiscovery.*Override' -v`  
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/mqtt/manager.go internal/mqtt/discovery.go internal/mqtt/manager_test.go internal/mqtt/discovery_test.go
git commit -m "feat: add MQTT override commands"
```

---

### Task 8: Telemetry policy fields

**Files:**
- Modify: `internal/domain/types.go`
- Modify: `internal/api/api.go`
- Test: `internal/domain/types_test.go`
- Test: `internal/api/api_test.go`

**Interfaces:**
- Extends `domain.Telemetry` with:
  - `EffectivePolicySource *string`
  - `EffectiveLocationIntervalSeconds *int`
  - `EffectiveSyncIntervalSeconds *int`
  - `ActiveScheduleID *string`
  - `ActiveZoneID *string`
  - `InsideAllowedArea *bool`
  - `SafetyCapApplied *bool`
  - `ManualOverrideUntil *time.Time`
  - `NextPolicyChangeAt *time.Time`
  - `NextPolicyChangeReason *string`
  - `PolicyCapabilities []string`

- [ ] **Step 1: Write the failing tests**

Add `TestTelemetryAcceptsPolicyFields` to `api_test.go`: post a config ack with the policy fields and assert they are stored. Add `TestTelemetryRejectsInvalidPolicySource`: source outside `manual|zone_boost|schedule|zone_steady|base` returns 400.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/api -run 'TestTelemetryAcceptsPolicyFields|TestTelemetryRejectsInvalidPolicySource' -v`  
Expected: FAIL.

- [ ] **Step 3: Implement fields and validation**

Add JSON tags matching the spec. In `validateTelemetry`, validate:
- source enum,
- intervals 1..86400 when present,
- `next_policy_change_at` within a reasonable window (or any valid RFC3339),
- reason length ≤ 64.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/api -run 'TestTelemetryAcceptsPolicyFields|TestTelemetryRejectsInvalidPolicySource' -v`  
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/domain/types.go internal/api/api.go internal/api/api_test.go internal/domain/types_test.go
git commit -m "feat: accept policy telemetry"
```

---

## Final Verification

- [ ] `go test -race -cover ./...`
- [ ] `go vet ./...`
- [ ] With a Postgres/PostGIS `DATABASE_URL`, run `go test -race ./internal/store -run 'TestPostgres.*Policy|TestPostgresScheduleRoundTrip|TestPostgresZonePolicyRoundTrip' -v`
- [ ] Build the server: `go build ./cmd/server`
- [ ] Smoke-test the admin API with a fake device: create a schedule, set an override, fetch `/v1/config`, confirm the policy fields and ETag, then cancel the override.
- [ ] Confirm `config/set` still rejects policy fields and retained commands are ignored.
