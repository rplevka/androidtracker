# Schedules, geofence policies, and manual override

Status: **Implemented — awaiting rollout verification**  
Date: 2026-11-26  
Repository: `https://github.com/rplevka/androidtracker`  
Baseline: `cdcd73d`  
Branch: `feat/policies`

## 1. Goals

- Let a device follow different location/upload cadences by time of day and weekday.
- Support multiple distinct geofence zones with configurable enter/exit behavior.
- Treat zones marked as **allowed areas** as a safety boundary: outside all of them, tracking may not become less frequent than a configured cap.
- Make manual override a deliberate, time-limited, highest-priority mode with an obvious cancellation path.
- Keep the phone authoritative and work offline, including across app restarts.
- Make the current policy and its reason visible in the web UI.

## 2. Non-goals

- Route history, notifications, or alerts beyond existing behavior.
- Per-zone schedules or schedule conditions such as “only inside School”.
- Automatic learning of schedules or zones.
- Replacing the existing polygon editor or telemetry transport.
- Multiple caregivers/roles beyond the existing admin model.

## 3. Terminology

| Term | Meaning |
|---|---|
| **Base config** | The device’s normal intervals. `config/set` updates only this layer. |
| **Schedule** | A weekday + local time window with a location/upload interval profile. |
| **Zone** | A geofence with geometry, priority, hysteresis/dwell, and optional allowed-area flag. |
| **Allowed area** | A zone marked as trusted/allowed. Safe means inside **any** allowed area. |
| **Boost** | A short-lived interval profile started by a zone enter or exit event. |
| **Steady state** | The interval policy used while inside a zone when no schedule applies. |
| **Safety cap** | A maximum interval applied when outside all allowed areas. It can only shorten intervals, never lengthen them. |
| **Manual override** | Explicit, time-limited mode that wins over all automatic layers. |

## 4. Decisions and proposed defaults

The semantics below are agreed. Numeric defaults are proposals to confirm at approval.

| Decision | Choice |
|---|---|
| MQTT `config/set` | Updates base config only; never an override. |
| Manual override | Highest priority, TTL-based, explicit `mode=auto` cancel. |
| Default override TTL | 30 minutes. |
| Maximum override TTL | 4 hours. |
| Override vs safety cap | Override is absolute and bypasses the cap. |
| Override vs battery multipliers | Override intervals are applied exactly; app-level battery multipliers are bypassed. |
| Override vs `enabled=false` | Does not enable a disabled device. |
| Schedule overlap | Higher priority wins; equal priority → shorter location interval; then shorter upload interval; then ID. |
| Schedule priority UI | Under **Advanced**. Default behavior is “shorter interval wins”. |
| Zone steady state | Only when no schedule is active. Schedules always win. |
| Zone overlap | Highest priority custom steady policy; equal priority → shorter interval. |
| Zone priority | Zone-wide for now; stored on the zone and used for all assignments. |
| Allowed area | Union of assigned zones with `allowed_area=true`. |
| Safety cap scope | Applies to base, schedules, zone steady state, and boosts. Not to manual override. |
| Safety cap defaults | Enabled with 30 s location / 60 s upload; inactive if no allowed areas exist. |
| Zone boost cooldown | Default 5 minutes; suppresses only boost re-triggering, not immediate uploads. |
| Existing zone hysteresis/dwell | Reused; no second flapping mechanism. |
| Schedules location | Per device. |
| Time zone | Device’s local time zone. |
| Cross-midnight | `end < start` means the window ends on the following day; selected days refer to the start day. |
| UI navigation | One policy page per device, with side drawers. |

## 5. Alignment with the current code

These existing details shape the implementation:

