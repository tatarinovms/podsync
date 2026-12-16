package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jessevdk/go-flags"
	"github.com/mxpv/podsync/pkg/feed"
	"github.com/mxpv/podsync/pkg/jobqueue"
	"github.com/mxpv/podsync/pkg/model"
	"github.com/mxpv/podsync/pkg/personal"
	"github.com/mxpv/podsync/pkg/selfupdate"
	"github.com/mxpv/podsync/pkg/telegram"
	"github.com/mxpv/podsync/services/migrate"
	"github.com/mxpv/podsync/services/update"
	"github.com/mxpv/podsync/services/web"
	"github.com/robfig/cron/v3"
	log "github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"
	"gopkg.in/natefinch/lumberjack.v2"

	"github.com/mxpv/podsync/pkg/db"
	"github.com/mxpv/podsync/pkg/fs"
	"github.com/mxpv/podsync/pkg/logbuffer"
	"github.com/mxpv/podsync/pkg/mcp"
	"github.com/mxpv/podsync/pkg/ytdl"
)

type Opts struct {
	ConfigPath             string `long:"config" short:"c" default:"config.toml" env:"PODSYNC_CONFIG_PATH"`
	Headless               bool   `long:"headless"`
	MigrateFilenames       bool   `long:"migrate-filenames" description:"Migrate existing downloaded filenames to current filename_template and exit"`
	MigrateFilenamesDryRun bool   `long:"migrate-filenames-dry-run" description:"Preview filename migration without writing changes (requires --migrate-filenames)"`
	ExportBackup           string `long:"export-backup" value-name:"PATH" description:"Export a full system backup (.tar.gz) and exit"`
	RestoreBackup          string `long:"restore-backup" value-name:"PATH" description:"Restore a full system backup (.tar.gz) and exit"`
	PreservePaths          bool   `long:"preserve-paths" description:"Preserve this server's storage paths and port while restoring a backup (default)"`
	NoPreservePaths        bool   `long:"no-preserve-paths" description:"Replace this server's storage paths and port while restoring a backup"`
	Admin                  bool   `long:"admin" description:"Force enable web admin console (/admin) regardless of configuration"`
	NoAdmin                bool   `long:"no-admin" description:"Force disable web admin console (/admin) regardless of configuration"`
	MCP                    bool   `long:"mcp" description:"Run as MCP (Model Context Protocol) server over stdio"`
	Debug                  bool   `long:"debug"`
	NoBanner               bool   `long:"no-banner"`
}

const banner = `
 _______  _______  ______   _______           _        _______
(  ____ )(  ___  )(  __  \ (  ____ \|\     /|( (    /|(  ____ \
| (    )|| (   ) || (  \  )| (    \/( \   / )|  \  ( || (    \/
| (____)|| |   | || |   ) || (_____  \ (_) / |   \ | || |
|  _____)| |   | || |   | |(_____  )  \   /  | (\ \) || |
| (      | |   | || |   ) |      ) |   ) (   | | \   || |
| )      | (___) || (__/  )/\____) |   | |   | )  \  || (____/\
|/       (_______)(______/ \_______)   \_/   |/    )_)(_______/
`

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
	arch    = ""
)

