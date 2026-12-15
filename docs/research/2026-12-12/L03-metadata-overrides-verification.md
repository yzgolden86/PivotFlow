# L03 人工元数据覆盖验证记录

日期：2026-12-13。范围：[人工覆盖设计](../../superpowers/specs/2026-12-12-l03-metadata-overrides-design.md)、[实施计划](../../superpowers/plans/2026-12-12-l03-metadata-overrides-plan.md)、[只读目录验证](L03-model-capability-catalog-verification.md)、[产品总账](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)。

## 状态与交付

人工覆盖子批已完成本地交付、目标回归、独立审查、全仓门禁与构建资源浏览器验证。主线仍为 **31/40**，L03 整体保持未勾选；真实提供商、付款账单、生产数据库/部署、MySQL/PostgreSQL 和现场观察没有被合成证据替代。

- 来源为 `manual_override` 的覆盖严格绑定完整、大小写敏感的模型名，不沿用到统一名、别名或变种。仅人工覆盖也能进入事实目录，但渠道数保持 0，不进入模型授权、令牌白名单、路由候选或可调用清单。
- 可覆盖供应商、输入/输出模态、上下文/输出上限、工具/结构化输出/模型推理及整块参考价。缺省字段继承，显式 unknown 抑制底层值；人工证据和原来源证据同时保留。
- 价格支持 USD/百万 token、USD/次及混合类型，保留零价和极小正价；缺失缓存价仍为未知。人工价只用于事实展示，不修改结算、预算或 `free_only` 以外的数据面行为。
- 保留设置 `model_catalog_overrides` 保存有界文档：root version 1、最多 512 条记录、1 MiB、单请求 32 KiB、最近 10 次历史及最多 20 档价格。读取走权威配置源，保存使用精确文本 CAS。
- revision 从 0 单调递增；清除字段仍保留 revision 墓碑，旧草稿不能复活。同模型旧版本返回 409；跨模型竞争最多重读重试 3 次。Hybrid 主库已提交而镜像失败时明确返回已保存与缓存降级；提交确认不确定时不自动重放。
- 专用 `GET/PUT /admin/model-catalog/override` 返回合同版本 1。通用设置列表、单项读取/修改/重置和批量接口均不能暴露或修改保留键。
- 控制台提供严格模型名入口、逐字段继承/未知/支持状态、模态和价格编辑、历史之前字段查看、显式保存和撤销来源。冲突、409 或确认不确定时先重读并保留草稿，不自动重发；保存期间关闭按钮、遮罩和 Escape 均被锁定。

## 审查与真实回归

独立审查（Zeno，`01a26b2f-3328-7de2-ba40-3a23a2fdae72`）只审本批增量，确认覆盖没有进入授权、路由或计费路径。报告无 Critical、1 项 Important、1 项 Minor：

1. Important：保存中弹层仍可通过关闭按钮、遮罩或 Escape 关闭，提交已落盘时可能丢失结果反馈。现保存时锁定全部关闭路径；构建资源浏览器新增 `catalog-saving-modal-protected`，验证保存中无法关闭，释放确认后才关闭并刷新目录。
2. Minor：分档缓存读取价可保存和展示但编辑器没有输入。现增加逐档缓存读取价输入，并在 `catalog-override-editor-mobile-dark` 中验证。

补充真实失败记录：

- 未加入 GET `version` 和仅人工事实投影前，`TestAdminModelCatalogOverrideGetAndCatalogManualOnlyIdentity` 返回 `Version:0`，`TestApplyModelCatalogOverridesAddsManualOnlyFactsWithoutMakingThemConfigured` 得到空 facts；修复后目标测试通过。
- 首次全仓 Go 运行真实失败 `TestRegisteredSystemSettingsHaveRuntimeConsumers`：保留设置已写入迁移默认值但没有运行时消费者登记。补登记请求时目录读取后，定向测试和第二次全仓运行通过。
- 首次最终 console 运行 719/720，U03 既有 Modal 源码断言未接受新增的可选防关闭参数；更新断言并新增关闭路径契约后，完整 console 721/721。

详细 RED/GREEN 摘要见 `.superpowers/sdd/2026-12-12-l03-metadata-overrides-plan/red-green-findings.md`；原始日志和截图均保留在该证据目录。

## 最终门禁

