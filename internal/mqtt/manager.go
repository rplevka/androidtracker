package mqtt

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
	"github.com/roman/kidstracker/internal/domain"
)

const (
	overrideDefaultTTLSeconds  = 30 * 60
	overrideMinTTLSeconds      = 60
	overrideMaxTTLSeconds      = 4 * 60 * 60
	overrideMaxIntervalSeconds = 86400
)

type job struct {
	deviceID string
}

type commandKind int

const (
	commandConfig commandKind = iota
	commandOverrideSet
	commandOverrideClear
)

type commandRoute struct {
	deviceID string
	kind     commandKind
}

type commandSubscription struct {
	topic string
	kind  commandKind
}

type commandJob struct {
	deviceID string
	patch    domain.ConfigPatch
}

type overrideJob struct {
	deviceID string
	override domain.ManualOverride
	clear    bool
}

type ConfigController interface {
	ApplyConfigPatch(context.Context, string, domain.ConfigPatch) (domain.Device, error)
	SetOverride(context.Context, string, domain.ManualOverride) (domain.Device, error)
	ClearOverride(context.Context, string) (domain.Device, error)
}

type Manager struct {
	ctx    context.Context
	logger *slog.Logger

	mu               sync.RWMutex
	generation       uint64
	settings         domain.MQTTSettings
	password         string
	client           paho.Client
	connected        bool
	lastError        string
	lastConnectedAt  *time.Time
	devices          map[string]domain.Device
	locations        map[string]domain.Location
	telemetry        map[string]domain.Telemetry
	configs          map[string]domain.Config
	zones            map[string]domain.ZoneState
	discovered       map[string]bool
	commandTopics    map[string]commandRoute
	controller       ConfigController
	out              chan job
	commands         chan commandJob
	overrideCommands chan overrideJob
}

func NewManager(ctx context.Context, logger *slog.Logger) *Manager {
	manager := &Manager{
		ctx:              ctx,
		logger:           logger,
		devices:          make(map[string]domain.Device),
		locations:        make(map[string]domain.Location),
		telemetry:        make(map[string]domain.Telemetry),
		configs:          make(map[string]domain.Config),
		zones:            make(map[string]domain.ZoneState),
		discovered:       make(map[string]bool),
		commandTopics:    make(map[string]commandRoute),
		out:              make(chan job, 256),
		commands:         make(chan commandJob, 64),
		overrideCommands: make(chan overrideJob, 64),
	}
	go manager.run()
	go manager.commandLoop()
	return manager
}

// SetConfigController wires the shared config-patch implementation used by the
// admin API into MQTT/Home Assistant commands.
func (m *Manager) SetConfigController(controller ConfigController) {
	m.mu.Lock()
	m.controller = controller
	m.mu.Unlock()
}

func (m *Manager) Configure(settings domain.MQTTSettings, password string) error {
	m.mu.Lock()
	m.generation++
	generation := m.generation
	oldClient := m.client
	m.client = nil
	m.settings = settings
	m.password = password
	m.connected = false
	m.lastError = ""
	m.discovered = make(map[string]bool)
	m.commandTopics = make(map[string]commandRoute)
	m.mu.Unlock()
	if oldClient != nil {
		oldClient.Disconnect(250)
	}
	if !settings.Enabled {
		return nil
	}
	options, err := m.clientOptions(settings, password, generation)
	if err != nil {
		m.setError(err)
		return err
	}
	client := paho.NewClient(options)
	m.mu.Lock()
	if m.generation != generation {
		m.mu.Unlock()
		client.Disconnect(0)
		return nil
	}
	m.client = client
	m.mu.Unlock()
	go m.connectLoop(client, generation)
	return nil
}