- `GET /v1/config` returns only base config. Zones are fetched separately from `GET /v1/zones` with a separate `X-Zones-ETag`.
- Zones already have `hysteresis_m`, `dwell_seconds`, `priority`, `version`, `kind`, `color`, and device assignments.
- The backend confirms zone transitions with `buffer = max(hysteresis_m, min(accuracy_m, 500))` and `dwell_seconds`. The Android `ZoneStore` currently uses raw point-in-polygon transitions. This gap must be closed for boosts.
- `config/set` is the only MQTT command topic and decodes `domain.ConfigPatch` with `DisallowUnknownFields`.
- Android `CyclePolicy` applies battery multipliers after the configured interval; manual override must skip them.
- The web UI is a single-page app with Dashboard, Zones, Administrate, and Profile sections. The policy page is a new per-device page reached from the dashboard, not a replacement for the sidebar.

## 6. Policy model

### 6.1 Layers

From highest to lowest:

1. Manual override
2. Zone enter/exit boost
3. Active schedule
4. Zone steady-state policy
5. Base config

The safety cap is **not a layer**. It is a final constraint applied after the selected automatic policy:

```text
selected = highest-priority active layer
if selected is not manual override and outside all allowed areas:
    effective.location = min(selected.location, cap.location)
    effective.upload   = min(selected.upload, cap.upload)
else:
    effective = selected
```

Manual override is deliberately exempt. It is an explicit, time-limited adult action. The UI must warn that it bypasses automatic safety rules.

### 6.2 Resolution algorithm

```text
resolve(now, device, location, persistedState):
  1. if override active (now < override.until):
       return override intervals, source=manual, cap_applied=false

  2. boosts = active, unexpired boosts for this device
     if boosts not empty:
       chooseBoost(boosts)            # priority, then shorter location, then upload, then id
       apply safety cap
       return source=zone_boost

  3. schedules = enabled schedules matching local day/time
     if schedules not empty:
       chooseSchedule(schedules)
       apply safety cap
       return source=schedule

  4. zones = containing zones with custom steady-state policy
     if zones not empty:
       chooseSteadyZone(zones)
       apply safety cap
       return source=zone_steady

  5. apply safety cap to base config
     return source=base
```

Tie-breaking is deterministic and never merges two interval profiles.

### 6.3 Safety cap

- Device-level setting: `enabled`, `location_interval_seconds`, `sync_interval_seconds`.
- Applies only when the device is outside **all** allowed areas.
- If no zones are marked allowed, the cap is inactive.
- If location is unknown, treat as outside all allowed areas (conservative).
- The cap may shorten a zone boost if the boost is less frequent than the cap.
- Telemetry reports `safety_cap_applied` and both configured and effective intervals.
- Immediate upload still happens on zone transitions; the cap only changes cadence.

### 6.4 Immediate uploads and policy transitions

- Zone enter/exit: immediate fix + upload after the confirmed transition.
- Manual override start: immediate fix + upload.
- Manual override cancel: re-evaluate; upload immediately if the new policy is faster.
- Schedule/boost boundary: re-evaluate; if the new location interval is shorter than before, trigger an immediate fix + upload. Otherwise wait for the normal cadence.
- Safety cap activation normally coincides with leaving an allowed zone, which already triggers an immediate upload.

## 7. Schedules

### 7.1 Data model

```json
{
  "id": "uuid",
  "name": "School pickup",
  "enabled": true,
  "days": [1, 2, 3, 4, 5],
  "start": "14:45",
  "end": "15:30",
  "priority": 10,
  "location_interval_seconds": 10,
  "sync_interval_seconds": 30,
  "version": 1,
  "created_at": "2026-11-26T12:00:00Z",
  "updated_at": "2026-11-26T12:00:00Z"
}
```

- `days` uses ISO weekday numbers: 1 = Monday … 7 = Sunday.
- `start`/`end` are local wall-clock times (`HH:MM`).
- `start == end` is invalid.
- Only location and upload intervals are set. Other base fields remain unchanged.
- Disabled schedules are ignored.
- Schedules are stored per device.

### 7.2 Active window

A schedule is active when local time is in `[start, end)` on a selected start day, or in the after-midnight portion of a cross-midnight window started on a selected day.

