package telegram

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mxpv/podsync/pkg/model"
	"github.com/mxpv/podsync/services/web"
	log "github.com/sirupsen/logrus"
)

const draftLifetime = 30 * time.Minute
const maxDrafts = 20

// Retry callbacks use short opaque keys: full feed and episode IDs together
// can exceed Telegram's 64-byte callback_data limit.
type retryAction struct {
	FeedID    string    `json:"feed_id"`
	EpisodeID string    `json:"episode_id"`
	CreatedAt time.Time `json:"created_at"`
}

func (b *Bot) pruneDraftsLocked() {
	for nonce, d := range b.drafts {
		if time.Since(d.CreatedAt) >= draftLifetime {
			delete(b.drafts, nonce)
		}
	}
}

func (b *Bot) startDraft(ctx context.Context, chat int64, rawURL string) {
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return
	}
	nonce := fmt.Sprintf("%x", random)
	b.mu.Lock()
	b.pruneDraftsLocked()
	if len(b.drafts) >= maxDrafts {
		b.mu.Unlock()
		_ = b.send(ctx, chat, "Too many pending additions. Finish one or use /cancel to cancel all.", nil)
		return
	}
	b.drafts[nonce] = draft{URL: rawURL, Nonce: nonce, CreatedAt: time.Now()}
	b.mu.Unlock()
	b.sendFeeds(ctx, chat, 0, nonce)
}

func draftNavigation(nonce, back string) []map[string]string {
	var row []map[string]string
	if back != "" {
		row = append(row, button("Back", "back:"+back+":"+nonce))
	}
	return append(row, button("Cancel", "cancel:"+nonce))
}

func (b *Bot) sendFeeds(ctx context.Context, chat int64, page int, nonce string) {
	b.mu.Lock()
	d, ok := b.drafts[nonce]
	b.mu.Unlock()
	if !ok {
		return
	}
	feeds, err := b.personal.List()
	if err != nil || len(feeds) == 0 {
		_ = b.send(ctx, chat, "Personal Feeds are unavailable.", [][]map[string]string{draftNavigation(nonce, "")})
		return
	}
	const pageSize = 10
	if page < 0 || page > (len(feeds)-1)/pageSize {
		return
	}
	var rows [][]map[string]string
	for i := page * pageSize; i < len(feeds) && i < (page+1)*pageSize; i++ {
		rows = append(rows, []map[string]string{button(feeds[i].Title, "feed:"+feeds[i].ID+":"+nonce)})
	}
	var navigation []map[string]string
	if page > 0 {
		navigation = append(navigation, button("Previous", fmt.Sprintf("page:%d:%s", page-1, nonce)))
	}
	if (page+1)*pageSize < len(feeds) {
		navigation = append(navigation, button("Next", fmt.Sprintf("page:%d:%s", page+1, nonce)))
	}
	if len(navigation) > 0 {
		rows = append(rows, navigation)
	}
	rows = append(rows, draftNavigation(nonce, ""))
	_ = b.send(ctx, chat, "Choose a Personal Feed for:\n"+d.URL, rows)
}

func (b *Bot) sendFormats(ctx context.Context, chat int64, d draft) {
	title := d.FeedID
	if detail, err := b.personal.Get(d.FeedID); err == nil {
		title = detail.Feed.Title
	}
	_ = b.send(ctx, chat, "Choose a format in "+title+":\n"+d.URL, [][]map[string]string{
		{button("Audio", "format:audio:"+d.Nonce), button("Video", "format:video:"+d.Nonce)},
		draftNavigation(d.Nonce, "feeds"),
	})
}

func (b *Bot) sendQuality(ctx context.Context, chat int64, d draft) {
	var rows [][]map[string]string
	prompt := "Choose audio quality:\n"
	if d.Format == "audio" {
		rows = [][]map[string]string{{button("High", "quality:high:"+d.Nonce), button("Low", "quality:low:"+d.Nonce)}}
	} else {
		prompt = "Choose video resolution:\n"
		rows = [][]map[string]string{{button("Original", "height:0:"+d.Nonce), button("720p", "height:720:"+d.Nonce), button("1080p", "height:1080:"+d.Nonce)}, {button("480p", "height:480:"+d.Nonce), button("1440p", "height:1440:"+d.Nonce), button("2160p", "height:2160:"+d.Nonce)}}
	}
	rows = append(rows, draftNavigation(d.Nonce, "format"))
	_ = b.send(ctx, chat, prompt+d.URL, rows)
}