func (m *Manager) clientOptions(settings domain.MQTTSettings, password string, generation uint64) (*paho.ClientOptions, error) {
	if strings.TrimSpace(settings.Host) == "" || settings.Port < 1 || settings.Port > 65535 {
		return nil, fmt.Errorf("invalid MQTT broker host or port")
	}
	scheme := "tcp"
	if settings.TLS {
		scheme = "ssl"
	}
	clientID := strings.TrimSpace(settings.ClientID)
	if clientID == "" {
		randomID := make([]byte, 4)
		if _, err := rand.Read(randomID); err != nil {
			return nil, fmt.Errorf("generate MQTT client ID: %w", err)
		}
		clientID = "kidstracker-backend-" + hex.EncodeToString(randomID)
	}
	options := paho.NewClientOptions().
		AddBroker(fmt.Sprintf("%s://%s:%d", scheme, settings.Host, settings.Port)).
		SetClientID(clientID).
		SetAutoReconnect(true).
		SetConnectRetry(true).
		SetConnectTimeout(10*time.Second).
		SetConnectRetryInterval(5*time.Second).
		SetMaxReconnectInterval(15*time.Second).
		SetKeepAlive(30*time.Second).
		SetPingTimeout(10*time.Second).
		SetCleanSession(true).
		SetOrderMatters(false).
		SetWill(normalizeBaseTopic(settings.BaseTopic)+"/status", "offline", 1, true).
		SetDefaultPublishHandler(func(_ paho.Client, message paho.Message) {
			m.handleCommandMessage(message)
		}).
		SetOnConnectHandler(func(client paho.Client) {
			m.onConnected(client, generation)
		}).
		SetConnectionLostHandler(func(client paho.Client, err error) {
			m.onConnectionLost(client, generation, err)
		}).
		SetReconnectingHandler(func(client paho.Client, _ *paho.ClientOptions) {
			m.onReconnecting(client, generation)
		})
	if settings.Username != "" {
		options.SetUsername(settings.Username)
	}
	if password != "" {
		options.SetPassword(password)
	}
	if settings.TLS {
		options.SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12, ServerName: settings.Host})
	}
	return options, nil
}

func (m *Manager) connectLoop(client paho.Client, generation uint64) {
	if !m.isCurrent(client, generation) {
		return
	}
	token := client.Connect()
	if token.WaitTimeout(15 * time.Second) {
		if token.Error() != nil {
			m.setError(token.Error())
			m.logger.Warn("MQTT initial connection failed", "error", token.Error())
		}
		return
	}
	m.setError(fmt.Errorf("MQTT initial connection is still pending; Paho will keep retrying"))
	m.logger.Warn("MQTT initial connection is still pending; Paho will keep retrying")
}

func (m *Manager) onReconnecting(client paho.Client, generation uint64) {
	m.mu.Lock()
	if m.generation != generation || m.client != client {
		m.mu.Unlock()
		return
	}
	m.connected = false
	if m.lastError == "" {
		m.lastError = "MQTT broker reconnecting"
	}
	m.mu.Unlock()
	m.logger.Warn("MQTT reconnecting")
}

func (m *Manager) isCurrent(client paho.Client, generation uint64) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.generation == generation && m.client == client
}

func (m *Manager) onConnected(client paho.Client, generation uint64) {
	m.mu.Lock()
	if m.generation != generation || m.client != client {
		m.mu.Unlock()
		return
	}
	now := time.Now().UTC()
	m.connected = true
	m.lastError = ""
	m.lastConnectedAt = &now
	m.discovered = make(map[string]bool)
	m.commandTopics = make(map[string]commandRoute)
	m.mu.Unlock()
	m.logger.Info("MQTT connected", "host", m.currentSettings().Host, "port", m.currentSettings().Port)
	m.publish([]string{normalizeBaseTopic(m.currentSettings().BaseTopic) + "/status"}, []byte("online"), true)
	m.subscribeAllCommands(client)
	m.enqueueAll()
}

