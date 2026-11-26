# Web Policy UI Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add the approved per-device policy page, schedule drawer, zone policy drawer, and manual override drawer to the existing single-page web UI.

**Architecture:** Extend `web/index.html` in place. Add a hidden `policy` page reached from each device row, reuse the existing `api()` helper and CSS variables, and keep the existing Dashboard/Zones/Administrate navigation.

**Tech Stack:** Plain HTML/CSS/JavaScript, existing `fetch` wrapper, Leaflet for maps, `bash scripts/check-web.sh`.

**Spec:** `docs/design-schedules-zones-overrides.md`

## Global Constraints

- Use **allowed area**, not “safe area”.
- Policy page is admin-editable; non-admin users see a read-only view.
- Effective policy comes from the latest telemetry (`effective_policy_source`, intervals, next change), not a client-side recomputation.
- If telemetry lacks policy fields, show the base config and “Policy details unavailable — update the app”.
- Schedule priority is under **Advanced**; overlap defaults to “shorter interval wins”.
- Zone policy fields and the existing Zones page must not disagree: the policy drawer is the only editor for allowed/steady/boost/cooldown/priority; the Zones page remains the geometry editor.
- Drawers become full-screen sheets under 900 px.
- No secrets or real addresses in fixtures or screenshots.

## Review Focus

- An active schedule badge must come from telemetry `active_schedule_id`, not a client clock, so a stale or expired schedule is not shown active.
- An override countdown must use `override_until` in UTC and display local time; it must not trust a cached “active” boolean.
- A zone policy update must send the full nested `steady_state`/`on_enter`/`on_exit` objects, or the API will reset missing fields.
- A device with no policy telemetry must not show a blank or misleading “effective” card.
- A non-admin must not see save/delete controls that will fail with 403.

---

## File Structure

- `web/index.html` — add policy page markup, CSS, state, functions, and navigation.
- `scripts/check-web.sh` — existing syntax check; no change unless the script needs new fixtures.
- No new build step.

---

### Task 1: Policy page shell and read-only overview

**Files:**
- Modify: `web/index.html`

**Interfaces:**
- Produces:
  - `section-policy` page.
  - `openPolicyPage(deviceId)`.
  - `renderPolicyOverview()`.
  - State: `policyDeviceId`, `policyDevice`, `policyData`, `policyTelemetry`.
  - IDs: `policy-back`, `policy-device`, `policy-status`, `policy-effective`, `policy-why`, `policy-next`, `policy-timeline`, `policy-schedules`, `policy-zones`.
- Consumes: `api()`, `isAdmin()`, `navigate()`, `allDevices`, `GET /api/admin/devices/{id}/policy`.

- [ ] **Step 1: Add the page and navigation**

Add `<section id="section-policy" class="page" hidden>` after the dashboard section. Add a `policy` entry to the `sections` object with title “Policies” and eyebrow “Device policy”. Include `policy` in the allowed hash list in `bootstrap()`.

Add a **Policies** button to each device row’s action group:

```js
const policy = document.createElement('button');
policy.type = 'button';
policy.textContent = 'Policies';
policy.addEventListener('click', () => openPolicyPage(device.id));
```

For non-admin rows, include the same button but the page hides mutation controls.

- [ ] **Step 2: Add the overview markup**

Use the approved card/section structure:

```html
<div class="policy-head">
  <button id="policy-back" type="button">‹ Dashboard</button>
  <div><h2 id="policy-device">Device</h2><p id="policy-status" class="muted"></p></div>
</div>
<section id="policy-effective" class="card"></section>
<section class="policy-grid">
  <section id="policy-why" class="card"></section>
  <section id="policy-next" class="card"></section>
</section>
<section id="policy-timeline" class="card"></section>
<section class="policy-grid">
  <section id="policy-schedules" class="card"></section>
  <section id="policy-zones" class="card"></section>
</section>
```

- [ ] **Step 3: Implement loading**

`openPolicyPage(deviceId)`:
1. Find the device in `allDevices`; if missing, fetch `/api/admin/devices` and find it.
2. Set `policyDeviceId` and `policyDevice`.
3. `navigate('policy')`.
4. Fetch `GET /api/admin/devices/{id}/policy` (schedules, cap, override, zone states) and `GET /api/admin/devices/{id}/telemetry?limit=1` in parallel; store `policyData` and `policyTelemetry` (or null).
5. Call `renderPolicyOverview()`.

`renderPolicyOverview()`:
- Device name, online/offline status, battery.
- Effective card:
  - If telemetry has `effective_policy_source`, show source badge, `effective_location_interval_seconds`, `effective_sync_interval_seconds`, `next_policy_change_at`/reason, `manual_override_until`.
  - Else show base config intervals and the “update the app” notice.
