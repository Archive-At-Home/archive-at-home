# Changelog / 更新日志

## v0.8.5 (2027-01-02)
- **Cookie 全格式容错自动提取**：重写 `ehentai.cookie` 与远程热更新 Cookie 的解析器（`ExtractAuthCookies`），自动从完整浏览器 Cookie（含 `cf_clearance`、`star`、`hath_perks`、`sk` 等无关字段）、带 `Cookie:` 前缀、多行粘贴、Cookie-Editor JSON 数组、Netscape `cookies.txt` 制表符格式中精准提取 `ipb_member_id`、`ipb_pass_hash`（及可选 `igneous`），不再因无关字段或换行导致解析失败，同时自动过滤过期/冗余字段与 `igneous=mystery`。

## v0.8.4 (2027-01-02)
- **新增轻量 `/s/` 单页元数据代查（`SAMPLE_QUERY`）**：与现有 `GDATA_QUERY` 同构，支持主控/官方 Bot 在中转站受地区限制时通过在线节点 WebSocket 代抓公开 `/s/` 页面 HTML（仅拉取约 4 KB 文本、回传约 200 B JSON，**绝不下载或上传任何图片**，不消耗节点 Cookie 或 GP，自动继承 `ehentai.proxy` 配置）。
- **状态上报扩展**：`NODE_STATUS` 新增 `supports_sample_query` 能力标识，方便主控自动发现并多节点容灾轮询。

## v0.8.3 (2027-01-02)
- **新增账户绑定免密远程控节点模式**：`remote_control.require_signature: false`（或留空 `secret`）时，允许节点绑定账户在官网账户中心免密热更新节点参数；同时完整保留 HMAC 零信任签名模式。
- **状态上报扩展**：`NODE_STATUS` 新增 `remote_control_require_signature` 字段。

## v0.8.2 (2027-01-02)
- **新增 E-Hentai 专用代理支持**：支持 `ehentai.proxy` / `AAH_EHENTAI_PROXY`（支持 `http://`、`https://`、`socks5://`、`socks5h://`），仅作用于 E-Hentai/ExHentai 及 `gdata` 请求，不影响主控 WebSocket 连接，且日志自动脱敏代理凭据。

## v0.8.1 (2027-01-01)
- **无配置文件兜底与纯环境变量启动**：首次启动若未检测到 `config.yaml`，自动生成模板 `/data/config.yaml` 并优雅等待（不再崩溃重启循环），支持纯 `AAH_*` 环境变量启动，适配爱快 / NAS / Docker 环境。

## v0.8.0 (2027-01-01)
- **多架构双镜像发布**：GitHub Actions 同步构建并推送 `linux/amd64` + `linux/arm64` 至 GHCR 与 Docker Hub。
- **新增远程参数热更新 & `GDATA_QUERY` 故障转移**：支持官网远程暂停、仅免费档、GP 意愿/上限与 Cookie 热更新，以及无 Cookie 公共 `gdata` 元数据代查。