func main() {
	formatter := &log.TextFormatter{
		TimestampFormat: time.RFC3339,
		FullTimestamp:   true,
	}
	log.SetFormatter(formatter)
	logBuffer := logbuffer.New(2000)
	log.AddHook(logBuffer)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Parse args
	opts := Opts{}
	_, err := flags.Parse(&opts)
	if err != nil {
		log.WithError(err).Fatal("failed to parse command line arguments")
	}

	if opts.Admin && opts.NoAdmin {
		log.Fatal("cannot specify both --admin and --no-admin")
	}
	if opts.MCP {
		opts.NoBanner = true
		log.SetOutput(os.Stderr)
		formatter.DisableColors = true
	}
	if opts.Debug {
		log.SetLevel(log.DebugLevel)
	}
	if opts.MigrateFilenamesDryRun && !opts.MigrateFilenames {
		log.Fatal("--migrate-filenames-dry-run requires --migrate-filenames")
	}
	if opts.ExportBackup != "" && opts.RestoreBackup != "" {
		log.Fatal("cannot specify both --export-backup and --restore-backup")
	}
	if opts.PreservePaths && opts.NoPreservePaths {
		log.Fatal("cannot specify both --preserve-paths and --no-preserve-paths")
	}

	if !opts.NoBanner {
		log.Info(banner)
	}

	log.WithFields(log.Fields{
		"version": version,
		"commit":  commit,
		"date":    date,
		"arch":    arch,
	}).Info("running podsync")

	// Load TOML file with optional CLI admin overrides
	var adminOverride *bool
	if opts.Admin {
		val := true
		adminOverride = &val
	} else if opts.NoAdmin {
		val := false
		adminOverride = &val
	}

	log.Debugf("loading configuration %q", opts.ConfigPath)
	cfg, err := LoadConfigWithOptions(opts.ConfigPath, adminOverride)
	if err != nil {
		log.WithError(err).Fatal("failed to load configuration file")
	}

	if opts.MCP {
		// First check if a running Podsync instance is already accessible via HTTP
		baseURL := fmt.Sprintf("http://localhost:%d", cfg.Server.Port)
		proxyMgr := mcp.NewHTTPClientManager(baseURL, cfg.Server.Admin.Username, cfg.Server.Admin.Password)
		if proxyMgr.IsReachable(ctx) {
			log.Infof("MCP: connected to running Podsync server at %s", baseURL)
			if err := mcp.RunStdio(ctx, proxyMgr, os.Stdin, os.Stdout); err != nil {
				log.WithError(err).Error("MCP stdio session terminated")
			}
			return
		}
	}

	if cfg.Log.Filename != "" {
		log.Infof("Using log file: %s", cfg.Log.Filename)

		formatter.DisableColors = true
		log.SetOutput(&lumberjack.Logger{
			Filename:   cfg.Log.Filename,
			MaxSize:    cfg.Log.MaxSize,
			MaxBackups: cfg.Log.MaxBackups,
			MaxAge:     cfg.Log.MaxAge,
			Compress:   cfg.Log.Compress,
		})

		// Optionally enable debug mode from config.toml
		if cfg.Log.Debug {
			log.SetLevel(log.DebugLevel)
		}
	}

	database, err := db.NewBadger(&cfg.Database)
	if err != nil {
		log.WithError(err).Fatal("failed to open database")
	}
	defer func() {
		if err := database.Close(); err != nil {
			log.WithError(err).Error("failed to close database")
		}
	}()

	var storage fs.Storage
	switch cfg.Storage.Type {
	case "local":
		storage, err = fs.NewLocal(cfg.Storage.Local.DataDir, cfg.Server.WebUIEnabled, cfg.Server.NoListing)
	case "s3":
		storage, err = fs.NewS3(cfg.Storage.S3) // serving files from S3 is not supported, so no WebUI either
	default:
		log.Fatalf("unknown storage type: %s", cfg.Storage.Type)
	}
	if err != nil {
		log.WithError(err).Fatal("failed to open storage")
	}

	if opts.ExportBackup != "" || opts.RestoreBackup != "" {
		if err := runBackupCLI(ctx, opts, cfg, database, version); err != nil {
			log.WithError(err).Fatal("backup command failed")
		}
		return
	}

	if opts.MigrateFilenames {
		if cfg.Storage.Type == "s3" && !opts.MigrateFilenamesDryRun {
			log.Fatal("--migrate-filenames is not supported with storage.type = \"s3\"; use --migrate-filenames-dry-run or migrate with local storage")
		}

		migration := migrate.New(cfg.Feeds, database, storage, opts.MigrateFilenamesDryRun)
		result, err := migration.Run(ctx)
		if err != nil {
			log.WithError(err).Fatal("filename migration failed")
		}
		log.WithFields(log.Fields{
			"feeds":                   result.Feeds,
			"episodes":                result.Episodes,
			"migrated":                result.Migrated,
			"already_good":            result.AlreadyGood,
			"missing_old":             result.MissingOld,
			"skipped_existing_target": result.SkippedDueToExistingTarget,
			"dry_run":                 opts.MigrateFilenamesDryRun,
		}).Info("filename migration completed")
		return
	}

	downloader, err := ytdl.New(ctx, cfg.Downloader)
	if err != nil {
		log.WithError(err).Fatal("youtube-dl error")
	}

	// Run updater thread
	log.Debug("creating key providers")
	keys := map[model.Provider]feed.KeyProvider{}
	for name, list := range cfg.Tokens {
		provider, err := feed.NewKeyProvider(list)
		if err != nil {
			log.WithError(err).Fatalf("failed to create key provider for %q", name)
		}
		keys[name] = provider
	}

	log.Debug("creating update manager")
	manager, err := update.NewUpdaterWithDNSServers(cfg.Feeds, keys, cfg.Server.PublicURL(), downloader, database, storage, cfg.Network.DNSServers)
	if err != nil {
		log.WithError(err).Fatal("failed to create updater")
	}

	reservedIDs := make(map[string]bool)
	for id := range cfg.Feeds {
		reservedIDs[id] = true
	}
	if err := database.WalkFeeds(ctx, func(f *model.Feed) error { reservedIDs[f.ID] = true; return nil }); err != nil {
		log.WithError(err).Fatal("failed to read existing feed IDs")
	}
	// The same persistent queue is consumed by the worker pool below.
	personalQueue := jobqueue.NewJobQueue(database, cfg.Jobs.MaxAttempts)
	if period, err := time.ParseDuration(cfg.Jobs.PollPeriod); err == nil && period > 0 {
		personalQueue.SetPollPeriod(period)
	}
	personalFeeds, err := personal.New(ctx, database, storage, &personal.MediaProcessor{Downloader: downloader, Files: storage}, cfg.Server.PublicURL(), reservedIDs, func(ctx context.Context, id string) error {
		_, _, err := personalQueue.EnqueueManualUpdate(ctx, id)
		return err
	})
	if err != nil {
		log.WithError(err).Fatal("failed to initialize personal feeds")
	}

	// In Headless mode, do one round of feed updates and quit
	if opts.Headless {
		feeds, err := personalFeeds.List()
		if err != nil {
			log.WithError(err).Fatal("failed to list personal feeds")
		}
		for _, f := range feeds {
			if err := personalFeeds.Update(ctx, f.ID); err != nil {
				log.WithError(err).Error("personal feed update failed")
			}
		}
		for _, _feed := range cfg.Feeds {
			if err := manager.Update(ctx, _feed); err != nil {
				log.WithField("feed_id", _feed.ID).WithError(err).Errorf("failed to update feed %q: %s", _feed.ID, _feed.URL)
			}
		}
		return
	}

	// Queue of feeds to update
	updates := make(chan *feed.Config, 16)
	defer close(updates)

	// Create Cron
	c := cron.New(cron.WithChain(cron.SkipIfStillRunning(cron.DiscardLogger)))
	m := make(map[string]cron.EntryID)

	feedManager := NewAppFeedManager(
		opts.ConfigPath,
		cfg,
		cfg.Feeds,
		cfg.Tokens,
		downloader,
		c,
		m,
		updates,
		manager,
		database,
		storage,
		version,
		commit,
		date,
		logBuffer,
	)

	feedManager.queue = personalQueue
	feedManager.SetPersonalFeeds(personalFeeds)
	telegramController, err := telegram.NewController(cfg.Telegram, filepath.Join(cfg.Database.Dir, "telegram-state.json"), feedManager, personalFeeds)
	if err != nil {
		log.WithError(err).Fatal("failed to initialize Telegram bot")
	}
	telegramControl := NewTelegramManager(feedManager, telegramController)
	if executable, err := os.Executable(); err != nil {
		log.WithError(err).Warn("Podsync self-update is unavailable")
	} else {
		feedManager.SetSelfUpdater(selfupdate.New(version, executable), restartCurrentProcess)
	}

	group, ctx := errgroup.WithContext(ctx)
	defer func() {
		if err := group.Wait(); err != nil && (err != context.Canceled && err != http.ErrServerClosed) {
			log.WithError(err).Error("wait error")
		}
		log.Info("gracefully stopped")
	}()

	if feedManager.JobQueue() != nil {
		if recovered, err := feedManager.JobQueue().RecoverStaleJobs(ctx); err != nil {
			log.WithError(err).Warn("failed to recover stale jobs at startup")
		} else if recovered > 0 {
			log.Infof("recovered %d interrupted job(s) from previous run", recovered)
		}

		// Ingestion listener for legacy channel pushes
		group.Go(func() error {
			for {
				select {
				case _feed := <-updates:
					if _feed != nil {
						_, _, _ = feedManager.JobQueue().EnqueueScheduledUpdate(ctx, _feed.ID)
					}
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		})
	}

	// Run updates worker pool
	workerCount := cfg.Jobs.Workers
	if workerCount <= 0 {
		workerCount = 2
	}
	for i := 0; i < workerCount; i++ {
		workerID := i + 1
		group.Go(func() error {
			for {
				var _feed *feed.Config
				var currentJobID string
				var currentClaimToken string

				if feedManager.JobQueue() != nil {
					job, err := feedManager.JobQueue().WaitForJob(ctx)
					if err != nil {
						if err == context.Canceled {
							return nil
						}
						return err
					}
					currentJobID = job.ID
					currentClaimToken = job.ClaimToken
					_feed = feedManager.GetFeedConfig(job.FeedID)
					if _feed == nil {
						if detail, err := personalFeeds.Get(job.FeedID); err == nil {
							_feed = detail.Feed.Config()
						}
					}
					if _feed == nil {
						log.WithField("feed_id", job.FeedID).Warn("job feed not found in configuration, marking failed")
						_, _ = feedManager.JobQueue().MarkFailed(ctx, job.ID, fmt.Errorf("feed %q not found in configuration", job.FeedID), currentClaimToken)
						continue
					}
				} else {
					select {
					case f := <-updates:
						_feed = f
					case <-ctx.Done():
						return ctx.Err()
					}
				}

				updateCtx, updateCancel, started := feedManager.TryStartFeedUpdateWithCancel(ctx, _feed.ID, 2*time.Hour)
				if !started {
					log.WithField("feed_id", _feed.ID).Debug("feed update already in progress by another worker, yielding job back to queue")
					if currentJobID != "" && feedManager.JobQueue() != nil {
						_ = feedManager.JobQueue().YieldJob(ctx, currentJobID, currentClaimToken, 15*time.Second)
					}
					continue
				}
				log.WithFields(log.Fields{"worker_id": workerID, "feed_id": _feed.ID}).Debug("worker started feed update")
				var err error
				if strings.HasPrefix(_feed.URL, "personal://") {
					err = personalFeeds.Update(updateCtx, _feed.ID)
				} else {
					err = manager.Update(updateCtx, _feed)
				}
				updateCancel()

				// Personal feeds are stored separately from the regular feed config map.
				// Do not mistake them for a deleted feed, otherwise their queue job
				// remains running and later personal-media submissions never start.
				if !strings.HasPrefix(_feed.URL, "personal://") && feedManager.GetFeedConfig(_feed.ID) == nil {
					log.WithField("feed_id", _feed.ID).Info("feed was deleted during update; skipping post-update actions")
					feedManager.MarkFeedUpdateFinished(_feed.ID)
					continue
				}

				if err != nil {
					log.WithField("feed_id", _feed.ID).WithError(err).Errorf("failed to update feed %q: %s", _feed.ID, _feed.URL)
					feedManager.RecordFeedUpdateError(_feed.ID, err)
					if currentJobID != "" && feedManager.JobQueue() != nil {
						failed, markErr := feedManager.JobQueue().MarkFailed(ctx, currentJobID, err, currentClaimToken)
						if markErr == nil && failed != nil && failed.Status == model.JobStatusFailed {
							telegramController.ReconcileFeed(ctx, _feed.ID, true)
							if strings.HasPrefix(_feed.URL, "personal://") {
								telegramController.NotifyJobFailure(_feed.ID, err)
							}
						}
					} else {
						telegramController.ReconcileFeed(ctx, _feed.ID, true)
						if strings.HasPrefix(_feed.URL, "personal://") {
							telegramController.NotifyJobFailure(_feed.ID, err)
						}
					}
				} else {
					feedManager.ClearFeedUpdateError(_feed.ID)
					if currentJobID != "" && feedManager.JobQueue() != nil {
						_ = feedManager.JobQueue().MarkDone(ctx, currentJobID, currentClaimToken)
					}
					telegramController.ReconcileFeed(ctx, _feed.ID, false)
					log.WithField("feed_id", _feed.ID).Info("feed update complete")
				}
				feedManager.MarkFeedUpdateFinished(_feed.ID)
			}
		})
	}

	// Periodic job queue maintenance (watchdog for stuck running jobs & history pruning)
	if feedManager.JobQueue() != nil {
		group.Go(func() error {
			ticker := time.NewTicker(10 * time.Minute)
			defer ticker.Stop()

			historyAge := time.Duration(cfg.Jobs.HistoryDays) * 24 * time.Hour
			for {
				select {
				case <-ticker.C:
					if _, err := feedManager.JobQueue().RecoverStaleRunning(ctx, 2*time.Hour); err != nil {
						log.WithError(err).Warn("watchdog failed to recover stale running jobs")
					}
					if _, err := feedManager.JobQueue().PruneHistory(ctx, historyAge); err != nil {
						log.WithError(err).Warn("failed to prune old job history")
					}
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		})
	}

	// Run cron scheduler (only in daemon mode, not in MCP stdio mode)
	if !opts.MCP {
		type scheduledFeed struct {
			config      *feed.Config
			hasExplicit bool
		}
		initialFeeds := make([]scheduledFeed, 0, len(cfg.Feeds))
		for _, configuredFeed := range cfg.Feeds {
			if isAudiobookFeed(configuredFeed) {
				configuredFeed.CronSchedule = ""
				initialFeeds = append(initialFeeds, scheduledFeed{config: configuredFeed})
				continue
			}
			hasExplicit := configuredFeed.CronSchedule != ""
			if !hasExplicit {
				configuredFeed.CronSchedule = fmt.Sprintf("@every %s", configuredFeed.UpdatePeriod.String())
			}
			initialFeeds = append(initialFeeds, scheduledFeed{config: configuredFeed, hasExplicit: hasExplicit})
		}
		group.Go(func() error {
			var cronID cron.EntryID

			for _, scheduled := range initialFeeds {
				_feed := scheduled.config
				if isAudiobookFeed(_feed) {
					// New books configured by hand need an initial build, without cron.
					_, dbErr := database.GetFeedMetadata(ctx, _feed.ID)
					size, xmlErr := storage.Size(ctx, _feed.ID+".xml")
					if dbErr != nil || xmlErr != nil || size == 0 {
						if feedManager.JobQueue() != nil {
							_, _, _ = feedManager.JobQueue().EnqueueScheduledUpdate(ctx, _feed.ID)
						} else {
							feedManager.MarkFeedUpdateQueued(_feed.ID)
							select {
							case updates <- _feed:
							case <-ctx.Done():
								return ctx.Err()
							}
						}
					}
					continue
				}
				// Track if this feed has an explicit cron schedule
				hasExplicitCronSchedule := scheduled.hasExplicit
				cronFeed := _feed
				if cronID, err = c.AddFunc(cronFeed.CronSchedule, func() {
					log.Debugf("adding %q to update queue", cronFeed.ID)
					feedManager.QueueScheduledUpdate(cronFeed.ID)
				}); err != nil {
					log.WithError(err).Fatalf("can't create cron task for feed: %s", cronFeed.ID)
				}

				feedManager.mu.Lock()
				m[cronFeed.ID] = cronID
				feedManager.mu.Unlock()
				log.Debugf("-> %s (update '%s')", cronFeed.ID, cronFeed.CronSchedule)

				// Only perform initial update if no explicit cron schedule is configured
				// This prevents unwanted updates when using fixed schedules in Docker deployments
				if !hasExplicitCronSchedule {
					if feedManager.JobQueue() != nil {
						_, _, _ = feedManager.JobQueue().EnqueueScheduledUpdate(ctx, cronFeed.ID)
					} else {
						feedManager.MarkFeedUpdateQueued(cronFeed.ID)
						updates <- cronFeed
					}
				}
			}

			c.Start()

			for {
				<-ctx.Done()

				log.Info("shutting down cron")
				c.Stop()

				return ctx.Err()
			}
		})
	}

	if cfg.Storage.Type == "s3" {
		return // S3 content is hosted externally
	}

	// Run web server
	cfg.Server.Admin.ConfigPath = opts.ConfigPath
	srv := web.New(cfg.Server, storage, database)
	srv.SetAdminManager(feedManager)
	srv.SetPersonalFeeds(personalFeeds)
	srv.SetTelegram(telegramControl)

	// Attach MCP handler to web server (accessible via /mcp, /mcp/sse, /mcp/messages)
	mcpServer := mcp.NewServer(feedManager)
	mcpServer.SetVersion(version)
	mcpServer.SetPersonalFeeds(personalFeeds)
	srv.SetMCPHandler(mcp.NewHTTPHandler(mcpServer))

	if opts.MCP {
		log.Info("running MCP server directly over stdio")
		if err := mcp.RunStdio(ctx, mcpServer, os.Stdin, os.Stdout); err != nil {
			log.WithError(err).Error("MCP stdio session terminated")
		}
		cancel()
		return
	}
	group.Go(func() error { return telegramController.Run(ctx) })
	matrixControl := newMatrixManager(ctx, feedManager, os.Getenv("PODSYNC_MATRIX_ACCESS_TOKEN"), filepath.Join(cfg.Database.Dir, "matrix-state.json"))
	feedManager.matrixControl = matrixControl
	srv.SetMatrix(matrixControl)
	group.Go(matrixControl.runUntilShutdown)

	group.Go(func() error {
		log.Infof("running listener at %s", srv.Addr)
		if cfg.Server.TLS {
			return srv.ListenAndServeTLS(cfg.Server.CertificatePath, cfg.Server.KeyFilePath)
		} else {
			return srv.ListenAndServe()
		}
	})

	group.Go(func() error {
		// Shutdown web server
		defer func() {
			ctxShutDown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer func() {
				cancel()
			}()
			log.Info("shutting down web server")
			if err := srv.Shutdown(ctxShutDown); err != nil {
				log.WithError(err).Error("server shutdown failed")
			}
		}()

		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-stop:
				cancel()
				return nil
			}
		}
	})
}
