# 控制台余额、凭证与登录可靠性实施计划

> **For agentic workers:** Use executing-plans / bounded parallel workers for the disjoint tasks below. Evidence and progress are recorded in `.tmp-reliability/progress.md`.

**Goal:** 修复已复现的余额访问/汇总、Sub2API 续期、登录与失败提示缺陷，并落地用户已同意的登录页设计。

**Architecture:** 沿用当前 Go 控制面、加密凭证存储和静态登录架构。所有管理凭证操作按账号协调，续期结果有界完成保存；余额逐账号比较后按币种汇总，部分覆盖保持明确。任务提示的已读状态归会话所有，与任务执行/未知状态独立。

**Tech Stack:** Go（`-tags sonic`）、SQLite/storage Store、React/TypeScript、静态 HTML/CSS/JS、node:test、Python Playwright。

**Spec:** 用户 2026-12-06 批准此前诊断与登录设计；原证据和设计在主工作区 `.tmp-audit-20261206/audit-report.md` / `login-concept/index.html`。

## Global Constraints

- 只使用模拟站点、账号和凭证验证，不读取或请求用户真实站点/密码。
- Go 构建和测试必须 `-tags sonic`；浏览器截图为视口 JPEG。
- 不提交、推送、发版；保留所有旧工作区与用户改动。
- 缺失余额不补零，USD/CNY 不相加，部分观测不能标成完整全天差额。
- 保留未知任务身份和防重复提交保护；关闭提示不删除任务。
- 静态登录保持同源资源、密码管理员登录与安全重定向；无外部字体/脚本。
- 平面、有序、简洁的 UI，详细解释收进标题旁提示。

## Review Focus

- Token Web 会话不能取得任何全局余额/采样字段；管理员仍可用。
- 同时验证、后台续期、延迟保存与取消时不能丢失新凭证或覆盖为旧凭证。
- 一个账号失败/货币改变/中途加入不能污染其他账号的实际净变化。
- 页面切换/发现错误恢复后已关闭失败不复活；真正新失败仍通知。
- JS/存储异常、网络挂起、502 和平板/手机布局不泄漏密码、不误登出。

## Task 1: 统计权限与登录后端安全（主线程）

**Files:** `internal/app/admin_stats.go`, `dashboard_scope_test.go`, `internal/util/rate_limiter.go`, `rate_limiter_test.go`。

- [x] 添加 Token 无余额字段、Admin 有余额字段和锁定结束可正确尝试的回归用例，运行观察 RED。
- [x] 按角色构造统计响应；锁定期结束重置本轮计数，不改变正常防爆破约束。
- [x] 运行相关 Go 测试 GREEN。

## Task 2: Sub2API 凭证生命周期（凭证 worker）

**Files:** `internal/app/admin_sites.go`, `site_control.go`, `site_daily_balance.go`, 必要的凭证/存储小文件，`internal/site/provider/sub2api.go`，独立命名测试。

- [x] 将前次隔离复现改为期望修复行为并执行 RED：verify 不消费轮换，hourly expired 能续期一次。
- [x] 为过期、未知 expiry、401、429、取消、保存失败和旧表单覆盖添加有意义的边界测试。
- [x] 验证路径只读；所有凭证写入/轮换协调并拒绝旧 generation；成功交换使用独立有界保存，禁止盲重放一次性 refresh。
- [x] 统一只读操作的 bounded auth recovery，保留真正错误类别，不将认证失败降为 unsupported/成功。
- [x] 运行指定 provider/app/storage 回归；报告剩余范围，不静默略过。

## Task 3: 登录安全与设计（登录 worker）

**Files:** `web/auth/*`（不改 session 数据协议）, `console/src/main.tsx` 及提取的 bootstrap 辅助模块与测试，独立浏览器 smoke。

- [x] 先执行正常/JS 禁用/存储异常的安全提交、超时/非 JSON/429、临时会话校验错误的失败用例。
- [x] 修正原生提交与初始化降级；有界请求和明确错误；仅失效认证清除会话，临时故障保留凭证并可重试。
- [x] 正式静态登录落地已批准深墨绿/暖白枢纽线稿设计，移除预览字样，匹配现有主题/字体偏好，键盘与减少动效可用。
- [x] node:test 和 1440/940/390 视口验证、截图 GREEN。

## Task 4: 余额汇总与数据更新（主线程）

**Files:** `site_interval_balance_history.go`, history tests, `internal/model/site_daily_balance.go`, `site_daily_balance_history.go`, `console/src/types.ts`, `StatsPage.tsx`, `balanceHistoryChart.ts` 与测试、文档。

- [x] 新用例 RED：A+5/B失败仍有部分变化、错开首采样有可比较基线、后一次失败保留有截止时间的结果、货币变更不混算。
- [x] 逐账号计算上日有效结点或本日基线到最近成功采样的差额；同币种累加且表示覆盖、基准和截止时间。
- [x] 读取失败有结构化状态；余额历史可见页面有界刷新，失败保留旧成功快照，不出现全页闪白。
- [x] 图和提示兼容完整/部分/无数据，7/14 日与币种轴保持正确；回归与浏览器 smoke GREEN。

## Task 5: 失败提示生命周期（任务 worker）

**Files:** `console/src/siteTaskRunner.ts`, `siteTasks.ts`, `pages/SiteTaskProgress.tsx`, `siteTaskObservation.ts`、相应独立测试。

- [x] RED：跨页已读保留、发现错误恢复不复活旧失败、新 taskId 失败通知、unknown 不丢失。
- [x] 会话级按终态任务身份确认已读，发现错误独立，普通终态失败短时通知且仍可查看结果；活跃/未知保护保留。
- [x] node:test 与浏览器验证 GREEN。

## Task 6: 集成与审查（主线程）

- [x] 检查所有差异，执行 `go test -tags sonic ./internal/...`、前端测试/构建/检查及 lint。
- [x] 独立审查访问边界、凭证并发与取消、部分余额语义、任务重挂载、登录降级。
- [x] 修复审查发现，实际浏览器验证合成数据与登录；记录路径/命令/证据。
- [x] 更新文档，交付已验证改动、预览证据及实际部署历史不可回填的限制；本轮不发版。

最终验证与运行边界见 [验证记录](2026-12-06-console-reliability-verification.md)。凭证审查发现 I1/I2/I3/I4 及其后续两项均已关闭；最终内部包全量、lint、前端 567 项测试、类型检查、构建及合成浏览器验证通过。
