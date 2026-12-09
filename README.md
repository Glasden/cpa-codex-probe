# cpa-codex-probe

CLIProxyAPI (CPA) 插件：一键向 CPA 凭证库中的全部（或选定）Codex 凭证并发发送同一条消息，实时流式展示并对比各账号回复，辅助通过知识库测试或模型目录比对识别被灰测到未发布模型的账号。

## 功能亮点

- **零额外容器**：纯 Go `c-shared` `.so` 插件，直接通过 CPA Host ABI (`host.auth.list` / `host.auth.get` / `host.auth.models`) 读取 Codex 凭证与模型目录。
- **完全隔离**：直接经出口代理（默认复用 `http://127.0.0.1:17890`）调用各凭证的 `https://chatgpt.com/backend-api/codex/responses`，**严格绑定单个账号**，绝不触发 failover、不走 `cpa-key-billing` 计费、不污染 CPA 使用量统计或触发凭证冷却。
- **模型与思考强度选择**：
  - 自动汇总 CPA 实时模型目录与上游扫描模型，同时支持自由输入任意未发布/灰测模型 slug。
  - 支持 `default` / `none` / `minimal` / `low` / `medium` / `high` / `xhigh` / `max` / `ultra` 思考强度切换，并自动展示思考摘要（Reasoning Summary）与思考 token 消耗。
- **灰测差异高亮**：
  - 实时流式展示各账号状态与正文，支持关键词高亮/筛选、双列/单列切换、单账号重测、失败批量重测、导出 Markdown/JSON。
  - 自动捕获并比对上游返回的 `actual_model` 与 `x-models-etag`，发现差异分桶时自动提示。
  - 内置「上游模型目录扫描」标签页，可一键并行拉取各账号 `/backend-api/codex/models`，橙色高亮仅部分账号可见的模型。

## 构建与部署

```bash
chmod +x build.sh deploy.sh
./build.sh
./deploy.sh
```

> 默认构建与安装脚本面向 `linux/arm64`（`golang:1.22-bookworm`，与 CPA 容器 glibc 2.36 兼容）；`amd64` 机器按需移除 `build.sh` 中的 `GOARM64` / `CGO_CFLAGS` 并调整 `deploy.sh` 中的架构目录即可。出口代理地址可在 CPA 插件配置或面板「设置」中修改 `proxy_url`（留空则直连）。

管理面板路径：`/v0/resource/plugins/cpa-codex-probe/ui`（在 CPAMP / CPAMC 侧边栏自动显示为 **Codex Probe**）。

## 致谢

- 感谢 **[LINUX DO](https://linux.do)** 社区——秉持「真诚、友善、团结、专业，共建你我引以为荣之社区」的理念，让技术分享与交流互助成为日常，也是本项目诞生与开源的初衷。
- 感谢 **[CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI)** 提供灵活的插件机制与 Host ABI 支持。

## 开源协议

本项目基于 [MIT License](./LICENSE) 开源。
