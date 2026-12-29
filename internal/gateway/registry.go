package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const claimTTL = 30 * time.Second

// Registry records in Redis which gateway instance holds each device.
//
// The value is "<instance>/<connection>". Including the connection ID means a
// stale connection can never refresh or delete the claim of the newer
// connection that replaced it, even on the same instance.
type Registry struct {
	rdb        *redis.Client
	instanceID string
}

func NewRegistry(rdb *redis.Client, instanceID string) *Registry {
	return &Registry{rdb: rdb, instanceID: instanceID}
}

type claimState int

const (
	claimLost     claimState = iota // another connection owns the device
	claimHeld                       // still ours, TTL extended
	claimRestored                   // had expired and was taken again
)

var refreshScript = redis.NewScript(`
local owner = redis.call('GET', KEYS[1])
if owner and owner ~= ARGV[1] then return 0 end
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[2])
if owner then return 1 end
return 2`)

var releaseScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('DEL', KEYS[1]) end
return 0`)

// Claim makes this connection the owner of the device; the newest one wins.
func (r *Registry) Claim(ctx context.Context, deviceID, connID string) error {
	return r.rdb.Set(ctx, claimKey(deviceID), r.owner(connID), claimTTL).Err()
}

func (r *Registry) Refresh(ctx context.Context, deviceID, connID string) (claimState, error) {
	n, err := refreshScript.Run(ctx, r.rdb, []string{claimKey(deviceID)},
		r.owner(connID), claimTTL.Milliseconds()).Int()
	return claimState(n), err
}

func (r *Registry) Release(ctx context.Context, deviceID, connID string) error {
	return releaseScript.Run(ctx, r.rdb, []string{claimKey(deviceID)}, r.owner(connID)).Err()
}

// Route publishes a push to the instance holding the device. It reports false
// when the device is offline; it will then catch up when it reconnects.
func (r *Registry) Route(ctx context.Context, p Push) (bool, error) {
	owner, err := r.rdb.Get(ctx, claimKey(p.DeviceID)).Result()
	if err == redis.Nil {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("look up gateway: %w", err)
	}
	payload, err := json.Marshal(p)
	if err != nil {
		return false, err
	}
	instance, _, _ := strings.Cut(owner, "/")
	receivers, err := r.rdb.Publish(ctx, channel(instance), payload).Result()
	if err != nil {
		return false, fmt.Errorf("publish push: %w", err)
	}
	return receivers > 0, nil
}

// Subscribe opens this instance's push channel and waits until it is active.
func (r *Registry) Subscribe(ctx context.Context) (*redis.PubSub, error) {
	sub := r.rdb.Subscribe(ctx, channel(r.instanceID))
	if _, err := sub.Receive(ctx); err != nil {
		sub.Close()
		return nil, fmt.Errorf("subscribe: %w", err)
	}
	return sub, nil
}

func (r *Registry) owner(connID string) string { return r.instanceID + "/" + connID }

func claimKey(deviceID string) string { return "device:" + deviceID + ":gateway" }

func channel(instanceID string) string { return "gateway:" + instanceID }
