# R09 · 余额采样诊断实施记录

**目标：** 让管理员在真实数据不能解释时，能导出一份脱敏、可复核、不会伪造历史的余额采样诊断；真实部署观察单独记录，不因合成测试通过而勾选现场验收。

**范围：** 阶段0–4个人体验主线 R09。依赖 R02 的独立读取/局部恢复和 R07 的业务结果保存；不更改小时采样与页面历史轮询语义，不访问真实上游、生产数据库或现场部署。

## 采用方案

1. 新增管理员只读 `GET /admin/balance-diagnostics`：服务端统一返回上海业务日期、生效采样计划、每天每币种的基线/比较状态/覆盖账号、实际成功与采样时间、失败原因和历史读取状态。令牌 Web 会话不读取、不返回该接口。
2. 诊断只输出脱敏事实：账号使用稳定哈希 ID，不输出站点名称、URL、账号标签、凭证或原始错误；账号覆盖使用集合摘要与计数，余额金额只保留现有历史点中已确认的聚合值。JSON 响应本身可作为导出文件保存。
3. 新增独立现场验收记录 `docs/research/2026-12-10/R09-field-observation.md`，明确列出授权、部署标识、首日/跨日/部分失败/新增消失账号/币种变化/关闭采样/停机场景的待填证据；本轮只完成本地合成验收，现场状态保持“待验证”。
4. 前端在余额面板提供“诊断”入口，显示计划、历史读状态、最新基准与覆盖摘要；详细原因保留在按需浮层，失败时仍可查看已有诊断数据并单独重试。

## 关键文件

- `internal/model/site_balance_diagnostics.go`：脱敏诊断 DTO。
- `internal/app/site_balance_diagnostics.go`：采样计划、历史点投影、账号覆盖与失败摘要。
- `internal/app/site_balance_diagnostics_test.go`：目标行为回归。
- `internal/app/server.go`：管理员只读接口与权限边界。
- `console/src/types.ts`、`console/src/api.ts`：前端契约。
- `console/src/pages/balanceDiagnostics.ts`、`console/src/pages/StatsPage.tsx`、`console/src/pages/statsPresentation.css`：诊断汇总、入口与样式。
- `scripts/console_interval_balance_smoke.py`：桌面/移动诊断入口与导出点击回归。
- `docs/superpowers/plans/2026-12-07-product-polish-master-plan.md`、`docs/research/2026-12-10/R09-field-observation.md`：进度与现场边界。

## 验证记录（2026-12-10）

- RED：诊断模型/处理器不存在时，Go 目标测试因 `buildBalanceDiagnostics undefined` 与 `HandleBalanceDiagnostics undefined` 失败；前端汇总不存在时，`node --test console/src/pages/balanceDiagnostics.test.ts` 因模块缺失失败。
- 应用层：`TestBalanceDiagnosticsExplainObservedIncreaseAndFailureReason`、`TestBalanceDiagnosticsCoverageDigestChangesWithAccountSet`、`TestBalanceDiagnosticsReadFailureDoesNotInventHistory`、`TestBalanceDiagnosticsSeparateCurrenciesAndShutdownGaps`、`TestBalanceDiagnosticsDisabledScheduleKeepsSavedHistory`、`TestBalanceDiagnosticsHandlerDeniesTokenIdentity` 全部通过。
- 完整 Go：`go test -tags sonic -p 1 ./... -count=1 -failfast -json` 通过，42 个包启动、6090 个测试通过、0 失败。证据：`../.tmp-go-r08-full-final.log`。
- 静态检查：`go vet -tags sonic ./...` 退出 0。
- 控制台：`npm test` 640/640、`npm run typecheck`、`npm run build` 均通过；新增 `console/src/pages/balanceDiagnostics.test.ts` 2/2 通过。
- 合成浏览器：`python -B scripts/console_interval_balance_smoke.py --root . --output .tmp-ci/r09-browser-balance-full` 20/20 通过，含桌面/移动诊断入口、脱敏 JSON 下载和既有余额场景回归；首次两例 RED 因固定业务日断言不匹配保留在 `.tmp-ci/r09-browser-balance`。
- 最终 Go 二进制构建：退出 0。现场观察记录保持待验证。

## 残余边界

- 现场部署、真实上游、72小时/7日观察未执行；不把合成通过标成现场已验证。
- 诊断不包含原始凭证、站点 URL/名称或原始错误文本；需要深入排障时由授权管理员在本地查看原始记录。
- 历史点中的账户集合哈希由现有聚合计数派生；逐账号原始样本覆盖摘要来自采样记录，现场观察时可复核两类覆盖是否一致。
- 浏览器证据使用合成聚合 API；不证明后端调度、真实上游采集、生产部署或长期运行。
