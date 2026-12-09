# ISSUE-0057 — 提供 CLI / MCP 能力供 AI 调用（凭据不出应用），并回答「进程内 AI 模块能否读到会话密码」

> **编号**：0057　**状态**：🟡 进行中（待实机验收）　**严重程度**：🟠 中（新功能诉求 + 安全边界前置问题）
> **发现日期**：2026-12-09　**相关任务**：AI 集成 / MCP / CLI / 安全边界

## 问题描述

用户诉求（原话）：

> 我希望 vshell 能提供 cli 或者 mcp 的能力供 AI 调用，这样 AI 可以完全不接触到密钥信息。如果把 AI 能力维护在 vshell 的一个功能模块，ai 是不是有可能读取 vshell 的所在会话的密码。

两层含义：

1. **功能诉求**：暴露 CLI 或 MCP（Model Context Protocol）接口，让 AI agent（Claude 等）能调用 vshell 的能力（列出连接、远程 exec、SFTP 等），凭据解析完全留在 vshell 内部，AI 侧任何输入输出都不出现密码 / 私钥。
2. **安全设计问题**：若把 AI 能力做成 vshell 应用内的功能模块（进程内 AI 助手面板），AI 是否可能读到 vshell 中保存的会话（连接）密码？

## 复现步骤（诉求场景）

1. 用户在 vshell 中保存了若干连接（含密码 / 私钥认证）。
2. 用户希望对 AI 说「帮我看下 server-a 上 /var/log 的最新日志」。
3. 现状：AI 要么拿不到任何入口（全仓无 CLI / MCP 入口），要么用户只能把密码交给 AI / 让 AI 直接连（密钥信息进入 AI 上下文）。

## 期望行为

- vshell 提供独立于 GUI 的调用面（CLI 子命令或 MCP server）。
- AI 工具面**零凭据**：工具参数只需连接名 / id，凭据由 vshell 内部解密使用；所有工具的返回 schema 不含任何凭据字段。
- 明确回答安全设计问题，并作为后续任何 AI 功能（无论进程内还是进程外）的边界约束。

## 实际行为（现状核实）

- 全仓无 MCP / CLI 入口：`main.go` 无子命令分发，纯 GUI 应用。
- 密码 / 私钥 / 口令 AES-256-GCM 加密入库（`internal/crypto/crypto.go`），但密钥文件 `~/{UserConfigDir}/vshell/.enc_key`（0600）与 DB 同用户同盘可读——加密防落盘被扫，**不防同用户进程 / 进程内代码**。
- **`GetPassword(id)` 已是绑定方法**（`internal/app/app.go:379`，另有 393/402 的私钥 / 口令解密读取）——运行中的应用可在无任何用户确认下取明文凭据，前端当前就具备此能力。

### 对安全设计问题的回答：**可能**，分三层

1. **工具面即攻击面**。LLM 不直接读进程内存，它读到的一切都来自工具返回值。进程内 AI 模块若与 AppService 同信任域（默认如此），`GetPassword` 这类凭据方法就是「已存在、可被调用」的工具——哪怕不显式注册给 AI，只要存在透传任意服务方法的通用工具，来自远端不可信文本（文件内容、终端输出）的**提示注入**就可能诱导模型调用它。
2. **间接泄露**。即便凭据工具被隔离，其他工具也可能把秘密带进模型上下文：终端会话的输入输出（用户手输的 sudo 密码）、读文件工具读到 `~/.ssh`、命令输出里的 token 等。且模型上下文会发送给模型服务商 API——这是「AI 完全不接触密钥」诉求的另一半（不只在传输面，也在上下文面）。
3. **存储边界帮不上忙**。`.enc_key` + DB 同用户可读，进程内代码（包括 AI 模块背后的 tool executor）本来就在信任域内；加密只解决落盘静止态。

结论：**in-process AI 模块无法靠「在 vshell 里」这一事实获得任何隔离**；要守住「AI 读不到密码」，唯一可靠做法是把 AI 的能力面收敛为**显式工具白名单，且凭据获取方法物理上不进入该白名单**。

## 影响范围

- 新增：GUI 内置 MCP 服务（设置开关 + 本地监听端点，unix socket / localhost + token）、AI 工具注册层（独立包 + 窄接口）。
- 后续项：CLI headless 模式（MCP 之后，复用同一工具层，本轮不实现）。
- 约束后续所有 AI 相关功能的安全设计（进程内 AI 助手面板若做，同样受本条边界约束）。

## 相关文件 / 符号

