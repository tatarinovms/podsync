// Package telegram implements the optional single-owner Podsync bot.
package telegram

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mxpv/podsync/pkg/model"
	"github.com/mxpv/podsync/pkg/personal"
	"github.com/mxpv/podsync/services/web"
	log "github.com/sirupsen/logrus"
)

type Config struct {
	Enabled       bool   `toml:"enabled"`
	Token         string `toml:"token"`
	AllowedUserID int64  `toml:"allowed_user_id"`
	Proxy         string `toml:"proxy"`
	TokenFromEnv  bool   `toml:"-" json:"-"`
}

type notice struct {
	Text    string                `json:"text"`
	Buttons [][]map[string]string `json:"buttons,omitempty"`
}

type state struct {
	ChatID   int64                  `json:"chat_id"`
	UserID   int64                  `json:"user_id"`
	Offset   int64                  `json:"offset"`
	Errors   map[string]string      `json:"errors"`
	Awaiting map[string]bool        `json:"awaiting"`
	Outbox   []notice               `json:"outbox"`
	Retries  map[string]retryAction `json:"retries,omitempty"`
}

type draft struct {
	URL, FeedID, Format, Nonce string
	CreatedAt                  time.Time
}

type Bot struct {
	configMu sync.RWMutex
	clientMu sync.RWMutex
	mu       sync.Mutex
	cfg      Config
	path     string
	client   *http.Client
	baseURL  string
	mgr      web.AdminManager
	personal *personal.Service
	state    state
	code     string
	codeTill time.Time
	drafts   map[string]draft
}

func New(cfg Config, path string, mgr web.AdminManager, personalFeeds *personal.Service) (*Bot, error) {
	client, err := NewHTTPClient(cfg.Proxy, 40*time.Second)
	if err != nil {
		return nil, err
	}
	b := &Bot{cfg: cfg, path: path, client: client, baseURL: "https://api.telegram.org", mgr: mgr, personal: personalFeeds, drafts: map[string]draft{}}
	if cfg.Enabled && strings.TrimSpace(cfg.Token) == "" {
		return nil, errors.New("telegram token is required when enabled")
	}
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &b.state); err != nil {
			return nil, fmt.Errorf("read telegram state: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if b.state.Errors == nil {
		b.state.Errors = map[string]string{}
	}
	if b.state.Awaiting == nil {
		b.state.Awaiting = map[string]bool{}
	}
	if b.state.Retries == nil {
		b.state.Retries = map[string]retryAction{}
	}
	return b, nil
}

func (b *Bot) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(b.path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(&b.state)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(b.path), ".telegram-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), b.path)
}

func (b *Bot) queueLocked(text string) {
	b.queueNoticeLocked(notice{Text: text})
}

func (b *Bot) queueNoticeLocked(item notice) {
	b.state.Outbox = append(b.state.Outbox, item)
	if len(b.state.Outbox) > 200 {
		b.state.Outbox = b.state.Outbox[len(b.state.Outbox)-200:]
	}
}

func (b *Bot) Enabled() bool {
	b.configMu.RLock()
	defer b.configMu.RUnlock()
	return b.cfg.Enabled
}

func (b *Bot) Token() string {
	b.configMu.RLock()
	defer b.configMu.RUnlock()
	return b.cfg.Token
}

// SetConfig replaces the runtime configuration. The caller must stop polling
// before changing the token so only one getUpdates loop can exist per token.
func (b *Bot) SetConfig(cfg Config) {
	b.configMu.Lock()
	b.cfg = cfg
	b.configMu.Unlock()
}

func (b *Bot) Config() Config {
	b.configMu.RLock()
	defer b.configMu.RUnlock()
	return b.cfg
}

func (b *Bot) httpClient() *http.Client {
	b.clientMu.RLock()
	defer b.clientMu.RUnlock()
	return b.client
}

func (b *Bot) SetHTTPClient(client *http.Client) {
	b.clientMu.Lock()
	b.client = client
	b.clientMu.Unlock()
}

