# syntax=docker/dockerfile:1
#
# WP Bot Assistant Relay 生产镜像。
#
# 构建（在仓库根目录执行）：
#   docker build -f deploy/Dockerfile -t wpbot-relay:1.0.0 .
#
# 设计取舍：
#   - 纯 Go 依赖（modernc.org/sqlite），CGO_ENABLED=0，可静态链接；
#   - 多阶段构建，运行镜像只含二进制、CA 证书与时区数据；
#   - 以非 root 用户运行，数据卷由管理员创建并授权；
#   - 不把任何密钥、.env 或数据库文件写入镜像。

FROM golang:1.26-alpine AS build

WORKDIR /src

# 先复制依赖清单，利用层缓存；go.sum 未变化时不重复下载模块。
COPY relay/go.mod relay/go.sum ./
RUN go mod download

COPY relay/ ./

ARG VERSION=0.0.0-dev
ARG COMMIT=
ARG BUILD_TIME=

RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.buildTime=${BUILD_TIME}" \
    -o /out/wpbot-relay ./cmd/wpbot-relay

FROM alpine:3.22

# ca-certificates：访问 HTTPS WordPress 站点与模型端点；
# tzdata：站点时区展示（仓库内不依赖本地时区文件）。
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S wpbot \
    && adduser -S -G wpbot -h /data wpbot

COPY --from=build /out/wpbot-relay /usr/local/bin/wpbot-relay

# 默认按生产环境启动；反向代理负责对外 TLS（见 docs/deployment.md）。
ENV APP_ENV=prod \
    LOG_FORMAT=json \
    HTTP_LISTEN_ADDR=0.0.0.0:8080 \
    DATABASE_PATH=/data/wpbot.db

VOLUME ["/data"]
EXPOSE 8080

USER wpbot
WORKDIR /data

# 使用二进制自带的 healthcheck 子命令，镜像不安装 curl。
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD ["/usr/local/bin/wpbot-relay", "healthcheck"]

ENTRYPOINT ["/usr/local/bin/wpbot-relay"]
# up = 首次生成密钥文件 + 迁移 + 启动服务，首次安装会自动开启 /setup 向导。
CMD ["up"]
