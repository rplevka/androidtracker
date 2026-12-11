package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/roman/kidstracker/internal/domain"
)

func TestPostgresUserAndSessionRoundTrip(t *testing.T) {
	connectionString := os.Getenv("DATABASE_URL")
	if connectionString == "" {
		t.Skip("DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	repository, err := Open(ctx, connectionString)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()
	if err := repository.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	username := fmt.Sprintf("integration-%d", time.Now().UnixNano())
	id := fmt.Sprintf("user-%d", time.Now().UnixNano())
	defer func() { _, _ = repository.pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", id) }()

	user, err := repository.CreateUser(ctx, id, username, "Integration User", "pbkdf2-sha256$600000$c2FsdA$aGFzaA", domain.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	if user.Username != username || user.Role != domain.RoleUser {
		t.Fatalf("unexpected created user: %#v", user)
	}
	if _, err := repository.CreateUser(ctx, id+"-dup", username, "Duplicate", "hash", domain.RoleUser); err != ErrDuplicate {
		t.Fatalf("duplicate username error = %v, want %v", err, ErrDuplicate)
	}
	loaded, err := repository.UserByUsername(ctx, username)
	if err != nil || loaded.ID != id || loaded.PasswordHash == "" {
		t.Fatalf("user lookup: user=%#v err=%v", loaded, err)
	}
	users, err := repository.ListUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range users {
		if item.ID == id {
			found = true
		}
	}
	if !found {
		t.Fatal("created user was not listed")
	}
	if err := repository.MarkUserLogin(ctx, id); err != nil {
		t.Fatal(err)
	}

	sessionHash := sha256.Sum256([]byte("session-" + id))
	expiresAt := time.Now().UTC().Add(time.Hour)
	if err := repository.CreateSession(ctx, sessionHash[:], &id, domain.RoleUser, "test", expiresAt); err != nil {
		t.Fatal(err)
	}
	session, err := repository.SessionByToken(ctx, sessionHash[:])
	if err != nil || session.UserID == nil || *session.UserID != id || session.Username != username || session.Role != domain.RoleUser {
		t.Fatalf("session lookup: session=%#v err=%v", session, err)
	}
	if err := repository.DeleteSession(ctx, sessionHash[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.SessionByToken(ctx, sessionHash[:]); err != ErrNotFound {
		t.Fatalf("deleted session error = %v, want %v", err, ErrNotFound)
	}

	expiredHash := sha256.Sum256([]byte("expired-" + id))
	if err := repository.CreateSession(ctx, expiredHash[:], &id, domain.RoleUser, "test", time.Now().UTC().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.SessionByToken(ctx, expiredHash[:]); err != ErrNotFound {
		t.Fatalf("expired session error = %v, want %v", err, ErrNotFound)
	}
}

func TestPostgresPostGISRoundTrip(t *testing.T) {
	connectionString := os.Getenv("DATABASE_URL")
	if connectionString == "" {
		t.Skip("DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	repository, err := Open(ctx, connectionString)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()
	if err := repository.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	postgres := repository
	id := fmt.Sprintf("integration-%d", time.Now().UnixNano())
	defer func() { _, _ = postgres.pool.Exec(context.Background(), "DELETE FROM devices WHERE id = $1", id) }()
	config := domain.DefaultConfig()
	codeSum := sha256.Sum256([]byte("enrollment-" + id))
	tokenSum := sha256.Sum256([]byte("token-" + id))
	codeHash, tokenHash := hex.EncodeToString(codeSum[:]), hex.EncodeToString(tokenSum[:])
	device, err := repository.CreateDevice(ctx, id, "Integration test", codeHash, config)
	if err != nil {
		t.Fatal(err)
	}
	if !device.Config.Enabled || device.Config.Version != 1 {
		t.Fatalf("unexpected initial device config: %#v", device.Config)
	}
	device, err = repository.Enroll(ctx, codeHash, tokenHash)
	if err != nil || !device.Activated {
		t.Fatalf("enroll: device=%#v err=%v", device, err)
	}
	if _, err := repository.DeviceByToken(ctx, tokenHash); err != nil {
		t.Fatalf("device token lookup: %v", err)
	}
	batteryHeartbeat, chargingHeartbeat := 72, false
	if err := repository.RecordHeartbeat(ctx, id, &batteryHeartbeat, &chargingHeartbeat); err != nil {
		t.Fatal(err)
	}
	clientConfigVersion := device.Config.Version
	applied, err := repository.AcknowledgeConfig(ctx, id, clientConfigVersion)
	if err != nil || !applied {
		t.Fatalf("ack initial config: applied=%v err=%v", applied, err)
	}
	telemetryRecordedAt := time.Now().UTC().Truncate(time.Microsecond)
	telemetryBattery, telemetryQueue := 72, 2
	telemetryTemp, telemetryWake := 29.5, 12
	telemetrySync := int64(150)
	screenOn, deviceLocked, deviceIdle, powerSave, gpsEnabled := false, true, true, false, true
	standbyBucket, networkType := "rare", "wifi"
	policySource, activeScheduleID, activeZoneID := "schedule", "schedule-1", "zone-1"
	effectiveLocation, effectiveSync := 10, 30
	insideAllowedArea, safetyCapApplied := true, false
	allowedAreaState := domain.AllowedAreaStateInside
	manualOverrideUntil := telemetryRecordedAt.Add(15 * time.Minute)
	nextPolicyChangeAt := telemetryRecordedAt.Add(30 * time.Minute)
	nextPolicyChangeReason := "schedule_end"
	policyCapabilities := []string{"schedules", "zones_v2", "manual_override"}
	if err := repository.RecordTelemetry(ctx, id, domain.Telemetry{
		RecordedAt: telemetryRecordedAt, BatteryPercent: &telemetryBattery, Charging: &chargingHeartbeat,
		ScreenOn: &screenOn, DeviceLocked: &deviceLocked, DeviceIdle: &deviceIdle,
		PowerSaveMode: &powerSave, StandbyBucket: &standbyBucket, NetworkType: &networkType,
		GPSEnabled: &gpsEnabled, BatteryTemperatureC: &telemetryTemp, WakeDelaySeconds: &telemetryWake,
		SyncDurationMS: &telemetrySync, QueueSize: &telemetryQueue, ConfigVersion: &clientConfigVersion,
		EffectivePolicySource: &policySource, EffectiveLocationIntervalSeconds: &effectiveLocation,
		EffectiveSyncIntervalSeconds: &effectiveSync, ActiveScheduleID: &activeScheduleID,
		ActiveZoneID: &activeZoneID, InsideAllowedArea: &insideAllowedArea,
		AllowedAreaState: &allowedAreaState,
		SafetyCapApplied: &safetyCapApplied, ManualOverrideUntil: &manualOverrideUntil,
		NextPolicyChangeAt: &nextPolicyChangeAt, NextPolicyChangeReason: &nextPolicyChangeReason,
		PolicyCapabilities: policyCapabilities,
	}); err != nil {
		t.Fatal(err)
	}
	telemetryHistory, err := repository.TelemetryHistory(ctx, id,
		telemetryRecordedAt.Add(-time.Minute), telemetryRecordedAt.Add(time.Minute), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(telemetryHistory) != 1 || telemetryHistory[0].ScreenOn == nil || *telemetryHistory[0].ScreenOn ||
		telemetryHistory[0].WakeDelaySeconds == nil || *telemetryHistory[0].WakeDelaySeconds != telemetryWake {
		t.Fatalf("telemetry round trip failed: %#v", telemetryHistory)
	}
	gotTelemetry := telemetryHistory[0]
	if gotTelemetry.EffectivePolicySource == nil || *gotTelemetry.EffectivePolicySource != policySource ||
		gotTelemetry.EffectiveLocationIntervalSeconds == nil || *gotTelemetry.EffectiveLocationIntervalSeconds != effectiveLocation ||
		gotTelemetry.EffectiveSyncIntervalSeconds == nil || *gotTelemetry.EffectiveSyncIntervalSeconds != effectiveSync ||
		gotTelemetry.ActiveScheduleID == nil || *gotTelemetry.ActiveScheduleID != activeScheduleID ||
		gotTelemetry.ActiveZoneID == nil || *gotTelemetry.ActiveZoneID != activeZoneID ||
		gotTelemetry.InsideAllowedArea == nil || *gotTelemetry.InsideAllowedArea != insideAllowedArea ||
		gotTelemetry.AllowedAreaState == nil || *gotTelemetry.AllowedAreaState != allowedAreaState ||
		gotTelemetry.SafetyCapApplied == nil || *gotTelemetry.SafetyCapApplied != safetyCapApplied ||
		gotTelemetry.ManualOverrideUntil == nil || !gotTelemetry.ManualOverrideUntil.Equal(manualOverrideUntil) ||
		gotTelemetry.NextPolicyChangeAt == nil || !gotTelemetry.NextPolicyChangeAt.Equal(nextPolicyChangeAt) ||
		gotTelemetry.NextPolicyChangeReason == nil || *gotTelemetry.NextPolicyChangeReason != nextPolicyChangeReason ||
		len(gotTelemetry.PolicyCapabilities) != len(policyCapabilities) {
		t.Fatalf("telemetry policy round trip failed: %#v", gotTelemetry)
	}
	for index, capability := range policyCapabilities {
		if gotTelemetry.PolicyCapabilities[index] != capability {
			t.Fatalf("telemetry policy capabilities = %#v, want %#v", gotTelemetry.PolicyCapabilities, policyCapabilities)
		}
	}

	point := domain.Location{ID: "fix-1", Latitude: 51.5, Longitude: -0.12,
		AccuracyM: 9, RecordedAt: time.Now().UTC()}
	battery := 73
	charging := false
	gpsFixDuration := int64(2300)
	locationSource := "network"
	point.BatteryPercent = &battery
	point.Charging = &charging
	point.ScreenOn = &screenOn
	point.DeviceLocked = &deviceLocked
	point.DeviceIdle = &deviceIdle
	point.PowerSaveMode = &powerSave
	point.StandbyBucket = &standbyBucket
	point.NetworkType = &networkType
	point.GPSFixDurationMS = &gpsFixDuration
	point.LocationSource = &locationSource
	if _, err := repository.RecordLocations(ctx, id, []domain.Location{point, point}); err != nil {
		t.Fatal(err)
	}
	history, err := repository.LocationHistory(ctx, id, point.RecordedAt.Add(-time.Minute), point.RecordedAt.Add(time.Minute), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 || history[0].ID != point.ID || history[0].BatteryPercent == nil || *history[0].BatteryPercent != battery ||
		history[0].GPSFixDurationMS == nil || *history[0].GPSFixDurationMS != gpsFixDuration ||
		history[0].LocationSource == nil || *history[0].LocationSource != locationSource ||
		history[0].ScreenOn == nil || *history[0].ScreenOn {
		t.Fatalf("expected duplicate retry to persist one point with telemetry, got %#v", history)
	}
	devices, err := repository.ListDevices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range devices {
		if item.ID == id {
			found = item.CurrentLocation != nil && item.CurrentLocation.Latitude == point.Latitude &&
				item.CurrentLocation.BatteryPercent != nil && *item.CurrentLocation.BatteryPercent == battery &&
				item.CurrentLocation.Charging != nil && !*item.CurrentLocation.Charging &&
				item.CurrentLocation.LocationSource != nil && *item.CurrentLocation.LocationSource == locationSource &&
				item.BatteryPercent != nil && *item.BatteryPercent == batteryHeartbeat &&
				item.AppliedConfig != nil && item.AppliedConfig.Version == clientConfigVersion && item.AppliedAt != nil
		}
	}
	if !found {
		t.Fatal("current location not returned for device")
	}
	config.Enabled = false
	updated, err := repository.UpdateConfig(ctx, id, config)
	if err != nil || updated.Config.Enabled || updated.Config.Version != 2 {
		t.Fatalf("update config: device=%#v err=%v", updated, err)
	}
	loaded, err := repository.GetConfig(ctx, id)
	if err != nil || loaded.Enabled || loaded.Version != 2 {
		t.Fatalf("get config: config=%#v err=%v", loaded, err)
	}
	if applied, err := repository.AcknowledgeConfig(ctx, id, clientConfigVersion); err != nil || applied {
		t.Fatalf("stale config acknowledgement should stay pending: applied=%v err=%v", applied, err)
	}
	devices, err = repository.ListDevices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range devices {
		if item.ID == id && (item.AppliedConfig == nil || item.AppliedConfig.Version != 1 || item.Config.Version != 2) {
			t.Fatalf("stale client config should remain pending: desired=%#v applied=%#v", item.Config, item.AppliedConfig)
		}
	}
	clientConfigVersion = 2
	if applied, err := repository.AcknowledgeConfig(ctx, id, clientConfigVersion); err != nil || !applied {
		t.Fatalf("current config acknowledgement: applied=%v err=%v", applied, err)
	}
	settings := domain.DefaultMQTTSettings()
	settings.Enabled = true
	settings.Host = "mqtt.test"
	settings.Port = 1884
	settings.Username = "ha"
	settings.DiscoveryPrefix = "ha"
	settings.BaseTopic = "kidstracker-test"
	if err := repository.SaveMQTTSettings(ctx, settings, []byte("encrypted-password")); err != nil {
		t.Fatal(err)
	}
	loadedSettings, err := repository.GetMQTTSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if loadedSettings.Settings.Host != "mqtt.test" || loadedSettings.Settings.Port != 1884 ||
		loadedSettings.Settings.DiscoveryPrefix != "ha" || string(loadedSettings.PasswordCiphertext) != "encrypted-password" {
		t.Fatalf("MQTT settings round trip failed: %#v", loadedSettings)
	}
	if err := repository.RevokeDevice(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.DeviceByToken(ctx, tokenHash); err != ErrNotFound {
		t.Fatalf("revoked token should no longer authenticate, got %v", err)
	}
	if err := repository.DeleteDevice(ctx, id); err != nil {
		t.Fatal(err)
	}
	var devicesRemaining, locationsRemaining int
	if err := postgres.pool.QueryRow(ctx, `SELECT count(*) FROM devices WHERE id = $1`, id).Scan(&devicesRemaining); err != nil {
		t.Fatal(err)
	}
	if err := postgres.pool.QueryRow(ctx, `SELECT count(*) FROM locations WHERE device_id = $1`, id).Scan(&locationsRemaining); err != nil {
		t.Fatal(err)
	}
	if devicesRemaining != 0 || locationsRemaining != 0 {
		t.Fatalf("device delete did not cascade: devices=%d locations=%d", devicesRemaining, locationsRemaining)
	}
}

func TestPostgresZonePolicyRoundTrip(t *testing.T) {
	connectionString := os.Getenv("DATABASE_URL")
	if connectionString == "" {
		t.Skip("DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	repository, err := Open(ctx, connectionString)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()
	if err := repository.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	deviceID := fmt.Sprintf("policy-device-%d", time.Now().UnixNano())
	config := domain.DefaultConfig()
	codeSum := sha256.Sum256([]byte("policy-enrollment-" + deviceID))
	tokenSum := sha256.Sum256([]byte("policy-token-" + deviceID))
	codeHash, tokenHash := hex.EncodeToString(codeSum[:]), hex.EncodeToString(tokenSum[:])
	if _, err := repository.CreateDevice(ctx, deviceID, "Policy test", codeHash, config); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Enroll(ctx, codeHash, tokenHash); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = repository.DeleteDevice(context.Background(), deviceID) }()

	zoneID := fmt.Sprintf("policy-zone-%d", time.Now().UnixNano())
	zoneName := fmt.Sprintf("Policy zone %d", time.Now().UnixNano())
	geometry := json.RawMessage(`{"type":"Polygon","coordinates":[[[-0.13,51.49],[-0.11,51.49],[-0.11,51.51],[-0.13,51.51],[-0.13,51.49]]]}`)
	priority, cooldown := 20, 300
	hysteresis, dwell := 0.0, 0
	allowedArea := true
	steadyLocation, steadySync := 5, 10
	steadyState := domain.ZoneSteadyState{Mode: "custom", LocationIntervalSeconds: &steadyLocation, SyncIntervalSeconds: &steadySync}
	onEnter := domain.ZoneBoost{Enabled: true, Seconds: 600, LocationIntervalSeconds: 10, SyncIntervalSeconds: 30}
	onExit := domain.ZoneBoost{Enabled: true, Seconds: 900, LocationIntervalSeconds: 15, SyncIntervalSeconds: 45}
	zone, err := repository.CreateZone(ctx, zoneID, domain.ZoneInput{
		Name: zoneName, Kind: domain.ZoneKindSchool, Color: "#e67e22", Geometry: geometry,
		HysteresisM: &hysteresis, DwellSeconds: &dwell,
		DeviceIDs: []string{deviceID}, Priority: &priority, AllowedArea: &allowedArea,
		SteadyState: &steadyState, OnEnter: &onEnter, OnExit: &onExit, CooldownSeconds: &cooldown,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = repository.DeleteZone(context.Background(), zoneID) }()

	assertPolicy := func(t *testing.T, item domain.Zone) {
		t.Helper()
		if item.Priority != priority || !item.AllowedArea || item.CooldownSeconds != cooldown {
			t.Fatalf("zone policy: %#v", item)
		}
		if item.SteadyState.Mode != steadyState.Mode ||
			item.SteadyState.LocationIntervalSeconds == nil || *item.SteadyState.LocationIntervalSeconds != steadyLocation ||
			item.SteadyState.SyncIntervalSeconds == nil || *item.SteadyState.SyncIntervalSeconds != steadySync {
			t.Fatalf("zone steady state: %#v", item.SteadyState)
		}
		if item.OnEnter != onEnter || item.OnExit != onExit {
			t.Fatalf("zone boosts: enter=%#v exit=%#v", item.OnEnter, item.OnExit)
		}
	}
	assertPolicy(t, zone)
	loaded, err := repository.GetZone(ctx, zoneID)
	if err != nil {
		t.Fatal(err)
	}
	assertPolicy(t, loaded)
	deviceZones, err := repository.ListDeviceZones(ctx, deviceID, true)
	if err != nil || len(deviceZones) != 1 {
		t.Fatalf("device zones: %#v err=%v", deviceZones, err)
	}
	assertPolicy(t, deviceZones[0])
	devices, err := repository.ListDevices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	foundDevice := false
	for _, device := range devices {
		if device.ID != deviceID {
			continue
		}
		foundDevice = true
		if len(device.Zones) != 1 {
			t.Fatalf("hydrated device zones: %#v", device.Zones)
		}
		assertPolicy(t, device.Zones[0])
	}
	if !foundDevice {
		t.Fatal("policy device was not listed")
	}
	etagBefore := domain.ZonesETag(deviceZones)

	inside := domain.Location{ID: "policy-inside-" + deviceID, Latitude: 51.5, Longitude: -0.12,
		AccuracyM: 5, RecordedAt: time.Now().UTC()}
	state, err := repository.RecordLocations(ctx, deviceID, []domain.Location{inside})
	if err != nil {
		t.Fatal(err)
	}
	if state == nil || len(state.Zones) != 1 || state.Zones[0].Priority != priority {
		t.Fatalf("zone state priority: %#v", state)
	}

	updatedPriority, updatedAllowedArea := 35, false
	updated, affected, err := repository.UpdateZone(ctx, zoneID, domain.ZonePatch{
		Priority: &updatedPriority, AllowedArea: &updatedAllowedArea,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(affected) != 1 || affected[0] != deviceID {
		t.Fatalf("affected devices: %v", affected)
	}
	if updated.Version <= zone.Version {
		t.Fatalf("zone version did not increase: before=%d after=%d", zone.Version, updated.Version)
	}
	if updated.Priority != updatedPriority || updated.AllowedArea {
		t.Fatalf("updated policy: %#v", updated)
	}
	if updated.SteadyState.Mode != steadyState.Mode ||
		updated.SteadyState.LocationIntervalSeconds == nil || *updated.SteadyState.LocationIntervalSeconds != steadyLocation ||
		updated.SteadyState.SyncIntervalSeconds == nil || *updated.SteadyState.SyncIntervalSeconds != steadySync ||
		updated.OnEnter != onEnter || updated.OnExit != onExit || updated.CooldownSeconds != cooldown {
		t.Fatalf("unrelated policy fields changed: %#v", updated)
	}
	deviceZones, err = repository.ListDeviceZones(ctx, deviceID, true)
	if err != nil {
		t.Fatal(err)
	}
	if domain.ZonesETag(deviceZones) == etagBefore {
		t.Fatal("zones etag did not change after priority update")
	}

	legacyID := fmt.Sprintf("legacy-zone-%d", time.Now().UnixNano())
	legacyName := fmt.Sprintf("Legacy zone %d", time.Now().UnixNano())
	if _, err := repository.pool.Exec(ctx, `
		INSERT INTO zones (id, name, geom, device_geom)
		VALUES ($1, $2,
			ST_Multi(ST_GeomFromText('POLYGON((0 0,0 1,1 1,1 0,0 0))', 4326))::geography,
			ST_Multi(ST_GeomFromText('POLYGON((0 0,0 1,1 1,1 0,0 0))', 4326))::geography)`,
		legacyID, legacyName); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = repository.DeleteZone(context.Background(), legacyID) }()
	legacy, err := repository.GetZone(ctx, legacyID)
	if err != nil {
		t.Fatal(err)
	}
	if legacy.Priority != 0 || legacy.AllowedArea || legacy.SteadyState.Mode != "inherit" ||
		legacy.CooldownSeconds != 300 || legacy.OnEnter.Enabled || legacy.OnExit.Enabled {
		t.Fatalf("legacy zone defaults: %#v", legacy)
	}
	if legacy.OnEnter.Seconds != 600 || legacy.OnEnter.LocationIntervalSeconds != 10 ||
		legacy.OnEnter.SyncIntervalSeconds != 30 || legacy.OnExit.Seconds != 600 ||
		legacy.OnExit.LocationIntervalSeconds != 10 || legacy.OnExit.SyncIntervalSeconds != 30 {
		t.Fatalf("legacy zone boost defaults: enter=%#v exit=%#v", legacy.OnEnter, legacy.OnExit)
	}
}

func TestPostgresZonesAndLocationEvaluation(t *testing.T) {
	connectionString := os.Getenv("DATABASE_URL")
	if connectionString == "" {
		t.Skip("DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	repository, err := Open(ctx, connectionString)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()
	if err := repository.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	deviceID := fmt.Sprintf("zone-device-%d", time.Now().UnixNano())
	config := domain.DefaultConfig()
	codeSum := sha256.Sum256([]byte("zone-enrollment-" + deviceID))
	tokenSum := sha256.Sum256([]byte("zone-token-" + deviceID))
	codeHash, tokenHash := hex.EncodeToString(codeSum[:]), hex.EncodeToString(tokenSum[:])
	if _, err := repository.CreateDevice(ctx, deviceID, "Zone test", codeHash, config); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Enroll(ctx, codeHash, tokenHash); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = repository.DeleteDevice(context.Background(), deviceID) }()

	zoneName := fmt.Sprintf("Zone test %d", time.Now().UnixNano())
	geometry := json.RawMessage(`{"type":"Polygon","coordinates":[[[-0.13,51.49],[-0.11,51.49],[-0.11,51.51],[-0.13,51.51],[-0.13,51.49]]]}`)
	hysteresis, dwell := 0.0, 0
	zone, err := repository.CreateZone(ctx, "zone-"+deviceID, domain.ZoneInput{
		Name: zoneName, Kind: domain.ZoneKindSchool, Color: "#e67e22",
		HysteresisM: &hysteresis, DwellSeconds: &dwell, Geometry: geometry,
		DeviceIDs: []string{deviceID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if zone.Name != zoneName || len(zone.DeviceIDs) != 1 || zone.DeviceIDs[0] != deviceID {
		t.Fatalf("unexpected created zone: %#v", zone)
	}
	deviceZones, err := repository.ListDeviceZones(ctx, deviceID, true)
	if err != nil || len(deviceZones) != 1 || len(deviceZones[0].Geometry) == 0 {
		t.Fatalf("device zones: %#v err=%v", deviceZones, err)
	}
	etagBefore := domain.ZonesETag(deviceZones)

	inside := domain.Location{ID: "inside-" + deviceID, Latitude: 51.5, Longitude: -0.12,
		AccuracyM: 5, RecordedAt: time.Now().UTC()}
	insideState, err := repository.RecordLocations(ctx, deviceID, []domain.Location{inside})
	if err != nil {
		t.Fatal(err)
	}
	if insideState == nil || insideState.State != "inside" || insideState.Zone != zoneName || len(insideState.ZoneIDs) != 1 {
		t.Fatalf("inside state: %#v", insideState)
	}

	outside := domain.Location{ID: "outside-" + deviceID, Latitude: 51.6, Longitude: -0.12,
		AccuracyM: 5, RecordedAt: time.Now().UTC().Add(time.Second)}
	outsideState, err := repository.RecordLocations(ctx, deviceID, []domain.Location{outside})
	if err != nil {
		t.Fatal(err)
	}
	if outsideState == nil || outsideState.State != "outside" || outsideState.Event != "exit" {
		t.Fatalf("outside state: %#v", outsideState)
	}
	events, err := repository.ZoneEventsHistory(ctx, deviceID, time.Now().Add(-time.Minute), time.Now().Add(time.Minute), 10)
	if err != nil || len(events) != 1 || events[0].Event != "exit" || events[0].ZoneID != zone.ID {
		t.Fatalf("zone events: %#v err=%v", events, err)
	}

	renamed := zoneName + " renamed"
	updated, affected, err := repository.UpdateZone(ctx, zone.ID, domain.ZonePatch{Name: &renamed})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != renamed || updated.Version <= zone.Version || len(affected) != 1 || affected[0] != deviceID {
		t.Fatalf("updated zone: %#v affected=%v", updated, affected)
	}
	previousVersion := updated.Version
	newGeometry := json.RawMessage(`{"type":"Polygon","coordinates":[[[-0.14,51.48],[-0.10,51.48],[-0.10,51.52],[-0.14,51.52],[-0.14,51.48]]]}`)
	updated, affected, err = repository.UpdateZone(ctx, zone.ID, domain.ZonePatch{Geometry: newGeometry})
	if err != nil || len(updated.Geometry) == 0 || updated.Version <= previousVersion || len(affected) != 1 {
		t.Fatalf("updated zone geometry: %#v affected=%v err=%v", updated, affected, err)
	}
	deviceZones, err = repository.ListDeviceZones(ctx, deviceID, true)
	if err != nil {
		t.Fatal(err)
	}
	if domain.ZonesETag(deviceZones) == etagBefore {
		t.Fatal("zones etag did not change after renaming a zone")
	}
	newETag := domain.ZonesETag(deviceZones)
	if err := repository.AcknowledgeZones(ctx, deviceID, newETag); err != nil {
		t.Fatal(err)
	}
	devices, err := repository.ListDevices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, device := range devices {
		if device.ID == deviceID {
			found = true
			if device.AppliedZonesETag == nil || *device.AppliedZonesETag != newETag {
				t.Fatalf("applied zones etag: %#v", device.AppliedZonesETag)
			}
		}
	}
	if !found {
		t.Fatal("device missing after zone update")
	}
	allZones, err := repository.ListZones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, item := range allZones {
		if item.ID == zone.ID && item.Name == renamed && len(item.Geometry) > 0 {
			found = true
		}
	}
	if !found {
		t.Fatal("updated zone missing from list")
	}
	removedDevices, err := repository.DeleteZone(ctx, zone.ID)
	if err != nil || len(removedDevices) != 1 || removedDevices[0] != deviceID {
		t.Fatalf("delete zone: devices=%v err=%v", removedDevices, err)
	}
}

func TestPostgresScheduleRoundTrip(t *testing.T) {
	connectionString := os.Getenv("DATABASE_URL")
	if connectionString == "" {
		t.Skip("DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	repository, err := Open(ctx, connectionString)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()
	if err := repository.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	deviceID := fmt.Sprintf("schedule-device-%d", time.Now().UnixNano())
	codeSum := sha256.Sum256([]byte("schedule-enrollment-" + deviceID))
	codeHash := hex.EncodeToString(codeSum[:])
	if _, err := repository.CreateDevice(ctx, deviceID, "Schedule test", codeHash, domain.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = repository.DeleteDevice(context.Background(), deviceID) }()

	assertConfigVersion := func(t *testing.T, want int64) {
		t.Helper()
		config, err := repository.GetConfig(ctx, deviceID)
		if err != nil {
			t.Fatal(err)
		}
		if config.Version != want {
			t.Fatalf("config version = %d, want %d", config.Version, want)
		}
	}
	assertConfigVersion(t, 1)

	scheduleID := fmt.Sprintf("schedule-%d", time.Now().UnixNano())
	input := domain.ScheduleInput{
		Name: "School pickup", Enabled: true, Days: []int{1, 2, 3, 4, 5},
		Start: "14:45", End: "15:30", Priority: 10,
		LocationIntervalSeconds: 10, SyncIntervalSeconds: 30,
	}
	schedule, err := repository.CreateSchedule(ctx, scheduleID, deviceID, input)
	if err != nil {
		t.Fatal(err)
	}
	if schedule.ID != scheduleID || schedule.Name != input.Name || !schedule.Enabled ||
		len(schedule.Days) != 5 || schedule.Days[0] != 1 || schedule.Days[4] != 5 ||
		schedule.Start != "14:45" || schedule.End != "15:30" || schedule.Priority != 10 ||
		schedule.LocationIntervalSeconds != 10 || schedule.SyncIntervalSeconds != 30 ||
		schedule.Version != 1 || schedule.CreatedAt.IsZero() || schedule.UpdatedAt.IsZero() {
		t.Fatalf("created schedule: %#v", schedule)
	}
	assertConfigVersion(t, 2)

	schedules, err := repository.ListSchedules(ctx, deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if len(schedules) != 1 || schedules[0].ID != scheduleID || schedules[0].Name != input.Name {
		t.Fatalf("listed schedules: %#v", schedules)
	}

	updatedInput := input
	updatedInput.LocationIntervalSeconds = 15
	updatedInput.SyncIntervalSeconds = 45
	updated, err := repository.UpdateSchedule(ctx, deviceID, scheduleID, updatedInput)
	if err != nil {
		t.Fatal(err)
	}
	if updated.LocationIntervalSeconds != 15 || updated.SyncIntervalSeconds != 45 || updated.Version != 2 {
		t.Fatalf("updated schedule: %#v", updated)
	}
	assertConfigVersion(t, 3)

	if err := repository.DeleteSchedule(ctx, deviceID, scheduleID); err != nil {
		t.Fatal(err)
	}
	assertConfigVersion(t, 4)
	schedules, err = repository.ListSchedules(ctx, deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if len(schedules) != 0 {
		t.Fatalf("schedules after delete: %#v", schedules)
	}

	if err := repository.DeleteSchedule(ctx, deviceID, scheduleID); err != ErrNotFound {
		t.Fatalf("delete missing schedule error = %v, want %v", err, ErrNotFound)
	}
	if _, err := repository.UpdateSchedule(ctx, deviceID, scheduleID, input); err != ErrNotFound {
		t.Fatalf("update missing schedule error = %v, want %v", err, ErrNotFound)
	}
	if _, err := repository.ListSchedules(ctx, deviceID+"-missing"); err != ErrNotFound {
		t.Fatalf("list missing device error = %v, want %v", err, ErrNotFound)
	}
	assertConfigVersion(t, 4)
}

func TestPostgresPolicySettingsRoundTrip(t *testing.T) {
	connectionString := os.Getenv("DATABASE_URL")
	if connectionString == "" {
		t.Skip("DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	repository, err := Open(ctx, connectionString)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()
	if err := repository.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	deviceID := fmt.Sprintf("policy-device-%d", time.Now().UnixNano())
	codeSum := sha256.Sum256([]byte("policy-enrollment-" + deviceID))
	codeHash := hex.EncodeToString(codeSum[:])
	if _, err := repository.CreateDevice(ctx, deviceID, "Policy test", codeHash, domain.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = repository.DeleteDevice(context.Background(), deviceID) }()

	assertConfigVersion := func(t *testing.T, want int64) {
		t.Helper()
		config, err := repository.GetConfig(ctx, deviceID)
		if err != nil {
			t.Fatal(err)
		}
		if config.Version != want {
			t.Fatalf("config version = %d, want %d", config.Version, want)
		}
	}
	assertConfigVersion(t, 1)

	policy, err := repository.GetDevicePolicy(ctx, deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if !policy.SafetyCap.Enabled || policy.SafetyCap.LocationIntervalSeconds != 30 ||
		policy.SafetyCap.SyncIntervalSeconds != 60 {
		t.Fatalf("default safety cap: %#v", policy.SafetyCap)
	}
	if policy.ManualOverride != nil {
		t.Fatalf("default manual override: %#v", policy.ManualOverride)
	}
	if len(policy.Schedules) != 0 {
		t.Fatalf("default schedules: %#v", policy.Schedules)
	}

	cap := domain.SafetyCap{Enabled: true, LocationIntervalSeconds: 45, SyncIntervalSeconds: 90}
	device, err := repository.UpdateSafetyCap(ctx, deviceID, cap)
	if err != nil {
		t.Fatal(err)
	}
	if device.ID != deviceID || device.Config.Version != 2 {
		t.Fatalf("updated device: %#v", device)
	}
	assertConfigVersion(t, 2)
	policy, err = repository.GetDevicePolicy(ctx, deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if policy.SafetyCap != cap {
		t.Fatalf("stored safety cap = %#v, want %#v", policy.SafetyCap, cap)
	}

	until := time.Now().UTC().Add(30 * time.Minute).Truncate(time.Microsecond)
	override := domain.ManualOverride{
		LocationIntervalSeconds: 15,
		SyncIntervalSeconds:     30,
		OverrideUntil:           until,
		CreatedBy:               "admin",
		Source:                  "mqtt",
	}
	device, err = repository.SetOverride(ctx, deviceID, override)
	if err != nil {
		t.Fatal(err)
	}
	if device.ID != deviceID || device.Config.Version != 3 {
		t.Fatalf("device after override: %#v", device)
	}
	assertConfigVersion(t, 3)
	policy, err = repository.GetDevicePolicy(ctx, deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if policy.ManualOverride == nil {
		t.Fatal("active override was not returned")
	}
	if policy.ManualOverride.LocationIntervalSeconds != 15 || policy.ManualOverride.SyncIntervalSeconds != 30 ||
		!policy.ManualOverride.OverrideUntil.Equal(until) || policy.ManualOverride.CreatedBy != "admin" ||
		policy.ManualOverride.Source != "mqtt" || policy.ManualOverride.CreatedAt.IsZero() {
		t.Fatalf("stored override = %#v", policy.ManualOverride)
	}

	if _, err := repository.pool.Exec(ctx, `UPDATE device_overrides SET override_until = now() - interval '1 minute'
		WHERE device_id = $1`, deviceID); err != nil {
		t.Fatal(err)
	}
	policy, err = repository.GetDevicePolicy(ctx, deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if policy.ManualOverride != nil {
		t.Fatalf("expired override was returned as active: %#v", policy.ManualOverride)
	}

	device, err = repository.ClearOverride(ctx, deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if device.ID != deviceID || device.Config.Version != 4 {
		t.Fatalf("device after clearing override: %#v", device)
	}
	assertConfigVersion(t, 4)
	policy, err = repository.GetDevicePolicy(ctx, deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if policy.ManualOverride != nil {
		t.Fatalf("override still present after clear: %#v", policy.ManualOverride)
	}

	zoneID := fmt.Sprintf("policy-state-zone-%d", time.Now().UnixNano())
	zoneName := fmt.Sprintf("Policy state zone %d", time.Now().UnixNano())
	geometry := json.RawMessage(`{"type":"Polygon","coordinates":[[[-0.13,51.49],[-0.11,51.49],[-0.11,51.51],[-0.13,51.51],[-0.13,51.49]]]}`)
	hysteresis, dwell := 0.0, 0
	if _, err := repository.CreateZone(ctx, zoneID, domain.ZoneInput{
		Name: zoneName, Kind: domain.ZoneKindSchool, Color: "#e67e22", Geometry: geometry,
		HysteresisM: &hysteresis, DwellSeconds: &dwell, DeviceIDs: []string{deviceID},
	}); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = repository.DeleteZone(context.Background(), zoneID) }()

	since := time.Now().UTC().Add(-5 * time.Minute).Truncate(time.Microsecond)
	lastEventAt := since.Add(time.Minute)
	if _, err := repository.pool.Exec(ctx, `
		INSERT INTO device_zone_state (device_id, zone_id, state, since, last_event, last_event_at)
		VALUES ($1, $2, 'inside', $3, 'enter', $4)`, deviceID, zoneID, since, lastEventAt); err != nil {
		t.Fatal(err)
	}
	states, err := repository.ListDeviceZoneStates(ctx, deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 1 {
		t.Fatalf("zone states = %#v", states)
	}
	state := states[0]
	if state.ZoneID != zoneID || state.State != "inside" || !state.Since.Equal(since) ||
		state.LastEvent != "enter" || state.LastEventAt == nil || !state.LastEventAt.Equal(lastEventAt) {
		t.Fatalf("zone state = %#v", state)
	}

	if _, err := repository.GetDevicePolicy(ctx, deviceID+"-missing"); err != ErrNotFound {
		t.Fatalf("missing device policy error = %v, want %v", err, ErrNotFound)
	}
	if _, err := repository.ListDeviceZoneStates(ctx, deviceID+"-missing"); err != ErrNotFound {
		t.Fatalf("missing device zone states error = %v, want %v", err, ErrNotFound)
	}
}

func TestPostgresDevicePolicyHydration(t *testing.T) {
	connectionString := os.Getenv("DATABASE_URL")
	if connectionString == "" {
		t.Skip("DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	repository, err := Open(ctx, connectionString)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()
	if err := repository.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	deviceID := fmt.Sprintf("hydration-device-%d", time.Now().UnixNano())
	codeSum := sha256.Sum256([]byte("hydration-enrollment-" + deviceID))
	tokenSum := sha256.Sum256([]byte("hydration-token-" + deviceID))
	codeHash, tokenHash := hex.EncodeToString(codeSum[:]), hex.EncodeToString(tokenSum[:])
	if _, err := repository.CreateDevice(ctx, deviceID, "Hydration test", codeHash, domain.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = repository.DeleteDevice(context.Background(), deviceID) }()
	if _, err := repository.Enroll(ctx, codeHash, tokenHash); err != nil {
		t.Fatal(err)
	}

	scheduleID := fmt.Sprintf("hydration-schedule-%d", time.Now().UnixNano())
	schedule, err := repository.CreateSchedule(ctx, scheduleID, deviceID, domain.ScheduleInput{
		Name: "Morning", Enabled: true, Days: []int{1, 2, 3, 4, 5},
		Start: "07:30", End: "08:15", Priority: 5,
		LocationIntervalSeconds: 10, SyncIntervalSeconds: 30,
	})
	if err != nil {
		t.Fatal(err)
	}

	safetyCap := domain.SafetyCap{Enabled: true, LocationIntervalSeconds: 45, SyncIntervalSeconds: 90}
	if _, err := repository.UpdateSafetyCap(ctx, deviceID, safetyCap); err != nil {
		t.Fatal(err)
	}

	until := time.Now().UTC().Add(30 * time.Minute).Truncate(time.Microsecond)
	override := domain.ManualOverride{
		LocationIntervalSeconds: 15, SyncIntervalSeconds: 25,
		OverrideUntil: until, CreatedBy: "admin", Source: "web",
	}
	if _, err := repository.SetOverride(ctx, deviceID, override); err != nil {
		t.Fatal(err)
	}

	assertHydrated := func(t *testing.T, source string, device domain.Device) {
		t.Helper()
		if device.ID != deviceID {
			t.Fatalf("%s: device id = %q, want %q", source, device.ID, deviceID)
		}
		if len(device.Schedules) != 1 || device.Schedules[0].ID != schedule.ID ||
			device.Schedules[0].Name != schedule.Name || device.Schedules[0].Start != schedule.Start ||
			device.Schedules[0].End != schedule.End {
			t.Fatalf("%s: schedules = %#v, want %#v", source, device.Schedules, schedule)
		}
		if device.SafetyCap != safetyCap {
			t.Fatalf("%s: safety cap = %#v, want %#v", source, device.SafetyCap, safetyCap)
		}
		if device.ManualOverride == nil {
			t.Fatalf("%s: manual override is missing", source)
		}
		if device.ManualOverride.LocationIntervalSeconds != override.LocationIntervalSeconds ||
			device.ManualOverride.SyncIntervalSeconds != override.SyncIntervalSeconds ||
			!device.ManualOverride.OverrideUntil.Equal(until) ||
			device.ManualOverride.CreatedBy != override.CreatedBy ||
			device.ManualOverride.Source != override.Source {
			t.Fatalf("%s: manual override = %#v, want %#v", source, device.ManualOverride, override)
		}
	}
	findDevice := func(devices []domain.Device) *domain.Device {
		for index := range devices {
			if devices[index].ID == deviceID {
				return &devices[index]
			}
		}
		return nil
	}

	device, err := repository.DeviceByToken(ctx, tokenHash)
	if err != nil {
		t.Fatal(err)
	}
	assertHydrated(t, "DeviceByToken", device)

	devices, err := repository.ListDevices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	listed := findDevice(devices)
	if listed == nil {
		t.Fatalf("ListDevices did not return device %q", deviceID)
	}
	assertHydrated(t, "ListDevices", *listed)

	updated, err := repository.UpdateConfig(ctx, deviceID, domain.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	assertHydrated(t, "UpdateConfig", updated)

	if _, err := repository.pool.Exec(ctx, `UPDATE device_overrides SET override_until = now() - interval '1 minute'
		WHERE device_id = $1`, deviceID); err != nil {
		t.Fatal(err)
	}

	device, err = repository.DeviceByToken(ctx, tokenHash)
	if err != nil {
		t.Fatal(err)
	}
	if device.ManualOverride != nil {
		t.Fatalf("DeviceByToken returned an expired override: %#v", device.ManualOverride)
	}
	if len(device.Schedules) != 1 || device.SafetyCap != safetyCap {
		t.Fatalf("DeviceByToken lost non-override policy after expiry: %#v", device)
	}

	devices, err = repository.ListDevices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	listed = findDevice(devices)
	if listed == nil {
		t.Fatalf("ListDevices did not return device %q after override expiry", deviceID)
	}
	if listed.ManualOverride != nil {
		t.Fatalf("ListDevices returned an expired override: %#v", listed.ManualOverride)
	}
}
