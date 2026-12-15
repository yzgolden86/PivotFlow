# R07 · 站点余额/签到结果可靠保存验证（2026-12-10）

## 结论

R07已完成本地实现、深入验证、跨包全量复验与最终浏览器验收，计入总纲累计9/40。此前一次跨包`go test ./...`失败未定位；随后以串行完整JSON日志复验通过，42个包启动、6069个测试通过、0失败。真实站点、真实部署、MySQL/PostgreSQL、race与72小时/7日运行不在此次完成结论内。

## 修复与行为

1. 已知结果先写独立journal，主库以一个事务写业务行和receipt，成功后再ACK；提交确认丢失时读取同hash receipt。
2. 签到POST前必须确认`in_flight`已durable；不确定结果保持unknown，不自动重复POST。
3. 人工确认或上游状态核对先写durable decision，并以稳定事件ID结算任务；历史日期不会改写今天的签到汇总。
4. 若decision已持久化但journal事件尚未写入时进程重启，启动补偿会从primary重建同一事件并结算任务，不调用上游；重复启动幂等。
5. 关停最终器对永久journal失败有界退出，不把未落盘结果声称优雅关闭；volatile候选仍持续重试到可持久化。
6. prepared takeover后旧owner失去发送与结算权，迟到结果不能污染当前任务。

## 自动化证据

- `go test -tags sonic ./internal/app -count=1 -failfast -json`：app包全量通过，0失败；证据`.superpowers/sdd/2026-12-09-site-outcome-recovery-plan/full-app-failfast-final.json`。
- 跨包`go test -tags sonic ./... -count=1`曾出现一次失败但终端输出被截断。最终以`go test -tags sonic -p 1 ./... -count=1 -failfast -json`串行复验通过：42个包启动、6069个测试通过、0失败；证据`.superpowers/sdd/2026-12-09-site-outcome-recovery-plan/full-suite-serial-reverify.json`。
- `go test -tags sonic ./internal/app -run R07 -count=1`：通过。
- `go test -tags sonic ./internal/storage ./internal/site/provider -run 'R07|SiteOutcome|Checkin|AnyRouter' -count=1`：通过。
- `go vet -tags sonic ./...`：通过。
- `console npm run typecheck`、`npm run build`：通过。
- `console npm test`：638/638通过，0失败。
- `go test -race`本机缺少gcc，命令明确失败，记录为环境限制，不算race通过。

## 真实二进制与浏览器

最终Go二进制与控制台构建后，以临时SQLite与独立site-outcome journal运行。Playwright脚本`.superpowers/sdd/2026-12-09-site-outcome-recovery-plan/r07-browser-e2e.py`在`browser-smoke-final-code/`通过：今日/历史未知记录显示正确；上游复核失败不改变未知结果；人工确认后任务与attempt安全结算；390px无溢出、暗色、对话框Esc/返回核对、提交中反馈和迟到响应均通过。页面无未预期错误、关键请求无失败。

同一二进制上，将今日记录重置为unknown并显式移除receipt/journal事件，保留durable decision；重启后任务恢复为success，attempt为already_checked，receipt与journal事件补齐，日志无错误。该矩阵证明启动补偿发生在未知恢复前，并且不重新签到。

证据目录：`.superpowers/sdd/2026-12-09-site-outcome-recovery-plan/browser-smoke-final-code/`。

## 残余边界

真实数据库服务、部署环境、真实上游签到、并发多活动实例、race detector以及72小时/7日持续运行仍需在各自任务或用户明确授权后验证。R07的合成与本机SQLite结果不能替代这些结论。
