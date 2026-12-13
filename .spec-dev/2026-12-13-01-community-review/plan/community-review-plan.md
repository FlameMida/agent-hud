# 贡献入口与自动审查实施计划

对应 [设计](../spec/community-review-design.md)，工作分支为 `community-review`。本次改动只涉及 GitHub 协作流程。

- [x] 在默认分支提交前校验表单、标签、脱敏提示和 PR 模板。
- [x] 用模拟补丁与 GitHub API 响应测试新增行定位、覆盖范围、模型输出约束、重复发布与过期保护。
- [x] 配置独立的推理和发布作业。核对下载摘要、只读推理、工作流语法和最小权限。
- [x] 在公开仓库验证 Issue 入口、工作流注册与真实 PR 预览。保留维护者审查和原有 CI 设置。

## 验证记录

- 2026-12-13，GitHub 已识别 PR 模板，四个 Issue 表单的 GitHub Preview 均能渲染。未登录时新建入口要求先登录。官网五种语言的宿主申请链接均指向 `03-host.yml`。
- `actionlint`、Shell 语法检查、Issue 表单结构校验及 9 个 Python 测试通过。模拟 GitHub CLI 验证了新增评论、更新同一条评论和相同内容免写。
- [真实推理预览](https://github.com/FlameMida/agent-hud/actions/runs/49090758066)在 PR #1 上成功，未发布评论。该次补丁超过审查预算，仅验证部分覆盖。没有执行贡献者代码。
- [原 CI](https://github.com/FlameMida/agent-hud/actions/runs/49090750928) 另有快照测试时钟与标准库告警，未更改这些检查。

## Issue 分类与指派

- [x] 验证标签与默认负责人的可用性，覆盖表单、空白 Issue、已有指派及免写入场景。
- [x] 发布新建 Issue 工作流，在 GitHub Actions 中预览分流结果，确认不会创建测试 Issue。

2026-12-13，表单结构与实际标签校验通过，模拟 18 种分流场景。GitHub [只读预览](https://github.com/FlameMida/agent-hud/actions/runs/49093483785) 核对了真实标签和账号权限，输出 `enhancement, host-adapter → FlameMida`。没有创建公开测试 Issue。后续可在 Actions 的 Issue triage 中预览任意标题，或通过仓库变量 `ISSUE_ASSIGNEE` 更换默认负责人。
