package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/go-multierror"
	"github.com/pelletier/go-toml"
	"github.com/pkg/errors"
	log "github.com/sirupsen/logrus"

	"github.com/mxpv/podsync/pkg/builder"
	"github.com/mxpv/podsync/pkg/db"
	"github.com/mxpv/podsync/pkg/feed"
	"github.com/mxpv/podsync/pkg/fs"
	"github.com/mxpv/podsync/pkg/matrix"
	"github.com/mxpv/podsync/pkg/model"
	"github.com/mxpv/podsync/pkg/network"
	"github.com/mxpv/podsync/pkg/telegram"
	"github.com/mxpv/podsync/pkg/ytdl"
	"github.com/mxpv/podsync/services/web"
)

// serverPathPattern validates the optional reverse-proxy mount path.
var serverPathPattern = regexp.MustCompile(model.PathRegex)

type Config struct {
	// Server is the web server configuration
	Server web.Config `toml:"server"`
	// S3 is the optional configuration for S3-compatible storage provider
	Storage fs.Config `toml:"storage"`
	// Log is the optional logging configuration
	Log Log `toml:"log"`
	// Database configuration
	Database db.Config `toml:"database"`
	// Feeds is a list of feeds to host by this app.
	// ID will be used as feed ID in http://podsync.net/{FEED_ID}.xml
	Feeds map[string]*feed.Config
	// Tokens is API keys to use to access YouTube/Vimeo APIs.
	Tokens map[model.Provider]StringSlice `toml:"tokens"`
	// Downloader (youtube-dl) configuration
	Downloader ytdl.Config `toml:"downloader"`
	// Global cleanup policy applied to feeds that don't specify their own cleanup policy
	Cleanup *feed.Cleanup `toml:"cleanup"`
	// Audiobooks configuration
	Audiobooks AudiobooksConfig `toml:"audiobooks"`
	// Jobs configuration
	Jobs JobsConfig `toml:"jobs"`
	// Network config controls DNS used for provider API and RSS metadata requests.
	Network NetworkConfig `toml:"network"`
	// Optional single-owner Telegram bot.
	Telegram telegram.Config `toml:"telegram"`
	Matrix   matrix.Config   `toml:"matrix"`
}

type NetworkConfig struct {
	// DNSServers overrides the system resolver for provider API and RSS metadata requests.
	DNSServers []string `toml:"dns_servers"`
}

type JobsConfig struct {
	Workers     int    `toml:"workers"`
	MaxAttempts int    `toml:"max_attempts"`
	PollPeriod  string `toml:"poll_period"`
	HistoryDays int    `toml:"history_days"`
}

type AudiobooksConfig struct {
	// Dir is the root directory where audiobooks are stored or imported from
	Dir string `toml:"dir"`
	// SupportedExtensions is the list of audio extensions (default: mp3, m4b, m4a, aac, ogg, opus, flac)
	SupportedExtensions []string `toml:"supported_extensions"`
	// CoverFilenames is the list of cover image filenames to check (default: cover.jpg, cover.png, folder.jpg, cover.jpeg)
	CoverFilenames []string `toml:"cover_filenames"`
}

type Log struct {
	// Filename to write the log to (instead of stdout)
	Filename string `toml:"filename"`
	// MaxSize is the maximum size of the log file in MB
	MaxSize int `toml:"max_size"`
	// MaxBackups is the maximum number of log file backups to keep after rotation
	MaxBackups int `toml:"max_backups"`
	// MaxAge is the maximum number of days to keep the logs for
	MaxAge int `toml:"max_age"`
	// Compress old backups
	Compress bool `toml:"compress"`
	// Debug mode
	Debug bool `toml:"debug"`
}

// LoadConfig loads TOML configuration from a file path
func LoadConfig(path string) (*Config, error) {
	return LoadConfigWithOptions(path, nil)
}

// LoadConfigWithOptions loads TOML configuration from a file path with optional overrides
func LoadConfigWithOptions(path string, adminOverride *bool) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to read config file: %s", path)
	}

	config := Config{}
	if err := toml.Unmarshal(data, &config); err != nil {
		return nil, errors.Wrap(err, "failed to unmarshal toml")
	}

	for id, f := range config.Feeds {
		f.ID = id
	}

	config.applyDefaults(path)
	config.applyEnv()
	for _, f := range config.Feeds {
		if info, err := builder.ParseURL(f.URL); err == nil && info.Provider == model.ProviderAudiobook {
			if f.AudiobookDir == "" {
				f.AudiobookDir = filepath.Join(config.Audiobooks.Dir, info.ItemID)
			}
			f.CronSchedule = ""
			f.Format = model.FormatAudio
			f.Quality = model.QualityHigh
			f.Clean = nil
		}
	}

	if adminOverride != nil {
		config.Server.Admin.Enabled = *adminOverride
	}

	if err := config.validate(); err != nil {
		return nil, errors.Wrap(err, "failed to validate config")
	}

	return &config, nil
}

