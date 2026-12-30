# ADR-0016: 单用户本地威胁模型与存储层 Fail-Closed 边界

**Status**: Accepted (2026-12-30)

*本 ADR 增补 [ADR-0004](0004-companion-ipc-daemon-and-pi-async-bridge.md)（Daemon IPC）、[ADR-0013](0013-cross-platform-managed-path-and-silent-self-update.md)（现行托管 PATH、静默更新与可恢复卸载契约，继承并取代历史 [ADR-0012](0012-agent-native-headless-lifecycle-and-recoverable-uninstall.md)）及 [ADR-0015](0015-cobra-cli-fast-path-and-unified-presenter.md)（Cobra CLI 与统一 Presenter），为后续全部存储、IPC 与生命周期需求及独立审查设定明确的威胁模型上限与复杂度红线。*

## 背景

`agent-hud` 是运行在单用户本机环境（终端状态栏与编辑器宿主进程）的轻量本地 CLI 工具。在 `2026-12-29-02-cobra-cli-and-human-output` 的前置审查中，需求曾从服务层真值保真逐步外溢为针对同 UID 实时对抗文件系统 TOCTOU、跨平台底层句柄固定、增量三检查点符号链接自动恢复与多目标跨版本卸载事务的全面重写，导致单次 spec + plan 在 `deb7726` 膨胀至 ~918 KB，历经 61 轮审查后仍在新增状态机之间持续再生组合边界缺陷（6 Majors / 7 Minors）。与此同时，现有 `paths`/`settings`/`uninstall`/`daemon` 层代码已超过 18,000 行。继续在应用层堆叠对抗式文件系统状态机既不能改变单用户本机环境的真实安全边界，又会带来指数级维护成本与回归风险。

## 决策

1. **确立单用户本地威胁模型（In-Scope vs Out-of-Scope）**：
   - **防御范围内（In-Scope）**：
     - 普通用户的常规多终端/多宿主并发（并发配置写入、并发启动/关停 daemon、常规文件锁协调）；
     - 进程异常中断、升级交换中断或磁盘 I/O 失败后的保守防破坏（原子替换、损坏或语义不一致日志拒继续、存在歧义的备份不自动覆盖）；
     - 配置、状态与词典文件损坏或异常超大导致的内存放大、静默截断或误判缺失（对称读写容量边界与关键状态错误透传）；
     - 跨 `XDG_CACHE_HOME` / 共享 runtime 目录 / 显式 `AGENT_HUD_SOCKET` 串连，以及普通用户切换宿主配置目录（如 `PI_CODING_AGENT_DIR`、`CODEX_HOME`）时的第三方宿主配置与备份归属保护。
   - **明确不在防御范围内（Out-of-Scope）**：
     - **同 UID（或已具备当前用户目录写权限）的实时恶意对抗攻击**，包括但不限于：在微秒级窗口内对用户配置/缓存/二进制目录进行符号链接或硬链接调包、向已知配置/状态路径塞入 FIFO/命名管道诱导阻塞、并发篡改锁目录或伪造进程状态。若攻击者已具备同 UID 写权限，可直接改写用户 shell 配置或替换可执行文件，应用层 TOCTOU 状态机无法构筑有效信任边界。

