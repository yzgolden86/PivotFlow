# F13 模态空数组投影补验

2026-12-15，Asia/Shanghai。[总账](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)仍为 **37/40**。本批是 [2026-12-14 审查修复](../2026-12-14/review-fixes-verification.md)中 F13 的尾部补验：首轮修复已覆盖人工覆盖记录及其最多 10 条历史，但模型事实的克隆与覆盖投影仍会把显式空模态数组重新变成 `nil`，导致目录 JSON 输出 `"value":null`。

## 根因与修复

1. `internal/model/model_catalog_fact.go` 的 `cloneCatalogFieldSlice` 使用 `append([]string(nil), ...)`，会把非 `nil` 的空数组变成 `nil`。
2. `internal/app/model_catalog_override_projection.go` 复制显式输入/输出模态覆盖时也使用 `append([]string(nil), ...)`，已保存的 `unknown`/`unsupported` 覆盖（`value: []`）投影后再次变为 `null`。

最小修复：

- 克隆仅在原切片非 `nil` 时复制，保留 `nil` 与空数组的区别；旧未知事实的 `null` 行为不变，显式空数组保持 `[]`。
- 显式人工模态覆盖始终投影为非 `nil` 数组，因此 `unknown`/`unsupported` 在目录响应中输出 `[]`。
- 控制台协议仍同时接受数组和旧 `null`；`known` 模态为空或 `null` 仍被后端与前端拒绝。

## RED/GREEN 证据

新增回归：

- `TestCloneModelCatalogFactsPreservesEmptyModalityArrays`（`internal/model/model_catalog_fact_test.go`）
- `TestApplyModelCatalogOverridesPreservesEmptyModalityArrays`（`internal/app/model_catalog_override_projection_test.go`）

通过 `-overlay` 恢复修复前两处复制实现后，目标测试真实失败，输出保留在 `.superpowers/f13-modality-projection-20261215/red.txt`：

- `model_catalog_fact_test.go:68: unknown input empty modality became nil`
- `model_catalog_override_projection_test.go:119: existing-model input empty override modality became nil`

恢复当前修复后，同一目标组合通过，日志为 `.superpowers/f13-modality-projection-20261215/green-targeted.txt`。

## 门禁结果

| 检查 | 结果 | 证据 |
| --- | --- | --- |
| F13 定向 RED | 两项预期失败（overlay 恢复旧实现） | `.superpowers/f13-modality-projection-20261215/red.txt` |
| F13 与目录定向 GREEN | `internal/model`、`internal/app` 通过 | `.superpowers/f13-modality-projection-20261215/green-targeted.txt` |
| 全仓 Go | `go test -p 2 -tags sonic ./... -count=1 -timeout 25m -json` 退出 0；**7,178 通过、7 跳过、0 失败**；43 包通过、5 个无测试包 | `.superpowers/f13-modality-projection-20261215/go-all.jsonl`、`run.json` |
| Go 静态检查 | `go vet -p 2 -tags sonic ./...` 退出 0 | `.superpowers/f13-modality-projection-20261215/go-vet.log` |
| 控制台 L03 定向 | 15/15 通过 | `.superpowers/f13-modality-projection-20261215/console-l03.txt` |
| 文档校验 | `pwsh -NoProfile -File scripts/validate_docs.ps1` 通过 | 本次运行输出 |

## 边界

- 本批只改模型事实克隆/投影与回归测试，不改变模型配置、令牌准入、路由、协议转换、预算或计费。
- 测试使用隔离 SQLite、合成数据与本地构建资源；真实提供商、账单、生产 MySQL/PostgreSQL、部署及长期观察仍未验证。
- 未停止或重启 O08 长测、服务与本地预览；主线仍为 37/40，G02、L02、O08 保持未完成边界。
