# L05 按模型组的路由偏好与权重验证记录

日期：2026-12-13。范围：[设计](../../superpowers/specs/2026-12-13-l05-model-group-policy-design.md)、[实施计划](../../superpowers/plans/2026-12-13-l05-model-group-policy-plan.md)、[模型路由说明](../../model-routes.md)、[路由策略](../../routing.md)、[产品总账](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)。

## 状态与交付

L05 已完成本地契约、后端、控制台、独立审查、定向回归、全仓门禁和合成浏览器验收，主线累计从 **35/40 更新为 36/40**。本轮未提交、推送、发布或访问真实上游；真实数据库、部署、多实例和长期观察边界保留在文末。

- 新增按统一模型组保存的 `model_route_policies`：支持 `balanced`、`manual`、`reliability`、`latency`、`cost`，默认 `shadow`，只有管理员显式启用才影响真实选路。
- 策略倍率为 1–20×，叠加在“启用 Key 数减当前冷却数（最小 1）”之上；不改变优先级、冷却、令牌准入、Key/URL/RPM/并发限制、粘性和请求内失败转移。
- 影子评估和诊断只读：不推进真实平滑轮询、不预留 RPM/并发、不写冷却或粘性、不访问上游。
- 可靠性、首字延迟和已知成本只在各自的有效优先级层内比较基准，低优先级渠道的最优值不会惩罚高优先级渠道。
- 策略保存、替换或热重载后使用新的轮询域，新倍率不继承旧策略已经积累的平滑轮询信用。
- 未知参考价保持 `unknown_cost` 和 1×，不参与“最便宜”比较；样本不足与冷启动保持基础权重；迟滞内保持高权重。
- 专用 GET/PUT/DELETE 接口使用 revision CAS；保存请求严格限制 32 KiB、拒绝未知字段、顶层/嵌套重复键和尾随 JSON；409 只返回当前 revision。
- 保存与删除从读取、CAS 到内存替换全程串行，较慢的成功写入不能再用旧快照覆盖较新的内存状态。
- 控制台提供组策略面板、预设/阈值/人工倍率编辑、冲突草稿保留、显式重试、恢复全局策略、未知价格/冷启动/迟滞文案和 390px 移动布局。

## 独立审查与 RED→GREEN

1. **评分基准跨优先级层（Important）：** reliability、latency、cost 初版在全部 tier 上取全局最优，违反“只比较同层”的契约。新增 `TestL05PresetScoresAreScopedToEachPriorityTier`，RED 为高优先级成功率期望 6 实际 5、延迟期望 5 实际 1；修复为 `bestByTier`/`knownByTier` 后三个预设均 GREEN。cost 子测试同时修正了不支持的合成 provider 夹具。
2. **策略变更继承旧 SWRR 信用（Important）：** 旧 `rrScope` 只区分候选集合和 tier，策略换权重后仍沿用旧 `currentWeights`。新增 `TestL05PolicyChangeDoesNotCarrySmoothWeightedCredit`，RED 为 11:0，期望 10:1；registry 增加原子 generation，评估结果携带 fingerprint，并传入 `rrScope` 后 GREEN。无策略和影子模式继续使用 fingerprint 0。
3. **CAS 成功与内存替换乱序（Important）：** 并发保存可能出现 A CAS 成功、B 完成并替换、A 最后用旧快照替换。registry 增加写锁，保存/删除从读取到 replace 全程串行；新增 `TestL05ConcurrentPolicyWritesCannotPublishOlderSnapshot`，用 CAS 门闩验证第二个写入在第一个周期结束前不能进入，最终内存快照保持较新的倍率。
4. **迟滞状态缺少中文标签（Minor）：** `within_hysteresis` 初版显示“状态待确认”。控制台标签断言先 RED，补充“迟滞内保持高权重”后 GREEN。

修复后独立只读审查未再发现 Critical/Important；上述回归均纳入最终定向测试。

