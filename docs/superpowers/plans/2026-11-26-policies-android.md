# Android Policy Runtime Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make the tracker resolve schedules, zone boosts/steady state, the safety cap, and manual overrides locally, then schedule wakes and report the effective policy.

**Architecture:** Add pure config, resolver, and zone-state classes that are unit-testable, then wire them into `TrackerService`. The phone remains authoritative; the backend only stores policy and displays telemetry.

**Tech Stack:** Kotlin, Android SDK 35 / minSdk 26, JUnit 4, existing foreground service + AlarmManager.

**Spec:** `docs/design-schedules-zones-overrides.md`

## Global Constraints

- Manual override is absolute: no safety cap and no battery multipliers.
- For non-manual policies: resolve → battery multipliers → safety cap (cap can only shorten).
- Schedules use the device’s local time zone; cross-midnight days refer to the start day.
- Zone transitions must use the existing `hysteresis_m` and `dwell_seconds` semantics, not raw point-in-polygon.
- Safety cap is inactive when no zones are marked allowed.
- Default override 30 min; backend enforces max 4 h.
- Missing policy fields must parse as empty/defaults for old backends.
- Keep the existing base-config behavior unchanged when no schedules/zones/override exist.

## Review Focus

- An override that expires while the phone is offline must stop applying at the next wake without a config fetch.
- A schedule that starts at 14:45 must wake the phone even if the previous sleep interval was one hour.
- A cross-midnight schedule selected only for Friday must still apply early Saturday morning.
- GPS jitter inside `hysteresis_m` must not start a boost or trigger an immediate upload.
- Low battery must not stretch an interval beyond the safety cap when outside allowed areas.

---

## File Structure

- `android/app/src/main/java/org/kidstracker/client/TrackerConfig.kt` — config data classes, JSON parsing/serialization, defaults.
- `android/app/src/main/java/org/kidstracker/client/ZoneStore.kt` — zone model, hysteresis/dwell evaluation, persistence.
- `android/app/src/main/java/org/kidstracker/client/PolicyResolver.kt` — schedule matching, layer selection, cap/battery finalization, next boundary.
- `android/app/src/main/java/org/kidstracker/client/BoostStore.kt` — active boosts and cooldown persistence.
- `android/app/src/main/java/org/kidstracker/client/TrackerService.kt` — wire resolver, boosts, override, wakes, telemetry.
- `android/app/src/main/java/org/kidstracker/client/DeviceTelemetry.kt` — policy telemetry fields.
- `android/app/src/main/java/org/kidstracker/client/TrackerReceiver.kt` — time/timezone change receiver.
- `android/app/src/main/AndroidManifest.xml` — register receiver.
- `android/app/build.gradle` — version bump.
- Tests under `android/app/src/test/java/org/kidstracker/client/`.

---

### Task 1: Config models and JSON parsing

**Files:**
- Modify: `android/app/src/main/java/org/kidstracker/client/TrackerConfig.kt`
- Modify: `android/app/src/main/java/org/kidstracker/client/TrackerService.kt` (use the new parser/serializer)
- Test: `android/app/src/test/java/org/kidstracker/client/TrackerConfigTest.kt`

**Interfaces:**
- Produces:
  - `data class Schedule(val id: String, val name: String, val enabled: Boolean, val days: Set<Int>, val startMinute: Int, val endMinute: Int, val priority: Int, val locationIntervalSeconds: Int, val syncIntervalSeconds: Int)`
  - `data class SafetyCap(val enabled: Boolean, val locationIntervalSeconds: Int, val syncIntervalSeconds: Int)`
  - `data class ManualOverride(val locationIntervalSeconds: Int, val syncIntervalSeconds: Int, val overrideUntil: Instant)`
  - `fun parseTrackerConfig(json: JSONObject): TrackerConfig`
  - `fun TrackerConfig.toJson(): JSONObject`
  - `val TrackerConfig.policyCapabilities: List<String>`

- [ ] **Step 1: Write the failing tests**

Add `TrackerConfigTest.kt`:

