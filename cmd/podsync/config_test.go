package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mxpv/podsync/services/web"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mxpv/podsync/pkg/model"
)

func TestLoadMatrixConfig(t *testing.T) {
	path := setup(t, `
[storage.local]
data_dir = "data"

[server.admin]
enabled = true
username = "admin"
password = "test"

[matrix]
enabled = true
homeserver = "https://matrix.example"
room_id = "!room:example"
owner_id = "@owner:example"
feed_id = "personal"
format = "video"
`)
	defer os.Remove(path)

	t.Setenv("PODSYNC_MATRIX_ACCESS_TOKEN", "")
	_, err := LoadConfig(path)
	require.ErrorContains(t, err, "PODSYNC_MATRIX_ACCESS_TOKEN")
	t.Setenv("PODSYNC_MATRIX_ACCESS_TOKEN", "test-token")
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	require.True(t, cfg.Matrix.Enabled)
	require.Equal(t, "personal", cfg.Matrix.FeedID)
	require.Equal(t, "video", cfg.Matrix.Format)
}

func TestLoadConfig(t *testing.T) {
	const file = `
[tokens]
youtube = "123"
vimeo = ["321", "456"]

[server]
port = 80
data_dir = "test/data/"

[database]
dir = "/home/user/db/"

[downloader]
self_update = true
timeout = 15

[network]
dns_servers = ["1.1.1.1", "9.9.9.9"]

[feeds]
  [feeds.XYZ]
  url = "https://youtube.com/watch?v=ygIUF678y40"
  page_size = 48
  filename_template = "{{pub_date}}_{{title}}_{{id}}"
  update_period = "5h"
  format = "audio"
  quality = "low"
	# duration filters are in seconds
	# max_age is in days
	# min_age is in days
  filters = { title = "regex for title here", min_duration = 0, max_duration = 86400, max_age = 365, min_age = 1}
  playlist_sort = "desc"
  clean = { keep_last = 10 }
  [feeds.XYZ.custom]
  cover_art = "http://img"
  cover_art_quality = "high"
  category = "TV"
  subcategories = ["1", "2"]
  explicit = true
  lang = "en"
  author = "Mrs. Smith (mrs@smith.org)"
  ownerName = "Mrs. Smith"
  ownerEmail = "mrs@smith.org"
`
	path := setup(t, file)
	defer os.Remove(path)

	config, err := LoadConfig(path)
	assert.NoError(t, err)
	require.NotNil(t, config)

	assert.Equal(t, "test/data/", config.Server.DataDir)
	assert.EqualValues(t, 80, config.Server.Port)

	assert.Equal(t, "/home/user/db/", config.Database.Dir)

	require.Len(t, config.Tokens["youtube"], 1)
	assert.Equal(t, "123", config.Tokens["youtube"][0])
	require.Len(t, config.Tokens["vimeo"], 2)
	assert.Equal(t, "321", config.Tokens["vimeo"][0])
	assert.Equal(t, "456", config.Tokens["vimeo"][1])

	assert.Len(t, config.Feeds, 1)
	feed, ok := config.Feeds["XYZ"]
	assert.True(t, ok)
	assert.Equal(t, "https://youtube.com/watch?v=ygIUF678y40", feed.URL)
	assert.EqualValues(t, 48, feed.PageSize)
	assert.EqualValues(t, "{{pub_date}}_{{title}}_{{id}}", feed.FilenameTemplate)
	assert.EqualValues(t, 5*time.Hour, feed.UpdatePeriod)
	assert.EqualValues(t, "audio", feed.Format)
	assert.EqualValues(t, "low", feed.Quality)
	assert.EqualValues(t, "regex for title here", feed.Filters.Title)
	assert.EqualValues(t, 0, feed.Filters.MinDuration)
	assert.EqualValues(t, 86400, feed.Filters.MaxDuration)
	assert.EqualValues(t, 365, feed.Filters.MaxAge)
	assert.EqualValues(t, 1, feed.Filters.MinAge)
	require.NotNil(t, feed.Clean)
	assert.EqualValues(t, 10, feed.Clean.KeepLast)
	assert.EqualValues(t, model.SortingDesc, feed.PlaylistSort)

	assert.EqualValues(t, "http://img", feed.Custom.CoverArt)
	assert.EqualValues(t, "high", feed.Custom.CoverArtQuality)
	assert.EqualValues(t, "TV", feed.Custom.Category)
	assert.True(t, feed.Custom.Explicit)
	assert.EqualValues(t, "en", feed.Custom.Language)
	assert.EqualValues(t, "Mrs. Smith (mrs@smith.org)", feed.Custom.Author)
	assert.EqualValues(t, "Mrs. Smith", feed.Custom.OwnerName)
	assert.EqualValues(t, "mrs@smith.org", feed.Custom.OwnerEmail)

	assert.EqualValues(t, feed.Custom.Subcategories, []string{"1", "2"})

	assert.Nil(t, config.Database.Badger)

	assert.True(t, config.Downloader.SelfUpdate)
	assert.EqualValues(t, 15, config.Downloader.Timeout)
	assert.Equal(t, []string{"1.1.1.1", "9.9.9.9"}, config.Network.DNSServers)
}