- `internal/app/app.go:379` — `GetPassword(id)`，已暴露的明文密码读取入口（AI 工具面必须排除）
- `internal/app/app.go:393,402` — 私钥 / 口令解密读取（同上）
- `internal/crypto/crypto.go` — AES-256-GCM 实现；`.enc_key` 落盘策略（防落盘不防进程）
- `internal/db/migrations.go` — `connections` 表凭据存储
- `internal/ssh/client.go` — `Manager`（MCP 工具的 exec 能力将复用其连接 / 会话机制）
- `main.go` — CLI 子命令挂载点

## 建议方案

1. **形态选型（2026-12-09 用户决策）**：**GUI 内置监听，唯一形态**——不做独立进程 stdio server，不做 stdio 桥；CLI（headless 模式）**排在 MCP 之后实现，本轮不交付**（面向人直接用 / 脚本化 / 非 MCP 客户端，复用同一工具层）。设置加「AI 接入（MCP）」开关（默认关闭），开启后 app 在本地起 MCP 服务端点：unix socket（socket 目录 0700、文件 0600）或 localhost 端口 + token 鉴权，客户端按 URL + token 配置（ZCode / Claude Code 均支持 URL 型 MCP）。与 GUI 共享运行态：用户已连的服务器 AI 立即可用（暖连接池），AI 触发的传输进 GUI 传输面板。代价：监听面须自行设防（token + 权限收紧），信任故事比 stdio 弱一档；**AI 能做什么仍由工具白名单决定，与进程形态无关**。
2. **工具白名单零凭据**：首批工具建议 `list_connections` / `exec`（按连接名路由，vshell 内部解密认证）/ `sftp_ls` / `sftp_read` / `sftp_write`；返回 schema 不含任何凭据字段；`GetPassword`、私钥解密等方法**永不**进入 AI 工具面。
3. **包级隔离约束（落实为编译边界）**：MCP handler 独立包，仅依赖窄接口（按连接名 list / exec / sftp；凭据解析藏在接口实现内部）——handler 包物理上 import 不到 `crypto` 与 `GetPassword` / 私钥解密等凭据读取。未来任何进程内 AI 模块（如 AI 助手面板）继承同一约束 + 默认关闭、用户逐工具授权。
4. **剩余风险如实告知用户**：`exec` / `sftp_read` 的**输出**仍可能含远端机器上的敏感内容（`cat .env`、`env` 等）——这是委派的本质，等同人用终端，属用户授权行为；vshell 的承诺边界应是「**vshell 存储的凭据不会通过任何工具面返回给 AI**」，而非「AI 永远看不到任何秘密」。

### 场景验证（2026-12-09）：Forgejo 三容器栈部署（PolarData/forgejo kit）

以真实部署 kit（podman + forgejo + postgres + runner 三容器，自带 compose/README）校验建议工具面是否够用——**结论：够用**。流程逐节映射：装 podman/socket/linger/防火墙、`compose up -d`、健康检查、§9.4 镜像 save/load 兜底（大文件 sftp 走现有传输进度）全部落在 `exec` + `sftp_write` 内。暴露的设计输入：

- **两个人工交互点及 headless 出路**：①网页安装向导 → 预置 app.ini（`INSTALL_LOCK`）+ `forgejo admin user create --admin`，或 v1 保留向导给用户点；②网页拿 runner uuid/token → `forgejo-runner register` flag 式非交互注册 + admin API 取 registration token（确切端点/路径以所用版本文档为准）。
- **exec 需可配超时 + 长任务姿势**：首次拉镜像数分钟级；同步阻塞到超时是最差体验，须支持后台化（`systemd-run --user`）+ 轮询。
- **sudo 约束**：AI 无法交互输 sudo 密码，也不该 `sudo -S` 喂 stdin（密码进命令上下文即破零凭据承诺）——给 AI 的连接应约定为 root 或 NOPASSWD 账号，写进工具文档。
- **远端新生秘密的卫生习惯**：DB 密码 / runner token 等「生成即重定向落盘 + chmod 600」，不读回对话上下文。

## 解决记录

<!-- 约定：一个问题可能经多轮调整才最终收敛。单轮问题填下面三项即可；
     多轮的按「第 N 轮」追加，每轮记：反馈原话 → 根因/处理（文件级）→ 校验 → 遗留。
     范例见 0010 / 0012，约定见 README「解决记录约定」。 -->

### 第 1 轮（artifacts f834add）