- Why stack: rows for manual, boost, schedule, zone steady, base, safety cap. Highlight `effective_policy_source`; show `safety_cap_applied` on the cap row.
- Next card: next change from telemetry; if absent, show schedule start/end times from config. Include a conditional line for each zone with an exit boost: “If the device leaves <zone>: boost for <n> min.”
- Timeline: a 24 h row with schedule bands from `policyData.schedules`, a current-time marker, and a “no telemetry” note when policy details are unavailable. Use `[start, end)` and render cross-midnight bands as two segments.
- Schedule list: name, days, time range, intervals; **Active** badge only when `active_schedule_id` matches telemetry.
- Zone list: name, inside/outside from `zone_states`, allowed badge, boost summary. If a state is absent, show “unknown”. Edit buttons are wired in Task 3.

- [ ] **Step 4: Verify syntax and manual load**

Run: `bash scripts/check-web.sh`  
Expected: exit 0.

Manual:
- Open the dashboard, click **Policies** on a device, confirm the page loads.
- With a telemetry fixture containing `active_schedule_id`, confirm only that schedule shows **Active**.
- With telemetry lacking policy fields, confirm the base-config fallback and the “update the app” notice.
- Confirm a cross-midnight schedule renders as two timeline segments.

- [ ] **Step 5: Commit**

```bash
git add web/index.html
git commit -m "feat(web): add device policy overview"
```

---

### Task 2: Schedule drawer and CRUD

**Files:**
- Modify: `web/index.html`

**Interfaces:**
- Produces:
  - `openScheduleDrawer(schedule?)`
  - `saveSchedule(event)`
  - `deleteSchedule(id)`
  - IDs: `schedule-drawer`, `schedule-form`, `schedule-name`, `schedule-days`, `schedule-start`, `schedule-end`, `schedule-location`, `schedule-sync`, `schedule-priority`, `schedule-enabled`, `schedule-location`, `schedule-sync`, `schedule-overlap`, `schedule-save`, `schedule-cancel`, `schedule-delete`.
- Consumes: `POST/PUT/DELETE /api/admin/devices/{id}/schedules`.

- [ ] **Step 1: Add the drawer**

Right-side overlay with:
- Name.
- Seven day toggles (M T W T F S S) backed by hidden checkboxes or `data-day`.
- Start/end `<input type="time">`.
- Location/upload number fields with second units.
- Presets: Battery saver (300/900), Normal (60/60), Frequent (10/30), Custom.
- **Advanced** `<details>` containing priority (default 10) and the overlap message.
- Cross-midnight hint under the time fields.
- Footer: Delete (edit only), Cancel, Save schedule.

- [ ] **Step 2: Implement open/save/delete**

`openScheduleDrawer(schedule)` populates fields. `saveSchedule` builds:

```js
{
  name, enabled, days: [...], start, end, priority,
  location_interval_seconds, sync_interval_seconds
}
```

Validate client-side: name 1..80, at least one day, start != end, intervals 1..86400. Use `POST` for new, `PUT` for edit. On success, close the drawer, reload the device, and render.

`deleteSchedule` confirms, calls `DELETE`, closes, reloads.

- [ ] **Step 3: Add overlap display**

Compute overlaps in JS against `policyData.schedules` for the selected days/time range. If any:
- show “Overlaps <name>; shorter interval wins” for equal priority;
- show “Overlaps <name>; priority <n> wins” when priorities differ.

Do not block saving; this is guidance.

- [ ] **Step 4: Verify**

Run: `bash scripts/check-web.sh`  
Manual: create 14:45–15:30 Mon–Fri at 10/30, edit it, delete it. Confirm API calls and the list refresh.

- [ ] **Step 5: Commit**

```bash
git add web/index.html
git commit -m "feat(web): add schedule drawer"
```

---

### Task 3: Zone policy drawer

**Files:**
- Modify: `web/index.html`

**Interfaces:**
- Produces:
  - `openZonePolicyDrawer(zone)`
  - `saveZonePolicy(event)`
  - IDs: `zone-policy-drawer`, `zone-policy-allowed`, `zone-policy-priority`, `zone-policy-steady-mode`, `zone-policy-steady-location`, `zone-policy-steady-sync`, `zone-policy-enter-enabled`, `zone-policy-enter-seconds`, `zone-policy-enter-location`, `zone-policy-enter-sync`, exit equivalents, `zone-policy-cooldown`, `zone-policy-edit-shape`, `zone-policy-save`, `zone-policy-cancel`.
- Consumes: `PATCH /api/admin/zones/{id}` and the existing `openZoneEditor(zone)`.

- [ ] **Step 1: Add the drawer**

- Header with zone name, current inside/outside from `policyData.zone_states`, and a map thumbnail (use the existing zone geometry preview if available; otherwise a simple shape).
- Allowed area toggle with the safety-cap explanation.
- Steady state select: `inherit` / `custom`; show interval fields only for custom.
- On-enter card: immediate upload badge, boost toggle, duration, location/upload.
- On-exit card: same.
- Advanced: priority, cooldown; read-only hysteresis/dwell with **Edit on Zones page**.
- **Edit shape** button.
- Footer: Cancel, Save zone.

- [ ] **Step 2: Implement save**

