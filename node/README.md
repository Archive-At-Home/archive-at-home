# Archive-at-Home Node

Archive-at-Home 分布式归档解析系统的志愿工作节点（Go 编写，低内存占用，内置本地 SQLite 统计与 Web Dashboard）。

## 容器镜像地址

提供以下两个官方镜像源（均支持 `linux/amd64` 与 `linux/arm64`，免登录直接拉取）：

| 镜像源 | 镜像地址 | 说明 |
| --- | --- | --- |
| **Docker Hub** | `1235789gzy1/archive-at-home-node:latest` | 通用 / NAS 面板搜索 `archive-at-home-node` |
| **GHCR** | `ghcr.io/archive-at-home/archive-at-home/node:latest` | GitHub 官方源（同步发布 `:0.8.0` 等版本标签） |

## 快速开始

### 1. 获取节点凭证

联系平台管理员（或发送邮件至 `support@archive-at-home.org`）获取 `node.id` 与 `node.signature`（ED25519 Base64 签名，节点无需持有私钥）。

### 2. 创建配置文件 `config.yaml`

参考 [`config.yaml.example`](./config.yaml.example)：

```yaml
server:
  url: "wss://api.archive-at-home.org/ws"

node:
  id: "node-001"
  signature: "base64-signature"

ehentai:
  cookie: "ipb_member_id=...; ipb_pass_hash=...; igneous=..."
  max_gp_cost: -1            # 每日 GP 上限：-1=不限，0=仅使用免费配额（不耗 GP）
  proxy: ""                  # 可选：仅用于访问 E-Hentai 的代理（http/https/socks5/socks5h），留空直连

task:
  gp_cost_willingness: 3     # GP 消耗意愿（1-5），越高越优先分配 GP 任务

database:
  path: "/data/db.db"        # 二进制运行可改为 ./data/db.db

dashboard:
  enabled: true
  address: ":8090"

# 可选：启用节点主网页远程调参（零信任 HMAC-SHA256，仅节点主本人持有 secret）
remote_control:
  enabled: false
  secret: ""
```

### 3. 启动与升级

#### 方式一：Docker / 爱快 / NAS（推荐）

支持三种零门槛配置方式（按需任选其一）：

1. **单目录挂载（爱快 / 群晖 / 飞牛最推荐）**：只需将宿主机任意目录映射到容器 **`/data`**。首次启动若未检测到配置文件，会自动生成 **`/data/config.yaml`** 模板并静默等待（不崩溃重启），编辑填入凭证保存后 10 秒内自动上线！
2. **单文件 / 独立配置目录挂载**：将宿主机 `config.yaml` 映射到 **`/config.yaml`**（或目录映射到 **`/config`**）。
3. **纯环境变量（免配置文件）**：挂载 `/data` 持久化数据库，直接在容器面板填入 `AAH_NODE_ID`、`AAH_NODE_SIGNATURE`、`AAH_EHENTAI_COOKIE`（可选 `AAH_EHENTAI_PROXY`、`AAH_MAX_GP_COST=0`、`AAH_GP_WILLINGNESS=3`）。

使用 Docker Compose（参考 [`docker-compose.yml`](./docker-compose.yml)）：

```bash
# 启动
docker compose up -d

# 拉取最新镜像升级
docker compose pull && docker compose up -d
```

#### 方式二：二进制部署

从 [GitHub Releases](https://github.com/Archive-At-Home/archive-at-home/releases) 下载对应平台压缩包（Linux / Windows / macOS），解压后同目录放置 `config.yaml` 运行即可：

```bash
./archive-at-home-node          # Linux / macOS
archive-at-home-node.exe        # Windows
```

## 关键说明

- **本地监控面板**：启用 `dashboard` 后访问 `http://localhost:8090` 查看连接状态、任务/GP 统计与手动重连。
- **仅免费模式**：将 `ehentai.max_gp_cost` 设为 `0`，节点仅处理免费配额任务，不消耗 GP。
- **远程调参**：开启 `remote_control` 并配置至少 8 位 `secret` 后，可在官网 [账户中心](https://archive-at-home.org/account) 远程暂停/恢复、切换仅免费模式或热更新 Cookie（由节点本地验签，中控无法代签）。
- **WebSocket 协议**：使用 `X-Auth-Token: <NodeID>:<Signature>` 鉴权，处理 `TASK_ASSIGNMENT`、`CONFIG_UPDATE`、`GDATA_QUERY` 消息，回报 `TASK_RESULT` 与 `NODE_STATUS`。
