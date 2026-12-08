FROM --platform=$BUILDPLATFORM node:22.23.1-alpine AS frontend
WORKDIR /app/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend/ ./
COPY api/ ../api/
RUN npm run build

FROM golang:1.27.1-alpine AS backend
RUN apk add --no-cache build-base
WORKDIR /app/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
COPY --from=frontend /app/frontend/dist ./internal/web/dist
ARG VERSION=dev
ARG COMMIT
ARG BUILD_DATE
ARG INSTALL
RUN stamp=github.com/IvanPopov200/Constellarr/backend/internal/operations && \
    CGO_ENABLED=1 go build -trimpath -ldflags="-s -w -X $stamp.Version=$VERSION -X $stamp.Commit=$COMMIT -X $stamp.BuildDate=$BUILD_DATE -X $stamp.Install=$INSTALL" -o /constellarr ./cmd/constellarr && \
    CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o /constellarr-migrate ./cmd/constellarr-migrate

FROM --platform=$BUILDPLATFORM alpine:3.24 AS worker-base
RUN apk add --no-cache ca-certificates curl && \
    curl -fsSL --retry 3 https://codeload.github.com/Prowlarr/Prowlarr/tar.gz/b0b5774bf3bd594d0fb2dcd151495b5d034920ef -o /prowlarr-source.tar.gz && \
    echo "85807a55f7a618486e9e06403823b572ac50fb69d580bdc5e916ff1cee2b2e88  /prowlarr-source.tar.gz" | sha256sum -c -

FROM worker-base AS tracker-worker
ARG TARGETARCH
RUN case "${TARGETARCH:-$(apk --print-arch)}" in \
      amd64|x86_64) arch=x64; digest=7d00d1949deed6394d2aef6cb7f9e8f4a8fd4e78012b88a773e82917fd62387f ;; \
      arm64|aarch64) arch=arm64; digest=39b4c106ea0540204954f1f61570635b17c151009de679ef76a4ee1e718d3aec ;; \
      *) exit 1 ;; \
    esac && \
    curl -fsSL --retry 3 "https://github.com/Prowlarr/Prowlarr/releases/download/v3.1.0.5799/Prowlarr.master.3.1.0.5799.linux-musl-core-${arch}.tar.gz" -o /tmp/worker.tar.gz && \
    echo "$digest  /tmp/worker.tar.gz" | sha256sum -c - && \
    mkdir -p /worker && tar xzf /tmp/worker.tar.gz --strip-components=1 -C /worker

FROM golang:1.27.1-bookworm AS native-backend
WORKDIR /app/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
COPY --from=frontend /app/frontend/dist ./internal/web/dist
ARG VERSION=dev
ARG COMMIT
ARG BUILD_DATE
RUN stamp=github.com/IvanPopov200/Constellarr/backend/internal/operations && \
    CGO_ENABLED=1 go build -trimpath -ldflags="-s -w -X $stamp.Version=$VERSION -X $stamp.Commit=$COMMIT -X $stamp.BuildDate=$BUILD_DATE -X $stamp.Install=native" -o /out/bin/constellarr ./cmd/constellarr && \
    CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o /out/bin/constellarr-migrate ./cmd/constellarr-migrate
COPY packaging/linux/ /out/
ARG TARGETARCH
ARG OMDB_PROXY_URL
RUN echo "$VERSION" > /out/VERSION && echo "$TARGETARCH" > /out/ARCH && \
    sed -i "s|^Environment=OMDB_PROXY_URL=.*|Environment=OMDB_PROXY_URL=$OMDB_PROXY_URL|" /out/constellarr.service

FROM worker-base AS native-worker
ARG TARGETARCH
RUN case "${TARGETARCH:-$(apk --print-arch)}" in \
      amd64|x86_64) arch=x64; digest=e9c66fd3d2c5e94ca51e2495eb9e99ee16004dc396cac4e74905d1408fe31767 ;; \
      arm64|aarch64) arch=arm64; digest=1e74262cf955ee60b8091d100a109d66402e5786ede5f3b68fa77347d562174a ;; \
      *) exit 1 ;; \
    esac && \
    curl -fsSL --retry 3 "https://github.com/Prowlarr/Prowlarr/releases/download/v3.1.0.5799/Prowlarr.master.3.1.0.5799.linux-core-${arch}.tar.gz" -o /tmp/native-worker.tar.gz && \
    echo "$digest  /tmp/native-worker.tar.gz" | sha256sum -c - && \
    mkdir -p /native-worker && tar xzf /tmp/native-worker.tar.gz --strip-components=1 -C /native-worker

# The native Linux release archive: docker buildx build --target native --output type=local,dest=out .
FROM scratch AS native
COPY --from=native-backend /out/ /
COPY --from=native-worker /native-worker /tracker-worker
COPY --from=worker-base /prowlarr-source.tar.gz /third_party/prowlarr-source.tar.gz
COPY requirements-subtitles.txt THIRD_PARTY_NOTICES.md /
COPY third_party/licenses /third_party/licenses
COPY third_party/source-manifest.json third_party/collect_sources.py /third_party/

FROM alpine:3.24 AS runtime
COPY requirements-subtitles.txt /tmp/requirements-subtitles.txt
RUN apk add --no-cache ca-certificates libstdc++ icu-libs openssl par2cmdline=1.1.1-r0 ffmpeg python3 py3-numpy py3-pip && \
    apk add --no-cache --virtual .subtitle-build build-base python3-dev && \
    python3 -m venv --system-site-packages /opt/subtitle-tools && \
    /opt/subtitle-tools/bin/pip install --no-cache-dir -r /tmp/requirements-subtitles.txt && \
    apk del .subtitle-build py3-pip && \
    addgroup -g 1000 -S constellarr && adduser -u 1000 -S -G constellarr constellarr && \
    mkdir -p /config /data && chown constellarr:constellarr /config /data && chmod 700 /config
COPY --from=tracker-worker /worker /opt/tracker-worker
COPY --from=tracker-worker /prowlarr-source.tar.gz /usr/share/constellarr/third_party/prowlarr-source.tar.gz
COPY --from=backend /constellarr /constellarr-migrate /usr/local/bin/
COPY THIRD_PARTY_NOTICES.md /usr/share/constellarr/THIRD_PARTY_NOTICES.md
COPY third_party/licenses /usr/share/constellarr/third_party/licenses
COPY third_party/source-manifest.json third_party/collect_sources.py /usr/share/constellarr/third_party/
USER constellarr
ARG OMDB_PROXY_URL
ENV OMDB_PROXY_URL=${OMDB_PROXY_URL}
ENV DOWNLOAD_DIR=/data
ENV DATABASE_PATH=/config/constellarr.db
ENV HTTP_ADDR=:8080
ENV PATH="/opt/subtitle-tools/bin:${PATH}"
EXPOSE 8080 51413/tcp 51413/udp 51414/tcp 51414/udp
ENTRYPOINT ["constellarr"]
