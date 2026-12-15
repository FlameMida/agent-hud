# ADR-0007: 根包单源内嵌 Pi 扩展包与跨平台分段校验离线升级

**Status**: Accepted (2026-12-13)

*本 ADR 增补 [ADR-0001](0001-go-hexagonal-core-with-host-shims.md)（单二进制分发）与 [ADR-0004](0004-companion-ipc-daemon-and-pi-async-bridge.md)（Pi 薄桥接包），保留既有 `CGO_ENABLED=0` 静态编译、六边形单向依赖与零外部 TS 依赖约束。*

当用户以独立预编译二进制（如 `~/.local/share/agent-hud/bin/agent-hud`）运行 `setup` 或 `wire --host pi` 时，本地不存在源码仓库目录，旧实现回落写入 `"npm:agent-hud"` 触发 `npm install` HTTP 404 失败。决定：

1. **在仓库根新增纯资产包 `pi_embed.go`（`package agenthud`）单源内嵌 Pi 扩展**：使用逐文件显式 `//go:embed` 直接打包 `package.json`、`adapters/pi/{index,extension,client,state,binary}.ts` 与 `skills/agent-hud/SKILL.md`（零复制副本），经 `inbound/cli` 公共装配注入 `JSONSettingsStore`，并增设根包架构测试限定该文件仅含资产声明与 `embed`/`io/fs` 依赖（遵守 Go `//go:embed` 禁 `..` 路径与 `internal/arch_test.go` 边界）。
2. **彻底移除 `"npm:agent-hud"` 回落并支持跨平台分段校验升级**：包源优先级固定为 `opts.PackageDir` / `AGENT_HUD_PACKAGE_DIR` > 本地源码仓库（同时核验 `binaryPath` 与 `os.Executable()`）> `<DataDir>/pi-package/`；释放时持 `pi-package.lock` 先写入 `.stage-<id>` 与逐文件 SHA-256 `.manifest.json`，校验后经 `pi-package.prev` 可恢复切换（Windows 目录被占用时保留原目录报错，绝不留下半写入目录）；同步迁移遗留 `npm:agent-hud*` 并保护用户对象过滤字段及显式 `git:` 来源。

被否方案：
- **强制发布并依赖 npmjs 上的 `agent-hud` 包**：仍依赖外网与 npm registry，离线环境必败且与单二进制免运行时依赖初衷冲突。
- **在 `internal/` 下拷贝第二份 TS 源码供 `//go:embed`**：易产生双份源码漂移，增加维护与发布出错风险。
