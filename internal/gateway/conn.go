package gateway

import (
	"context"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const ioTimeout = 5 * time.Second

// message is the JSON frame exchanged with devices:
//
//	device -> server  {"type":"hello","version":N}   first frame, last applied version
//	server -> device  {"type":"config","version":N,"settings":{...}}
//	device -> server  {"type":"ack","version":N}
type message struct {
	Type     string         `json:"type"`
	Version  int64          `json:"version"`
	Settings map[string]any `json:"settings,omitempty"`
}

type conn struct {
	id       string
	deviceID string
	ws       *websocket.Conn

	mu   sync.Mutex
	sent int64 // newest version the device has or was sent on this connection
}

// sendConfig writes a config frame unless the device already has that version
// or a newer one, which keeps out-of-order pushes from rolling it back.
func (c *conn) sendConfig(ctx context.Context, version int64, settings map[string]any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if version <= c.sent {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, ioTimeout)
	defer cancel()
	if err := wsjson.Write(ctx, c.ws, message{Type: "config", Version: version, Settings: settings}); err != nil {
		return err
	}
	c.sent = version
	return nil
}

func (c *conn) read(ctx context.Context) (message, error) {
	var m message
	err := wsjson.Read(ctx, c.ws, &m)
	return m, err
}

func (c *conn) ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, ioTimeout)
	defer cancel()
	return c.ws.Ping(ctx)
}
