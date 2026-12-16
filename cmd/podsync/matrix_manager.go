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
type matrixManager struct {
	app      *AppFeedManager
	ctx      context.Context
	envToken string
	run      func(context.Context, matrix.Config, string)
	check    func(context.Context, matrix.Config, string) error
	cancel   context.CancelFunc
	done     chan struct{}
}

func newMatrixManager(ctx context.Context, app *AppFeedManager, envToken, statePath string) *matrixManager {
	m := &matrixManager{
		app: app, ctx: ctx, envToken: envToken,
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
	status := web.MatrixStatus{Enabled: cfg.Enabled, RoomID: cfg.RoomID, OwnerID: cfg.OwnerID, FeedID: cfg.FeedID, Format: cfg.Format, TokenSource: "none"}
	if matrix.ValidateHomeserver(cfg.ServerURL) == nil {
		status.Homeserver = cfg.ServerURL
	}
	if status.Format == "" {
		status.Format = "audio"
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

	current := m.current()
	next := current
	if update.Enabled != nil {
		next.Enabled = *update.Enabled
	}
	if update.Homeserver != nil {
		next.ServerURL = strings.TrimRight(strings.TrimSpace(*update.Homeserver), "/")
	}
	for _, field := range []struct{ input, dest *string }{
		{update.RoomID, &next.RoomID}, {update.OwnerID, &next.OwnerID}, {update.FeedID, &next.FeedID}, {update.Format, &next.Format}, {update.AccessToken, &next.AccessToken},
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
