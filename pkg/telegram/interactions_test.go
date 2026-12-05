package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mxpv/podsync/pkg/db"
	"github.com/mxpv/podsync/pkg/fs"
	"github.com/mxpv/podsync/pkg/model"
	"github.com/mxpv/podsync/pkg/personal"
	"github.com/mxpv/podsync/services/web"
	"github.com/stretchr/testify/require"
)

func interactionBot(t *testing.T, processor personal.Processor) (*Bot, *personal.Service, *[]notice) {
	t.Helper()
	ctx := context.Background()
	database, err := db.NewBadger(&db.Config{Dir: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	files, err := fs.NewLocal(t.TempDir(), false, true)
	require.NoError(t, err)
	feeds, err := personal.New(ctx, database, files, processor, "https://pod.example/podcasts", nil, nil)
	require.NoError(t, err)
	bot, err := New(Config{Enabled: true, Token: "test", AllowedUserID: 10}, filepath.Join(t.TempDir(), "state.json"), nil, feeds)
	require.NoError(t, err)
	bot.state.ChatID, bot.state.UserID = 10, 10
	var sent []notice
	bot.SetHTTPClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			var payload struct {
				Text   string `json:"text"`
				Markup struct {
					Buttons [][]map[string]string `json:"inline_keyboard"`
				} `json:"reply_markup"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			sent = append(sent, notice{Text: payload.Text, Buttons: payload.Markup.Buttons})
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`)), Header: make(http.Header)}, nil
	})})
	return bot, feeds, &sent
}

func nonceFor(t *testing.T, bot *Bot, rawURL string) string {
	t.Helper()
	for nonce, d := range bot.drafts {
		if d.URL == rawURL {
			return nonce
		}
	}
	t.Fatalf("draft missing for %s", rawURL)
	return ""
}

func TestIndependentDraftsAndNavigation(t *testing.T) {
	ctx := context.Background()
	bot, feeds, sent := interactionBot(t, nil)
	first, second := "https://example.org/first.mp3", "https://example.org/second.mp4"
	bot.handle(ctx, incoming(10, 10, first))
	a := nonceFor(t, bot, first)
	bot.handle(ctx, pressed(10, 10, "feed:personal:"+a))
	bot.handle(ctx, pressed(10, 10, "format:audio:"+a))
	bot.handle(ctx, incoming(10, 10, second))
	b := nonceFor(t, bot, second)
	bot.handle(ctx, pressed(10, 10, "feed:personal:"+b))
	bot.handle(ctx, pressed(10, 10, "format:video:"+b))
	require.Equal(t, "audio", bot.drafts[a].Format)
	require.Equal(t, "video", bot.drafts[b].Format)
	bot.handle(ctx, pressed(10, 10, "back:format:"+b))
	require.Empty(t, bot.drafts[b].Format)
	bot.handle(ctx, pressed(10, 10, "height:720:"+b)) // obsolete quality button
	require.Empty(t, bot.state.Awaiting)
	bot.handle(ctx, pressed(10, 10, "back:feeds:"+b))
	require.Empty(t, bot.drafts[b].FeedID)
	bot.handle(ctx, pressed(10, 10, "format:video:"+b))
	require.Empty(t, bot.drafts[b].Format)
	bot.handle(ctx, pressed(10, 10, "quality:low:"+a))
	require.NotContains(t, bot.drafts, a)
	require.Contains(t, bot.drafts, b)
	require.Contains(t, (*sent)[len(*sent)-1].Text, "Queued in My Feed")
	bot.handle(ctx, pressed(10, 10, "quality:low:"+a)) // double click must not add again
	detail, err := feeds.Get("personal")
	require.NoError(t, err)
	require.Len(t, detail.Episodes, 1)
	require.Equal(t, first, detail.Episodes[0].VideoURL)
	bot.handle(ctx, pressed(10, 10, "cancel:"+b))
	require.Empty(t, bot.drafts)
	bot.handle(ctx, incoming(10, 10, first))
	bot.handle(ctx, incoming(10, 10, second))
	bot.handle(ctx, incoming(10, 10, "/cancel"))
	require.Empty(t, bot.drafts)
}

func TestDraftLimitsAndCallbackSize(t *testing.T) {
	ctx := context.Background()
	bot, feeds, sent := interactionBot(t, nil)
	title := "Another feed"
	f, err := feeds.Create(ctx, personal.Patch{Title: &title}, nil)
	require.NoError(t, err)
	bot.handle(ctx, incoming(10, 10, "https://example.org/audio.mp3"))
	for _, row := range (*sent)[0].Buttons {
		for _, b := range row {
			require.LessOrEqual(t, len(b["callback_data"]), 64)
		}
	}
	require.Contains(t, (*sent)[0].Buttons[1][0]["callback_data"], f.ID)
	nonce := nonceFor(t, bot, "https://example.org/audio.mp3")
	d := bot.drafts[nonce]
	d.CreatedAt = time.Now().Add(-draftLifetime)
	bot.drafts[nonce] = d
	bot.handle(ctx, pressed(10, 10, "feed:personal:"+nonce))
	require.Empty(t, bot.drafts)
	require.Contains(t, (*sent)[len(*sent)-1].Text, "no longer active")
	for i := 0; i < maxDrafts; i++ {
		bot.startDraft(ctx, 10, "https://example.org/audio.mp3")
	}
	bot.startDraft(ctx, 10, "https://example.org/refused.mp3")
	require.Len(t, bot.drafts, maxDrafts)
	require.Contains(t, (*sent)[len(*sent)-1].Text, "Too many pending")
}