Examples:

- `Mon 14:45–15:30` → active Monday 14:45–15:30.
- `Fri 22:00–02:00` → active Friday 22:00–Saturday 02:00, even if Saturday is not selected.
- `Fri 22:00–02:00` does **not** start again on Saturday at 22:00 unless Saturday is selected.

At exactly `end`, the window is over. At exactly `start`, it is active.

### 7.3 Overlap

- Layer 3 is evaluated before zone steady state.
- Within schedules: highest `priority` wins.
- Equal priority: smallest `location_interval_seconds`; then smallest `sync_interval_seconds`; then lexicographic `id`.
- The UI defaults to this behavior. Priority is available under **Advanced**.
- The editor warns when the schedule overlaps another one and explains which one wins.
- The selected profile is applied as a whole; location and upload intervals are not mixed across schedules.

### 7.4 Time zone and DST

- Evaluate in the device’s current local time zone.
- On time-zone or clock change, re-evaluate immediately and reschedule the next boundary.
- DST gap: use the first valid local instant after the gap.
- DST overlap: use the earlier occurrence.
- Store boundaries as instants for wake scheduling; use local date/time for matching.

## 8. Zones

### 8.1 Existing fields to keep

- `id`, `name`, `kind`, `color`
- `hysteresis_m` (default 25)
- `dwell_seconds` (default 0)
- `priority` (newly exposed, zone-wide)
- `version`, timestamps
- GeoJSON geometry and device assignments

### 8.2 New fields

```json
{
  "priority": 20,
  "allowed_area": true,
  "steady_state": {
    "mode": "inherit",
    "location_interval_seconds": null,
    "sync_interval_seconds": null
  },
  "on_enter": {
    "boost_enabled": true,
    "boost_seconds": 600,
    "location_interval_seconds": 10,
    "sync_interval_seconds": 30
  },
  "on_exit": {
    "boost_enabled": true,
    "boost_seconds": 600,
    "location_interval_seconds": 10,
    "sync_interval_seconds": 30
  },
  "cooldown_seconds": 300
}
```

- `steady_state.mode` is `inherit` or `custom`.
- Immediate upload on enter/exit is always on and cannot be disabled.
- Boosts are optional per direction.
- `cooldown_seconds` suppresses only repeated boost starts for the same zone and direction.
- `hysteresis_m` and `dwell_seconds` remain the boundary-flapping controls. Do not add a second hysteresis mechanism.

### 8.3 Allowed areas

- A zone is an allowed area when `allowed_area=true`.
- Device is inside an allowed area if inside **any** enabled, assigned allowed zone.
- Allowed areas do not need to be disjoint. Overlap is fine.
- Removing the last allowed area makes the cap inactive.
- The zone editor shows a switch and explains that the safety cap is off while inside any allowed area.

### 8.4 Steady state

- Used only when no schedule is active and no boost is active.
- `inherit` means “do not contribute a custom policy”; base config applies if no other custom zone applies.
- If multiple containing zones have custom policies, highest priority wins; equal priority → shorter location interval, then shorter upload, then ID.
- A zone with `inherit` does not suppress a lower-priority custom zone.
- Schedules always beat zone steady state, even if the zone has higher priority.

### 8.5 Enter/exit boosts

- On a confirmed transition, always perform an immediate fix + upload.
- If the direction’s boost is enabled, start a boost with its duration and intervals.
- Boost expires at its deadline or when replaced by a higher-priority boost.
- Manual override beats boosts.
- Safety cap can shorten a boost.
- On app restart, restore unexpired boost deadlines from persisted state.
- On config change, drop boosts whose zone/direction no longer exists or is disabled.

### 8.6 Transition confirmation

The backend already uses:

```text
buffer = max(hysteresis_m, min(accuracy_m, 500))
inside candidate  if inside  and boundary_distance >= buffer
outside candidate if outside and outside_distance >= buffer
otherwise uncertain (keep state and pending candidate)
confirmed after dwell_seconds at the same candidate
```

