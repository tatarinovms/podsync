package web

import (
	"context"
	"encoding/json"
	"expvar"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"

	"github.com/mxpv/podsync/pkg/db"
	"github.com/mxpv/podsync/pkg/model"
	"github.com/mxpv/podsync/pkg/personal"
)

type Server struct {
	http.Server
	db            db.Storage
	cfgMu         sync.RWMutex
	cfg           Config
	sessions      *SessionManager
	adminMgr      AdminManager
	personal      *personal.Service
	telegram      TelegramControl
	matrix        MatrixControl
	adminUpdateMu sync.Mutex
	mcpHandler    http.Handler
	rateLimiter   *LoginRateLimiter
	httpClient    *http.Client
}

func (s *Server) SetHTTPClient(client *http.Client) {
	s.httpClient = client
}

func (s *Server) getHTTPClient() *http.Client {
	if s.httpClient != nil {
		return s.httpClient
	}
	return &http.Client{Timeout: 30 * time.Second}
}

type Config struct {
	// Hostname to use for download links
	Hostname string `toml:"hostname"`
	// Port is a server port to listen to
	Port int `toml:"port"`
	// Bind a specific IP addresses for server
	// "*": bind all IP addresses which is default option
	// localhost or 127.0.0.1  bind a single IPv4 address
	BindAddress string `toml:"bind_address"`
	// Flag indicating if the server will use TLS
	TLS bool `toml:"tls"`
	// Path to a certificate file for TLS connections
	CertificatePath string `toml:"certificate_path"`
	// Path to a private key file for TLS connections
	KeyFilePath string `toml:"key_file_path"`
	// Specify path for reverse proxy and only [A-Za-z0-9]
	Path string `toml:"path"`
	// DataDir is a path to a directory to keep XML feeds and downloaded episodes,
	// that will be available to user via web server for download.
	DataDir string `toml:"data_dir"`
	// WebUIEnabled is a flag indicating if web UI is enabled
	WebUIEnabled bool `toml:"web_ui"`
	// DebugEndpoints enables /debug/vars endpoint for runtime metrics (disabled by default)
	DebugEndpoints bool `toml:"debug_endpoints"`
	// NoIndex blocks search engine indexing by serving robots.txt and adding X-Robots-Tag header (disabled by default)
	NoIndex bool `toml:"no_index"`
	// NoListing returns 404 for directory listings, only serving actual files (disabled by default)
	NoListing bool `toml:"no_listing"`
	// Admin panel configuration
	Admin AdminConfig `toml:"admin"`
}

// PublicURL is shared by RSS generation and the admin UI, including the mount path.
func (c Config) PublicURL() string {
	host := strings.TrimRight(c.Hostname, "/")
	if host == "" {
		port := c.Port
		if port == 0 {
			port = 8080
		}
		host = fmt.Sprintf("http://localhost:%d", port)
	}
	mount := strings.Trim(c.Path, "/")
	if mount != "" && !strings.HasSuffix(host, "/"+mount) {
		host += "/" + mount
	}
	return host
}

func (s *Server) SetAdminManager(mgr AdminManager) {
	s.adminMgr = mgr
}

// TelegramControl exposes owner pairing and runtime configuration to Web Admin.
// Pairing stays web-only because it grants an external chat control over the
// instance; it is deliberately not exposed as an MCP tool.
type TelegramControl interface {
	Status() TelegramStatus
	Configure(ctx context.Context, update TelegramConfigUpdate) (TelegramStatus, error)
	ClearToken(ctx context.Context) (TelegramStatus, error)
	PairCode() (string, error)
	Disconnect() error
	Test(context.Context) error
}

type TelegramConfigUpdate struct {
	Enabled       *bool   `json:"enabled,omitempty"`
	Token         *string `json:"token,omitempty"`
	AllowedUserID *int64  `json:"allowed_user_id,omitempty"`
	Proxy         *string `json:"proxy,omitempty"`
}

