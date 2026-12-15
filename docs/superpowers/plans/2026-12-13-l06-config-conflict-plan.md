# L06 配置冲突检测与变更追踪实施计划

日期：2026-12-13。设计：[L06 设计](../specs/2026-12-13-l06-config-conflict-design.md)。总账：[产品总纲](2026-12-07-product-polish-master-plan.md)。

## 基线

- 分支 `feat/personal-experience-20261207`，HEAD `42347b3e273311271c5a80792831531ad2866ab1`。
- 主线累计 32/40；保留现有脏工作树，不提交、推送、部署或访问真实上游。
- 复用 R06 的 OAuth 模型 revision、L03 的精确 CAS、R01 的同范围一致性原则和现有配置事务。

## 步骤

1. **存储契约**：为 channels 增加持久 `config_revision` 与增量迁移；Config 返回 revision；条件更新返回冲突 sentinel；渠道/Key/站点投影配置变化递增 revision。
2. **设置契约**：管理员设置增加值指纹 revision；单设置、重置和批量接口支持 expected revision；批量冲突整批回滚且响应不含值。
3. **渠道 API**：解析 `expected_revision`，把渠道、模型、Key 与人工接管写入同一配置事务；409 返回脱敏字段类别。
4. **控制台**：类型和 API 携带 revision；渠道编辑器和设置页显示冲突面板，支持保留草稿重核或载入最新值，阻止旧 revision 自动重放。
5. **深度验证**：SQLite 迁移/重启、并发条件写、站点同步冲突、设置批量回滚、秘密不泄露、Hybrid 与浏览器行为。
6. **归档**：更新验证记录、总账和机器可读证据；只有所有门禁与审查关闭后才记为 33/40。

## 测试关口

- 存储目标：迁移旧库默认 revision、条件更新零行冲突、成功递增并持久化、Key 操作递增、站点投影递增。
- App 目标：双保存 409 且无覆盖、人工接管保留、设置批量部分冲突全部回滚、reset/单保存版本校验、响应秘密扫描。
- Console 目标：revision 序列化、冲突解析、保留草稿/载入最新行为、无关字段草稿不丢失、移动端布局。
- 最终：定向 Go、全仓 `go test -tags sonic ./...`、vet、Go/console 构建、console 全量测试、typecheck、合成浏览器和 `git diff --check`。

## 覆盖边界

真实 MySQL/PostgreSQL 实例、多实例部署下的数据库隔离级别表现、真实站点自动同步、长时间并发压力和生产回滚不在本地合成通过范围内。
