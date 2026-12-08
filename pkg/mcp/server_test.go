package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mxpv/podsync/pkg/feed"
	"github.com/mxpv/podsync/pkg/model"
	"github.com/mxpv/podsync/services/web"
)

type mockAdminManager struct {
	feeds         []web.FeedSummary
	stats         *web.SystemStats
	tokens        []web.TokenInfo
	addFeedErr    error
	updFeedErr    error
	retryErr      error
	delFeedErr    error
	updTokenErr   error
	networkConfig web.NetworkConfigInfo
	podsyncUpdate web.PodsyncUpdateInfo
}

func (m *mockAdminManager) ListFeeds(ctx context.Context) ([]web.FeedSummary, error) {
	return m.feeds, nil
}

func (m *mockAdminManager) GetFeedsStatus(ctx context.Context) ([]web.FeedStatusItem, error) {
	result := make([]web.FeedStatusItem, 0, len(m.feeds))
	for _, f := range m.feeds {
		status := web.FeedStatusIdle
		if f.Updating {
			status = web.FeedStatusRunning
		}
		result = append(result, web.FeedStatusItem{ID: f.ID, Status: status})
	}
	return result, nil
}

func (m *mockAdminManager) GetFeedDetail(ctx context.Context, id string) (*web.FeedSummary, []*model.Episode, error) {
	for _, f := range m.feeds {
		if f.ID == id {
			return &f, []*model.Episode{
				{ID: "ep1", Title: "Episode 1", Status: model.EpisodeDownloaded},
			}, nil
		}
	}
	return nil, nil, nil
}

func (m *mockAdminManager) GetFeedEpisodes(ctx context.Context, id string, query web.EpisodeQuery) (*web.EpisodePageResult, error) {
	for _, f := range m.feeds {
		if f.ID == id {
			return &web.EpisodePageResult{
				Episodes: []*model.Episode{
					{ID: "ep1", Title: "Episode 1", Status: model.EpisodeDownloaded},
				},
				Total:    1,
				Matching: 1,
				Limit:    query.Limit,
				Offset:   query.Offset,
			}, nil
		}
	}
	return &web.EpisodePageResult{Episodes: []*model.Episode{}}, nil
}

func (m *mockAdminManager) AddFeed(ctx context.Context, cfg *feed.Config) error {
	if m.addFeedErr != nil {
		return m.addFeedErr
	}
	cfg.ID = "NEW_FEED"
	m.feeds = append(m.feeds, web.FeedSummary{ID: cfg.ID, URL: cfg.URL})
	return nil
}

func (m *mockAdminManager) UpdateFeed(ctx context.Context, id string, update *web.FeedConfigUpdate) error {
	return m.updFeedErr
}

func (m *mockAdminManager) DeleteFeed(ctx context.Context, id string, deleteFiles bool) error {
	return m.delFeedErr
}

func (m *mockAdminManager) TriggerUpdate(ctx context.Context, id string) error {
	return m.updFeedErr
}

func (m *mockAdminManager) TriggerUpdateAll(ctx context.Context) ([]string, error) {
	if m.updFeedErr != nil {
		return nil, m.updFeedErr
	}
	var ids []string
	for _, f := range m.feeds {
		ids = append(ids, f.ID)
	}
	return ids, nil
}

func (m *mockAdminManager) RetryEpisode(ctx context.Context, feedID, episodeID string) error {
	return m.retryErr
}

func (m *mockAdminManager) GetTokens(ctx context.Context) []web.TokenInfo {
	return m.tokens
}

func (m *mockAdminManager) UpdateTokens(ctx context.Context, provider string, tokens []string) error {
	return m.updTokenErr
}

func (m *mockAdminManager) AddTokens(ctx context.Context, provider string, tokens []string) error {
	return m.updTokenErr
}

func (m *mockAdminManager) DeleteToken(ctx context.Context, provider string, index int) error {
	return m.updTokenErr
}

func (m *mockAdminManager) GetSystemStats(ctx context.Context) (*web.SystemStats, error) {
	return m.stats, nil
}

func (m *mockAdminManager) GetPodsyncUpdate(ctx context.Context, force ...bool) (*web.PodsyncUpdateInfo, error) {
	return &m.podsyncUpdate, nil
}

func (m *mockAdminManager) ApplyPodsyncUpdate(ctx context.Context) (*web.PodsyncUpdateInfo, error) {
	return &m.podsyncUpdate, nil
}

func (m *mockAdminManager) GetDownloaderConfig(ctx context.Context) (*web.DownloaderConfigInfo, error) {
	return &web.DownloaderConfigInfo{
		Timeout:        10,
		HasCookiesFile: false,
	}, nil
}

