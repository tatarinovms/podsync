package telegram

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mxpv/podsync/pkg/db"
	"github.com/mxpv/podsync/pkg/fs"
	"github.com/mxpv/podsync/pkg/personal"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type processFunc func(context.Context, *personal.Media) (io.ReadCloser, error)

func (f processFunc) Process(ctx context.Context, m *personal.Media) (io.ReadCloser, error) {
	return f(ctx, m)
}

func incoming(chat, user int64, text string) update {
	u := update{Message: &message{Text: text}}
	u.Message.Chat.ID, u.Message.Chat.Type, u.Message.From.ID = chat, "private", user
	return u
}
func pressed(chat, user int64, data string) update {
	u := update{Callback: &callback{ID: "callback", Message: &message{}, Data: data}}
	u.Callback.Message.Chat.ID, u.Callback.Message.Chat.Type, u.Callback.From.ID = chat, "private", user
	return u
}

func TestPairingAndPersonalURLFlow(t *testing.T) {
	ctx := context.Background()
	database, err := db.NewBadger(&db.Config{Dir: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	files, err := fs.NewLocal(t.TempDir(), false, true)
	require.NoError(t, err)
	feeds, err := personal.New(ctx, database, files, processFunc(func(context.Context, *personal.Media) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("audio")), nil
	}), "https://example.org", nil, nil)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "telegram-state.json")
	bot, err := New(Config{Enabled: true, Token: "test"}, path, nil, feeds)
	require.NoError(t, err)
	var sent []string
	bot.SetHTTPClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			data, _ := io.ReadAll(r.Body)
			sent = append(sent, string(data))
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`)), Header: make(http.Header)}, nil
	})})
	code, err := bot.PairCode()
	require.NoError(t, err)
	bot.handle(ctx, incoming(10, 10, "/start wrong"))
	require.False(t, bot.Status().Connected)
	expired := bot.codeTill
	bot.codeTill = expired.Add(-11 * time.Minute)
	bot.handle(ctx, incoming(10, 10, "/start "+code))
	require.False(t, bot.Status().Connected)
	bot.codeTill = expired
	bot.handle(ctx, incoming(10, 10, "/start "+code))
	require.True(t, bot.Status().Connected)
	bot.handle(ctx, incoming(20, 20, "https://example.org/forbidden.mp3"))
	require.Empty(t, bot.drafts)
	bot.handle(ctx, incoming(10, 10, "https://example.org/audio.mp3"))
	var nonce string
	for key := range bot.drafts {
		nonce = key
	}
	bot.handle(ctx, pressed(10, 20, "feed:personal:"+nonce))
	require.Empty(t, bot.drafts[nonce].FeedID)
	bot.handle(ctx, pressed(10, 10, "feed:personal:stale"))
	require.Empty(t, bot.drafts[nonce].FeedID)
	bot.handle(ctx, pressed(10, 10, "feed:personal:"+nonce))
	bot.handle(ctx, pressed(10, 10, "format:audio:"+nonce))
	bot.handle(ctx, pressed(10, 10, "quality:high:"+nonce))
	require.Len(t, bot.state.Awaiting, 1)
	require.NoError(t, feeds.Update(ctx, "personal"))
	bot.ReconcileFeed(ctx, "personal", false)
	bot.flush(ctx)
	require.Empty(t, bot.state.Awaiting)
	require.Contains(t, strings.Join(sent, " "), "Download completed")

	reloaded, err := New(Config{Enabled: true, Token: "test"}, path, nil, feeds)
	require.NoError(t, err)
	require.True(t, reloaded.Status().Connected)
	require.Empty(t, reloaded.state.Outbox)
	require.NoError(t, reloaded.Disconnect())
	require.False(t, reloaded.Status().Connected)
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), info.Mode().Perm())
}

func TestTelegramDeliveryFailureKeepsOutbox(t *testing.T) {
	bot, err := New(Config{Enabled: true, Token: "test"}, filepath.Join(t.TempDir(), "state.json"), nil, nil)
	require.NoError(t, err)
	bot.state.ChatID = 10
	bot.state.Outbox = []notice{{Text: "failure"}}
	bot.SetHTTPClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })})
	bot.flush(context.Background())
	require.Len(t, bot.state.Outbox, 1)
}

func TestJobFailureIsDeduplicatedAndRecovered(t *testing.T) {
	ctx := context.Background()
	database, err := db.NewBadger(&db.Config{Dir: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	files, err := fs.NewLocal(t.TempDir(), false, true)
	require.NoError(t, err)
	feeds, err := personal.New(ctx, database, files, nil, "https://example.org", nil, nil)
	require.NoError(t, err)
	statePath := filepath.Join(t.TempDir(), "state.json")
	bot, err := New(Config{Enabled: true, Token: "test"}, statePath, nil, feeds)
	require.NoError(t, err)
	bot.state.ChatID = 10
	bot.NotifyJobFailure("personal", errors.New("network failed"))
	bot.ReconcileFeed(ctx, "personal", true)
	bot.NotifyJobFailure("personal", errors.New("network failed"))
	require.Len(t, bot.state.Outbox, 1)
	reloaded, err := New(Config{Enabled: true, Token: "test"}, statePath, nil, feeds)
	require.NoError(t, err)
	reloaded.NotifyJobFailure("personal", errors.New("network failed"))
	require.Len(t, reloaded.state.Outbox, 1)
	bot.ReconcileFeed(ctx, "personal", false)
	require.Len(t, bot.state.Outbox, 2)
	require.Contains(t, bot.state.Outbox[1].Text, "recovered")
	bot.ReconcileFeed(ctx, "personal", false)
	require.Len(t, bot.state.Outbox, 2)
}

func TestAllowedUserIDFiltersMessagesAndCallbacks(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.json")
	bot, err := New(Config{Enabled: true, Token: "test", AllowedUserID: 10}, path, nil, nil)
	require.NoError(t, err)
	var sent, answered int
	bot.SetHTTPClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			sent++
		case strings.HasSuffix(r.URL.Path, "/answerCallbackQuery"):
			answered++
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`)), Header: make(http.Header)}, nil
	})})

	code, err := bot.PairCode()
	require.NoError(t, err)
	bot.handle(ctx, incoming(20, 20, "/start "+code))
	require.False(t, bot.Status().Connected, "a different Telegram user must not pair")
	require.Zero(t, sent)

	bot.handle(ctx, incoming(10, 10, "/start "+code))
	require.True(t, bot.Status().Connected)
	require.Equal(t, int64(10), bot.Status().UserID)

	before := sent
	bot.handle(ctx, incoming(20, 20, "/help"))
	require.Equal(t, before, sent, "a different user must not receive replies")
	bot.handle(ctx, incoming(10, 10, "/help"))
	require.Equal(t, before+1, sent, "the allowed owner still receives replies")

	// The allowed user check runs before the saved owner check: a stale owner
	// cannot keep using the bot after the restriction changes.
	bot.mu.Lock()
	bot.state.ChatID, bot.state.UserID = 20, 20
	bot.drafts["old"] = draft{URL: "https://example.org/old.mp3", CreatedAt: time.Now()}
	bot.mu.Unlock()
	bot.handle(ctx, incoming(20, 20, "/cancel"))
	bot.mu.Lock()
	require.NotEmpty(t, bot.drafts, "stale owner command must be ignored")
	bot.mu.Unlock()

	beforeCallback := sent
	bot.handle(ctx, pressed(20, 20, "feed:personal:nonce"))
	require.Equal(t, beforeCallback, sent, "stale owner callback must not execute a command")
	require.Equal(t, 1, answered, "callback acknowledgement is safe but empty")

	// Group chats remain unsupported even for the allowed user.
	group := incoming(10, 10, "/cancel")
	group.Message.Chat.Type = "group"
	beforeGroup := sent
	bot.handle(ctx, group)
	require.Equal(t, beforeGroup, sent)
}