func (c *Config) validate() error {
	var result *multierror.Error
	if err := c.Matrix.Validate(c.Matrix.EffectiveToken(os.Getenv("PODSYNC_MATRIX_ACCESS_TOKEN"))); err != nil {
		result = multierror.Append(result, err)
	}
	if c.Telegram.Enabled && !c.Server.Admin.Enabled {
		result = multierror.Append(result, errors.New("Telegram bot requires Web Admin to be enabled for owner pairing"))
	}
	if c.Telegram.Enabled && strings.TrimSpace(c.Telegram.Token) == "" {
		result = multierror.Append(result, errors.New("Telegram bot requires a token when enabled"))
	}
	if err := telegram.ValidateProxy(c.Telegram.Proxy); err != nil {
		result = multierror.Append(result, err)
	}

	if c.Server.DataDir != "" {
		log.Warnf(`server.data_dir is deprecated, and will be removed in a future release. Use the following config instead:

[storage]
  [storage.local]
  data_dir = "%s"

`, c.Server.DataDir)
		if c.Storage.Local.DataDir == "" {
			c.Storage.Local.DataDir = c.Server.DataDir
		}
	}

	if c.Server.Path != "" {
		if !serverPathPattern.MatchString(c.Server.Path) {
			result = multierror.Append(result, errors.Errorf("Server handle path must be match %s or empty", model.PathRegex))
		}
	}
	if err := network.ValidateDNSServers(c.Network.DNSServers); err != nil {
		result = multierror.Append(result, err)
	}

	switch c.Storage.Type {
	case "local":
		if c.Storage.Local.DataDir == "" {
			result = multierror.Append(result, errors.New("data directory is required for local storage"))
		}
	case "s3":
		if c.Storage.S3.EndpointURL == "" || c.Storage.S3.Region == "" || c.Storage.S3.Bucket == "" {
			result = multierror.Append(result, errors.New("S3 storage requires endpoint_url, region and bucket to be set"))
		}
	default:
		result = multierror.Append(result, errors.Errorf("unknown storage type: %s", c.Storage.Type))
	}

	if len(c.Feeds) == 0 && !c.Server.Admin.Enabled {
		result = multierror.Append(result, errors.New("at least one feed must be specified (or enable admin console)"))
	}

	if c.Server.Admin.Enabled {
		if c.Server.Admin.Username == "" || c.Server.Admin.Password == "" {
			result = multierror.Append(result, errors.New("server.admin.username and server.admin.password are required when admin is enabled"))
		}
		if c.Server.Admin.MaxAttempts < 0 || c.Server.Admin.MaxAttempts > 100 {
			result = multierror.Append(result, errors.New("server.admin.max_attempts must be between 1 and 100 (or 0 for default 5)"))
		}
		if c.Server.Admin.WindowPeriod != "" {
			if d, err := time.ParseDuration(c.Server.Admin.WindowPeriod); err != nil || d < 10*time.Second {
				result = multierror.Append(result, errors.New("server.admin.window must be a valid duration >= 10s (e.g. 1m, 5m, 15m)"))
			}
		}
		if c.Server.Admin.LockoutPeriod != "" {
			if d, err := time.ParseDuration(c.Server.Admin.LockoutPeriod); err != nil || d < 10*time.Second {
				result = multierror.Append(result, errors.New("server.admin.lockout must be a valid duration >= 10s (e.g. 1m, 5m, 15m)"))
			}
		}
	}

	for id, f := range c.Feeds {
		if f.URL == "" {
			result = multierror.Append(result, errors.Errorf("URL is required for %q", id))
		}
		if err := feed.ValidateFilenameTemplate(f.FilenameTemplate); err != nil {
			result = multierror.Append(result, errors.Wrapf(err, "invalid filename_template for %q", id))
		}
		if f.Format == model.FormatCustom {
			if err := feed.ValidateCustomExtension(f.CustomFormat.Extension); err != nil {
				result = multierror.Append(result, errors.Wrapf(err, "invalid custom_format.extension for %q", id))
			}
		}
	}

	return result.ErrorOrNil()
}