func (m *mockAdminManager) CheckYtDlpUpdate(context.Context) (*web.YtDlpVersionInfo, error) {
	return &web.YtDlpVersionInfo{CurrentVersion: "2026.10.26", LatestVersion: "2026.11.23", UpdateAvailable: true}, nil
}

func (m *mockAdminManager) UpdateDownloaderConfig(ctx context.Context, cfg *web.DownloaderConfigUpdate) error {
	return nil
}

func (m *mockAdminManager) GetNetworkConfig(ctx context.Context) (*web.NetworkConfigInfo, error) {
	return &web.NetworkConfigInfo{DNSServers: append([]string(nil), m.networkConfig.DNSServers...)}, nil
}

func (m *mockAdminManager) UpdateNetworkConfig(ctx context.Context, cfg *web.NetworkConfigUpdate) error {
	if cfg.DNSServers != nil {
		m.networkConfig.DNSServers = append([]string(nil), (*cfg.DNSServers)...)
	}
	return nil
}

func (m *mockAdminManager) GetCookiesContent(ctx context.Context) (string, error) {
	return "", nil
}

func (m *mockAdminManager) UpdateCookiesContent(ctx context.Context, content string) error {
	return nil
}

func (m *mockAdminManager) TestDownloader(ctx context.Context, testURL string) (*web.TestDownloaderResult, error) {
	return &web.TestDownloaderResult{
		Success: true,
		Title:   "Test Title",
		Channel: "Test Channel",
	}, nil
}

func (m *mockAdminManager) GetDownloadErrors(ctx context.Context, feedID string, limit int) ([]web.DownloadErrorItem, error) {
	return []web.DownloadErrorItem{
		{FeedID: "TEST", EpisodeID: "ep1", EpisodeTitle: "Failed Ep", Error: "Sign in to confirm you are not a bot", Recommendation: "Configure cookies"},
	}, nil
}

func (m *mockAdminManager) GetRecentDownloads(ctx context.Context, feedID string, limit int) ([]web.RecentDownloadItem, error) {
	return []web.RecentDownloadItem{
		{FeedID: "TEST", EpisodeID: "ep2", EpisodeTitle: "Downloaded Ep", MediaURL: "http://localhost:8080/TEST/ep2.mp3"},
	}, nil
}

func (m *mockAdminManager) GetSyncStatus(ctx context.Context) (*web.SyncStatusInfo, error) {
	return &web.SyncStatusInfo{
		ActiveFeeds:        1,
		DownloadedEpisodes: 5,
		FailedEpisodes:     1,
	}, nil
}

func (m *mockAdminManager) UpdateAdminSecurity(ctx context.Context, maxAttempts int, window, lockout string) error {
	return nil
}

func (m *mockAdminManager) ChangePassword(ctx context.Context, oldPassword, newPassword string) error {
	return nil
}

func (m *mockAdminManager) GetSystemLogs(ctx context.Context, filter web.LogFilter) (*web.LogResult, error) {
	return &web.LogResult{
		Entries: []web.LogEntry{
			{ID: 1, Level: "info", Message: "mock log entry"},
		},
		Total:        1,
		CurrentLevel: "info",
	}, nil
}

func (m *mockAdminManager) ClearSystemLogs(ctx context.Context) error {
	return nil
}

func (m *mockAdminManager) SetLogLevel(ctx context.Context, level string) (string, error) {
	return level, nil
}

func (m *mockAdminManager) GetLogLevel(ctx context.Context) string {
	return "info"
}

func (m *mockAdminManager) DownloadLogs(ctx context.Context) ([]byte, string, error) {
	return []byte("mock log content\n"), "podsync.log", nil
}

func (m *mockAdminManager) ListAudiobookDirs(ctx context.Context) ([]web.AudiobookDirInfo, error) {
	return []web.AudiobookDirInfo{
		{
			Name:            "Orwell - 1984",
			Path:            "/data/audiobooks/Orwell - 1984",
			FileCount:       12,
			HasCover:        true,
			TotalSize:       1024000,
			SuggestedTitle:  "1984",
			SuggestedAuthor: "Orwell",
		},
	}, nil
}

func (m *mockAdminManager) ImportAudiobook(ctx context.Context, req *web.ImportAudiobookRequest) (*feed.Config, error) {
	return &feed.Config{
		ID:           req.ID,
		URL:          "audiobook://" + req.DirName,
		Format:       model.FormatCustom,
		PlaylistSort: model.SortingAsc,
	}, nil
}

func (m *mockAdminManager) GetAudiobooksDir() string {
	return "/data/audiobooks"
}

