# syntax=docker/dockerfile:1

# ---- 构建阶段 ----
FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=v1.0.6
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath \
      -ldflags "-s -w \
        -X github.com/mangenotwork/search/pkg/version.Version=${VERSION} \
        -X github.com/mangenotwork/search/pkg/version.Commit=${COMMIT} \
        -X github.com/mangenotwork/search/pkg/version.Date=${BUILD_DATE}" \
      -o /out/searchd ./cmd/searchd

# ---- 运行阶段 ----
FROM alpine:3.19
# 数据目录统一放在 /opt/searchd/data（挂载点），配置放在 /etc/searchd
RUN addgroup -S searchd && adduser -S -G searchd searchd \
 && mkdir -p /opt/searchd/data /etc/searchd \
 && chown -R searchd:searchd /opt/searchd /etc/searchd
COPY --from=build /out/searchd /usr/local/bin/searchd
COPY config.docker.yaml /etc/searchd/config.yaml
USER searchd
WORKDIR /opt/searchd
VOLUME ["/opt/searchd/data"]
EXPOSE 18888
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
  CMD wget -q -O- http://127.0.0.1:18888/healthz || exit 1
ENTRYPOINT ["/usr/local/bin/searchd"]
CMD ["-config", "/etc/searchd/config.yaml"]