## 最终门禁

| 检查 | 命令/证据 | 实际结果 |
| --- | --- | --- |
| 定向 Go | `go test -tags sonic ./internal/app -run 'TestL05' -count=1 -json`；`evidence/go-targeted-final.json` | 1 包通过；**20 个测试/子测试动作通过、0 失败** |
| 全仓 Go | `go test -tags sonic ./... -count=1 -timeout=20m`；`evidence/go-all-final.log` | **40 包 ok、5 个无测试文件、0 失败**；退出码 0 |
| Go 静态检查 | `go vet -tags sonic ./...`；`evidence/go-vet-final.log` | 退出码 0，无输出 |
| Go 构建 | `go build -tags sonic -o .tmp-l05-evidence/pivotflow-l05.exe .`；`evidence/pivotflow-l05.exe` | 退出码 0；Windows 二进制 SHA-256 `F87497A999496C9C270D6FC06FCA47804925689364294AC5E38E6EF040C41549` |
| 控制台全量 | `npm test`；`evidence/npm-test-final.log` | **739/739 通过 / 0 失败** |
| 类型检查 | `npm run typecheck`；`evidence/typecheck-final.log` | 退出码 0 |
| 控制台构建 | `npm run build`；`evidence/console-build-final.log` | 退出码 0；生成当前嵌入资源 |
| 合成浏览器 | 最终构建资源 + Chromium；`browser/final-run/result.json` | **3/3 场景通过**：冲突保留草稿并显式重试、恢复全局策略、390px 无横向溢出；0 意外事件，服务关闭 |
| 原路由回归 | `python -B scripts/model_routes_smoke.py --case route-exists --case diagnostics-candidate-attempt-observations`；`browser/route-regression-result.json` | **2/2 通过**，0 意外事件，服务关闭 |
| 差异检查 | `git diff --check`；`evidence/diff-check-final.log` | 退出码 0；仅既有 CRLF→LF 提示 |

完整 `model_routes_smoke.py` 另跑为 **22/25**；3 个失败均在请求历史深链接，错误为合成夹具缺少 `requestHistory` 所需的 `success_duration`，与 L05 路由策略代码路径无关，保留为既有夹具缺口，不据此宣告 L05 失败或修改无关页面。

## 浏览器证据

- `l05-desktop-editing.jpg`（123,344 字节）：桌面组策略面板、预设/人工倍率和影子/启用说明。
- `l05-mobile-editing.jpg`（45,122 字节）：390×844 移动编辑布局，无文档级横向溢出。
- 冲突场景记录两次策略写入：第一次 409 后保留人工倍率 20 和迟滞 12.5，第二次显式重试使用刷新后的 revision。
- 恢复全局场景确认删除成功后显示“跟随全局路由策略”，不保留已删除策略。
- 浏览器只访问本机静态资源和合成 `/admin/*` 接口；未读取真实凭据、未访问真实上游或外部服务。

## 证据摘要

- 全仓 Go 日志 SHA-256：`2B6955AA2AEC8DCEA2F5012499ABECEA83CC84CF0B4C7CEE17E8439FCD4B7D9F`
- 定向 Go JSON SHA-256：`59FD9A6A1313FEAC119148147F4A45BA32EBA64CE349660BC286FB3E602F2E45`
- 控制台日志 SHA-256：`6B8D63FD0D9218A88EF836B6279123E0088F0709F40088B73F4CB55E1C5E86DF`
- 控制台构建日志 SHA-256：`853BC95B74D87BECE3848D7D7A692A1E0DBE93B49EC19A66BA3EBD23078895A6`
- 类型检查日志 SHA-256：`3116D5AE146CF18B61D95E15DF4F7FEF54C757AD542320746793DEE07AEBC44D`
- Go vet 日志 SHA-256：`E3B0C44298FC1C149AFBF4C8996FB92427AE41E4649B934CA495991B7852B855`
- 浏览器结果 SHA-256：`6AA905B2881291DA75232D309F238D2FED8A3DA00466447BD7070D44038D8578`
- 原路由回归结果 SHA-256：`C42A995812F4B8BAE0D83D787815BE29C5C0C95FAAB60407B76E74DFEB0177E3`
- 差异检查日志 SHA-256：`A45195236D9B64132CDDDA8BD0F0ED86D8E8F80FD0F5012421EEBEECC0EA1865`

