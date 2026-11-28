// Command earshot-server runs the earshot ingest and transcription service.
//
// It serves PUT /v1/chunks/<chunk-id> for device uploads, stores audio in an
// S3-compatible bucket, records chunks in Postgres, and runs a
// transcription worker. Settings come from flags, each of which defaults to
// an environment variable. Secrets come only from the environment:
//
//	DATABASE_URL                   Postgres URL (required)
//	EARSHOT_AUTH_TOKENS            comma-separated bearer tokens (required)
//	EARSHOT_S3_ACCESS_KEY_ID       S3 access key; unset uses the AWS chain
//	EARSHOT_S3_SECRET_ACCESS_KEY   S3 secret key
//
// It stops gracefully on SIGINT or SIGTERM.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/brian-nunez/bkit/objex"
	"github.com/brian-nunez/bkit/objex/drivers/s3"
	"github.com/brian-nunez/bkit/rdb"
	"github.com/brian-nunez/bkit/rdb/drivers/postgres"

	wire "github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/server/ingest"
	"github.com/brian-nunez/earshot/server/store"
	"github.com/brian-nunez/earshot/server/transcribe"
)

// shutdownTimeout bounds draining in-flight requests on shutdown.
const shutdownTimeout = 30 * time.Second

func main() {
	if err := run(context.Background(), os.Args[1:], os.Getenv, os.Stderr); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "earshot-server:", err)
		}
		os.Exit(1)
	}
}

// config holds the server's settings.
type config struct {
	listen      string
	databaseURL string
	tokens      []string
	bucket      string
	s3Endpoint  string
	s3Region    string
	s3PathStyle bool
	s3KeyID     string
	s3Secret    string
	workerID    string
	lease       time.Duration
	maxAttempts int
}

// parseConfig reads settings from args, falling back to getenv.
func parseConfig(args []string, getenv func(string) string, stderr io.Writer) (config, error) {
	envOr := func(name, def string) string {
		if v := getenv(name); v != "" {
			return v
		}
		return def
	}
	host, err := os.Hostname()
	if err != nil {
		host = "earshot"
	}
	pathStyle, err := strconv.ParseBool(envOr("EARSHOT_S3_PATH_STYLE", "false"))
	if err != nil {
		return config{}, fmt.Errorf("EARSHOT_S3_PATH_STYLE: %w", err)
	}

	var c config
	fs := flag.NewFlagSet("earshot-server", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&c.listen, "listen", envOr("EARSHOT_LISTEN", ":8080"), "HTTP listen address (EARSHOT_LISTEN)")
	fs.StringVar(&c.bucket, "bucket", getenv("EARSHOT_BUCKET"), "bucket that holds chunk audio (EARSHOT_BUCKET)")
	fs.StringVar(&c.s3Endpoint, "s3-endpoint", getenv("EARSHOT_S3_ENDPOINT"), "S3-compatible endpoint URL; empty uses AWS (EARSHOT_S3_ENDPOINT)")
	fs.StringVar(&c.s3Region, "s3-region", getenv("EARSHOT_S3_REGION"), "S3 region (EARSHOT_S3_REGION)")
	fs.BoolVar(&c.s3PathStyle, "s3-path-style", pathStyle, "address buckets by path (EARSHOT_S3_PATH_STYLE)")
	fs.StringVar(&c.workerID, "worker-id", envOr("EARSHOT_WORKER_ID", host+"-"+strconv.Itoa(os.Getpid())), "transcription worker ID (EARSHOT_WORKER_ID)")
	fs.DurationVar(&c.lease, "job-lease", transcribe.DefaultLease, "transcription job lease and attempt time limit")
	fs.IntVar(&c.maxAttempts, "job-max-attempts", transcribe.DefaultMaxAttempts, "attempts before a transcription job fails")
	if err := fs.Parse(args); err != nil {
		return config{}, err
	}
	if fs.NArg() > 0 {
		return config{}, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}

	c.databaseURL = getenv("DATABASE_URL")
	c.s3KeyID = getenv("EARSHOT_S3_ACCESS_KEY_ID")
	c.s3Secret = getenv("EARSHOT_S3_SECRET_ACCESS_KEY")
	for t := range strings.SplitSeq(getenv("EARSHOT_AUTH_TOKENS"), ",") {
		if t = strings.TrimSpace(t); t != "" {
			c.tokens = append(c.tokens, t)
		}
	}
	switch {
	case c.databaseURL == "":
		return config{}, errors.New("DATABASE_URL is required")
	case len(c.tokens) == 0:
		return config{}, errors.New("EARSHOT_AUTH_TOKENS is required")
	case c.bucket == "":
		return config{}, errors.New("-bucket or EARSHOT_BUCKET is required")
	case (c.s3KeyID == "") != (c.s3Secret == ""):
		return config{}, errors.New("set both or neither of EARSHOT_S3_ACCESS_KEY_ID and EARSHOT_S3_SECRET_ACCESS_KEY")
	}
	return c, nil
}

