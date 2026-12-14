//go:build e2e

package e2e

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	mqttgo "github.com/eclipse/paho.mqtt.golang"
	"github.com/stretchr/testify/require"
)

func connectRaw(t *testing.T, clientID, user, pass string) (mqttgo.Client, error) {
	t.Helper()
	return connectTo(t, cfg.MQTTBrokerURL, nil, clientID, user, pass)
}

func connectTo(t *testing.T, broker string, tlsCfg *tls.Config, clientID, user, pass string) (mqttgo.Client, error) {
	t.Helper()
	opts := mqttgo.NewClientOptions().AddBroker(broker).SetClientID(clientID).
		SetConnectTimeout(5 * time.Second).SetAutoReconnect(false).SetConnectRetry(false)
	if tlsCfg != nil {
		opts.SetTLSConfig(tlsCfg)
	}
	if user != "" {
		opts.SetUsername(user).SetPassword(pass)
	}
	c := mqttgo.NewClient(opts)
	tok := c.Connect()
	if !tok.WaitTimeout(5 * time.Second) {
		return nil, tok.Error()
	}
	if tok.Error() != nil {
		return nil, tok.Error()
	}
	t.Cleanup(func() { c.Disconnect(50) })
	return c, nil
}

// Every way of getting onto the broker without the right credentials.
func TestE2E_BrokerRequiresPerDeviceCredentials(t *testing.T) {
	owner := newUser(t)
	ctrl := claimController(t, owner)

	t.Run("anonymous clients are refused", func(t *testing.T) {
		_, err := connectRaw(t, randomDeviceUID(), "", "")
		require.Error(t, err)
	})

	t.Run("a device UID without its password is refused", func(t *testing.T) {
		_, err := connectRaw(t, ctrl.UID, ctrl.UID, "")
		require.Error(t, err)
		_, err = connectRaw(t, ctrl.UID, ctrl.UID, newDevicePassword())
		require.Error(t, err)
	})

	t.Run("a valid password can't be used under another client id", func(t *testing.T) {
		_, err := connectRaw(t, randomDeviceUID(), ctrl.UID, ctrl.Password)
		require.Error(t, err)
	})

	t.Run("wrong API password is refused", func(t *testing.T) {
		_, err := connectRaw(t, "impostor-"+randomHex(3), cfg.MQTTUsername, "wrong-password")
		require.Error(t, err)
	})

	t.Run("only the owner's claim sets a controller password", func(t *testing.T) {
		intruder := newUser(t)
		stolen := newDevicePassword()
		status, _ := intruder.api.do(http.MethodPut, "/controller-devices/claim/"+ctrl.UID,
			obj{"mqtt_password": stolen, "claim_token": newDevicePassword()})
		require.Equal(t, http.StatusConflict, status)
		_, err := connectRaw(t, ctrl.UID+"x", ctrl.UID, stolen)
		require.Error(t, err)
		_, err = connectRaw(t, ctrl.UID, ctrl.UID, stolen)
		require.Error(t, err, "the intruder's password must not have been registered")
	})

	t.Run("weak controller passwords are rejected", func(t *testing.T) {
		status, _ := owner.api.do(http.MethodPut, "/controller-devices/claim/"+ctrl.UID,
			obj{"mqtt_password": "123456", "claim_token": newDevicePassword()})
		require.Equal(t, http.StatusBadRequest, status)
	})

	t.Run("a sensor UID can't be taken over by registering again", func(t *testing.T) {
		uid := randomDeviceUID()
		first := newDevicePassword()
		register := func(pw string) int {
			status, _ := anonymous(t).do(http.MethodPost, "/devices/register", obj{
				"device_uid": uid, "name": "Sensor", "status": "ATIVO", "mqtt_password": pw,
			})
			return status
		}
		require.Equal(t, http.StatusOK, register(first))
		require.Equal(t, http.StatusOK, register(first), "the same sensor re-registering keeps working")
		require.Equal(t, http.StatusConflict, register(newDevicePassword()))

		newFakeFirmware(t, uid, first) // still the original password
	})
}