Send the full nested object:

```js
{
  priority,
  allowed_area,
  steady_state: { mode, location_interval_seconds, sync_interval_seconds },
  on_enter: { boost_enabled, boost_seconds, location_interval_seconds, sync_interval_seconds },
  on_exit: { ... },
  cooldown_seconds
}
```

Use `PATCH /api/admin/zones/{id}`. On success, reload the device and the zone list.

- [ ] **Step 3: Wire Edit shape**

`zone-policy-edit-shape` stores the zone ID, closes the policy drawer, calls `navigate('zones')`, then calls `loadZones().then(() => { const zone = allZones.find(...); if (zone) openZoneEditor(zone); })`.

- [ ] **Step 4: Add a policy button on the Zones page**

In `renderZones()`, add a **Policy** button to each zone row that opens the device policy page and the zone drawer. If a zone is assigned to multiple devices, use the first assigned device or a small device picker. Keep the existing **Edit** button for geometry.

- [ ] **Step 5: Verify**

Run: `bash scripts/check-web.sh`  
Manual: mark School allowed, set enter/exit boosts, set priority/cooldown, save, reopen, confirm values; click Edit shape and confirm the Zones editor opens.

- [ ] **Step 6: Commit**

```bash
git add web/index.html
git commit -m "feat(web): add zone policy drawer"
```

---

### Task 4: Manual override drawer and safety cap

**Files:**
- Modify: `web/index.html`

**Interfaces:**
- Produces:
  - `openOverrideDrawer()`
  - `saveOverride(event)`
  - `cancelOverride()`
  - IDs: `override-drawer`, `override-ttl`, `override-custom-minutes`, `override-location`, `override-sync`, `override-warning`, `override-save`, `override-cancel`, `override-return`.
- Consumes: `POST/DELETE /api/admin/devices/{id}/override`, `PUT /api/admin/devices/{id}/policy/safety-cap`.

- [ ] **Step 1: Add the override drawer**

- Countdown/end time when active.
- TTL presets 15/30/60/custom; default 30.
- Location/upload fields.
- Warning: “Bypasses schedules, zones, boosts, and the safety cap.”
- Primary **Start/Update override**.
- **Return to automatic** for active override.
- Source and “applies within 60 s” note.

- [ ] **Step 2: Add safety-cap settings**

Add a small **Safety cap** card on the policy page:
- enabled toggle,
- location cap,
- upload cap,
- explanation: active only outside all allowed areas.
- Save via `PUT /api/admin/devices/{id}/policy/safety-cap`.

- [ ] **Step 3: Implement actions**

`saveOverride` sends `{location_interval_seconds, sync_interval_seconds, ttl_seconds}`. `cancelOverride` sends `DELETE`. On success, reload the device/telemetry and re-render. If the override is active, show the amber banner at the top of the policy page with **Return to automatic**.

- [ ] **Step 4: Verify**

Run: `bash scripts/check-web.sh`  
Manual: set a 30 min override, confirm the banner and countdown; cancel; confirm the schedule becomes active again; change the safety cap and confirm it persists.

- [ ] **Step 5: Commit**

```bash
git add web/index.html
git commit -m "feat(web): add manual override and safety cap"
```

---

### Task 5: Responsive and accessibility pass

**Files:**
- Modify: `web/index.html`

**Interfaces:**
- Consumes: all previous drawers/pages.

- [ ] **Step 1: Add responsive CSS**

- `.policy-grid` two columns on wide screens, one column under 900 px.
- Drawers fixed right on wide screens, inset full-screen under 900 px.
- Ensure the policy page scrolls independently of the dashboard.

- [ ] **Step 2: Add accessibility**

- Each drawer is `role="dialog"` with `aria-modal="true"` and a labelled title.
- Focus the first field on open; restore focus to the triggering button on close.
- Escape closes the drawer.
- Toggle controls are real checkbox/button elements with labels.
- Do not use color alone for inside/outside/allowed/paused.
- Add `aria-live="polite"` for save/cancel status.

- [ ] **Step 3: Verify**

Run: `bash scripts/check-web.sh`  
Manual:
- Keyboard-only: open, tab through, save, close.
- Narrow viewport: policy grid stacks, drawers fill the screen.
- Read-only user: no save/delete controls.
- Dark theme: contrast is readable.

- [ ] **Step 4: Commit**

```bash
git add web/index.html
git commit -m "feat(web): polish policy UI"
```

---

## Final Verification

- [ ] `make test-web`
- [ ] `make test-go` after the backend plan is implemented.
- [ ] Manual end-to-end with a test device:
  - base config visible when policy telemetry is absent;
  - schedule create/edit/delete;
  - zone allowed/boost/steady/priority edit;
  - override start/cancel and countdown;
  - safety cap edit;
  - policy page reflects the phone’s reported source and intervals.
- [ ] Check the page at 1280 px, 900 px, and 390 px widths.
- [ ] Confirm no secrets or real addresses appear in the UI fixtures.
