package matrix

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/mxpv/podsync/pkg/model"
	"github.com/stretchr/testify/require"
)

func testConfig() Config {
	return Config{Enabled: true, ServerURL: "https://matrix.example", RoomID: "!room:example", OwnerID: "@owner:example", FeedID: "personal"}
}

func TestConfig(t *testing.T) {
	cfg := testConfig()
	require.NoError(t, cfg.Validate("test-token"))
	require.ErrorContains(t, cfg.Validate(""), "PODSYNC_MATRIX_ACCESS_TOKEN")
	for _, change := range []func(*Config){
		func(c *Config) { c.ServerURL = "http://matrix.example" },
		func(c *Config) { c.ServerURL = "https://user:pass@matrix.example" },
		func(c *Config) { c.RoomID = "#room:example" },
		func(c *Config) { c.OwnerID = "" },
		func(c *Config) { c.FeedID = "ordinary-feed" },
		func(c *Config) { c.Format = "mp4" },
		func(c *Config) { c.AudioQuality = "medium" },
		func(c *Config) { c.MaxHeight = -1 },
	} {
		bad := cfg
		change(&bad)
		require.Error(t, bad.Validate("test-token"))
	}
}

type addFunc func(ctx context.Context, feedID, source, format, quality string, maxHeight int, submissionID string) (*model.Episode, error)

func (fn addFunc) AddURLOnce(ctx context.Context, feedID, source, format, quality string, maxHeight int, submissionID string) (*model.Episode, error) {
	return fn(ctx, feedID, source, format, quality, maxHeight, submissionID)
}

func TestSyncSkipsHistoryAndOnlyAcceptsOwnerLinkInConfiguredRoom(t *testing.T) {
	const events = `[
		{"event_id":"$other-user","sender":"@stranger:example","type":"m.room.message","content":{"msgtype":"m.text","body":"https://example.org/a"}},
		{"event_id":"$enc","sender":"@owner:example","type":"m.room.encrypted","content":{"msgtype":"m.text","body":"https://example.org/a"}},
		{"event_id":"$edit","sender":"@owner:example","type":"m.room.message","content":{"msgtype":"m.text","body":"https://example.org/a","m.relates_to":{"rel_type":"m.replace"}}},
		{"event_id":"$text","sender":"@owner:example","type":"m.room.message","content":{"msgtype":"m.text","body":"text https://example.org/a"}},
		{"event_id":"$login","sender":"@owner:example","type":"m.room.message","content":{"msgtype":"m.text","body":"https://user:pass@example.org/a"}},
		{"event_id":"$ok","sender":"@owner:example","type":"m.room.message","content":{"msgtype":"m.text","body":" https://example.org/a.mp3 "}}
	]`
	cfg := testConfig()
	var sent atomic.Int32
	var added int
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing bearer token")
		}
		switch r.Method {
		case http.MethodGet:
			if r.URL.Path != "/_matrix/client/v3/sync" || !json.Valid([]byte(r.URL.Query().Get("filter"))) {
				t.Errorf("unexpected sync request: %s", r.URL.Path)
			}
			next := "first"
			if r.URL.Query().Has("since") {
				if r.URL.Query().Get("since") != "first" || r.URL.Query().Get("timeout") != "25000" {
					t.Error("unexpected incremental sync query")
				}
				next = "second"
			}
			_, _ = w.Write([]byte(`{"next_batch":"` + next + `","rooms":{"join":{"!room:example":{"timeline":{"events":` + events + `}},"!other:example":{"timeline":{"events":` + events + `}}}}}`))
		case http.MethodPut:
			var reply map[string]string
			if err := json.NewDecoder(r.Body).Decode(&reply); err != nil {
				t.Error(err)
			}
			if r.URL.Path != "/_matrix/client/v3/rooms/!room:example/send/m.room.message/podsync-"+digest("$ok") || reply["msgtype"] != "m.notice" || reply["body"] != "Queued in personal. Episode ID: episode-1" {
				t.Errorf("unexpected confirmation: %s %+v", r.URL.Path, reply)
			}
			sent.Add(1)
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	}))
	defer server.Close()
	cfg.ServerURL = server.URL
	statePath := filepath.Join(t.TempDir(), "matrix-state.json")
	bot := New(cfg, "test-token", statePath, addFunc(func(_ context.Context, id, url, format, quality string, maxHeight int, key string) (*model.Episode, error) {
		added++
		require.Equal(t, "high", quality)
		require.Zero(t, maxHeight)
		require.Equal(t, []string{"personal", "https://example.org/a.mp3", "audio", "matrix:$ok"}, []string{id, url, format, key})
		return &model.Episode{ID: "episode-1"}, nil
	}))
	bot.client.Transport = server.Client().Transport
	first, err := bot.poll(context.Background(), "")
	require.NoError(t, err)
	require.Zero(t, added)
	require.NoError(t, bot.save(first))
	cursor, err := New(cfg, "test-token", statePath, nil).load()
	require.NoError(t, err)
	require.Equal(t, "first", cursor)
	data, err := os.ReadFile(statePath)
	require.NoError(t, err)
	require.NotContains(t, string(data), "test-token")
	cursor, err = New(cfg, "different-token", statePath, nil).load()
	require.NoError(t, err)
	require.Empty(t, cursor)
	second, err := bot.poll(context.Background(), first)
	require.NoError(t, err)
	require.Equal(t, "second", second)
	require.Equal(t, 1, added)
	require.EqualValues(t, 1, sent.Load())
}