The Android app must implement the same rule locally so boosts and immediate uploads match the backend’s zone events. The local implementation may use a small-area projection for point-to-segment distance; test it against backend fixtures for representative polygons.

### 8.7 Priority and overlap

- Zone priority is zone-wide for now and stored on `zones.priority`.
- The existing `device_zones.priority` column becomes legacy; migration copies its maximum value into `zones.priority`.
- Changing zone priority increments `zones.version` so the zones ETag changes.
- Every zone keeps its existing device assignment.
- Allowed-area union is independent of priority.
- If two zones transition at the same time, both boosts may start; the resolver picks the highest priority, then shorter interval.

## 9. Manual override

### 9.1 State

```json
{
  "active": true,
  "location_interval_seconds": 15,
  "sync_interval_seconds": 30,
  "override_until": "2026-11-26T14:15:00Z",
  "created_at": "2026-11-26T13:45:00Z",
  "created_by": "admin",
  "source": "web"
}
```

- Only location and upload intervals are overridden.
- `override_until` is an absolute UTC instant.
- `active` is true only while `now < override_until`; the backend and app both treat expired overrides as inactive.
- The phone persists the deadline and intervals in preferences.
- On restart, an unexpired override is restored; an expired one is discarded.
- `enabled=false` still disables tracking.

### 9.2 Lifecycle

- Default TTL: 30 minutes.
- Presets: 15 min, 30 min, 1 h, custom.
- Maximum: 4 hours.
- Extend: +15 min, +30 min, or set a new end time.
- Cancel: web/admin “Return to automatic”, API cancel, or MQTT `mode=auto`.
- The deadline survives the phone being offline.
- If the phone is offline past the deadline, it reverts locally on the next wake without needing the backend.
- If the backend still has an expired override in config, the app ignores it and reports inactive.

### 9.3 Safety semantics

- Manual override is absolute: it bypasses schedules, boosts, zone steady state, and the safety cap.
- The UI must show an explicit warning.
- Maximum duration limits accidental long-term use.
- It does not override `enabled=false`, GPS permission loss, or OS restrictions.

## 10. Backend API and MQTT

### 10.1 Config payload

Keep base config and zones separate. `GET /v1/config` returns the base config plus the device policy:

```json
{
  "enabled": true,
  "location_interval_seconds": 900,
  "sync_interval_seconds": 900,
  "sleep_duration_seconds": 3600,
  "gps_timeout_seconds": 60,
  "min_distance_meters": 0,
  "version": 46,
  "schedules": [],
  "safety_cap": {
    "enabled": true,
    "location_interval_seconds": 30,
    "sync_interval_seconds": 60
  },
  "manual_override": null,
  "policy_capabilities": ["schedules", "zones_v2", "manual_override", "allowed_area_state"]
}
```

- The `Config` struct remains the base config.
- Add a `DeviceConfig` response type that embeds `Config` and adds `schedules`, `safety_cap`, `manual_override`, and `policy_capabilities`.
- Zones remain at `GET /v1/zones` and keep their own ETag.
- `configETag` hashes the full `DeviceConfig` JSON, not only base fields.
- Any schedule, safety-cap, or override change increments `config_version`.

### 10.2 Endpoints

Follow existing admin auth and response conventions.

- `GET /api/admin/devices/{id}/schedules`
- `POST /api/admin/devices/{id}/schedules`
- `PUT /api/admin/devices/{id}/schedules/{scheduleID}`
- `DELETE /api/admin/devices/{id}/schedules/{scheduleID}`
- `GET /api/admin/devices/{id}/policy` — schedules, safety cap, override, and current zone state for the policy page.
- `PUT /api/admin/devices/{id}/policy/safety-cap`
- `POST /api/admin/devices/{id}/override`
- `DELETE /api/admin/devices/{id}/override`
- Existing `PATCH /api/admin/devices/{id}/config` remains base-only.
- Existing zone CRUD is extended with the new zone policy fields and priority.

