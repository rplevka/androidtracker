package mqtt

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/roman/kidstracker/internal/domain"
)

func TestClientOptionsUseBoundedPahoReconnect(t *testing.T) {
	manager := &Manager{}
	options, err := manager.clientOptions(domain.MQTTSettings{Host: "localhost", Port: 1883}, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !options.AutoReconnect {
		t.Fatal("Paho auto-reconnect is disabled")
	}
	if !options.ConnectRetry {
		t.Fatal("initial connection retry is disabled")
	}
	if options.MaxReconnectInterval != 15*time.Second {
		t.Fatalf("MaxReconnectInterval = %s, want 15s", options.MaxReconnectInterval)
	}
	if options.ConnectRetryInterval != 5*time.Second {
		t.Fatalf("ConnectRetryInterval = %s, want 5s", options.ConnectRetryInterval)
	}
}

type fakeCommandMessage struct {
	topic    string
	payload  []byte
	retained bool
}

func (m fakeCommandMessage) Duplicate() bool   { return false }
func (m fakeCommandMessage) Topic() string     { return m.topic }
func (m fakeCommandMessage) MessageID() uint16 { return 0 }
func (m fakeCommandMessage) Payload() []byte   { return m.payload }
func (m fakeCommandMessage) Qos() byte         { return 0 }
func (m fakeCommandMessage) Retained() bool    { return m.retained }
func (m fakeCommandMessage) Ack()              {}

type fakeConfigController struct {
	mu            sync.Mutex
	calls         int
	deviceID      string
	patch         domain.ConfigPatch
	override      domain.ManualOverride
	overrideCalls int
	clearCalls    int
	device        domain.Device
	err           error
}

func (f *fakeConfigController) ApplyConfigPatch(_ context.Context, deviceID string, patch domain.ConfigPatch) (domain.Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.deviceID = deviceID
	f.patch = patch
	if f.err != nil {
		return domain.Device{}, f.err
	}
	device := f.device
	device.ID = deviceID
	device.Config = patch.Apply(device.Config)
	device.Config.Version++
	f.device = device
	return device, nil
}

func (f *fakeConfigController) SetOverride(_ context.Context, deviceID string, override domain.ManualOverride) (domain.Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.overrideCalls++
	f.deviceID = deviceID
	f.override = override
	if f.err != nil {
		return domain.Device{}, f.err
	}
	device := f.device
	device.ID = deviceID
	device.ManualOverride = &override
	device.Config.Version++
	f.device = device
	return device, nil
}

func (f *fakeConfigController) ClearOverride(_ context.Context, deviceID string) (domain.Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clearCalls++
	f.deviceID = deviceID
	if f.err != nil {
		return domain.Device{}, f.err
	}
	device := f.device
	device.ID = deviceID
	device.ManualOverride = nil
	device.Config.Version++
	f.device = device
	return device, nil
}

func (f *fakeConfigController) snapshot() (int, string, domain.ConfigPatch, domain.Device) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls, f.deviceID, f.patch, f.device
}

func (f *fakeConfigController) overrideSnapshot() (int, int, string, domain.ManualOverride) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.overrideCalls, f.clearCalls, f.deviceID, f.override
}

func newCommandTestManager() *Manager {
	return &Manager{
		ctx:     context.Background(),
		logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		devices: make(map[string]domain.Device),
		configs: make(map[string]domain.Config),
		zones:   make(map[string]domain.ZoneState),
		commandTopics: map[string]commandRoute{
			"kidstracker/abc123/config/set":     {deviceID: "abc123", kind: commandConfig},
			"kidstracker/abc123/override/set":   {deviceID: "abc123", kind: commandOverrideSet},
			"kidstracker/abc123/override/clear": {deviceID: "abc123", kind: commandOverrideClear},
		},
		out:              make(chan job, 1),
		commands:         make(chan commandJob, 1),
		overrideCommands: make(chan overrideJob, 1),
	}
}

func TestManagerHandlesConfigCommandMessages(t *testing.T) {
	manager := newCommandTestManager()
	manager.handleCommandMessage(fakeCommandMessage{
		topic:   "kidstracker/abc123/config/set",
		payload: []byte(`{"sync_interval_seconds":300}`),
	})
	select {
	case command := <-manager.commands:
		if command.deviceID != "abc123" || command.patch.SyncIntervalSeconds == nil ||
			*command.patch.SyncIntervalSeconds != 300 {
			t.Fatalf("unexpected command: %#v", command)
		}
	default:
		t.Fatal("config command was not queued")
	}

	manager.handleCommandMessage(fakeCommandMessage{
		topic:    "kidstracker/abc123/config/set",
		payload:  []byte(`{"sync_interval_seconds":600}`),
		retained: true,
	})
	select {
	case command := <-manager.commands:
		t.Fatalf("retained command should be ignored: %#v", command)
	default:
	}
}

