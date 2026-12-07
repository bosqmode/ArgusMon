# ---- build ----
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/argusmon ./cmd/argusmon

# ---- run ----
# NOTE: glibc-based on purpose. When NVIDIA GPUs are passed through
# (docker-compose.gpu.yml), the toolkit injects the host's nvidia-smi and
# NVML libraries, which are dynamically linked against glibc and will NOT
# run on a musl/Alpine runtime (exec fails with ENOENT: missing ELF loader).
FROM debian:bookworm-slim
RUN apt-get update \
	&& apt-get install -y --no-install-recommends ca-certificates \
	&& rm -rf /var/lib/apt/lists/*
COPY --from=build /out/argusmon /usr/local/bin/argusmon
EXPOSE 8081
ENTRYPOINT ["argusmon"]
