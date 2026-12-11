# History Breadcrumb Trail — Design

## Intent

Give the Kidstracker web UI a usable breadcrumb trail for a selected device and
time window, so a caregiver can see where the tracker went without reading raw
telemetry.

## Goals

- Show a chronological trail on the existing dashboard map.
- Select the window with presets and explicit local start/end times.
- Make direction obvious and let the user inspect individual fixes.
- Keep the live map usable; history mode hides live markers.
- Work on mobile without covering the navigation drawer.

## Non-goals

- Home Assistant history replay or batch MQTT.
- Server-side trail simplification, stop detection, or geocoding.
- Animated playback or video export.

## Approach

Reuse the existing `History` action, history card, and dashboard Leaflet map. No
new backend endpoint is needed: `GET /api/admin/devices/{id}/locations` already
returns locations with timestamps, accuracy, speed, source, and battery.

### Controls

- Preset chips: 1 hour, 6 hours, 24 hours, 7 days. Default: 24 hours.
- Native local `datetime-local` fields for From/To. Editing either one selects
  Custom.
- Primary action: Load trail. Secondary: Close.
- Summary line: point count, distance in km, and local start/end times.
- Empty state: clear message when the window has no fixes.

### Map

- Draw the route as a series of polylines with an accent color ramp from older
  to newer, so direction is visible without arrows.
- Mark the first and last fixes with A/B markers. When they are within 25 m,
  draw one combined A/B marker whose popup lists both times.
- Add sampled circle markers for intermediate fixes, capped at 200 markers, so
  large histories stay responsive.
- Clicking a marker opens a popup with local time, accuracy, speed, source, and
  battery.
- Fit the map to the selected trail.
- Hide live device markers and accuracy circles while history mode is active;
  restore them when the history panel closes.

### Data and limits

- Request up to 5000 points (existing API maximum).
- Reverse the API's newest-first result before drawing.
- Compute distance client-side with the haversine formula.
- Use the browser's local timezone for display and send RFC3339 UTC to the API.

## Acceptance criteria

- Selecting a preset and loading draws the trail and summary.
- Custom From/To works; invalid ranges show an error without clearing the map.
- Start/end markers and sampled intermediate markers are visible.
- Closing history removes the trail and restores live markers.
- Mobile layout keeps the trail card and map inside the content column.
- No backend or API change is required.