func TestManagerHandlesOverrideCommands(t *testing.T) {
	manager := newCommandTestManager()
	before := time.Now().UTC()
	manager.handleCommandMessage(fakeCommandMessage{
		topic:   "kidstracker/abc123/override/set",
		payload: []byte(`{"location_interval_seconds":15,"sync_interval_seconds":30,"ttl_seconds":1800}`),
	})
	select {
	case command := <-manager.overrideCommands:
		if command.deviceID != "abc123" || command.clear {
			t.Fatalf("unexpected override command: %#v", command)
		}
		override := command.override
		if override.LocationIntervalSeconds != 15 || override.SyncIntervalSeconds != 30 {
			t.Fatalf("unexpected override values: %#v", override)
		}
		expectedUntil := before.Add(30 * time.Minute)
		if override.OverrideUntil.Before(expectedUntil.Add(-time.Minute)) ||
			override.OverrideUntil.After(expectedUntil.Add(time.Minute)) {
			t.Fatalf("override until = %s, want about %s", override.OverrideUntil, expectedUntil)
		}
		if override.CreatedBy != "mqtt" || override.Source != "mqtt" || override.CreatedAt.IsZero() {
			t.Fatalf("unexpected override metadata: %#v", override)
		}
	default:
		t.Fatal("override set command was not queued")
	}

	manager.handleCommandMessage(fakeCommandMessage{
		topic:   "kidstracker/abc123/override/clear",
		payload: []byte(`{"mode":"auto"}`),
	})
	select {
	case command := <-manager.overrideCommands:
		if command.deviceID != "abc123" || !command.clear {
			t.Fatalf("unexpected override clear command: %#v", command)
		}
	default:
		t.Fatal("override clear command was not queued")
	}

	manager.handleCommandMessage(fakeCommandMessage{
		topic: "kidstracker/abc123/override/clear",
	})
	select {
	case command := <-manager.overrideCommands:
		if command.deviceID != "abc123" || !command.clear {
			t.Fatalf("unexpected empty override clear command: %#v", command)
		}
	default:
		t.Fatal("empty override clear command was not queued")
	}

	for _, test := range []struct {
		name    string
		topic   string
		payload []byte
	}{
		{"retained set", "kidstracker/abc123/override/set", []byte(`{"location_interval_seconds":15,"sync_interval_seconds":30,"ttl_seconds":1800}`)},
		{"retained clear", "kidstracker/abc123/override/clear", []byte(`{"mode":"auto"}`)},
	} {
		t.Run(test.name, func(t *testing.T) {
			manager.handleCommandMessage(fakeCommandMessage{
				topic:    test.topic,
				payload:  test.payload,
				retained: true,
			})
			select {
			case command := <-manager.overrideCommands:
				t.Fatalf("retained override command should be ignored: %#v", command)
			default:
			}
		})
	}

	futureUntil := time.Now().UTC().Add(90 * time.Minute).Format(time.RFC3339)
	for _, test := range []struct {
		name    string
		topic   string
		payload string
	}{
		{"ttl below range", "kidstracker/abc123/override/set",
			`{"location_interval_seconds":15,"sync_interval_seconds":30,"ttl_seconds":59}`},
		{"ttl above range", "kidstracker/abc123/override/set",
			`{"location_interval_seconds":15,"sync_interval_seconds":30,"ttl_seconds":14401}`},
		{"past override_until", "kidstracker/abc123/override/set",
			`{"location_interval_seconds":15,"sync_interval_seconds":30,"override_until":"` +
				time.Now().UTC().Add(-time.Hour).Format(time.RFC3339) + `"}`},
		{"conflicting ttl and override_until", "kidstracker/abc123/override/set",
			`{"location_interval_seconds":15,"sync_interval_seconds":30,"ttl_seconds":1800,"override_until":"` +
				futureUntil + `"}`},
		{"location interval out of range", "kidstracker/abc123/override/set",
			`{"location_interval_seconds":0,"sync_interval_seconds":30,"ttl_seconds":1800}`},
		{"sync interval out of range", "kidstracker/abc123/override/set",
			`{"location_interval_seconds":15,"sync_interval_seconds":86401,"ttl_seconds":1800}`},
		{"unknown set field", "kidstracker/abc123/override/set",
			`{"location_interval_seconds":15,"sync_interval_seconds":30,"ttl_seconds":1800,"mode":"auto"}`},
		{"unsupported clear mode", "kidstracker/abc123/override/clear", `{"mode":"manual"}`},
		{"unknown clear field", "kidstracker/abc123/override/clear", `{"mode":"auto","ttl_seconds":1800}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			manager.handleCommandMessage(fakeCommandMessage{
				topic:   test.topic,
				payload: []byte(test.payload),
			})
			select {
			case command := <-manager.overrideCommands:
				t.Fatalf("invalid override command was queued: %#v", command)
			default:
			}
		})
	}

	manager.handleCommandMessage(fakeCommandMessage{
		topic:   "kidstracker/abc123/config/set",
		payload: []byte(`{"manual_override":{}}`),
	})
	select {
	case command := <-manager.commands:
		t.Fatalf("config/set accepted an override field: %#v", command)
	default:
	}
}

func TestManagerAppliesOverrideCommandAndRepublishesState(t *testing.T) {
	manager := newCommandTestManager()
	controller := &fakeConfigController{device: domain.Device{ID: "abc123", Name: "Test", Config: domain.DefaultConfig()}}
	manager.SetConfigController(controller)
	until := time.Now().UTC().Add(30 * time.Minute)
	override := domain.ManualOverride{
		LocationIntervalSeconds: 15,
		SyncIntervalSeconds:     30,
		OverrideUntil:           until,
		CreatedBy:               "mqtt",
		Source:                  "mqtt",
	}
	manager.applyOverrideCommand(overrideJob{deviceID: "abc123", override: override})
	setCalls, clearCalls, deviceID, applied := controller.overrideSnapshot()
	if setCalls != 1 || clearCalls != 0 || deviceID != "abc123" ||
		applied.LocationIntervalSeconds != 15 || applied.SyncIntervalSeconds != 30 ||
		!applied.OverrideUntil.Equal(until) {
		t.Fatalf("controller was not called correctly: set=%d clear=%d id=%s override=%#v",
			setCalls, clearCalls, deviceID, applied)
	}
	manager.mu.RLock()
	config := manager.configs["abc123"]
	manager.mu.RUnlock()
	if config.Version != 2 {
		t.Fatalf("manager did not retain the updated config: %#v", config)
	}
	select {
	case queued := <-manager.out:
		if queued.deviceID != "abc123" {
			t.Fatalf("wrong device queued: %#v", queued)
		}
	default:
		t.Fatal("updated config state was not queued for publishing")
	}

	manager.applyOverrideCommand(overrideJob{deviceID: "abc123", clear: true})
	setCalls, clearCalls, deviceID, _ = controller.overrideSnapshot()
	if setCalls != 1 || clearCalls != 1 || deviceID != "abc123" {
		t.Fatalf("clear was not applied: set=%d clear=%d id=%s", setCalls, clearCalls, deviceID)
	}
	select {
	case queued := <-manager.out:
		if queued.deviceID != "abc123" {
			t.Fatalf("wrong device queued after clear: %#v", queued)
		}
	default:
		t.Fatal("cleared config state was not queued for publishing")
	}
}

func TestManagerAppliesConfigCommandAndRepublishesState(t *testing.T) {
	manager := newCommandTestManager()
	controller := &fakeConfigController{device: domain.Device{ID: "abc123", Name: "Test", Config: domain.DefaultConfig()}}
	manager.SetConfigController(controller)
	syncSeconds := 300
	manager.applyCommand(commandJob{
		deviceID: "abc123",
		patch:    domain.ConfigPatch{SyncIntervalSeconds: &syncSeconds},
	})
	calls, deviceID, patch, device := controller.snapshot()
	if calls != 1 || deviceID != "abc123" || patch.SyncIntervalSeconds == nil || *patch.SyncIntervalSeconds != 300 {
		t.Fatalf("controller was not called correctly: calls=%d id=%s patch=%#v device=%#v", calls, deviceID, patch, device)
	}
	manager.mu.RLock()
	config := manager.configs["abc123"]
	manager.mu.RUnlock()
	if config.SyncIntervalSeconds != 300 || config.LocationIntervalSeconds != domain.DefaultConfig().LocationIntervalSeconds ||
		config.Version != device.Config.Version {
		t.Fatalf("manager did not retain the updated config: %#v", config)
	}
	select {
	case queued := <-manager.out:
		if queued.deviceID != "abc123" {
			t.Fatalf("wrong device queued: %#v", queued)
		}
	default:
		t.Fatal("updated config state was not queued for publishing")
	}
}
