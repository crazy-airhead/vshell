# ISSUE-0016 — SSH Agent 认证选项可用但后端未实现

> **编号**：0016　**状态**：🔴 未处理　**严重程度**：⚠️ 一般（功能不可用）
> **发现日期**：2026-11-11　**相关任务**：连接管理 / SSH 认证

## 问题描述

连接表单把 SSH Agent 作为正式认证方式提供，用户可以保存该配置，但连接时后端固定返回“not yet implemented”。

## 复现步骤

1. 新建连接，认证方式选择「SSH Agent」。
2. 保存并双击该连接。
3. 连接失败，错误为 `ssh agent auth not yet implemented`。

## 期望行为

在 macOS、Windows、Linux 支持系统 SSH Agent，能列出/使用 agent 中的密钥；或者在该能力完成前隐藏/禁用选项并明确标注，不允许保存必然失败的配置。

## 实际行为

`AuthAgent` 同时存在于模型和前端下拉选项中，但 `buildSSHConfig` 的对应分支只返回未实现错误。

## 影响范围

依赖 agent 转发、硬件密钥或不愿把私钥复制进应用数据库的用户。

## 相关文件 / 符号

- `frontend/src/components/sidebar/ConnectionFormModal.vue:60-65` — 正式展示 Agent 选项。
- `internal/models/connection.go:7-12` — 定义 `AuthAgent`。
- `internal/ssh/client.go:235-237` — 后端未实现。

## 建议方案

短期先移除或禁用选项；正式实现时通过平台 agent socket / pageant 等适配层创建 `ssh.AuthMethod`，处理 agent 不可用、无密钥和签名失败，并补跨平台集成测试。

## 验收标准

- 不再出现“可保存但必然无法连接”的认证配置。
- 若正式支持，agent 中有/无密钥及服务未运行三种场景均有明确结果。

## 解决记录

- 待修复。
