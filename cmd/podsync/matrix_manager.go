package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/mxpv/podsync/pkg/matrix"
	"github.com/mxpv/podsync/services/web"
	"github.com/pelletier/go-toml"
)

// Matrix settings are stored before replacing the running poller. The shared
// config write lock serializes changes with the other settings and shutdown.
type matrixPasswordClient interface {
	LoginWithPassword(context.Context, string, string) (string, error)
	LogoutSession(context.Context, string) error
}

type matrixManager struct {
	app            *AppFeedManager
	ctx            context.Context
	envToken       string
	run            func(context.Context, matrix.Config, string)
	check          func(context.Context, matrix.Config, string) error
	passwordClient func(matrix.Config) matrixPasswordClient
	cancel         context.CancelFunc
	done           chan struct{}
}

func newMatrixManager(ctx context.Context, app *AppFeedManager, envToken, statePath string) *matrixManager {
	m := &matrixManager{
		app: app, ctx: ctx, envToken: envToken,
		passwordClient: func(cfg matrix.Config) matrixPasswordClient {
			return matrix.New(cfg, "", "", nil)
		},
		run: func(ctx context.Context, cfg matrix.Config, token string) {
			matrix.New(cfg, token, statePath, app.personalFeeds).Run(ctx)
		},
		check: func(ctx context.Context, cfg matrix.Config, token string) error {
			feeds, err := app.personalFeeds.List()
			if err != nil {
				return errors.New("could not read Personal Feeds")
			}
			for _, feed := range feeds {
				if feed.ID == cfg.FeedID {
					return matrix.New(cfg, token, statePath, app.personalFeeds).CheckRoom(ctx)
				}
			}
			return errors.New("select an existing Personal Feed")
		},
	}
	m.applyLocked(m.current())
	return m
}

func (m *matrixManager) current() matrix.Config {
	m.app.mu.RLock()
	defer m.app.mu.RUnlock()
	return m.app.cfg.Matrix
}

func (m *matrixManager) Status() web.MatrixStatus {
	cfg := m.current()
	status := web.MatrixStatus{Enabled: cfg.Enabled, RoomID: cfg.RoomID, OwnerID: cfg.OwnerID, FeedID: cfg.FeedID, Format: cfg.Format, AudioQuality: cfg.AudioQuality, MaxHeight: cfg.MaxHeight, TokenSource: "none"}
	if matrix.ValidateHomeserver(cfg.ServerURL) == nil {
		status.Homeserver = cfg.ServerURL
	}
	if status.Format == "" {
		status.Format = "audio"
	}
	if status.AudioQuality == "" {
		status.AudioQuality = "high"
	}
	if m.envToken != "" {
		status.TokenSource = "env"
	} else if cfg.AccessToken != "" {
		status.TokenSource = "config"
	}
	return status
}

func (m *matrixManager) Configure(ctx context.Context, update web.MatrixConfigUpdate) (web.MatrixStatus, error) {
	m.app.configWriteMu.Lock()
	defer m.app.configWriteMu.Unlock()
	return m.configureLocked(ctx, update)
}

func (m *matrixManager) Login(ctx context.Context, req web.MatrixLoginRequest) (web.MatrixStatus, error) {
	m.app.configWriteMu.Lock()
	defer m.app.configWriteMu.Unlock()

	if m.envToken != "" {
		return web.MatrixStatus{}, errors.New("password login is unavailable while PODSYNC_MATRIX_ACCESS_TOKEN is set")
	}
	if m.ctx.Err() != nil {
		return web.MatrixStatus{}, errors.New("Podsync is shutting down")
	}
	current := m.current()
	server := current.ServerURL
	if req.Settings.Homeserver != nil {
		server = strings.TrimRight(strings.TrimSpace(*req.Settings.Homeserver), "/")
	}
	if err := matrix.ValidateHomeserver(server); err != nil {
		return web.MatrixStatus{}, err
	}
	client := m.passwordClient(matrix.Config{ServerURL: server})
	loginCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	token, err := client.LoginWithPassword(loginCtx, strings.TrimSpace(req.User), req.Password)
	cancel()
	if err != nil {
		return web.MatrixStatus{}, err
	}
	req.Settings.AccessToken = &token
	status, err := m.configureLocked(ctx, req.Settings)
	if err != nil && token != current.AccessToken {
		// The new device was not saved; try to revoke only that session.
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if client.LogoutSession(cleanupCtx, token) != nil {
			return status, errors.New(err.Error() + "; could not revoke the new Matrix session; remove it from the bot account's devices")
		}
	}
	return status, err
}