func (m *mockAdminManager) SaveAudiobookFile(bookDir string, filename string, r io.Reader) error {
	return nil
}

func (m *mockAdminManager) DeleteAudiobookDir(ctx context.Context, dirName string) error {
	return nil
}

func (m *mockAdminManager) SaveCoverImage(ctx context.Context, feedID string, filename string, r io.Reader) (*web.CoverUploadResult, error) {
	rel := "/" + feedID + "/cover.jpg"
	if feedID == "" {
		rel = "/covers/cover.jpg"
	}
	return &web.CoverUploadResult{
		URL:      "http://localhost:8080" + rel,
		RelURL:   rel,
		FeedID:   feedID,
		Filename: "cover.jpg",
	}, nil
}

func (m *mockAdminManager) CreateSystemBackup(ctx context.Context, includeSecrets bool, w io.Writer) (*web.BackupInfo, error) {
	return &web.BackupInfo{}, nil
}
func (m *mockAdminManager) InspectSystemBackup(ctx context.Context, r io.Reader) (*web.BackupInfo, error) {
	return &web.BackupInfo{}, nil
}
func (m *mockAdminManager) RestoreSystemBackup(ctx context.Context, r io.Reader, opts web.BackupRestoreOptions) (*web.BackupInfo, error) {
	return &web.BackupInfo{}, nil
}

func setupTestServer() (*Server, *mockAdminManager) {
	mockMgr := &mockAdminManager{
		feeds: []web.FeedSummary{
			{ID: "TEST", Title: "Test Feed", URL: "https://youtube.com/channel/test"},
		},
		stats: &web.SystemStats{
			Version:   "v2.13.9",
			HasYtDlp:  true,
			HasFFmpeg: true,
			MemoryMB:  42.5,
		},
		tokens: []web.TokenInfo{
			{Provider: "youtube", Tokens: []string{"AIza••••9Y4"}, FromEnv: false},
		},
		podsyncUpdate: web.PodsyncUpdateInfo{
			CurrentVersion:  "v2.13.9",
			LatestVersion:   "v2.14.0",
			UpdateAvailable: true,
			CanUpdate:       true,
			Message:         "Podsync v2.14.0 was installed and will restart now.",
		},
	}
	return NewServer(mockMgr), mockMgr
}

func TestInitialize(t *testing.T) {
	server, _ := setupTestServer()
	ctx := context.Background()

	req := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test-client","version":"1.0"}}}`
	respBytes, err := server.HandleMessage(ctx, []byte(req))
	require.NoError(t, err)

	var resp JSONRPCResponse
	err = json.Unmarshal(respBytes, &resp)
	require.NoError(t, err)
	assert.Equal(t, float64(1), resp.ID)
	assert.Nil(t, resp.Error)

	var initResult InitializeResult
	resData, _ := json.Marshal(resp.Result)
	err = json.Unmarshal(resData, &initResult)
	require.NoError(t, err)
	assert.Equal(t, ProtocolVersion, initResult.ProtocolVersion)
	assert.Equal(t, "podsync-mcp", initResult.ServerInfo.Name)
	assert.Equal(t, "dev", initResult.ServerInfo.Version)
	assert.NotNil(t, initResult.Capabilities.Tools)
	assert.NotNil(t, initResult.Capabilities.Resources)
}

