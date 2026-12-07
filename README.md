# Argus Monitor

A btop-style web dashboard for single-host system monitoring. Go backend,
zero-dependency frontend (vanilla JS + canvas charts), live updates over SSE.

## Metrics

- **CPU** — model name, current clock (avg/max MHz), total + per-core
  utilization, labeled 1m/5m/15m load averages (color-coded vs core count)
- **Memory** — RAM / swap usage with cache breakdown
- **GPU** — NVIDIA (via `nvidia-smi`) and AMD (via sysfs `drm`/`hwmon`):
  one panel per GPU with utilization, VRAM, temperature, fan, power draw,
  and a per-GPU util/VRAM chart
- **Disk** — per-mount usage + approximate write rate (derived from the
  used-space delta between samples; indicative only)
- **Network** — per-interface Rx/Tx rates (virtual interfaces like
  `veth*`/`docker0`/`br-*` are filtered out)
- **Sensors** — temperatures and fan speeds from `/sys/class/hwmon`, with a
  multi-colored temperature chart (swatch next to each sensor matches its line)
- **Processes** — top 30 by CPU with per-process CPU%, RSS, state, threads;
  sortable by clicking column headers
- **Listening ports** — all bound TCP (listening) / UDP sockets with owning
  PID and process name (requires `CAP_SYS_PTRACE` in Docker to read other
  processes' `/proc/<pid>/fd`; degrades gracefully to port-only if absent)

The sample interval is runtime-configurable from the UI (500ms – 1h).
History is an in-memory ring buffer (default 300 samples) served to the UI
for chart seeding; at non-default intervals the buffer covers a different
time window.

Data source is procfs/sysfs directly (Linux only).

## API

| Endpoint            | Description                                          |
|---------------------|------------------------------------------------------|
| `GET /`             | Web dashboard                                        |
| `GET /api/stream`   | SSE stream, one JSON snapshot per sample interval    |
| `GET /api/history`  | Buffered snapshots (oldest first)                    |
| `GET /api/snapshot` | Latest snapshot                                      |
| `GET /api/config`   | Current sample interval + bounds                     |
| `POST /api/interval`| Set sample interval (`{"intervalMs":N}` or `?ms=N`, clamped 500ms–1h) |

## Security notes

**This dashboard has no authentication. It is designed for trusted LANs
only — never expose it to untrusted networks or the internet.**

- **Information exposure**: every endpoint serves host reconnaissance data
  (process list, listening ports with owning PIDs/process names, hostname,
  mount points, sensors) to anyone who can reach the port. The server binds
  to all interfaces by default (`-addr :8081`); with the compose file
  (host networking) it listens directly on the host. Use a firewall,
  `-addr 127.0.0.1:8081` (behind a reverse proxy), or a LAN-only network if
  you need to restrict access. There is no TLS.
- **State mutation without CSRF protection**: `POST /api/interval` also
  accepts `?ms=N`, which a cross-origin `<form>` can trigger without a CORS
  preflight — any website a dashboard user visits can change the sampling
  interval. The interval is clamped to [500ms, 1h], so the worst case is a
  mild nuisance, but don't rely on it.
- **The Docker setup is privileged by design**: `pid: host`,
  `CAP_SYS_PTRACE`, host networking, and a read-only bind mount of the host
  root mean the container can read the entire host filesystem and inspect
  (and technically signal) host processes. The process also runs as root
  inside the container (the Dockerfile sets no `USER`). Any code-execution
  bug in argusmon would therefore be equivalent to host compromise — treat
  the container as you would a root shell on the host.
- **Untrusted-looking data is escaped**: process names, mount points, hwmon
  sensor labels, interface names, GPU names and socket addresses come from
  host sources and are HTML-escaped (`esc()` in `app.js`) before being
  inserted into the DOM, so a malicious local process name cannot inject
  markup/script into the dashboard.
- **No shell execution**: the only external program ever run is
  `nvidia-smi`, located via a fixed whitelist of paths (plus `PATH` lookup),
  invoked with `exec.CommandContext` and a 3s timeout — no shell, no
  user-controlled arguments.
- **Resource limits**: SSE subscribers are capped implicitly (a channel
  buffer of 8 per client, non-blocking fan-out drops data for slow clients),
  but there is no limit on the *number* of concurrent SSE connections; each
  holds a goroutine. All state is in-memory — nothing is persisted to disk.

## Run natively (Linux)

```sh
go build -o argusmon ./cmd/argusmon
./argusmon                       # listens on :8081
./argusmon --addr :9090 --interval 2s --history 600
```

## Run with Docker

The compose file uses **host networking** (required for accurate network
metrics — `/proc/net` is per-network-namespace), shares the host PID
namespace, adds `CAP_SYS_PTRACE` (for the listening-ports PID mapping), and
mounts host procfs/sysfs/hostname/filesystem-root read-only so the container
reports *host* metrics. The app listens on the host directly at `:8081`:

```sh
docker compose -f docker-compose.yml -f docker-compose.gpu.yml up -d --build
# open http://<host>:8081
```

Notes:
- The runtime image is **glibc-based (debian-slim)** on purpose: the
  `nvidia-smi`/NVML binaries injected by nvidia-container-toolkit are glibc
  binaries and will not execute on a musl/Alpine runtime.
- With host networking there is no port publishing; on Docker Desktop
  (Windows/macOS) `localhost:8081` forwarding does not work — access the VM
  IP or run on Linux.

### NVIDIA GPU support

Requires [nvidia-container-toolkit](https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html);
`docker-compose.gpu.yml` requests the GPUs with the `utility` capability
(monitoring-only). AMD GPUs work out of the box (sysfs is world-readable).

## Flags

```
--addr           listen address (default :8081)
--interval       initial sample interval (default 1s; runtime-adjustable)
--history        history ring buffer size in samples (default 300)
--proc           procfs mount path (default /proc)
--sys            sysfs mount path (default /sys)
--hostname-file  read hostname from this file (useful in containers)
--host-root      host filesystem root bind-mounted into the container
                 (e.g. /host/root), used for disk usage stats
```

## Layout

```
cmd/argusmon/        entrypoint (flags, wiring, signal handling)
internal/
  collector.go       procfs/sysfs collectors (cpu, mem, disk, net, sensors, procs)
  ports.go           listening-ports collector (/proc/net/tcp*, fd inode mapping)
  gpu.go             NVIDIA (nvidia-smi) + AMD (sysfs) GPU collectors
  sampler.go         runtime-configurable sampling loop (500ms–1h clamp)
  hub.go             history ring buffer + SSE fan-out
  server.go          HTTP routes, embedded web UI, interval API
  types.go           Snapshot wire format (JSON)
  helpers.go         parsing/clamping utilities
  statfs_linux.go    statfs via x/sys/unix (linux build tag)
  statfs_other.go    statfs stub (non-linux)
  webui/static/      index.html, style.css, app.js (no build step, go:embed)
Dockerfile                 multi-stage; glibc runtime
docker-compose.yml         base (host metrics, host networking)
docker-compose.gpu.yml     NVIDIA GPU override
```
