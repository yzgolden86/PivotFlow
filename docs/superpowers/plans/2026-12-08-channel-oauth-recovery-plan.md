# R06 · 渠道 OAuth 持久恢复实施计划

> 使用 executing-plans 与 test-driven-development；用户已授权常规自主设计/实施，单项深入验证和独立审查后再进入下一项。保留全部失败及最终证据。

**Goal:** Codex/Antigravity 已返回的刷新结果可恢复保存，未知兑换不重放，人工替换不被旧写覆盖。
**Architecture:** 同代次持久 claim、加密 pending、凭证 CAS、主库权威读取，凭证与附属更新分开；仅 metadata 方法禁止内部刷新。
**Tech Stack:** 既有 Go/SQLStore/AES-GCM/SQLite/MySQL/PostgreSQL、React/Node/Playwright，不新增依赖。
**Spec:** `docs/superpowers/specs/2026-12-08-channel-oauth-recovery-design.md`；总纲 R06/F04。

## Global Constraints

40 项个人主线，R06 完成后 8/40；阶段5和团队/储备不启动。单活动实例但覆盖两个 manager；不信任 Hybrid 副本作授权或兑换依据；所有私有 payload 加密，不泄漏到错误或诊断。已知结果只重试存储，未知结果不重兑。不使用真实凭证/上游，不推送/发版。

## Review Focus

1. claim 提交确认丢失、pending/CAS 提交实际成功但确认失败，不能重兑或假成功。
2. 人工替换/删除、元数据编辑、慢刷新和两个 manager 交错，不能覆盖新意图。
3. Antigravity 元数据内部401/到期不能越过 claim 再刷新；新凭证先保存。
4. 无 cipher/错误密钥、非法 pending、Hybrid 主库读取失败，必须明确失败且不调用上游。
5. 非轮换 refresh token 的已知续期、重启恢复、取消/迟到、错误脱敏和实际浏览器可恢复入口。

## Task 1 · 完成 R06 生命周期

**Files:** 新增 `internal/model/channel_credential_exchange.go`、`internal/storage/schema/channel_credential_exchanges.go`、`internal/storage/sql/channel_credentials.go`、`internal/storage/hybrid_channel_credentials.go`、`internal/app/channel_credentials.go` 及实际 DB/manager 测试；修改迁移/Store/transaction、两种 credential manager、Antigravity metadata-only service；按最终接口补管理 API/编辑器及浏览器脚本、门禁/文档，重建资源。

**Interfaces:** Store.GetOAuthConfig/ClaimChannelCredentialExchange/GetChannelCredentialExchange/SaveChannelCredentialExchangeOutcome/CompareAndSwapOAuthCredential/CompareAndSwapOAuthModels；私有 exchange 含 ID/generation/attempt/status/previous/pending/attemptedAt。候选只在数据库确认后发布；主库权威恢复，错误用稳定状态分类。

- [x] 建立真实行为 RED：一次性上游 + SQLite，覆盖保存失败、未知响应、元数据失败、人工替换、两个 manager；原始失败日志归档。
- [x] 实现持久表/加密记录/CAS/Hybrid 权威及故障测试；SQLite schema 重复迁移及渠道凭证恢复均通过。
- [x] 实现两种 manager 的有界恢复；Antigravity metadata-only，Codex 附属条件更新；聚焦 RED→GREEN。
- [x] 扩展正常/失败/取消/迟到/并发/写失败/重启矩阵、实际浏览器与全量回归、类型/lint/前后端构建；实际结果见 R06 验证记录。
- [x] 独立后端/UI审查各一轮；5项后端与1项UI Important 均真实 RED→GREEN；完整本地证据写入 `docs/research/2026-12-09/R06-verification.md`。提交前先核对所有交付文件与主工作区文档。

**Commands:** `go test -tags sonic ./internal/app -run '^TestR06' -count=1` 初期真实断言 FAIL，修复 PASS；存储/鉴权相关测试；`go test -tags sonic ./internal/... -count=1 -json`；`npm --prefix console test` / typecheck / build；静态 auth 测试；Go可执行构建；loopback实际浏览器。每次输出新证据路径，不因观察超时重启仍在运行的任务。


## 代次约束修正（实际失败驱动）

`generation-red.log` 证明按 token pair + expiry 作为 claim key，会被仅修改到期时间绕过未知兑换保护。改为 claim key 绑定认证种类 + refresh token；started/unknown 永不重兑。已完成且非轮换的 refresh token 只有在当前 access/refresh/expiry 仍精确匹配上次已确认结果时才可条件领取新 attempt；旧 attempt 的迟到写必须失败。显示元数据不参与该匹配。这样同时覆盖未知不可重兑与合法非轮换续期。

## 编辑器恢复合同

编辑器先通过 `GET /admin/channels/:id/oauth-recovery` 只读权威状态；只返回 ready/save_pending/metadata_pending/unknown/conflict 等白名单及操作许可，不返回 token。现有两种 refresh POST 增加 `recover_only:true`，此模式只恢复已知候选/附属信息，绝不领取新兑换 claim；无待恢复时确认当前已存状态即可。结果未知或页面等待超时先只读核对，不能自动重发刷新。

UI 沿用既有紧凑面板、主题与按钮；新刷新先明确确认，可在发送前取消。等待、失败与重新打开均保持可读恢复入口，卸载和迟到响应不改新页面，不将凭证写入 URL/浏览器持久存储。额度读取改为明确点击，防止打开编辑器的辅助读取隐式发起兑换；编辑器草稿不因恢复结果自动重置。