func TestInitializeBuildVersion(t *testing.T) {
	server, _ := setupTestServer()
	server.SetVersion("v2.22.0")
	resp, err := server.HandleMessage(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	require.NoError(t, err)
	var result struct {
		Result InitializeResult `json:"result"`
	}
	require.NoError(t, json.Unmarshal(resp, &result))
	assert.Equal(t, "v2.22.0", result.Result.ServerInfo.Version)
}

func TestToolsList(t *testing.T) {
	server, _ := setupTestServer()
	ctx := context.Background()

	req := `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	respBytes, err := server.HandleMessage(ctx, []byte(req))
	require.NoError(t, err)

	var resp JSONRPCResponse
	err = json.Unmarshal(respBytes, &resp)
	require.NoError(t, err)
	assert.Nil(t, resp.Error)

	var listResult ListToolsResult
	resData, _ := json.Marshal(resp.Result)
	err = json.Unmarshal(resData, &listResult)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(listResult.Tools), 7)

	names := make(map[string]bool)
	for _, tool := range listResult.Tools {
		names[tool.Name] = true
	}
	assert.True(t, names["list_feeds"])
	assert.True(t, names["get_feed"])
	assert.True(t, names["add_feed"])
	assert.True(t, names["delete_feed"])
	assert.True(t, names["get_system_stats"])
	assert.True(t, names["get_tokens"])
}

func TestToolsCall(t *testing.T) {
	server, mgr := setupTestServer()
	ctx := context.Background()

	t.Run("list_feeds", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_feeds","arguments":{}}}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)

		var resp JSONRPCResponse
		err = json.Unmarshal(respBytes, &resp)
		require.NoError(t, err)
		assert.Nil(t, resp.Error)

		var callResult CallToolResult
		resData, _ := json.Marshal(resp.Result)
		_ = json.Unmarshal(resData, &callResult)
		assert.False(t, callResult.IsError)
		require.Len(t, callResult.Content, 1)
		assert.Contains(t, callResult.Content[0].Text, "TEST")
	})

	t.Run("add_feed", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"add_feed","arguments":{"url":"https://youtube.com/channel/new","format":"audio"}}}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)

		var resp JSONRPCResponse
		err = json.Unmarshal(respBytes, &resp)
		require.NoError(t, err)
		assert.Nil(t, resp.Error)

		var callResult CallToolResult
		resData, _ := json.Marshal(resp.Result)
		_ = json.Unmarshal(resData, &callResult)
		assert.False(t, callResult.IsError)
		assert.Contains(t, callResult.Content[0].Text, "Successfully added feed")
	})

	t.Run("update_all_feeds", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":99,"method":"tools/call","params":{"name":"update_all_feeds","arguments":{}}}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)

		var resp JSONRPCResponse
		err = json.Unmarshal(respBytes, &resp)
		require.NoError(t, err)
		assert.Nil(t, resp.Error)

		var callResult CallToolResult
		resData, _ := json.Marshal(resp.Result)
		_ = json.Unmarshal(resData, &callResult)
		assert.False(t, callResult.IsError)
		require.Len(t, callResult.Content, 1)
		assert.Contains(t, callResult.Content[0].Text, "Update triggered for 2 feed(s)")
	})

	t.Run("get_system_stats", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"get_system_stats","arguments":{}}}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)

		var resp JSONRPCResponse
		err = json.Unmarshal(respBytes, &resp)
		require.NoError(t, err)
		assert.Nil(t, resp.Error)
		resData, _ := json.Marshal(resp.Result)
		assert.Contains(t, string(resData), "v2.13.9")
	})

	t.Run("get_podsync_update", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":64,"method":"tools/call","params":{"name":"get_podsync_update","arguments":{}}}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)
		var resp JSONRPCResponse
		require.NoError(t, json.Unmarshal(respBytes, &resp))
		require.Nil(t, resp.Error)
		resData, _ := json.Marshal(resp.Result)
		assert.Contains(t, string(resData), "v2.14.0")
	})

	t.Run("update_podsync", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":65,"method":"tools/call","params":{"name":"update_podsync","arguments":{}}}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)
		var resp JSONRPCResponse
		require.NoError(t, json.Unmarshal(respBytes, &resp))
		require.Nil(t, resp.Error)
		resData, _ := json.Marshal(resp.Result)
		assert.Contains(t, string(resData), "will restart now")
	})

	t.Run("get_downloader_config", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":60,"method":"tools/call","params":{"name":"get_downloader_config","arguments":{}}}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)

		var resp JSONRPCResponse
		err = json.Unmarshal(respBytes, &resp)
		require.NoError(t, err)
		assert.Nil(t, resp.Error)
		resData, _ := json.Marshal(resp.Result)
		assert.Contains(t, string(resData), "timeout")
	})

	t.Run("update_downloader_config", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":61,"method":"tools/call","params":{"name":"update_downloader_config","arguments":{"timeout":25,"language":"ru"}}}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)

		var resp JSONRPCResponse
		err = json.Unmarshal(respBytes, &resp)
		require.NoError(t, err)
		assert.Nil(t, resp.Error)
		resData, _ := json.Marshal(resp.Result)
		assert.Contains(t, string(resData), "Successfully updated downloader configuration")
	})

	t.Run("get_network_config", func(t *testing.T) {
		mgr.networkConfig.DNSServers = []string{"1.1.1.1"}
		req := `{"jsonrpc":"2.0","id":62,"method":"tools/call","params":{"name":"get_network_config","arguments":{}}}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)

		var resp JSONRPCResponse
		require.NoError(t, json.Unmarshal(respBytes, &resp))
		require.Nil(t, resp.Error)
		resData, _ := json.Marshal(resp.Result)
		assert.Contains(t, string(resData), "1.1.1.1")
	})

	t.Run("update_network_config", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":63,"method":"tools/call","params":{"name":"update_network_config","arguments":{"dns_servers":["9.9.9.9","1.1.1.1"]}}}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)

		var resp JSONRPCResponse
		require.NoError(t, json.Unmarshal(respBytes, &resp))
		require.Nil(t, resp.Error)
		resData, _ := json.Marshal(resp.Result)
		assert.Contains(t, string(resData), "Successfully updated network DNS configuration")
		assert.Equal(t, []string{"9.9.9.9", "1.1.1.1"}, mgr.networkConfig.DNSServers)
	})

	t.Run("get_download_errors", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"get_download_errors","arguments":{}}}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)

		var resp JSONRPCResponse
		err = json.Unmarshal(respBytes, &resp)
		require.NoError(t, err)
		assert.Nil(t, resp.Error)

		var callResult CallToolResult
		resData, _ := json.Marshal(resp.Result)
		_ = json.Unmarshal(resData, &callResult)
		assert.False(t, callResult.IsError)
		assert.Contains(t, callResult.Content[0].Text, "Sign in to confirm you are not a bot")
		assert.Contains(t, callResult.Content[0].Text, "Configure cookies")
	})

	t.Run("get_recent_downloads", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"get_recent_downloads","arguments":{}}}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)

		var resp JSONRPCResponse
		err = json.Unmarshal(respBytes, &resp)
		require.NoError(t, err)
		assert.Nil(t, resp.Error)

		var callResult CallToolResult
		resData, _ := json.Marshal(resp.Result)
		_ = json.Unmarshal(resData, &callResult)
		assert.False(t, callResult.IsError)
		assert.Contains(t, callResult.Content[0].Text, "Downloaded Ep")
	})

	t.Run("get_sync_status", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"get_sync_status","arguments":{}}}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)

		var resp JSONRPCResponse
		err = json.Unmarshal(respBytes, &resp)
		require.NoError(t, err)
		assert.Nil(t, resp.Error)

		var callResult CallToolResult
		resData, _ := json.Marshal(resp.Result)
		_ = json.Unmarshal(resData, &callResult)
		assert.False(t, callResult.IsError)
		assert.Contains(t, callResult.Content[0].Text, "downloaded_episodes")
	})

	t.Run("delete_tokens_all", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"delete_tokens","arguments":{"provider":"youtube"}}}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)

		var resp JSONRPCResponse
		err = json.Unmarshal(respBytes, &resp)
		require.NoError(t, err)
		assert.Nil(t, resp.Error)

		var callResult CallToolResult
		resData, _ := json.Marshal(resp.Result)
		_ = json.Unmarshal(resData, &callResult)
		assert.False(t, callResult.IsError)
		assert.Contains(t, callResult.Content[0].Text, "Successfully deleted all API tokens")
	})

	t.Run("delete_tokens_single_index", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"delete_tokens","arguments":{"provider":"youtube","index":1}}}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)

		var resp JSONRPCResponse
		err = json.Unmarshal(respBytes, &resp)
		require.NoError(t, err)
		assert.Nil(t, resp.Error)

		var callResult CallToolResult
		resData, _ := json.Marshal(resp.Result)
		_ = json.Unmarshal(resData, &callResult)
		assert.False(t, callResult.IsError)
		assert.Contains(t, callResult.Content[0].Text, "Successfully deleted token #1")
	})

	t.Run("get_system_logs", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"get_system_logs","arguments":{"level":"info","limit":20}}}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)

		var resp JSONRPCResponse
		err = json.Unmarshal(respBytes, &resp)
		require.NoError(t, err)
		assert.Nil(t, resp.Error)

		var callResult CallToolResult
		resData, _ := json.Marshal(resp.Result)
		_ = json.Unmarshal(resData, &callResult)
		assert.False(t, callResult.IsError)
		assert.Contains(t, callResult.Content[0].Text, "mock log entry")
	})

	t.Run("list_audiobook_dirs", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"list_audiobook_dirs","arguments":{}}}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)

		var resp JSONRPCResponse
		err = json.Unmarshal(respBytes, &resp)
		require.NoError(t, err)
		assert.Nil(t, resp.Error)

		var callResult CallToolResult
		resData, _ := json.Marshal(resp.Result)
		_ = json.Unmarshal(resData, &callResult)
		assert.False(t, callResult.IsError)
		assert.Contains(t, callResult.Content[0].Text, "Orwell - 1984")
	})

	t.Run("import_audiobook", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":13,"method":"tools/call","params":{"name":"import_audiobook","arguments":{"dir_name":"Orwell - 1984","feed_id":"1984","title":"Nineteen Eighty-Four"}}}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)

		var resp JSONRPCResponse
		err = json.Unmarshal(respBytes, &resp)
		require.NoError(t, err)
		assert.Nil(t, resp.Error)

		var callResult CallToolResult
		resData, _ := json.Marshal(resp.Result)
		_ = json.Unmarshal(resData, &callResult)
		assert.False(t, callResult.IsError)
		assert.Contains(t, callResult.Content[0].Text, "Successfully imported audiobook as feed")
	})
}