Override request:

```json
{
  "location_interval_seconds": 15,
  "sync_interval_seconds": 30,
  "ttl_seconds": 1800
}
```

Alternatively `override_until` may be supplied. Reject values in the past and TTLs over 4 hours.

### 10.3 MQTT

- `config/set` continues to patch base config only.
- Add topics following the existing naming:
  - `<base>/<device>/override/set` with intervals and `ttl_seconds` or `override_until`.
  - `<base>/<device>/override/clear` with an empty payload or `{"mode":"auto"}`.
- Retained commands remain ignored, including retained override commands.
- Any override change increments the config version.
- Base config changes while an override is active are stored but have no effect until the override ends.
- Optionally expose override state through existing Home Assistant discovery. Not required for the first iteration.
- `config/set` must keep `DisallowUnknownFields`; override fields are not added to `ConfigPatch`.

### 10.4 Validation

- Days: non-empty subset of 1–7.
- Time: `HH:MM`, and `start != end`.
- Intervals: 1–86400 seconds.
- Priority: 0–1000.
- Name: 1–80 characters.
- Boost seconds: 1–86400 when enabled.
- Cooldown: 0–86400.
- Cap: 1–86400 when enabled.
- Override TTL: 60–14400 seconds.
- Override intervals: 1–86400 seconds.
- Zone assignment and geometry validation stay as today.
- Zone priority: 0–1000.
- Reject unknown IDs and invalid device/zone/schedule combinations.

### 10.5 Telemetry additions

Add to each telemetry record:

```json
{
  "effective_policy_source": "schedule",
  "effective_location_interval_seconds": 10,
  "effective_sync_interval_seconds": 30,
  "active_schedule_id": "uuid",
  "active_zone_id": null,
  "inside_allowed_area": true,
  "allowed_area_state": "inside",
  "safety_cap_applied": false,
  "manual_override_until": null,
  "next_policy_change_at": "2026-11-26T14:30:00Z",
  "next_policy_change_reason": "schedule_end",
  "policy_capabilities": ["schedules", "zones_v2", "manual_override", "allowed_area_state"]
}
```

- `allowed_area_state` is one of `inside`, `outside`, `unknown`, or `inactive`. It distinguishes a confirmed outside state from an unconfirmed geofence state; the safety cap still treats `unknown` as outside. The phone sends it only when `allowed_area_state` is advertised in `policy_capabilities`.
- The phone is the source of truth. The web UI displays these values rather than re-resolving policy server-side.
- If an older app does not report them, the UI falls back to base config and shows “policy details unavailable — update the app”.
- No additional location data is collected.

### 10.6 Storage and migration

New migration `009_policies.sql`:

- `zones`:
  - `priority INTEGER NOT NULL DEFAULT 0 CHECK (priority BETWEEN 0 AND 1000)`
  - `allowed_area BOOLEAN NOT NULL DEFAULT FALSE`
  - `steady_state_mode TEXT NOT NULL DEFAULT 'inherit' CHECK (steady_state_mode IN ('inherit','custom'))`
  - `steady_location_interval_seconds INTEGER`
  - `steady_sync_interval_seconds INTEGER`
  - `enter_boost_enabled BOOLEAN NOT NULL DEFAULT FALSE`
  - `enter_boost_seconds INTEGER NOT NULL DEFAULT 600`
  - `enter_location_interval_seconds INTEGER NOT NULL DEFAULT 10`
  - `enter_sync_interval_seconds INTEGER NOT NULL DEFAULT 30`
  - `exit_boost_enabled BOOLEAN NOT NULL DEFAULT FALSE`
  - `exit_boost_seconds INTEGER NOT NULL DEFAULT 600`
  - `exit_location_interval_seconds INTEGER NOT NULL DEFAULT 10`
  - `exit_sync_interval_seconds INTEGER NOT NULL DEFAULT 30`
  - `cooldown_seconds INTEGER NOT NULL DEFAULT 300`