// SetProxy rebuilds the Bot API client when the proxy changes. The poller is
// stopped by the controller before this method is called.
func (b *Bot) SetProxy(rawProxy string) error {
	b.configMu.RLock()
	current := b.cfg.Proxy
	b.configMu.RUnlock()
	if strings.TrimSpace(rawProxy) == strings.TrimSpace(current) {
		return nil
	}
	client, err := NewHTTPClient(rawProxy, 40*time.Second)
	if err != nil {
		return err
	}
	b.SetHTTPClient(client)
	return nil
}

func (b *Bot) AllowedUserID() int64 {
	b.configMu.RLock()
	defer b.configMu.RUnlock()
	return b.cfg.AllowedUserID
}

func (b *Bot) OwnerUserID() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state.UserID
}

// ResetForTokenChange clears the paired owner, pending drafts, notifications,
// and update offset. A new bot token must never inherit the old owner's chat.
func (b *Bot) ResetForTokenChange() error {
	return b.resetState(true)
}

// ResetOwner clears the paired owner and everything addressed to that owner
// while keeping the update offset for the same bot token.
func (b *Bot) ResetOwner() error {
	return b.resetState(false)
}

func (b *Bot) resetState(resetOffset bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	previous := b.snapshotLocked()
	next := state{Errors: map[string]string{}, Awaiting: map[string]bool{}}
	if !resetOffset {
		next.Offset = b.state.Offset
	}
	b.state = next
	b.code, b.codeTill, b.drafts = "", time.Time{}, map[string]draft{}
	if err := b.saveLocked(); err != nil {
		b.state, b.code, b.codeTill, b.drafts = previous.state, previous.code, previous.codeTill, previous.drafts
		return err
	}
	return nil
}

type stateSnapshot struct {
	state    state
	code     string
	codeTill time.Time
	drafts   map[string]draft
}

func cloneState(src state) state {
	dst := state{ChatID: src.ChatID, UserID: src.UserID, Offset: src.Offset}
	if src.Errors != nil {
		dst.Errors = make(map[string]string, len(src.Errors))
		for key, value := range src.Errors {
			dst.Errors[key] = value
		}
	}
	if src.Awaiting != nil {
		dst.Awaiting = make(map[string]bool, len(src.Awaiting))
		for key, value := range src.Awaiting {
			dst.Awaiting[key] = value
		}
	}
	if src.Outbox != nil {
		dst.Outbox = append([]notice(nil), src.Outbox...)
	}
	dst.Retries = make(map[string]retryAction, len(src.Retries))
	for key, action := range src.Retries {
		dst.Retries[key] = action
	}
	return dst
}

func (b *Bot) snapshotLocked() stateSnapshot {
	drafts := make(map[string]draft, len(b.drafts))
	for key, d := range b.drafts {
		drafts[key] = d
	}
	return stateSnapshot{state: cloneState(b.state), code: b.code, codeTill: b.codeTill, drafts: drafts}
}

// Snapshot captures pairing, notification, and draft state so a failed config
// write can be rolled back without losing the previous owner.
func (b *Bot) Snapshot() stateSnapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.snapshotLocked()
}

// Restore rewrites the captured state. It returns an error if the state file
// cannot be saved, in which case the in-memory state is left unchanged.
func (b *Bot) Restore(snapshot stateSnapshot) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	previous := b.snapshotLocked()
	b.state, b.code, b.codeTill, b.drafts = cloneState(snapshot.state), snapshot.code, snapshot.codeTill, snapshot.drafts
	if err := b.saveLocked(); err != nil {
		b.state, b.code, b.codeTill, b.drafts = previous.state, previous.code, previous.codeTill, previous.drafts
		return err
	}
	return nil
}

func (b *Bot) Status() web.TelegramStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	return web.TelegramStatus{Enabled: b.Enabled(), Connected: b.state.ChatID != 0, ChatID: b.state.ChatID, UserID: b.state.UserID}
}

func (b *Bot) PairCode() (string, error) {
	if !b.Enabled() {
		return "", errors.New("telegram bot is disabled")
	}
	var random [5]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	code := fmt.Sprintf("%x", random)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state.ChatID != 0 {
		return "", errors.New("disconnect the current owner before pairing another")
	}
	b.code, b.codeTill = code, time.Now().Add(10*time.Minute)
	return b.code, nil
}

