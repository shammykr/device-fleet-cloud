// Command server runs the REST API and the device WebSocket gateway.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/shammykr/device-fleet-cloud/internal/api"
	"github.com/shammykr/device-fleet-cloud/internal/config"
	"github.com/shammykr/device-fleet-cloud/internal/events"
	"github.com/shammykr/device-fleet-cloud/internal/gateway"
	"github.com/shammykr/device-fleet-cloud/internal/settings"
	"github.com/shammykr/device-fleet-cloud/internal/snapshots"
)

func main() {
	if err := run(); err != nil {
		slog.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	cfg := config.Load()

	// The SDK reads AWS_ENDPOINT_URL itself, so the same code runs on real AWS.
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return err
	}
	s3Client := s3.NewFromConfig(awsCfg, func(o *s3.Options) { o.UsePathStyle = cfg.AWSEndpoint != "" })
	uploader, err := snapshots.NewUploader(ctx, s3Client, sqs.NewFromConfig(awsCfg), cfg.Bucket, cfg.SnapshotQueue)
	if err != nil {
		return err
	}

	pool, err := pgxpool.New(ctx, cfg.PostgresURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	rdb := redis.NewClient(&redis.Options{Addr: cfg.RedisAddr})
	defer rdb.Close()
	registry := gateway.NewRegistry(rdb, cfg.InstanceID)
	sub, err := registry.Subscribe(ctx)
	if err != nil {
		return err
	}
	defer sub.Close()

	store := settings.NewStore(dynamodb.NewFromConfig(awsCfg), cfg.SettingsTable)
	gw := gateway.New(registry, store)
	go gw.Deliver(sub)

	handler := (&api.API{Settings: store, Gateway: gw, Snapshots: uploader, Events: events.NewStore(pool)}).Handler()
	srv := &http.Server{Addr: cfg.Addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	slog.Info("server started", "addr", cfg.Addr, "instance", cfg.InstanceID)

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}

	// Stop accepting requests, then drop the devices so they reconnect to
	// another replica. Shutdown does not wait for hijacked WebSockets.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	gw.Close()
	return nil
}