```kotlin
@Test fun parsesPolicyFieldsAndDefaultsMissingOnes() {
    val full = JSONObject("""
      {"enabled":true,"location_interval_seconds":10,"sync_interval_seconds":30,
       "schedules":[{"id":"s1","name":"School pickup","enabled":true,"days":[1,2,3,4,5],
         "start":"14:45","end":"15:30","priority":10,
         "location_interval_seconds":10,"sync_interval_seconds":30}],
       "safety_cap":{"enabled":true,"location_interval_seconds":30,"sync_interval_seconds":60},
       "manual_override":{"location_interval_seconds":15,"sync_interval_seconds":30,
         "override_until":"2026-11-26T14:15:00Z"},
       "policy_capabilities":["schedules","manual_override"]}
    """.trimIndent())
    val config = parseTrackerConfig(full)
    assertEquals(1, config.schedules.size)
    assertEquals(14 * 60 + 45, config.schedules[0].startMinute)
    assertEquals(15 * 60 + 30, config.schedules[0].endMinute)
    assertEquals(30, config.safetyCap?.locationIntervalSeconds)
    assertEquals(Instant.parse("2026-11-26T14:15:00Z"), config.manualOverride?.overrideUntil)

    val old = parseTrackerConfig(JSONObject("""{"enabled":true,"location_interval_seconds":60,"sync_interval_seconds":60,"version":3}"""))
    assertTrue(old.schedules.isEmpty())
    assertNull(old.safetyCap)
    assertNull(old.manualOverride)
}

@Test fun roundTripsPolicyFields() {
    val config = TrackerConfig(schedules = listOf(Schedule("s1", "Night", true, setOf(1), 22 * 60, 2 * 60, 5, 60, 120)))
    val reparsed = parseTrackerConfig(config.toJson())
    assertEquals(config.schedules, reparsed.schedules)
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd android && gradle testDebugUnitTest --tests 'org.kidstracker.client.TrackerConfigTest'`  
Expected: FAIL with unresolved references.

- [ ] **Step 3: Implement parsing and serialization**

Move the existing `parseConfig`/`configJSON` logic out of `TrackerService` into `parseTrackerConfig`/`toJson`. Parse `HH:MM` into minutes; serialize back to `HH:MM`. Parse `days` into `Set<Int>`. Parse `override_until` with `Instant.parse`. Keep existing defaults: location/sync 900, sleep 3600, GPS timeout 60, min distance 0, version 1.

- [ ] **Step 4: Update the service to use the new functions and run tests**

Replace `parseConfig`/`configJSON` calls in `TrackerService`. Run the same Gradle command. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add android/app/src/main/java/org/kidstracker/client/TrackerConfig.kt android/app/src/main/java/org/kidstracker/client/TrackerService.kt android/app/src/test/java/org/kidstracker/client/TrackerConfigTest.kt
git commit -m "feat(android): parse policy config"
```

---

### Task 2: Zone model, hysteresis, dwell, and allowed areas

**Files:**
- Modify: `android/app/src/main/java/org/kidstracker/client/ZoneStore.kt`
- Test: `android/app/src/test/java/org/kidstracker/client/ZoneGeofenceTest.kt`

**Interfaces:**
- Produces:
  - `data class ZoneSteadyState(val mode: String, val locationIntervalSeconds: Int?, val syncIntervalSeconds: Int?)`
  - `data class ZoneBoost(val enabled: Boolean, val seconds: Int, val locationIntervalSeconds: Int, val syncIntervalSeconds: Int)`
  - `data class ZoneState(val state: String, val candidate: String? = null, val candidateSince: Long? = null, val lastAccuracyM: Float = 0f)`
  - `data class ZoneTransition(val zone: TrackerZone, val event: String)`
  - `data class ZoneEvaluation(val states: Map<String, ZoneState>, val transitions: List<ZoneTransition>)`
  - `TrackerZone` fields: `allowedArea: Boolean = false`, `hysteresisM: Double = 25.0`, `dwellSeconds: Int = 0`, `steadyState: ZoneSteadyState = ZoneSteadyState("inherit", null, null)`, `onEnter: ZoneBoost = ZoneBoost(false, 600, 10, 30)`, `onExit: ZoneBoost = ZoneBoost(false, 600, 10, 30)`, `cooldownSeconds: Int = 300`
  - `fun boundaryDistanceMeters(zone: TrackerZone, latitude: Double, longitude: Double): Double`
  - `fun evaluate(zones, previousStates: Map<String, ZoneState>, previousPoint: GeoPoint?, currentPoint: GeoPoint, accuracyM: Float, nowMillis: Long): ZoneEvaluation`

- [ ] **Step 1: Write the failing tests**

Update `ZoneGeofenceTest`:
- `boundaryDistanceMeters` is about 111 m for a point 0.001° inside a 0.01° square edge (tolerance 15%).
- A point 10 m outside with `hysteresis=25`, `accuracy=5` stays inside (uncertain, no transition).
- A point 50 m outside with `hysteresis=25`, `accuracy=5`, `dwell=0` transitions to outside.
- With `dwell=60`, the first outside fix sets candidate; a fix 30 s later does not transition; 61 s later does.
- First-ever evaluation seeds the state from the current point and emits no transition.
- A zone JSON with `allowed_area=true`, custom steady state, and boosts parses into the new fields.

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd android && gradle testDebugUnitTest --tests 'org.kidstracker.client.ZoneGeofenceTest'`  
Expected: FAIL.