func (b *Bot) Disconnect() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	previous := b.snapshotLocked()
	b.state.ChatID, b.state.UserID = 0, 0
	b.state.Outbox = nil
	b.state.Retries = map[string]retryAction{}
	b.state.Errors = map[string]string{}
	b.state.Awaiting = map[string]bool{}
	b.code = ""
	b.drafts = map[string]draft{}
	if err := b.saveLocked(); err != nil {
		b.state, b.code, b.codeTill, b.drafts = previous.state, previous.code, previous.codeTill, previous.drafts
		return err
	}
	return nil
}

func (b *Bot) Test(ctx context.Context) error {
	b.mu.Lock()
	chat := b.state.ChatID
	b.mu.Unlock()
	if chat == 0 {
		return errors.New("telegram owner is not connected")
	}
	return b.send(ctx, chat, "Podsync Telegram connection is working.", nil)
}

type update struct {
	ID       int64     `json:"update_id"`
	Message  *message  `json:"message"`
	Callback *callback `json:"callback_query"`
}
type message struct {
	Chat struct {
		ID   int64  `json:"id"`
		Type string `json:"type"`
	} `json:"chat"`
	From struct {
		ID int64 `json:"id"`
	} `json:"from"`
	Text string `json:"text"`
}
type callback struct {
	ID   string `json:"id"`
	From struct {
		ID int64 `json:"id"`
	} `json:"from"`
	Message *message `json:"message"`
	Data    string   `json:"data"`
}
type response struct {
	OK          bool            `json:"ok"`
	Description string          `json:"description"`
	Result      json.RawMessage `json:"result"`
}

func (b *Bot) api(ctx context.Context, method string, payload any, result any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.baseURL+"/bot"+b.Token()+"/"+method, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := b.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("telegram %s request failed", method)
	}
	defer res.Body.Close()
	limited, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	var body response
	if err := json.Unmarshal(limited, &body); err != nil {
		return err
	}
	if !body.OK {
		return fmt.Errorf("telegram %s: %s", method, body.Description)
	}
	if result != nil {
		return json.Unmarshal(body.Result, result)
	}
	return nil
}

func (b *Bot) send(ctx context.Context, chat int64, text string, buttons [][]map[string]string) error {
	if len(text) > 4000 {
		text = text[:4000]
	}
	payload := map[string]any{"chat_id": chat, "text": text}
	if len(buttons) > 0 {
		payload["reply_markup"] = map[string]any{"inline_keyboard": buttons}
	}
	return b.api(ctx, "sendMessage", payload, nil)
}
func button(label, data string) map[string]string {
	return map[string]string{"text": label, "callback_data": data}
}

func (b *Bot) Run(ctx context.Context) error {
	if !b.Enabled() || strings.TrimSpace(b.Token()) == "" {
		return nil
	}
	if err := b.api(ctx, "deleteWebhook", map[string]any{"drop_pending_updates": false}, nil); err != nil {
		log.WithError(err).Warn("telegram webhook cleanup failed")
	}
	for ctx.Err() == nil {
		b.flush(ctx)
		b.mu.Lock()
		offset := b.state.Offset
		b.mu.Unlock()
		var updates []update
		err := b.api(ctx, "getUpdates", map[string]any{"offset": offset, "timeout": 25, "allowed_updates": []string{"message", "callback_query"}}, &updates)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			log.WithError(err).Warn("telegram polling failed")
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(5 * time.Second):
			}
			continue
		}
		for _, u := range updates {
			b.handle(ctx, u)
			b.mu.Lock()
			if u.ID >= b.state.Offset {
				b.state.Offset = u.ID + 1
				if err := b.saveLocked(); err != nil {
					log.WithError(err).Error("save telegram offset")
				}
			}
			b.mu.Unlock()
		}
	}
	return nil
}