func (m *Manager) onConnectionLost(client paho.Client, generation uint64, err error) {
	m.mu.Lock()
	if m.generation != generation || m.client != client {
		m.mu.Unlock()
		return
	}
	if client.IsConnectionOpen() {
		// A fast reconnect already restored the connection; ignore the stale callback.
		m.mu.Unlock()
		return
	}
	m.connected = false
	if err != nil {
		m.lastError = err.Error()
	}
	m.discovered = make(map[string]bool)
	m.commandTopics = make(map[string]commandRoute)
	m.mu.Unlock()
	if err != nil {
		m.logger.Warn("MQTT connection lost; Paho will reconnect", "error", err)
	} else {
		m.logger.Warn("MQTT connection lost; Paho will reconnect")
	}
}

func (m *Manager) setError(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.lastError = err.Error()
	}
}

func (m *Manager) Status() domain.MQTTStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	status := domain.MQTTStatus{Connected: m.connected, LastError: m.lastError}
	if m.lastConnectedAt != nil {
		value := *m.lastConnectedAt
		status.LastConnectedAt = &value
	}
	return status
}

func (m *Manager) currentSettings() domain.MQTTSettings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.settings
}

func (m *Manager) PublishDevice(device domain.Device) {
	m.mu.Lock()
	m.devices[device.ID] = device
	m.configs[device.ID] = device.Config
	m.mu.Unlock()
	m.ensureCommandSubscription(device.ID)
	m.enqueue(device.ID)
}

func (m *Manager) PublishLocation(device domain.Device, location domain.Location) {
	m.mu.Lock()
	m.devices[device.ID] = device
	m.locations[device.ID] = location
	m.mu.Unlock()
	m.enqueue(device.ID)
}

func (m *Manager) PublishTelemetry(device domain.Device, telemetry domain.Telemetry) {
	m.mu.Lock()
	m.devices[device.ID] = device
	m.telemetry[device.ID] = telemetry
	m.mu.Unlock()
	m.enqueue(device.ID)
}

func (m *Manager) PublishConfig(device domain.Device) {
	m.mu.Lock()
	m.devices[device.ID] = device
	m.configs[device.ID] = device.Config
	m.mu.Unlock()
	m.ensureCommandSubscription(device.ID)
	m.enqueue(device.ID)
}

func (m *Manager) PublishZone(device domain.Device, state domain.ZoneState) {
	m.mu.Lock()
	m.devices[device.ID] = device
	m.zones[device.ID] = state
	m.mu.Unlock()
	m.ensureCommandSubscription(device.ID)
	m.enqueue(device.ID)
}

// RefreshDevice republishes discovery after zone assignments or names change
// and clears discovery topics that are no longer part of the device.
func (m *Manager) RefreshDevice(device domain.Device) {
	m.mu.Lock()
	oldDevice, existed := m.devices[device.ID]
	settings := m.settings
	client := m.client
	connected := m.connected
	m.devices[device.ID] = device
	m.discovered[device.ID] = false
	m.mu.Unlock()
	if existed && connected && client != nil && settings.Enabled && settings.DiscoveryEnabled {
		oldMessages := discoveryMessages(settings, oldDevice)
		newMessages := discoveryMessages(settings, device)
		for topic := range oldMessages {
			if _, stillPresent := newMessages[topic]; !stillPresent {
				m.publishClient(client, topic, nil, true)
			}
		}
	}
	m.ensureCommandSubscription(device.ID)
	m.enqueue(device.ID)
}

func (m *Manager) RemoveDevice(deviceID string) {
	m.mu.Lock()
	device, exists := m.devices[deviceID]
	settings := m.settings
	if !exists {
		device = domain.Device{ID: deviceID, Name: deviceID}
	}
	m.mu.Unlock()
	if settings.Enabled && settings.DiscoveryEnabled {
		for topic := range discoveryMessages(settings, device) {
			m.publish([]string{topic}, nil, true)
		}
	}
	m.mu.Lock()
	delete(m.devices, deviceID)
	delete(m.locations, deviceID)
	delete(m.telemetry, deviceID)
	delete(m.configs, deviceID)
	delete(m.zones, deviceID)
	delete(m.discovered, deviceID)
	for topic, route := range m.commandTopics {
		if route.deviceID == deviceID {
			delete(m.commandTopics, topic)
		}
	}
	m.mu.Unlock()
}

