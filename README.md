# Archive-at-Home

分布式 E-Hentai / ExHentai 归档链接解析系统，采用中控调度层 + 志愿者工作节点架构。

- **官方网站 & 文档**：https://archive-at-home.org
- **官方 API 入口**：https://api.archive-at-home.org （[在线 API 文档](https://archive-at-home.org/docs/api/server)）
- **官方频道**：[@ArchiveAtHome](https://t.me/ArchiveAtHome) ｜ **账号中心 Bot**：[@ArchiveAtHome_Loginbot](https://t.me/ArchiveAtHome_Loginbot) ｜ **归档 Bot**：[@ArchiveAtHome_bot](https://t.me/ArchiveAtHome_bot)

## 目录结构

- [`node/`](./node) — **志愿工作节点（主力维护）**：轻量 Go 节点程序，支持 ED25519 鉴权、SQLite 统计、本地 Dashboard、零信任远程调参与多架构容器部署。
- [`server/`](./server) — **自建 Go 参考后端**：基于 Go + Redis + PostgreSQL 的开源参考实现（官方线上环境已全面迁移至 Cloudflare Serverless 边缘架构，与本仓库 `node/` 100% 协议兼容）。

## 快速部署工作节点（Node）

提供 **Docker Hub** 与 **GHCR** 双镜像源（均支持 `linux/amd64` + `linux/arm64`，免登录直接拉取）：

```bash
# Docker Hub（可在 NAS / 面板直接搜索 archive-at-home-node）
docker pull 1235789gzy1/archive-at-home-node:latest

# GitHub Container Registry (GHCR)
docker pull ghcr.io/archive-at-home/archive-at-home/node:latest
```

也可从 [GitHub Releases](https://github.com/Archive-At-Home/archive-at-home/releases) 下载各平台预编译二进制。完整配置与部署说明见 **[node/README.md](./node/README.md)**。

## 快速调用 API

```bash
curl -X POST https://api.archive-at-home.org/api/v1/parse \
  -H "Authorization: Bearer sk-xxxxxxxxxxxx" \
  -H "X-Client: bot/my-app" \
  -H "Content-Type: application/json" \
  -d '{"gallery_id":"3858751","gallery_key":"d3de60e849"}'
```

完整接口与第三方 Bot 接入指南请查看 [官网文档](https://archive-at-home.org/docs/guide/overview)，自建 Go 后端说明见 **[server/README.md](./server/README.md)**。
