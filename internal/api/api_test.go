package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/roman/kidstracker/internal/domain"
	"github.com/roman/kidstracker/internal/store"
)

type fakeRepository struct {
	devices          []domain.Device
	config           domain.Config
	locations        []domain.Location
	lastID           string
	deletedID        string
	battery          *int
	charging         *bool
	appliedVersion   *int64
	appliedZonesETag *string
	telemetry        []domain.Telemetry
	mqttRecord       domain.MQTTRecord
	users            map[string]domain.User
	sessions         map[string]domain.Session
	zones            []domain.Zone
	zoneEvents       []domain.ZoneEvent
	zoneState        *domain.ZoneState
	deletedZoneID    string
	schedules        []domain.Schedule
	safetyCap        domain.SafetyCap
	manualOverride   *domain.ManualOverride
	zonePresences    []domain.ZonePresence
}

func (f *fakeRepository) withPolicy(device domain.Device) domain.Device {
	policy := f.policy()
	device.Schedules = policy.Schedules
	device.SafetyCap = policy.SafetyCap
	device.ManualOverride = policy.ManualOverride
	return device
}

func (f *fakeRepository) Ping(context.Context) error { return nil }
func (f *fakeRepository) CreateDevice(_ context.Context, id, name, _ string, config domain.Config) (domain.Device, error) {
	f.lastID, f.config = id, config
	return f.withPolicy(domain.Device{ID: id, Name: name, Config: config}), nil
}
func (f *fakeRepository) Enroll(_ context.Context, _, _ string) (domain.Device, error) {
	return f.withPolicy(domain.Device{ID: "device-1", Activated: true, Config: f.config}), nil
}
func (f *fakeRepository) DeviceByToken(_ context.Context, token string) (domain.Device, error) {
	if token != digest("device-token") {
		return domain.Device{}, store.ErrNotFound
	}
	zones := f.zones
	return f.withPolicy(domain.Device{ID: "device-1", Zones: zones, ZonesETag: domain.ZonesETag(zones)}), nil
}
func (f *fakeRepository) RecordHeartbeat(_ context.Context, _ string, battery *int, charging *bool) error {
	f.battery, f.charging = battery, charging
	return nil
}
func (f *fakeRepository) AcknowledgeConfig(_ context.Context, _ string, version int64) (bool, error) {
	f.appliedVersion = &version
	return true, nil
}
func (f *fakeRepository) RecordTelemetry(_ context.Context, _ string, telemetry domain.Telemetry) error {
	f.telemetry = append(f.telemetry, telemetry)
	return nil
}
func (f *fakeRepository) RecordLocations(_ context.Context, id string, locations []domain.Location) (*domain.ZoneState, error) {
	f.lastID, f.locations = id, locations
	return f.zoneState, nil
}
func (f *fakeRepository) ListZones(context.Context) ([]domain.Zone, error) {
	return f.zones, nil
}
func (f *fakeRepository) GetZone(_ context.Context, id string) (domain.Zone, error) {
	for _, zone := range f.zones {
		if zone.ID == id {
			return zone, nil
		}
	}
	return domain.Zone{}, store.ErrNotFound
}
func fakeZoneBoostDefaults(boost domain.ZoneBoost) domain.ZoneBoost {
	if boost.Seconds == 0 {
		boost.Seconds = 600
	}
	if boost.LocationIntervalSeconds == 0 {
		boost.LocationIntervalSeconds = 10
	}
	if boost.SyncIntervalSeconds == 0 {
		boost.SyncIntervalSeconds = 30
	}
	return boost
}

func (f *fakeRepository) CreateZone(_ context.Context, id string, input domain.ZoneInput) (domain.Zone, error) {
	zone := domain.Zone{ID: id, Name: input.Name, Kind: input.Kind, Color: input.Color,
		Geometry: input.Geometry, DeviceIDs: input.DeviceIDs,
		SteadyState:     domain.ZoneSteadyState{Mode: "inherit"},
		OnEnter:         fakeZoneBoostDefaults(domain.ZoneBoost{}),
		OnExit:          fakeZoneBoostDefaults(domain.ZoneBoost{}),
		CooldownSeconds: 300}
	if input.HysteresisM != nil {
		zone.HysteresisM = *input.HysteresisM
	}
	if input.DwellSeconds != nil {
		zone.DwellSeconds = *input.DwellSeconds
	}
	if input.Priority != nil {
		zone.Priority = *input.Priority
	}
	if input.AllowedArea != nil {
		zone.AllowedArea = *input.AllowedArea
	}
	if input.SteadyState != nil {
		zone.SteadyState = *input.SteadyState
		if zone.SteadyState.Mode == "" {
			zone.SteadyState.Mode = "inherit"
		}
	}
	if input.OnEnter != nil {
		zone.OnEnter = fakeZoneBoostDefaults(*input.OnEnter)
	}
	if input.OnExit != nil {
		zone.OnExit = fakeZoneBoostDefaults(*input.OnExit)
	}
	if input.CooldownSeconds != nil {
		zone.CooldownSeconds = *input.CooldownSeconds
	}
	f.zones = append(f.zones, zone)
	return zone, nil
}
func (f *fakeRepository) UpdateZone(_ context.Context, id string, patch domain.ZonePatch) (domain.Zone, []string, error) {
	for index, zone := range f.zones {
		if zone.ID != id {
			continue
		}
		if patch.Name != nil {
			zone.Name = *patch.Name
		}
		if patch.Kind != nil {
			zone.Kind = *patch.Kind
		}
		if patch.Color != nil {
			zone.Color = *patch.Color
		}
		if patch.Geometry != nil {
			zone.Geometry = patch.Geometry
		}
		if patch.DeviceIDs != nil {
			zone.DeviceIDs = *patch.DeviceIDs
		}
		if patch.Priority != nil {
			zone.Priority = *patch.Priority
		}
		if patch.AllowedArea != nil {
			zone.AllowedArea = *patch.AllowedArea
		}
		if patch.SteadyState != nil {
			zone.SteadyState = *patch.SteadyState
			if zone.SteadyState.Mode == "" {
				zone.SteadyState.Mode = "inherit"
			}
		}
		if patch.OnEnter != nil {
			zone.OnEnter = fakeZoneBoostDefaults(*patch.OnEnter)
		}
		if patch.OnExit != nil {
			zone.OnExit = fakeZoneBoostDefaults(*patch.OnExit)
		}
		if patch.CooldownSeconds != nil {
			zone.CooldownSeconds = *patch.CooldownSeconds
		}
		f.zones[index] = zone
		return zone, zone.DeviceIDs, nil
	}
	return domain.Zone{}, nil, store.ErrNotFound
}
func (f *fakeRepository) DeleteZone(_ context.Context, id string) ([]string, error) {
	f.deletedZoneID = id
	return nil, nil
}
func (f *fakeRepository) ListSchedules(context.Context, string) ([]domain.Schedule, error) {
	schedules := make([]domain.Schedule, len(f.schedules))
	copy(schedules, f.schedules)
	return schedules, nil
}
func (f *fakeRepository) CreateSchedule(_ context.Context, id, deviceID string, input domain.ScheduleInput) (domain.Schedule, error) {
	now := time.Now().UTC()
	schedule := domain.Schedule{
		ID: id, Name: input.Name, Enabled: input.Enabled, Days: input.Days,
		Start: input.Start, End: input.End, Priority: input.Priority,
		LocationIntervalSeconds: input.LocationIntervalSeconds,
		SyncIntervalSeconds:     input.SyncIntervalSeconds,
		Version:                 1, CreatedAt: now, UpdatedAt: now,
	}
	f.schedules = append(f.schedules, schedule)
	return schedule, nil
}
func (f *fakeRepository) UpdateSchedule(_ context.Context, deviceID, scheduleID string, input domain.ScheduleInput) (domain.Schedule, error) {
	for index, schedule := range f.schedules {
		if schedule.ID != scheduleID {
			continue
		}
		schedule.Name = input.Name
		schedule.Enabled = input.Enabled
		schedule.Days = input.Days
		schedule.Start = input.Start
		schedule.End = input.End
		schedule.Priority = input.Priority
		schedule.LocationIntervalSeconds = input.LocationIntervalSeconds
		schedule.SyncIntervalSeconds = input.SyncIntervalSeconds
		schedule.Version++
		schedule.UpdatedAt = time.Now().UTC()
		f.schedules[index] = schedule
		return schedule, nil
	}
	return domain.Schedule{}, store.ErrNotFound
}
func (f *fakeRepository) DeleteSchedule(_ context.Context, deviceID, scheduleID string) error {
	for index, schedule := range f.schedules {
		if schedule.ID != scheduleID {
			continue
		}
		f.schedules = append(f.schedules[:index], f.schedules[index+1:]...)
		return nil
	}
	return store.ErrNotFound
}
func (f *fakeRepository) policy() domain.DevicePolicy {
	schedules := make([]domain.Schedule, len(f.schedules))
	copy(schedules, f.schedules)
	safetyCap := f.safetyCap
	if safetyCap == (domain.SafetyCap{}) {
		safetyCap = domain.DefaultSafetyCap()
	}
	var override *domain.ManualOverride
	if f.manualOverride != nil && f.manualOverride.ActiveAt(time.Now().UTC()) {
		value := *f.manualOverride
		override = &value
	}
	return domain.DevicePolicy{Schedules: schedules, SafetyCap: safetyCap, ManualOverride: override}
}

