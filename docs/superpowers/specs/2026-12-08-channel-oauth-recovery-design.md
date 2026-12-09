# R06 · 渠道 OAuth 持久轮换与恢复设计

依据总纲 R06/F04，R05 已本地提交 `504e8fd`，累计 7/40。当前只实施 R06。用户已授权按既有架构自主完成设计、编码和深入测试，以下为实现者选择。

## 目标与现状

Codex 与 Antigravity 的刷新返回值必须先可靠保存，再更新附属元数据。当前仅有进程内 singleflight 与无条件 UpdateOAuthCredential；重启会丢失待存结果，两个 manager 会重复兑换，人工替换会被旧结果覆盖。Antigravity 的 CompleteCredential 还可能在内部再次刷新，不能在持久兑换合同外调用。

## 方案及取舍

采用独立 `channel_credential_exchanges` 私有表，唯一键为渠道和凭证代次。代次由认证种类与 refresh token 散列，忽略显示元数据与 expiry，防止修改过期时间绕过未知兑换保护。已确认 complete 的非轮换 refresh token，只有当前 access/refresh/expiry 精确匹配上次已确认结果时才能条件领取新 attempt；迟到旧 attempt 不得覆盖。进程 singleflight 继续减少同实例竞争，持久 claim 才决定能否发出刷新请求。丢失 claim 确认时不发送 HTTP；started/unknown 不自动重兑，无过期抢占。

存储接口提供权威渠道读取、持久 claim/get/outcome、OAuth 凭证 CAS 和仅修改模型字段的元数据条件更新。Hybrid 均读写远端主库；本地副本只能作为普通页面缓存，不能证明可兑换。恢复记录旧/新 payload 复用现有 AES-GCM 主密钥加密，未配置 cipher 时拒绝建立兑换记录，不允许明文 pending。字段 json:"-"，不进入普通列表、导出或诊断。

HTTP 返回并完成协议校验后，先将唯一候选放入进程 pending，再保存加密 outcome，再 CAS 原凭证。确认丢失独立有界读回：候选已发布则成功；旧值仍在只重试同一候选存储；其他值为冲突，不能覆盖人工凭证。若所有保存均失败且进程退出，只能保留 started 的未知状态，明确重新认证，绝不声称已保存。重启若有 pending 则只补存，不再发 HTTP。

管理员人工替换继续使用明确的替换入口，其写入使旧 CAS 失败；旧 manager 每次从权威存储确认 payload，不能用渠道 ID 缓存覆盖新身份。Codex 模型协调只更新模型/计划相关字段，带凭证与当前模型快照条件；附属失败明确“凭证已保存，元数据待恢复”，下次重试只修附属数据。Antigravity 新增只读取元数据的方法，绝不在内部兑换；元数据失败保留已保存的新凭证。

## 深入验收与边界

先通过实际 SQLite、真实 manager 与 loopback 一次性上游复现保存失败后重复兑换、响应丢失重兑、元数据失败丢结果、人工替换被覆盖。再覆盖 cipher 明文缺失/密文不可解、claim/提交确认丢失、两个 manager、取消与迟到、关闭重开数据库、非轮换 refresh token、已知结果只补存、元数据写失败与人工编辑。新增状态必须有脱敏用户提示和实际浏览器恢复验证。完整 Go、console/auth、类型、构建与独立审查闭合后才计 8/40 并开始 R07。

仅使用合成数据；不操作真实 OAuth、不调用真实模型、不部署或推送。真实 MySQL/PostgreSQL、race、现场和 72 小时/7 日分别记录。授权码首次导入/网页登录的完整持久化不在本项刷新合同中，不借此声称第三方永不撤销或永久续期。


## 代次约束修正（实际失败驱动）

`generation-red.log` 证明按 token pair + expiry 作为 claim key，会被仅修改到期时间绕过未知兑换保护。改为 claim key 绑定认证种类 + refresh token；started/unknown 永不重兑。已完成且非轮换的 refresh token 只有在当前 access/refresh/expiry 仍精确匹配上次已确认结果时才可条件领取新 attempt；旧 attempt 的迟到写必须失败。显示元数据不参与该匹配。这样同时覆盖未知不可重兑与合法非轮换续期。

## 编辑器恢复合同

编辑器先通过 `GET /admin/channels/:id/oauth-recovery` 只读权威状态；只返回 ready/save_pending/metadata_pending/unknown/conflict 等白名单及操作许可，不返回 token。现有两种 refresh POST 增加 `recover_only:true`，此模式只恢复已知候选/附属信息，绝不领取新兑换 claim；无待恢复时确认当前已存状态即可。结果未知或页面等待超时先只读核对，不能自动重发刷新。

UI 沿用既有紧凑面板、主题与按钮；新刷新先明确确认，可在发送前取消。等待、失败与重新打开均保持可读恢复入口，卸载和迟到响应不改新页面，不将凭证写入 URL/浏览器持久存储。额度读取改为明确点击，防止打开编辑器的辅助读取隐式发起兑换；编辑器草稿不因恢复结果自动重置。