- [ ] **Step 3: Implement geometry**

Implement `boundaryDistanceMeters` with a local equirectangular projection:
- meters-per-degree latitude `111_320.0`;
- meters-per-degree longitude `111_320.0 * cos(latRad)`;
- distance to every outer/hole segment; return the minimum.
- Keep the existing lat/lon point-in-polygon for containment.

- [ ] **Step 4: Implement the state machine**

For each zone:
- `buffer = max(hysteresisM, min(accuracyM, 500.0))`.
- `insideCandidate = contains && boundaryDistance >= buffer`.
- `outsideCandidate = !contains && boundaryDistance >= buffer`.
- Otherwise `uncertain`; keep previous state and candidate.
- If candidate equals state, clear candidate.
- If candidate changes, set candidate and `candidateSince`.
- If `nowMillis - candidateSince >= dwellSeconds*1000`, confirm; emit `enter`/`exit` only if the previous state was known and different.
- Unknown first state: seed from the current candidate, no event.

- [ ] **Step 5: Update persistence and parsing**

Parse the new zone fields in `ZoneGeofence.parseZones`. Replace the simple `Map<String,String>` state JSON with `ZoneState` JSON. Parse old string values as `ZoneState(state=value)`. Persist `candidate`, `candidateSince`, and `lastAccuracyM`.

- [ ] **Step 6: Run tests to verify they pass**

Run: `cd android && gradle testDebugUnitTest --tests 'org.kidstracker.client.ZoneGeofenceTest'`  
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add android/app/src/main/java/org/kidstracker/client/ZoneStore.kt android/app/src/test/java/org/kidstracker/client/ZoneGeofenceTest.kt
git commit -m "feat(android): confirm zone transitions with hysteresis and dwell"
```

---

### Task 3: Schedule matching and layer selection

**Files:**
- Create: `android/app/src/main/java/org/kidstracker/client/PolicyResolver.kt`
- Test: `android/app/src/test/java/org/kidstracker/client/PolicyResolverTest.kt`

**Interfaces:**
- Consumes: `Schedule`, `SafetyCap`, `ManualOverride` (Task 1); `TrackerZone`, `ZoneState` (Task 2).
- Produces:
  - `enum class PolicySource(val wire: String) { MANUAL("manual"), ZONE_BOOST("zone_boost"), SCHEDULE("schedule"), ZONE_STEADY("zone_steady"), BASE("base") }`
  - `data class ActiveBoost(val zoneId: String, val priority: Int, val locationIntervalSeconds: Int, val syncIntervalSeconds: Int, val until: Instant)`
  - `data class PolicySelection(val locationIntervalSeconds: Int, val syncIntervalSeconds: Int, val source: PolicySource, val activeScheduleId: String?, val activeZoneId: String?, val manual: Boolean, val insideAllowedArea: Boolean, val hasAllowedAreas: Boolean, val safetyCap: SafetyCap?)`
  - `fun selectPolicy(now: Instant, zone: ZoneId, config: TrackerConfig, zones: List<TrackerZone>, zoneStates: Map<String, ZoneState>, boosts: List<ActiveBoost>): PolicySelection`
  - `fun Schedule.isActiveAt(now: Instant, zone: ZoneId): Boolean`

- [ ] **Step 1: Write the failing tests**

Add tests for:
- base only.
- weekday schedule at 14:45.
- schedule ends at 15:30 (15:30 is not active).
- cross-midnight Friday 22:00–02:00 active Saturday 01:00; not active Saturday 23:00.
- two overlapping schedules, different priorities.
- equal priority chooses shorter location interval; then shorter sync; then id.
- manual override wins over a schedule.
- active boost wins over a schedule.
- zone steady custom only when no schedule/boost.
- DST spring-forward gap and fall-back overlap for a 02:00–03:00 schedule.
- the same instant evaluated in two different zones selects different schedules.

Use a fixed `ZoneId.of("Europe/Prague")` and `Instant.parse`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd android && gradle testDebugUnitTest --tests 'org.kidstracker.client.PolicyResolverTest'`  
Expected: FAIL.

