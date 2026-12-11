package domain

import (
	"encoding/json"
	"fmt"
	"hash/crc32"
	"sort"
	"strings"
	"time"
)

const (
	RoleAdmin = "admin"
	RoleUser  = "user"

	AuthTypeAdminKey = "admin_key"
	AuthTypePassword = "password"
)

type User struct {
	ID           string     `json:"id"`
	Username     string     `json:"username"`
	DisplayName  string     `json:"display_name"`
	PasswordHash string     `json:"-"`
	Role         string     `json:"role"`
	CreatedAt    time.Time  `json:"created_at"`
	LastLoginAt  *time.Time `json:"last_login_at,omitempty"`
}

type Session struct {
	UserID      *string
	Role        string
	Label       string
	Username    string
	DisplayName string
	ExpiresAt   time.Time
}

type Principal struct {
	Username    string
	DisplayName string
	Role        string
	AuthType    string
	ExpiresAt   *time.Time
}

type Config struct {
	Enabled                 bool    `json:"enabled"`
	LocationIntervalSeconds int     `json:"location_interval_seconds"`
	SyncIntervalSeconds     int     `json:"sync_interval_seconds"`
	SleepDurationSeconds    int     `json:"sleep_duration_seconds"`
	GPSTimeoutSeconds       int     `json:"gps_timeout_seconds"`
	MinDistanceMeters       float64 `json:"min_distance_meters"`
	Version                 int64   `json:"version"`
}

func DefaultConfig() Config {
	return Config{
		Enabled:                 true,
		LocationIntervalSeconds: 900,
		SyncIntervalSeconds:     900,
		SleepDurationSeconds:    3600,
		GPSTimeoutSeconds:       60,
		MinDistanceMeters:       0,
		Version:                 1,
	}
}

// ConfigPatch contains optional config fields. Nil fields keep their current value.
type ConfigPatch struct {
	Enabled                 *bool    `json:"enabled,omitempty"`
	LocationIntervalSeconds *int     `json:"location_interval_seconds,omitempty"`
	SyncIntervalSeconds     *int     `json:"sync_interval_seconds,omitempty"`
	SleepDurationSeconds    *int     `json:"sleep_duration_seconds,omitempty"`
	GPSTimeoutSeconds       *int     `json:"gps_timeout_seconds,omitempty"`
	MinDistanceMeters       *float64 `json:"min_distance_meters,omitempty"`
	Version                 *int64   `json:"version,omitempty"`
}

func (p ConfigPatch) Apply(current Config) Config {
	if p.Enabled != nil {
		current.Enabled = *p.Enabled
	}
	if p.LocationIntervalSeconds != nil {
		current.LocationIntervalSeconds = *p.LocationIntervalSeconds
	}
	if p.SyncIntervalSeconds != nil {
		current.SyncIntervalSeconds = *p.SyncIntervalSeconds
	}
	if p.SleepDurationSeconds != nil {
		current.SleepDurationSeconds = *p.SleepDurationSeconds
	}
	if p.GPSTimeoutSeconds != nil {
		current.GPSTimeoutSeconds = *p.GPSTimeoutSeconds
	}
	if p.MinDistanceMeters != nil {
		current.MinDistanceMeters = *p.MinDistanceMeters
	}
	return current
}

type Schedule struct {
	ID                      string    `json:"id"`
	Name                    string    `json:"name"`
	Enabled                 bool      `json:"enabled"`
	Days                    []int     `json:"days"`
	Start                   string    `json:"start"`
	End                     string    `json:"end"`
	Priority                int       `json:"priority"`
	LocationIntervalSeconds int       `json:"location_interval_seconds"`
	SyncIntervalSeconds     int       `json:"sync_interval_seconds"`
	Version                 int64     `json:"version"`
	CreatedAt               time.Time `json:"created_at"`
	UpdatedAt               time.Time `json:"updated_at"`
}

type ScheduleInput struct {
	Name                    string `json:"name"`
	Enabled                 bool   `json:"enabled"`
	Days                    []int  `json:"days"`
	Start                   string `json:"start"`
	End                     string `json:"end"`
	Priority                int    `json:"priority"`
	LocationIntervalSeconds int    `json:"location_interval_seconds"`
	SyncIntervalSeconds     int    `json:"sync_interval_seconds"`
}

type SafetyCap struct {
	Enabled                 bool `json:"enabled"`
	LocationIntervalSeconds int  `json:"location_interval_seconds"`
	SyncIntervalSeconds     int  `json:"sync_interval_seconds"`
}

