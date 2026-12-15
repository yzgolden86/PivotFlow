# R07 · 关闭恢复门禁的观察时序补验

日期：2026-12-11。关联：[主计划](2026-12-07-product-polish-master-plan.md)、[G02 门禁记录](2026-12-11-g02-release-assets-plan.md)。仅修复已复现的测试观察合同，不改变服务关闭/结果持久化行为，不提交、不推送、不发布。

## 根因与验收

`TestR07ShutdownRetriesVolatileOutcomeBeforeClosingResources` 在第一个关闭标志出现时停止轮询，却立即要求两个资源均已关闭。实际 finalizer 顺序关闭 journal、HTTP client 和 store，最后关闭 `shutdownDone`；测试 helper 甚至在真实 journal.Close 完成前发布关闭标志。已经分别在两轮全仓、定向5次与本轮重新执行中复现，错误不是缺少等待时间预算。

Ruling: 用 finalizer 的完成通道定义“已关闭”，用数据库结果和回执定义“已恢复” — 资源按顺序关闭时两个原子标志不能构成单个完成事件 — 若判断错误，新增的关闭前保护、实际账务/回执和journal排空断言应揭示产品缺陷，而不是放宽它们。

## 步骤

- [x] 修改前重新运行原测试5次，保存真实 RED：仓库上级 `.tmp-r07-shutdown-followup-red.jsonl`，退出1。
- [x] 测试 helper 在底层 Close 成功后才发布已关闭；恢复前断言两个资源均保留。
- [x] 恢复主库后等待 `shutdownDone`，保留两个资源都已关闭和余额落库断言，并补回执存在、journal重开后pending为0。
- [x] 增加真实 finalizer 顺序测试：阻塞 journal.Close 时 store 和完成通道仍保留，解除后两者完成；不模拟业务保存逻辑。
- [x] R07目标重复测试、相关通知门禁、全仓Go/vet；原失败记录不覆盖。结果同步G02和主账本。

## 补验结果

- 修改前 R07 定向 `-count=5`：4 通过、1 失败，退出 1；证据 `.tmp-r07-shutdown-followup-red.jsonl`。
- 修正后 R07/O02 定向 `-count=10`：70 通过、0 失败，退出 0；证据 `.tmp-r07-shutdown-followup-green.jsonl`。
- 全仓 `go test -tags sonic ./... -count=1 -json`：6,271 项通过、6 项跳过、0 项失败；40 个包通过、5 个包跳过；退出 0；证据 `.tmp-r07-shutdown-full-final.jsonl`。
- 全仓 `go vet -tags sonic ./...`：退出 0；证据 `.tmp-r07-shutdown-vet-final.log`。
- 独立只读审查：0 Critical/Important，1 Minor。审查指出阻塞关闭测试的 cleanup 解除 gate 后未 join Shutdown goroutine。该清理竞态限于断言提前失败后的 fixture teardown，记为 deferred minor，后续若触及该测试再补 join 与有界等待。

Final: minor (deferred): `TestR07ShutdownCompletionWaitsForJournalClose` 的 cleanup 只解除关闭 gate，没有在 fixture teardown 前 join Shutdown goroutine — 正常路径已等待结果，剩余风险限于断言提前失败的测试清理时序；避免把低影响测试清理改动扩展进本次全仓门禁补验，后续编辑此夹具时补有界 join。

当前结果：本地 R07 全仓门禁已通过；G02 仍因首次托管五平台及 Docker 镜像执行未完成而保持不计完成。
