# History Breadcrumb Trail Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** Add a time-ranged breadcrumb trail to the Kidstracker web dashboard.

**Architecture:** Reuse the existing dashboard Leaflet map and `GET /api/admin/devices/{id}/locations`. Replace the old day-slider history card with preset and custom time controls. Render the trail as a color-ramped polyline with A/B endpoints and sampled clickable markers. Suppress live markers while history mode is active.

**Tech Stack:** Vanilla HTML/CSS/JavaScript, Leaflet 1.9.4, existing Go API. No backend changes.

**Spec:** `docs/superpowers/specs/2026-12-11-history-breadcrumb-design.md`

## Global Constraints

- Maximum history request: 5000 locations.
- Default history window: 24 hours.
- Intermediate marker cap: 200.
- Display times in the browser's local timezone; send RFC3339 UTC.
- Mobile viewport must keep the history card inside the content column and below the navigation drawer.

## Review Focus

- Empty window: show a clear message and remove the previous trail.
- Invalid From/To: reject before fetching.
- Huge window: request cap and sampled markers keep the map responsive.
- Live refresh while history is open must not re-add live markers over the trail.
- Closing history restores live markers and removes all trail layers.

---

### Task 1: History controls and styling

**Files:**
- Modify: `web/index.html` (history card markup, CSS, control event listeners)

**Interfaces:**
- Produces DOM ids: `history-from`, `history-to`, `load-history`, `close-history`, `history-status`, `history-summary`, `history-presets`.
- Produces state: `historyDevice`, `historyPreset`, `historyLayerGroup`, `historyView`.

- [ ] Replace the day-slider card with preset chips (`1h`, `6h`, `24h`, `7d`, `Custom`), From/To inputs, Load trail, Close, summary, and status.
- [ ] Add CSS for the history panel, preset chips, endpoint markers, and mobile stacking.
- [ ] Wire preset selection, custom field edits, load, and close.
- [ ] Verify no references to `history-days` or `history-days-label` remain.

### Task 2: Trail rendering and live-map isolation

**Files:**
- Modify: `web/index.html` (history functions, map helpers, refresh guard)

**Interfaces:**
- Produces: `showHistory(device)`, `loadHistory()`, `renderHistoryTrail(locations)`, `clearHistoryLayers()`, `closeHistory()`, `haversineMeters(a, b)`.
- Consumes: existing `map`, `markers`, `accuracyCircles`, `refresh()`, `locationSourceLabel()`, `escapePolicyHtml()`.

- [ ] Fetch up to 5000 locations for the selected range.
- [ ] Reverse newest-first results, fit bounds, and draw an accent-ramped polyline.
- [ ] Add A/B endpoint markers and at most 200 sampled intermediate markers with popups.
- [ ] Show point count, distance, and local time span.
- [ ] Remove live markers when history opens; guard the 60-second `refresh()` from adding them while history is active.
- [ ] Close removes trail layers, restores the previous map view, and calls `refresh()` to restore live markers.
- [ ] Verify an empty range clears the trail and an invalid range keeps the current trail and shows an error.

### Task 3: Verification and ship

**Files:**
- Modify: `docs/superpowers/specs/2026-12-11-history-breadcrumb-design.md` only if implementation changes the approved behavior.

- [ ] Run the inline JavaScript syntax check.
- [ ] Use Playwright at desktop and 390×844 mobile sizes: open History, load a preset, check summary/trail/markers, open a point popup, close, confirm live markers return.
- [ ] Confirm the mobile navigation drawer still covers the map.
- [ ] Commit with a conventional message and deploy the API image.
