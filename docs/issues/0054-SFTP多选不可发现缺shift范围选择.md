# ISSUE-0054 — SFTP 多选不可发现：Ctrl/⌘ 点选已实现但无任何提示，缺 shift 范围选

> **编号**：0054　**状态**：🟡 进行中（待实机验收）　**严重程度**：🟡 低（交互可发现性）
> **发现日期**：2026-11-26　**相关任务**：SFTP / 交互 / 多选

## 问题描述

用户反馈「不知道多文件选择」。勘查结论：**Ctrl/⌘+点击切换多选其实早已实现**（`toggleRemoteSelect` / `toggleLocalSelect`，`SFTPPanel.vue`），但没有任何可发现性支持——界面无提示、无选中计数、无全选/清空快捷键，文档只在 guide 里提了一句；且缺少文件管理器标配的 **Shift 范围选**。属于「有但没人知道 + 缺半边」。

## 复现步骤

1. 打开 SFTP 面板，按住 ⌘/Ctrl 点击多个文件——实际可以多选，但界面无任何反馈表明这是多选模式。
2. 按 Shift 点击——无范围选行为。
3. 选中多个文件后无处看到「已选几项」，也无 Cmd+A 全选、Esc 清空。

## 期望行为

- Shift+点击：从上次点击锚点到当前行按当前排序可见顺序整体选中（Finder 语义，替换选择）。
- Ctrl/⌘+点击：逐个切换（保持既有）。
- Cmd/Ctrl+A：全选当前侧可见文件；Esc：清空选择。
- 选中数 >0 时路径栏出现「已选 N 项」chip，点击 chip 清空选择。

## 实际行为

- 只有 Ctrl/⌘ toggle；shift/A/Esc/计数均无。

## 影响范围

- 远端 + 本地两侧；下载/上传/删除/拖拽传输（`getSelectedPaths`）天然受益于更大选择集。

## 相关文件 / 符号

- `frontend/src/components/sftp/SFTPPanel.vue` — `remoteAnchorIndex` / `localAnchorIndex`（锚点=最近一次非 shift 点击在可见排序中的索引）、`toggleRemoteSelect`/`toggleLocalSelect` 加 shift 分支、`selectAllRemote`/`selectAllLocal`、列表容器 `tabindex=0` + `onRemoteListKeydown`/`onLocalListKeydown`（Cmd/Ctrl+A preventDefault、Esc）、`.select-count` chip、容器空白点击清空选择。

## 建议方案（最终采用）

shift 范围按 `sortedRemoteFiles`/`localFiles`（当前排序）计算，锚点在普通点击与 Ctrl/⌘ 点击时都更新；范围选为替换语义（Finder 式）。chip 放路径栏尾部，样式用 `--selection` 底色。

## 解决记录

### 第 1 轮（artifacts 52f1a8c）

- 反馈 / 触发：用户原始反馈「不知道多文件选择」；勘查（纯代码层）认为 Ctrl/⌘ 点选已实现、只是缺可发现性。
- 处理：shift 范围选 / Cmd+A / Esc / 选中数 chip / 容器空白点击清空（见「相关文件 / 符号」）。
- 校验：`pnpm typecheck` 0 错、`pnpm build` 成功。
- 遗留：未实机验收；「Ctrl/⌘ 已支持」未经运行时验证。

### 第 2 轮（artifacts c3573ea）

- 反馈 / 触发：实机反馈「多选还是有问题，选择不了多个」。
- 根因：行点击的真实路径是拖拽体系——`useDragTransfer` pointerdown 在 overlay 上 `setPointerCapture`，pointerup 时**重新派发合成 click**（`new MouseEvent('click', ...)`），合成事件不带 ctrlKey/metaKey/shiftKey，选择函数收到的修饰键恒为 false。即多选自上线起从未在运行时真正生效过，第 1 轮「已支持」是只读代码未实机的误判。
- 处理：`useDragTransfer.ts` pointerdown 记录修饰键、合成 click 全量转发（ctrl/meta/shift/alt）；SFTPPanel 四个点击 handler 对修饰键点击绕过 400ms 双击检测并清候选——⌘+同行快速两击是干净的 toggle on/off，不再误触双击开编辑器/进目录。
- 校验：`go build/vet/test` 全过、`pnpm typecheck` 0 错、`pnpm build` 成功。
- 验收：待实机——①⌘(mac)/Ctrl(win·linux)+点击逐个多选；②Shift 范围选；③⌘+同行快速两击 toggle on/off；④多选后右键下载/删除按选择集执行。注意 macOS 上 Ctrl+点击是右键菜单（系统语义），多选一律用 ⌘。