func (c *Config) applyDefaults(configPath string) {
	if c.Server.Hostname == "" {
		if c.Server.Port != 0 && c.Server.Port != 80 {
			c.Server.Hostname = fmt.Sprintf("http://localhost:%d", c.Server.Port)
		} else {
			c.Server.Hostname = "http://localhost"
		}
	}

	if c.Storage.Type == "" {
		c.Storage.Type = "local"
	}

	if c.Log.Filename != "" {
		if c.Log.MaxSize == 0 {
			c.Log.MaxSize = model.DefaultLogMaxSize
		}
		if c.Log.MaxAge == 0 {
			c.Log.MaxAge = model.DefaultLogMaxAge
		}
		if c.Log.MaxBackups == 0 {
			c.Log.MaxBackups = model.DefaultLogMaxBackups
		}
	}

	if c.Database.Dir == "" {
		// If database directory is not explicitly specified,
		// use the directory where the config file is located
		configDir := filepath.Dir(configPath)
		c.Database.Dir = filepath.Join(configDir, "db")
	}

	if len(c.Audiobooks.SupportedExtensions) == 0 {
		c.Audiobooks.SupportedExtensions = []string{".mp3", ".m4b", ".m4a", ".aac", ".ogg", ".opus", ".flac"}
	}
	if len(c.Audiobooks.CoverFilenames) == 0 {
		c.Audiobooks.CoverFilenames = []string{"cover.jpg", "cover.png", "folder.jpg", "cover.jpeg"}
	}
	if c.Audiobooks.Dir == "" {
		configDir := filepath.Dir(configPath)
		c.Audiobooks.Dir = filepath.Join(configDir, "audiobooks")
	}

	if c.Jobs.Workers <= 0 {
		c.Jobs.Workers = 2
	}
	if c.Jobs.MaxAttempts <= 0 {
		c.Jobs.MaxAttempts = 5
	}
	if c.Jobs.PollPeriod == "" {
		c.Jobs.PollPeriod = "2s"
	}
	if c.Jobs.HistoryDays <= 0 {
		c.Jobs.HistoryDays = 30
	}

	for _, _feed := range c.Feeds {
		if _feed.UpdatePeriod == 0 {
			_feed.UpdatePeriod = model.DefaultUpdatePeriod
		}

		if _feed.Quality == "" {
			_feed.Quality = model.DefaultQuality
		}

		if _feed.Custom.CoverArtQuality == "" {
			_feed.Custom.CoverArtQuality = model.DefaultQuality
		}

		if _feed.Format == "" {
			_feed.Format = model.DefaultFormat
		}

		if _feed.PageSize == 0 {
			_feed.PageSize = model.DefaultPageSize
		}

		if _feed.PlaylistSort == "" {
			_feed.PlaylistSort = model.SortingAsc
		}

		// Apply global cleanup policy if feed doesn't have its own
		if _feed.Clean == nil && c.Cleanup != nil {
			_feed.Clean = c.Cleanup
		}
	}
}