func DefaultSafetyCap() SafetyCap {
	return SafetyCap{
		Enabled:                 true,
		LocationIntervalSeconds: 30,
		SyncIntervalSeconds:     60,
	}
}

type ManualOverride struct {
	LocationIntervalSeconds int       `json:"location_interval_seconds"`
	SyncIntervalSeconds     int       `json:"sync_interval_seconds"`
	OverrideUntil           time.Time `json:"override_until"`
	CreatedAt               time.Time `json:"created_at"`
	CreatedBy               string    `json:"created_by"`
	Source                  string    `json:"source"`
}

// ActiveAt reports whether the override is active at now. The override is
// active strictly before OverrideUntil and inactive at the deadline.
func (o ManualOverride) ActiveAt(now time.Time) bool {
	return now.Before(o.OverrideUntil)
}

type DevicePolicy struct {
	Schedules      []Schedule      `json:"schedules"`
	SafetyCap      SafetyCap       `json:"safety_cap"`
	ManualOverride *ManualOverride `json:"manual_override"`
}

type DeviceConfig struct {
	Config
	Schedules          []Schedule      `json:"schedules"`
	SafetyCap          SafetyCap       `json:"safety_cap"`
	ManualOverride     *ManualOverride `json:"manual_override"`
	PolicyCapabilities []string        `json:"policy_capabilities"`
}

type ZoneSteadyState struct {
	Mode                    string `json:"mode"`
	LocationIntervalSeconds *int   `json:"location_interval_seconds"`
	SyncIntervalSeconds     *int   `json:"sync_interval_seconds"`
}

type ZoneBoost struct {
	Enabled                 bool `json:"boost_enabled"`
	Seconds                 int  `json:"boost_seconds"`
	LocationIntervalSeconds int  `json:"location_interval_seconds"`
	SyncIntervalSeconds     int  `json:"sync_interval_seconds"`
}

const (
	ZoneKindHome   = "home"
	ZoneKindSchool = "school"
	ZoneKindWork   = "work"
	ZoneKindOther  = "other"
)

// Zone is a named polygon shared by any number of trackers.
type Zone struct {
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	Kind            string          `json:"kind"`
	Color           string          `json:"color"`
	HysteresisM     float64         `json:"hysteresis_m"`
	DwellSeconds    int             `json:"dwell_seconds"`
	Version         int64           `json:"version"`
	Geometry        json.RawMessage `json:"geometry,omitempty"`
	AreaM2          float64         `json:"area_m2,omitempty"`
	Priority        int             `json:"priority,omitempty"`
	AllowedArea     bool            `json:"allowed_area"`
	SteadyState     ZoneSteadyState `json:"steady_state"`
	OnEnter         ZoneBoost       `json:"on_enter"`
	OnExit          ZoneBoost       `json:"on_exit"`
	CooldownSeconds int             `json:"cooldown_seconds"`
	DeviceIDs       []string        `json:"device_ids,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

type ZoneInput struct {
	Name            string           `json:"name"`
	Kind            string           `json:"kind"`
	Color           string           `json:"color"`
	HysteresisM     *float64         `json:"hysteresis_m"`
	DwellSeconds    *int             `json:"dwell_seconds"`
	Geometry        json.RawMessage  `json:"geometry"`
	DeviceIDs       []string         `json:"device_ids"`
	Priority        *int             `json:"priority"`
	AllowedArea     *bool            `json:"allowed_area"`
	SteadyState     *ZoneSteadyState `json:"steady_state"`
	OnEnter         *ZoneBoost       `json:"on_enter"`
	OnExit          *ZoneBoost       `json:"on_exit"`
	CooldownSeconds *int             `json:"cooldown_seconds"`
}

// ZonePatch contains optional zone fields. OnEnter and OnExit replace the
// entire boost object when present; omitted nested boost fields take their
// defaults instead of inheriting the current boost values.
type ZonePatch struct {
	Name            *string          `json:"name"`
	Kind            *string          `json:"kind"`
	Color           *string          `json:"color"`
	HysteresisM     *float64         `json:"hysteresis_m"`
	DwellSeconds    *int             `json:"dwell_seconds"`
	Geometry        json.RawMessage  `json:"geometry"`
	DeviceIDs       *[]string        `json:"device_ids"`
	Priority        *int             `json:"priority"`
	AllowedArea     *bool            `json:"allowed_area"`
	SteadyState     *ZoneSteadyState `json:"steady_state"`
	OnEnter         *ZoneBoost       `json:"on_enter"`
	OnExit          *ZoneBoost       `json:"on_exit"`
	CooldownSeconds *int             `json:"cooldown_seconds"`
}

type ZoneRef struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind,omitempty"`
	Color    string `json:"color,omitempty"`
	Priority int    `json:"priority,omitempty"`
}