func TestResources(t *testing.T) {
	server, _ := setupTestServer()
	ctx := context.Background()

	t.Run("list", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":6,"method":"resources/list"}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)

		var resp JSONRPCResponse
		_ = json.Unmarshal(respBytes, &resp)
		assert.Nil(t, resp.Error)

		var res ListResourcesResult
		resData, _ := json.Marshal(resp.Result)
		_ = json.Unmarshal(resData, &res)
		assert.Len(t, res.Resources, 6)
	})

	t.Run("read", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":7,"method":"resources/read","params":{"uri":"podsync://feeds"}}`
		respBytes, err := server.HandleMessage(ctx, []byte(req))
		require.NoError(t, err)

		var resp JSONRPCResponse
		_ = json.Unmarshal(respBytes, &resp)
		assert.Nil(t, resp.Error)

		var res ReadResourceResult
		resData, _ := json.Marshal(resp.Result)
		_ = json.Unmarshal(resData, &res)
		require.Len(t, res.Contents, 1)
		assert.Contains(t, res.Contents[0].Text, "TEST")
	})
}

func TestHTTPHandler(t *testing.T) {
	server, _ := setupTestServer()
	handler := NewHTTPHandler(server)

	t.Run("direct json-rpc POST", func(t *testing.T) {
		reqBody := `{"jsonrpc":"2.0","id":10,"method":"ping"}`
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(reqBody))
		w := httptest.NewRecorder()

		handler.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), `"id":10`)
	})

	t.Run("status endpoint GET", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/mcp", nil)
		w := httptest.NewRecorder()

		handler.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), "podsync-mcp")
	})
}