func (b *Bot) handle(ctx context.Context, u update) {
	var chat, user int64
	var text, action string
	private := false
	if u.Message != nil {
		chat, user, text, private = u.Message.Chat.ID, u.Message.From.ID, strings.TrimSpace(u.Message.Text), u.Message.Chat.Type == "private"
	}
	if u.Callback != nil && u.Callback.Message != nil {
		chat, user, action, private = u.Callback.Message.Chat.ID, u.Callback.From.ID, u.Callback.Data, u.Callback.Message.Chat.Type == "private"
	}
	// The allowed user check runs before pairing codes, commands, and callbacks.
	// A mismatch is ignored without revealing whether a code or owner exists.
	if allowed := b.AllowedUserID(); allowed != 0 && user != allowed {
		if u.Callback != nil {
			_ = b.api(ctx, "answerCallbackQuery", map[string]string{"callback_query_id": u.Callback.ID}, nil)
		}
		return
	}
	if !private || chat == 0 || user == 0 {
		return
	}
	if u.Callback != nil {
		_ = b.api(ctx, "answerCallbackQuery", map[string]string{"callback_query_id": u.Callback.ID}, nil)
	}
	b.mu.Lock()
	owner := b.state.ChatID == chat && b.state.UserID == user
	newPair := false
	if !owner && b.state.ChatID == 0 && strings.HasPrefix(text, "/start ") && time.Now().Before(b.codeTill) && subtle.ConstantTimeCompare([]byte(strings.TrimPrefix(text, "/start ")), []byte(b.code)) == 1 {
		b.state.ChatID, b.state.UserID = chat, user
		if err := b.saveLocked(); err == nil {
			b.code = ""
			owner = true
		} else {
			b.state.ChatID, b.state.UserID = 0, 0
			log.WithError(err).Error("save telegram owner")
		}
		newPair = owner
	}
	b.mu.Unlock()
	if !owner {
		return
	}
	if newPair {
		b.seedErrors(ctx, chat)
	}
	if action != "" {
		b.handleAction(ctx, chat, action)
		return
	}
	switch {
	case text == "/start" || strings.HasPrefix(text, "/start ") || text == "/help":
		_ = b.send(ctx, chat, "Send a media URL to add it to a Personal Feed. Commands: /status, /errors, /retry <feed_id> <episode_id>, /cancel.", nil)
	case text == "/status":
		status, err := b.mgr.GetSyncStatus(ctx)
		if err != nil {
			_ = b.send(ctx, chat, "Status unavailable: "+err.Error(), nil)
			return
		}
		_ = b.send(ctx, chat, fmt.Sprintf("Podsync: %d feeds, %d downloaded, %d failed episodes. Downloaded in 24h: %d.", status.ActiveFeeds, status.DownloadedEpisodes, status.FailedEpisodes, status.DownloadedPast24h), nil)
	case text == "/errors":
		b.sendErrors(ctx, chat)
	case strings.HasPrefix(text, "/retry "):
		parts := strings.Fields(text)
		if len(parts) != 3 {
			_ = b.send(ctx, chat, "Usage: /retry <feed_id> <episode_id>", nil)
			return
		}
		b.retryEpisode(ctx, chat, parts[1], parts[2])
	case text == "/cancel":
		b.mu.Lock()
		b.drafts = map[string]draft{}
		b.mu.Unlock()
		_ = b.send(ctx, chat, "All pending additions cancelled.", nil)
	default:
		u, err := url.Parse(text)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			_ = b.send(ctx, chat, "Send an HTTP or HTTPS media URL, or /help.", nil)
			return
		}
		b.startDraft(ctx, chat, text)
	}
}

// NotifyJobFailure records a Personal Feed update failure, which is not part
// of the regular feed error list. ReconcileFeed clears it after a good update.
func (b *Bot) NotifyJobFailure(feedID string, jobErr error) {
	if !b.Enabled() || jobErr == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state.ChatID == 0 {
		return
	}
	key := feedID + "/feed_update"
	message := jobErr.Error()
	if b.state.Errors[key] == message {
		return
	}
	b.state.Errors[key] = message
	b.queueLocked("Podsync update failed in " + feedID + ": " + message)
	if err := b.saveLocked(); err != nil {
		log.WithError(err).Error("save telegram update failure")
	}
}

