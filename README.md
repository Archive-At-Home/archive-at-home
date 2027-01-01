# Archive-at-Home Node

Archive-at-Home 分布式 E-Hentai / ExHentai 归档解析平台的**志愿工作节点（Go）**。

- **官方网站 & 部署文档**：https://archive-at-home.org/docs/guide/node
- **官方 API 入口**：https://api.archive-at-home.org （[在线 API 文档](https://archive-at-home.org/docs/api/server)）
- **官方频道**：[@ArchiveAtHome](https://t.me/ArchiveAtHome) ｜ **账号中心 Bot**：[@ArchiveAtHome_Loginbot](https://t.me/ArchiveAtHome_Loginbot) ｜ **归档 Bot**：[@ArchiveAtHome_bot](https://t.me/ArchiveAtHome_bot)

## 容器镜像地址

提供 **Docker Hub** 与 **GHCR** 双镜像源（均支持 `linux/amd64` + `linux/arm64`，免登录直接拉取）：

```bash
# Docker Hub（爱快 / NAS 面板可直接搜 archive-at-home-node）
docker pull 1235789gzy1/archive-at-home-node:latest

# GitHub Container Registry (GHCR)
docker pull ghcr.io/archive-at-home/archive-at-home/node:latest
```

## 快速部署

1. 联系平台管理员（或发送邮件至 `support@archive-at-home.org`）获取 `node.id` 与 `node.signature`。
2. 支持 **单目录挂载 `/data`（首次启动自动生成 `config.yaml` 模板）**、**纯环境变量（`AAH_*` + `AAH_EHENTAI_PROXY` 专用代理）** 以及 [GitHub Releases](https://github.com/Archive-At-Home/archive-at-home/releases) 各平台预编译二进制。
3. 完整配置项、代理设置与环境变量对照表见 **[node/README.md](./node/README.md)**。

> **说明**：旧版 Go + Redis + PostgreSQL 自建参考后端已独立归档至 [Archive-At-Home/archive-at-home-server-go](https://github.com/Archive-At-Home/archive-at-home-server-go)，本仓库现专注维护志愿工作节点（`node/`）。