- `device_schedules` table:
  - `id`, `device_id`, `name`, `enabled`, `days SMALLINT[]`, `start_minute`, `end_minute`, `priority`, `location_interval_seconds`, `sync_interval_seconds`, `version`, timestamps.
- `devices`:
  - `safety_cap_enabled BOOLEAN NOT NULL DEFAULT TRUE`
  - `safety_cap_location_interval_seconds INTEGER NOT NULL DEFAULT 30`
  - `safety_cap_sync_interval_seconds INTEGER NOT NULL DEFAULT 60`
- `device_overrides` table:
  - `device_id` primary key, intervals, `override_until`, `created_at`, `created_by`, `source`.
- Migration copies `MAX(device_zones.priority)` into `zones.priority` if any legacy values exist.
- Existing zones default to not allowed, inherit steady state, boosts disabled, cooldown 300.
- Config version increments for existing devices so clients refetch.

## 11. Android implementation

### 11.1 Config model

Extend `TrackerConfig` with:

- `schedules: List<Schedule>`
- `safetyCap: SafetyCap?`
- `manualOverride: ManualOverride?`
- `policyCapabilities: List<String>`

Extend `TrackerZone` with:

- `hysteresisM`, `dwellSeconds`, `allowedArea`
- `steadyStateMode`, steady intervals
- enter/exit boost fields
- `cooldownSeconds`

Parsing must be tolerant of missing fields so an old backend still works.

### 11.2 Resolver

Create a pure `PolicyResolver` (inputs: now, zone, config, confirmed zone states, persisted boosts) that returns:

- effective location/upload intervals
- source
- active schedule/zone IDs
- cap applied
- next policy boundary and reason

Use JSON test vectors in the Kotlin unit tests. The backend stores policy and displays phone-reported telemetry; it does not resolve policy for live display.

### 11.3 Zone evaluation

- Extend `ZoneStore.evaluate` to return confirmed transitions with zone ID and enter/exit direction.
- Persist `state`, `candidate_state`, `candidate_since`, `last_accuracy_m`, and `last_point`.
- Implement the backend’s buffer/dwell rule locally.
- Compute point-to-polygon boundary distance on a local tangent plane; this is accurate enough for small zones and avoids a heavy geometry dependency.
- Seed the first state from the previous point (as the backend does) so a fresh cache does not create a false transition.
- On a confirmed transition: update state, set `zoneTransitionDetected`, start/suppress a boost, and reschedule.
- If the app cannot compute a reliable boundary distance, keep the previous state and do not start a boost (conservative).

### 11.4 Scheduling and wakes

- Compute the next policy boundary from schedule starts/ends, boost expiry, override expiry, midnight, and time-zone changes.
- Set the next wake to the earlier of the normal wake and the policy boundary.
- On wake: re-evaluate, apply, persist, schedule the next wake.
- On config version change: re-evaluate and reschedule.
- On zones ETag change: re-evaluate and reschedule.
- On zone transition: update state, immediate upload, start/suppress boost, reschedule.
- On app start/boot: restore persisted override and boost deadlines, re-evaluate.
- Accept small OS delays; the existing foreground service and 60 s sync cadence bound the error.

Add a manifest receiver for `ACTION_TIME_CHANGED` and `ACTION_TIMEZONE_CHANGED` that starts the service, or register the receiver while the service runs and also check on each wake.

### 11.5 Override and boost persistence

- Store override deadline/intervals and boost deadlines in `SharedPreferences`.
- Clear expired records on read and on app start.
- Do not rely on an in-memory timer alone.
- On config removal of an override, clear it locally.

### 11.6 Battery multipliers

Refactor the service so the order is:

1. resolve policy
2. if manual override: use exact intervals, skip multipliers
3. else apply existing `CyclePolicy` battery/charging multipliers
4. apply safety cap if outside all allowed areas

This keeps the cap a true maximum and makes the override predictable.

