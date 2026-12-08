# R05 · 管理员会话持久撤销实施计划

> **For agentic workers:** 使用executing-plans逐步执行，test-driven-development固定真实RED→GREEN；每项独立审查。当前只实施R05，R04基线fe4029c。用户既有自主实施授权覆盖本设计与实现选择，不再逐项请求确认。

**Goal:** 改密码或全部退出后的旧管理会话重启不复活，退出/登录持久状态真实且可恢复。

**Architecture:** 独立管理员状态表存随机generation与bcrypt验证值，WebSession绑定generation；初始化与管理员登录/全部退出串行，存储CAS防止覆盖，已确认提交后再发布内存。退出幂等删除并确认结果，前端保留错误重试并隔离迟到响应；保留显式Bearer并验证浏览器来源。

**Tech Stack:** 既有Go/Gin/bcrypt/database/sql/SQLite、React/TypeScript、Node测试、Playwright；不新增依赖。

**Spec:** [R05设计](../specs/2026-12-08-admin-session-revocation-design.md)、[总纲R05及统一验收](2026-12-07-product-polish-master-plan.md)。

## Global Constraints

- 40项个人主线；阶段5/团队暂缓，储备不计进度，当前7/40。
- 不接受无代际的存量管理员会话；API Token自助身份及代理API保持。
- 密码/bcrypt/代际/Bearer不进日志、URL或普通设置导出。
- 仅确认持久结果后报告成功；读写未知明确失败，不虚构撤销。
- 单活动实例；全部使用临时合成数据；不触碰生产/真实上游/推送/发版。
- Cookie本项保留Bearer并记明风险和迁移判断；不能冒称已完成HttpOnly/XSS保护。

## Review Focus

1. 密码变化、回滚为旧密码、无代际存量数据及初始化读写故障不能恢复旧管理员权限；Token会话独立。
2. 全部退出与慢登录/另一次全部退出并发，迟到已授权请求不能生成可用旧代际或清除新浏览器会话。
3. DB提交实际成功但确认丢失、读也失败、context取消时，不假成功或无限重试；有界恢复且不泄漏秘密。
4. 跨源/null Origin/Fetch Metadata/伪造转发头绕过，Token自助越权、普通设置/导出泄漏验证值。
5. 退出失败/坏JSON/超时/重复点击/存储拒绝、取消确认和手机键盘，不把服务器未撤销写成本地成功。

## Task 1 · 完成R05持久撤销及浏览器退出合同

**Files:** 修改internal/model/web_session.go；internal/storage/schema/tables.go、migrate.go、migrate_columns.go、store.go、sql/web_sessions.go、hybrid_store.go；internal/app/auth_service.go、server.go与必要测试身份helper；新增internal/storage/sql/admin_sessions.go、internal/app/admin_sessions.go及对应测试；修改console/src/api.ts并新增apiSessionIsolation.test.ts；新增console/src/sessionActions.ts/测试、sessionActions.css与pages/AdminSessionsPanel.tsx，修改App.tsx和SystemSettingsPageV2.tsx；新增scripts/admin_session_revocation_smoke.py及门禁文档/Makefile；重建web/console。

**Interfaces:** model.AdminSessionState{Generation,PasswordHash string}仅服务端；WebSession.AdminGeneration json:"-"。Store.GetAdminSessionState(ctx)(state,exists,error)与CompareAndSwapAdminSessionState(ctx,expectedGeneration,state)(bool,error)，空expected只允许首次插入。Hybrid委托会话所在sqlite。AuthService初始化/登录/全部撤销共享adminSessionMu；tokensMux保护当前代际与ready状态。POST /admin/sessions/revoke-all返回明确revoked结果；POST /logout幂等持久确认。前端sessionActions只在成功且当前浏览器仍持有原会话时清理并允许跳转。

- [x] 真实SQLite/AuthService建立密码变化重启、删除失败与登录保存失败的行为RED；正常同密码及Token身份作对照。Expected: 缺陷断言真实失败，无编译/接口错误冒充RED。
- [x] 状态表/字段迁移、CAS与Hybrid绑定；失败先行验证代际/并发/首次升级及提交确认丢失，再实现持久撤销/真实退出/登录保存。Expected: 聚焦RED转GREEN，旧存储/会话/Token测试保留。
- [x] 先复现浏览器finally无条件退出与迟到清理，再实现可重试有界退出、全部退出确认与同源限制，补并发/取消/坏响应/存储失败。Expected: 浏览器断言全部通过，无外网/真实模型写。
- [x] 实际临时DB关闭重开/密码变化/全部撤销验证，正常/故障/取消/迟到/写失败矩阵、相关全量Go/console/auth、类型/build与390/1440实际截图。Expected: 全部适用关口退出0、报告构建身份一致，未运行环境如实单列。
- [x] 独立只读审查，Critical/Important真实RED→GREEN一个修复轮次并复验；同步设计/子计划/总纲/证据，本地提交后才推进R06。Expected: 无未关闭严重发现，累计进度只在完整本地验收后加1。

**Commands:** `go test -tags sonic ./internal/app -run 'TestR05' -count=1`先期预期真实FAIL，修复预期PASS；`go test -tags sonic ./internal/storage/... ./internal/app/...`及项目完整Go基线；`node --test console/src/sessionActions.test.ts`与`node --test web/auth/*.test.js`；`npm --prefix console test`、`npm --prefix console run typecheck`、`npm --prefix console run build`；`go build -tags sonic -buildvcs=false -o <owned exe> .`；`python -B scripts/admin_session_revocation_smoke.py --root . --output <新目录>`。长日志保留，不以观察超时重启仍运行的job。


## Completion record

R05 closed after the independent Lorentz review's three Important findings were fixed in one RED→GREEN pass: startup identity recheck, configured public Origin for TLS termination, and confirmation-button contrast. Final evidence is in `docs/research/2026-12-08/R05-verification.md` and `.superpowers/sdd/2026-12-08-admin-session-revocation-plan/`. No R06 product implementation began before this closure.