// Attacks from a device that does have valid credentials: it must stay
// confined to its own topics.
func TestE2E_DeviceIsConfinedToItsOwnTopics(t *testing.T) {
	owner := newUser(t)
	victim := claimController(t, owner)
	attacker := claimController(t, newUser(t))

	t.Run("can't snoop telemetry or other devices' commands", func(t *testing.T) {
		received := make(chan string, 16)
		for _, topic := range []string{topicPrefix + "/#", topicPrefix + "/devices/" + victim.UID + "/commands", topicPrefix + "/devices/+/commands"} {
			// Subscriptions outside the device's own commands are refused
			// (SUBACK failure) or, at worst, nothing is delivered.
			attacker.firmware.client.Subscribe(topic, 1, func(_ mqttgo.Client, m mqttgo.Message) { received <- m.Topic() }).
				WaitTimeout(5 * time.Second)
		}

		victim.firmware.publish("telemetry", obj{"status": "ONLINE"})
		owner.api.expect("PUT", "/controller-devices/pairing/"+victim.UID, nil, 200, nil)
		victim.firmware.awaitCommand("PAIRING_START") // the real device still gets it

		select {
		case topic := <-received:
			t.Fatalf("attacker received a message on %s", topic)
		case <-time.After(1500 * time.Millisecond):
		}
	})

	t.Run("can't send commands to a controller", func(t *testing.T) {
		forged, _ := json.Marshal(obj{"command_id": "00000000-0000-0000-0000-000000000001", "action": "START"})
		for _, target := range []string{victim.UID, attacker.UID} {
			attacker.firmware.client.Publish(topicPrefix+"/devices/"+target+"/commands", 1, false, forged).WaitTimeout(5 * time.Second)
		}

		select {
		case cmd := <-victim.firmware.commands:
			t.Fatalf("forged command reached the controller: %v", cmd)
		case <-time.After(1500 * time.Millisecond):
		}
	})

	t.Run("can't post state as another device", func(t *testing.T) {
		attacker.firmware.client.Publish(topicPrefix+"/devices/"+victim.UID+"/state", 1, false,
			[]byte(`{"status":"OFFLINE","is_online":false}`)).WaitTimeout(5 * time.Second)
		time.Sleep(1 * time.Second)
		var list []obj
		owner.api.expect("GET", "/controller-devices?page_id=1&page_size=10", nil, 200, &list)
		require.Equal(t, true, list[0]["is_online"], "fake OFFLINE from another device must be dropped")
	})
}

// Devices reach the broker over TLS on 8883, verifying the broker against
// the dev CA (scripts/mqtt-dev-certs.sh).
func TestE2E_DeviceConnectsOverTLS(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	caPath := filepath.Join(filepath.Dir(file), "..", "mqtt", "certs", "ca.crt")
	caPEM, err := os.ReadFile(caPath)
	if err != nil {
		t.Skipf("no dev CA at %s (run make mqtt-certs)", caPath)
	}
	pool := x509.NewCertPool()
	require.True(t, pool.AppendCertsFromPEM(caPEM))
	tlsCfg := &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS12}

	ctrl := claimController(t, newUser(t))

	c, err := connectTo(t, "ssl://localhost:8883", tlsCfg, ctrl.UID+"-tls", ctrl.UID, ctrl.Password)
	require.Error(t, err, "client id is still pinned over TLS")
	require.Nil(t, c)

	ctrl.firmware.client.Disconnect(50) // free the client id for the TLS session
	c, err = connectTo(t, "ssl://localhost:8883", tlsCfg, ctrl.UID, ctrl.UID, ctrl.Password)
	require.NoError(t, err)
	tok := c.Publish(topicPrefix+"/devices/"+ctrl.UID+"/telemetry", 1, false, []byte(`{"status":"ONLINE"}`))
	require.True(t, tok.WaitTimeout(5*time.Second))
	require.NoError(t, tok.Error())

	_, err = connectTo(t, "ssl://localhost:8883", &tls.Config{ServerName: "localhost", MinVersion: tls.VersionTLS12},
		ctrl.UID, ctrl.UID, ctrl.Password)
	require.Error(t, err, "a broker certificate not signed by a trusted CA must be rejected")
}
