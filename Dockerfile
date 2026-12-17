FROM --platform=$BUILDPLATFORM node:22.23.1-alpine AS frontend
WORKDIR /app/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY frontend/ ./
COPY api/ ../api/
RUN npm run build

FROM golang:1.27.1-alpine AS backend
ARG TARGETARCH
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
RUN --mount=type=cache,id=go-build-alpine-${TARGETARCH},target=/root/.cache/go-build \
    stamp=github.com/IvanPopov200/Constellarr/backend/internal/operations && \
    CGO_ENABLED=1 go build -tags nosqlite -trimpath -ldflags="-s -w -X $stamp.Version=$VERSION -X $stamp.Commit=$COMMIT -X $stamp.BuildDate=$BUILD_DATE -X $stamp.Install=$INSTALL" -o /constellarr ./cmd/constellarr && \
    CGO_ENABLED=1 go build -tags nosqlite -trimpath -ldflags="-s -w" -o /constellarr-migrate ./cmd/constellarr-migrate

FROM golang:1.27.1-bookworm AS native-backend
ARG TARGETARCH
RUN --mount=type=bind,source=scripts/install-lapse.sh,target=/tmp/install-lapse.sh \
    sh /tmp/install-lapse.sh /out/subtitle-tools/bin
WORKDIR /app/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
COPY --from=frontend /app/frontend/dist ./internal/web/dist
ARG VERSION=dev
ARG COMMIT
ARG BUILD_DATE
RUN --mount=type=cache,id=go-build-bookworm-${TARGETARCH},target=/root/.cache/go-build \
    stamp=github.com/IvanPopov200/Constellarr/backend/internal/operations && \
    CGO_ENABLED=1 go build -tags nosqlite -trimpath -ldflags="-s -w -X $stamp.Version=$VERSION -X $stamp.Commit=$COMMIT -X $stamp.BuildDate=$BUILD_DATE -X $stamp.Install=native" -o /out/bin/constellarr ./cmd/constellarr && \
    CGO_ENABLED=1 go build -tags nosqlite -trimpath -ldflags="-s -w" -o /out/bin/constellarr-migrate ./cmd/constellarr-migrate
COPY packaging/linux/ /out/
ARG OMDB_PROXY_URL
RUN echo "$VERSION" > /out/VERSION && echo "$TARGETARCH" > /out/ARCH && \
    sed -i "s|^Environment=OMDB_PROXY_URL=.*|Environment=OMDB_PROXY_URL=$OMDB_PROXY_URL|" /out/constellarr.service

# The native Linux release archive: docker buildx build --target native --output type=local,dest=out .
FROM scratch AS native
COPY --from=native-backend /out/ /
COPY requirements-subtitles.txt THIRD_PARTY_NOTICES.md /
COPY third_party/licenses /third_party/licenses
COPY third_party/source-manifest.json third_party/collect_sources.py /third_party/

FROM alpine:3.24 AS runtime
ARG TARGETARCH
RUN --mount=type=bind,source=scripts/install-lapse.sh,target=/tmp/install-lapse.sh \
    sh /tmp/install-lapse.sh /opt/subtitle-tools/bin
COPY requirements-subtitles.txt /tmp/requirements-subtitles.txt
RUN apk add --no-cache ca-certificates libstdc++ par2cmdline=1.1.1-r0 ffmpeg python3 py3-numpy py3-pip && \
    apk add --no-cache --virtual .subtitle-build build-base python3-dev && \
    python3 -m venv --system-site-packages /opt/subtitle-tools && \
    /opt/subtitle-tools/bin/pip install --no-cache-dir -r /tmp/requirements-subtitles.txt && \
    apk del .subtitle-build py3-pip && \
    addgroup -g 1000 -S constellarr && adduser -u 1000 -S -G constellarr constellarr && \
    mkdir -p /config /data && chown constellarr:constellarr /config /data && chmod 700 /config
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