func (m *matrixManager) configureLocked(ctx context.Context, update web.MatrixConfigUpdate) (web.MatrixStatus, error) {
	current := m.current()
	next := current
	if update.Enabled != nil {
		next.Enabled = *update.Enabled
	}
	if update.MaxHeight != nil {
		next.MaxHeight = *update.MaxHeight
	}
	if update.Homeserver != nil {
		next.ServerURL = strings.TrimRight(strings.TrimSpace(*update.Homeserver), "/")
	}
	for _, field := range []struct{ input, dest *string }{
		{update.RoomID, &next.RoomID}, {update.OwnerID, &next.OwnerID}, {update.FeedID, &next.FeedID}, {update.Format, &next.Format}, {update.AudioQuality, &next.AudioQuality}, {update.AccessToken, &next.AccessToken},
	} {
		if field.input != nil {
			*field.dest = strings.TrimSpace(*field.input)
		}
	}
	serverChanged := next.ServerURL != strings.TrimRight(current.ServerURL, "/")
	if m.envToken != "" && (serverChanged || update.AccessToken != nil) {
		return web.MatrixStatus{}, errors.New("with PODSYNC_MATRIX_ACCESS_TOKEN, change the token or homeserver in the server configuration and restart Podsync")
	}
	if serverChanged && current.AccessToken != "" && (update.AccessToken == nil || next.AccessToken == current.AccessToken) {
		return web.MatrixStatus{}, errors.New("enter a new access token or remove the saved token before changing the homeserver")
	}
	if next.ServerURL != "" {
		if err := matrix.ValidateHomeserver(next.ServerURL); err != nil {
			return web.MatrixStatus{}, err
		}
	}
	token := next.EffectiveToken(m.envToken)
	if err := next.Validate(token); err != nil {
		return web.MatrixStatus{}, err
	}
	if next.Enabled {
		checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := m.check(checkCtx, next, token)
		cancel()
		if err != nil {
			return web.MatrixStatus{}, err
		}
	}
	if next == current {
		return m.Status(), nil
	}
	if err := m.ctx.Err(); err != nil {
		return web.MatrixStatus{}, errors.New("Podsync is shutting down")
	}
	tree, err := toml.LoadFile(m.app.configPath)
	if err != nil {
		return web.MatrixStatus{}, errors.New("failed to load config file")
	}
	tree.Set("matrix.enabled", next.Enabled)
	tree.Set("matrix.homeserver", next.ServerURL)
	tree.Set("matrix.room_id", next.RoomID)
	tree.Set("matrix.owner_id", next.OwnerID)
	tree.Set("matrix.feed_id", next.FeedID)
	tree.Set("matrix.format", next.Format)
	tree.Set("matrix.audio_quality", next.AudioQuality)
	tree.Set("matrix.max_height", int64(next.MaxHeight))
	if next.AccessToken == "" {
		tree.Delete("matrix.access_token")
	} else {
		tree.Set("matrix.access_token", next.AccessToken)
	}
	if err := writeConfigTreeMode(m.app.configPath, tree, 0600); err != nil {
		return web.MatrixStatus{}, errors.New("failed to save config file")
	}
	m.app.mu.Lock()
	m.app.cfg.Matrix = next
	m.app.mu.Unlock()
	m.applyLocked(next)
	return m.Status(), nil
}

func (m *matrixManager) stopLocked() {
	if m.cancel != nil {
		m.cancel()
		<-m.done
		m.cancel = nil
	}
}

func (m *matrixManager) applyLocked(cfg matrix.Config) {
	m.stopLocked()
	if !cfg.Enabled || m.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(m.ctx)
	done := make(chan struct{})
	m.cancel, m.done = cancel, done
	go func() {
		defer close(done)
		m.run(ctx, cfg, cfg.EffectiveToken(m.envToken))
	}()
}

func (m *matrixManager) runUntilShutdown() error {
	<-m.ctx.Done()
	m.app.configWriteMu.Lock()
	defer m.app.configWriteMu.Unlock()
	m.applyLocked(matrix.Config{})
	return nil
}
