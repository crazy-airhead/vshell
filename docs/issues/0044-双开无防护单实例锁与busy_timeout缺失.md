# ISSUE-0044 — 双开无防护:无单实例锁,SQLite 未设 busy_timeout

> **编号**：0044　**状态**：🟢 已修复（busy_timeout 保留；单实例锁经用户决策回退，多开按设计允许）　**严重程度**：💡 体验
> **发现日期**：2026-11-19　**相关任务**：应用生命周期 / 数据库

## 问题描述

应用允许同时启动多个实例。两个实例共用同一个 SQLite 库与同一批连接配置,呈现两个"一模一样的 vShell 窗口":状态各自一份内存(一边连了、另一边不知道),写入竞争时偶发 `SQLITE_BUSY` 报错,还极易让用户(和排查者)分不清自己在操作哪个窗口——ISSUE-0042 的排查即被"旧安装版 + dev 实例双开"带偏过。SQLite 本身支持多进程(WAL 已开),双开不至损坏数据;缺的是应用层的单实例约束与写竞争等待。

## 复现步骤

1. 安装版 `/Applications/vshell.app` 运行中,再执行 `wails3 dev`(或再双击一次 App)。
2. 出现两个同名 vShell 窗口,数据源相同、SSH 状态互不可见。

## 期望行为

第二个实例启动即被拦截,弹出"已在运行"提示后退出;数据库 DSN 带 `busy_timeout`,偶发写竞争时排队等待而非立刻报错。

## 实际行为

无任何拦截,双开静默成功;`db.go` DSN 只有 WAL 与 foreign_keys,无 `busy_timeout`。

## 影响范围

应用启动、数据库写入(保存连接/任务等)在双开或高频写场景下的稳健性。

## 相关文件 / 符号

- `main.go` — 无单实例检查
- `internal/db/db.go:39` — DSN 缺 `busy_timeout`

## 建议方案

① 新增 `internal/applock`:对 `<UserConfigDir>/vshell/vshell.lock` 取 `LOCK_EX|LOCK_NB` 文件锁(unix 用 `syscall.Flock`,Windows 用 `LockFileEx`,均为 stdlib,零新依赖;进程退出由 OS 自动释放,崩溃也安全),抢锁失败弹原生提示后退出;② DSN 追加 `_pragma=busy_timeout(5000)`。

## 解决记录

- 第一轮(发现于 ISSUE-0042 排查;用户追问「sqlite 不知道多开么?」后修正认知:双开对 SQLite 基本无害,登记动机是窗口歧义与写竞争兜底):
  - 处理:新增 `internal/applock/applock.go`(+`applock_unix.go` / `applock_windows.go` / `applock_test.go`),`main.go` 启动即抢锁,失败弹原生提示并退出;`internal/db/db.go` — DSN 追加 `_pragma=busy_timeout(5000)`。
  - 校验:`go build ./...` / `go vet ./...` 0 错;`go test ./internal/applock` 新增用例(二次抢锁须 errAlreadyRunning、释放后可重抢)通过;全量 `go test ./...` 绿。
  - 验收:待实机——运行中再次启动 vShell,应弹"已在运行"且不出现第二个窗口。
- 第二轮(2026-11-21,取回落地:第一轮修复曾滞留 stash 未进工作区,本轮定向取回):
  - 处理:`internal/applock/` 四文件自 stash 未跟踪区整取;`main.go` / `internal/db/db.go` 0044 两处按 stash 原样重放(整文件 checkout 会回退 wails 3.1.0 升级等后续改动,故手工重放)。另把锁路径改为可注入 var,测试用 `t.TempDir()` 封闭——真机有 vShell 运行时真实锁被占,原测试必挂(本次即被运行中的 dev 实例触发,守卫已实战生效)。
  - 提交:vshell-artifacts `51c3e97`(0044)与 `7f66413`(DEV 构建状态栏标识,同源于 stash,一并取回)。
  - 校验:`go build ./...` / `go vet ./...` 0 错;`go test ./internal/applock` 通过;`pnpm typecheck` 0 错。stash 复核 0 独有内容后删除。
  - 验收:仍待实机——运行中再次启动 vShell,应弹"已在运行"且不出现第二个窗口。
- 第三轮(2026-11-28,方案回退:用户决策多开):
  - 反馈:「现在 vshell 不能多进程启动了？这个限制不对。」——单实例约束本身不被接受,多实例按设计允许。
  - 处理:`internal/applock/` 四文件整体删除;`main.go` 摘除抢锁 / "已在运行"提示 / defer release。SQLite 侧 `WAL + busy_timeout(5000)` 写竞争兜底**保留**,多实例共用同一 `vshell.db` 由 SQLite 写串行化兜底;锁文件 `<UserConfigDir>/vshell/vshell.lock` 可能残留在磁盘,无危害。
  - 校验:`go build ./...` / `go vet ./...` 0 错;`go test ./internal/...` 全过。
  - 提交:vshell-artifacts `78fb222`。
  - 验收:实机——双开 vShell 两窗口共存、各自可连服务器;同时保存数据不报 SQLITE_BUSY。
  - 遗留(如实):两个窗口的内存态(在线状态、传输列表)互不可见属预期行为;跨窗口同时改同一条连接/密钥,后写覆盖先写,无合并——使用时需自行避免。
