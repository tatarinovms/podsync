package matrix

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoginWithPasswordCreatesSeparateDevice(t *testing.T) {
	const password = " example password "
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("unexpected method %s", r.Method)
		}
		switch r.URL.Path {
		case "/_matrix/client/v3/login":
			if r.Header.Get("Authorization") != "" {
				t.Error("login sent an existing authorization header")
			}
			var body struct {
				Type       string            `json:"type"`
				Identifier map[string]string `json:"identifier"`
				Password   string            `json:"password"`
				DeviceName string            `json:"initial_device_display_name"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error("invalid login body")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if body.Type != "m.login.password" || body.Identifier["type"] != "m.id.user" || body.Identifier["user"] != "@bot:example" || body.DeviceName != "Podsync" {
				t.Error("incorrect Matrix login payload")
			}
			if body.Password != password {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"sensitive echo"}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"new-session-token"}`))
		case "/_matrix/client/v3/logout":
			if r.Header.Get("Authorization") != "Bearer new-session-token" {
				t.Error("logout did not use the new session token")
			}
		default:
			t.Errorf("unexpected request path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	bot := New(Config{ServerURL: server.URL}, "previous-session", "", nil)
	bot.client.Transport = server.Client().Transport
	ctx := context.Background()
	token, err := bot.LoginWithPassword(ctx, "@bot:example", password)
	require.NoError(t, err)
	require.Equal(t, "new-session-token", token)
	require.Equal(t, "previous-session", bot.token)
	require.NoError(t, bot.LogoutSession(ctx, token))
	_, err = bot.LoginWithPassword(ctx, "@bot:example", "wrong-password")
	require.ErrorContains(t, err, "HTTP 403")
	require.NotContains(t, err.Error(), "sensitive echo")
	require.NotContains(t, err.Error(), "wrong-password")
}
