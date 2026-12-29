// Package gateway holds device WebSocket connections and routes config pushes
// to the replica that owns each device.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/shammykr/device-fleet-cloud/internal/settings"
)

const heartbeatInterval = 10 * time.Second

// Push is a config change sent between replicas over Redis pub/sub.
type Push struct {
	DeviceID string         `json:"device_id"`
	Version  int64          `json:"version"`
	Settings map[string]any `json:"settings"`
}

type Gateway struct {
	registry *Registry
	store    *settings.Store

	ctx    context.Context // cancelled by Close; outlives individual requests
	cancel context.CancelFunc
	active sync.WaitGroup

	mu    sync.Mutex
	conns map[string]*conn // by device ID
}

func New(registry *Registry, store *settings.Store) *Gateway {
	ctx, cancel := context.WithCancel(context.Background())
	return &Gateway{registry: registry, store: store, ctx: ctx, cancel: cancel, conns: map[string]*conn{}}
}

// Notify routes a new settings version to whichever replica holds the device.
func (g *Gateway) Notify(ctx context.Context, rec settings.Record) (bool, error) {
	return g.registry.Route(ctx, Push{DeviceID: rec.DeviceID, Version: rec.Version, Settings: rec.Settings})
}

// Deliver forwards pushes from this replica's Redis channel to its devices
// until the subscription is closed.
func (g *Gateway) Deliver(sub *redis.PubSub) {
	for msg := range sub.Channel() {
		var p Push
		if err := json.Unmarshal([]byte(msg.Payload), &p); err != nil {
			slog.Error("bad push payload", "err", err)
			continue
		}
		g.mu.Lock()
		c := g.conns[p.DeviceID]
		g.mu.Unlock()
		if c == nil {
			continue
		}
		// Send in a goroutine so one slow device cannot delay the others.
		go func() {
			if err := c.sendConfig(g.ctx, p.Version, p.Settings); err != nil {
				slog.Warn("push failed", "device", p.DeviceID, "err", err)
				c.ws.CloseNow()
				return
			}
			slog.Info("config pushed", "device", p.DeviceID, "version", p.Version)
		}()
	}
}

// Handle upgrades the request and serves the device until it disconnects.
func (g *Gateway) Handle(w http.ResponseWriter, r *http.Request, deviceID string) {
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return // Accept already wrote the response
	}
	g.active.Add(1)
	defer g.active.Done()
	defer ws.CloseNow()

	c := &conn{id: uuid.NewString(), deviceID: deviceID, ws: ws}
	log := slog.With("device", deviceID)
	if err := g.serve(c, log); err != nil && websocket.CloseStatus(err) == -1 {
		log.Info("device disconnected", "err", err)
	} else {
		log.Info("device disconnected")
	}
	if g.ctx.Err() != nil {
		ws.Close(websocket.StatusGoingAway, "server shutting down")
	}
}

func (g *Gateway) serve(c *conn, log *slog.Logger) error {
	ctx, cancel := context.WithCancel(g.ctx)
	defer cancel()

	helloCtx, cancelHello := context.WithTimeout(ctx, ioTimeout)
	hello, err := c.read(helloCtx)
	cancelHello()
	if err != nil {
		return err
	}
	if hello.Type != "hello" {
		c.ws.Close(websocket.StatusPolicyViolation, "expected hello")
		return errors.New("first frame was not hello")
	}

	// Register before reading the settings: an update written before the read is
	// returned by it, and one written after the read is pushed to this replica.
	g.add(c)
	defer g.remove(c)
	if err := g.registry.Claim(ctx, c.deviceID, c.id); err != nil {
		return err
	}
	log.Info("device connected", "last_version", hello.Version)
	if err := g.sync(ctx, c, hello.Version); err != nil {
		return err
	}

	go func() {
		defer cancel()
		if err := g.heartbeat(ctx, c); err != nil && ctx.Err() == nil {
			log.Info("heartbeat stopped", "err", err)
		}
	}()

	for {
		m, err := c.read(ctx)
		if err != nil {
			return err
		}
		if m.Type != "ack" {
			continue
		}
		if err := g.store.Ack(ctx, c.deviceID, m.Version); err != nil {
			return err // the device reports its version again when it reconnects
		}
		log.Info("config acknowledged", "version", m.Version)
	}
}

// sync sends the latest settings if the device's version is behind, and
// otherwise records that version in case its ack was lost.
func (g *Gateway) sync(ctx context.Context, c *conn, deviceVersion int64) error {
	rec, err := g.store.Get(ctx, c.deviceID)
	if errors.Is(err, settings.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if rec.Version != deviceVersion {
		return c.sendConfig(ctx, rec.Version, rec.Settings)
	}
	return g.store.Ack(ctx, c.deviceID, deviceVersion)
}

// heartbeat pings the device and extends its claim, returning when the device
// is unreachable or has connected elsewhere.
func (g *Gateway) heartbeat(ctx context.Context, c *conn) error {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
		if err := c.ping(ctx); err != nil {
			return err
		}
		state, err := g.registry.Refresh(ctx, c.deviceID, c.id)
		if err != nil {
			slog.Warn("claim refresh failed", "device", c.deviceID, "err", err)
			continue
		}
		switch state {
		case claimLost:
			return errors.New("device connected elsewhere")
		case claimRestored:
			// Pushes could not be routed while the claim was missing.
			rec, err := g.store.Get(ctx, c.deviceID)
			if errors.Is(err, settings.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			if err := c.sendConfig(ctx, rec.Version, rec.Settings); err != nil {
				return err
			}
		}
	}
}

func (g *Gateway) add(c *conn) {
	g.mu.Lock()
	old := g.conns[c.deviceID]
	g.conns[c.deviceID] = c
	g.mu.Unlock()
	if old != nil {
		old.ws.CloseNow()
	}
}

func (g *Gateway) remove(c *conn) {
	g.mu.Lock()
	if g.conns[c.deviceID] == c {
		delete(g.conns, c.deviceID)
	}
	g.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), ioTimeout)
	defer cancel()
	if err := g.registry.Release(ctx, c.deviceID, c.id); err != nil {
		slog.Warn("claim release failed", "device", c.deviceID, "err", err)
	}
}

// Close disconnects every device and waits for their claims to be released.
func (g *Gateway) Close() {
	g.cancel()
	g.active.Wait()
}
