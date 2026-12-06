FROM golang:1.27.1-alpine AS build
RUN apk add --no-cache build-base
WORKDIR /app/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY tests/e2e/fixture ./fixture
RUN go build -o /fixture ./fixture

FROM alpine:3.24
RUN apk add --no-cache ffmpeg
COPY --from=build /fixture /usr/local/bin/fixture
ENTRYPOINT ["fixture"]
