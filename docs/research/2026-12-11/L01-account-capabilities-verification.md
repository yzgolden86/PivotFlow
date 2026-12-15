# L01 账号能力与凭证恢复说明验证

日期：2026-12-11。关联：[主计划](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)、[设计](../../superpowers/specs/2026-12-11-l01-account-capabilities-design.md)、[子计划](../../superpowers/plans/2026-12-11-l01-account-capabilities-plan.md)。基准与当前 HEAD 均为 `42347b3e273311271c5a80792831531ad2866ab1`，产品实现保留在工作树；未提交、推送、部署或发布。

## 已交付行为

管理员按账号 GET 的只读快照，从真实 adapter 声明、当前凭据和站点观察推导六项能力；普通 API Token 不可读取。快照不发上游，不领取兑换、不保存候选、不改变启停，不返回密文、Token、hash、generation、attempt、私有 URL 或原始错误。

凭证编辑器内局部展示能力来源、凭证可读性和恢复步骤；八秒超时、关闭/切换取消、迟到丢弃及局部重试不影响手工输入。缺字段或非法枚举的成功响应也落入局部固定错误。适配器声明只显示“可尝试”，不冒充账号已获授权。

## 最终门禁

原始日志位于仓库上级目录；命令退出码和 JSON 终态分别核对。

| 检查 | 实际结果 | 原始证据 |
| --- | --- | --- |
| `go test -tags sonic ./internal/app -run '^TestL01' -count=1 -json` | 29 个测试节点通过，0失败 | `.tmp-l01-backend-review-final.jsonl` |
| `go test -tags sonic ./... -count=1 -json` | 退出0；6,300通过、6跳过、0失败；40包通过、5包无测试；无未结束测试、无无效JSON行 | `.tmp-l01-full-review-final.jsonl` |
| `verify_go_test_report.py` 要求代际重封装测试真实执行 | 通过；app包3,031个通过节点，指定测试和全部子测试未跳过 | 同一全仓JSON及验证器输出 |
| `go vet -tags sonic ./...` | 退出0 | `.tmp-l01-vet-review-final.log` |
| 实际 `go build -tags sonic` | 退出0，产物`.tmp-l01-final.exe`；SHA-256 `cb81462e70541cc7be75215238f9a2f097cffbeafda39f8889c91d438c8fa6b0` | `.tmp-l01-go-build-final.log` |
| 前端专项 `node --test src/pages/l01AccountCapabilities.test.ts` | 9/9，真实组件SSR及读取生命周期 | `.tmp-l01-malformed-review-green.log` |
| 全console `npm test` | 704/704，0失败、0跳过 | `.tmp-l01-console-review-final.log` |
| `npm run typecheck` | 应用与测试退出0 | `.tmp-l01-typecheck-review-final.log` |
| `npm run build` | 退出0，刷新实际嵌入资源 | `.tmp-l01-build-review-final.log` |
| 合成浏览器 `scripts/l01_account_capabilities_smoke.py` | 8/8，无意外请求/变更/页面错误，所属静态服务已关闭 | `.tmp-l01-browser-final/result.json`与8张JPEG |
| 本批5份文档相对链接 | 100处全部存在 | 定向链接检查输出 |
| `git diff --check -- . ':!internal/storage/migrate.go'` | 退出0，行尾转换提示单列 | `.tmp-l01-diff-warnings.log` |

六项跳过：`TestJournalSetsPrivatePermissions`、`TestJournalPreservesExistingParentPermissions`（Windows权限语义），`TestIsValidGeminiThoughtSignature_AgyNativeSamples`、`TestInspectGrokEncryptedContent_NativeSamples`、`TestInspectGrokEncryptedContent_RejectsAgyGeminiThoughtSignatures`（缺native样本），`TestAllTablesMySQLIntegration`（无真实MySQL配置）。均不计为通过。

统计更正：第一次PowerShell汇总使用不区分大小写的键，合并了4个名称仅大小写不同的子测试，曾记为6,296。改用Python标准JSON及区分大小写的身份重新读取同一完整日志，确认6,300个通过终态、6个跳过、6,306个独立测试身份；修正只影响汇总数字，不改变原始退出0结果。

浏览器覆盖桌面/390px窄屏、加载中继续手工输入、503局部失败重试、成功响应缺字段、真实八秒超时及迟到、关闭后换账号、关闭后重开同账号。使用真实构建资源、合成API和GET白名单；桌面及窄屏截图已目视检查，面板及对话框无横向溢出。未运行实际浏览器上游验证或生产请求。

## 独立审查与反例

Bernoulli 只读审查：Critical 0、Important 2、Minor 2。两项 Important 在一次修复通道内关闭：

- 同一 Refresh Token 重新密封时，随机密文变化不能抹掉 Token generation 的消费/冷却证据。六个反例先RED：started、unknown、冷却中、冷却已过、被新密文替代的pending、已保存但Token未旋转的pending。现按账号与Token generation保留保护，只有仍与当前密文匹配的候选才提示save_pending。日志`.tmp-l01-generation-review-red.jsonl`→`.tmp-l01-backend-review-final.jsonl`。
- 不完整成功响应和读取函数同步异常先RED（前端7通过/2失败，含未处理rejection），再做完整结构/枚举校验和局部异常收口，9/9 GREEN。日志`.tmp-l01-malformed-review-red.log`→`.tmp-l01-malformed-review-green.log`。实际浏览器缺字段场景确认手工输入与重试仍可用。

首次组合GREEN因夹具`site_name_exists`失败，已保留`.tmp-l01-backend-review-green.jsonl`。Windows下连续`UnixNano()`命名不能保证唯一，改用既有随机任务ID；产品创建逻辑未变。

## 裁定与保留项

- 独立只读投影与原编辑器组合，避免改动inventory或重复建立凭证状态机；代价是打开编辑器多一次有界读取。
- reader从原计划`accountCapabilities.ts`改名`accountCapabilityReader.ts`，规避Windows/TypeScript与`AccountCapabilities.tsx`大小写路径冲突；代价仅为内部文件名改变。
- 已保存或已被取代的pending仍持有原Refresh Token时，按实际兑换claim规则保守提示兑换未知，不建议重兑或再次保存；代价是已有access token仍可用时说明可能偏保守。
- Minor延后：未知provider提前返回使本地锁定/pending未进一步细分；save_pending说明未指明账号列表的既有重试操作。均已记账，不宣称审查零问题。

Node MockTimers ExperimentalWarning保留。既有`internal/storage/migrate.go:1005`尾部空行未改，未宣称全仓diff检查无告警。未进行真实MySQL/PostgreSQL/WebDAV、真实磁盘故障、托管五平台/容器、真实站点版本、原生资产/上游重置、72小时或7日验收。

本子计划关口完成；L01整体保持未完成，主计划仍30/40。下一批先复核既有provider认证/签到/局部模型失败契约，再以固定来源样本推进原生资产与上游重置事实。
