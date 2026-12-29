FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /v2archive ./cmd/v2archive

FROM alpine:3.23
RUN addgroup -S -g 10001 archive && adduser -S -D -H -u 10001 -G archive archive \
    && mkdir /data && chown archive:archive /data
COPY --from=build /v2archive /usr/local/bin/v2archive
ENV LISTEN_ADDR=:8080 DB_PATH=/data/v2archive.db
USER archive
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/v2archive"]