// run starts the server and blocks until a signal stops it.
func run(ctx context.Context, args []string, getenv func(string) string, stderr io.Writer) error {
	cfg, err := parseConfig(args, getenv, stderr)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(stderr, nil))
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	db, err := rdb.Open(ctx, cfg.databaseURL, postgres.Driver(),
		rdb.WithOpenRetry(30, time.Second), rdb.WithConnectTimeout(10*time.Second))
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer db.Close()
	st := store.New(db)
	if err := st.Migrate(ctx); err != nil {
		return err
	}

	bucket, err := openBucket(ctx, cfg)
	if err != nil {
		return err
	}

	worker, err := transcribe.NewWorker(transcribe.Config{
		Store:       st,
		Bucket:      bucket,
		ID:          cfg.workerID,
		Lease:       cfg.lease,
		MaxAttempts: cfg.maxAttempts,
		OnError:     func(err error) { logger.Error("transcription worker", "err", err) },
	})
	if err != nil {
		return err
	}
	// Register server engines here, for example:
	//   worker.Register(whisper.New(...))
	if err := worker.Register(); err != nil {
		return err
	}
	if err := worker.Sync(ctx); err != nil {
		return err
	}

	auth, err := ingest.NewStaticTokens(cfg.tokens...)
	if err != nil {
		return err
	}
	handler, err := ingest.New(ingest.Config{Store: st, Bucket: bucket, BucketName: cfg.bucket, Auth: auth})
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.Handle(wire.PathChunks, handler)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := db.Ping(r.Context()); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	srv := &http.Server{
		Addr:              cfg.listen,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       2 * time.Minute,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}

	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		worker.Run(ctx)
	}()
	serveDone := make(chan error, 1)
	go func() { serveDone <- srv.ListenAndServe() }()
	logger.Info("earshot-server started", "listen", cfg.listen, "worker", cfg.workerID)

	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-serveDone:
		stop()
	}
	logger.Info("earshot-server stopping")
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		serveErr = errors.Join(serveErr, fmt.Errorf("shutdown: %w", err))
	}
	<-workerDone
	return serveErr
}

// openBucket returns the S3 bucket cfg names and checks that it is reachable.
func openBucket(ctx context.Context, cfg config) (objex.Bucket, error) {
	var opts []s3.Option
	if cfg.s3Region != "" {
		opts = append(opts, s3.WithRegion(cfg.s3Region))
	}
	if cfg.s3Endpoint != "" {
		opts = append(opts, s3.WithEndpoint(cfg.s3Endpoint))
	}
	if cfg.s3PathStyle {
		opts = append(opts, s3.WithPathStyle())
	}
	if cfg.s3KeyID != "" {
		opts = append(opts, s3.WithCredentials(cfg.s3KeyID, cfg.s3Secret, ""))
	}
	client, err := s3.New(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("open s3: %w", err)
	}
	bucket := client.Bucket(cfg.bucket)
	if err := bucket.Ping(ctx); err != nil {
		return nil, fmt.Errorf("bucket %q: %w", cfg.bucket, err)
	}
	return bucket, nil
}