func (b *Bot) seedErrors(ctx context.Context, chat int64) {
	baseline := map[string]string{}
	if b.mgr != nil {
		if items, err := b.mgr.GetDownloadErrors(ctx, "", 1000); err == nil {
			for _, item := range items {
				baseline[item.FeedID+"/"+item.EpisodeID] = item.Error
			}
		}
	}
	if b.personal != nil {
		if feeds, err := b.personal.List(); err == nil {
			for _, f := range feeds {
				if detail, err := b.personal.Get(f.ID); err == nil {
					for _, ep := range detail.Episodes {
						if ep.Status == model.EpisodeError {
							baseline[f.ID+"/"+ep.ID] = ep.Error
						}
					}
				}
			}
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state.ChatID != chat {
		return
	}
	b.state.Errors = baseline
	if err := b.saveLocked(); err != nil {
		log.WithError(err).Error("save telegram error baseline")
	}
}

// ReconcileFeed is called after an update job reaches a final result. It queues
// only state changes and never blocks a download on Telegram's availability.
func (b *Bot) ReconcileFeed(ctx context.Context, feedID string, updateFailed bool) {
	if !b.Enabled() {
		return
	}
	current := map[string]string{}
	titles := map[string]string{}
	var downloaded []*model.Episode
	feedTitle, feedURL, isPersonal := feedID, "", false
	if b.personal != nil {
		if detail, err := b.personal.Get(feedID); err == nil {
			isPersonal = true
			feedTitle, feedURL = detail.Feed.Title, detail.Feed.FeedURL
			for _, ep := range detail.Episodes {
				if ep.Status == model.EpisodeError {
					current[feedID+"/"+ep.ID] = ep.Error
					titles[ep.ID] = ep.Title
				}
				if ep.Status == model.EpisodeDownloaded {
					downloaded = append(downloaded, ep)
				}
			}
		}
	}
	if !isPersonal {
		if b.mgr == nil {
			return
		}
		items, err := b.mgr.GetDownloadErrors(ctx, feedID, 1000)
		if err != nil {
			return
		}
		for _, item := range items {
			current[feedID+"/"+item.EpisodeID] = item.Error
			titles[item.EpisodeID] = item.EpisodeTitle
			feedTitle = item.FeedTitle
		}
		if f, episodes, err := b.mgr.GetFeedDetail(ctx, feedID); err == nil && f != nil {
			feedTitle, feedURL = f.Title, f.FeedURL
			for _, ep := range episodes {
				if ep.Status == model.EpisodeDownloaded {
					downloaded = append(downloaded, ep)
				}
			}
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state.ChatID == 0 {
		return
	}
	for _, ep := range downloaded {
		key := feedID + "/" + ep.ID
		if b.state.Awaiting[key] {
			b.queueNoticeLocked(b.episodeNoticeLocked("Download completed in "+feedTitle+": "+ep.Title, feedID, ep.ID, feedURL, isPersonal, false))
			delete(b.state.Awaiting, key)
		}
	}
	prefix := feedID + "/"
	for key, value := range current {
		if b.state.Errors[key] != value {
			epID := strings.TrimPrefix(key, prefix)
			b.queueNoticeLocked(b.episodeNoticeLocked(fmt.Sprintf("Podsync error in %s / %s: %s", feedTitle, titles[epID], value), feedID, epID, feedURL, isPersonal, true))
		}
		b.state.Errors[key] = value
	}
	for key := range b.state.Errors {
		if strings.HasPrefix(key, prefix) {
			if key == feedID+"/feed_update" && updateFailed {
				continue
			}
			if _, ok := current[key]; !ok {
				b.queueLocked("Podsync recovered: " + key)
				delete(b.state.Errors, key)
			}
		}
	}
	if err := b.saveLocked(); err != nil {
		log.WithError(err).Error("save telegram notifications")
	}
}

func (b *Bot) flush(ctx context.Context) {
	for {
		b.mu.Lock()
		if b.state.ChatID == 0 || len(b.state.Outbox) == 0 {
			b.mu.Unlock()
			return
		}
		chat, item := b.state.ChatID, b.state.Outbox[0]
		b.mu.Unlock()
		if err := b.send(ctx, chat, item.Text, item.Buttons); err != nil {
			log.WithError(err).Warn("send telegram notification")
			return
		}
		b.mu.Lock()
		if b.state.ChatID == chat && len(b.state.Outbox) > 0 && b.state.Outbox[0].Text == item.Text {
			b.state.Outbox = b.state.Outbox[1:]
			if err := b.saveLocked(); err != nil {
				log.WithError(err).Error("save telegram outbox")
			}
		}
		b.mu.Unlock()
	}
}