- 反馈 / 触发：形态决策（GUI 内置监听唯一形态，stdio / 桥 / CLI 均不做；包级隔离约束保留）后用户拍板「现在执行实现」。
- 处理：
  - `internal/mcp/`（新增包）— 零依赖（仅标准库）MCP 服务：
    - `types.go` — 窄接口 `Host`（ListConnections / Exec / ListDir / ReadFile / WriteFile）+ 零凭据 DTO（ConnectionInfo 恰六字段）；包注释钉死「永不 import crypto / db」的物理隔离约束。
    - `server.go` — streamable HTTP + JSON-RPC（MCP 2025-06-18）：单端点 POST-only（其余 405 + Allow），Bearer 常量时比较鉴权（未配置 token 即 fail-closed），Origin 仅放行 loopback（DNS rebinding 防护），Content-Type 校验（415），单条 + 批量消息同形返回，通知 202 空体，initialize 版本协商（已知版本回显否则用最新）+ instructions 使用约束，ping，请求体 10 MiB 上限。
    - `tools.go` — 白名单五工具 schema 与调度；远端失败按 MCP 语义作 `isError` 工具结果（非传输错误）；exec 超时默认 30s 上限 600s、输出截断 256 KiB；sftp_read 上限 1 MiB；instructions 写入三条卫生约定（sudo 约束 / 长任务后台化轮询 / 秘密生成即落盘）。
  - `internal/app/mcp.go`（新增）— 适配与生命周期：`mcpHost` 实现窄接口（resolveConnection 按 id → 唯一名，歧义报错引导用 id；exec 走 EnsureClient 重拨自愈路径，GUI 未开终端的连接也可用；超时杀会话通道解锁 goroutine；非零退出码作正常结果返回）；`MCPGetConfig / MCPSetConfig / MCPRegenerateToken` 绑定；监听 127.0.0.1:3773（1024-65535 可配），开关切换 / 端口变更即时起停；令牌 32B base64url 首启生成、轮换经 `SetToken` 热生效。
  - `internal/db/` — `app_settings` 键值表迁移 + `GetSetting / SetSetting`。
  - `internal/app/app.go` — ServiceStartup 末尾 `mcpInit`（绑定失败仅记日志不阻断启动）、ServiceShutdown 先停监听再关库。
  - `frontend/` — SettingsModal 新增「AI 接入」tab（开关 + 运行状态灯、端口、端点 + 复制、令牌掩码显示 + 复制 + 重新生成 Popconfirm、安全 / 工具提示 NAlert、错误行内展示）；locales 中英各 12 键；wails bindings 重生成。
  - `internal/mcp/server_test.go` — 10 例：鉴权（缺 / 错 token → 401 + WWW-Authenticate）、GET 405、Origin 内外、Content-Type 415、initialize 协商、tools/list 五工具 + inputSchema 属性名零凭据结构断言（按字段名查，auth_type 枚举值合法）、五工具调度往返、host 错误 → isError、缺参 / 未知工具 / 未知方法 / 解析错误、通知 202、批量数组、令牌轮换热生效。
- 校验：`go build ./...` / `go vet ./...` 0 错、`go test ./...` 4 包全过、`pnpm typecheck` 0 错、`pnpm build` 成功。
- 验收：待实机——①设置开 MCP：状态灯「运行中」；②AI 客户端配 `http://127.0.0.1:3773/mcp` + Bearer 令牌连通，出现五工具；③list_connections 不含任何凭据字段；④对未在 GUI 开终端的连接 exec 成功；⑤关开关端点即不可达；⑥重新生成令牌后旧令牌 401。
- 遗留：CLI headless 模式（排在 MCP 之后，复用同一工具层）；监听端口被占等启动失败仅日志可见（设置页 Running=false 但无原因），下一轮可把失败原因带进 MCPGetConfig。

### 第 2 轮（2026-12-09，artifacts 930b28e）

- 反馈 / 触发：实机反馈「token 应该也加在 endpoint 上一次性复制，不然 AI 怎么知道如何使用这个 token」（附设置页截图，MCP 服务开关后状态灯「运行中」——验收①顺带通过）。
- 根因：端点与令牌分两行各自复制，用户拿到两个碎片还得自行知道客户端配置的拼装格式（`mcpServers` + headers.Authorization）才能接入 AI 客户端——把协议格式知识留给了人，属交互缺口。
- 处理：`SettingsModal.vue` 新增「客户端配置」块——URL 与 Bearer 令牌预填的完整 JSON（`{"mcpServers":{"vshell":{"type":"http","url":…,"headers":{"Authorization":"Bearer …"}}}}`，ZCode / Claude Code / Cursor 同形），pre 块所见即所复制，primary「复制配置」一键拷贝直贴客户端；copyText 三态收敛为单实现；locales 中英各 +2 键。
- 校验：`pnpm typecheck` 0 错、`pnpm build` 成功（改动仅前端）。
- 验收：待实机——「复制配置」后粘贴到 ZCode / Claude Code 的 MCP 设置即可连通（配合第 1 轮验收②-⑥）。
