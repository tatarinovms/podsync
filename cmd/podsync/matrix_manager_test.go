package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mxpv/podsync/pkg/matrix"
	"github.com/mxpv/podsync/services/web"
	"github.com/pelletier/go-toml"
	"github.com/stretchr/testify/require"
)

func TestMatrixConfigureAndReplacePoller(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	path := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(path, []byte("[server]\nport = 9999\n"), 0644))
	started := make(chan string, 2)
	stopped := make(chan string, 2)
	m := &matrixManager{
		ctx: ctx,
		app: &AppFeedManager{cfg: &Config{}, configPath: path},
		run: func(ctx context.Context, cfg matrix.Config, token string) {
			started <- cfg.RoomID + ":" + token
			<-ctx.Done()
			stopped <- cfg.RoomID
		},
		check: func(context.Context, matrix.Config, string) error { return nil },
	}
	t.Cleanup(func() { m.stopLocked() })
	next := func(ch <-chan string) string {
		t.Helper()
		select {
		case value := <-ch:
			return value
		case <-time.After(time.Second):
			t.Fatal("poller did not change")
			return ""
		}
	}
	enabled := true
	homeserver, room, owner, feed, token := "https://matrix.example", "!room:example", "@you:example", "personal", "secret"
	quality, maxHeight := "low", 720
	status, err := m.Configure(ctx, web.MatrixConfigUpdate{Enabled: &enabled, Homeserver: &homeserver, RoomID: &room, OwnerID: &owner, FeedID: &feed, AudioQuality: &quality, MaxHeight: &maxHeight, AccessToken: &token})
	require.NoError(t, err)
	require.Equal(t, "config", status.TokenSource)
	require.Equal(t, room+":secret", next(started))
	tree, err := toml.LoadFile(path)
	require.NoError(t, err)
	require.Equal(t, int64(9999), tree.Get("server.port"))
	require.Equal(t, token, tree.Get("matrix.access_token"))
	require.Equal(t, quality, status.AudioQuality)
	require.Equal(t, maxHeight, status.MaxHeight)
	require.Equal(t, quality, tree.Get("matrix.audio_quality"))
	require.EqualValues(t, maxHeight, tree.Get("matrix.max_height"))
	fi, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), fi.Mode().Perm())

	otherRoom := "!new:example"
	checkErr := errors.New("bot did not join the room")
	m.check = func(context.Context, matrix.Config, string) error { return checkErr }
	_, err = m.Configure(ctx, web.MatrixConfigUpdate{RoomID: &otherRoom})
	require.ErrorIs(t, err, checkErr)
	require.Equal(t, room, m.Status().RoomID)
	m.check = func(context.Context, matrix.Config, string) error { return nil }

	m.app.configPath = filepath.Join(t.TempDir(), "missing.toml")
	_, err = m.Configure(ctx, web.MatrixConfigUpdate{RoomID: &otherRoom})
	require.ErrorContains(t, err, "load config")
	require.Equal(t, room, m.Status().RoomID)
	select {
	case <-stopped:
		t.Fatal("poller stopped after a failed configuration")
	default:
	}
	m.app.configPath = path
	otherHome := "https://other.example"
	_, err = m.Configure(ctx, web.MatrixConfigUpdate{Homeserver: &otherHome})
	require.ErrorContains(t, err, "new access token")

	status, err = m.Configure(ctx, web.MatrixConfigUpdate{RoomID: &otherRoom})
	require.NoError(t, err)
	require.Equal(t, room, next(stopped))
	require.Equal(t, otherRoom+":secret", next(started))
	require.Equal(t, otherRoom, status.RoomID)

	enabled, token = false, ""
	status, err = m.Configure(ctx, web.MatrixConfigUpdate{Enabled: &enabled, AccessToken: &token})
	require.NoError(t, err)
	require.Equal(t, otherRoom, next(stopped))
	require.False(t, status.Enabled)
	require.Equal(t, "none", status.TokenSource)
	tree, err = toml.LoadFile(path)
	require.NoError(t, err)
	require.False(t, tree.Has("matrix.access_token"))
}

type fakeMatrixPasswordClient struct {
	token    string
	revoked  string
	loginErr error
}

func (f *fakeMatrixPasswordClient) LoginWithPassword(_ context.Context, user, password string) (string, error) {
	if user != "@bot:example" || password != "test-password" {
		return "", errors.New("bad login")
	}
	return f.token, f.loginErr
}

func (f *fakeMatrixPasswordClient) LogoutSession(_ context.Context, token string) error {
	f.revoked = token
	return nil
}

func TestMatrixPasswordLoginPersistsOnlyToken(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(path, []byte("[server]\nport = 9999\n"), 0600))
	client := &fakeMatrixPasswordClient{token: "new-session"}
	home := "https://matrix.example"
	m := &matrixManager{
		ctx: ctx,
		app: &AppFeedManager{cfg: &Config{}, configPath: path},
		passwordClient: func(cfg matrix.Config) matrixPasswordClient {
			require.Equal(t, home, cfg.ServerURL)
			return client
		},
	}
	req := web.MatrixLoginRequest{User: "@bot:example", Password: "test-password", Settings: web.MatrixConfigUpdate{Homeserver: &home}}
	status, err := m.Login(ctx, req)
	require.NoError(t, err)
	require.Equal(t, "config", status.TokenSource)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(raw), "new-session")
	require.NotContains(t, string(raw), "test-password")
	require.NotContains(t, string(raw), "@bot:example")

	client.token = ""
	client.loginErr = errors.New("Matrix password sign-in failed: Matrix homeserver returned HTTP 403")
	_, err = m.Login(ctx, req)
	require.ErrorIs(t, err, client.loginErr)
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, raw, after)
	require.Equal(t, "new-session", m.current().AccessToken)
	require.Empty(t, client.revoked)

	client.loginErr = nil
	client.token = "another-session"
	m.app.configPath = filepath.Join(t.TempDir(), "missing.toml")
	_, err = m.Login(ctx, req)
	require.ErrorContains(t, err, "load config")
	require.Equal(t, "another-session", client.revoked)
	require.Equal(t, "new-session", m.current().AccessToken)

	m.envToken = "from-env"
	_, err = m.Login(ctx, req)
	require.ErrorContains(t, err, "PODSYNC_MATRIX_ACCESS_TOKEN")
}

func TestMatrixProtectsEnvironmentToken(t *testing.T) {
	ctx := context.Background()
	m := &matrixManager{
		ctx: ctx, envToken: "from-env",
		app: &AppFeedManager{cfg: &Config{Matrix: matrix.Config{ServerURL: "https://matrix.example", AccessToken: "stored"}}},
	}
	token, server := "replacement", "https://other.example"
	for _, update := range []web.MatrixConfigUpdate{{AccessToken: &token}, {Homeserver: &server}} {
		_, err := m.Configure(ctx, update)
		require.ErrorContains(t, err, "PODSYNC_MATRIX_ACCESS_TOKEN")
	}
	require.Equal(t, "env", m.Status().TokenSource)
}
