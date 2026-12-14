# syntax=docker/dockerfile:1
#
# Shrinkfin: Go backend + embedded React UI + jellyfin-ffmpeg (Intel QSV/VAAPI).
# linux/amd64 only: every conversion runs on an Intel iGPU (Quick Sync).
# From another machine: docker buildx build --platform linux/amd64 ...

ARG VERSION=dev

# Frontend
FROM --platform=$BUILDPLATFORM node:24-trixie-slim AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# Backend
FROM --platform=$BUILDPLATFORM golang:1.27-trixie AS go
ARG VERSION
WORKDIR /src
# Standard library only, so there are no modules to pre-download. If
# dependencies are added, copy go.mod/go.sum and run `go mod download` here
# first so that layer is cached separately from source changes.
COPY . .
COPY --from=web /src/web/dist ./web/dist
# Cross-compiled on the build machine (fast on Apple Silicon too).
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -trimpath -ldflags "-s -w -X shrinkfin/internal/server.Version=${VERSION}" -o /out/shrinkfin .

# Runtime
FROM debian:trixie-slim
ARG TARGETARCH
RUN if [ "$TARGETARCH" != "amd64" ]; then \
      echo "Shrinkfin needs linux/amd64 with an Intel iGPU; build with --platform linux/amd64" >&2; exit 1; \
    fi

# jellyfin-ffmpeg ships ffmpeg/ffprobe/vainfo plus all user-mode Intel media
# drivers (iHD VAAPI driver, Quick Sync runtime) in /usr/lib/jellyfin-ffmpeg.
RUN set -eux; \
    apt-get update; \
    apt-get install -y --no-install-recommends ca-certificates curl gnupg tzdata; \
    mkdir -p /etc/apt/keyrings; \
    curl -fsSL https://repo.jellyfin.org/jellyfin_team.gpg.key | gpg --dearmor -o /etc/apt/keyrings/jellyfin.gpg; \
    printf 'Types: deb\nURIs: https://repo.jellyfin.org/debian\nSuites: trixie\nComponents: main\nArchitectures: %s\nSigned-By: /etc/apt/keyrings/jellyfin.gpg\n' \
      "$(dpkg --print-architecture)" > /etc/apt/sources.list.d/jellyfin.sources; \
    apt-get update; \
    apt-get install -y --no-install-recommends jellyfin-ffmpeg8; \
    apt-get purge -y gnupg; apt-get autoremove -y; \
    rm -rf /var/lib/apt/lists/*

# Intel OpenCL runtime for GPU tone-mapping (tonemap_opencl). Gen9-Gen11 GPUs
# such as the UHD 630 (Coffee Lake) need Intel's "legacy1" compute runtime;
# current releases dropped them. Same versions as the official Jellyfin image.
ARG IGC_LEGACY=1.0.17537.24
ARG NEO_LEGACY=24.35.30872.36
ARG GMMLIB_LEGACY=22.5.0
RUN set -eux; \
    mkdir /tmp/ocl && cd /tmp/ocl; \
    curl -fsSLO "https://github.com/intel/intel-graphics-compiler/releases/download/igc-${IGC_LEGACY}/intel-igc-core_${IGC_LEGACY}_amd64.deb"; \
    curl -fsSLO "https://github.com/intel/intel-graphics-compiler/releases/download/igc-${IGC_LEGACY}/intel-igc-opencl_${IGC_LEGACY}_amd64.deb"; \
    curl -fsSLO "https://github.com/intel/compute-runtime/releases/download/${NEO_LEGACY}/intel-opencl-icd-legacy1_${NEO_LEGACY}_amd64.deb"; \
    curl -fsSLO "https://github.com/intel/compute-runtime/releases/download/${NEO_LEGACY}/libigdgmm12_${GMMLIB_LEGACY}_amd64.deb"; \
    apt-get update; \
    apt-get install -y --no-install-recommends ./*.deb; \
    cd / && rm -rf /tmp/ocl /var/lib/apt/lists/*

COPY --from=go /out/shrinkfin /app/shrinkfin

ENV OUTPUT_DIR=/app/data \
    PORT=8080 \
    FFMPEG_PATH=/usr/lib/jellyfin-ffmpeg/ffmpeg \
    FFPROBE_PATH=/usr/lib/jellyfin-ffmpeg/ffprobe

WORKDIR /app

VOLUME ["/app/data"]

EXPOSE 8080

HEALTHCHECK --interval=60s --timeout=10s --start-period=20s \
  CMD curl -fsS "http://127.0.0.1:${PORT}/api/meta" >/dev/null || exit 1

ENTRYPOINT ["/app/shrinkfin"]