func (c *Config) applyEnv() {
	if token := os.Getenv("PODSYNC_TELEGRAM_BOT_TOKEN"); token != "" {
		c.Telegram.Token = token
		c.Telegram.TokenFromEnv = true
	}
	envVars := map[model.Provider][]string{
		model.ProviderYoutube:    {"PODSYNC_YOUTUBE_API_KEY"},
		model.ProviderVimeo:      {"PODSYNC_VIMEO_API_KEY"},
		model.ProviderSoundcloud: {"PODSYNC_SOUNDCLOUD_API_KEY"},
		model.ProviderVkVideo:    {"PODSYNC_VKVIDEO_API_KEY", "PODSYNC_VK_API_KEY"},
		model.ProviderRutube:     {"PODSYNC_RUTUBE_API_KEY"},
	}

	// Replace API keys from config with environment variables
	for provider, varNames := range envVars {
		for _, envVar := range varNames {
			val, ok := os.LookupEnv(envVar)
			if ok {
				log.Infof("Found %s environment variable, replacing config token with it", envVar)
				// If no tokens are provided in the config.toml, we need to create a new map
				if c.Tokens == nil {
					c.Tokens = make(map[model.Provider]StringSlice)
				}
				// Support multiple keys separated by spaces for API key rotation
				keys := strings.Fields(val)
				c.Tokens[provider] = keys
				break
			}
		}
	}

	// Also support "vk" token key alias in tokens map
	if c.Tokens != nil {
		if vkTokens, ok := c.Tokens[model.Provider("vk")]; ok {
			if _, exists := c.Tokens[model.ProviderVkVideo]; !exists {
				c.Tokens[model.ProviderVkVideo] = vkTokens
			}
		}
	}

	if val, ok := os.LookupEnv("PODSYNC_AUDIOBOOKS_DIR"); ok && val != "" {
		c.Audiobooks.Dir = val
	}

	if val, ok := os.LookupEnv("PODSYNC_JOBS_WORKERS"); ok {
		if count, err := strconv.Atoi(val); err == nil && count > 0 {
			c.Jobs.Workers = count
		}
	}
	if val, ok := os.LookupEnv("PODSYNC_JOBS_MAX_ATTEMPTS"); ok {
		if attempts, err := strconv.Atoi(val); err == nil && attempts > 0 {
			c.Jobs.MaxAttempts = attempts
		}
	}
	if val, ok := os.LookupEnv("PODSYNC_JOBS_HISTORY_DAYS"); ok {
		if days, err := strconv.Atoi(val); err == nil && days > 0 {
			c.Jobs.HistoryDays = days
		}
	}
	if val, ok := os.LookupEnv("PODSYNC_DNS_SERVERS"); ok {
		c.Network.DNSServers = strings.FieldsFunc(val, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t' || r == '\n'
		})
	}

	// Downloader environment variables
	if val, ok := os.LookupEnv("PODSYNC_DOWNLOADER_COOKIES_FILE"); ok {
		c.Downloader.CookiesFile = val
	}
	if val, ok := os.LookupEnv("PODSYNC_DOWNLOADER_COOKIES_FROM_BROWSER"); ok {
		c.Downloader.CookiesFromBrowser = val
	}
	if val, ok := os.LookupEnv("PODSYNC_DOWNLOADER_PROXY"); ok {
		c.Downloader.Proxy = val
	}
	if val, ok := os.LookupEnv("PODSYNC_DOWNLOADER_CUSTOM_BINARY"); ok {
		c.Downloader.CustomBinary = val
	}

	// Per-provider proxy environment variables
	if c.Downloader.Proxies == nil {
		c.Downloader.Proxies = make(map[string]string)
	}
	if val, ok := os.LookupEnv("PODSYNC_DOWNLOADER_PROXY_YOUTUBE"); ok {
		c.Downloader.Proxies["youtube"] = val
	}
	if val, ok := os.LookupEnv("PODSYNC_DOWNLOADER_PROXY_VK"); ok {
		c.Downloader.Proxies["vkvideo"] = val
	}
	if val, ok := os.LookupEnv("PODSYNC_DOWNLOADER_PROXY_VKVIDEO"); ok {
		c.Downloader.Proxies["vkvideo"] = val
	}
	if val, ok := os.LookupEnv("PODSYNC_DOWNLOADER_PROXY_RUTUBE"); ok {
		c.Downloader.Proxies["rutube"] = val
	}
	if val, ok := os.LookupEnv("PODSYNC_DOWNLOADER_PROXY_VIMEO"); ok {
		c.Downloader.Proxies["vimeo"] = val
	}
	if val, ok := os.LookupEnv("PODSYNC_DOWNLOADER_PROXY_SOUNDCLOUD"); ok {
		c.Downloader.Proxies["soundcloud"] = val
	}
	if val, ok := os.LookupEnv("PODSYNC_DOWNLOADER_PROXIES"); ok && val != "" {
		trimmed := strings.TrimSpace(val)
		if strings.HasPrefix(trimmed, "{") {
			var m map[string]string
			if err := json.Unmarshal([]byte(trimmed), &m); err == nil {
				for k, v := range m {
					c.Downloader.Proxies[strings.ToLower(k)] = v
				}
			}
		} else {
			for _, part := range strings.Split(trimmed, ",") {
				if kv := strings.SplitN(strings.TrimSpace(part), "=", 2); len(kv) == 2 {
					c.Downloader.Proxies[strings.ToLower(strings.TrimSpace(kv[0]))] = strings.TrimSpace(kv[1])
				}
			}
		}
	}

	// Admin panel environment variables
	if val, ok := os.LookupEnv("PODSYNC_ADMIN_ENABLED"); ok {
		c.Server.Admin.Enabled = val == "true" || val == "1"
	}
	if val, ok := os.LookupEnv("PODSYNC_ADMIN_USERNAME"); ok {
		c.Server.Admin.Username = val
	}
	if val, ok := os.LookupEnv("PODSYNC_ADMIN_PASSWORD"); ok {
		c.Server.Admin.Password = val
	}
	if val, ok := os.LookupEnv("PODSYNC_ADMIN_MAX_ATTEMPTS"); ok {
		if count, err := strconv.Atoi(val); err == nil && count > 0 {
			if count > 100 {
				count = 100
			}
			c.Server.Admin.MaxAttempts = count
		}
	}
	if val, ok := os.LookupEnv("PODSYNC_ADMIN_WINDOW"); ok && val != "" {
		c.Server.Admin.WindowPeriod = val
	}
	if val, ok := os.LookupEnv("PODSYNC_ADMIN_LOCKOUT"); ok && val != "" {
		c.Server.Admin.LockoutPeriod = val
	}
}

// StringSlice is a toml extension that lets you to specify either a string
// value (a slice with just one element) or a string slice.
type StringSlice []string

func (s *StringSlice) UnmarshalTOML(v interface{}) error {
	if str, ok := v.(string); ok {
		*s = []string{str}
		return nil
	}

	return errors.New("failed to decode string slice field")
}
