// TeamGuess backend: API, WebSocket and worker in one binary.
//
//	server            – starts according to ROLE (all|api|worker)
//	server seed       – creates demo tenants and exits
//	server migrate    – runs only the migrations
//	server create-admin <email> "<tenant>" – creates tenant + platform admin (password is printed)
//	server delete-tenant <slug> <slug> – deletes a tenant with all its data (slug typed twice as confirmation)
//	server healthcheck – exits 0 if the local server answers /readyz (container healthchecks; the image has no shell)
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/teamguess/backend/internal/api"
	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/bootstrap"
	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/graph"
	"github.com/teamguess/backend/internal/jobs"
	"github.com/teamguess/backend/internal/leaderboard"
	"github.com/teamguess/backend/internal/logs"
	"github.com/teamguess/backend/internal/mailer"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/secret"
	"github.com/teamguess/backend/internal/seed"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	level := slog.LevelInfo
	if os.Getenv("LOG_LEVEL") == "debug" {
		level = slog.LevelDebug
	}
	stdout = slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	logHandler = logs.NewHandler(stdout) // stdout as before; persisting to system_logs is attached in run()
	slog.SetDefault(slog.New(logHandler))
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

// healthcheck probes /readyz of the server on HTTP_ADDR (docker compose healthcheck; distroless has no curl).
func healthcheck() int {
	addr := config.Load().HTTPAddr
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	c := http.Client{Timeout: 3 * time.Second}
	res, err := c.Get("http://" + addr + "/readyz")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "status", res.StatusCode)
		return 1
	}
	return 0
}

var (
	stdout     slog.Handler
	logHandler *logs.Handler
)