type TelegramStatus struct {
	Enabled         bool   `json:"enabled"`
	Connected       bool   `json:"connected"`
	ChatID          int64  `json:"chat_id,omitempty"`
	UserID          int64  `json:"user_id,omitempty"`
	AllowedUserID   int64  `json:"allowed_user_id"`
	Proxy           string `json:"proxy,omitempty"`
	TokenConfigured bool   `json:"token_configured"`
	TokenSource     string `json:"token_source"`
	Running         bool   `json:"running"`
	LastError       string `json:"last_error,omitempty"`
}

func (s *Server) SetTelegram(control TelegramControl) { s.telegram = control }

func (s *Server) SetMCPHandler(h http.Handler) {
	s.mcpHandler = h
}

func (s *Server) mcpProxyHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.mcpHandler != nil {
			s.mcpHandler.ServeHTTP(w, r)
			return
		}
		http.Error(w, "MCP server not initialized", http.StatusServiceUnavailable)
	})
}

func New(cfg Config, storage http.FileSystem, database db.Storage) *Server {
	port := cfg.Port
	if port == 0 {
		port = 8080
	}

	bindAddress := cfg.BindAddress
	if bindAddress == "*" {
		bindAddress = ""
	}

	maxAttempts := cfg.Admin.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	if maxAttempts > 100 {
		maxAttempts = 100
	}
	window := 5 * time.Minute
	if cfg.Admin.WindowPeriod != "" {
		if d, err := time.ParseDuration(cfg.Admin.WindowPeriod); err == nil && d > 0 {
			window = d
		}
	}
	lockout := 5 * time.Minute
	if cfg.Admin.LockoutPeriod != "" {
		if d, err := time.ParseDuration(cfg.Admin.LockoutPeriod); err == nil && d > 0 {
			lockout = d
		}
	}

	srv := Server{
		db:          database,
		cfg:         cfg,
		sessions:    NewSessionManager(),
		rateLimiter: NewLoginRateLimiter(maxAttempts, window, lockout),
	}

	srv.Addr = fmt.Sprintf("%s:%d", bindAddress, port)
	srv.ReadHeaderTimeout = 10 * time.Second
	srv.IdleTimeout = 120 * time.Second
	log.Debugf("using address: %s:%s", bindAddress, srv.Addr)

	// Use a custom mux instead of http.DefaultServeMux to avoid exposing
	// debug endpoints registered by imported packages (security fix for #799)
	mux := http.NewServeMux()

	fileServer := http.FileServer(storage)
	mountPath := "/"
	if cfg.Path != "" {
		mountPath = fmt.Sprintf("/%s", cfg.Path)
		fileServer = http.StripPrefix(mountPath, fileServer)
		mountPath += "/"
	}

	log.Debugf("handle path: %s", mountPath)
	mux.HandleFunc("/podsync.opml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="podsync.opml"`)
		fileServer.ServeHTTP(w, r)
	})
	mux.Handle(mountPath, fileServer)

	// Add health check endpoints
	mux.HandleFunc("/health/live", srv.healthLiveHandler)
	mux.HandleFunc("/health/ready", srv.healthReadyHandler)
	mux.HandleFunc("/health", srv.healthCheckHandler)

	// Admin Web UI and REST API
	if cfg.Admin.Enabled {
		log.Info("admin web console enabled at /admin")

		// Redirect /admin to /admin/
		mux.HandleFunc("/admin", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/admin/", http.StatusMovedPermanently)
		})

		// Serve embedded admin SPA
		mux.Handle("/admin/", srv.authMiddleware(srv.adminUIHandler()))

		// Register API endpoints
		srv.registerAPIRoutes(mux)

		// Register MCP endpoints (supporting direct JSON-RPC and SSE)
		mux.Handle("/mcp", srv.authMiddleware(srv.mcpProxyHandler()))
		mux.Handle("/mcp/", srv.authMiddleware(srv.mcpProxyHandler()))
	}

	// Optionally enable debug endpoints (disabled by default for security)
	if cfg.DebugEndpoints {
		log.Info("debug endpoints enabled at /debug/vars")
		mux.Handle("/debug/vars", expvar.Handler())
	}

	srv.Handler = limitAPIRequestBody(mux)
	if cfg.NoIndex {
		log.Info("search engine indexing blocked (no_index enabled)")
		mux.HandleFunc("/robots.txt", robotsTxtHandler)
		srv.Handler = noIndexMiddleware(srv.Handler)
	}

	return &srv
}