func TestLinkUsesSelectedQualityForFormat(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	for _, tc := range []struct {
		format, wantQuality string
		wantHeight          int
	}{{"audio", "low", 0}, {"video", "high", 1080}} {
		t.Run(tc.format, func(t *testing.T) {
			cfg := testConfig()
			cfg.ServerURL, cfg.Format, cfg.AudioQuality, cfg.MaxHeight = server.URL, tc.format, "low", 1080
			called := false
			bot := New(cfg, "test-token", "", addFunc(func(_ context.Context, _, _, format, quality string, maxHeight int, _ string) (*model.Episode, error) {
				called = true
				require.Equal(t, tc.format, format)
				require.Equal(t, tc.wantQuality, quality)
				require.Equal(t, tc.wantHeight, maxHeight)
				return &model.Episode{ID: "queued"}, nil
			}))
			bot.client.Transport = server.Client().Transport
			event := roomEvent{ID: "$test", Sender: cfg.OwnerID, Type: "m.room.message"}
			event.Content.Type, event.Content.Body = "m.text", "https://example.org/media"
			bot.handle(context.Background(), event)
			require.True(t, called)
		})
	}
}

func TestCheckRoom(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/_matrix/client/v3/account/whoami":
			_, _ = w.Write([]byte(`{"user_id":"@bot:example"}`))
		case "/_matrix/client/v3/joined_rooms":
			_, _ = w.Write([]byte(`{"joined_rooms":["!room:example"]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	cfg := testConfig()
	cfg.ServerURL = server.URL
	bot := New(cfg, "test-token", "", nil)
	bot.client.Transport = server.Client().Transport
	require.NoError(t, bot.CheckRoom(context.Background()))
	bot.cfg.RoomID = "!other:example"
	require.ErrorContains(t, bot.CheckRoom(context.Background()), "must join")
	bot.cfg.OwnerID = "@bot:example"
	require.ErrorContains(t, bot.CheckRoom(context.Background()), "dedicated bot account")
	bot.token = "wrong-token"
	require.ErrorContains(t, bot.CheckRoom(context.Background()), "HTTP 401")
}

func TestRequestDoesNotFollowRedirect(t *testing.T) {
	target := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("Matrix request followed a redirect")
	}))
	defer target.Close()
	redirect := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	cfg := testConfig()
	cfg.ServerURL = redirect.URL
	bot := New(cfg, "test-token", "", nil)
	bot.client.Transport = redirect.Client().Transport
	_, err := bot.poll(context.Background(), "")
	require.ErrorContains(t, err, "HTTP 307")
}