func (m *Manager) enqueue(deviceID string) {
	select {
	case m.out <- job{deviceID: deviceID}:
	default:
	}
}

func (m *Manager) enqueueAll() {
	m.mu.RLock()
	ids := make([]string, 0, len(m.devices))
	for id := range m.devices {
		ids = append(ids, id)
	}
	m.mu.RUnlock()
	for _, id := range ids {
		m.enqueue(id)
	}
}

func (m *Manager) run() {
	for {
		select {
		case <-m.ctx.Done():
			return
		case item := <-m.out:
			m.publishDevice(item.deviceID)
		}
	}
}

func (m *Manager) commandLoop() {
	for {
		select {
		case <-m.ctx.Done():
			return
		case command := <-m.commands:
			m.applyCommand(command)
		case command := <-m.overrideCommands:
			m.applyOverrideCommand(command)
		}
	}
}

func commandSubscriptionsFor(settings domain.MQTTSettings, deviceID string) []commandSubscription {
	topics := TopicsFor(settings, deviceID)
	return []commandSubscription{
		{topic: topics.ConfigSet, kind: commandConfig},
		{topic: topics.OverrideSet, kind: commandOverrideSet},
		{topic: topics.OverrideClear, kind: commandOverrideClear},
	}
}

func (m *Manager) subscribeAllCommands(client paho.Client) {
	m.mu.Lock()
	if m.client != client || !m.connected || !m.settings.Enabled {
		m.mu.Unlock()
		return
	}
	settings := m.settings
	subscriptions := make([]commandSubscription, 0, len(m.devices)*3)
	m.commandTopics = make(map[string]commandRoute, len(m.devices)*3)
	for deviceID := range m.devices {
		for _, subscription := range commandSubscriptionsFor(settings, deviceID) {
			m.commandTopics[subscription.topic] = commandRoute{deviceID: deviceID, kind: subscription.kind}
			subscriptions = append(subscriptions, subscription)
		}
	}
	m.mu.Unlock()
	for _, subscription := range subscriptions {
		client.Subscribe(subscription.topic, 1, nil)
	}
}

func (m *Manager) ensureCommandSubscription(deviceID string) {
	m.mu.Lock()
	client := m.client
	connected := m.connected
	settings := m.settings
	if client == nil || !connected || !settings.Enabled {
		m.mu.Unlock()
		return
	}
	missing := make([]commandSubscription, 0, 3)
	for _, subscription := range commandSubscriptionsFor(settings, deviceID) {
		if _, exists := m.commandTopics[subscription.topic]; exists {
			continue
		}
		m.commandTopics[subscription.topic] = commandRoute{deviceID: deviceID, kind: subscription.kind}
		missing = append(missing, subscription)
	}
	m.mu.Unlock()
	for _, subscription := range missing {
		token := client.Subscribe(subscription.topic, 1, nil)
		if token.WaitTimeout(2*time.Second) && token.Error() != nil {
			m.setError(token.Error())
			m.mu.Lock()
			delete(m.commandTopics, subscription.topic)
			m.mu.Unlock()
		}
	}
}

func (m *Manager) handleCommandMessage(message paho.Message) {
	if message == nil || message.Retained() {
		return
	}
	m.mu.RLock()
	route, exists := m.commandTopics[message.Topic()]
	m.mu.RUnlock()
	if !exists {
		return
	}
	switch route.kind {
	case commandConfig:
		m.handleConfigCommand(route.deviceID, message)
	case commandOverrideSet:
		override, err := decodeOverrideCommand(message.Payload())
		if err != nil {
			m.logger.Warn("invalid MQTT override set command", "topic", message.Topic(), "error", err)
			return
		}
		m.enqueueOverride(overrideJob{deviceID: route.deviceID, override: override})
	case commandOverrideClear:
		if err := validateOverrideClear(message.Payload()); err != nil {
			m.logger.Warn("invalid MQTT override clear command", "topic", message.Topic(), "error", err)
			return
		}
		m.enqueueOverride(overrideJob{deviceID: route.deviceID, clear: true})
	}
}