## 源码摘要

| 文件 | SHA-256 |
| --- | --- |
| `internal/app/model_route_policies.go` | `A243DB1BBB0A1E9D133415ED376C92C981C52205A385A9D324082467A3DAAFC7` |
| `internal/app/admin_model_route_policy.go` | `3F361EF62C0BA1FD670113D18742DE3DB763BADD582B907797627DC9C5562F07` |
| `internal/app/smooth_weighted_rr.go` | `6A3DA1914BF070226D22F54F6D30A70F9F832EAC1344D609F180C50F8FA1EE8A` |
| `internal/app/selector_balancer.go` | `53433CC703F8E4C3C1E084750A4CD438C1EE750D83076585396F10E9CFBEC4A7` |
| `internal/app/route_selection.go` | `6D4679CBC9D5E85E51D4BF34D935D7EB237A0A0EDB7F94C430F2207967C32A59` |
| `internal/app/l05_model_group_policy_test.go` | `B98B6E2E3B15CC5E43B284091D63E6B59D4495C554107CF51A38BE8AAA8001AB` |
| `console/src/pages/modelRoutePolicyPresentation.ts` | `6EA236BD35773321BD16FE694929F97A889E737551806C68F27BFC1FACE3CE0A` |
| `console/src/pages/l05ModelRoutePolicy.test.ts` | `71D77C34563E1C8786B45551259997523584B385604A988DEE6D54E656171D7B` |
| `scripts/l05_model_route_policy_smoke.py` | `21EED6E59A69AF3ECC65BCB0508CA91880C265E66FBC77EAB3FA6FEA62D403EF` |

## 覆盖边界

- 全仓门禁使用本地 SQLite、合成上游和现有测试夹具；未启动真实 MySQL/PostgreSQL，也未访问真实供应商、真实 CLI、真实账单或生产数据。
- 未执行生产部署、多活动实例、race、磁盘故障、200ms 网络矩阵、72 小时运行或 7 日现场观察。
- 浏览器使用最终构建资源与合成 API，不替代真实用户设备矩阵、触摸设备、200% 文字和真实数据库端到端演练。
- 策略只改变同层平滑轮询倍率；不提供跨优先级提升、硬预算预留、语义路由或自动扩大令牌权限。实际能力差异仍不能仅靠别名合并推断。

## 2026-12-15 路由 smoke 夹具补验

完整 `scripts/model_routes_smoke.py` 此前 22/25 中的请求历史深链接问题已修复：

- `ModelRoutesData` 补充 `/admin/request-traces/quality` 的合法合成响应，避免回退到详情路由后控制台读取 `success_duration` 报错；请求历史未知质量保持 `known_requests=0`、空分位数和空质量组。
- 请求行无障碍标签断言更新为允许当前界面追加的“；尝试摘要”后缀，同时继续校验“查看…的请求…详情”结构。
- 修复前定向复现为 1/3 通过、2/3 因缺少 `success_duration` 失败（`.superpowers/route-smoke-fix-20261215/red/result.json`）；补齐质量响应后暴露并修复标签正则，定向 3/3 与完整 25/25 通过，0 意外事件、服务正常关闭、无致命错误（`.superpowers/route-smoke-fix-20261215/green3b/result.json`、`.superpowers/route-smoke-fix-20261215/full/result.json`）。
- 原 22/25 记录保留为修复前历史；本轮只修改 smoke 夹具与断言，不改变产品路由或请求历史实现。