func TestRunStdio(t *testing.T) {
	server, _ := setupTestServer()
	ctx := context.Background()

	input := `{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n"

	in := strings.NewReader(input)
	out := &bytes.Buffer{}

	err := RunStdio(ctx, server, in, out)
	require.NoError(t, err)

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	require.Len(t, lines, 1)
	assert.Contains(t, lines[0], `"id":1`)
}

func TestMCPToolsDocumentationSync(t *testing.T) {
	server, _ := setupTestServer()
	tools := server.getToolDefinitions()
	require.NotEmpty(t, tools)

	// 1. Verify services/web/ui/index.html
	uiPath := filepath.Join("..", "..", "services", "web", "ui", "index.html")
	uiBytes, err := os.ReadFile(uiPath)
	require.NoError(t, err, "failed to read services/web/ui/index.html")
	uiContent := string(uiBytes)

	// 2. Verify html/index.html
	htmlPath := filepath.Join("..", "..", "html", "index.html")
	htmlBytes, err := os.ReadFile(htmlPath)
	require.NoError(t, err, "failed to read html/index.html")
	assert.Equal(t, string(uiBytes), string(htmlBytes), "services/web/ui/index.html and html/index.html must be byte-for-byte identical")

	// 3. Verify docs/mcp.md
	docsPath := filepath.Join("..", "..", "docs", "mcp.md")
	docsBytes, err := os.ReadFile(docsPath)
	require.NoError(t, err, "failed to read docs/mcp.md")
	docsContent := string(docsBytes)

	// 4. Verify AGENTS.md
	agentsPath := filepath.Join("..", "..", "AGENTS.md")
	agentsBytes, err := os.ReadFile(agentsPath)
	require.NoError(t, err, "failed to read AGENTS.md")
	agentsContent := string(agentsBytes)

	for _, tool := range tools {
		expectedHTMLSnippet := fmt.Sprintf("<td><code>%s</code></td>", tool.Name)
		assert.Contains(t, uiContent, expectedHTMLSnippet, "Tool %q is registered in MCP server but missing from services/web/ui/index.html", tool.Name)

		expectedDocsSnippet := fmt.Sprintf("`%s`", tool.Name)
		assert.Contains(t, docsContent, expectedDocsSnippet, "Tool %q is registered in MCP server but missing from docs/mcp.md", tool.Name)
		assert.Contains(t, agentsContent, expectedDocsSnippet, "Tool %q is registered in MCP server but missing from AGENTS.md", tool.Name)
	}

	assert.Contains(t, docsContent, fmt.Sprintf("%d specialized tools", len(tools)), "docs/mcp.md tool count is out of date")
	assert.Contains(t, agentsContent, fmt.Sprintf("%d MCP tools", len(tools)), "AGENTS.md tool count is out of date")
}

// adminManagerMCPExposure makes MCP availability an explicit decision for every
// AdminManager capability. Add an entry whenever AdminManager gains a method:
// name the MCP tool, or leave Tool empty and record why it is web-only.
var adminManagerMCPExposure = map[string]struct {
	Tool   string
	Reason string
}{
	"ListFeeds":              {Tool: "list_feeds"},
	"GetFeedsStatus":         {Reason: "Dashboard-only lightweight status polling."},
	"GetFeedDetail":          {Tool: "get_feed"},
	"GetFeedEpisodes":        {Reason: "Dashboard-only paginated episode browsing; get_feed provides MCP episode details."},
	"AddFeed":                {Tool: "add_feed"},
	"UpdateFeed":             {Tool: "update_feed_config"},
	"DeleteFeed":             {Tool: "delete_feed"},
	"TriggerUpdate":          {Tool: "update_feed"},
	"TriggerUpdateAll":       {Tool: "update_all_feeds"},
	"RetryEpisode":           {Tool: "retry_episode"},
	"GetTokens":              {Tool: "get_tokens"},
	"UpdateTokens":           {Tool: "update_tokens"},
	"AddTokens":              {Tool: "update_tokens"},
	"DeleteToken":            {Tool: "delete_tokens"},
	"GetSystemStats":         {Tool: "get_system_stats"},
	"GetPodsyncUpdate":       {Tool: "get_podsync_update"},
	"ApplyPodsyncUpdate":     {Tool: "update_podsync"},
	"GetDownloaderConfig":    {Tool: "get_downloader_config"},
	"CheckYtDlpUpdate":       {Reason: "yt-dlp release checks are part of the authenticated downloader diagnostics; get_downloader_config returns the installed version."},
	"UpdateDownloaderConfig": {Tool: "update_downloader_config"},
	"GetNetworkConfig":       {Tool: "get_network_config"},
	"UpdateNetworkConfig":    {Tool: "update_network_config"},
	"GetCookiesContent":      {Reason: "Cookies contain sensitive session data and are available only to the authenticated web admin."},
	"UpdateCookiesContent":   {Reason: "Cookies contain sensitive session data and are available only to the authenticated web admin."},
	"TestDownloader":         {Tool: "test_downloader"},
	"GetDownloadErrors":      {Tool: "get_download_errors"},
	"GetRecentDownloads":     {Tool: "get_recent_downloads"},
	"GetSyncStatus":          {Tool: "get_sync_status"},
	"ChangePassword":         {Reason: "Credential changes are available only through the authenticated web admin."},
	"UpdateAdminSecurity":    {Reason: "Login protection settings are available only through the authenticated web admin."},
	"GetSystemLogs":          {Tool: "get_system_logs"},
	"ClearSystemLogs":        {Reason: "Destructive log maintenance is available only through the authenticated web admin."},
	"SetLogLevel":            {Reason: "Runtime logging configuration is available only through the authenticated web admin."},
	"GetLogLevel":            {Reason: "Runtime logging configuration is available only through the authenticated web admin."},
	"DownloadLogs":           {Reason: "Log-file download is available only through the authenticated web admin."},
	"ListAudiobookDirs":      {Tool: "list_audiobook_dirs"},
	"ImportAudiobook":        {Tool: "import_audiobook"},
	"GetAudiobooksDir":       {Reason: "Local filesystem path is exposed only to the authenticated web admin."},
	"SaveAudiobookFile":      {Reason: "Multipart file upload is available only through the authenticated web admin."},
	"DeleteAudiobookDir":     {Tool: "delete_audiobook_dir"},
	"SaveCoverImage":         {Reason: "Multipart cover upload is available only through the authenticated web admin."},
	"CreateSystemBackup":     {Tool: "create_system_backup"},
	"InspectSystemBackup":    {Tool: "get_backup_info"},
	"RestoreSystemBackup":    {Reason: "Destructive restore requires the authenticated web admin confirmation flow."},
}

func TestAdminManagerMCPCoverage(t *testing.T) {
	methods := adminManagerMethods(t)
	covered := make([]string, 0, len(adminManagerMCPExposure))
	for method := range adminManagerMCPExposure {
		covered = append(covered, method)
	}
	sort.Strings(covered)
	assert.Equal(t, methods, covered, "every AdminManager method must explicitly declare its MCP exposure")

	server, _ := setupTestServer()
	registered := make(map[string]struct{})
	for _, tool := range server.getToolDefinitions() {
		registered[tool.Name] = struct{}{}
	}
	for method, exposure := range adminManagerMCPExposure {
		if exposure.Tool == "" {
			assert.NotEmptyf(t, exposure.Reason, "%s is not exposed through MCP and needs a reason", method)
			continue
		}
		_, ok := registered[exposure.Tool]
		assert.Truef(t, ok, "%s references MCP tool %q, but it is not registered", method, exposure.Tool)
	}
}

func adminManagerMethods(t *testing.T) []string {
	t.Helper()
	path := filepath.Join("..", "..", "services", "web", "admin_types.go")
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	require.NoError(t, err)

	for _, declaration := range file.Decls {
		gen, ok := declaration.(*ast.GenDecl)
		if !ok || gen.Tok != token.TYPE {
			continue
		}
		for _, spec := range gen.Specs {
			typeSpec, ok := spec.(*ast.TypeSpec)
			if !ok || typeSpec.Name.Name != "AdminManager" {
				continue
			}
			iface, ok := typeSpec.Type.(*ast.InterfaceType)
			require.True(t, ok, "AdminManager must remain an interface")
			methods := make([]string, 0, len(iface.Methods.List))
			for _, field := range iface.Methods.List {
				for _, name := range field.Names {
					methods = append(methods, name.Name)
				}
			}
			sort.Strings(methods)
			return methods
		}
	}
	t.Fatal("AdminManager interface not found")
	return nil
}

type diagnosticManager struct {
	*mockAdminManager
	errors  []web.DownloadErrorItem
	logs    []web.LogEntry
	failure error
}

func (m *diagnosticManager) GetDownloadErrors(context.Context, string, int) ([]web.DownloadErrorItem, error) {
	return m.errors, m.failure
}
func (m *diagnosticManager) GetSystemLogs(context.Context, web.LogFilter) (*web.LogResult, error) {
	return &web.LogResult{Entries: m.logs}, m.failure
}

func TestDownloadDiagnostics(t *testing.T) {
	_, base := setupTestServer()
	recent, old, future := time.Now().Add(-time.Hour), time.Now().Add(-25*time.Hour), time.Now().Add(time.Hour)
	mgr := &diagnosticManager{mockAdminManager: base,
		errors: []web.DownloadErrorItem{
			{EpisodeID: "recent-failure", ErrorAt: &recent},
			{EpisodeID: "old-failure", ErrorAt: &old},
			{EpisodeID: "unknown-time"},
			{EpisodeID: "future-failure", ErrorAt: &future},
		},
		logs: []web.LogEntry{{Timestamp: recent, Message: "recent-log"}, {Timestamp: old, Message: "old-log"}},
	}
	server := NewServer(mgr)
	response, err := server.HandleMessage(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"prompts/list"}`))
	require.NoError(t, err)
	var listed struct {
		Result ListPromptsResult `json:"result"`
	}
	require.NoError(t, json.Unmarshal(response, &listed))
	found := false
	for _, prompt := range listed.Result.Prompts {
		if prompt.Name == "diagnose_download_errors" {
			found = true
			require.Len(t, prompt.Arguments, 1)
			assert.Equal(t, "feed_id", prompt.Arguments[0].Name)
			assert.False(t, prompt.Arguments[0].Required)
		}
	}
	require.True(t, found)
	result, err := server.getPrompt(context.Background(), "diagnose_download_errors", nil)
	require.NoError(t, err)
	text := result.Messages[0].Content.Text
	assert.Contains(t, text, "recent-failure")
	assert.Contains(t, text, "unknown-time")
	assert.Contains(t, text, "recent-log")
	assert.NotContains(t, text, "old-failure")
	assert.NotContains(t, text, "future-failure")
	assert.NotContains(t, text, "old-log")
	assert.Contains(t, text, "errors_with_unknown_time")
	assert.Contains(t, text, "Do not claim complete 24-hour coverage")
	for _, uri := range []string{"podsync://logs", "podsync://status", "podsync://errors"} {
		resource, err := server.readResource(context.Background(), uri)
		require.NoError(t, err)
		require.Len(t, resource.Contents, 1)
		assert.Equal(t, uri, resource.Contents[0].URI)
		assert.True(t, json.Valid([]byte(resource.Contents[0].Text)))
	}
	_, err = server.getPrompt(context.Background(), "diagnose_download_errors", map[string]string{"hours": "48"})
	require.Error(t, err)
	mgr.failure = fmt.Errorf("diagnostic backend unavailable")
	_, err = server.getPrompt(context.Background(), "diagnose_download_errors", nil)
	require.ErrorContains(t, err, "diagnostic backend unavailable")
	_, err = server.readResource(context.Background(), "podsync://errors")
	require.ErrorContains(t, err, "diagnostic backend unavailable")
	_, err = NewServer(nil).getPrompt(context.Background(), "diagnose_download_errors", nil)
	require.Error(t, err)
}