### 11.7 Compatibility

- New app + old backend: no schedules/override/cap; behaves like today.
- Old app + new backend: ignores new fields; schedules and override have no effect.
- Report `policy_capabilities` in telemetry so the UI can warn when an app update is required.
- The app must include policy telemetry fields only when `/v1/config` advertises `policy_capabilities`. The old backend decodes `/v1/config/ack` with `DisallowUnknownFields`, so sending the new fields unconditionally would make every ack fail with 400.

## 12. Web UI

Approved direction: one policy page per device with side drawers. The mockups show a simplified navigation frame; the real app keeps the existing sidebar and adds a per-device **Policies** page reached from the device row.

### 12.1 Policy page

- Effective policy card: source badge, intervals, end/next change.
- “Why this policy?” stack:
  1. manual override
  2. zone boost
  3. schedule
  4. zone steady state
  5. base
  6. safety cap row, marked as applied last
- Today timeline with schedule bands, current time, and zone markers when available.
- Up-next cards, including conditional events such as “if he leaves School”.
- Schedules and zones lists with active/paused/inside/outside badges.
- Active override banner with countdown and return-to-automatic action.
- Allowed-area badges on zones.
- Link back to the dashboard and to the existing Zones page.

### 12.2 Schedule drawer

- Name, days, time range, cross-midnight hint.
- Presets: battery saver, normal, frequent; custom fields.
- Priority under Advanced.
- Overlap check and explanation.
- Safety-cap reminder.
- Zoomed window preview with current-time marker.
- Delete, cancel, save.

### 12.3 Zone policy drawer

- Map preview and **Edit shape** (opens the existing Zones page with the zone selected).
- Allowed-area toggle with explanation.
- Steady-state policy: inherit or custom.
- On-enter and on-exit cards: immediate upload (locked), optional boost, duration, intervals.
- Priority and cooldown under Advanced.
- Show hysteresis and dwell read-only, with a link to the Zones page for editing.
- Delete, cancel, save.

### 12.4 Override drawer

- Countdown, end time, progress bar.
- Duration presets and extend actions.
- Interval fields.
- Explicit warning that automatic rules and the safety cap are bypassed.
- “Return to automatic” action.
- Source and config-apply metadata.

### 12.5 Existing Zones page

- Keep geometry drawing, name, kind, color, hysteresis, dwell, and assignments.
- Add priority and allowed-area controls, or link to the policy drawer for them.
- The policy drawer and the Zones form must not disagree; use one source of truth for each field.

### 12.6 Copy and terminology

- Use **allowed area**, not “safe area”.
- Use **manual override**, **schedule**, **zone**, **boost**, **safety cap**.
- Explain precedence in plain language, not only numbers.
- Avoid exposing raw priority unless Advanced is open.

### 12.7 Responsive and accessibility

- Drawers become full-screen sheets on narrow viewports.
- Maintain keyboard focus within the drawer, return focus on close.
- Do not rely on color alone for inside/outside/allowed/paused.
- Keep contrast in light and dark themes.

## 13. Edge cases

| Case | Behavior |
|---|---|
| Two schedules same priority | Shorter location interval; then upload; then ID. |
| Schedule and zone steady overlap | Schedule wins regardless of zone priority. |
| Inside two allowed zones | Safe; no cap. |
| Inside two custom steady zones | Higher zone priority; equal → shorter interval. |
| Outside all allowed areas, no fix yet | Treat as outside; cap applies. |
| Manual override expires offline | Revert locally at next wake; ignore expired backend state. |
| Manual override while device disabled | Device stays disabled. |
| Override set to past time | Rejected by API; ignored by app if received. |
| Config changes during boost | Keep valid boosts; drop disabled/removed zones. |
| Zone geometry/priority change | Zone version increments; app refetches zones and reevaluates. |
| Time-zone change | Re-evaluate immediately; reschedule boundaries. |
| DST gap | First valid instant after gap. |
| DST overlap | Earlier occurrence. |
| Cross-midnight schedule | Days refer to start day; after-midnight portion is included. |
| Zone flapping | Hysteresis/dwell suppress transitions; cooldown suppresses repeated boosts. |
| Old app receives new config | Ignores unknown fields; continues base behavior. |
| Web UI opens with offline device | Show last-reported policy with its timestamp, not “current”. |

