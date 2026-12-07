# AGENTS.md

Guidance for AI coding agents working in this repository.

## What this project is

**Argus Monitor** is a btop-style, single-host system monitoring web
dashboard. A Go binary reads Linux procfs/sysfs (plus `nvidia-smi` for NVIDIA
GPUs) once per sample interval, publishes JSON snapshots over SSE, and a
zero-dependency vanilla-JS frontend renders live gauges and canvas charts.
Target platform: **Linux** (native or Docker). Single host only — no agents,
no multi-node, no persistence (all state is in-memory).

## Architecture

```
cmd/argusmon/main.go        flags, wiring, graceful shutdown
        │
        ▼
internal/collector.go       Collector.Collect() -> Snapshot (one per tick)
internal/ports.go             cpu/mem/disk/net/hwmon/process listeners
internal/gpu.go               nvidia-smi + AMD sysfs
        │
        ▼
internal/sampler.go        Sampler.Run(): collect -> hub.Push at a
                           runtime-configurable interval (500ms–1h clamp)
        │
        ▼
internal/hub.go            Hub: ring buffer (default 300 samples) +
                           non-blocking fan-out to SSE subscribers
        │
        ▼
internal/server.go         HTTP: /api/stream (SSE), /api/history,
                           /api/snapshot, /api/config, /api/interval,
                           static UI via go:embed (internal/webui/static)
```

**Wire format**: `internal/types.go` — `Snapshot` is the single JSON struct
sent over SSE, returned by the history/snapshot endpoints, and consumed
verbatim by the frontend. Field names are camelCase JSON tags; keep backend
and `app.js` in sync when changing it.

**Frontend** (`internal/webui/static/`, no build step):
- `app.js` keeps client-side history buffers (`hist`, `gpuHist`, `tempHist`)
  seeded from `/api/history`, appended on every SSE message, trimmed to
  MAX_POINTS=300.
- All charts are hand-rolled canvas drawing in `drawChart()` — supports
  dashed series (`dash: true`), area fill, top label band (lines never draw
  over it), `autoMin` y-scaling, and optional legend.
- Per-GPU panels are created dynamically in JS (one `<section class="panel">`
  per GPU); the static `#gpu-panel` is a "no GPU detected" fallback.
- The process table uses `table-layout: fixed` + colgroup (static column
  widths) and client-side sorting via `data-key` headers.

## Critical design decisions — do not regress these

These were each hard-won; breaking them reintroduces a fixed bug:

1. **Namespace awareness**: `/proc/net/*` and `/proc/self/mountinfo` are
   per-namespace. In Docker the container must use `network_mode: host` and
   `pid: host`; mount table comes from `/proc/1/mountinfo` (host init), not
   `/proc/self/mountinfo`.
2. **Disk usage statfs**: host mount points must be statfs'd through a
   bind-mounted host root (`--host-root`, compose mounts `/:/host/root:ro`).
   `/proc/1/root` traversal is blocked by ptrace-access rules on some kernels.
3. **Glibc runtime image**: the Dockerfile runtime stage is debian-slim, NOT
   alpine. Toolkit-injected `nvidia-smi`/NVML are glibc binaries; on musl they
   fail with a misleading `fork/exec: no such file or directory`.
4. **nvidia-smi query fallback**: if the full `--query-gpu` list fails
   (older drivers reject unknown fields), retry with the minimal query
   (`nvQueryMin`) instead of reporting no GPUs.
5. **GPU indices**: AMD indices are offset past the NVIDIA count so they
   never collide (history/charts key on `index`).
6. **Disk write rate** is the used-space delta between samples (clamped ≥ 0),
   not `/proc/diskstats` — the diskstats approach was deliberately removed.
7. **Process CPU%** is "percent of one core, summed across threads" (top's
   Irix-mode convention; values may exceed 100%). btop aggregates differently —
   don't "fix" this to match btop. `clkTck` is 100 (Linux USER_HZ).
8. **SSE fan-out is non-blocking**: slow subscribers are skipped (`select
   ... default`), never stall the sampler.
9. **Interval changes are interrupt-driven**: `Sampler.SetInterval` wakes the
   sleeping loop via a channel so long intervals don't delay short ones.
10. **Listening-ports PID mapping** needs `CAP_SYS_PTRACE` (compose sets it);
    without it the card must still render with `proc: ""` / pid 0.

## Parsing gotchas

- `/proc/[pid]/stat`: `comm` can contain spaces and parens — locate the **last**
  `)` before splitting fields. utime=field 14, stime=field 15, threads=field 20.
- `/proc/cpuinfo` keys have a tab before the colon (`model name\t:`) — trim.
- `/proc/net/tcp*` local addresses are hex; IPv4 is one little-endian u32,
  IPv6 is four little-endian u32 words (byte-swap within each word). See
  `decodeProcIP` in `ports.go`.
- hwmon temps are millidegrees; some boards report 0-RPM fans (filtered).

## Development commands

```sh
# build / check (from repo root)
gofmt -w . && go vet ./...
GOOS=linux GOARCH=amd64 go build -o /tmp/argusmon-linux ./cmd/argusmon  # cross-compile check
node --check internal/webui/static/app.js                                # JS syntax

# local run (Linux)
go run ./cmd/argusmon

# Docker test loop
docker compose up -d --build          # base
docker compose -f docker-compose.yml -f docker-compose.gpu.yml up -d --build
docker logs argusmon                  # gpu detect line is the GPU diagnostic
```

## Testing caveats (this repo was developed on Windows + Docker Desktop)

- The dev machine is Windows/MSYS; the runtime target is Linux. Always
  cross-compile or build in Docker to validate Linux paths.
- Docker Desktop runs containers in a Linux VM: host networking means
  `localhost:8081` is NOT reachable from Windows. Verify endpoints with a
  sidecar: `docker run --rm --network host curlimages/curl:latest -s
  http://127.0.0.1:8081/api/snapshot`.
- The Docker Desktop VM has no hwmon sensors and no GPUs, and its root is
  overlayfs — empty sensor/GPU panels and zero disk I/O there are expected,
  not bugs.
- `docker compose build` failures can be easy to miss in piped output; check
  exit status or re-run `docker compose build` standalone when behavior
  looks stale.
- Frontend changes need `docker compose up -d --build` (UI is embedded via
  go:embed) plus a browser hard-refresh.

## Conventions

- Commit messages: `area: short description` (e.g. `webui: ...`, `gpu: ...`,
  `disk: ...`).
- No external dependencies beyond `golang.org/x/sys` (statfs only); keep the
  frontend dependency-free.
- Backend changes to `Snapshot` must be mirrored in `app.js` renderers.
