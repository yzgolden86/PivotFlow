# L03 模型能力、来源与价格目录验收收口

日期：2026-12-13。范围：[只读目录验证](../2026-12-12/L03-model-capability-catalog-verification.md)、[人工覆盖验证](../2026-12-12/L03-metadata-overrides-verification.md)、[产品总账](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)。

## 状态

对 L03 总纲四条验收逐项复核后，未发现新的本地实质缺口。两个既有子批已经共同覆盖交付范围，本轮补跑当前工作树的定向回归通过；L03 按本地交付与验收完成，主线从 **33/40 更新为 34/40**。真实提供商、付款账单、生产数据库/部署和现场观察继续作为独立边界保留，不被本地合成证据替代。

## 逐条验收核对

| 验收条目 | 实现与证据 | 结论 |
| --- | --- | --- |
| 同组不同变种的能力/价格可区分 | 目录以完整、大小写敏感的模型名作为身份；只有显式 alias group 才建立统一名关系，未映射变种不合并官方事实或价格。`TestProjectModelCatalogKeepsUnmappedVariantsSeparate`、`TestProjectModelCatalogMapsAliasMemberWithoutSharingOfficialFacts`、`TestProjectModelCatalogUsesExplicitAliasOnly` 与存储层 `TestModelCatalogOverrideRejectsStaleRevisionAndKeepsExactVariantsSeparate` 覆盖。 | 通过 |
| 未知价不变免费，未知能力不变支持 | 未知价格保持空值并序列化为 `null`，不写 0；未知能力保持 `unknown`，只有已知且非旧值的能力进入当前能力筛选。`free_only` 只匹配已知/旧值且 token 参考价为零的记录。`TestProjectModelCatalogUnknownPriceDoesNotSerializeAsZero`、`TestProjectModelCatalogMarksMissingPriceUnknown`、`TestAdminModelCatalogReportsUnknownPriceForConfiguredOnlyModel`、`TestProjectModelCatalogExposesStaticSourceAndStaleMetadata` 与控制台 `l03ModelCatalog.test.ts` 覆盖。 | 通过 |
| 上游价目、厂商参考、实际已记录金额不混用 | 目录中的 `models.dev` 快照和控制台标签明确为“厂商参考价”，人工覆盖明确为“人工参考价”；目录说明要求与站点价目、倍率及实际已记录金额分别核对。覆盖不进入结算、预算、授权或路由，实际请求金额仍由既有请求/结算链路记录。 | 通过 |
| 目录故障不阻塞代理或扩大可调用清单 | 代理转发路径不读取模型目录；管理员目录读取只复用既有准入/路由计算，不探测上游、不解密凭证、不推进游标，也不修改 `/v1/models`、令牌白名单或渠道候选。同步失败保留上一份有效目录。`TestAdminModelCatalogScopeMatchesRouteDiagnosticsWithoutExternalRequests`、`TestAdminModelCatalogReadsWithoutOpeningCredentials`、`TestModelCatalogSyncInvalidResponseKeepsLastGoodCatalog` 覆盖。 | 通过 |

## 本轮定向回归

| 检查 | 命令 | 结果 |
| --- | --- | --- |
| 模型与存储 | `go test -tags sonic ./internal/model ./internal/storage -run 'TestCatalogOverride\|TestModelCatalogOverride\|TestCloneCatalogOverrideRecord' -count=1` | 两包通过 |
| 应用目录与覆盖 | `go test -tags sonic ./internal/app -run 'TestAdminModelCatalog\|TestProjectModelCatalog\|TestApplyModelCatalogOverride\|TestCatalogZeroReferenceFilter\|TestModelCatalogSync\|TestApplyModelCatalogOverrides' -count=1` | app 包通过 |
| 控制台 L03 | `node --test src/pages/modelCatalogPresentation.test.ts src/pages/modelCatalogOverrides.test.ts src/pages/l03ModelCatalog.test.ts` | 13/13 通过 |

既有完整门禁仍以人工覆盖验证记录为准：全仓 Go 6,736 通过/6 跳过/0 失败、console 721/721、typecheck、vet、前后端构建及构建资源浏览器 16/16 通过。L04/L06 之后的全仓 Go 40 包通过记录也表明本轮相关包未回归。

## 边界

- 未执行真实提供商目录、真实 CLI、付款账单、生产 MySQL/PostgreSQL、双实例、部署或长期观察；这些不能被本地合成测试替代，也不属于 L03 四条本地验收的替代证据。
- 目录展示的人工事实不是模型配置或调用资格；厂商参考价不是站点倍率、实际扣款或预算承诺。
- 本轮未提交、推送、发布或访问真实上游；保留既有脏工作树和其他任务证据。

## 2026-12-15 后续补验

F13 审查修复继续补齐模型事实克隆与人工模态覆盖投影：显式 `unknown`/`unsupported` 模态在目录响应中保持非 `nil` 数组（`[]`），旧未知事实的 `null` 保持兼容，`known` 空值或 `null` 仍被拒绝。定向 RED/GREEN 与全仓 Go 7,178 通过、7 跳过、0 失败及 vet 通过，详见 [F13 模态空数组投影补验](../2026-12-15/F13-modality-projection-verification.md)。本补验不改变 L03 四条验收结论和主线 37/40。
