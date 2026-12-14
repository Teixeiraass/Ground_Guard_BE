package dynsec

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Teixeiraass/ground_guard_be/mqtt/client"
	"github.com/stretchr/testify/require"
)

// fakeBroker answers dynsec commands the way Mosquitto does.
type fakeBroker struct {
	mu       sync.Mutex
	handler  client.MessageHandler
	commands []map[string]any
	reply    func(cmd map[string]any) string // error text, "" = ok
	silent   bool
}

func (f *fakeBroker) Publish(topic string, payload []byte) error {
	var msg struct {
		Commands []map[string]any `json:"commands"`
	}
	if err := json.Unmarshal(payload, &msg); err != nil {
		return err
	}
	f.mu.Lock()
	f.commands = append(f.commands, msg.Commands...)
	h := f.handler
	f.mu.Unlock()
	if f.silent {
		return nil
	}
	for _, c := range msg.Commands {
		resp := map[string]any{"command": c["command"], "correlationData": c["correlationData"]}
		if errText := f.reply(c); errText != "" {
			resp["error"] = errText
		}
		raw, _ := json.Marshal(map[string]any{"responses": []any{resp}})
		go h(responseTopic, raw)
	}
	return nil
}

func (f *fakeBroker) Subscribe(topic string, handler client.MessageHandler) error {
	if topic != responseTopic {
		return errors.New("unexpected topic " + topic)
	}
	f.mu.Lock()
	f.handler = handler
	f.mu.Unlock()
	return nil
}

func (f *fakeBroker) Close()              {}
func (f *fakeBroker) TopicPrefix() string { return "ground-guard" }

func (f *fakeBroker) names() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.commands))
	for _, c := range f.commands {
		out = append(out, c["command"].(string))
	}
	return out
}

func TestNewManagerIsNoopWithoutBroker(t *testing.T) {
	require.IsType(t, Noop{}, NewManager(client.NewNoopClient()))
	require.IsType(t, Noop{}, NewManager(nil))
	require.NoError(t, Noop{}.SetDeviceCredentials(context.Background(), "AABBCCDDEEFF", "x"))
}

func TestSetDeviceCredentialsCreatesPinnedClient(t *testing.T) {
	broker := &fakeBroker{reply: func(map[string]any) string { return "" }}
	m := NewManager(broker)

	require.NoError(t, m.SetDeviceCredentials(context.Background(), "AABBCCDDEEFF", "s3cret"))

	require.Equal(t, []string{"createClient"}, broker.names())
	cmd := broker.commands[0]
	require.Equal(t, "AABBCCDDEEFF", cmd["username"])
	require.Equal(t, "AABBCCDDEEFF", cmd["clientid"], "client id must be pinned to the UID")
	require.Equal(t, "s3cret", cmd["password"])
	require.Equal(t, []any{map[string]any{"rolename": DeviceRole}}, cmd["roles"])
}

func TestSetDeviceCredentialsRotatesExistingClient(t *testing.T) {
	exists := true
	broker := &fakeBroker{reply: func(c map[string]any) string {
		switch c["command"] {
		case "createClient":
			if exists {
				return "Client already exists"
			}
		case "deleteClient":
			exists = false
		}
		return ""
	}}
	m := NewManager(broker)

	require.NoError(t, m.SetDeviceCredentials(context.Background(), "AABBCCDDEEFF", "new"))
	require.Equal(t, []string{"createClient", "deleteClient", "createClient"}, broker.names())
	recreated := broker.commands[2]
	require.Equal(t, "new", recreated["password"])
	require.Equal(t, "AABBCCDDEEFF", recreated["clientid"])
	require.Equal(t, []any{map[string]any{"rolename": DeviceRole}}, recreated["roles"])
}

func TestSetDeviceCredentialsPropagatesBrokerErrors(t *testing.T) {
	broker := &fakeBroker{reply: func(map[string]any) string { return "Permission denied" }}
	err := NewManager(broker).SetDeviceCredentials(context.Background(), "AABBCCDDEEFF", "x")
	require.ErrorContains(t, err, "Permission denied")
}

func TestSetDeviceCredentialsTimesOutWithoutPlugin(t *testing.T) {
	broker := &fakeBroker{silent: true}
	m := NewManager(broker).(*Manager)
	m.timeout = 50 * time.Millisecond

	err := m.SetDeviceCredentials(context.Background(), "AABBCCDDEEFF", "x")
	require.ErrorIs(t, err, ErrUnavailable)
}

// The critical bug this guards: the API talks to the broker as an admin,
// and "already exists" used to be answered with delete + create. A caller
// able to pick the username could name the API's own account and have it
// deleted. Only hardware UIDs may ever reach the broker.
func TestOnlyHardwareUIDsReachTheBroker(t *testing.T) {
	broker := &fakeBroker{reply: func(c map[string]any) string {
		if c["command"] == "createClient" {
			return "Client already exists"
		}
		return ""
	}}
	m := NewManager(broker)

	for _, name := range []string{
		"ground-guard-api", "admin", "", "+", "#", "$SYS",
		"aabbccddeeff",  // lowercase: the UID is normalized before it gets here
		"AABBCCDDEEF",   // too short
		"AABBCCDDEEFFA", // too long
		"AABBCCDDEEFG",  // not hex
		"AABBCCDDEEFF/x",
	} {
		require.ErrorIs(t, m.SetDeviceCredentials(context.Background(), name, "password"), ErrInvalidDeviceUID, name)
		require.ErrorIs(t, m.DeleteDeviceCredentials(context.Background(), name), ErrInvalidDeviceUID, name)
		require.ErrorIs(t, Noop{}.SetDeviceCredentials(context.Background(), name, "password"), ErrInvalidDeviceUID, name)
	}

	require.Empty(t, broker.names(), "nothing may be sent to the broker for a name that is not a device UID")
}

func TestDeleteDeviceCredentialsRemovesTheClient(t *testing.T) {
	broker := &fakeBroker{reply: func(map[string]any) string { return "" }}

	require.NoError(t, NewManager(broker).DeleteDeviceCredentials(context.Background(), "AABBCCDDEEFF"))

	require.Equal(t, []string{"deleteClient"}, broker.names())
	require.Equal(t, "AABBCCDDEEFF", broker.commands[0]["username"])
}

func TestDeletingAnUnknownClientIsNotAnError(t *testing.T) {
	broker := &fakeBroker{reply: func(map[string]any) string { return "Client not found" }}
	require.NoError(t, NewManager(broker).DeleteDeviceCredentials(context.Background(), "AABBCCDDEEFF"))
}

func TestDeleteDeviceCredentialsPropagatesOtherErrors(t *testing.T) {
	broker := &fakeBroker{reply: func(map[string]any) string { return "Permission denied" }}
	err := NewManager(broker).DeleteDeviceCredentials(context.Background(), "AABBCCDDEEFF")
	require.ErrorContains(t, err, "Permission denied")
}
