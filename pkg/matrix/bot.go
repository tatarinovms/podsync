// Package matrix receives Personal Feed links via the Matrix Client-Server API.
package matrix

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mxpv/podsync/pkg/model"
	log "github.com/sirupsen/logrus"
)

type Config struct {
	Enabled      bool   `toml:"enabled"`
	ServerURL    string `toml:"homeserver"`
	RoomID       string `toml:"room_id"`
	OwnerID      string `toml:"owner_id"`
	FeedID       string `toml:"feed_id"`
	Format       string `toml:"format"`
	AudioQuality string `toml:"audio_quality"`
	MaxHeight    int    `toml:"max_height"`
	AccessToken  string `toml:"access_token"`
}

func (c Config) EffectiveToken(env string) string {
	if env != "" {
		return env
	}
	return c.AccessToken
}

func ValidateHomeserver(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || strings.Contains(raw, "#") {
		return errors.New("matrix.homeserver must be an HTTPS URL without credentials, query, or fragment")
	}
	return nil
}

func (c Config) Validate(token string) error {
	if c.AudioQuality != "" && c.AudioQuality != "high" && c.AudioQuality != "low" {
		return errors.New("matrix.audio_quality must be high or low")
	}
	switch c.MaxHeight {
	case 0, 480, 720, 1080, 1440, 2160:
	default:
		return errors.New("matrix.max_height must be 0, 480, 720, 1080, 1440, or 2160")
	}
	if !c.Enabled {
		return nil
	}
	if err := ValidateHomeserver(c.ServerURL); err != nil {
		return err
	}
	if !strings.HasPrefix(c.RoomID, "!") || len(c.RoomID) < 2 || strings.ContainsAny(c.RoomID, " \r\n\t") {
		return errors.New("matrix.room_id must be a Matrix room ID starting with !, not an alias")
	}
	local, server, ok := strings.Cut(c.OwnerID, ":")
	if !ok || !strings.HasPrefix(local, "@") || len(local) < 2 || server == "" || strings.ContainsAny(c.OwnerID, " \r\n\t") {
		return errors.New("matrix.owner_id must be a Matrix user ID (@name:server)")
	}
	if c.FeedID != "personal" {
		suffix, ok := strings.CutPrefix(c.FeedID, "personal-")
		if _, err := hex.DecodeString(suffix); !ok || err != nil || len(suffix) != 32 {
			return errors.New("matrix.feed_id must be a Personal Feed ID")
		}
	}
	if c.Format != "" && c.Format != "audio" && c.Format != "video" {
		return errors.New("matrix.format must be audio or video")
	}
	if !validAccessToken(token) {
		return errors.New("Matrix requires a valid access token when enabled (Web Admin or PODSYNC_MATRIX_ACCESS_TOKEN)")
	}
	return nil
}

func validAccessToken(token string) bool {
	return token != "" && len(token) <= 4096 && !strings.ContainsFunc(token, func(r rune) bool { return r < '!' || r > '~' })
}

type LinkAdder interface {
	AddURLOnce(ctx context.Context, feedID, source, format, quality string, maxHeight int, submissionID string) (*model.Episode, error)
}

type Bot struct {
	cfg       Config
	token     string
	client    *http.Client
	statePath string
	scope     string
	adder     LinkAdder
}