- [ ] **Step 3: Implement schedule matching**

`isActiveAt` checks today and yesterday start dates in the supplied zone. A window is `[start, end)`; if `endMinute <= startMinute`, add one day to the end date. Days refer to the start date.

- [ ] **Step 4: Implement layer selection**

Order:
1. `config.manualOverride?.takeIf { now.isBefore(it.overrideUntil) }`.
2. Unexpired boosts, sorted by priority desc, location asc, sync asc, zoneId asc.
3. Active schedules, same sorting.
4. Zone states `inside` whose matching zone in `zones` has `steadyState.mode == "custom"`, same sorting.
5. Base config.

Compute `hasAllowedAreas` as any zone in `zones` with `allowedArea=true`; `insideAllowedArea` as any of those zones with state `inside`.

- [ ] **Step 5: Run tests to verify they pass**

Run: `cd android && gradle testDebugUnitTest --tests 'org.kidstracker.client.PolicyResolverTest'`  
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add android/app/src/main/java/org/kidstracker/client/PolicyResolver.kt android/app/src/test/java/org/kidstracker/client/PolicyResolverTest.kt
git commit -m "feat(android): select active policy"
```

---

### Task 4: Battery, safety cap, and next boundary

**Files:**
- Modify: `android/app/src/main/java/org/kidstracker/client/PolicyResolver.kt`
- Test: `android/app/src/test/java/org/kidstracker/client/PolicyResolverTest.kt`

**Interfaces:**
- Consumes: `PolicySelection` (Task 3).
- Produces:
  - `data class EffectivePolicy(val locationIntervalSeconds: Int, val syncIntervalSeconds: Int, val source: PolicySource, val activeScheduleId: String?, val activeZoneId: String?, val manual: Boolean, val insideAllowedArea: Boolean, val safetyCapApplied: Boolean, val overrideUntil: Instant?, val nextChangeAt: Instant?, val nextChangeReason: String?)`
  - `fun finalizePolicy(selection: PolicySelection, batteryPercent: Int, charging: Boolean, nextChange: Pair<Instant, String>? = null): EffectivePolicy`
  - `fun nextPolicyChange(now: Instant, zone: ZoneId, config: TrackerConfig, boosts: List<ActiveBoost>): Pair<Instant, String>?`

- [ ] **Step 1: Write the failing tests**

Add:
- `finalizePolicy` with manual override returns exact intervals even at 5% battery.
- Non-manual schedule 10/30 at 25% battery → 20/60 (existing multiplier).
- Outside allowed area, adjusted location 1800 s with cap 30 s → 30 s; upload 3600 s with cap 60 s → 60 s.
- Inside allowed area, cap not applied.
- No allowed zones, cap not applied.
- `nextPolicyChange` returns the next schedule start when the current sleep is longer.
- `nextPolicyChange` returns override expiry when it is earlier.
- `finalizePolicy(..., nextChange)` populates `nextChangeAt`/`nextChangeReason`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd android && gradle testDebugUnitTest --tests 'org.kidstracker.client.PolicyResolverTest'`  
Expected: FAIL.

