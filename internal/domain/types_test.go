package domain

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestConfigPatchApplyHonorsExplicitFalseAndZeroValues(t *testing.T) {
	current := DefaultConfig()
	current.MinDistanceMeters = 25

	enabled := false
	minDistance := 0.0
	syncInterval := 300
	patched := ConfigPatch{
		Enabled:             &enabled,
		MinDistanceMeters:   &minDistance,
		SyncIntervalSeconds: &syncInterval,
	}.Apply(current)

	if patched.Enabled {
		t.Fatal("explicit enabled=false was ignored")
	}
	if patched.MinDistanceMeters != 0 {
		t.Fatalf("explicit min_distance_meters=0 was ignored: %v", patched.MinDistanceMeters)
	}
	if patched.SyncIntervalSeconds != 300 {
		t.Fatalf("sync interval = %d, want 300", patched.SyncIntervalSeconds)
	}
	if patched.LocationIntervalSeconds != current.LocationIntervalSeconds {
		t.Fatalf("unmodified field changed: %d", patched.LocationIntervalSeconds)
	}
}

func TestConfigPatchApplyIgnoresVersion(t *testing.T) {
	current := DefaultConfig()
	version := int64(99)
	patched := ConfigPatch{Version: &version}.Apply(current)
	if patched.Version != current.Version {
		t.Fatalf("patch version should be ignored: %d", patched.Version)
	}
}

func TestZonesETagIncludesTheCacheSchema(t *testing.T) {
	if got := ZonesETag(nil); got != `W/"zones-v2-empty"` {
		t.Fatalf("empty zones ETag = %q", got)
	}
	got := ZonesETag([]Zone{{ID: "zone-1", Version: 1}})
	if !strings.HasPrefix(got, `W/"zones-v2-`) {
		t.Fatalf("zones ETag does not include the cache schema: %q", got)
	}
}

func TestDefaultSafetyCap(t *testing.T) {
	cap := DefaultSafetyCap()
	if !cap.Enabled || cap.LocationIntervalSeconds != 30 || cap.SyncIntervalSeconds != 60 {
		t.Fatalf("unexpected defaults: %#v", cap)
	}
}

func TestTelemetryPolicyFieldsJSON(t *testing.T) {
	source := "zone_boost"
	locationInterval := 10
	syncInterval := 30
	scheduleID := "schedule-1"
	zoneID := "zone-1"
	insideAllowedArea := true
	allowedAreaState := AllowedAreaStateInside
	safetyCapApplied := false
	overrideUntil := time.Date(2026, 11, 26, 14, 15, 0, 0, time.UTC)
	nextChange := time.Date(2026, 11, 26, 14, 30, 0, 0, time.UTC)
	reason := "schedule_end"
	capabilities := []string{"schedules", "zones_v2", "manual_override"}
	telemetry := Telemetry{
		RecordedAt:                       time.Date(2026, 11, 26, 14, 0, 0, 0, time.UTC),
		EffectivePolicySource:            &source,
		EffectiveLocationIntervalSeconds: &locationInterval,
		EffectiveSyncIntervalSeconds:     &syncInterval,
		ActiveScheduleID:                 &scheduleID,
		ActiveZoneID:                     &zoneID,
		InsideAllowedArea:                &insideAllowedArea,
		AllowedAreaState:                 &allowedAreaState,
		SafetyCapApplied:                 &safetyCapApplied,
		ManualOverrideUntil:              &overrideUntil,
		NextPolicyChangeAt:               &nextChange,
		NextPolicyChangeReason:           &reason,
		PolicyCapabilities:               capabilities,
	}
	payload, err := json.Marshal(telemetry)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		"effective_policy_source",
		"effective_location_interval_seconds",
		"effective_sync_interval_seconds",
		"active_schedule_id",
		"active_zone_id",
		"inside_allowed_area",
		"allowed_area_state",
		"safety_cap_applied",
		"manual_override_until",
		"next_policy_change_at",
		"next_policy_change_reason",
		"policy_capabilities",
	} {
		if _, ok := fields[key]; !ok {
			t.Errorf("telemetry JSON is missing %q: %s", key, payload)
		}
	}
	var decoded Telemetry
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.EffectivePolicySource == nil || *decoded.EffectivePolicySource != source ||
		decoded.EffectiveLocationIntervalSeconds == nil || *decoded.EffectiveLocationIntervalSeconds != locationInterval ||
		decoded.EffectiveSyncIntervalSeconds == nil || *decoded.EffectiveSyncIntervalSeconds != syncInterval ||
		decoded.ActiveScheduleID == nil || *decoded.ActiveScheduleID != scheduleID ||
		decoded.ActiveZoneID == nil || *decoded.ActiveZoneID != zoneID ||
		decoded.InsideAllowedArea == nil || *decoded.InsideAllowedArea != insideAllowedArea ||
		decoded.AllowedAreaState == nil || *decoded.AllowedAreaState != allowedAreaState ||
		decoded.SafetyCapApplied == nil || *decoded.SafetyCapApplied != safetyCapApplied ||
		decoded.ManualOverrideUntil == nil || !decoded.ManualOverrideUntil.Equal(overrideUntil) ||
		decoded.NextPolicyChangeAt == nil || !decoded.NextPolicyChangeAt.Equal(nextChange) ||
		decoded.NextPolicyChangeReason == nil || *decoded.NextPolicyChangeReason != reason {
		t.Fatalf("policy fields did not round trip: %#v", decoded)
	}
	if len(decoded.PolicyCapabilities) != len(capabilities) {
		t.Fatalf("policy capabilities = %#v, want %#v", decoded.PolicyCapabilities, capabilities)
	}
	for index, capability := range capabilities {
		if decoded.PolicyCapabilities[index] != capability {
			t.Fatalf("policy capabilities = %#v, want %#v", decoded.PolicyCapabilities, capabilities)
		}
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