| 检查 | 命令/证据 | 实际结果 |
| --- | --- | --- |
| 模型/存储定向 | `go test -tags sonic ./internal/model ./internal/storage -run 'TestCatalogOverride\|TestModelCatalogOverride\|TestCloneCatalogOverrideRecord' -count=1` | 三包通过；含清除墓碑、历史、重启、精确变种、跨模型 CAS、Hybrid 镜像失败、未知提交不重放 |
| 应用 API/投影定向 | `go test -tags sonic ./internal/app -run 'TestAdminModelCatalogOverride\|TestApplyModelCatalogOverride\|TestCatalogZeroReferenceFilter\|TestAdminModelCatalogScopeMatchesRouteDiagnosticsWithoutExternalRequests' -count=1` | app 包通过；含权限、严格 JSON、409、保留设置隔离、仅人工事实、零价和能力/准入不变 |
| 全仓 Go | `GOMAXPROCS=4 go test -tags sonic -p 2 -parallel 8 -timeout 25m -count=1 -json ./...`；`go-test-json-final.log` | **6,736 通过 / 6 跳过 / 0 失败**；40 包通过，app 包 508.870 秒 |
| 控制台全量 | `cd console && npm test`；`console-final.log` | **721/721 通过 / 0 失败** |
| 类型检查 | `cd console && npm run typecheck`；同 `console-final.log` | 退出码 0 |
| 控制台构建 | `cd console && npm run build` | 通过；生成 `ModelCatalogPage-BE8Y2URA.js` 等嵌入资源 |
| Go 静态检查 | `go vet -tags sonic ./...`；`vet-final.log` | 退出码 0，无输出 |
| Go 构建 | `go build -tags sonic -o .superpowers/sdd/2026-12-12-l03-metadata-overrides-plan/l03-overrides-final.exe .` | 通过 |
| 构建资源浏览器 | `python scripts/l03_model_catalog_smoke.py --output .superpowers/sdd/2026-12-12-l03-metadata-overrides-plan/browser-final` | **16/16 通过**；异常请求 0，自有服务器已关闭 |
| 差异/脚本检查 | `git diff --check`、`python -m py_compile scripts/l03_model_catalog_smoke.py scripts/console_layout_smoke.py` | 均通过；仅既有 CRLF→LF 提示 |

最终 Go 日志 SHA-256：`1527BB6E9F09DFC216019B7FA3A178ED4107EB4C06FFFC8BE8E11B17645ACBC1`。最终 console 日志 SHA-256：`9335889D8A289B6F2EDE9E3C1ACBC78E7D7A2224F714962EFAEABFC14EB487F4`。浏览器结果 SHA-256：`BA5510C9A6DB95D442E303871B4595575E686E6D7B229E25261E5D370FB25444`。Windows 二进制 SHA-256：`055EB502A2CB50F10FD3546D05B47B5D88952355C4347EBA3BFD16AF6B4B23E3`。机器可读摘要见本批证据目录的 `final-verification.json`。

## 源码摘要

| 文件 | SHA-256 |
| --- | --- |
| `internal/model/model_catalog_override.go` | `E20AAFABD31818025DC8B4D699087D3962382D5E445A7AEDE97B61D17060CEF6` |
| `internal/storage/model_catalog_overrides.go` | `123E7A9C1C5C82B9A2668F7A549A65EAEFFA56939F7F81BBC25506407999D909` |
| `internal/app/admin_model_catalog_override.go` | `357CFE0D5A3D6F529DADF10C0ADB1A7B2A0571057A958CF2F266F61CA2C41752` |
| `internal/app/model_catalog_override_projection.go` | `F22770709CEAC415080E308B6D44384E5B902107AFB56388FB0A6E60C2F61B66` |
| `internal/app/admin_model_catalog.go` | `6388403E5F1C2C0FD1DE8078CED26436650B8470318FA056E8AFF8DECA022B3F` |
| `internal/app/admin_settings.go` | `2D819376ADAFF7A94A6C0E91576F93AC51FE5CD70E011803CC1F134A4DC7AF30` |
| `console/src/api.ts` | `6B20CA7E2F3F736C142D9BC6921E6AEF3121C1FE555A4707AD48B24DF896177E` |
| `console/src/types.ts` | `2FA310B1C972BB5204902214F9693CEA8723AEFDF1BF7BBBEE3DA2D21757E380` |
| `console/src/pages/ModelCatalogPage.tsx` | `A50560FE1DD0AEDB18DDF80EA54DFC2DCF918294C79AD4458E7DBDA93409DBD8` |
| `console/src/pages/ModelCatalogOverrideEditor.tsx` | `2D1D3E7CF7748EFFA94CBC7214EBD786E2214CDC80D5A2BF6B4A7E8894BFE1F5` |
| `console/src/pages/modelCatalogOverrides.ts` | `313E8BA98C720CB89CF1CE6808DEC65AFD518D90BA4A3704B8CBF24E4EBB6E11` |
| `console/src/pages/modelCatalogPresentation.ts` | `EA3D995DBEA77E0AF96D8FDC64244D7F50711B2288EC930559C90F5963C2405C` |
| `scripts/l03_model_catalog_smoke.py` | `DB8FBE3209F4C6E0939527B7B1DE1CFD9794B777F0A17CBEA1C4131ABE2599CC` |

## 浏览器覆盖

16/16 场景为：桌面、390px 深色触屏目录、筛选、Key×模型×协议范围、首次失败、目录/观察/坏响应保留、迟到观察隔离、分页搜索、无效范围、冲突后显式重试与撤销、提交已落盘但确认未知、保存中阻止关闭、移动暗色价格与分档缓存价编辑、仅人工模型移动暗色入口。所有请求限于本机静态服务器和合成 API；只允许 `PUT /admin/model-catalog/override` 的合成写入，未访问外部网络。

## 判断边界

- 目录展示的人工事实不是模型配置或调用资格。未配置/未启用渠道数保持 0；真实代理仍以渠道、令牌、协议和运行时准入为准。
- 人工参考价不是厂商价、站点倍率、实际扣款或预算承诺；零价不证明免费，未知缓存价不补 0。
- 本轮未执行真实提供商目录、真实 CLI、付款账单、生产 MySQL/PostgreSQL、双实例、部署或长期观察；这些边界不能由本地合成测试替代。
- 未创建 commit、分支、推送或发布，既有脏工作树与其他任务证据保持原样。