func (b *Bot) handleAction(ctx context.Context, chat int64, action string) {
	if strings.HasPrefix(action, "retry:") {
		b.mu.Lock()
		retry, ok := b.state.Retries[strings.TrimPrefix(action, "retry:")]
		b.mu.Unlock()
		if !ok {
			_ = b.send(ctx, chat, "This Retry button has expired. Use /errors for current errors.", nil)
			return
		}
		b.retryEpisode(ctx, chat, retry.FeedID, retry.EpisodeID)
		return
	}
	separator := strings.LastIndexByte(action, ':')
	if separator < 0 {
		return
	}
	nonce := action[separator+1:]
	action = action[:separator]
	b.mu.Lock()
	b.pruneDraftsLocked()
	d, ok := b.drafts[nonce]
	b.mu.Unlock()
	if !ok {
		_ = b.send(ctx, chat, "This addition is no longer active. Send the URL again to start.", nil)
		return
	}
	switch {
	case action == "cancel":
		b.mu.Lock()
		delete(b.drafts, nonce)
		b.mu.Unlock()
		_ = b.send(ctx, chat, "Cancelled addition:\n"+d.URL, nil)
	case strings.HasPrefix(action, "page:"):
		if page, err := strconv.Atoi(strings.TrimPrefix(action, "page:")); err == nil {
			b.sendFeeds(ctx, chat, page, nonce)
		}
	case action == "back:feeds":
		d.FeedID, d.Format = "", ""
		b.mu.Lock()
		b.drafts[nonce] = d
		b.mu.Unlock()
		b.sendFeeds(ctx, chat, 0, nonce)
	case action == "back:format" && d.FeedID != "":
		d.Format = ""
		b.mu.Lock()
		b.drafts[nonce] = d
		b.mu.Unlock()
		b.sendFormats(ctx, chat, d)
	case strings.HasPrefix(action, "feed:"):
		id := strings.TrimPrefix(action, "feed:")
		if _, err := b.personal.Get(id); err != nil {
			return
		}
		d.FeedID, d.Format = id, ""
		b.mu.Lock()
		b.drafts[nonce] = d
		b.mu.Unlock()
		b.sendFormats(ctx, chat, d)
	case (action == "format:audio" || action == "format:video") && d.FeedID != "":
		d.Format = strings.TrimPrefix(action, "format:")
		b.mu.Lock()
		b.drafts[nonce] = d
		b.mu.Unlock()
		b.sendQuality(ctx, chat, d)
	case strings.HasPrefix(action, "quality:") && d.Format == "audio":
		quality := strings.TrimPrefix(action, "quality:")
		if quality == "high" || quality == "low" {
			b.add(ctx, chat, d, quality, 0)
		}
	case strings.HasPrefix(action, "height:") && d.Format == "video":
		height, err := strconv.Atoi(strings.TrimPrefix(action, "height:"))
		if err != nil {
			return
		}
		switch height {
		case 0, 480, 720, 1080, 1440, 2160:
			b.add(ctx, chat, d, "high", height)
		}
	}
}

func (b *Bot) add(ctx context.Context, chat int64, d draft, quality string, height int) {
	if d.FeedID == "" {
		return
	}
	ep, err := b.personal.AddURL(ctx, d.FeedID, d.URL, "", d.Format, quality, height)
	if err != nil {
		_ = b.send(ctx, chat, "Could not add URL: "+err.Error(), [][]map[string]string{draftNavigation(d.Nonce, "format")})
		return
	}
	title, feedURL := d.FeedID, ""
	if detail, err := b.personal.Get(d.FeedID); err == nil {
		title, feedURL = detail.Feed.Title, detail.Feed.FeedURL
	}
	b.mu.Lock()
	delete(b.drafts, d.Nonce)
	b.state.Awaiting[d.FeedID+"/"+ep.ID] = true
	if saveErr := b.saveLocked(); saveErr != nil {
		log.WithError(saveErr).Error("save telegram pending episode")
	}
	b.mu.Unlock()
	_ = b.send(ctx, chat, fmt.Sprintf("Queued in %s: %s\nEpisode ID: %s", title, ep.Title, ep.ID), episodeLink(feedURL, d.FeedID, ep.ID, true))
}

func episodeLink(feedURL, feedID, episodeID string, personal bool) [][]map[string]string {
	u, err := url.Parse(feedURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil
	}
	// Preserve deployments hosted under a path prefix; never forward RSS tokens.
	u.Path = strings.TrimSuffix(u.Path, "/"+feedID+".xml") + "/admin"
	u.RawPath, u.RawQuery = "", ""
	if personal {
		u.Fragment = "personal/" + url.PathEscape(feedID)
	} else {
		u.Fragment = "feed/" + url.PathEscape(feedID) + "/episodes"
	}
	if episodeID != "" {
		u.Fragment += "?episode=" + url.QueryEscape(episodeID)
	}
	return [][]map[string]string{{{"text": "Open episode", "url": u.String()}}}
}