2. **确立规范性的 Fail-Closed 边界（区分只读降级与破坏性操作）**：
   - **区分操作类型**：只读 HUD 展示、可重建缓存及非关键诊断允许按既有契约降级；涉及持久化覆盖、资产归属判定、宿主配置恢复、删除授权、更新提交及关停成功判定的操作，在关键状态无法验证（不可读、损坏、超限、归属不匹配、多备份歧义或关停刷盘未确认）时，**规范要求一律拒绝执行或拒报成功（fail-closed）**，保留既有资产并输出脱敏、可执行的手动恢复指引。
   - **区分规范要求与历史现状**：上述条款为架构目标规范，而非宣称当前仓库所有历史代码已 100% 满足；已知历史偏差（如 `paths/paths.go` 对超龄 `LockUnknown` 通用锁的回收分支、`settings/{codex,pi}_settings.go` 对损坏旧备份的读取吞错、以及 `paths/uninstall_cleaner.go` 卸载日志缺少语义一致性校验）纳入后续轻量收敛项逐步对齐，绝不以“已有代码现状”反向放宽规范，也不虚报已完全覆盖。
   - **冻结既有架构安全下限**：本 ADR **不撤销、不削弱** [ADR-0013](0013-cross-platform-managed-path-and-silent-self-update.md) 已批准并落地的全部安全与恢复契约，包括既有锁序（含 `L1a → L1b → publishLock → pathSharedLock`）、`os.Root` 目录固定、符号链接删除前身份复验、发布恢复事务、卸载日志、受保护备份及按实例验证的关停收据契约。“禁止新增复杂度”不得作为削弱已有保护的理由。

3. **明确裁撤的重型基础设施与后续轻量加固准入标准**：
   - **禁止引入的高复杂度重型技术方案**：
     - 手写跨平台内核私有句柄与文件身份校验原语（如 `PinnedDir`/`PinnedSubdir`/`FileIdentity`、Windows 五参数 `openChildRelativeNoFollowWindows` 封装及其底层 `NtCreateFile` 调用 / `FILE_ID_INFO`）；若未来确有目录防穿越需求，继续优先使用 Go 标准库 `os.Root`（Go 1.24+），禁止手写 OS 私有 syscall 封装；
     - 在既有 [ADR-0013](0013-cross-platform-managed-path-and-silent-self-update.md) 锁序之上再叠加的增量三检查点符号链接自动回滚状态机、跨 11 个 cache 组件的引用计数 root-pin（`ReceiptRootPin`）、解析系统工具/伪文件（macOS `netstat`、Linux `/proc/net/unix`）或 16-byte nonce 自连探测；
     - 多目标跨崩溃自动补偿事务与历史兼容矩阵（如 `dep-watch`、`.cleanup-meta.json`、`pi-package.tx.json`、`LegacyResumeJournalSaver` 及老版本 `--resume` 多阶段重入补偿状态机），以及专门针对恶意同 UID 实时文件替换的对抗测试体系。
   - **准入标准与真实缺陷例外**：后续存储/IPC 改动须优先满足**直接对应普通用户可触发的真实问题**、**不新增持久化事务状态文件或嵌套锁层级**、**变更局部且可独立单测**（必要时允许在既有记录 JSON 内追加向后兼容归属字段，或在既有锁层级内调整锁保护范围）。独立审查（含 AI/人工评审）须以本 ADR 的威胁模型为准绳：不再将 Out-of-Scope 的同 UID 恶意对抗假设列为阻断项；但若当前代码实证存在无需恶意攻击者即可触发的数据损坏、误删、备份串用、错误关停或恢复失败，仍允许在本 ADR 轻量约束下立项修复——核心验收底线为：**普通用户切换配置目录、并发启动、升级中断、磁盘故障和恢复卸载时，仍须保证不误覆盖、不误删除、不误恢复、不虚报成功。**

## 被否方案

- **从 `deb7726` 原样恢复 5 大存储 TOCTOU 与崩溃恢复工作流并继续逐轮修补 `R61-M01`~`M06`**：61 轮审查已证明多状态机叠加会持续再生新的交互边界缺陷，且在单用户本地威胁模型下投入产出比极低。
- **彻底冻结存储与 IPC 层的任何改进，或一刀切放弃非对抗性数据完整性修复**：会遗留无界读取/写入失衡、跨缓存目录串连与旧版关停死锁、周期刷盘超时破坏可信收据、多目标宿主备份串用、Pi 目录交换崩溃歧义与卸载报告偏差等普通用户即可触发的真实缺陷；这些项已按轻量原则收敛至 [2026-12-30-01-deferred-storage-toctou-and-crash-recovery-hardening.md](../roadmaps/2026-12-30-01-deferred-storage-toctou-and-crash-recovery-hardening.md)。