- [ ] **Step 3: Implement finalisation**

For manual: use selection intervals exactly. Otherwise:
1. `CyclePolicy.effectiveIntervalSeconds(selection.locationIntervalSeconds, battery, charging)`.
2. Same for sync.
3. If `selection.hasAllowedAreas && !selection.insideAllowedArea && selection.safetyCap?.enabled == true`, take `min(adjusted, cap)` per field and set `safetyCapApplied=true` when either changed.

Use the `nextChange` argument for `nextChangeAt`/`nextChangeReason`.

- [ ] **Step 4: Implement next boundary**

Scan the next 7 days for schedule starts/ends (today/yesterday cross-midnight), plus boost `until` and override `overrideUntil`, plus the next local midnight. Return the earliest instant and a reason string: `schedule_start`, `schedule_end`, `boost_end`, `override_end`, `midnight`.

- [ ] **Step 5: Run tests to verify they pass**

Run: `cd android && gradle testDebugUnitTest --tests 'org.kidstracker.client.PolicyResolverTest'`  
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add android/app/src/main/java/org/kidstracker/client/PolicyResolver.kt android/app/src/test/java/org/kidstracker/client/PolicyResolverTest.kt
git commit -m "feat(android): finalize policy and boundaries"
```

---

### Task 5: Service integration and boost persistence

**Files:**
- Create: `android/app/src/main/java/org/kidstracker/client/BoostStore.kt`
- Modify: `android/app/src/main/java/org/kidstracker/client/TrackerService.kt`
- Test: `android/app/src/test/java/org/kidstracker/client/BoostStoreTest.kt`

**Interfaces:**
- Consumes: `ZoneEvaluation.transitions`, `ZoneStore.cachedZones`, `selectPolicy`, `finalizePolicy`, `nextPolicyChange`.
- Produces:
  - `data class StoredBoost(val zoneId: String, val direction: String, val priority: Int, val locationIntervalSeconds: Int, val syncIntervalSeconds: Int, val untilMillis: Long, val startedAtMillis: Long)`
  - `object BoostStore { fun load(context): List<StoredBoost>; fun save(context, boosts); fun shouldStart(context, zone, direction, nowMillis): Boolean; fun start(context, zone, direction, nowMillis) }`
  - A pure `BoostPlanner` helper for tests if Android `Context` is inconvenient.

- [ ] **Step 1: Write the failing tests**

Add `BoostStoreTest` for pure helpers:
- expired boosts are filtered;
- a boost inside cooldown is not started;
- a boost after cooldown is started;
- enter and exit directions are independent.

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd android && gradle testDebugUnitTest --tests 'org.kidstracker.client.BoostStoreTest'`  
Expected: FAIL.

- [ ] **Step 3: Implement boost storage**

Persist a JSON array of `StoredBoost` plus a `lastStarted` map keyed by `zoneId|direction`. Filter `untilMillis <= now`. `shouldStart` checks the last start against `zone.cooldownSeconds`.

- [ ] **Step 4: Wire into `TrackerService`**

- Replace direct `config.locationIntervalSeconds` / `syncIntervalSeconds` reads with `selectPolicy(now, zone, config, ZoneStore.cachedZones(this), zoneStates, boosts)` + `nextPolicyChange` + `finalizePolicy`.
- On each location fix, call `ZoneStore.evaluate` with accuracy and now; if transitions exist:
  - set `zoneTransitionDetected = true`;
  - for each transition, start the matching `onEnter`/`onExit` boost if enabled and cooldown permits;
  - persist boosts and reschedule.
- Filter expired boosts before every resolve.
- On config fetch, update the saved config; if `manualOverride` is absent/expired, it stops applying automatically.
- In `nextWakeDelaySeconds`, use the finalized policy and compare its `nextChangeAt` with the normal sync/location due times; return the smaller delay.
- On `onStartCommand`/boot, load boosts and re-evaluate.

- [ ] **Step 5: Build and run tests**