func New(cfg Config, token, statePath string, adder LinkAdder) *Bot {
	if cfg.Format == "" {
		cfg.Format = "audio"
	}
	if cfg.AudioQuality == "" {
		cfg.AudioQuality = "high"
	}
	scope, _ := json.Marshal([]string{cfg.ServerURL, cfg.RoomID, cfg.OwnerID, cfg.FeedID, token})
	return &Bot{cfg: cfg, token: token, statePath: statePath, scope: digest(string(scope)), adder: adder,
		client: &http.Client{Timeout: 40 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

// CheckRoom verifies a credential and room membership before enabling intake.
func (b *Bot) CheckRoom(ctx context.Context) error {
	var account struct {
		UserID string `json:"user_id"`
	}
	if err := b.request(ctx, http.MethodGet, "/account/whoami", "", &account); err != nil {
		return fmt.Errorf("check Matrix access token: %w", err)
	}
	if account.UserID == "" || account.UserID == b.cfg.OwnerID {
		return errors.New("use a dedicated bot account, not the Matrix owner account")
	}
	var rooms struct {
		IDs []string `json:"joined_rooms"`
	}
	if err := b.request(ctx, http.MethodGet, "/joined_rooms", "", &rooms); err != nil {
		return fmt.Errorf("check Matrix room membership: %w", err)
	}
	for _, id := range rooms.IDs {
		if id == b.cfg.RoomID {
			return nil
		}
	}
	return errors.New("the Matrix bot account must join the configured room first")
}

func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

type cursor struct {
	Scope string `json:"scope"`
	Since string `json:"since"`
}

func (b *Bot) load() (string, error) {
	data, err := os.ReadFile(b.statePath)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var state cursor
	if err := json.Unmarshal(data, &state); err != nil {
		return "", err
	}
	if state.Scope != b.scope {
		return "", nil
	}
	return state.Since, nil
}

func (b *Bot) save(since string) error {
	f, err := os.CreateTemp(filepath.Dir(b.statePath), ".matrix-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(cursor{Scope: b.scope, Since: since})
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), b.statePath)
}

// Run blocks until cancellation. Matrix errors do not stop the rest of Podsync.
func (b *Bot) Run(ctx context.Context) {
	since, err := b.load()
	if err != nil {
		log.WithError(err).Error("Matrix: cannot read sync position; link ingestion stopped")
		return
	}
	for ctx.Err() == nil {
		next, err := b.poll(ctx, since)
		if err == nil {
			if next == since {
				continue
			}
			err = b.save(next)
			if err == nil {
				if since == "" {
					log.Info("Matrix: initial sync complete; accepting new links")
				}
				since = next
				continue
			}
			err = fmt.Errorf("save sync position: %w", err)
		}
		if ctx.Err() != nil {
			return
		}
		log.WithError(err).Warn("Matrix: sync failed; retrying")
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

type roomEvent struct {
	ID      string `json:"event_id"`
	Sender  string `json:"sender"`
	Type    string `json:"type"`
	Content struct {
		Type     string `json:"msgtype"`
		Body     string `json:"body"`
		Relation struct {
			Type string `json:"rel_type"`
		} `json:"m.relates_to"`
	} `json:"content"`
}

func (b *Bot) poll(ctx context.Context, since string) (string, error) {
	limit := 50
	if since == "" {
		limit = 1
	}
	filter := fmt.Sprintf(`{"presence":{"types":[]},"account_data":{"types":[]},"room":{"rooms":[%s],"state":{"types":[]},"ephemeral":{"types":[]},"account_data":{"types":[]},"timeline":{"types":["m.room.message"],"senders":[%s],"limit":%d}}}`, mustJSON(b.cfg.RoomID), mustJSON(b.cfg.OwnerID), limit)
	query := url.Values{"filter": {filter}, "set_presence": {"offline"}}
	if since != "" {
		query.Set("since", since)
		query.Set("timeout", "25000")
	}
	var result struct {
		Next  string `json:"next_batch"`
		Rooms struct {
			Join map[string]struct {
				Timeline struct {
					Limited bool        `json:"limited"`
					Events  []roomEvent `json:"events"`
				} `json:"timeline"`
			} `json:"join"`
		} `json:"rooms"`
	}
	if err := b.request(ctx, http.MethodGet, "/sync?"+query.Encode(), "", &result); err != nil {
		return "", err
	}
	if result.Next == "" {
		return "", errors.New("Matrix sync response has no next_batch")
	}
	if since != "" {
		timeline := result.Rooms.Join[b.cfg.RoomID].Timeline
		if timeline.Limited {
			log.Warn("Matrix: homeserver returned a limited timeline; some links may not have been received")
		}
		for _, event := range timeline.Events {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			b.handle(ctx, event)
		}
	}
	return result.Next, ctx.Err()
}

func (b *Bot) handle(ctx context.Context, event roomEvent) {
	if event.ID == "" || event.Sender != b.cfg.OwnerID || event.Type != "m.room.message" || event.Content.Type != "m.text" || event.Content.Relation.Type == "m.replace" {
		return
	}
	source := strings.TrimSpace(event.Content.Body)
	if len(source) > 4096 || strings.ContainsAny(source, " \t\r\n") {
		return
	}
	u, err := url.Parse(source)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return
	}
	quality, maxHeight := b.cfg.AudioQuality, 0
	if b.cfg.Format == "video" {
		quality, maxHeight = "high", b.cfg.MaxHeight
	}
	ep, err := b.adder.AddURLOnce(ctx, b.cfg.FeedID, source, b.cfg.Format, quality, maxHeight, "matrix:"+event.ID)
	if ctx.Err() != nil {
		return
	}
	var message string
	switch {
	case err == nil:
		message = fmt.Sprintf("Queued in %s. Episode ID: %s", b.cfg.FeedID, ep.ID)
	case errors.Is(err, model.ErrNotFound):
		message = fmt.Sprintf("Personal Feed %s not found. Check matrix.feed_id.", b.cfg.FeedID)
	default:
		log.Warn("Matrix: could not queue a link in the configured Personal Feed")
		message = "Could not confirm queueing. Check the Personal Feed in Web Admin."
	}
	path := "/rooms/" + url.PathEscape(b.cfg.RoomID) + "/send/m.room.message/podsync-" + digest(event.ID)
	if err := b.request(ctx, http.MethodPut, path, `{"msgtype":"m.notice","body":`+mustJSON(message)+`}`, nil); err != nil && ctx.Err() == nil {
		log.WithError(err).Warn("Matrix: could not send queue confirmation")
	}
}

func mustJSON(s string) string {
	data, _ := json.Marshal(s) // JSON encoding a string cannot fail.
	return string(data)
}

type httpStatusError struct {
	status int
	hint   string // Only fixed, locally defined text; never a homeserver message.
}

func (e *httpStatusError) Error() string {
	message := fmt.Sprintf("Matrix homeserver returned HTTP %d", e.status)
	if e.hint != "" {
		message += "; " + e.hint
	}
	return message
}

func (b *Bot) request(ctx context.Context, method, path, body string, out any) error {
	isPasswordLogin := method == http.MethodPost && path == "/login"
	var cancel context.CancelFunc
	if isPasswordLogin {
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(b.cfg.ServerURL, "/")+"/_matrix/client/v3"+path, strings.NewReader(body))
	if err != nil {
		return errors.New("cannot construct Matrix request")
	}
	if b.token != "" {
		req.Header.Set("Authorization", "Bearer "+b.token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return errors.New("cannot reach Matrix homeserver")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		err := &httpStatusError{status: resp.StatusCode}
		if isPasswordLogin {
			// Bound the diagnostic body read without shortening the login itself.
			timer := time.AfterFunc(500*time.Millisecond, cancel)
			err.hint = passwordLoginHint(resp.Body)
			timer.Stop()
			cancel()
		}
		return err
	}
	const maxBody = 4 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil || len(data) > maxBody {
		return errors.New("cannot read Matrix response")
	}
	if out != nil && json.Unmarshal(data, out) != nil {
		return errors.New("invalid Matrix response")
	}
	return nil
}
