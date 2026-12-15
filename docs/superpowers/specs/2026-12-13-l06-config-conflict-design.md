# L06 配置冲突检测与变更追踪设计

日期：2026-12-13。范围：[产品总账](../plans/2026-12-07-product-polish-master-plan.md)中的 L06。

## 目标与边界

渠道编辑器、模型统一映射和关键系统设置在并发保存、站点自动同步或其他窗口修改后，不得静默覆盖较新的配置。保存请求携带打开编辑器时看到的 revision；服务端在事务内校验并条件写入。冲突返回 `409`、当前 revision 和脱敏字段类别，控制台保留用户草稿，要求先重新核对版本。

本轮只处理个人管理面配置一致性，不改变令牌权限、路由选择、计费和上游请求语义。秘密字段不进入 revision、不希望出现在冲突响应或差异展示中。

## 渠道 revision

- `channels` 增量新增 `config_revision BIGINT NOT NULL DEFAULT 1`。新渠道从 1 开始，迁移旧行也以 1 作为已存在版本。
- 渠道配置、模型映射、API Key 元数据/启停和站点投影的可见配置变化递增 revision；冷却、健康检查、余额等运行观察不递增。
- `Config` 返回 `revision`；编辑器保存增加可选 `expected_revision`。旧调用方不携带时保持兼容，控制台编辑器始终携带。
- 条件更新使用 `WHERE id=? AND config_revision=?`，并在同一语句递增 revision。零行更新映射为 `ErrConfigRevisionConflict`。
- 完整编辑器保存把渠道、模型、Key 重建/元数据和人工接管标记放入同一配置事务。先校验 revision，再写入；任何一步失败全部回滚。
- OAuth 模型仍保留既有 `oauth_model_revision` 专用保护；它和渠道 revision 分别表达 OAuth 凭证/模型生命周期与通用编辑器配置状态。

## 设置与模型映射 revision

- 设置 revision 是不透明 SHA-256 指纹：`SHA-256(key + NUL + value)`。不新增秘密，不依赖秒级 `updated_at`。
- 管理员设置 DTO 增加 `revision`。批量保存使用 `{values, expected_revisions}`；单设置保存和重置也可携带 `expected_revision`。
- 批量保存在一个配置事务中逐项比较 revision，并使用精确值 CAS 更新。任一冲突使整批回滚，返回 `409`、`changed_keys` 和仅含 revision 的 `current_revisions`。
- 旧的纯 map 批量请求继续接受，作为无版本兼容路径；控制台新请求始终使用带版本信封。
- `model_alias_groups`、路由/超时/容量等关键设置共用该机制；模型别名自动清理通过普通设置写入时自然改变指纹。

## 冲突响应与界面

- 渠道冲突响应只包含 `current_revision`、`current_updated_at` 和字段类别（如名称、地址、模型、Key、路由限额），不回显 Key、OAuth 凭证、代理凭据或请求正文。
- 设置冲突只返回变更键和当前 revision，不回显值；控制台重新读取设置后使用已授权的设置列表展示当前非秘密值。
- 控制台收到冲突时不自动重放保存，也不立即覆盖草稿：
  - “保留草稿并核对最新版本”更新基线 revision，保留用户正在编辑的值；再次保存代表用户明确接受覆盖差异。
  - “使用最新配置/最新值”丢弃冲突字段草稿并载入服务端值。
- 移动端冲突提示位于编辑器/保存栏可见区域，键盘可操作，不产生文档级横向滚动。

## 验收

- 真实 RED→GREEN：
  - 两个编辑器持有同一 revision，第一个保存成功，第二个得到 409 且数据库保持第一个结果；
  - 站点同步或 Key 启停在编辑器打开后改变 revision，旧草稿不能覆盖；
  - 批量设置中任一 revision 过期时整批不落库；
  - 恢复冲突前草稿必须先核对新 revision，旧 revision 仍被拒绝；
  - 冲突响应和浏览器文案不含 Key、OAuth 凭证或其他秘密；
  - 人工停用、手动接管和 OAuth 专用模型保护保持。
- 覆盖 SQLite 增量迁移、旧行默认 revision、重启后持久化、Hybrid 主库权威读取和配置事务回滚。
- 全仓 Go、vet、前后端构建、console 测试、类型检查及合成浏览器冲突流程通过。真实 MySQL/PostgreSQL、真实部署和长期并发压力另验。