type ZoneEvent struct {
	ID         int64           `json:"id,omitempty"`
	DeviceID   string          `json:"device_id,omitempty"`
	ZoneID     string          `json:"zone_id"`
	ZoneName   string          `json:"zone_name,omitempty"`
	Event      string          `json:"event"`
	OccurredAt time.Time       `json:"occurred_at"`
	LocationID *int64          `json:"location_id,omitempty"`
	AccuracyM  float64         `json:"accuracy_m,omitempty"`
	Metadata   json.RawMessage `json:"metadata,omitempty"`
	CreatedAt  time.Time       `json:"created_at,omitempty"`
}

type ZoneState struct {
	Zone       string     `json:"zone"`
	ZoneID     string     `json:"zone_id,omitempty"`
	ZoneIDs    []string   `json:"zone_ids"`
	Zones      []ZoneRef  `json:"zones"`
	State      string     `json:"state"`
	Event      string     `json:"event,omitempty"`
	EventAt    *time.Time `json:"event_at,omitempty"`
	RecordedAt time.Time  `json:"recorded_at"`
	AccuracyM  float64    `json:"accuracy_m"`
	Source     *string    `json:"location_source,omitempty"`
}

type ZonePresence struct {
	ZoneID      string     `json:"zone_id"`
	State       string     `json:"state"`
	Since       time.Time  `json:"since"`
	LastEvent   string     `json:"last_event"`
	LastEventAt *time.Time `json:"last_event_at,omitempty"`
}

func ValidZoneKind(kind string) bool {
	switch kind {
	case ZoneKindHome, ZoneKindSchool, ZoneKindWork, ZoneKindOther:
		return true
	default:
		return false
	}
}

// ZonesETag fingerprints the assigned zone IDs and their versions so a client
// only downloads geometry when something it uses has changed.
func ZonesETag(zones []Zone) string {
	// Bump this whenever the zone payload gains fields that clients must
	// refetch even though an existing zone's version did not change. The
	// schema marker forces every pre-policy client cache to miss once.
	const cacheSchema = "v2"
	if len(zones) == 0 {
		return fmt.Sprintf(`W/"zones-%s-empty"`, cacheSchema)
	}
	parts := make([]string, 0, len(zones))
	for _, zone := range zones {
		parts = append(parts, fmt.Sprintf("%s:%d", zone.ID, zone.Version))
	}
	sort.Strings(parts)
	sum := crc32.Checksum([]byte(strings.Join(parts, "|")), crc32.MakeTable(crc32.Castagnoli))
	return fmt.Sprintf(`W/"zones-%s-%08x"`, cacheSchema, sum)
}

type Location struct {
	ID               string    `json:"id"`
	Latitude         float64   `json:"latitude"`
	Longitude        float64   `json:"longitude"`
	AccuracyM        float64   `json:"accuracy_meters"`
	AltitudeM        *float64  `json:"altitude_meters,omitempty"`
	SpeedMPS         *float64  `json:"speed_meters_per_second,omitempty"`
	Bearing          *float64  `json:"bearing_degrees,omitempty"`
	BatteryPercent   *int      `json:"battery_percent,omitempty"`
	Charging         *bool     `json:"charging,omitempty"`
	ScreenOn         *bool     `json:"screen_on,omitempty"`
	DeviceLocked     *bool     `json:"device_locked,omitempty"`
	DeviceIdle       *bool     `json:"device_idle,omitempty"`
	PowerSaveMode    *bool     `json:"power_save_mode,omitempty"`
	StandbyBucket    *string   `json:"standby_bucket,omitempty"`
	NetworkType      *string   `json:"network_type,omitempty"`
	GPSFixDurationMS *int64    `json:"gps_fix_duration_ms,omitempty"`
	LocationSource   *string   `json:"location_source,omitempty"`
	RecordedAt       time.Time `json:"recorded_at"`
	ReceivedAt       time.Time `json:"received_at,omitempty"`
}

const (
	AllowedAreaStateInside   = "inside"
	AllowedAreaStateOutside  = "outside"
	AllowedAreaStateUnknown  = "unknown"
	AllowedAreaStateInactive = "inactive"
)