## 14. Testing

### Backend

- Validation for schedules, zones, cap, override.
- Config version increments and payload/ETag merging.
- Override expiry semantics on read.
- MQTT `config/set` base-only and override commands.
- Migration defaults and legacy priority copy.
- Telemetry ingest of new policy fields.
- Zone version/ETag changes when policy or priority changes.

### Resolver test vectors

- Base only.
- One schedule active.
- Two schedules overlapping, different priorities.
- Two schedules overlapping, equal priority.
- Cross-midnight schedule.
- Zone boost active.
- Zone steady state with schedule inactive/active.
- Inside one allowed area; inside two; outside all.
- Cap shorter/longer than selected policy.
- Manual override active/expired.
- No location fix.
- Time-zone change and DST cases.

Run these vectors in Kotlin. The backend tests cover storage, validation, and payload/ETag behavior only.

### Android

- Unit tests for schedule matching, cross-midnight, DST, tie-breaks.
- Hysteresis/dwell transition tests against backend fixtures.
- Boost start/expiry/cooldown.
- Override persistence across restart.
- Wake scheduling at policy boundaries.
- Battery multiplier + cap ordering.
- Manual override bypassing multipliers and cap.
- Time/time-zone change receiver.

### Manual end-to-end

1. Base 60/60.
2. Add a 14:45–15:30 schedule at 10/30; verify switch at 14:45 and immediate sync.
3. Mark School as allowed; inside → schedule; exit → immediate upload, boost, then cap.
4. Set a 30 min override at 15/30; verify it wins; cancel; verify schedule resumes.
5. Repeat with the phone offline across the override deadline.
6. Verify web UI shows the same source and intervals as the phone.
7. Check battery impact over a full school day.

## 15. Rollout

1. Backend migration `009_policies.sql` + API/MQTT changes.
2. Web UI policy page and zone/schedule/override controls.
3. Android app changes.
4. Deploy backend image.
5. Install the updated APK on the child and admin devices.
6. Verify the capability warning disappears.
7. Run the end-to-end test.
8. Keep the old backend image available for rollback.

Backward compatibility is required in both directions. Schedules and overrides can be stored before the app is updated, but the UI must show that they are not active until the app supports them.

## 16. Risks

- **Battery drain** from frequent schedules or long boosts. Mitigate with presets, visible battery impact, and override max duration.
- **OS Doze delays** at boundaries. Accept small delays; the foreground service and 60 s cadence bound them.
- **Phone resolver coverage gaps.** Mitigate with the Kotlin vectors and the manual end-to-end test.
- **Zone transition drift** between PostGIS and the Android local geometry. Mitigate with fixtures and a conservative fallback.
- **Time-zone/DST bugs.** Test explicitly.
- **Manual override misuse.** Max 4 h, explicit warning, audit metadata, easy cancel.
- **Zone flapping.** Existing hysteresis/dwell + cooldown.
- **Old app ignores features.** Capability reporting and UI warning.

## 17. Open items for approval

- Default cap values **30 s / 60 s**.
- Default cooldown **5 min**.
- Override default **30 min**, max **4 h**.
- Manual override bypasses app-level battery multipliers.
- Schedules are per device, not global.
- Zone priority is zone-wide for now.
- The phone reports effective policy in telemetry; the backend does not recompute it for live display.

## 18. Sensitive data

- The design and mockups use fake zone names and coordinates.
- No tokens, keys, real addresses, or device identifiers belong in Git.
- The hosts module and router configuration remain operational notes, not repository content.
- `.superpowers/` is ignored in the workspace.