// episodeNoticeLocked registers retry targets in the same persisted state as
// notifications. Older state files without buttons remain readable.
func (b *Bot) episodeNoticeLocked(text, feedID, episodeID, feedURL string, personal, retry bool) notice {
	item := notice{Text: text, Buttons: episodeLink(feedURL, feedID, episodeID, personal)}
	if retry {
		sum := sha256.Sum256([]byte(feedID + "\x00" + episodeID))
		key := fmt.Sprintf("%x", sum[:12])
		if b.state.Retries == nil {
			b.state.Retries = map[string]retryAction{}
		}
		b.state.Retries[key] = retryAction{FeedID: feedID, EpisodeID: episodeID, CreatedAt: time.Now()}
		if len(b.state.Retries) > 500 {
			oldest := key
			for k, action := range b.state.Retries {
				if action.CreatedAt.Before(b.state.Retries[oldest].CreatedAt) {
					oldest = k
				}
			}
			delete(b.state.Retries, oldest)
		}
		item.Buttons = append([][]map[string]string{{button("Retry", "retry:"+key)}}, item.Buttons...)
	}
	return item
}

func (b *Bot) sendErrors(ctx context.Context, chat int64) {
	var items []web.DownloadErrorItem
	if b.mgr != nil {
		var err error
		items, err = b.mgr.GetDownloadErrors(ctx, "", 5)
		if err != nil {
			_ = b.send(ctx, chat, "Errors unavailable: "+err.Error(), nil)
			return
		}
	}
	if b.personal != nil {
		if feeds, err := b.personal.List(); err == nil {
			for _, f := range feeds {
				if len(items) >= 5 {
					break
				}
				if detail, err := b.personal.Get(f.ID); err == nil {
					for _, ep := range detail.Episodes {
						if ep.Status == model.EpisodeError {
							items = append(items, web.DownloadErrorItem{FeedID: f.ID, FeedTitle: f.Title, EpisodeID: ep.ID, EpisodeTitle: ep.Title, Error: ep.Error})
						}
						if len(items) >= 5 {
							break
						}
					}
				}
			}
		}
	}
	if len(items) == 0 {
		_ = b.send(ctx, chat, "No current download errors.", nil)
		return
	}
	for _, item := range items {
		feedURL, isPersonal := b.feedLocation(ctx, item.FeedID)
		text := fmt.Sprintf("%s / %s\n%s", item.FeedTitle, item.EpisodeTitle, item.Error)
		b.mu.Lock()
		n := b.episodeNoticeLocked(text, item.FeedID, item.EpisodeID, feedURL, isPersonal, true)
		err := b.saveLocked()
		b.mu.Unlock()
		if err != nil {
			log.WithError(err).Error("save telegram retry buttons")
		}
		_ = b.send(ctx, chat, n.Text, n.Buttons)
	}
}

func (b *Bot) feedLocation(ctx context.Context, feedID string) (string, bool) {
	if b.personal != nil {
		if detail, err := b.personal.Get(feedID); err == nil {
			return detail.Feed.FeedURL, true
		}
	}
	if b.mgr != nil {
		if f, _, err := b.mgr.GetFeedDetail(ctx, feedID); err == nil && f != nil {
			return f.FeedURL, false
		}
	}
	return "", false
}

func (b *Bot) retryEpisode(ctx context.Context, chat int64, feedID, episodeID string) {
	var err error
	title, epTitle, feedURL, isPersonal := feedID, episodeID, "", false
	if b.personal != nil {
		if detail, getErr := b.personal.Get(feedID); getErr == nil {
			isPersonal = true
			title, feedURL = detail.Feed.Title, detail.Feed.FeedURL
			for _, ep := range detail.Episodes {
				if ep.ID == episodeID {
					epTitle = ep.Title
					break
				}
			}
			err = b.personal.Retry(ctx, feedID, episodeID)
		}
	}
	if !isPersonal {
		if b.mgr == nil {
			_ = b.send(ctx, chat, "Retry failed: feed is unavailable.", nil)
			return
		}
		if f, episodes, getErr := b.mgr.GetFeedDetail(ctx, feedID); getErr == nil && f != nil {
			title, feedURL = f.Title, f.FeedURL
			for _, ep := range episodes {
				if ep.ID == episodeID {
					epTitle = ep.Title
					break
				}
			}
		}
		err = b.mgr.RetryEpisode(ctx, feedID, episodeID)
	}
	if err != nil {
		_ = b.send(ctx, chat, "Retry failed: "+err.Error(), nil)
		return
	}
	b.mu.Lock()
	b.state.Awaiting[feedID+"/"+episodeID] = true
	if err := b.saveLocked(); err != nil {
		log.WithError(err).Error("save telegram pending retry")
	}
	b.mu.Unlock()
	_ = b.send(ctx, chat, fmt.Sprintf("Retry queued in %s: %s", title, epTitle), episodeLink(feedURL, feedID, episodeID, isPersonal))
}