func (f *fakeRepository) GetDevicePolicy(context.Context, string) (domain.DevicePolicy, error) {
	return f.policy(), nil
}
func (f *fakeRepository) ListDeviceZoneStates(context.Context, string) ([]domain.ZonePresence, error) {
	states := make([]domain.ZonePresence, len(f.zonePresences))
	copy(states, f.zonePresences)
	return states, nil
}
func (f *fakeRepository) UpdateSafetyCap(_ context.Context, deviceID string, safetyCap domain.SafetyCap) (domain.Device, error) {
	f.safetyCap = safetyCap
	f.config.Version++
	return f.withPolicy(domain.Device{ID: deviceID, Config: f.config}), nil
}
func (f *fakeRepository) SetOverride(_ context.Context, deviceID string, override domain.ManualOverride) (domain.Device, error) {
	value := override
	f.manualOverride = &value
	f.config.Version++
	return f.withPolicy(domain.Device{ID: deviceID, Config: f.config}), nil
}
func (f *fakeRepository) ClearOverride(_ context.Context, deviceID string) (domain.Device, error) {
	f.manualOverride = nil
	f.config.Version++
	return f.withPolicy(domain.Device{ID: deviceID, Config: f.config}), nil
}
func (f *fakeRepository) ListDeviceZones(context.Context, string, bool) ([]domain.Zone, error) {
	return f.zones, nil
}
func (f *fakeRepository) ZoneEventsHistory(context.Context, string, time.Time, time.Time, int) ([]domain.ZoneEvent, error) {
	return f.zoneEvents, nil
}
func (f *fakeRepository) AcknowledgeZones(_ context.Context, _ string, etag string) error {
	f.appliedZonesETag = &etag
	return nil
}
func (f *fakeRepository) GetConfig(context.Context, string) (domain.Config, error) {
	return f.config, nil
}
func (f *fakeRepository) ListDevices(context.Context) ([]domain.Device, error) {
	devices := make([]domain.Device, len(f.devices))
	for index, device := range f.devices {
		devices[index] = f.withPolicy(device)
	}
	return devices, nil
}
func (f *fakeRepository) UpdateConfig(_ context.Context, id string, config domain.Config) (domain.Device, error) {
	config.Version++
	f.config = config
	return f.withPolicy(domain.Device{ID: id, Config: config}), nil
}
func (f *fakeRepository) RevokeDevice(context.Context, string) error { return nil }
func (f *fakeRepository) DeleteDevice(_ context.Context, id string) error {
	f.deletedID = id
	return nil
}
func (f *fakeRepository) LocationHistory(context.Context, string, time.Time, time.Time, int) ([]domain.Location, error) {
	return f.locations, nil
}
func (f *fakeRepository) TelemetryHistory(context.Context, string, time.Time, time.Time, int) ([]domain.Telemetry, error) {
	return f.telemetry, nil
}
func (f *fakeRepository) GetMQTTSettings(context.Context) (domain.MQTTRecord, error) {
	if f.mqttRecord.Settings.Host == "" {
		f.mqttRecord.Settings = domain.DefaultMQTTSettings()
	}
	return f.mqttRecord, nil
}
func (f *fakeRepository) SaveMQTTSettings(_ context.Context, settings domain.MQTTSettings, passwordCiphertext []byte) error {
	f.mqttRecord.Settings = settings
	f.mqttRecord.PasswordCiphertext = passwordCiphertext
	return nil
}
func (f *fakeRepository) CreateUser(_ context.Context, id, username, displayName, passwordHash, role string) (domain.User, error) {
	if f.users == nil {
		f.users = make(map[string]domain.User)
	}
	if _, exists := f.users[username]; exists {
		return domain.User{}, store.ErrDuplicate
	}
	user := domain.User{ID: id, Username: username, DisplayName: displayName,
		PasswordHash: passwordHash, Role: role, CreatedAt: time.Now().UTC()}
	f.users[username] = user
	return user, nil
}
func (f *fakeRepository) UserByUsername(_ context.Context, username string) (domain.User, error) {
	user, exists := f.users[username]
	if !exists {
		return domain.User{}, store.ErrNotFound
	}
	return user, nil
}
func (f *fakeRepository) ListUsers(context.Context) ([]domain.User, error) {
	users := make([]domain.User, 0, len(f.users))
	for _, user := range f.users {
		users = append(users, user)
	}
	return users, nil
}
func (f *fakeRepository) MarkUserLogin(_ context.Context, userID string) error {
	for username, user := range f.users {
		if user.ID == userID {
			now := time.Now().UTC()
			user.LastLoginAt = &now
			f.users[username] = user
			return nil
		}
	}
	return store.ErrNotFound
}
func (f *fakeRepository) CreateSession(_ context.Context, tokenHash []byte, userID *string, role, label string, expiresAt time.Time) error {
	if f.sessions == nil {
		f.sessions = make(map[string]domain.Session)
	}
	f.sessions[string(tokenHash)] = domain.Session{UserID: userID, Role: role, Label: label, ExpiresAt: expiresAt}
	return nil
}
func (f *fakeRepository) SessionByToken(_ context.Context, tokenHash []byte) (domain.Session, error) {
	session, exists := f.sessions[string(tokenHash)]
	if !exists || time.Now().After(session.ExpiresAt) {
		return domain.Session{}, store.ErrNotFound
	}
	if session.UserID != nil {
		for _, user := range f.users {
			if user.ID == *session.UserID {
				session.Username = user.Username
				session.DisplayName = user.DisplayName
				return session, nil
			}
		}
		return domain.Session{}, store.ErrNotFound
	}
	return session, nil
}
func (f *fakeRepository) DeleteSession(_ context.Context, tokenHash []byte) error {
	delete(f.sessions, string(tokenHash))
	return nil
}

type fakeMQTT struct {
	settings  domain.MQTTSettings
	password  string
	status    domain.MQTTStatus
	devices   []string
	locations []domain.Location
	telemetry []domain.Telemetry
	configs   []string
	zones     []domain.ZoneState
	refreshed []string
	removed   []string
}

func (f *fakeMQTT) Configure(settings domain.MQTTSettings, password string) error {
	f.settings, f.password = settings, password
	return nil
}
func (f *fakeMQTT) Status() domain.MQTTStatus { return f.status }
func (f *fakeMQTT) PublishDevice(device domain.Device) {
	f.devices = append(f.devices, device.ID)
}
func (f *fakeMQTT) PublishLocation(_ domain.Device, location domain.Location) {
	f.locations = append(f.locations, location)
}
func (f *fakeMQTT) PublishTelemetry(_ domain.Device, telemetry domain.Telemetry) {
	f.telemetry = append(f.telemetry, telemetry)
}
func (f *fakeMQTT) PublishConfig(device domain.Device) { f.configs = append(f.configs, device.ID) }
func (f *fakeMQTT) PublishZone(_ domain.Device, state domain.ZoneState) {
	f.zones = append(f.zones, state)
}
func (f *fakeMQTT) RefreshDevice(device domain.Device) { f.refreshed = append(f.refreshed, device.ID) }
func (f *fakeMQTT) RemoveDevice(id string)             { f.removed = append(f.removed, id) }

