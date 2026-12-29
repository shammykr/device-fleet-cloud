# Device Fleet Cloud

A small cloud backend that configures a fleet of door devices remotely and processes their camera snapshots.

- An operator changes a device's settings through a REST API. The device receives them over a WebSocket and acknowledges the version it applied.
- Devices upload snapshots, which go through a queue to a worker that detects people and records events.

**Stack:** Go, Python 3.11, Redis, DynamoDB, SQS, S3, Postgres, YOLO11n, Terraform, Kubernetes (kind), LocalStack, Docker

## Architecture

```
  operator                                    devices (or simulator)
     | REST                                      | WebSocket + snapshot upload
     v                                           v
  +-------------------- fleet-server (Go, 2 replicas) --------------------+
  |        REST API        |      WebSocket gateway      |    uploads     |
  +-----+------------------------------+--------------------------+-------+
        |                              |                          |
        v                              v                          v
    DynamoDB                         Redis                   S3 (image)
  settings, version,         device -> replica (TTL)         SQS (job)
  acked version              pub/sub channel per replica          |
                                                                  v
   GET /devices/{id}/events <------- Postgres <------- worker (Python, YOLO)
```

DynamoDB, SQS and S3 are created by Terraform in LocalStack. Everything else runs on a kind cluster.

## Run it

You need Docker, kind, kubectl, Go, make and curl. Terraform runs from its Docker image. Port 8088 must be free.

```sh
make up      # build images, create the cluster and AWS resources, deploy
make demo    # run 6 simulated devices (N=20 make demo for more)
make down    # delete everything
```

The first `make up` downloads PyTorch and the base images, so it takes a few minutes. The project uses its own kubeconfig in `.kube/`, so your kubectl context is not changed.

`make demo` connects the devices and shows:

1. which replica holds each device, read from Redis
2. a settings change pushed to online devices and acknowledged
3. a change made while the devices are offline, with `acked_version` behind `version`
4. the devices reconnecting and catching up
5. the detection event for an uploaded snapshot

To try it by hand, leave the simulator running and change a device's settings from another terminal:

```sh
go run ./cmd/simulator -n 5
curl -X PUT localhost:8088/devices/door-001/settings -d '{"unlock_seconds": 5}'
curl localhost:8088/devices/door-001/settings
curl localhost:8088/devices/door-001/events
```

## API

| Method and path | Purpose |
| --- | --- |
| `PUT /devices/{id}/settings` | Replace the desired settings (any JSON object); increments the version |
| `GET /devices/{id}/settings` | Read settings, `version` and `acked_version` |
| `POST /devices/{id}/snapshots` | Upload a JPEG or PNG body, up to 5 MiB |
| `GET /devices/{id}/events?limit=50` | List detection events, newest first |
| `GET /devices/{id}/ws` | Device WebSocket |

WebSocket frames are JSON:

```
device -> server   {"type":"hello","version":3}                    last version it applied, sent first
server -> device   {"type":"config","version":4,"settings":{...}}
device -> server   {"type":"ack","version":4}
```

## How it works

**Routing between replicas.** When a device connects, its replica writes `device:{id}:gateway` in Redis with a 30 second TTL and refreshes it every 10 seconds. A settings change can arrive at any replica, which looks up the owner and publishes the change on that replica's channel.

**Missed updates.** DynamoDB holds the desired state and pushes are only a fast path. On connect, the replica registers the device first and then does a consistent read, so an update made at that moment is either in the read or pushed. The device receives the latest settings, not every version in between.

**Duplicate messages.** SQS can deliver a message more than once. The snapshot ID is the primary key of the `events` table and the worker inserts with `ON CONFLICT DO NOTHING`, so a snapshot has one event even if two workers process it at once. A message is deleted only after its event is stored.

## Layout

```
cmd/server         server entry point
cmd/simulator      fake devices
internal/api       HTTP handlers
internal/gateway   WebSocket connections, Redis registry, push routing
internal/settings  DynamoDB store
internal/snapshots S3 upload and SQS message
internal/events    Postgres queries
worker             SQS consumer and person detection
terraform          DynamoDB table, SQS queue, S3 bucket
k8s                kind config and manifests
scripts            up, demo and down
```

## Limitations

- There is no authentication. Any client can set settings or connect as any device, so this is for local use only.
- Redis pub/sub does not store messages. If a push is lost during a brief network failure, the device gets the change on its next reconnect.

## Credits

The sample snapshot is NASA's Apollo 11 crew portrait (public domain). [Ultralytics YOLO](https://github.com/ultralytics/ultralytics) is licensed under AGPL-3.0.
