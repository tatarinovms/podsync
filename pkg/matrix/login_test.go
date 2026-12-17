package matrix

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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

func TestLoginWithPasswordFailureDiagnostics(t *testing.T) {
	const password = " reflected-password "
	const previousToken = "reflected-session-token"
	matrixError := func(code string) string {
		return `{"errcode":` + mustJSON(code) + `,"error":` + mustJSON(password+previousToken) + `}`
	}
	for _, tc := range []struct {
		name   string
		status int
		body   string
		hint   string
	}{
		{"forbidden", 403, matrixError("M_FORBIDDEN"), "; the homeserver refused the bot credentials or account; verify the bot's Matrix ID and account status"},
		{"deactivated", 403, matrixError("M_USER_DEACTIVATED"), "; the bot account is deactivated; contact the homeserver administrator"},
		{"rate limited", 429, matrixError("M_LIMIT_EXCEEDED"), "; the homeserver is rate limiting sign-in; wait before trying again"},
		{"unrecognized", 400, matrixError("M_UNRECOGNIZED"), "; the homeserver did not recognize the password sign-in request; check the homeserver URL or use an access token if password sign-in is unavailable"},
		{"unknown code", 403, matrixError("M_UNKNOWN_" + password + previousToken), ""},
		{"missing code", 403, `{"error":` + mustJSON(password+previousToken) + `}`, ""},
		{"wrong code type", 403, `{"errcode":["M_FORBIDDEN",` + mustJSON(password+previousToken) + `]}`, ""},
		{"malformed JSON", 403, matrixError("M_FORBIDDEN") + password + previousToken, ""},
		{"oversized with valid prefix", 403, matrixError("M_FORBIDDEN") + strings.Repeat(" ", 64<<10) + password + previousToken, ""},
		{"non-JSON", 502, "<html>" + password + previousToken + "</html>", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != http.MethodPost || r.URL.Path != "/_matrix/client/v3/login" || r.Header.Get("Authorization") != "" {
					t.Error("unexpected login request")
				}
				var payload struct {
					Identifier map[string]string `json:"identifier"`
					Password   string            `json:"password"`
				}
				if json.NewDecoder(r.Body).Decode(&payload) != nil || payload.Password != password || payload.Identifier["user"] != "@bot:example" {
					t.Error("login changed the supplied credentials")
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			bot := New(Config{ServerURL: server.URL}, previousToken, "", nil)
			bot.client.Transport = server.Client().Transport

			token, err := bot.LoginWithPassword(context.Background(), "@bot:example", password)
			require.Empty(t, token)
			require.Equal(t, previousToken, bot.token)
			require.EqualValues(t, 1, requests.Load())
			require.EqualError(t, err, fmt.Sprintf("Matrix password sign-in failed: Matrix homeserver returned HTTP %d%s", tc.status, tc.hint))
		})
	}
}

func TestLoginWithPasswordStalledErrorBody(t *testing.T) {
	requestCanceled := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(requestCanceled)
	}))
	defer server.Close()
	bot := New(Config{ServerURL: server.URL}, "", "", nil)
	bot.client.Transport = server.Client().Transport

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	start := time.Now()
	token, err := bot.LoginWithPassword(ctx, "@bot:example", "example-password")
	require.Empty(t, token)
	require.EqualError(t, err, "Matrix password sign-in failed: Matrix homeserver returned HTTP 403")
	require.Less(t, time.Since(start), 2*time.Second, "diagnostic read waited for the caller deadline")
	require.NoError(t, ctx.Err())
	select {
	case <-requestCanceled:
	case <-time.After(time.Second):
		t.Fatal("server request was not canceled")
	}
}

func TestLoginWithPasswordUnfinishedHTTP2ErrorBody(t *testing.T) {
	for _, tc := range []struct {
		name         string
		body         string
		callerCancel bool
	}{
		{"oversized", `{"errcode":"M_LIMIT_EXCEEDED"}` + strings.Repeat(" ", 64<<10), false},
		{"caller cancellation", `{"errcode":`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requestCanceled := make(chan struct{})
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.ProtoMajor != 2 {
					t.Errorf("expected HTTP/2, got %s", r.Proto)
				}
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, tc.body)
				w.(http.Flusher).Flush()
				<-r.Context().Done()
				close(requestCanceled)
			}))
			server.EnableHTTP2 = true
			server.StartTLS()
			defer server.Close()
			defer server.CloseClientConnections()

			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			bot := New(Config{ServerURL: server.URL}, "", "", nil)
			transport := server.Client().Transport
			bot.client.Transport = loginRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				resp, err := transport.RoundTrip(req)
				if err != nil {
					return nil, err
				}
				// The real transport can cancel the stream in Close itself. Observe
				// the ordering without changing its Close behavior.
				body := &loginTestBody{ReadCloser: resp.Body, beforeClose: func() {
					if req.Context().Err() != context.Canceled {
						t.Error("request context was not canceled before closing the body")
					}
				}}
				if tc.callerCancel {
					body.afterRead = cancel
				}
				resp.Body = body
				return resp, nil
			})

			token, err := bot.LoginWithPassword(ctx, "@bot:example", "example-password")
			require.Empty(t, token)
			require.EqualError(t, err, "Matrix password sign-in failed: Matrix homeserver returned HTTP 429")
			if tc.callerCancel {
				require.ErrorIs(t, ctx.Err(), context.Canceled)
			} else {
				require.NoError(t, ctx.Err())
			}
			select {
			case <-requestCanceled:
			case <-time.After(time.Second):
				t.Fatal("server request was not canceled")
			}
		})
	}
}

type loginRoundTripFunc func(*http.Request) (*http.Response, error)

func (f loginRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type loginTestBody struct {
	io.ReadCloser
	afterRead, beforeClose func()
}

func (b *loginTestBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 && b.afterRead != nil {
		b.afterRead()
	}
	return n, err
}

func (b *loginTestBody) Close() error {
	b.beforeClose()
	return b.ReadCloser.Close()
}

func TestLoginWithPasswordDoesNotFollowRedirect(t *testing.T) {
	target := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("login followed a redirect that could forward credentials")
	}))
	defer target.Close()
	redirect := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", target.URL+"/reflected-password")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	bot := New(Config{ServerURL: redirect.URL}, "previous-session", "", nil)
	bot.client.Transport = redirect.Client().Transport

	token, err := bot.LoginWithPassword(context.Background(), "@bot:example", "reflected-password")
	require.Empty(t, token)
	require.ErrorContains(t, err, "HTTP 307")
	require.NotContains(t, err.Error(), "reflected-password")
}