type Telemetry struct {
	RecordedAt          time.Time `json:"recorded_at"`
	BatteryPercent      *int      `json:"battery_percent,omitempty"`
	Charging            *bool     `json:"charging,omitempty"`
	ScreenOn            *bool     `json:"screen_on,omitempty"`
	DeviceLocked        *bool     `json:"device_locked,omitempty"`
	DeviceIdle          *bool     `json:"device_idle,omitempty"`
	PowerSaveMode       *bool     `json:"power_save_mode,omitempty"`
	StandbyBucket       *string   `json:"standby_bucket,omitempty"`
	NetworkType         *string   `json:"network_type,omitempty"`
	GPSEnabled          *bool     `json:"gps_enabled,omitempty"`
	BatteryTemperatureC *float64  `json:"battery_temperature_c,omitempty"`
	WakeDelaySeconds    *int      `json:"wake_delay_seconds,omitempty"`
	SyncDurationMS      *int64    `json:"sync_duration_ms,omitempty"`
	QueueSize           *int      `json:"queue_size,omitempty"`
	ConfigVersion       *int64    `json:"config_version,omitempty"`

	EffectivePolicySource            *string    `json:"effective_policy_source,omitempty"`
	EffectiveLocationIntervalSeconds *int       `json:"effective_location_interval_seconds,omitempty"`
	EffectiveSyncIntervalSeconds     *int       `json:"effective_sync_interval_seconds,omitempty"`
	ActiveScheduleID                 *string    `json:"active_schedule_id,omitempty"`
	ActiveZoneID                     *string    `json:"active_zone_id,omitempty"`
	InsideAllowedArea                *bool      `json:"inside_allowed_area,omitempty"`
	AllowedAreaState                 *string    `json:"allowed_area_state,omitempty"`
	SafetyCapApplied                 *bool      `json:"safety_cap_applied,omitempty"`
	ManualOverrideUntil              *time.Time `json:"manual_override_until,omitempty"`
	NextPolicyChangeAt               *time.Time `json:"next_policy_change_at,omitempty"`
	NextPolicyChangeReason           *string    `json:"next_policy_change_reason,omitempty"`
	PolicyCapabilities               []string   `json:"policy_capabilities,omitempty"`

	ReceivedAt time.Time `json:"received_at,omitempty"`
}

type Device struct {
	ID               string          `json:"id"`
	Name             string          `json:"name"`
	Activated        bool            `json:"activated"`
	Revoked          bool            `json:"revoked"`
	CreatedAt        time.Time       `json:"created_at"`
	LastSeen         *time.Time      `json:"last_seen,omitempty"`
	BatteryPercent   *int            `json:"battery_percent,omitempty"`
	Charging         *bool           `json:"charging,omitempty"`
	Config           Config          `json:"config"`
	AppliedConfig    *Config         `json:"applied_config,omitempty"`
	AppliedAt        *time.Time      `json:"applied_at,omitempty"`
	Zones            []Zone          `json:"zones,omitempty"`
	ZonesETag        string          `json:"zones_etag,omitempty"`
	AppliedZonesETag *string         `json:"applied_zones_etag,omitempty"`
	AppliedZonesAt   *time.Time      `json:"applied_zones_at,omitempty"`
	Schedules        []Schedule      `json:"schedules"`
	SafetyCap        SafetyCap       `json:"safety_cap"`
	ManualOverride   *ManualOverride `json:"manual_override"`
	CurrentLocation  *Location       `json:"current_location,omitempty"`
}

type MQTTSettings struct {
	Enabled          bool   `json:"enabled"`
	Host             string `json:"host"`
	Port             int    `json:"port"`
	Username         string `json:"username"`
	Password         string `json:"-"`
	TLS              bool   `json:"tls"`
	DiscoveryEnabled bool   `json:"discovery_enabled"`
	DiscoveryPrefix  string `json:"discovery_prefix"`
	BaseTopic        string `json:"base_topic"`
	ClientID         string `json:"client_id"`
}

func DefaultMQTTSettings() MQTTSettings {
	return MQTTSettings{
		Host:             "localhost",
		Port:             1883,
		DiscoveryEnabled: true,
		DiscoveryPrefix:  "homeassistant",
		BaseTopic:        "kidstracker",
	}
}

type MQTTStatus struct {
	Connected       bool       `json:"connected"`
	LastError       string     `json:"last_error,omitempty"`
	LastConnectedAt *time.Time `json:"last_connected_at,omitempty"`
}

type MQTTRecord struct {
	Settings           MQTTSettings
	PasswordCiphertext []byte
	UpdatedAt          time.Time
}
