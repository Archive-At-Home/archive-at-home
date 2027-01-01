# Archive-at-Home Server（Go 自建参考实现）

> **说明**：官方生产环境 `https://api.archive-at-home.org` 已迁移至 Cloudflare Workers + Durable Objects + D1 边缘架构。本目录保留 Go + Redis + PostgreSQL 开源后端，供私有部署与协议参考，与 `node/` 完全协议兼容。

## 快速部署

### Docker Compose

1. 编辑 [`docker-compose.yml`](./docker-compose.yml)，配置 `ADMIN_TOKEN`、`NODE_VERIFY_KEY`、`TELEGRAM_BOT_TOKEN` 等环境变量。
2. 启动与更新（镜像：`ghcr.io/archive-at-home/archive-at-home/server:latest`）：

```bash
docker compose up -d
# 更新
docker compose pull server && docker compose up -d
```

### 源码编译

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o archive-at-home-server ./cmd/server
```

## 核心接口速览

详细在线 OpenAPI 文档见 https://archive-at-home.org/docs/api/server。

| 接口 | 鉴权 | 说明 |
| --- | --- | --- |
| `POST /auth/register` / `POST /auth/login` | 无 | 邮箱注册 / 登录（需 `EMAIL_AUTH_ENABLED=true`） |
| `GET /auth/telegram/login` | 无 | Telegram Widget / Mini App 登录中转页 |
| `GET /api/v1/me` | `Bearer <api_key>` | 获取用户资料与 GP 令牌余额 |
| `GET /api/v1/me/balance` | `Bearer <api_key>` | 获取当前 GP 余额 |
| `POST /api/v1/me/reset-key` | `Bearer <api_key>` | 重置 API Key（旧 Key 立即失效） |
| `POST /api/v1/parse` | `Bearer <api_key>` | 解析画廊归档下载链接（支持 `X-Client` 请求头） |
| `GET /api/v1/admin/users/:id` | `Bearer <ADMIN_TOKEN>` | 管理员查询用户 |
| `PUT /api/v1/admin/users/:id/status` | `Bearer <ADMIN_TOKEN>` | 修改用户状态（`active` / `suspended` / `banned`） |
| `PUT /api/v1/admin/users/:id/level` | `Bearer <ADMIN_TOKEN>` | 修改用户配额等级 |
| `GET /ws` | `X-Auth-Token: <id>:<sig>` | 节点 WebSocket 接入（ED25519 验签） |

## 常用环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `SERVER_ADDR` | `:8080` | HTTP 监听地址 |
| `REDIS_ADDR` / `REDIS_PASSWORD` / `REDIS_DB` | `localhost:6379` | Redis 令牌桶与缓存配置 |
| `DB_HOST` / `DB_PORT` / `DB_USER` / `DB_PASSWORD` / `DB_NAME` | `localhost:5432` | PostgreSQL 配置 |
| `NODE_VERIFY_KEY` | — | 节点认证 ED25519 公钥（Base64） |
| `ADMIN_TOKEN` | — | 管理员接口 Bearer Token |
| `TELEGRAM_BOT_TOKEN` / `TELEGRAM_BOT_USERNAME` | — | Telegram 登录配置 |
| `CACHE_TTL` / `TASK_WAIT_TIMEOUT` | `168h` / `90s` | 私有缓存有效期与任务超时 |
| `TOKEN_RATE` / `TOKEN_MAX_CAPACITY` | `1` / `604800` | 标准档速率与 7 天容量上限 |
| `TOKEN_VIP_RATE` / `TOKEN_VIP_CAPACITY` | `5` / `3024000` | VIP 档速率与容量上限 |
| `EMAIL_AUTH_ENABLED` | `false` | 是否启用邮箱注册 / 登录 |
