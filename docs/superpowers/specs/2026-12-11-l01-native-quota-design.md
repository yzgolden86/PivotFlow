# L01 原生额度与重置说明设计

日期：2026-12-11。来源：[固定源码审计](../../research/2026-12-11/L01-native-asset-source-audit.md)。延续用户已授权的按文档连续实施，不重新请求执行方式；实现、验证及独立审查均在现有分支完成，不提交或发布。

## 目的与方案

管理员在账号编辑器看到独立的原生额度、观察来源/时间和新旧状态，并明确区分本地签到调度时区与尚未证实的上游实际重置时间。旧余额和历史的USD折算口径保持原有行为，原生事实绝不由余额反乘得出。

考虑过仅在provider内存保存、在账号通用更新中附带字段、通过既有结果journal/receipt保存三个方案。采用最后一个：它与已确认业务事实共用原子提交、确认丢失和重启恢复；通用账号更新容易被旧快照覆盖，内存无法恢复。单独的最新事实表避免重写所有账号投影和既有迁移列。

## 契约

- 仅New API adapter采集成功`/api/user/self`中真正存在的整数JSON token `data.quota`。有效范围为`[-9007199254740991,9007199254740991]`，零和负数有实际字段才有效。缺失/null/字符串/小数/指数表示/越界保持unknown；严格读取原始JSON token，不能先转float再判精度。
- `model.SiteNativeQuota`包含`quantity:int64`、`unit:"quota"`、`source:"api_user_self.quota"`、`protocol:"newapi_self_quota_v1"`。protocol指本地解析合同，不证明实际部署版本；研究来源仍是固定提交。AnyRouter/Veloera/Sub2API没有本次固定语义证据，不继承该事实。
- `provider.AccountSnapshot.NativeQuota`及`model.SiteOutcome.NativeQuota`为可选指针。事件JSON新增字段使用`omitempty`并置于原结构尾部；旧事件无该字段时字节、顺序和SHA256不变。
- 新表`site_account_native_quotas`以账号为主键，记录nullable quantity、unit/source/protocol、`observed_at`和`checked_at`。每个balance/refresh/sample结果更新最大checked_at；成功且有原生值才更新更晚observed_at及事实。失败/缺字段不清旧值；乱序不能回退；迟到有效旧值可成为已知但过期事实。
- 新事实写入、余额/任务投影和receipt在同一事务。任何写失败整体回滚；重放只执行本地SQL。混合存储读取主库，禁止从异步副本推断已保存。
- 管理员能力GET追加可选`native_asset`与`checkin_reset`，始终只读本地。native_asset状态为unknown/current/stale/unavailable；无事实unknown，读库失败unavailable。已知事实超过24小时、未来时间或checked_at晚于observed_at为stale；current只表示最近观察完整，不保证实时余额或付款资产。
- DTO仅投影白名单事实，不输出凭证、原文错误、URL或账户标签。未知provider仍可显示本地调度/未知资产；不因解密失败隐藏已存事实。
- checkin_reset只提供`state:"unknown"`、`source:"unknown"`及`local_timezone`；IANA配置失败时准确标明现有UTC+08:00回退。上游实际reset保持未知，不生成午夜或next_reset_at。
- 前端沿用原局部GET、8秒超时、取消和迟到保护。新增字段缺省时兼容旧响应并显示未知，字段存在但结构/枚举/数值不合法则走现有局部错误。零显示0额度；不添加美元、人民币符号或推断付款资产/兑换率。

## 验收与边界

先写测试并观察缺实现失败，再实现：原始字段精度、旧payload固定hash、事务回滚、重启/ACK丢失、乱序/缺失/失败保留、混合主库读取、刷新和采样传播、只读GET与实际渲染。完成目标测试、全仓Go/vet、console/typecheck/build、构建资源合成浏览器和独立审查后更新总账。

本次不新增status探测，不猜其它平台单位，不将quota_awarded并入余额，不将净值描述为收支或收入。不连接实际上游、生产或真实外部数据库。L01总完成状态在该批验证后再逐条核对，不以研究记录计数。
