FROM golang:1.27.1-alpine AS build
ARG TARGETARCH
RUN apk add --no-cache build-base
WORKDIR /app/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY tests/e2e/fixture ./fixture
RUN --mount=type=cache,id=go-build-fixture-${TARGETARCH},target=/root/.cache/go-build \
    go build -tags nosqlite -o /fixture ./fixture

FROM alpine:3.24
RUN apk add --no-cache ffmpeg
COPY --from=build /fixture /usr/local/bin/fixture
ENTRYPOINT ["fixture"]
