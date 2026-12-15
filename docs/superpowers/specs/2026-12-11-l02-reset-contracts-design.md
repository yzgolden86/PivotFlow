# L02 reset 解析与有界冷却契约

日期：2026-12-11。依据：[L02主线](../plans/2026-12-07-product-polish-master-plan.md)、[既有协议审计](../../research/2026-12-11/L02-existing-protocol-contract-audit.md)。本批处理已定位的 reset 输入缺口，不改变协议候选、认证、计费或客户端重放规则。

当前 `parseStructuredCooldownUntil` 先将不可信 int64 秒数乘以 `time.Second` 再钳制，可能溢出为过去或短时刻；Codex `retry after` 有同类问题。Gemini `retry in` 和明确北京时间的相对 reset 未经过已有一小时钳制。标准 reset 头仅支持 Unix 秒，遗漏已核对 Anthropic 文档规定的 RFC3339 与 OpenAI 常见 duration 形状。先用公开分类结果重现，再最小修复。

## 方案与范围

采用已有 classifier 内的小型解析辅助函数与 `ClampUpstreamResetTime`。全部重写冷却策略会改变既有重试作用域；引入外部解析库没有必要。延续用户按文档自主推进的授权，作者裁定沿用当前工作区和既有一小时上限，不新建分支、不提交、不连接真实上游。

- 正整数相对秒数先在整数域与 3600 比较，再转换为 duration；大于上限的有效 int64 取 `now + 1h`。负值、零、无法表示的数值保持无精确 reset，使用既有后备策略。
- Gemini 的合法正 duration 保留纳秒精度并钳制；Codex 文案秒数同上；含“北京时间”的相对 reset 在东八区解释后钳制。
- Anthropic requests/tokens/input-tokens/output-tokens reset 接受明确时区的 RFC3339，兼容已有 Unix 秒；不将无时区日历时间猜成部署时区。`x-ratelimit-reset-requests` / `x-ratelimit-reset-tokens` / `x-ratelimit-reset-project-tokens` / `x-ratelimit-reset` 兼容既有 Unix 秒并接受正 duration。
- Unix 秒在构造 `time.Time` 前先比较上下界，避免极大整数导致时间内部溢出。所有精确未来值上限一小时，过去/零/负数/坏值跳过。
- 保持 unified → requests → tokens → input-tokens → output-tokens → x-requests → x-tokens → x-project-tokens → x-reset 的明确优先级；同一头的多个值按列表顺序取首个有效未来值。标准 `Retry-After` 仍按已有分类提示使用，本批不引入新的账号/Key作用域推断。
- 明确 `DAILY_LIMIT_EXCEEDED` 的次日本地午夜是既有策略例外，本批不改；1308/1310无时区原文仍沿用历史 `time.Local`，不宣称已知真实上游时区。

## 验收与证据

测试通过真实 `classifyHTTPResponseWithMetaAt` 和 `cooldown.Manager` 消费结果，固定整数溢出、上限、短时保留、格式/时区异常、头优先级、重复值回退及非429不受影响。新增脱敏夹具明确标记为合成输入，附来源/本地版本身份；不是 CLI 或站点实测记录。已有取消、已输出不重放、协议拒绝、重定向和 WS 生命周期回归要实际重跑。

独立审查补充：现有数据库以整数秒保存冷却截止。精确未来的渠道/Key/模型截止写入时必须向上取整至下一秒，整秒保持原值，已过期值不因取整复活；不改通用时间序列化或数据库列。分类仍保留精确纳秒，持久值比声明晚小于一秒，保证不提前恢复。用真实`Decide → ApplyEffect → store → filterCooledChannelsAt`和固定观察时刻证明亚秒尾部仍不可选、其它模型可选、到持久截止后恢复；无阻塞sleep。

独立只读审查后运行全仓 Go 与 vet/build；本批没有前端改动，沿用已完成L01的707项前端证据，不重复前端构建。本批不采纳上游产品代码，不改 CLIProxy 固定提交；L02整体及总账31/40保持未完成，真实CLI版本与站点矩阵仍有明确缺口。
