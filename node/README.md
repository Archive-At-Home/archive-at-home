# Archive-at-Home Node

Archive-at-Home 分布式归档解析系统的志愿工作节点（Go 编写，低内存占用，内置本地 SQLite 统计与 Web Dashboard）。

## 容器镜像地址

提供以下两个官方镜像源（均支持 `linux/amd64` 与 `linux/arm64`，免登录直接拉取）：

| 镜像源 | 镜像地址 | 说明 |
| --- | --- | --- |
| **Docker Hub** | `1235789gzy1/archive-at-home-node:latest` | 通用 / 爱快 / NAS 面板可搜 `archive-at-home-node` |
| **GHCR** | `ghcr.io/archive-at-home/archive-at-home/node:latest` | GitHub 官方源（同步发布 `:0.8.2` 等版本标签） |

## 快速开始

1. 联系平台管理员（或发邮件至 `support@archive-at-home.org`）获取 `node.id` 与 `node.signature`。
2. 任选以下方式启动：
   - **单目录挂载（爱快 / NAS 最推荐）**：将宿主机目录映射到容器 **`/data`**。首次启动自动生成 **`/data/config.yaml`** 模板并静默等待，填好凭证与代理保存后 **10 秒内自动上线**（数据库 `db.db` 同目录持久化）。
   - **单文件 / 独立目录挂载**：映射到 `/config.yaml` 或 `/config`，亦可通过 `CONFIG_PATH` 指定路径。
   - **纯环境变量（免配置文件）**：挂载 `/data` 并在容器环境变量填写 `AAH_NODE_ID`、`AAH_NODE_SIGNATURE`、`AAH_EHENTAI_COOKIE` 及可选代理/策略变量。
   - **二进制部署**：从 [GitHub Releases](https://github.com/Archive-At-Home/archive-at-home/releases) 下载对应平台版本，首次运行自动生成 `config.yaml`。

Docker Compose 启动与升级（参考 [`docker-compose.yml`](./docker-compose.yml)）：

```bash
docker compose up -d
# 升级到最新版本
docker compose pull && docker compose up -d
```

## 配置文件示例（`config.yaml`）

```yaml
server:
  url: "wss://api.archive-at-home.org/ws"

node:
  id: "node-001"
  signature: "base64-signature"

ehentai:
  cookie: "ipb_member_id=...; ipb_pass_hash=...; igneous=..."
  max_gp_cost: -1            # -1=不限，0=仅免费模式（不消耗 GP）
  proxy: ""                  # 可选：仅代理 EH 请求（http/https/socks5/socks5h），留空直连

task:
  gp_cost_willingness: 3     # GP 消耗意愿（1-5）

database:
  path: "/data/db.db"        # 二进制运行可改为 ./data/db.db

dashboard:
  enabled: true
  address: ":8090"

remote_control:
  enabled: false             # 官网 /account 远程热更新（留空 secret 即绑定账户免密模式）
  require_signature: false
  secret: ""
  allow_cookie_update: false
```

## 代理与环境变量完整对照表

> 同时设置 `AAH_NODE_ID`、`AAH_NODE_SIGNATURE`、`AAH_EHENTAI_COOKIE` 时自动进入纯环境变量模式；使用 YAML 时若 `ehentai.proxy` 留空，也会自动读取 `AAH_EHENTAI_PROXY`。

| 环境变量 | 对应 YAML 项 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `AAH_NODE_ID` | `node.id` | *必填* | 节点唯一 ID |
| `AAH_NODE_SIGNATURE` | `node.signature` | *必填* | ED25519 签名（Base64） |
| `AAH_EHENTAI_COOKIE` | `ehentai.cookie` | *必填* | E-Hentai / ExHentai Cookie |
| `AAH_EHENTAI_PROXY` | `ehentai.proxy` | 空（直连） | **仅用于解析 EH 与 `gdata`**（不影响中控 WS），支持 `http`/`https`/`socks5`/`socks5h`（可带 `user:pass@`） |
| `AAH_SERVER_URL` | `server.url` | `wss://api.archive-at-home.org/ws` | 中控 WebSocket 地址 |
| `AAH_MAX_GP_COST` | `ehentai.max_gp_cost` | `-1` | 每日 GP 上限；`0` 为仅免费模式 |
| `AAH_GP_WILLINGNESS` | `task.gp_cost_willingness` | `3` | GP 消耗意愿（`1`~`5`） |
| `AAH_DB_PATH` | `database.path` | `/data/db.db` | SQLite 数据库路径 |
| `AAH_DASHBOARD_ENABLED` | `dashboard.enabled` | `true` | 是否开启本地 Web 监控面板 |
| `AAH_DASHBOARD_ADDR` | `dashboard.address` | `:8090` | 本地监控面板监听地址 |
| `AAH_REMOTE_CONTROL_ENABLED` | `remote_control.enabled` | `false` | 是否开启官网 `/account` 远程热更新 |
| `AAH_REMOTE_CONTROL_REQUIRE_SIGNATURE` | `remote_control.require_signature` | 自动 | `false` 或留空 `secret` 为绑定账户免密模式；`true` 强制本地签名 |
| `AAH_REMOTE_CONTROL_SECRET` | `remote_control.secret` | 空 | 零信任签名模式密钥（至少 8 位，免密模式留空） |
| `AAH_REMOTE_CONTROL_ALLOW_COOKIE` | `remote_control.allow_cookie_update` | `false` | 是否允许网页端热更新 Cookie |
| `CONFIG_PATH` | `-config` 参数 | 自动查找 | 自定义 `config.yaml` 路径 |