func (m *Manager) handleConfigCommand(deviceID string, message paho.Message) {
	decoder := json.NewDecoder(bytes.NewReader(message.Payload()))
	decoder.DisallowUnknownFields()
	var patch domain.ConfigPatch
	if err := decoder.Decode(&patch); err != nil {
		m.logger.Warn("invalid MQTT config command", "topic", message.Topic(), "error", err)
		return
	}
	select {
	case m.commands <- commandJob{deviceID: deviceID, patch: patch}:
	default:
		m.logger.Warn("MQTT config command queue is full", "device", deviceID)
	}
}

func (m *Manager) enqueueOverride(command overrideJob) {
	select {
	case m.overrideCommands <- command:
	default:
		m.logger.Warn("MQTT override command queue is full", "device", command.deviceID)
	}
}

type overrideCommandRequest struct {
	LocationIntervalSeconds int        `json:"location_interval_seconds"`
	SyncIntervalSeconds     int        `json:"sync_interval_seconds"`
	TTLSeconds              *int       `json:"ttl_seconds"`
	OverrideUntil           *time.Time `json:"override_until"`
}

func decodeOverrideCommand(payload []byte) (domain.ManualOverride, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	var request overrideCommandRequest
	if err := decoder.Decode(&request); err != nil {
		return domain.ManualOverride{}, err
	}
	if request.LocationIntervalSeconds < 1 || request.LocationIntervalSeconds > overrideMaxIntervalSeconds ||
		request.SyncIntervalSeconds < 1 || request.SyncIntervalSeconds > overrideMaxIntervalSeconds {
		return domain.ManualOverride{}, errors.New("override intervals must be between 1 and 86400 seconds")
	}
	if request.TTLSeconds != nil && (*request.TTLSeconds < overrideMinTTLSeconds ||
		*request.TTLSeconds > overrideMaxTTLSeconds) {
		return domain.ManualOverride{}, errors.New("ttl_seconds must be between 60 and 14400")
	}
	now := time.Now().UTC()
	var until time.Time
	switch {
	case request.OverrideUntil != nil:
		until = request.OverrideUntil.UTC()
		if request.TTLSeconds != nil {
			ttlUntil := now.Add(time.Duration(*request.TTLSeconds) * time.Second)
			conflict := until.Sub(ttlUntil)
			if conflict < -time.Minute || conflict > time.Minute {
				return domain.ManualOverride{}, errors.New("ttl_seconds conflicts with override_until")
			}
		}
	case request.TTLSeconds != nil:
		until = now.Add(time.Duration(*request.TTLSeconds) * time.Second)
	default:
		until = now.Add(overrideDefaultTTLSeconds * time.Second)
	}
	if !until.After(now) {
		return domain.ManualOverride{}, errors.New("override_until must be in the future")
	}
	if until.After(now.Add(overrideMaxTTLSeconds * time.Second)) {
		return domain.ManualOverride{}, errors.New("override_until must be at most 4 hours ahead")
	}
	return domain.ManualOverride{
		LocationIntervalSeconds: request.LocationIntervalSeconds,
		SyncIntervalSeconds:     request.SyncIntervalSeconds,
		OverrideUntil:           until,
		CreatedAt:               now,
		CreatedBy:               "mqtt",
		Source:                  "mqtt",
	}, nil
}