func run() error {
	cfg := config.Load()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	database, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabaseApp)
	if err != nil {
		return err
	}
	defer database.Close()
	if err := database.Migrate(ctx); err != nil {
		return err
	}
	cmd := ""
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	if cmd == "" && cfg.LogPersist { // server: persist logs >= info (log viewer); flushed before the DB pools close
		lw := logs.NewWriter(database.Sys, stdout)
		lw.Start()
		logHandler.Attach(lw)
		defer func() {
			logHandler.Attach(nil)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			lw.Close(ctx)
		}()
	}
	if cmd == "migrate" {
		slog.Info("migrations applied")
		return nil
	}

	if cmd == "create-admin" {
		// server create-admin <email> "<tenant>" – first platform admin for an empty installation
		if len(os.Args) < 4 {
			return errors.New(`usage: server create-admin <email> "<Mandant-Name>"`)
		}
		return bootstrap.CreateAdmin(ctx, database, os.Args[2], os.Args[3])
	}
	st, err := storage.NewFS(cfg.StorageDir)
	if err != nil {
		return err
	}
	if cmd == "import-family" {
		// server import-family <tenant-slug> < tree.json – one-off import of a family tree (admin source, no points)
		if len(os.Args) < 3 {
			return errors.New("usage: server import-family <tenant-slug> < tree.json")
		}
		res, err := seed.ImportFamily(ctx, database, st, os.Args[2], os.Stdin)
		if err != nil {
			return err
		}
		fmt.Printf("persons created %d, existing %d; logins created %d, linked %d; relations created %d, existing %d; photos %d (replaced %d)\n",
			res.PersonsCreated, res.PersonsExisting, res.Logins, res.LoginsLinked, res.RelationsCreated, res.RelationsExisting, res.Photos, res.PhotosReplaced)
		for _, s := range res.Skipped {
			fmt.Println("skipped:", s)
		}
		return nil
	}
	if cmd == "seed" || cfg.SeedOnStart {
		if err := seed.Run(ctx, database, st); err != nil {
			return err
		}
		if cmd == "seed" {
			return nil
		}
	}
	// Load test (temporary): with token create the tenant, without token remove it again
	if cmd == "" {
		if cfg.LoadtestToken != "" {
			// synchronous: jobs/caches must not see the directory half-created
			if err := seed.EnsureLoadtest(ctx, database, st, cfg.LoadtestUsers); err != nil {
				slog.Error("loadtest", "err", err)
			}
		} else if err := seed.RemoveLoadtest(ctx, database, st); err != nil {
			slog.Error("loadtest cleanup", "err", err)
		}
		// demo tenants (e.g. demo.teamguess.app / familydemo.teamguess.app): create + fill once, idempotent
		if specs := seed.ParseDemoTenants(cfg.DemoTenants); len(specs) > 0 {
			if err := seed.EnsureDemoTenants(ctx, database, st, specs); err != nil {
				slog.Error("demo tenants", "err", err)
			}
		}
	}

	ropts, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		return err
	}
	rdb := redis.NewClient(ropts)
	if err := rdb.Ping(ctx).Err(); err != nil {
		return err
	}
	if cfg.EncryptionKey == "" {
		if !cfg.DevAuth { // production: without a dedicated key, API keys/secrets would be encrypted with a publicly known key
			return errors.New("ENCRYPTION_KEY fehlt (nur mit DEV_AUTH=true gibt es einen Entwicklungs-Key)")
		}
		slog.Warn("ENCRYPTION_KEY nicht gesetzt – verwende unsicheren Entwicklungs-Key")
		cfg.EncryptionKey = "guesswho-dev-key" // old project name kept deliberately: local data stays decryptable
	}
	box, err := secret.New(cfg.EncryptionKey)
	if err != nil {
		return err
	}

	origin := cfg.PublicURL
	if u, err := url.Parse(cfg.PublicURL); err == nil {
		origin = u.Host
	}
	origins := []string{origin}
	if cfg.BaseDomain != "" { // subdomain mode: landing, admin and tenant hosts (port as in PUBLIC_URL)
		port := ""
		if u, err := url.Parse(cfg.PublicURL); err == nil && u.Port() != "" {
			port = ":" + u.Port()
		}
		origins = append(origins, cfg.BaseDomain+port, "*."+cfg.BaseDomain+port)
	}
	if cfg.DevAuth { // local development: frontend on any localhost port
		origins = append(origins, "localhost:*", "127.0.0.1:*")
	}
	hub := realtime.NewHub(rdb, origins)
	// family visibility filter: tenant broadcasts (leaderboard hints) without user ids
	hub.Private = func(ctx context.Context, id uuid.UUID) (bool, error) {
		t, err := store.GetTenant(ctx, database.Sys, id)
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		return t.FamilyVisibilityOn(), err
	}
	board := leaderboard.New(rdb, database)
	engine := game.NewEngine(database, hub, board, st, box)
	engine.RDB = rdb
	engine.Face = loadFace(cfg.FaceModelDir) // Gesichts-Match (nil = model/runtime missing → effectively off)
	engine.AsyncGenders = true               // inferred genders follow name changes (game/gender.go)
	// Sessions live in Redis: the worker (Graph sync) can end them too; closing the WebSockets
	// happens via Redis Pub/Sub on all API instances.
	sessions := auth.NewSessions(rdb, strings.HasPrefix(cfg.PublicURL, "https://"))
	// Sessions ended (deactivation, reset, password change) → close WebSockets on all instances
	sessions.OnDestroyUser = hub.DisconnectUser
	syncer := &graph.Syncer{DB: database, Storage: st, Box: box, ClientID: cfg.EntraClientID, Secret: cfg.EntraSecret,
		OnDone: func(id uuid.UUID) { engine.InvalidateDirectory(id) },
		OnDisabled: func(ctx context.Context, ids []uuid.UUID) { // disabled by the import → sign out immediately
			for _, id := range ids {
				sessions.DestroyUser(ctx, id)
			}
		}}
	queue := jobs.NewQueue(database)
	jobs.RegisterAll(queue, engine, syncer)
	jobs.RegisterLogsCleanup(queue, database.Sys, cfg.LogRetentionDays, cfg.AuditRetentionDays)

	// The API server is created before the worker starts: jobs that need its mailer and URL helpers (daily chat email)
	// are registered from it (the HTTP router is only built in the API role below).
	srv := &api.Server{
		Cfg: cfg, DB: database, RDB: rdb,
		Sessions: sessions,
		Entra:    auth.NewEntra(cfg.EntraClientID, cfg.EntraSecret, cfg.PublicURL+"/api/auth/entra/callback", rdb),
		Engine:   engine, Hub: hub, Board: board, Storage: st, Box: box, Queue: queue, Syncer: syncer,
	}
	// SMTP: super admin setting from the DB (platform_settings "smtp"), otherwise SMTP_* environment variables
	srv.Mailer = mailer.NewDynamic(cfg.SMTP, cfg.DevAuth, srv.LoadSMTP)
	jobs.RegisterChatMail(queue, srv.RunChatMailDigest)
	jobs.RegisterDemoReset(queue, srv.ResetDemoTenant) // nightly demo tenant reset (api/demo_reset.go)

	if cmd == "delete-tenant" {
		// server delete-tenant <slug> <slug> – same as Admin → Tenants → Delete; demo tenants listed in
		// DEMO_TENANTS are created again (with fresh demo data) on the next API start
		if len(os.Args) < 4 || os.Args[2] != os.Args[3] {
			return errors.New("usage: server delete-tenant <slug> <slug>   (slug twice as confirmation)")
		}
		t, err := store.GetTenantBySlug(ctx, database.Sys, os.Args[2])
		if err != nil {
			return fmt.Errorf("tenant %q: %w", os.Args[2], err)
		}
		users, media, err := srv.DeleteTenant(ctx, t)
		if err != nil {
			return err
		}
		slog.Info("audit: tenant deleted", "tenant", t.ID, "slug", t.Slug, "name", t.Name, "edition", t.Edition,
			"users", users, "media", media, "by", "cli", "critical", true)
		return nil
	}
	roleWorker := cfg.Role == "all" || cfg.Role == "worker"
	roleAPI := cfg.Role == "all" || cfg.Role == "api"
	if roleWorker {
		queue.Run(ctx, 4)
		go jobs.RunScheduler(ctx, queue, database.Sys)
		go engine.BackfillGenders(ctx) // inferred genders of existing people (only changed names are recomputed)
		// family questions: legacy {kind:"user"} answers → {kind:"person"}, delayed until no old pod serves any more
		// (game/person_options.go: why this is no migration)
		convDelay := game.ConversionDelay
		if cfg.DevAuth {
			convDelay = 10 * time.Second
		}
		go engine.RunPersonOptionConversion(ctx, convDelay)
		slog.Info("worker started")
	}
	if !roleAPI {
		<-ctx.Done()
		queue.Shutdown(shutdownTimeout)
		return nil
	}

	go hub.Run(ctx)
	// admin to-do counters: Postgres NOTIFY (triggers) → staff WebSockets of this instance
	go hub.ListenTodos(ctx, func(ctx context.Context) (*pgx.Conn, error) {
		return pgx.ConnectConfig(ctx, database.Sys.Config().ConnConfig.Copy())
	})
	httpSrv := &http.Server{Addr: cfg.HTTPAddr, Handler: srv.Router(), ReadHeaderTimeout: 10 * time.Second}
	// Graceful shutdown (zero-downtime rollout): on SIGTERM first report not ready (/readyz → 503) and
	// keep serving for shutdownDelay until Kubernetes has removed the pod from the endpoints (the distroless image has
	// no sleep for a preStop hook). Then finish in-flight requests within at most shutdownTimeout.
	// terminationGracePeriodSeconds (30 s) must be greater than both combined.
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		srv.StartDrain()
		delay := shutdownDelay
		if cfg.DevAuth { // local: restart without waiting
			delay = 0
		}
		slog.Info("shutting down", "delay", delay)
		time.Sleep(delay)
		shutdown, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		_ = httpSrv.Shutdown(shutdown)
		if roleWorker {
			queue.Shutdown(2 * time.Second) // workers stop fetching new jobs after SIGTERM
		}
	}()
	slog.Info("api listening", "addr", cfg.HTTPAddr, "public", cfg.PublicURL, "baseDomain", cfg.BaseDomain, "devAuth", cfg.DevAuth)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-stopped
	return nil
}

const (
	shutdownDelay   = 5 * time.Second  // keep serving after SIGTERM until the pod is out of the endpoints
	shutdownTimeout = 20 * time.Second // finish in-flight requests and jobs
)