// Upload handlers apply their own, larger limits. All other REST bodies are
// bounded even if a client sends no Content-Type or a misleading value.
func limitAPIRequestBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isUpload := strings.HasSuffix(r.URL.Path, "/upload") || strings.HasSuffix(r.URL.Path, "/cover")
		if strings.HasPrefix(r.URL.Path, "/api/v1/") && !isUpload {
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		}
		next.ServeHTTP(w, r)
	})
}

type HealthStatus struct {
	Status         string    `json:"status"`
	Timestamp      time.Time `json:"timestamp"`
	FailedEpisodes int       `json:"failed_episodes,omitempty"`
	Message        string    `json:"message,omitempty"`
}

func (s *Server) healthLiveHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"status":    "ok",
		"timestamp": time.Now().UTC(),
	})
}

func (s *Server) healthReadyHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.db != nil {
		if _, err := s.db.Version(); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"status":    "unhealthy",
				"error":     "database unavailable",
				"timestamp": time.Now().UTC(),
			})
			return
		}
	}
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"status":    "ready",
		"timestamp": time.Now().UTC(),
	})
}

func (s *Server) healthCheckHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	// Check for recent download failures within the last 24 hours
	failedCount := 0
	cutoffTime := time.Now().Add(-24 * time.Hour)

	var err error
	if s.db != nil {
		// Walk through feeds using fast stats index to avoid episode scans when error count is 0
		err = s.db.WalkFeeds(ctx, func(feed *model.Feed) error {
			if stats, sErr := s.db.GetFeedStats(ctx, feed.ID); sErr == nil && stats != nil && stats.ErrorCount == 0 {
				return nil
			}
			return s.db.WalkEpisodes(ctx, feed.ID, func(episode *model.Episode) error {
				if episode.Status == model.EpisodeError && episode.ErrorAt != nil && episode.ErrorAt.After(cutoffTime) {
					failedCount++
				}
				return nil
			})
		})
	}

	w.Header().Set("Content-Type", "application/json")

	status := HealthStatus{
		Timestamp: time.Now(),
	}

	if err != nil {
		log.WithError(err).Error("health check database error")
		status.Status = "unhealthy"
		status.Message = "database error during health check"
		w.WriteHeader(http.StatusServiceUnavailable)
	} else if failedCount > 0 {
		status.Status = "unhealthy"
		status.FailedEpisodes = failedCount
		status.Message = fmt.Sprintf("found %d failed downloads in the last 24 hours", failedCount)
		w.WriteHeader(http.StatusServiceUnavailable)
	} else {
		status.Status = "healthy"
		status.Message = "no recent download failures detected"
		w.WriteHeader(http.StatusOK)
	}

	_ = json.NewEncoder(w).Encode(status)
}

func robotsTxtHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain")
	w.Write([]byte("User-agent: *\nDisallow: /\n"))
}

func noIndexMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) UpdateAdminPassword(newPassword string) {
	s.cfgMu.Lock()
	s.cfg.Admin.Password = newPassword
	s.cfgMu.Unlock()
}

func (s *Server) UpdateSecurityConfig(maxAttempts int, window, lockout time.Duration) {
	if s.rateLimiter != nil {
		s.rateLimiter.UpdateConfig(maxAttempts, window, lockout)
	}
	s.cfgMu.Lock()
	s.cfg.Admin.MaxAttempts = maxAttempts
	s.cfg.Admin.WindowPeriod = formatConfigDuration(window)
	s.cfg.Admin.LockoutPeriod = formatConfigDuration(lockout)
	s.cfgMu.Unlock()
}

func (s *Server) Close() error {
	if s.sessions != nil {
		s.sessions.Close()
	}
	return s.Server.Close()
}

func (s *Server) Shutdown(ctx context.Context) error {
	if s.sessions != nil {
		s.sessions.Close()
	}
	return s.Server.Shutdown(ctx)
}