func TestPersonalRetryButtonsSurviveRestartAndRequireOwner(t *testing.T) {
	ctx := context.Background()
	bot, feeds, sent := interactionBot(t, processFunc(func(context.Context, *personal.Media) (io.ReadCloser, error) {
		return nil, errors.New("source unavailable")
	}))
	ep, err := feeds.AddURL(ctx, "personal", "https://example.org/broken.mp3", "Broken episode", "audio", "high", 0)
	require.NoError(t, err)
	_ = feeds.Update(ctx, "personal")
	bot.ReconcileFeed(ctx, "personal", false)
	require.Len(t, bot.state.Outbox, 1)
	n := bot.state.Outbox[0]
	require.Contains(t, n.Text, "My Feed / Broken episode")
	require.Equal(t, "Retry", n.Buttons[0][0]["text"])
	callback := n.Buttons[0][0]["callback_data"]
	require.LessOrEqual(t, len(callback), 64)
	require.Contains(t, n.Buttons[1][0]["url"], "/podcasts/admin#personal/personal?episode="+ep.ID)
	bot.flush(ctx)
	require.Equal(t, n.Buttons, (*sent)[0].Buttons)
	reloaded, err := New(bot.Config(), bot.path, nil, feeds)
	require.NoError(t, err)
	reloaded.SetHTTPClient(bot.httpClient())
	reloaded.handle(ctx, pressed(20, 20, callback))
	detail, err := feeds.Get("personal")
	require.NoError(t, err)
	require.Equal(t, model.EpisodeError, detail.Episodes[0].Status)
	reloaded.handle(ctx, pressed(10, 10, callback))
	detail, err = feeds.Get("personal")
	require.NoError(t, err)
	require.Equal(t, model.EpisodeNew, detail.Episodes[0].Status)
	require.Contains(t, (*sent)[len(*sent)-1].Text, "Retry queued in My Feed: Broken episode")
	require.True(t, reloaded.state.Awaiting["personal/"+ep.ID])
	require.NoError(t, reloaded.Disconnect())
	require.Empty(t, reloaded.state.Retries)
}

type retryManager struct {
	web.AdminManager
	retried []string
	fail    bool
}

func (m *retryManager) GetDownloadErrors(context.Context, string, int) ([]web.DownloadErrorItem, error) {
	return []web.DownloadErrorItem{{FeedID: "show", FeedTitle: "The Show", EpisodeID: "episode", EpisodeTitle: "The Episode", Error: "failed"}}, nil
}
func (m *retryManager) GetFeedDetail(context.Context, string) (*web.FeedSummary, []*model.Episode, error) {
	return &web.FeedSummary{Title: "The Show", FeedURL: "https://pod.example/show.xml?token=secret"}, []*model.Episode{{ID: "episode", Title: "The Episode"}}, nil
}
func (m *retryManager) RetryEpisode(_ context.Context, f, e string) error {
	if m.fail {
		return errors.New("queue full")
	}
	m.retried = append(m.retried, f+"/"+e)
	return nil
}

func TestRegularErrorsAndRetryCallbacksWithoutDraft(t *testing.T) {
	ctx := context.Background()
	bot, _, sent := interactionBot(t, nil)
	mgr := &retryManager{}
	bot.mgr = mgr
	bot.handle(ctx, incoming(10, 10, "/errors"))
	require.Contains(t, (*sent)[0].Text, "The Show / The Episode")
	cb := (*sent)[0].Buttons[0][0]["callback_data"]
	link := (*sent)[0].Buttons[1][0]["url"]
	require.NotContains(t, link, "secret")
	require.Contains(t, link, "/admin#feed/show/episodes?episode=episode")
	bot.handle(ctx, pressed(10, 10, cb))
	require.Equal(t, []string{"show/episode"}, mgr.retried)
	require.Contains(t, (*sent)[len(*sent)-1].Text, "The Show: The Episode")
	mgr.fail = true
	bot.handle(ctx, pressed(10, 10, cb))
	require.Contains(t, (*sent)[len(*sent)-1].Text, "Retry failed: queue full")
	bot.handle(ctx, pressed(10, 10, "retry:expired"))
	require.Contains(t, (*sent)[len(*sent)-1].Text, "/errors")
}

func TestEpisodeLinks(t *testing.T) {
	for _, raw := range []string{"", "javascript:alert(1)", "https://user:password@example.org/feed.xml"} {
		require.Nil(t, episodeLink(raw, "feed", "episode", false))
	}
	buttons := episodeLink("https://example.org/base/feed.xml?token=secret", "feed", "with spaces/and?query", false)
	u, err := url.Parse(buttons[0][0]["url"])
	require.NoError(t, err)
	require.Equal(t, "/base/admin", u.Path)
	require.Empty(t, u.RawQuery)
	require.Equal(t, "feed/feed/episodes?episode=with+spaces%2Fand%3Fquery", u.Fragment)
}
