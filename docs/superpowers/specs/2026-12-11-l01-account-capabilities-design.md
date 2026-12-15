# L01 · 账号能力与凭证恢复说明设计

日期：2026-12-11。依据：[主计划 L01](../plans/2026-12-07-product-polish-master-plan.md)、[已有能力审计](../plans/2026-12-11-l01-existing-capabilities-audit.md)。本子任务属于已授权主线的局部交付，不能代表原生资产/签到重置等 L01 全部完成。

## 目标与方案

在现有“凭证”编辑器内说明账号究竟能做什么、当前恢复证据是什么、下一步如何安全处理。采用管理员按账号 GET 的局部快照，复用 adapter 声明和本地持久凭证恢复记录。列表不额外查询每个账号；打开编辑器仅作只读查询。

把静态平台矩阵继续写死在前端容易与真实适配器分歧；把能力查询嵌入全量 inventory 会增加所有列表的存储读取。本次选独立端点及独立加载组件，局部失败时既有手工编辑/验证仍可用。

## 后端合同

新增 `GET /admin/site-accounts/:id/capabilities`，沿用管理认证，明确拒绝普通 Token 身份。只读取账号、关联站点、内存 pending 摘要和数据库兑换状态；解密只在本地，禁止调用任何 provider 网络方法、领取兑换、写回或补存。

固定 DTO：账号/站点 ID、规范 provider ID、生成时间、activation（enabled/site_disabled/account_disabled）、六项能力（models/balance/announcements/server_checkin/browser_checkin/credential_refresh），每项 state 为 supported/unsupported/unknown/requires_browser，source 为 adapter_declaration/credential_type/site_observation/local_credential/unknown，站点观测可带 observed_at。supported 表示可尝试，不等于实际授权/探测成功。

纯模型 Key 的余额/公告/服务端签到与续期均 unsupported；未知 provider 保持 unknown。服务端签到还受已观测 disabled/unavailable/turnstile 约束，没观察到的接口不能显示已确认可用。手动停用保留，不改变能力或启停。

credential 固定 state、expiry_state、expires_at；锁定/解密失败/缺失明确区分。recovery 仅固定枚举（none/replace_credentials/refresh_available/exchange_unknown/save_pending/rate_limited/user_id_required/browser_required/unsupported/unknown）和白名单 error_code，可带已持久化 retry_after_at。读取失败变 unknown；pending 优先仅补存，started/unknown 禁止盲重兑，已拒绝的限流保留冷却。401/403 类 expired 仅表示认证被拒绝，不推断一定自然到期。

DTO 不含密文、token hash、generation、attempt ID、凭据值、上游消息、私有 URL、账号标签或数据库错误原文。原生资产/上游实际重置时间尚无证据，本子任务不虚构或改写既有余额/时区。

## 前端合同

新增独立 `AccountCapabilities` 组件，嵌入既有 `CredentialUpdateView`，实际渲染中文能力与下一步，区分声明和观察。八秒有界读取，关闭/切换账号取消，迟到结果不跨账号显示；错误仅在本组件提示并可重试，不阻止既有手工恢复。不在 URL/localStorage 保存秘密，不新增自动探测或任何 POST。

## 验收

五类真实 adapter 声明、模型 Key、无/有刷新凭证、失效/锁定、pending/unknown/rejected、手动停用、多账号/权限/404/读故障均行为测试；读取前后持久状态一致，所有网络入口使用会失败的计数夹具证明未被调用。前端实际组件渲染/读取生命周期测试、console/typecheck/build、相关 Go/全仓门禁、独立审查及局部浏览器验收分别记录。不得以短测或准备文档勾选 L01 全项。
