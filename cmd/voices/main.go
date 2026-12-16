package main

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
	"voices/internal/app"
	"voices/internal/persistence"
	"voices/internal/storage"
	"voices/internal/updates"
)

var version = "dev"

func main() {
	if len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Println(strings.TrimPrefix(version, "v"))
		return
	}
	if len(os.Args) > 1 && ((os.Args[1] == "reset-password" && len(os.Args) != 3) || (os.Args[1] == "resolve-job" && len(os.Args) != 5)) {
		slog.Error("usage: voices reset-password <email> OR voices resolve-job <job-id> <operation-id> <remote-id>; input is read from stdin")
		os.Exit(2)
	}

	if len(os.Args) == 2 && os.Args[1] == "healthcheck" {
		client := &http.Client{Timeout: 3 * time.Second}
		config, err := app.LoadConfig()
		if err != nil {
			os.Exit(1)
		}
		_, port, err := net.SplitHostPort(config.ListenAddr)
		if err != nil {
			os.Exit(1)
		}
		resp, err := client.Get("http://" + net.JoinHostPort("127.0.0.1", port) + "/healthz")
		if err != nil {
			os.Exit(1)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			os.Exit(1)
		}
		return
	}

	if len(os.Args) == 2 && os.Args[1] == "hash-password" {
		scanner := bufio.NewScanner(os.Stdin)
		if !scanner.Scan() || strings.TrimSpace(scanner.Text()) == "" {
			slog.Error("provide password on stdin")
			os.Exit(1)
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(scanner.Text()), bcrypt.DefaultCost)
		if err != nil {
			slog.Error("password hashing failed")
			os.Exit(1)
		}
		fmt.Println(string(hash))
		return
	}
	cfg, err := app.LoadConfig()
	if err != nil {
		slog.Error(err.Error())
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if len(os.Args) > 1 && os.Args[1] == "audio" {
		if err := audioCommand(ctx, cfg, os.Args[2:]); err != nil {
			slog.Error("audio operation failed", "reason", err.Error())
			os.Exit(1)
		}
		return
	}
	db, err := persistence.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("database initialization failed; check connectivity and migrations")
		os.Exit(1)
	}
	defer db.Close()
	application, err := app.NewServer(ctx, cfg, db)
	if err != nil {
		slog.Error("server configuration initialization failed; check saved configuration or first-start environment")
		os.Exit(1)
	}
	if len(os.Args) == 3 && os.Args[1] == "reset-password" {
		scanner := bufio.NewScanner(os.Stdin)
		if !scanner.Scan() {
			slog.Error("provide password on stdin")
			os.Exit(1)
		}
		if err := application.ResetPassword(ctx, os.Args[2], scanner.Text()); err != nil {
			slog.Error("password reset failed; check account and password requirements")
			os.Exit(1)
		}
		fmt.Println("Password updated; existing sessions revoked.")
		return
	}

	if len(os.Args) == 5 && os.Args[1] == "resolve-job" {
		scanner := bufio.NewScanner(os.Stdin)
		if !scanner.Scan() {
			slog.Error("provide reconciliation note on stdin")
			os.Exit(1)
		}
		if err := application.ReconcileJob(ctx, os.Args[2], os.Args[3], os.Args[4], scanner.Text()); err != nil {
			slog.Error("reconciliation failed; verify task, operation and resource ownership")
			os.Exit(1)
		}
		fmt.Println("Reconciliation recorded.")
		return
	}
	if err := application.Restore(ctx); err != nil {
		slog.Error("restore quarantine failed")
		os.Exit(1)
	}
	workerDone := make(chan struct{})
	application.Updates = updates.NewWithTelemetry(ctx, version, cfg.UpdateURL, nil, application.UpdateTelemetry(ctx))
	updatesDone := make(chan struct{})
	go func() { defer close(updatesDone); application.Updates.Run() }()
	go func() { defer close(workerDone); application.Run(ctx) }()
	server := &http.Server{Addr: cfg.ListenAddr, Handler: application.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			server.Close()
		}
	}()
	slog.Info("Voices listening", "address", cfg.ListenAddr, "restore_mode", cfg.RestoreMode)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		slog.Error("HTTP server failed", "error", err)
		stop()
	}
	stop()
	<-shutdownDone
	<-updatesDone
	<-workerDone
}

func audioCommand(ctx context.Context, c app.Config, args []string) error {
	mode := "preview"
	switch {
	case len(args) == 0:
	case len(args) == 1 && args[0] == "verify":
		mode = "verify"
	case len(args) == 2 && args[1] == "--apply" && (args[0] == "migrate" || args[0] == "rollback"):
		mode = args[0]
	default:
		return fmt.Errorf("usage: voices audio [verify | migrate --apply | rollback --apply]")
	}
	db, err := pgxpool.New(ctx, c.DatabaseURL)
	if err != nil {
		return fmt.Errorf("database configuration invalid")
	}
	defer db.Close()
	if mode == "preview" {
		rows, err := db.Query(ctx, `SELECT a.kind,b.object_key IS NOT NULL,count(*),sum(b.size_bytes)::bigint,
   count(*) FILTER(WHERE b.sha256 IS NULL OR b.state<>'ready' OR (b.object_key IS NULL AND
    (x.n<>b.chunk_count OR x.bytes IS DISTINCT FROM b.size_bytes OR x.first<>0 OR x.last<>x.n-1)))
   FROM media_assets a JOIN blobs b ON b.id=a.blob_id CROSS JOIN LATERAL
   (SELECT count(*) n,sum(octet_length(data)) bytes,min(ordinal) first,max(ordinal) last FROM blob_chunks WHERE blob_id=b.id) x
   GROUP BY 1,2 ORDER BY 1,2`)
		if err != nil {
			return fmt.Errorf("inventory unavailable; check database and schema")
		}
		defer rows.Close()
		for rows.Next() {
			var kind string
			var obj bool
			var n, size, bad int64
			if err = rows.Scan(&kind, &obj, &n, &size, &bad); err != nil {
				return fmt.Errorf("invalid inventory")
			}
			fmt.Printf("%s s3=%t count=%d bytes=%d invalid=%d\n", kind, obj, n, size, bad)
		}
		if rows.Err() != nil {
			return fmt.Errorf("inventory incomplete")
		}
		return nil
	}
	s := &storage.Store{Pool: db, RestoreMode: c.RestoreMode, TempDir: c.TempDir}
	if err = s.Configure(ctx, c.Audio); err != nil {
		return fmt.Errorf("check audio target and credentials")
	}
	n, err := s.Transfer(ctx, mode)
	fmt.Printf("%s completed=%d\n", mode, n)
	if err != nil {
		return fmt.Errorf("check mode, leases, storage and checksums before retrying")
	}
	return nil
}