func validateOverrideClear(payload []byte) error {
	if len(bytes.TrimSpace(payload)) == 0 {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	var request struct {
		Mode string `json:"mode"`
	}
	if err := decoder.Decode(&request); err != nil {
		return err
	}
	if request.Mode != "auto" {
		return fmt.Errorf("unsupported override clear mode %q", request.Mode)
	}
	return nil
}

func (m *Manager) applyCommand(command commandJob) {
	m.mu.RLock()
	controller := m.controller
	m.mu.RUnlock()
	if controller == nil {
		m.logger.Warn("MQTT config command received before the controller is ready", "device", command.deviceID)
		return
	}
	device, err := controller.ApplyConfigPatch(m.ctx, command.deviceID, command.patch)
	if err != nil {
		m.logger.Warn("MQTT config command failed", "device", command.deviceID, "error", err)
		// Republish the current retained state so Home Assistant snaps back.
		m.enqueue(command.deviceID)
		return
	}
	m.mu.Lock()
	m.devices[device.ID] = device
	m.configs[device.ID] = device.Config
	m.mu.Unlock()
	m.logger.Info("applied MQTT config command", "device", device.ID, "version", device.Config.Version)
	m.enqueue(device.ID)
}

func (m *Manager) applyOverrideCommand(command overrideJob) {
	m.mu.RLock()
	controller := m.controller
	m.mu.RUnlock()
	if controller == nil {
		m.logger.Warn("MQTT override command received before the controller is ready", "device", command.deviceID)
		return
	}
	var device domain.Device
	var err error
	if command.clear {
		device, err = controller.ClearOverride(m.ctx, command.deviceID)
	} else {
		device, err = controller.SetOverride(m.ctx, command.deviceID, command.override)
	}
	if err != nil {
		m.logger.Warn("MQTT override command failed", "device", command.deviceID, "error", err)
		// Republish the current retained state so Home Assistant snaps back.
		m.enqueue(command.deviceID)
		return
	}
	m.mu.Lock()
	m.devices[device.ID] = device
	m.configs[device.ID] = device.Config
	m.mu.Unlock()
	m.logger.Info("applied MQTT override command", "device", device.ID, "version", device.Config.Version)
	m.enqueue(device.ID)
}

func (m *Manager) publishDevice(deviceID string) {
	m.mu.RLock()
	device, hasDevice := m.devices[deviceID]
	location, hasLocation := m.locations[deviceID]
	telemetry, hasTelemetry := m.telemetry[deviceID]
	config, hasConfig := m.configs[deviceID]
	zone, hasZone := m.zones[deviceID]
	settings := m.settings
	client := m.client
	connected := m.connected
	alreadyDiscovered := m.discovered[deviceID]
	m.mu.RUnlock()
	if !hasDevice || client == nil || !connected || !settings.Enabled {
		return
	}
	topics := TopicsFor(settings, device.ID)
	if settings.DiscoveryEnabled && !alreadyDiscovered {
		discovered := true
		for topic, payload := range discoveryMessages(settings, device) {
			if !m.publishClient(client, topic, []byte(payload), true) {
				discovered = false
			}
		}
		if discovered {
			m.mu.Lock()
			m.discovered[deviceID] = true
			m.mu.Unlock()
		}
	}
	if hasLocation {
		if payload, err := json.Marshal(locationState(location)); err == nil {
			m.publishClient(client, topics.Location, payload, true)
		}
	}
	if hasTelemetry {
		if payload, err := json.Marshal(telemetryState(telemetry)); err == nil {
			m.publishClient(client, topics.Telemetry, payload, true)
		}
	}
	if hasConfig {
		if payload, err := json.Marshal(configState(config)); err == nil {
			m.publishClient(client, topics.Config, payload, true)
		}
	}
	if hasZone {
		if payload, err := json.Marshal(zone); err == nil {
			m.publishClient(client, topics.Zone, payload, true)
		}
	}
}

func (m *Manager) publish(topics []string, payload []byte, retain bool) {
	m.mu.RLock()
	client := m.client
	connected := m.connected
	settings := m.settings
	m.mu.RUnlock()
	if client == nil || !connected || !settings.Enabled {
		return
	}
	for _, topic := range topics {
		m.publishClient(client, topic, payload, retain)
	}
}

func (m *Manager) publishClient(client paho.Client, topic string, payload []byte, retain bool) bool {
	token := client.Publish(topic, 1, retain, payload)
	if !token.WaitTimeout(2 * time.Second) {
		m.setError(fmt.Errorf("MQTT publish timed out: %s", topic))
		return false
	}
	if token.Error() != nil {
		m.setError(token.Error())
		return false
	}
	return true
}