func TestVersionEndpointIsPublic(t *testing.T) {
	server := New(&fakeRepository{}, "admin-secret")
	request := httptest.NewRequest(http.MethodGet, "/api/version", nil)
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"version":`) ||
		!strings.Contains(recorder.Body.String(), `"commit":`) {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestDeviceRoutesRequireBearerToken(t *testing.T) {
	server := New(&fakeRepository{}, "admin-secret")
	for _, route := range []struct{ method, path string }{{http.MethodGet, "/v1/config"}, {http.MethodPost, "/v1/locations/batch"}} {
		t.Run(route.path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			server.ServeHTTP(recorder, httptest.NewRequest(route.method, route.path, strings.NewReader(`{}`)))
			if recorder.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
			}
		})
	}
}

func TestLocationBatchValidatesAndStoresIdempotentIDs(t *testing.T) {
	repo := &fakeRepository{config: domain.DefaultConfig()}
	server := New(repo, "admin-secret")
	body := `{"locations":[{"id":"sample-1","latitude":51.5,"longitude":-0.12,"accuracy_meters":8,"location_source":"gps","recorded_at":"2025-01-01T12:00:00Z"}]}`
	request := httptest.NewRequest(http.MethodPost, "/v1/locations/batch", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer device-token")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if repo.lastID != "device-1" || len(repo.locations) != 1 || repo.locations[0].ID != "sample-1" ||
		repo.locations[0].LocationSource == nil || *repo.locations[0].LocationSource != "gps" {
		t.Fatalf("location was not stored for authenticated device: %#v", repo)
	}
}

func TestGzippedLocationBatchIsDecompressedAndStored(t *testing.T) {
	repo := &fakeRepository{config: domain.DefaultConfig()}
	server := New(repo, "admin-secret")
	body := `{"locations":[{"id":"compressed-1","latitude":51.5,"longitude":-0.12,"accuracy_meters":8,"recorded_at":"2025-01-01T12:00:00Z"}]}`
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/locations/batch", &compressed)
	request.Header.Set("Authorization", "Bearer device-token")
	request.Header.Set("Content-Encoding", "gzip")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusAccepted || len(repo.locations) != 1 || repo.locations[0].ID != "compressed-1" {
		t.Fatalf("status = %d, body = %s, locations = %#v", recorder.Code, recorder.Body.String(), repo.locations)
	}
}

func TestUnsupportedRequestContentEncodingIsRejected(t *testing.T) {
	server := New(&fakeRepository{}, "admin-secret")
	request := httptest.NewRequest(http.MethodPost, "/v1/locations/batch", strings.NewReader(`{}`))
	request.Header.Set("Authorization", "Bearer device-token")
	request.Header.Set("Content-Encoding", "br")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnsupportedMediaType)
	}
}

func TestGzipExpandedBodyIsSizeLimited(t *testing.T) {
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(bytes.Repeat([]byte(" "), (1<<20)+1)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	server := New(&fakeRepository{}, "admin-secret")
	request := httptest.NewRequest(http.MethodPost, "/v1/locations/batch", &compressed)
	request.Header.Set("Authorization", "Bearer device-token")
	request.Header.Set("Content-Encoding", "gzip")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusRequestEntityTooLarge)
	}
}

func TestLocationBatchRejectsInvalidCoordinates(t *testing.T) {
	server := New(&fakeRepository{}, "admin-secret")
	body := `{"locations":[{"id":"bad","latitude":91,"longitude":0,"accuracy_meters":1,"recorded_at":"2025-01-01T12:00:00Z"}]}`
	request := httptest.NewRequest(http.MethodPost, "/v1/locations/batch", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer device-token")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

func TestLocationBatchRejectsInvalidBatteryPercentage(t *testing.T) {
	server := New(&fakeRepository{}, "admin-secret")
	body := `{"locations":[{"id":"bad-battery","latitude":51,"longitude":0,"accuracy_meters":10,"battery_percent":101,"recorded_at":"2025-01-01T12:00:00Z"}]}`
	request := httptest.NewRequest(http.MethodPost, "/v1/locations/batch", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer device-token")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

func TestLocationBatchRejectsInvalidLocationSource(t *testing.T) {
	server := New(&fakeRepository{}, "admin-secret")
	body := `{"locations":[{"id":"bad-source","latitude":51,"longitude":0,"accuracy_meters":10,"location_source":"cell tower","recorded_at":"2025-01-01T12:00:00Z"}]}`
	request := httptest.NewRequest(http.MethodPost, "/v1/locations/batch", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer device-token")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

func TestAdminEndpointRequiresAdminToken(t *testing.T) {
	server := New(&fakeRepository{}, "admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/admin/devices", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

func TestEnrollRejectsInvalidAndAlreadyUsedCodes(t *testing.T) {
	repo := &enrollmentRepository{fakeRepository: fakeRepository{config: domain.DefaultConfig()}}
	server := New(repo, "admin-secret")
	request := httptest.NewRequest(http.MethodPost, "/v1/enroll", strings.NewReader(`{"enrollment_code":"this-code-has-enough-length"}`))
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

type enrollmentRepository struct{ fakeRepository }

func (f *enrollmentRepository) Enroll(context.Context, string, string) (domain.Device, error) {
	return domain.Device{}, store.ErrInvalidEnrollment
}

func TestConfigEndpointReturnsDeviceConfiguration(t *testing.T) {
	config := domain.DefaultConfig()
	repo := &fakeRepository{config: config}
	server := New(repo, "admin-secret")
	request := httptest.NewRequest(http.MethodGet, "/v1/config", nil)
	request.Header.Set("Authorization", "Bearer device-token")
	request.Header.Set("X-Battery-Percent", "73")
	request.Header.Set("X-Charging", "false")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	var got domain.Config
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.LocationIntervalSeconds != config.LocationIntervalSeconds || got.SyncIntervalSeconds != config.SyncIntervalSeconds {
		t.Fatalf("intervals = %d/%d, want %d/%d", got.LocationIntervalSeconds, got.SyncIntervalSeconds,
			config.LocationIntervalSeconds, config.SyncIntervalSeconds)
	}
	if repo.battery == nil || *repo.battery != 73 || repo.charging == nil || *repo.charging {
		t.Fatalf("heartbeat not recorded: battery=%v charging=%v", repo.battery, repo.charging)
	}
}

func TestDeviceCanAcknowledgeCurrentConfiguration(t *testing.T) {
	repo := &fakeRepository{config: domain.DefaultConfig()}
	server := New(repo, "admin-secret")
	request := httptest.NewRequest(http.MethodPost, "/v1/config/ack", strings.NewReader(`{"version":1}`))
	request.Header.Set("Authorization", "Bearer device-token")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"applied":true`) {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestDeviceCanAcknowledgeConfigWithTelemetry(t *testing.T) {
	repo := &fakeRepository{config: domain.DefaultConfig()}
	server := New(repo, "admin-secret")
	recordedAt := time.Now().UTC().Format(time.RFC3339)
	body := `{"version":1,"telemetry":{"recorded_at":"` + recordedAt + `","battery_percent":74,"charging":false,"screen_on":false,"device_locked":true,"device_idle":true,"power_save_mode":false,"standby_bucket":"rare","network_type":"wifi","gps_enabled":true,"battery_temperature_c":29.5,"wake_delay_seconds":7,"sync_duration_ms":120,"queue_size":2,"config_version":1}}`
	request := httptest.NewRequest(http.MethodPost, "/v1/config/ack", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer device-token")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if len(repo.telemetry) != 1 || repo.telemetry[0].BatteryPercent == nil || *repo.telemetry[0].BatteryPercent != 74 ||
		repo.telemetry[0].ScreenOn == nil || *repo.telemetry[0].ScreenOn ||
		repo.telemetry[0].WakeDelaySeconds == nil || *repo.telemetry[0].WakeDelaySeconds != 7 {
		t.Fatalf("telemetry not recorded: %#v", repo.telemetry)
	}
}

func TestTelemetryRejectsInvalidValues(t *testing.T) {
	server := New(&fakeRepository{}, "admin-secret")
	body := `{"version":1,"telemetry":{"recorded_at":"` + time.Now().UTC().Format(time.RFC3339) + `","battery_percent":101}}`
	request := httptest.NewRequest(http.MethodPost, "/v1/config/ack", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer device-token")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

func TestTelemetryAcceptsPolicyFields(t *testing.T) {
	repo := &fakeRepository{config: domain.DefaultConfig()}
	server := New(repo, "admin-secret")
	recordedAt := time.Now().UTC().Truncate(time.Second)
	overrideUntil := recordedAt.Add(15 * time.Minute)
	nextChange := recordedAt.Add(30 * time.Minute)
	body := `{"version":1,"telemetry":{` +
		`"recorded_at":"` + recordedAt.Format(time.RFC3339) + `",` +
		`"effective_policy_source":"schedule",` +
		`"effective_location_interval_seconds":10,` +
		`"effective_sync_interval_seconds":30,` +
		`"active_schedule_id":"schedule-1",` +
		`"active_zone_id":"zone-1",` +
		`"inside_allowed_area":true,` +
		`"safety_cap_applied":false,` +
		`"manual_override_until":"` + overrideUntil.Format(time.RFC3339) + `",` +
		`"next_policy_change_at":"` + nextChange.Format(time.RFC3339) + `",` +
		`"next_policy_change_reason":"schedule_end",` +
		`"policy_capabilities":["schedules","zones_v2","manual_override"]` +
		`}}`
	request := httptest.NewRequest(http.MethodPost, "/v1/config/ack", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer device-token")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if len(repo.telemetry) != 1 {
		t.Fatalf("telemetry records = %d, want 1", len(repo.telemetry))
	}
	got := repo.telemetry[0]
	if got.EffectivePolicySource == nil || *got.EffectivePolicySource != "schedule" {
		t.Fatalf("effective policy source = %v", got.EffectivePolicySource)
	}
	if got.EffectiveLocationIntervalSeconds == nil || *got.EffectiveLocationIntervalSeconds != 10 {
		t.Fatalf("effective location interval = %v", got.EffectiveLocationIntervalSeconds)
	}
	if got.EffectiveSyncIntervalSeconds == nil || *got.EffectiveSyncIntervalSeconds != 30 {
		t.Fatalf("effective sync interval = %v", got.EffectiveSyncIntervalSeconds)
	}
	if got.ActiveScheduleID == nil || *got.ActiveScheduleID != "schedule-1" {
		t.Fatalf("active schedule id = %v", got.ActiveScheduleID)
	}
	if got.ActiveZoneID == nil || *got.ActiveZoneID != "zone-1" {
		t.Fatalf("active zone id = %v", got.ActiveZoneID)
	}
	if got.InsideAllowedArea == nil || !*got.InsideAllowedArea {
		t.Fatalf("inside allowed area = %v", got.InsideAllowedArea)
	}
	if got.SafetyCapApplied == nil || *got.SafetyCapApplied {
		t.Fatalf("safety cap applied = %v", got.SafetyCapApplied)
	}
	if got.ManualOverrideUntil == nil || !got.ManualOverrideUntil.Equal(overrideUntil) {
		t.Fatalf("manual override until = %v, want %v", got.ManualOverrideUntil, overrideUntil)
	}
	if got.NextPolicyChangeAt == nil || !got.NextPolicyChangeAt.Equal(nextChange) {
		t.Fatalf("next policy change at = %v, want %v", got.NextPolicyChangeAt, nextChange)
	}
	if got.NextPolicyChangeReason == nil || *got.NextPolicyChangeReason != "schedule_end" {
		t.Fatalf("next policy change reason = %v", got.NextPolicyChangeReason)
	}
	if !slices.Equal(got.PolicyCapabilities, []string{"schedules", "zones_v2", "manual_override"}) {
		t.Fatalf("policy capabilities = %#v", got.PolicyCapabilities)
	}
}

func TestTelemetryAcceptsAllowedAreaState(t *testing.T) {
	repo := &fakeRepository{config: domain.DefaultConfig()}
	server := New(repo, "admin-secret")
	recordedAt := time.Now().UTC().Truncate(time.Second)
	body := `{"version":1,"telemetry":{` +
		`"recorded_at":"` + recordedAt.Format(time.RFC3339) + `",` +
		`"inside_allowed_area":false,` +
		`"allowed_area_state":"unknown"` +
		`}}`
	request := httptest.NewRequest(http.MethodPost, "/v1/config/ack", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer device-token")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if len(repo.telemetry) != 1 {
		t.Fatalf("telemetry records = %d, want 1", len(repo.telemetry))
	}
	got := repo.telemetry[0].AllowedAreaState
	if got == nil || *got != "unknown" {
		t.Fatalf("allowed area state = %v, want unknown", got)
	}
}

func TestTelemetryRejectsInvalidAllowedAreaState(t *testing.T) {
	server := New(&fakeRepository{}, "admin-secret")
	body := `{"version":1,"telemetry":{"recorded_at":"` + time.Now().UTC().Format(time.RFC3339) +
		`","allowed_area_state":"maybe"}}`
	request := httptest.NewRequest(http.MethodPost, "/v1/config/ack", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer device-token")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

func TestTelemetryRejectsInvalidPolicySource(t *testing.T) {
	server := New(&fakeRepository{}, "admin-secret")
	body := `{"version":1,"telemetry":{"recorded_at":"` + time.Now().UTC().Format(time.RFC3339) +
		`","effective_policy_source":"unknown"}}`
	request := httptest.NewRequest(http.MethodPost, "/v1/config/ack", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer device-token")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

func TestTelemetryRejectsInvalidPolicyFields(t *testing.T) {
	recordedAt := time.Now().UTC().Format(time.RFC3339)
	cases := []struct {
		name  string
		field string
	}{
		{name: "location interval below range", field: `"effective_location_interval_seconds":0`},
		{name: "location interval above range", field: `"effective_location_interval_seconds":86401`},
		{name: "sync interval below range", field: `"effective_sync_interval_seconds":0`},
		{name: "sync interval above range", field: `"effective_sync_interval_seconds":86401`},
		{name: "reason too long", field: `"next_policy_change_reason":"` + strings.Repeat("a", 65) + `"`},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := New(&fakeRepository{}, "admin-secret")
			body := `{"version":1,"telemetry":{"recorded_at":"` + recordedAt + `",` + testCase.field + `}}`
			request := httptest.NewRequest(http.MethodPost, "/v1/config/ack", strings.NewReader(body))
			request.Header.Set("Authorization", "Bearer device-token")
			recorder := httptest.NewRecorder()
			server.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
			}
		})
	}
}

func TestAdminCanReadTelemetryHistory(t *testing.T) {
	battery := 61
	screenOn := false
	repo := &fakeRepository{telemetry: []domain.Telemetry{{
		RecordedAt: time.Now().UTC(), BatteryPercent: &battery, ScreenOn: &screenOn,
	}}}
	server := New(repo, "admin-secret")
	request := httptest.NewRequest(http.MethodGet, "/api/admin/devices/device-1/telemetry?limit=10", nil)
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"battery_percent":61`) {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestAdminCanSaveAndReadMQTTSettings(t *testing.T) {
	repo := &fakeRepository{}
	publisher := &fakeMQTT{status: domain.MQTTStatus{Connected: true}}
	server := New(repo, "admin-secret", publisher)
	body := `{"enabled":true,"host":"mqtt.local","port":1883,"username":"ha","password":"broker-secret","tls":false,"discovery_enabled":true,"discovery_prefix":"homeassistant","base_topic":"kidstracker","client_id":"kidstracker-test"}`
	request := httptest.NewRequest(http.MethodPut, "/api/admin/mqtt", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if publisher.settings.Host != "mqtt.local" || publisher.password != "broker-secret" || !strings.Contains(recorder.Body.String(), `"password_set":true`) {
		t.Fatalf("settings not applied: %s", recorder.Body.String())
	}

	request = httptest.NewRequest(http.MethodGet, "/api/admin/mqtt", nil)
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"password_set":true`) ||
		strings.Contains(recorder.Body.String(), "broker-secret") {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestMQTTSettingsRejectInvalidBrokerHost(t *testing.T) {
	server := New(&fakeRepository{}, "admin-secret", &fakeMQTT{})
	request := httptest.NewRequest(http.MethodPut, "/api/admin/mqtt", strings.NewReader(`{"enabled":true,"host":"http://mqtt.local","port":1883,"discovery_enabled":true,"discovery_prefix":"homeassistant","base_topic":"kidstracker"}`))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

func TestDeviceEventsArePublishedToMQTT(t *testing.T) {
	repo := &fakeRepository{config: domain.DefaultConfig()}
	publisher := &fakeMQTT{}
	server := New(repo, "admin-secret", publisher)

	request := httptest.NewRequest(http.MethodPost, "/v1/enroll", strings.NewReader(`{"enrollment_code":"this-code-has-enough-length"}`))
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || len(publisher.devices) != 1 {
		t.Fatalf("enroll publish failed: status=%d devices=%v", recorder.Code, publisher.devices)
	}

	body := `{"locations":[{"id":"mqtt-location","latitude":51.5,"longitude":-0.12,"accuracy_meters":8,"recorded_at":"` + time.Now().UTC().Format(time.RFC3339) + `"}]}`
	request = httptest.NewRequest(http.MethodPost, "/v1/locations/batch", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer device-token")
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusAccepted || len(publisher.locations) != 1 {
		t.Fatalf("location publish failed: status=%d locations=%v", recorder.Code, publisher.locations)
	}

	body = `{"version":1,"telemetry":{"recorded_at":"` + time.Now().UTC().Format(time.RFC3339) + `","screen_on":false,"device_idle":true}}`
	request = httptest.NewRequest(http.MethodPost, "/v1/config/ack", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer device-token")
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || len(publisher.telemetry) != 1 {
		t.Fatalf("telemetry publish failed: status=%d telemetry=%v", recorder.Code, publisher.telemetry)
	}
}

func TestConfigUpdateRejectsOutOfRangeIntervals(t *testing.T) {
	server := New(&fakeRepository{}, "admin-secret")
	request := httptest.NewRequest(http.MethodPatch, "/api/admin/devices/device-1/config", strings.NewReader(`{"enabled":true,"location_interval_seconds":4,"sync_interval_seconds":300,"sleep_duration_seconds":3600,"gps_timeout_seconds":60,"min_distance_meters":0,"version":1}`))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

func TestAdminCanDeleteDevice(t *testing.T) {
	repo := &fakeRepository{}
	server := New(repo, "admin-secret")
	request := httptest.NewRequest(http.MethodDelete, "/api/admin/devices/device-1", nil)
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || repo.deletedID != "device-1" {
		t.Fatalf("status = %d, deleted device = %q, body = %s", recorder.Code, repo.deletedID, recorder.Body.String())
	}
}

func TestConfigEndpointSupportsETagAndZonesETag(t *testing.T) {
	geometry := json.RawMessage(`{"type":"Polygon","coordinates":[[[0,0],[1,0],[1,1],[0,1],[0,0]]]}`)
	repo := &fakeRepository{
		config: domain.DefaultConfig(),
		zones:  []domain.Zone{{ID: "zone-1", Name: "School", Version: 3, Geometry: geometry}},
	}
	server := New(repo, "admin-secret")
	request := httptest.NewRequest(http.MethodGet, "/v1/config", nil)
	request.Header.Set("Authorization", "Bearer device-token")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	etag := recorder.Header().Get("ETag")
	zonesETag := recorder.Header().Get("X-Zones-ETag")
	if etag == "" || zonesETag != domain.ZonesETag(repo.zones) {
		t.Fatalf("missing or wrong ETags: config=%q zones=%q", etag, zonesETag)
	}

	request = httptest.NewRequest(http.MethodGet, "/v1/config", nil)
	request.Header.Set("Authorization", "Bearer device-token")
	request.Header.Set("If-None-Match", etag)
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNotModified || recorder.Body.Len() != 0 {
		t.Fatalf("conditional config status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get("X-Zones-ETag") != zonesETag {
		t.Fatalf("304 did not include zones ETag: %#v", recorder.Header())
	}
}

func TestConfigEndpointIncludesPolicyAndHashedETag(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	schedule := domain.Schedule{
		ID: "schedule-1", Name: "School pickup", Enabled: true, Days: []int{1, 2, 3, 4, 5},
		Start: "14:45", End: "15:30", Priority: 10,
		LocationIntervalSeconds: 10, SyncIntervalSeconds: 30, Version: 1,
		CreatedAt: now, UpdatedAt: now,
	}
	safetyCap := domain.SafetyCap{Enabled: true, LocationIntervalSeconds: 30, SyncIntervalSeconds: 60}
	override := &domain.ManualOverride{
		LocationIntervalSeconds: 15, SyncIntervalSeconds: 30,
		OverrideUntil: now.Add(30 * time.Minute), CreatedAt: now,
		CreatedBy: "admin", Source: "web",
	}
	repo := &fakeRepository{
		config:         domain.DefaultConfig(),
		schedules:      []domain.Schedule{schedule},
		safetyCap:      safetyCap,
		manualOverride: override,
	}
	server := New(repo, "admin-secret")

	fetch := func(t *testing.T) (domain.DeviceConfig, string, []byte) {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, "/v1/config", nil)
		request.Header.Set("Authorization", "Bearer device-token")
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
		}
		var full domain.DeviceConfig
		if err := json.Unmarshal(recorder.Body.Bytes(), &full); err != nil {
			t.Fatal(err)
		}
		return full, recorder.Header().Get("ETag"), recorder.Body.Bytes()
	}

	full, etag, body := fetch(t)
	if len(full.Schedules) != 1 || full.Schedules[0].ID != schedule.ID ||
		full.Schedules[0].Start != "14:45" || full.Schedules[0].End != "15:30" {
		t.Fatalf("schedules = %#v", full.Schedules)
	}
	if full.SafetyCap != safetyCap {
		t.Fatalf("safety cap = %#v, want %#v", full.SafetyCap, safetyCap)
	}
	if full.ManualOverride == nil || full.ManualOverride.LocationIntervalSeconds != 15 ||
		full.ManualOverride.SyncIntervalSeconds != 30 ||
		!full.ManualOverride.OverrideUntil.Equal(override.OverrideUntil) {
		t.Fatalf("manual override = %#v", full.ManualOverride)
	}
	capabilities := []string{"schedules", "zones_v2", "manual_override", "allowed_area_state"}
	if !slices.Equal(full.PolicyCapabilities, capabilities) {
		t.Fatalf("policy capabilities = %#v, want %#v", full.PolicyCapabilities, capabilities)
	}
	if !strings.Contains(string(body), `"policy_capabilities":["schedules","zones_v2","manual_override","allowed_area_state"]`) {
		t.Fatalf("policy_capabilities was not encoded as a non-null array: %s", body)
	}

	var base domain.Config
	if err := json.Unmarshal(body, &base); err != nil {
		t.Fatal(err)
	}
	if base != repo.config {
		t.Fatalf("base config = %#v, want %#v", base, repo.config)
	}

	repo.schedules[0].LocationIntervalSeconds = 15
	_, scheduleETag, _ := fetch(t)
	if scheduleETag == etag {
		t.Fatalf("schedule change did not change ETag: %q", etag)
	}

	repo.manualOverride.SyncIntervalSeconds = 45
	_, overrideETag, _ := fetch(t)
	if overrideETag == scheduleETag {
		t.Fatalf("override change did not change ETag: %q", scheduleETag)
	}

	repo.manualOverride.OverrideUntil = time.Now().UTC().Add(-time.Minute)
	expired, expiredETag, expiredBody := fetch(t)
	if expired.ManualOverride != nil {
		t.Fatalf("expired override was returned: %#v", expired.ManualOverride)
	}
	if strings.Contains(string(expiredBody), `"manual_override":{`) {
		t.Fatalf("expired override was encoded: %s", expiredBody)
	}
	if expiredETag == overrideETag {
		t.Fatalf("expired override did not change ETag: %q", overrideETag)
	}

	request := httptest.NewRequest(http.MethodGet, "/v1/config", nil)
	request.Header.Set("Authorization", "Bearer device-token")
	request.Header.Set("If-None-Match", expiredETag)
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNotModified || recorder.Body.Len() != 0 {
		t.Fatalf("conditional config status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestDeviceZonesEndpointSupportsETag(t *testing.T) {
	geometry := json.RawMessage(`{"type":"Polygon","coordinates":[[[0,0],[1,0],[1,1],[0,1],[0,0]]]}`)
	repo := &fakeRepository{zones: []domain.Zone{{
		ID: "zone-1", Name: "School", Kind: domain.ZoneKindSchool, Version: 2,
		Geometry: geometry, Priority: 5,
	}}}
	server := New(repo, "admin-secret")
	request := httptest.NewRequest(http.MethodGet, "/v1/zones", nil)
	request.Header.Set("Authorization", "Bearer device-token")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"School"`) ||
		!strings.Contains(recorder.Body.String(), `"geometry"`) {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	etag := recorder.Header().Get("ETag")
	if etag == "" {
		t.Fatal("zones response did not include ETag")
	}
	request = httptest.NewRequest(http.MethodGet, "/v1/zones", nil)
	request.Header.Set("Authorization", "Bearer device-token")
	request.Header.Set("If-None-Match", etag)
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNotModified || recorder.Body.Len() != 0 {
		t.Fatalf("conditional zones status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestDeviceCanAcknowledgeZonesETag(t *testing.T) {
	repo := &fakeRepository{config: domain.DefaultConfig()}
	server := New(repo, "admin-secret")
	request := httptest.NewRequest(http.MethodPost, "/v1/config/ack", strings.NewReader(`{"version":1,"zones_etag":"W/\"zones-abc\""}`))
	request.Header.Set("Authorization", "Bearer device-token")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || repo.appliedZonesETag == nil || *repo.appliedZonesETag != `W/"zones-abc"` {
		t.Fatalf("status = %d, body = %s, applied zones = %v", recorder.Code, recorder.Body.String(), repo.appliedZonesETag)
	}
}

func TestAdminCanCreateZoneAndRefreshDevices(t *testing.T) {
	repo := &fakeRepository{devices: []domain.Device{{ID: "device-1", Name: "patrik"}}}
	publisher := &fakeMQTT{}
	server := New(repo, "admin-secret", publisher)
	body := `{"name":"School","kind":"school","color":"#e67e22","hysteresis_m":25,"dwell_seconds":0,"geometry":{"type":"Polygon","coordinates":[[[14.42,50.08],[14.43,50.08],[14.43,50.09],[14.42,50.09],[14.42,50.08]]]},"device_ids":["device-1"]}`
	request := httptest.NewRequest(http.MethodPost, "/api/admin/zones", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated || len(repo.zones) != 1 || repo.zones[0].Name != "School" {
		t.Fatalf("status = %d, body = %s, zones = %#v", recorder.Code, recorder.Body.String(), repo.zones)
	}
	if len(publisher.refreshed) != 1 || publisher.refreshed[0] != "device-1" {
		t.Fatalf("zone assignment did not refresh device discovery: %v", publisher.refreshed)
	}
}

func TestAdminCanUpdateAndDeleteZone(t *testing.T) {
	repo := &fakeRepository{
		devices: []domain.Device{{ID: "device-1", Name: "patrik"}},
		zones:   []domain.Zone{{ID: "zone-1", Name: "School", DeviceIDs: []string{"device-1"}}},
	}
	publisher := &fakeMQTT{}
	server := New(repo, "admin-secret", publisher)

	request := httptest.NewRequest(http.MethodPatch, "/api/admin/zones/zone-1", strings.NewReader(`{"name":"School renamed"}`))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || repo.zones[0].Name != "School renamed" || len(publisher.refreshed) != 1 {
		t.Fatalf("update status = %d, body = %s", recorder.Code, recorder.Body.String())
	}

	request = httptest.NewRequest(http.MethodDelete, "/api/admin/zones/zone-1", nil)
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || repo.deletedZoneID != "zone-1" {
		t.Fatalf("delete status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestAdminCanCRUDSchedules(t *testing.T) {
	repo := &fakeRepository{}
	server := New(repo, "admin-secret")
	createBody := `{"name":"School pickup","enabled":true,"days":[1,2,3,4,5],"start":"14:45","end":"15:30","priority":10,"location_interval_seconds":10,"sync_interval_seconds":30}`

	request := httptest.NewRequest(http.MethodPost, "/api/admin/devices/device-1/schedules", strings.NewReader(createBody))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var created struct {
		Schedule domain.Schedule `json:"schedule"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	schedule := created.Schedule
	if schedule.ID == "" || schedule.Name != "School pickup" || !schedule.Enabled ||
		len(schedule.Days) != 5 || schedule.Days[0] != 1 || schedule.Days[4] != 5 ||
		schedule.Start != "14:45" || schedule.End != "15:30" || schedule.Priority != 10 ||
		schedule.LocationIntervalSeconds != 10 || schedule.SyncIntervalSeconds != 30 || schedule.Version != 1 {
		t.Fatalf("created schedule = %#v", schedule)
	}

	request = httptest.NewRequest(http.MethodGet, "/api/admin/devices/device-1/schedules", nil)
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("list status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var listed struct {
		Schedules []domain.Schedule `json:"schedules"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Schedules) != 1 || listed.Schedules[0].ID != schedule.ID ||
		listed.Schedules[0].Start != "14:45" || listed.Schedules[0].End != "15:30" {
		t.Fatalf("listed schedules = %#v", listed.Schedules)
	}

	updateBody := `{"name":"School pickup","enabled":true,"days":[1,2,3,4,5],"start":"14:45","end":"15:30","priority":10,"location_interval_seconds":15,"sync_interval_seconds":45}`
	request = httptest.NewRequest(http.MethodPut, "/api/admin/devices/device-1/schedules/"+schedule.ID, strings.NewReader(updateBody))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("update status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var updated struct {
		Schedule domain.Schedule `json:"schedule"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Schedule.LocationIntervalSeconds != 15 || updated.Schedule.SyncIntervalSeconds != 45 ||
		updated.Schedule.Version != 2 {
		t.Fatalf("updated schedule = %#v", updated.Schedule)
	}

	request = httptest.NewRequest(http.MethodDelete, "/api/admin/devices/device-1/schedules/"+schedule.ID, nil)
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || len(repo.schedules) != 0 {
		t.Fatalf("delete status = %d, body = %s, schedules = %#v", recorder.Code, recorder.Body.String(), repo.schedules)
	}

	validationCases := []struct {
		name string
		body string
	}{
		{"empty days", `{"name":"Bad schedule","enabled":true,"days":[],"start":"14:45","end":"15:30","priority":10,"location_interval_seconds":10,"sync_interval_seconds":30}`},
		{"start equals end", `{"name":"Bad schedule","enabled":true,"days":[1],"start":"14:45","end":"14:45","priority":10,"location_interval_seconds":10,"sync_interval_seconds":30}`},
		{"location interval below range", `{"name":"Bad schedule","enabled":true,"days":[1],"start":"14:45","end":"15:30","priority":10,"location_interval_seconds":0,"sync_interval_seconds":30}`},
		{"location interval above range", `{"name":"Bad schedule","enabled":true,"days":[1],"start":"14:45","end":"15:30","priority":10,"location_interval_seconds":86401,"sync_interval_seconds":30}`},
		{"sync interval below range", `{"name":"Bad schedule","enabled":true,"days":[1],"start":"14:45","end":"15:30","priority":10,"location_interval_seconds":10,"sync_interval_seconds":0}`},
		{"sync interval above range", `{"name":"Bad schedule","enabled":true,"days":[1],"start":"14:45","end":"15:30","priority":10,"location_interval_seconds":10,"sync_interval_seconds":86401}`},
		{"priority below range", `{"name":"Bad schedule","enabled":true,"days":[1],"start":"14:45","end":"15:30","priority":-1,"location_interval_seconds":10,"sync_interval_seconds":30}`},
		{"priority above range", `{"name":"Bad schedule","enabled":true,"days":[1],"start":"14:45","end":"15:30","priority":1001,"location_interval_seconds":10,"sync_interval_seconds":30}`},
	}
	for _, test := range validationCases {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/api/admin/devices/device-1/schedules", strings.NewReader(test.body))
			request.Header.Set("Authorization", "Bearer admin-secret")
			recorder := httptest.NewRecorder()
			server.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d, body = %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
			}
		})
	}
	if len(repo.schedules) != 0 {
		t.Fatalf("invalid schedules were stored: %#v", repo.schedules)
	}
}

func TestServerOverrideControllerValidatesDeadline(t *testing.T) {
	repo := &fakeRepository{config: domain.DefaultConfig()}
	server := New(repo, "admin-secret")
	now := time.Now().UTC()
	valid := domain.ManualOverride{
		LocationIntervalSeconds: 15,
		SyncIntervalSeconds:     30,
		OverrideUntil:           now.Add(30 * time.Minute),
		CreatedBy:               "mqtt",
		Source:                  "mqtt",
	}
	device, err := server.SetOverride(context.Background(), "device-1", valid)
	if err != nil {
		t.Fatalf("set override: %v", err)
	}
	if repo.manualOverride == nil || !repo.manualOverride.OverrideUntil.Equal(valid.OverrideUntil) ||
		device.ID != "device-1" {
		t.Fatalf("override was not stored: %#v device=%#v", repo.manualOverride, device)
	}

	for _, test := range []struct {
		name   string
		mutate func(*domain.ManualOverride)
	}{
		{"past deadline", func(override *domain.ManualOverride) {
			override.OverrideUntil = now.Add(-time.Minute)
		}},
		{"beyond four hours", func(override *domain.ManualOverride) {
			override.OverrideUntil = now.Add(4*time.Hour + time.Minute)
		}},
		{"location interval out of range", func(override *domain.ManualOverride) {
			override.LocationIntervalSeconds = 0
		}},
		{"sync interval out of range", func(override *domain.ManualOverride) {
			override.SyncIntervalSeconds = 86401
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			invalid := valid
			test.mutate(&invalid)
			if _, err := server.SetOverride(context.Background(), "device-1", invalid); err == nil {
				t.Fatal("expected override to be rejected")
			}
		})
	}

	if _, err := server.ClearOverride(context.Background(), "device-1"); err != nil {
		t.Fatalf("clear override: %v", err)
	}
	if repo.manualOverride != nil {
		t.Fatalf("override was not cleared: %#v", repo.manualOverride)
	}
}

func TestAdminCanSetSafetyCapAndOverride(t *testing.T) {
	repo := &fakeRepository{config: domain.DefaultConfig()}
	publisher := &fakeMQTT{}
	server := New(repo, "admin-secret", publisher)

	request := httptest.NewRequest(http.MethodPut, "/api/admin/devices/device-1/policy/safety-cap",
		strings.NewReader(`{"enabled":true,"location_interval_seconds":45,"sync_interval_seconds":90}`))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("set safety cap status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var capResponse struct {
		SafetyCap domain.SafetyCap `json:"safety_cap"`
		Device    domain.Device    `json:"device"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &capResponse); err != nil {
		t.Fatal(err)
	}
	if capResponse.SafetyCap != (domain.SafetyCap{Enabled: true, LocationIntervalSeconds: 45, SyncIntervalSeconds: 90}) {
		t.Fatalf("safety cap response = %#v", capResponse.SafetyCap)
	}
	if repo.safetyCap != capResponse.SafetyCap || repo.config.Version != 2 || capResponse.Device.Config.Version != 2 {
		t.Fatalf("stored safety cap = %#v, version = %d", repo.safetyCap, repo.config.Version)
	}

	before := time.Now().UTC()
	request = httptest.NewRequest(http.MethodPost, "/api/admin/devices/device-1/override",
		strings.NewReader(`{"location_interval_seconds":15,"sync_interval_seconds":30,"ttl_seconds":1800}`))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("set override status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var overrideResponse struct {
		ManualOverride domain.ManualOverride `json:"manual_override"`
		Device         domain.Device         `json:"device"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &overrideResponse); err != nil {
		t.Fatal(err)
	}
	override := overrideResponse.ManualOverride
	expectedUntil := before.Add(30 * time.Minute)
	if override.LocationIntervalSeconds != 15 || override.SyncIntervalSeconds != 30 ||
		override.OverrideUntil.Before(expectedUntil.Add(-time.Minute)) ||
		override.OverrideUntil.After(expectedUntil.Add(time.Minute)) {
		t.Fatalf("override response = %#v", override)
	}
	if override.CreatedBy != "admin" || override.Source != "web" || override.CreatedAt.IsZero() {
		t.Fatalf("override metadata = %#v", override)
	}
	if repo.manualOverride == nil || repo.manualOverride.OverrideUntil != override.OverrideUntil ||
		repo.config.Version != 3 || overrideResponse.Device.Config.Version != 3 {
		t.Fatalf("stored override = %#v, version = %d", repo.manualOverride, repo.config.Version)
	}
	if len(publisher.configs) != 2 {
		t.Fatalf("published configs = %v, want safety cap and override", publisher.configs)
	}

	version := repo.config.Version
	for _, test := range []struct {
		name string
		body string
	}{
		{"ttl above range", `{"location_interval_seconds":15,"sync_interval_seconds":30,"ttl_seconds":20000}`},
		{"ttl below range", `{"location_interval_seconds":15,"sync_interval_seconds":30,"ttl_seconds":59}`},
		{"past override_until", `{"location_interval_seconds":15,"sync_interval_seconds":30,"override_until":"` + time.Now().UTC().Add(-time.Hour).Format(time.RFC3339) + `"}`},
		{"conflicting ttl and override_until", `{"location_interval_seconds":15,"sync_interval_seconds":30,"ttl_seconds":1800,"override_until":"` + time.Now().UTC().Add(90*time.Minute).Format(time.RFC3339) + `"}`},
		{"location interval below range", `{"location_interval_seconds":0,"sync_interval_seconds":30,"ttl_seconds":1800}`},
		{"sync interval above range", `{"location_interval_seconds":15,"sync_interval_seconds":86401,"ttl_seconds":1800}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/api/admin/devices/device-1/override", strings.NewReader(test.body))
			request.Header.Set("Authorization", "Bearer admin-secret")
			recorder := httptest.NewRecorder()
			server.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d, body = %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
			}
		})
	}
	if repo.config.Version != version || repo.manualOverride == nil {
		t.Fatalf("rejected overrides changed state: version=%d override=%#v", repo.config.Version, repo.manualOverride)
	}

	request = httptest.NewRequest(http.MethodDelete, "/api/admin/devices/device-1/override", nil)
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("clear override status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if repo.manualOverride != nil || repo.config.Version != 4 || len(publisher.configs) != 3 {
		t.Fatalf("override was not cleared: override=%#v version=%d published=%v",
			repo.manualOverride, repo.config.Version, publisher.configs)
	}

	request = httptest.NewRequest(http.MethodPut, "/api/admin/devices/device-1/policy/safety-cap",
		strings.NewReader(`{"enabled":true,"location_interval_seconds":0,"sync_interval_seconds":90}`))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid safety cap status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
	if repo.config.Version != 4 || repo.safetyCap != capResponse.SafetyCap {
		t.Fatalf("invalid safety cap changed state: %#v version=%d", repo.safetyCap, repo.config.Version)
	}
}

func TestAdminCanReadDevicePolicy(t *testing.T) {
	since := time.Now().UTC().Add(-10 * time.Minute).Truncate(time.Microsecond)
	lastEventAt := since.Add(time.Minute)
	overrideUntil := time.Now().UTC().Add(30 * time.Minute).Truncate(time.Microsecond)
	repo := &fakeRepository{
		config: domain.DefaultConfig(),
		schedules: []domain.Schedule{{
			ID: "schedule-1", Name: "School pickup", Enabled: true, Days: []int{1, 2, 3, 4, 5},
			Start: "14:45", End: "15:30", Priority: 10,
			LocationIntervalSeconds: 10, SyncIntervalSeconds: 30, Version: 1,
			CreatedAt: since, UpdatedAt: since,
		}},
		safetyCap: domain.SafetyCap{Enabled: true, LocationIntervalSeconds: 45, SyncIntervalSeconds: 90},
		manualOverride: &domain.ManualOverride{
			LocationIntervalSeconds: 15, SyncIntervalSeconds: 30, OverrideUntil: overrideUntil,
			CreatedAt: since, CreatedBy: "admin", Source: "web",
		},
		zonePresences: []domain.ZonePresence{{
			ZoneID: "zone-1", State: "inside", Since: since, LastEvent: "enter", LastEventAt: &lastEventAt,
		}},
	}
	server := New(repo, "admin-secret")

	request := httptest.NewRequest(http.MethodGet, "/api/admin/devices/device-1/policy", nil)
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Schedules      []domain.Schedule      `json:"schedules"`
		SafetyCap      domain.SafetyCap       `json:"safety_cap"`
		ManualOverride *domain.ManualOverride `json:"manual_override"`
		ZoneStates     []domain.ZonePresence  `json:"zone_states"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Schedules) != 1 || response.Schedules[0].ID != "schedule-1" ||
		response.Schedules[0].Start != "14:45" || response.Schedules[0].End != "15:30" {
		t.Fatalf("schedules = %#v", response.Schedules)
	}
	if response.SafetyCap != repo.safetyCap {
		t.Fatalf("safety cap = %#v", response.SafetyCap)
	}
	if response.ManualOverride == nil || response.ManualOverride.LocationIntervalSeconds != 15 ||
		response.ManualOverride.SyncIntervalSeconds != 30 ||
		!response.ManualOverride.OverrideUntil.Equal(overrideUntil) {
		t.Fatalf("manual override = %#v", response.ManualOverride)
	}
	if len(response.ZoneStates) != 1 || response.ZoneStates[0].ZoneID != "zone-1" ||
		response.ZoneStates[0].State != "inside" || !response.ZoneStates[0].Since.Equal(since) ||
		response.ZoneStates[0].LastEvent != "enter" ||
		response.ZoneStates[0].LastEventAt == nil || !response.ZoneStates[0].LastEventAt.Equal(lastEventAt) {
		t.Fatalf("zone states = %#v", response.ZoneStates)
	}

	request = httptest.NewRequest(http.MethodGet, "/api/admin/devices/device-1/policy", nil)
	request.Header.Set("Authorization", "Bearer "+loginRequest(t, server, `{"admin_key":"admin-secret"}`).Token)
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("session policy status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestAdminCanCreateZoneWithPolicy(t *testing.T) {
	repo := &fakeRepository{}
	server := New(repo, "admin-secret")
	body := `{"name":"School","kind":"school","geometry":{"type":"Polygon","coordinates":[[[0,0],[0,1],[1,1],[0,0]]]},"priority":20,"allowed_area":true,"cooldown_seconds":300,"on_enter":{"boost_enabled":true,"boost_seconds":600,"location_interval_seconds":10,"sync_interval_seconds":30}}`
	request := httptest.NewRequest(http.MethodPost, "/api/admin/zones", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Zone domain.Zone `json:"zone"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	zone := response.Zone
	if zone.Priority != 20 || !zone.AllowedArea || zone.CooldownSeconds != 300 {
		t.Fatalf("zone policy = %#v", zone)
	}
	if !zone.OnEnter.Enabled || zone.OnEnter.Seconds != 600 ||
		zone.OnEnter.LocationIntervalSeconds != 10 || zone.OnEnter.SyncIntervalSeconds != 30 {
		t.Fatalf("on_enter boost = %#v", zone.OnEnter)
	}
	if len(repo.zones) != 1 || repo.zones[0].Priority != 20 || !repo.zones[0].AllowedArea {
		t.Fatalf("policy not stored: %#v", repo.zones)
	}
}

func TestAdminCanCreateZoneWithDefaultPolicy(t *testing.T) {
	repo := &fakeRepository{}
	server := New(repo, "admin-secret")
	body := `{"name":"Home","geometry":{"type":"Polygon","coordinates":[[[0,0],[0,1],[1,1],[0,0]]]}}`
	request := httptest.NewRequest(http.MethodPost, "/api/admin/zones", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Zone domain.Zone `json:"zone"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	zone := response.Zone
	if zone.Priority != 0 || zone.AllowedArea || zone.CooldownSeconds != 300 || zone.SteadyState.Mode != "inherit" {
		t.Fatalf("default policy = %#v", zone)
	}
	for name, boost := range map[string]domain.ZoneBoost{"on_enter": zone.OnEnter, "on_exit": zone.OnExit} {
		if boost.Enabled || boost.Seconds != 600 || boost.LocationIntervalSeconds != 10 || boost.SyncIntervalSeconds != 30 {
			t.Fatalf("default %s boost = %#v", name, boost)
		}
	}
}

func TestAdminCanCreateZoneWithCustomSteadyState(t *testing.T) {
	repo := &fakeRepository{}
	server := New(repo, "admin-secret")
	body := `{"name":"School","geometry":{"type":"Polygon","coordinates":[[[0,0],[0,1],[1,1],[0,0]]]},"steady_state":{"mode":"custom","location_interval_seconds":15,"sync_interval_seconds":45}}`
	request := httptest.NewRequest(http.MethodPost, "/api/admin/zones", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Zone domain.Zone `json:"zone"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	steady := response.Zone.SteadyState
	if steady.Mode != "custom" || steady.LocationIntervalSeconds == nil ||
		*steady.LocationIntervalSeconds != 15 || steady.SyncIntervalSeconds == nil ||
		*steady.SyncIntervalSeconds != 45 {
		t.Fatalf("steady state = %#v", steady)
	}
}

func TestZonePolicyValidation(t *testing.T) {
	geometry := `"geometry":{"type":"Polygon","coordinates":[[[0,0],[0,1],[1,1],[0,0]]]}`
	cases := []struct {
		name string
		body string
	}{
		{
			name: "priority above maximum",
			body: `{"name":"School",` + geometry + `,"priority":1001}`,
		},
		{
			name: "priority below minimum",
			body: `{"name":"School",` + geometry + `,"priority":-1}`,
		},
		{
			name: "negative cooldown",
			body: `{"name":"School",` + geometry + `,"cooldown_seconds":-1}`,
		},
		{
			name: "custom steady state without intervals",
			body: `{"name":"School",` + geometry + `,"steady_state":{"mode":"custom"}}`,
		},
		{
			name: "enabled boost with zero seconds",
			body: `{"name":"School",` + geometry + `,"on_enter":{"boost_enabled":true,"boost_seconds":0,"location_interval_seconds":10,"sync_interval_seconds":30}}`,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := New(&fakeRepository{}, "admin-secret")
			request := httptest.NewRequest(http.MethodPost, "/api/admin/zones", strings.NewReader(testCase.body))
			request.Header.Set("Authorization", "Bearer admin-secret")
			recorder := httptest.NewRecorder()
			server.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d, body = %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
			}
		})
	}
}

func TestAdminPatchZonePolicyPreservesUnrelatedFields(t *testing.T) {
	steadyLocation, steadySync := 15, 45
	onEnter := domain.ZoneBoost{Enabled: true, Seconds: 600, LocationIntervalSeconds: 10, SyncIntervalSeconds: 30}
	onExit := domain.ZoneBoost{Enabled: true, Seconds: 300, LocationIntervalSeconds: 20, SyncIntervalSeconds: 60}
	repo := &fakeRepository{zones: []domain.Zone{{
		ID: "zone-1", Name: "School", Priority: 20, AllowedArea: false,
		SteadyState: domain.ZoneSteadyState{
			Mode: "custom", LocationIntervalSeconds: &steadyLocation, SyncIntervalSeconds: &steadySync,
		},
		OnEnter: onEnter, OnExit: onExit, CooldownSeconds: 120,
	}}}
	server := New(repo, "admin-secret")
	request := httptest.NewRequest(http.MethodPatch, "/api/admin/zones/zone-1", strings.NewReader(`{"allowed_area":true}`))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	zone := repo.zones[0]
	if !zone.AllowedArea || zone.Priority != 20 || zone.CooldownSeconds != 120 {
		t.Fatalf("top-level policy fields = %#v", zone)
	}
	if zone.SteadyState.Mode != "custom" || zone.SteadyState.LocationIntervalSeconds == nil ||
		*zone.SteadyState.LocationIntervalSeconds != 15 || zone.SteadyState.SyncIntervalSeconds == nil ||
		*zone.SteadyState.SyncIntervalSeconds != 45 {
		t.Fatalf("steady state was not preserved: %#v", zone.SteadyState)
	}
	if zone.OnEnter != onEnter || zone.OnExit != onExit {
		t.Fatalf("boosts were not preserved: enter=%#v exit=%#v", zone.OnEnter, zone.OnExit)
	}
}

func TestAdminPatchZoneReplacesWholeBoostObject(t *testing.T) {
	onExit := domain.ZoneBoost{Enabled: true, Seconds: 300, LocationIntervalSeconds: 20, SyncIntervalSeconds: 60}
	repo := &fakeRepository{zones: []domain.Zone{{
		ID: "zone-1", Name: "School",
		OnEnter: domain.ZoneBoost{Enabled: true, Seconds: 120, LocationIntervalSeconds: 5, SyncIntervalSeconds: 15},
		OnExit:  onExit,
	}}}
	server := New(repo, "admin-secret")
	// A patch for a boost replaces the whole nested object. Omitted boost
	// fields are normalized to their defaults; they are not copied from the
	// existing boost. The admin UI always sends the full nested object.
	request := httptest.NewRequest(http.MethodPatch, "/api/admin/zones/zone-1", strings.NewReader(`{"on_enter":{"boost_enabled":false}}`))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	zone := repo.zones[0]
	if zone.OnEnter.Enabled || zone.OnEnter.Seconds != 600 ||
		zone.OnEnter.LocationIntervalSeconds != 10 || zone.OnEnter.SyncIntervalSeconds != 30 {
		t.Fatalf("on_enter boost was not wholly replaced with defaults: %#v", zone.OnEnter)
	}
	if zone.OnExit != onExit {
		t.Fatalf("unrelated on_exit boost changed: %#v", zone.OnExit)
	}
}

func TestLocationBatchPublishesZoneState(t *testing.T) {
	repo := &fakeRepository{
		config: domain.DefaultConfig(),
		zoneState: &domain.ZoneState{
			Zone: "School", ZoneID: "zone-1", ZoneIDs: []string{"zone-1"},
			State: "inside", RecordedAt: time.Now().UTC(),
		},
	}
	publisher := &fakeMQTT{}
	server := New(repo, "admin-secret", publisher)
	body := `{"locations":[{"id":"zone-location","latitude":51.5,"longitude":-0.12,"accuracy_meters":8,"recorded_at":"` + time.Now().UTC().Format(time.RFC3339) + `"}]}`
	request := httptest.NewRequest(http.MethodPost, "/v1/locations/batch", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer device-token")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusAccepted || len(publisher.zones) != 1 || publisher.zones[0].Zone != "School" {
		t.Fatalf("status = %d, body = %s, zones = %#v", recorder.Code, recorder.Body.String(), publisher.zones)
	}
}

func TestAdminCanCreateDeviceAndReceivesOneTimeCode(t *testing.T) {
	repo := &fakeRepository{config: domain.DefaultConfig()}
	server := New(repo, "admin-secret")
	request := httptest.NewRequest(http.MethodPost, "/api/admin/devices", strings.NewReader(`{"name":"Backpack tracker"}`))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Device         domain.Device `json:"device"`
		EnrollmentCode string        `json:"enrollment_code"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Device.Name != "Backpack tracker" || response.EnrollmentCode == "" || repo.lastID == "" {
		t.Fatalf("unexpected create response: %#v", response)
	}
}

func TestAdminCanGenerateEnrollmentQR(t *testing.T) {
	server := New(&fakeRepository{}, "admin-secret")
	body := `{"text":"0123456789abcdef0123456789abcdef0123456789abcdef"}`
	request := httptest.NewRequest(http.MethodPost, "/api/admin/enrollment-qr", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("status = %d, content-type = %q", recorder.Code, recorder.Header().Get("Content-Type"))
	}
	image, err := png.Decode(bytes.NewReader(recorder.Body.Bytes()))
	if err != nil || image.Bounds().Dx() != 400 || image.Bounds().Dy() != 400 {
		t.Fatalf("response is not a 400x400 PNG: image=%v err=%v", image, err)
	}
}

func TestEnrollmentQRRejectsInvalidEnrollmentCode(t *testing.T) {
	server := New(&fakeRepository{}, "admin-secret")
	body := `{"text":"not-a-token"}`
	request := httptest.NewRequest(http.MethodPost, "/api/admin/enrollment-qr", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

func TestAdminCanUpdateValidConfiguration(t *testing.T) {
	repo := &fakeRepository{config: domain.DefaultConfig()}
	server := New(repo, "admin-secret")
	body := `{"enabled":false,"location_interval_seconds":300,"sync_interval_seconds":900,"sleep_duration_seconds":7200,"gps_timeout_seconds":45,"min_distance_meters":25,"version":1}`
	request := httptest.NewRequest(http.MethodPatch, "/api/admin/devices/device-1/config", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if repo.config.Enabled || repo.config.LocationIntervalSeconds != 300 || repo.config.SyncIntervalSeconds != 900 || repo.config.Version != 2 {
		t.Fatalf("configuration was not applied: %#v", repo.config)
	}
}

func TestAdminCanPartiallyUpdateConfiguration(t *testing.T) {
	repo := &fakeRepository{config: domain.DefaultConfig()}
	server := New(repo, "admin-secret")
	body := `{"enabled":false,"sync_interval_seconds":300}`
	request := httptest.NewRequest(http.MethodPatch, "/api/admin/devices/device-1/config", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if repo.config.Enabled || repo.config.SyncIntervalSeconds != 300 || repo.config.LocationIntervalSeconds != 900 ||
		repo.config.GPSTimeoutSeconds != 60 || repo.config.Version != 2 {
		t.Fatalf("partial configuration was not merged correctly: %#v", repo.config)
	}
}

func TestConfigUpdateRejectsInvalidPartialValue(t *testing.T) {
	repo := &fakeRepository{config: domain.DefaultConfig()}
	server := New(repo, "admin-secret")
	body := `{"gps_timeout_seconds":1}`
	request := httptest.NewRequest(http.MethodPatch, "/api/admin/devices/device-1/config", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
	if repo.config.GPSTimeoutSeconds != 60 {
		t.Fatalf("invalid partial update changed the config: %#v", repo.config)
	}
}

func TestConfigUpdateAcceptsRequestedMinimumPollingIntervals(t *testing.T) {
	repo := &fakeRepository{config: domain.DefaultConfig()}
	server := New(repo, "admin-secret")
	body := `{"enabled":true,"location_interval_seconds":5,"sync_interval_seconds":5,"sleep_duration_seconds":10,"gps_timeout_seconds":5,"min_distance_meters":0,"version":1}`
	request := httptest.NewRequest(http.MethodPatch, "/api/admin/devices/device-1/config", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if repo.config.LocationIntervalSeconds != 5 || repo.config.SyncIntervalSeconds != 5 || repo.config.SleepDurationSeconds != 10 {
		t.Fatalf("minimum polling intervals were not applied: %#v", repo.config)
	}
}

func TestAdminCanRevokeDevice(t *testing.T) {
	server := New(&fakeRepository{}, "admin-secret")
	request := httptest.NewRequest(http.MethodPost, "/api/admin/devices/device-1/revoke", nil)
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "revoked") {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestHistoryEndpointAcceptsTimeRangeAndLimit(t *testing.T) {
	repo := &fakeRepository{locations: []domain.Location{{ID: "point-1"}}}
	server := New(repo, "admin-secret")
	request := httptest.NewRequest(http.MethodGet, "/api/admin/devices/device-1/locations?from=2025-01-01T00:00:00Z&to=2025-01-02T00:00:00Z&limit=10", nil)
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "point-1") {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestJSONRequestRejectsUnknownFields(t *testing.T) {
	server := New(&fakeRepository{}, "admin-secret")
	request := httptest.NewRequest(http.MethodPost, "/api/admin/devices", strings.NewReader(`{"name":"Tracker","unexpected":true}`))
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

func TestRandomTokensAreDifferent(t *testing.T) {
	first, err := randomToken(16)
	if err != nil {
		t.Fatal(err)
	}
	second, err := randomToken(16)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("random token collision")
	}
}

type loginResponse struct {
	Token string       `json:"token"`
	User  authUserView `json:"user"`
}

func loginRequest(t *testing.T, server *Server, body string) loginResponse {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body))
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("login status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var response loginResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Token == "" {
		t.Fatal("login response did not contain a token")
	}
	return response
}

func TestAdminKeyLoginCreatesSessionAndLogoutRevokesIt(t *testing.T) {
	server := New(&fakeRepository{}, "admin-secret")
	login := loginRequest(t, server, `{"admin_key":"admin-secret"}`)
	if login.User.Role != domain.RoleAdmin || login.User.AuthType != domain.AuthTypeAdminKey {
		t.Fatalf("unexpected admin login user: %#v", login.User)
	}

	request := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	request.Header.Set("Authorization", "Bearer "+login.Token)
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"role":"admin"`) {
		t.Fatalf("me status = %d, body = %s", recorder.Code, recorder.Body.String())
	}

	request = httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	request.Header.Set("Authorization", "Bearer "+login.Token)
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("logout status = %d, body = %s", recorder.Code, recorder.Body.String())
	}

	request = httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	request.Header.Set("Authorization", "Bearer "+login.Token)
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

func TestAdminCanCreateUserAndUserCanReadButNotAdminister(t *testing.T) {
	repo := &fakeRepository{devices: []domain.Device{{ID: "device-1", Name: "Tracker"}}}
	server := New(repo, "admin-secret")
	admin := loginRequest(t, server, `{"admin_key":"admin-secret"}`)

	request := httptest.NewRequest(http.MethodPost, "/api/admin/users", strings.NewReader(
		`{"username":"viewer","display_name":"Viewer","password":"correct horse battery","role":"user"}`))
	request.Header.Set("Authorization", "Bearer "+admin.Token)
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("create user status = %d, body = %s", recorder.Code, recorder.Body.String())
	}

	request = httptest.NewRequest(http.MethodGet, "/api/admin/users", nil)
	request.Header.Set("Authorization", "Bearer admin-secret")
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"username":"viewer"`) {
		t.Fatalf("list users status = %d, body = %s", recorder.Code, recorder.Body.String())
	}

	viewer := loginRequest(t, server, `{"username":"viewer","password":"correct horse battery"}`)
	if viewer.User.Role != domain.RoleUser || viewer.User.AuthType != domain.AuthTypePassword {
		t.Fatalf("unexpected viewer login user: %#v", viewer.User)
	}

	request = httptest.NewRequest(http.MethodGet, "/api/admin/devices", nil)
	request.Header.Set("Authorization", "Bearer "+viewer.Token)
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("viewer devices status = %d, body = %s", recorder.Code, recorder.Body.String())
	}

	for _, route := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/admin/mqtt", ""},
		{http.MethodGet, "/api/admin/users", ""},
		{http.MethodPost, "/api/admin/users", `{"username":"other","password":"another long password","role":"user"}`},
	} {
		request = httptest.NewRequest(route.method, route.path, strings.NewReader(route.body))
		request.Header.Set("Authorization", "Bearer "+viewer.Token)
		recorder = httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("%s %s status = %d, want %d", route.method, route.path, recorder.Code, http.StatusForbidden)
		}
	}

	request = httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"viewer","password":"wrong password"}`))
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/admin/users", strings.NewReader(
		`{"username":"viewer","display_name":"Duplicate","password":"another long password","role":"user"}`))
	request.Header.Set("Authorization", "Bearer "+admin.Token)
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("duplicate user status = %d, want %d", recorder.Code, http.StatusConflict)
	}
}
