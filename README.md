# Argus Monitor

A btop-style web dashboard for single-host system monitoring. Go backend,
zero-dependency frontend (vanilla JS + canvas charts), live updates over SSE.

## Metrics

- **CPU** — total + per-core utilization, load averages
- **Memory** — RAM / swap usage with cache breakdown
- **GPU** — NVIDIA (via `nvidia-smi`) and AMD (via sysfs `drm`/`hwmon`):
  utilization, VRAM, temperature, fan, power draw
- **Disk** — per-mount usage + approximate write rate (derived from the
  used-space delta between samples; indicative only)
- **Network** — per-interface Rx/Tx rates
- **Sensors** — temperatures and fan speeds from `/sys/class/hwmon`
- **Processes** — top 30 by CPU with per-process CPU%, RSS, state, threads
- **Listening ports** — all bound TCP (listening) / UDP sockets with owning
  PID and process name (requires `CAP_SYS_PTRACE` in Docker to read other
  processes' `/proc/<pid>/fd`; degrades gracefully to port-only if absent)

Data source is procfs/sysfs directly (Linux only). 5 minutes of history is
kept in memory and served to the UI for chart seeding.

## API

| Endpoint         | Description                                  |
|------------------|----------------------------------------------|
| `GET /`          | Web dashboard                                |
| `GET /api/stream`| SSE stream, one JSON snapshot per second     |
| `GET /api/history`| Buffered snapshots (oldest first)           |
| `GET /api/snapshot`| Latest snapshot                            |
| `GET /api/config` | Current sample interval + bounds            |
| `POST /api/interval`| Set sample interval (`{"intervalMs":N}` or `?ms=N`, clamped 500ms–1h) |

## Run natively (Linux)

```sh
go build -o argusmon ./cmd/argusmon
./argusmon                       # listens on :8081
./argusmon --addr :9090 --interval 2s --history 600
```

## Run with Docker

The compose file uses **host networking** (required for accurate network
metrics — `/proc/net` is per-network-namespace), shares the host PID namespace,
and mounts host procfs/sysfs read-only so the container reports *host*
metrics. The app listens on the host directly at `:8081`:

```sh
docker compose up -d --build
# open http://localhost:8081
```

### NVIDIA GPU support

Requires [nvidia-container-toolkit](https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html):

```sh
docker compose -f docker-compose.yml -f docker-compose.gpu.yml up -d --build
```

AMD GPUs work out of the box (sysfs is world-readable).

## Flags

```
--addr           listen address (default :8081)
--interval       sample interval (default 1s)
--history        history window in seconds (default 300)
--proc           procfs mount path (default /proc)
--sys            sysfs mount path (default /sys)
--hostname-file  read hostname from this file (useful in containers)
```

## Layout

```
cmd/argusmon/        entrypoint
internal/
  collector.go       procfs/sysfs collectors (cpu, mem, disk, net, sensors, procs)
  gpu.go             NVIDIA (nvidia-smi) + AMD (sysfs) GPU collectors
  hub.go             history ring buffer + SSE fan-out
  server.go          HTTP routes, embedded web UI
  webui/static/      index.html, style.css, app.js (no build step)
Dockerfile
docker-compose.yml          base (host metrics)
docker-compose.gpu.yml      NVIDIA GPU override
```
