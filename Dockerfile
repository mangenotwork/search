# syntax=docker/dockerfile:1

FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=docker
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath \
      -ldflags "-s -w \
        -X github.com/mangenotwork/search/pkg/version.Version=${VERSION} \
        -X github.com/mangenotwork/search/pkg/version.Commit=${COMMIT} \
        -X github.com/mangenotwork/search/pkg/version.Date=${BUILD_DATE}" \
      -o /out/searchd ./cmd/searchd

FROM alpine:3.19
RUN addgroup -S searchd && adduser -S -G searchd searchd \
 && mkdir -p /data /etc/searchd && chown -R searchd:searchd /data /etc/searchd
COPY --from=build /out/searchd /usr/local/bin/searchd
COPY config.docker.yaml /etc/searchd/config.yaml
USER searchd
WORKDIR /etc/searchd
VOLUME ["/data"]
EXPOSE 18888
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
  CMD wget -q -O- http://127.0.0.1:18888/healthz || exit 1
ENTRYPOINT ["/usr/local/bin/searchd"]
CMD ["-config", "/etc/searchd/config.yaml"]
