# ADR-0001: 采用 Go 纯静态单二进制与 DDD 六边形架构加薄宿主插头

**Status**: Accepted (2026-12-07)

`agent-hud` 需要同时适配短进程管道型宿主（Claude Code、Antigravity CLI，300ms 防抖）、进程内同步渲染型宿主（Pi）与 MCP 结构化树型宿主（Codex CLI），并内置交互式 TUI 配置器。决定采用 `CGO_ENABLED=0` 的 Go 单文件静态二进制作为唯一核心，按 DDD 六边形端口适配器（`cmd/agent-hud` 组合根手工构造函数注入 + `internal/{domain,port,app,adapter}`）组织代码，仅对要求进程内脚本的宿主（如 Pi）配极薄协议桥接垫片。

被否方案：
- **纯 TypeScript 单栈**：强依赖用户环境安装高版本 Node.js（>=22），在 300ms 短进程路径存在 ~60ms VM 冷启动开销，对纯 Rust 宿主用户不友好。
- **Rust 单二进制内核**：短进程性能与 Go 同处毫秒级无体感差异，但全屏引导表单与实时预览画布组合成本及 6 平台交叉构建成本高于 Go `Bubble Tea + Huh v2`。
- **扁平包结构或引入反射 DI 容器**：扁平结构缺乏领域层零 IO 物理边界保护；反射型 DI 容器增加冷启动开销，在 <15 个核心组件规模下手工构造函数注入最直观可测。