Run: `cd android && gradle testDebugUnitTest`  
Expected: PASS. Then `cd android && gradle assembleDebug`; expected: BUILD SUCCESSFUL.

- [ ] **Step 6: Commit**

```bash
git add android/app/src/main/java/org/kidstracker/client/BoostStore.kt android/app/src/main/java/org/kidstracker/client/TrackerService.kt android/app/src/test/java/org/kidstracker/client/BoostStoreTest.kt
git commit -m "feat(android): apply boosts and policy wakes"
```

---

### Task 6: Telemetry, time changes, and version bump

**Files:**
- Modify: `android/app/src/main/java/org/kidstracker/client/DeviceTelemetry.kt`
- Modify: `android/app/src/main/java/org/kidstracker/client/TrackerReceiver.kt`
- Modify: `android/app/src/main/AndroidManifest.xml`
- Modify: `android/app/build.gradle`
- Test: `android/app/src/test/java/org/kidstracker/client/PolicyTelemetryTest.kt`

**Interfaces:**
- Consumes: `EffectivePolicy` (Task 4), `TrackerConfig.policyCapabilities` (Task 1).
- Produces `fun policyJson(policy: EffectivePolicy, capabilities: List<String>): JSONObject?` — returns `null` when the backend did not advertise `policy_capabilities`.
- Adds `TimeChangeReceiver` for `android.intent.action.TIME_SET` and `android.intent.action.TIMEZONE_CHANGED`.

- [ ] **Step 1: Write the failing test**

Add `PolicyTelemetryTest`:
- source `schedule` serializes as `"schedule"`;
- null active IDs are omitted;
- capabilities serialize as a JSON array;
- `manual_override_until` uses ISO-8601;
- an old backend config with empty `policy_capabilities` produces `null` policy JSON, so the ack payload contains no new policy fields.

- [ ] **Step 2: Run the test to verify it fails**

Run: `cd android && gradle testDebugUnitTest --tests 'org.kidstracker.client.PolicyTelemetryTest'`  
Expected: FAIL.

- [ ] **Step 3: Implement**

- Add `policyJson` to `DeviceTelemetry.kt` (pure, no Context). It returns `null` when `capabilities` does not contain the policy capability; the service passes `config.policyCapabilities`.
- Extend `syncJson` with `policy: EffectivePolicy?` and merge `policyJson` only when it is non-null. The service passes `policy = null` when the config has no `policy_capabilities`, so an old backend's `DisallowUnknownFields` decoder accepts the ack.
- Add the fields from spec section 10.5.
- Add `TimeChangeReceiver` that starts `TrackerService` if a token exists.
- Register `TIME_SET` and `TIMEZONE_CHANGED` in the manifest.
- Bump `versionCode` to 14 and `versionName` to `0.9.0`.

- [ ] **Step 4: Run tests and build**

Run: `cd android && gradle testDebugUnitTest`  
Expected: PASS.  
Run: `cd android && gradle assembleDebug`  
Expected: BUILD SUCCESSFUL.

- [ ] **Step 5: Commit**

```bash
git add android/app/src/main/java/org/kidstracker/client/DeviceTelemetry.kt android/app/src/main/java/org/kidstracker/client/TrackerReceiver.kt android/app/src/main/AndroidManifest.xml android/app/build.gradle android/app/src/test/java/org/kidstracker/client/PolicyTelemetryTest.kt
git commit -m "feat(android): report policy telemetry"
```

---

## Final Verification

- [ ] `cd android && gradle testDebugUnitTest`
- [ ] `cd android && gradle assembleDebug`
- [ ] Install on a test device and verify:
  - base-only config still tracks at the old cadence;
  - a schedule changes the cadence at its boundary;
  - a schedule start wakes the phone out of a long sleep;
  - a zone exit uploads immediately and starts the boost;
  - the boost expires and the cap applies outside allowed areas;
  - a manual override wins immediately and expires offline;
  - the telemetry policy source matches the web UI.
- [ ] Confirm battery multipliers and cap order with a low-battery test.
- [ ] Confirm a time-zone change re-evaluates the active schedule.
