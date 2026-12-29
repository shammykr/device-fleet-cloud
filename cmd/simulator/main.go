// Command simulator connects N fake door devices to the server. Each device
// applies and acknowledges config changes and uploads one sample snapshot.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

//go:embed snapshot.jpg
var snapshot []byte

type message struct {
	Type     string         `json:"type"`
	Version  int64          `json:"version"`
	Settings map[string]any `json:"settings,omitempty"`
}

type device struct {
	id         string
	url        string
	version    int64 // last applied config version, kept across reconnects
	dropAfter  time.Duration
	offlineFor time.Duration
	log        *slog.Logger
}

func main() {
	n := flag.Int("n", 5, "number of devices")
	url := flag.String("url", "http://localhost:8088", "server base URL")
	dropAfter := flag.Duration("drop-after", 0, "disconnect every device once after this long (0 = never)")
	offlineFor := flag.Duration("offline-for", 10*time.Second, "how long dropped devices stay offline")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var wg sync.WaitGroup
	for i := 1; i <= *n; i++ {
		id := fmt.Sprintf("door-%03d", i)
		d := &device{id: id, url: *url, dropAfter: *dropAfter, offlineFor: *offlineFor, log: slog.With("device", id)}
		wg.Add(2)
		go func() { defer wg.Done(); d.run(ctx) }()
		go func() { defer wg.Done(); d.upload(ctx) }()
	}
	wg.Wait()
}

// run keeps the device connected, reconnecting with its last version.
func (d *device) run(ctx context.Context) {
	drop := d.dropAfter
	for ctx.Err() == nil {
		connCtx, cancel := ctx, context.CancelFunc(func() {})
		if drop > 0 {
			connCtx, cancel = context.WithTimeout(ctx, drop)
		}
		err := d.connect(connCtx)
		dropped := connCtx.Err() != nil && ctx.Err() == nil
		cancel()
		if ctx.Err() != nil {
			return
		}
		wait := time.Second
		if dropped {
			drop, wait = 0, d.offlineFor
			d.log.Info("going offline", "for", wait)
		} else {
			d.log.Warn("connection lost, retrying", "err", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

func (d *device) connect(ctx context.Context) error {
	ws, _, err := websocket.Dial(ctx, d.url+"/devices/"+d.id+"/ws", nil)
	if err != nil {
		return err
	}
	defer ws.CloseNow()
	if err := wsjson.Write(ctx, ws, message{Type: "hello", Version: d.version}); err != nil {
		return err
	}
	d.log.Info("connected", "last_version", d.version)
	for {
		var m message
		if err := wsjson.Read(ctx, ws, &m); err != nil {
			return err
		}
		if m.Type != "config" {
			continue
		}
		d.version = m.Version
		d.log.Info("config applied", "version", m.Version, "settings", m.Settings)
		if err := wsjson.Write(ctx, ws, message{Type: "ack", Version: m.Version}); err != nil {
			return err
		}
	}
}

func (d *device) upload(ctx context.Context) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.url+"/devices/"+d.id+"/snapshots", bytes.NewReader(snapshot))
	if err != nil {
		d.log.Error("snapshot upload failed", "err", err)
		return
	}
	req.Header.Set("Content-Type", "image/jpeg")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		d.log.Error("snapshot upload failed", "err", err)
		return
	}
	resp.Body.Close()
	d.log.Info("snapshot uploaded", "status", resp.StatusCode)
}