func TestNetworkDNSConfig(t *testing.T) {
	path := setup(t, `
[server]
data_dir = "/data"

[network]
dns_servers = ["invalid-server"]

[feeds]
  [feeds.A]
  url = "https://youtube.com/watch?v=ygIUF678y40"
`)
	defer os.Remove(path)

	_, err := LoadConfig(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid DNS server")
}

func TestTelegramConfigRequiresAdminAndAcceptsEnvToken(t *testing.T) {
	path := setup(t, `[server]
data_dir = "/data"
[telegram]
enabled = true
[feeds.A]
url = "https://youtube.com/watch?v=ygIUF678y40"
`)
	defer os.Remove(path)
	t.Setenv("PODSYNC_TELEGRAM_BOT_TOKEN", "env-token")
	_, err := LoadConfig(path)
	require.ErrorContains(t, err, "requires Web Admin")

	path2 := setup(t, `[server]
data_dir = "/data"
[server.admin]
enabled = true
username = "admin"
password = "secret"
[telegram]
enabled = true
token = "file-token"
`)
	defer os.Remove(path2)
	cfg, err := LoadConfig(path2)
	require.NoError(t, err)
	require.Equal(t, "env-token", cfg.Telegram.Token)
}

func TestFilenameTemplateValidation(t *testing.T) {
	const file = `
[server]
data_dir = "/data"

[feeds]
  [feeds.A]
  url = "https://youtube.com/watch?v=ygIUF678y40"
  filename_template = "{{bad_token}}_{{id}}"
`
	path := setup(t, file)
	defer os.Remove(path)

	_, err := LoadConfig(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid filename_template")
}

func TestCustomFormatExtensionValidation(t *testing.T) {
	t.Run("rejects invalid extension", func(t *testing.T) {
		const file = `
[server]
data_dir = "/data"

[feeds]
  [feeds.A]
  url = "https://youtube.com/watch?v=ygIUF678y40"
  format = "custom"
  [feeds.A.custom_format]
  extension = "../mp3"
`
		path := setup(t, file)
		defer os.Remove(path)

		_, err := LoadConfig(path)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid custom_format.extension")
	})

	t.Run("accepts normalized extension", func(t *testing.T) {
		const file = `
[server]
data_dir = "/data"

[feeds]
  [feeds.A]
  url = "https://youtube.com/watch?v=ygIUF678y40"
  format = "custom"
  [feeds.A.custom_format]
  extension = ".M4A"
`
		path := setup(t, file)
		defer os.Remove(path)

		_, err := LoadConfig(path)
		assert.NoError(t, err)
	})
}

func TestLoadEmptyKeyList(t *testing.T) {
	const file = `
[tokens]
vimeo = []

[server]
data_dir = "/data"
[feeds]
  [feeds.A]
  url = "https://youtube.com/watch?v=ygIUF678y40"
`
	path := setup(t, file)
	defer os.Remove(path)

	config, err := LoadConfig(path)
	assert.NoError(t, err)
	require.NotNil(t, config)

	require.Len(t, config.Tokens, 1)
	require.Len(t, config.Tokens["vimeo"], 0)
}

func TestApplyDefaults(t *testing.T) {
	const file = `
[server]
data_dir = "/data"

[feeds]
  [feeds.A]
  url = "https://youtube.com/watch?v=ygIUF678y40"
`
	path := setup(t, file)
	defer os.Remove(path)

	config, err := LoadConfig(path)
	assert.NoError(t, err)
	assert.NotNil(t, config)

	assert.Len(t, config.Feeds, 1)
	feed, ok := config.Feeds["A"]
	require.True(t, ok)

	assert.EqualValues(t, feed.UpdatePeriod, model.DefaultUpdatePeriod)
	assert.EqualValues(t, feed.PageSize, 50)
	assert.EqualValues(t, feed.Quality, "high")
	assert.EqualValues(t, feed.Custom.CoverArtQuality, "high")
	assert.EqualValues(t, feed.Format, "video")
}

func TestHttpServerListenAddress(t *testing.T) {
	const file = `
[server]
bind_address = "172.20.10.2"
port = 8080
path = "test"
data_dir = "/data"

[feeds]
  [feeds.A]
  url = "https://youtube.com/watch?v=ygIUF678y40"

[database]
  badger = { truncate = true, file_io = true }
`
	path := setup(t, file)
	defer os.Remove(path)

	config, err := LoadConfig(path)
	assert.NoError(t, err)
	require.NotNil(t, config)
	require.NotNil(t, config.Server.BindAddress)
	require.NotNil(t, config.Server.Path)
}

func TestDefaultHostname(t *testing.T) {
	cfg := Config{
		Server: web.Config{},
	}

	t.Run("empty hostname", func(t *testing.T) {
		cfg.applyDefaults("")
		assert.Equal(t, "http://localhost", cfg.Server.Hostname)
	})

	t.Run("empty hostname with port", func(t *testing.T) {
		cfg.Server.Hostname = ""
		cfg.Server.Port = 7979
		cfg.applyDefaults("")
		assert.Equal(t, "http://localhost:7979", cfg.Server.Hostname)
	})

	t.Run("skip overwrite", func(t *testing.T) {
		cfg.Server.Hostname = "https://my.host:4443"
		cfg.Server.Port = 80
		cfg.applyDefaults("")
		assert.Equal(t, "https://my.host:4443", cfg.Server.Hostname)
	})
}

func TestDefaultDatabasePath(t *testing.T) {
	cfg := Config{}
	cfg.applyDefaults(filepath.Join("home", "user", "podsync", "config.toml"))
	assert.Equal(t, filepath.Join("home", "user", "podsync", "db"), cfg.Database.Dir)
}

func TestLoadBadgerConfig(t *testing.T) {
	const file = `
[server]
data_dir = "/data"

[feeds]
  [feeds.A]
  url = "https://youtube.com/watch?v=ygIUF678y40"

[database]
  badger = { truncate = true, file_io = true }
`
	path := setup(t, file)
	defer os.Remove(path)

	config, err := LoadConfig(path)
	assert.NoError(t, err)
	require.NotNil(t, config)
	require.NotNil(t, config.Database.Badger)

	assert.True(t, config.Database.Badger.Truncate)
	assert.True(t, config.Database.Badger.FileIO)
}

func TestGlobalCleanupPolicy(t *testing.T) {
	t.Run("global cleanup policy applied to feeds without cleanup", func(t *testing.T) {
		const file = `
[cleanup]
keep_last = 25

[server]
data_dir = "/data"

[feeds]
  [feeds.FEED1]
  url = "https://youtube.com/channel/test1"

  [feeds.FEED2]
  url = "https://youtube.com/channel/test2"
  clean = { keep_last = 5 }
`
		path := setup(t, file)
		defer os.Remove(path)

		config, err := LoadConfig(path)
		assert.NoError(t, err)
		require.NotNil(t, config)

		// Global cleanup policy should be set
		require.NotNil(t, config.Cleanup)
		assert.EqualValues(t, 25, config.Cleanup.KeepLast)

		// FEED1 should inherit global cleanup policy
		feed1, ok := config.Feeds["FEED1"]
		assert.True(t, ok)
		require.NotNil(t, feed1.Clean)
		assert.EqualValues(t, 25, feed1.Clean.KeepLast)

		// FEED2 should keep its own cleanup policy
		feed2, ok := config.Feeds["FEED2"]
		assert.True(t, ok)
		require.NotNil(t, feed2.Clean)
		assert.EqualValues(t, 5, feed2.Clean.KeepLast)
	})

	t.Run("no global cleanup policy", func(t *testing.T) {
		const file = `
[server]
data_dir = "/data"

[feeds]
  [feeds.FEED1]
  url = "https://youtube.com/channel/test1"

  [feeds.FEED2]
  url = "https://youtube.com/channel/test2"
  clean = { keep_last = 5 }
`
		path := setup(t, file)
		defer os.Remove(path)

		config, err := LoadConfig(path)
		assert.NoError(t, err)
		require.NotNil(t, config)

		// Global cleanup policy should not be set
		assert.Nil(t, config.Cleanup)

		// FEED1 should have no cleanup policy
		feed1, ok := config.Feeds["FEED1"]
		assert.True(t, ok)
		assert.Nil(t, feed1.Clean)

		// FEED2 should keep its own cleanup policy
		feed2, ok := config.Feeds["FEED2"]
		assert.True(t, ok)
		require.NotNil(t, feed2.Clean)
		assert.EqualValues(t, 5, feed2.Clean.KeepLast)
	})

	t.Run("feed cleanup overrides global cleanup", func(t *testing.T) {
		const file = `
[cleanup]
keep_last = 100

[server]
data_dir = "/data"

[feeds]
  [feeds.FEED1]
  url = "https://youtube.com/channel/test1"
  clean = { keep_last = 10 }
`
		path := setup(t, file)
		defer os.Remove(path)

		config, err := LoadConfig(path)
		assert.NoError(t, err)
		require.NotNil(t, config)

		// Global cleanup policy should be set
		require.NotNil(t, config.Cleanup)
		assert.EqualValues(t, 100, config.Cleanup.KeepLast)

		// FEED1 should use its own cleanup policy, not the global one
		feed1, ok := config.Feeds["FEED1"]
		assert.True(t, ok)
		require.NotNil(t, feed1.Clean)
		assert.EqualValues(t, 10, feed1.Clean.KeepLast)
	})
}

func TestEnvironmentVariables(t *testing.T) {
	t.Run("environment variables override config tokens", func(t *testing.T) {
		const file = `
[tokens]
youtube = "original_key"
vimeo = "original_vimeo_key"

[server]
data_dir = "/data"

[feeds]
  [feeds.A]
  url = "https://youtube.com/watch?v=ygIUF678y40"
`
		path := setup(t, file)
		defer os.Remove(path)

		// Set environment variables
		t.Setenv("PODSYNC_YOUTUBE_API_KEY", "env_youtube_key")
		t.Setenv("PODSYNC_VIMEO_API_KEY", "env_vimeo_key")

		config, err := LoadConfig(path)
		assert.NoError(t, err)
		require.NotNil(t, config)

		// Environment variables should override config values
		require.Len(t, config.Tokens[model.ProviderYoutube], 1)
		assert.Equal(t, "env_youtube_key", config.Tokens[model.ProviderYoutube][0])

		require.Len(t, config.Tokens[model.ProviderVimeo], 1)
		assert.Equal(t, "env_vimeo_key", config.Tokens[model.ProviderVimeo][0])
	})

	t.Run("environment variables support multiple keys", func(t *testing.T) {
		const file = `
[server]
data_dir = "/data"

[feeds]
  [feeds.A]
  url = "https://youtube.com/watch?v=ygIUF678y40"
`
		path := setup(t, file)
		defer os.Remove(path)

		// Set environment variable with multiple keys
		t.Setenv("PODSYNC_YOUTUBE_API_KEY", "key1 key2 key3")

		config, err := LoadConfig(path)
		assert.NoError(t, err)
		require.NotNil(t, config)

		// Should parse multiple keys from environment variable
		assert.ElementsMatch(t, []string{"key1", "key2", "key3"}, config.Tokens[model.ProviderYoutube])
	})

	t.Run("DNS servers environment variable", func(t *testing.T) {
		const file = `
[server]
data_dir = "/data"

[feeds]
  [feeds.A]
  url = "https://youtube.com/watch?v=ygIUF678y40"
`
		path := setup(t, file)
		defer os.Remove(path)

		t.Setenv("PODSYNC_DNS_SERVERS", "1.1.1.1, 9.9.9.9")
		config, err := LoadConfig(path)
		require.NoError(t, err)
		assert.Equal(t, []string{"1.1.1.1", "9.9.9.9"}, config.Network.DNSServers)
	})

	t.Run("vkvideo environment variable", func(t *testing.T) {
		const file = `
[server]
data_dir = "/data"

[feeds]
  [feeds.A]
  url = "https://vkvideo.ru/@labelcom"
`
		path := setup(t, file)
		defer os.Remove(path)

		t.Setenv("PODSYNC_VKVIDEO_API_KEY", "vk_token_123")

		config, err := LoadConfig(path)
		assert.NoError(t, err)
		require.NotNil(t, config)

		require.Len(t, config.Tokens[model.ProviderVkVideo], 1)
		assert.Equal(t, "vk_token_123", config.Tokens[model.ProviderVkVideo][0])
	})

	t.Run("vk environment variable alias", func(t *testing.T) {
		const file = `
[server]
data_dir = "/data"

[feeds]
  [feeds.A]
  url = "https://vkvideo.ru/@labelcom"
`
		path := setup(t, file)
		defer os.Remove(path)

		t.Setenv("PODSYNC_VK_API_KEY", "vk_token_alias")

		config, err := LoadConfig(path)
		assert.NoError(t, err)
		require.NotNil(t, config)

		require.Len(t, config.Tokens[model.ProviderVkVideo], 1)
		assert.Equal(t, "vk_token_alias", config.Tokens[model.ProviderVkVideo][0])
	})

	t.Run("vk token config alias", func(t *testing.T) {
		const file = `
[tokens]
vk = "config_vk_token"

[server]
data_dir = "/data"

[feeds]
  [feeds.A]
  url = "https://vkvideo.ru/@labelcom"
`
		path := setup(t, file)
		defer os.Remove(path)

		config, err := LoadConfig(path)
		assert.NoError(t, err)
		require.NotNil(t, config)

		require.Len(t, config.Tokens[model.ProviderVkVideo], 1)
		assert.Equal(t, "config_vk_token", config.Tokens[model.ProviderVkVideo][0])
	})
}

func TestNoIndexConfig(t *testing.T) {
	t.Run("disabled by default", func(t *testing.T) {
		const file = `
[server]
data_dir = "/data"

[feeds]
  [feeds.A]
  url = "https://youtube.com/watch?v=ygIUF678y40"
`
		path := setup(t, file)
		defer os.Remove(path)

		config, err := LoadConfig(path)
		assert.NoError(t, err)
		require.NotNil(t, config)
		assert.False(t, config.Server.NoIndex)
	})

	t.Run("enabled when configured", func(t *testing.T) {
		const file = `
[server]
data_dir = "/data"
no_index = true

[feeds]
  [feeds.A]
  url = "https://youtube.com/watch?v=ygIUF678y40"
`
		path := setup(t, file)
		defer os.Remove(path)

		config, err := LoadConfig(path)
		assert.NoError(t, err)
		require.NotNil(t, config)
		assert.True(t, config.Server.NoIndex)
	})
}

func TestAdminOverrideConfig(t *testing.T) {
	const file = `
[server]
data_dir = "/data"

[server.admin]
enabled = false
username = "admin"
password = "password"

[feeds]
  [feeds.A]
  url = "https://youtube.com/watch?v=ygIUF678y40"
`
	path := setup(t, file)
	defer os.Remove(path)

	t.Run("no override retains config value", func(t *testing.T) {
		cfg, err := LoadConfig(path)
		assert.NoError(t, err)
		assert.False(t, cfg.Server.Admin.Enabled)
	})

	t.Run("admin override true enables console", func(t *testing.T) {
		override := true
		cfg, err := LoadConfigWithOptions(path, &override)
		assert.NoError(t, err)
		assert.True(t, cfg.Server.Admin.Enabled)
	})

	t.Run("admin override false disables console", func(t *testing.T) {
		override := false
		cfg, err := LoadConfigWithOptions(path, &override)
		assert.NoError(t, err)
		assert.False(t, cfg.Server.Admin.Enabled)
	})
}

func setup(t *testing.T, file string) string {
	t.Helper()

	f, err := os.CreateTemp("", "")
	require.NoError(t, err)

	defer f.Close()

	_, err = f.WriteString(file)
	require.NoError(t, err)

	return f.Name()
}

func TestAudiobooksConfig(t *testing.T) {
	t.Run("default configuration", func(t *testing.T) {
		const file = `
[server]
data_dir = "/data"

[feeds]
  [feeds.A]
  url = "https://youtube.com/watch?v=ygIUF678y40"
`
		path := setup(t, file)
		defer os.Remove(path)

		cfg, err := LoadConfig(path)
		require.NoError(t, err)
		require.NotNil(t, cfg)

		assert.NotEmpty(t, cfg.Audiobooks.Dir)
		assert.Contains(t, cfg.Audiobooks.SupportedExtensions, ".mp3")
		assert.Contains(t, cfg.Audiobooks.SupportedExtensions, ".m4b")
		assert.Contains(t, cfg.Audiobooks.CoverFilenames, "cover.jpg")
	})

	t.Run("custom toml configuration", func(t *testing.T) {
		const file = `
[server]
data_dir = "/data"

[audiobooks]
dir = "/var/audiobooks"
supported_extensions = [".mp3", ".m4b"]
cover_filenames = ["folder.jpg"]

[feeds]
  [feeds.A]
  url = "https://youtube.com/watch?v=ygIUF678y40"
`
		path := setup(t, file)
		defer os.Remove(path)

		cfg, err := LoadConfig(path)
		require.NoError(t, err)
		require.NotNil(t, cfg)

		assert.Equal(t, "/var/audiobooks", cfg.Audiobooks.Dir)
		assert.Equal(t, []string{".mp3", ".m4b"}, cfg.Audiobooks.SupportedExtensions)
		assert.Equal(t, []string{"folder.jpg"}, cfg.Audiobooks.CoverFilenames)
	})

	t.Run("env override", func(t *testing.T) {
		const file = `
[server]
data_dir = "/data"

[feeds]
  [feeds.A]
  url = "https://youtube.com/watch?v=ygIUF678y40"
`
		path := setup(t, file)
		defer os.Remove(path)

		t.Setenv("PODSYNC_AUDIOBOOKS_DIR", "/env/audiobooks")

		cfg, err := LoadConfig(path)
		require.NoError(t, err)
		require.NotNil(t, cfg)

		assert.Equal(t, "/env/audiobooks", cfg.Audiobooks.Dir)
	})
}

func TestAdminRateLimitConfig(t *testing.T) {
	t.Run("from toml", func(t *testing.T) {
		const file = `
[server]
data_dir = "/data"

[server.admin]
enabled = true
username = "admin"
password = "secretpassword"
max_attempts = 10
window = "15m"
lockout = "30m"
`
		path := setup(t, file)
		defer os.Remove(path)

		config, err := LoadConfig(path)
		assert.NoError(t, err)
		require.NotNil(t, config)

		assert.Equal(t, 10, config.Server.Admin.MaxAttempts)
		assert.Equal(t, "15m", config.Server.Admin.WindowPeriod)
		assert.Equal(t, "30m", config.Server.Admin.LockoutPeriod)
	})

	t.Run("from env", func(t *testing.T) {
		const file = `
[server]
data_dir = "/data"

[server.admin]
enabled = true
username = "admin"
password = "secretpassword"
`
		path := setup(t, file)
		defer os.Remove(path)

		t.Setenv("PODSYNC_ADMIN_MAX_ATTEMPTS", "7")
		t.Setenv("PODSYNC_ADMIN_WINDOW", "10m")
		t.Setenv("PODSYNC_ADMIN_LOCKOUT", "20m")

		config, err := LoadConfig(path)
		assert.NoError(t, err)
		require.NotNil(t, config)

		assert.Equal(t, 7, config.Server.Admin.MaxAttempts)
		assert.Equal(t, "10m", config.Server.Admin.WindowPeriod)
		assert.Equal(t, "20m", config.Server.Admin.LockoutPeriod)
	})

	t.Run("invalid max_attempts rejected", func(t *testing.T) {
		const file = `
[server]
data_dir = "/data"

[server.admin]
enabled = true
username = "admin"
password = "secretpassword"
max_attempts = 150
`
		path := setup(t, file)
		defer os.Remove(path)

		_, err := LoadConfig(path)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "max_attempts")
	})

	t.Run("invalid window rejected", func(t *testing.T) {
		const file = `
[server]
data_dir = "/data"

[server.admin]
enabled = true
username = "admin"
password = "secretpassword"
window = "2s"
`
		path := setup(t, file)
		defer os.Remove(path)

		_, err := LoadConfig(path)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "window")
	})

	t.Run("env overflow value clamped to 100", func(t *testing.T) {
		const file = `
[server]
data_dir = "/data"

[server.admin]
enabled = true
username = "admin"
password = "secretpassword"
`
		path := setup(t, file)
		defer os.Remove(path)

		t.Setenv("PODSYNC_ADMIN_MAX_ATTEMPTS", "9999999999")

		config, err := LoadConfig(path)
		require.NoError(t, err)
		assert.Equal(t, 100, config.Server.Admin.MaxAttempts)
	})
}
