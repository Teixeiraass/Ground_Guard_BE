// Package dynsec manages per-device broker credentials through Mosquitto's
// dynamic-security plugin.
//
// Why the plugin and not a password_file: a password file can only be
// changed by rewriting it on the broker's disk and sending SIGHUP, which
// would need the API to share a volume with (and signal) the broker
// container. The plugin is administered over MQTT itself, from the
// connection the API already has, applies changes immediately and persists
// them on its own. Its ACLs also bind every device user to its own topics
// (%u) and to a fixed client id, which a password file + acl_file can't do.
package dynsec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Teixeiraass/ground_guard_be/mqtt/client"
	"github.com/google/uuid"
)

const (
	controlTopic  = "$CONTROL/dynamic-security/v1"
	responseTopic = "$CONTROL/dynamic-security/v1/response"

	// DeviceRole is created by scripts/mqtt-init.sh: publish only to the
	// device's own telemetry/state/events, read only its own commands.
	DeviceRole = "device"

	defaultTimeout = 5 * time.Second
)

var (
	ErrUnavailable = errors.New("mqtt credential service unavailable")
	// ErrInvalidDeviceUID guards the broker itself: device accounts are
	// created, replaced and deleted with the API's admin rights, so the
	// username must be a hardware UID and nothing else. Without this check a
	// caller able to choose the name could delete the API's own account.
	ErrInvalidDeviceUID = errors.New("device uid must be 12 uppercase hexadecimal characters")
)

var deviceUIDPattern = regexp.MustCompile(`^[0-9A-F]{12}$`)

// CredentialManager gives a device (username = client id = its UID) a
// broker password.
type CredentialManager interface {
	SetDeviceCredentials(ctx context.Context, deviceUID, password string) error
	// DeleteDeviceCredentials removes the device's broker account (and
	// disconnects it). Deleting an account that doesn't exist is not an error.
	DeleteDeviceCredentials(ctx context.Context, deviceUID string) error
}

// NewManager returns a manager bound to the API's broker connection, or a
// no-op when MQTT is disabled (tests, local runs without a broker).
func NewManager(c client.Client) CredentialManager {
	if c == nil {
		return Noop{}
	}
	if _, ok := c.(*client.NoopClient); ok {
		return Noop{}
	}
	return &Manager{client: c, timeout: defaultTimeout, pending: map[string]chan response{}}
}

type Noop struct{}

func (Noop) SetDeviceCredentials(_ context.Context, deviceUID, _ string) error {
	return validateDeviceUID(deviceUID)
}

func (Noop) DeleteDeviceCredentials(_ context.Context, deviceUID string) error {
	return validateDeviceUID(deviceUID)
}

func validateDeviceUID(deviceUID string) error {
	if !deviceUIDPattern.MatchString(deviceUID) {
		return ErrInvalidDeviceUID
	}
	return nil
}

type Manager struct {
	client  client.Client
	timeout time.Duration

	mu      sync.Mutex
	pending map[string]chan response
}

type command struct {
	Command  string `json:"command"`
	Username string `json:"username"`
	Password string `json:"password,omitempty"`
	ClientID string `json:"clientid,omitempty"`
	Roles    []role `json:"roles,omitempty"`
}

type role struct {
	Rolename string `json:"rolename"`
}

type response struct {
	Command         string `json:"command"`
	Error           string `json:"error"`
	CorrelationData string `json:"correlationData"`
}

// SetDeviceCredentials creates the device's broker user, or replaces it when
// it already exists. The client id is pinned to the UID so a valid password
// can't be used to connect under another device's id.
//
// Replacing (delete + create) rather than editing in place guarantees the
// exact id binding and role, and the delete disconnects any session still
// logged in with the old password.
func (m *Manager) SetDeviceCredentials(ctx context.Context, deviceUID, password string) error {
	if err := validateDeviceUID(deviceUID); err != nil {
		return err
	}
	create := command{
		Command:  "createClient",
		Username: deviceUID,
		Password: password,
		ClientID: deviceUID,
		Roles:    []role{{Rolename: DeviceRole}},
	}
	err := m.run(ctx, create)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "already exists") {
		return err
	}
	if err := m.run(ctx, command{Command: "deleteClient", Username: deviceUID}); err != nil {
		return err
	}
	return m.run(ctx, create)
}

func (m *Manager) DeleteDeviceCredentials(ctx context.Context, deviceUID string) error {
	if err := validateDeviceUID(deviceUID); err != nil {
		return err
	}
	err := m.run(ctx, command{Command: "deleteClient", Username: deviceUID})
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "not found") {
		return nil
	}
	return err
}

func (m *Manager) run(ctx context.Context, cmd command) error {
	return m.send(ctx, cmd)
}

// send publishes one command and waits for its response, matched by
// correlationData.
func (m *Manager) send(ctx context.Context, cmd any) error {
	if err := m.ensureSubscribed(); err != nil {
		return err
	}

	correlation := uuid.NewString()
	var body map[string]any
	raw, err := json.Marshal(cmd)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return err
	}
	body["correlationData"] = correlation

	payload, err := json.Marshal(map[string]any{"commands": []any{body}})
	if err != nil {
		return err
	}

	ch := make(chan response, 1)
	m.mu.Lock()
	m.pending[correlation] = ch
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.pending, correlation)
		m.mu.Unlock()
	}()

	if err := m.client.Publish(controlTopic, payload); err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}

	timer := time.NewTimer(m.timeout)
	defer timer.Stop()
	select {
	case resp := <-ch:
		if resp.Error != "" {
			return fmt.Errorf("dynsec %s: %s", resp.Command, resp.Error)
		}
		return nil
	case <-timer.C:
		return fmt.Errorf("%w: no response from broker (is the dynamic-security plugin loaded?)", ErrUnavailable)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ensureSubscribed subscribes to the response topic. It runs on every call
// rather than once: the API connects with a clean session, so after a
// reconnect the broker has forgotten earlier subscriptions.
func (m *Manager) ensureSubscribed() error {
	if err := m.client.Subscribe(responseTopic, m.handleResponse); err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return nil
}

func (m *Manager) handleResponse(_ string, payload []byte) {
	var msg struct {
		Responses []response `json:"responses"`
	}
	if json.Unmarshal(payload, &msg) != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range msg.Responses {
		if ch, ok := m.pending[r.CorrelationData]; ok {
			select {
			case ch <- r:
			default:
			}
		}
	}
}
