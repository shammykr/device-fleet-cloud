// Package config reads the server's configuration from the environment.
package config

import "os"

type Config struct {
	Addr          string // HTTP listen address
	InstanceID    string // unique per replica; the pod name on Kubernetes
	RedisAddr     string
	PostgresURL   string
	SettingsTable string
	SnapshotQueue string
	Bucket        string
	AWSEndpoint   string // set for LocalStack, empty for real AWS
}

func Load() Config {
	host, _ := os.Hostname()
	return Config{
		Addr:          env("ADDR", ":8080"),
		InstanceID:    env("INSTANCE_ID", host),
		RedisAddr:     env("REDIS_ADDR", "localhost:6379"),
		PostgresURL:   env("DATABASE_URL", "postgres://fleet:fleet@localhost:5432/fleet"),
		SettingsTable: env("SETTINGS_TABLE", "device-settings"),
		SnapshotQueue: env("SNAPSHOT_QUEUE", "snapshots"),
		Bucket:        env("SNAPSHOT_BUCKET", "device-snapshots"),
		AWSEndpoint:   os.Getenv("AWS_ENDPOINT_URL"),
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
