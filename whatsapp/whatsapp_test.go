package whatsapp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewWithoutCredentialsIsNoop(t *testing.T) {
	s := New(Config{})
	require.False(t, s.Enabled())
	require.ErrorIs(t, s.SendAlert(context.Background(), "+5511999998888", "t", "b"), ErrDisabled)
}

func TestSendAlertUsesTheTemplate(t *testing.T) {
	var got templateMessage
	var auth, path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, path = r.Header.Get("Authorization"), r.URL.Path
		require.NoError(t, json.NewDecoder(r.Body).Decode(&got))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s := New(Config{Token: "tok", PhoneNumberID: "123", BaseURL: srv.URL})
	require.True(t, s.Enabled())
	require.NoError(t, s.SendAlert(context.Background(), "+5511999998888", "Sensor offline", "Horta\nsem sinal  há 2 h"))

	require.Equal(t, "Bearer tok", auth)
	require.Equal(t, "/123/messages", path)
	require.Equal(t, "5511999998888", got.To)
	require.Equal(t, "ground_guard_alerta", got.Template.Name)
	require.Equal(t, "pt_BR", got.Template.Language.Code)
	params := got.Template.Components[0].Parameters
	require.Equal(t, "Sensor offline", params[0].Text)
	require.Equal(t, "Horta sem sinal há 2 h", params[1].Text, "new lines are not allowed in parameters")
}

func TestSendCodeFillsBodyAndButton(t *testing.T) {
	var got templateMessage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewDecoder(r.Body).Decode(&got))
	}))
	defer srv.Close()

	require.NoError(t, New(Config{Token: "t", PhoneNumberID: "1", BaseURL: srv.URL}).SendCode(context.Background(), "+551100000000", "482913"))
	require.Equal(t, "ground_guard_codigo", got.Template.Name)
	require.Len(t, got.Template.Components, 2)
	require.Equal(t, "482913", got.Template.Components[0].Parameters[0].Text)
	require.Equal(t, "button", got.Template.Components[1].Type)
	require.Equal(t, "482913", got.Template.Components[1].Parameters[0].Text)
}

func TestProviderErrorIsReported(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"message":"template not approved"}}`, http.StatusBadRequest)
	}))
	defer srv.Close()

	err := New(Config{Token: "t", PhoneNumberID: "1", BaseURL: srv.URL}).SendAlert(context.Background(), "+5511", "a", "b")
	require.Error(t, err)
	require.True(t, strings.Contains(err.Error(), "template not approved"))
}

func TestClipLimitsLength(t *testing.T) {
	require.Len(t, []rune(clip(strings.Repeat("a", 2000))), maxParamLen)
}
