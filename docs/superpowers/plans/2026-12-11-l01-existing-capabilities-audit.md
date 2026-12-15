# L01 · 现有能力与下一批缺口核对

后续状态：以下是实施前缺口。三批已在[原生额度最终验收](../../research/2026-12-11/L01-native-quota-verification.md)收口，L01本地累计31/40；来源不足的平台/部署/付款资产/实际上游reset保持未知，未扩大现场验收。

日期：2026-12-11。关联：[主线 L01](2026-12-07-product-polish-master-plan.md)。本文件保留实施前的源码核对；后续账号能力与恢复说明已进入[子交付验收](2026-12-11-l01-account-capabilities-plan.md)。原生资产/重置时间及真实站点版本仍未核验，L01整体未完成，不增加完成率。

## 已有实现，后续直接复用

下表来自当前 `internal/site/provider` 实现的 `Capabilities()`，是适配器声明，不是某个部署/某个账号已经实际支持的保证。纯模型 API Key 的账户能力仍需进一步收窄。

| 适配器 | 声明余额/模型/公告 | 声明服务端签到 | 凭证路径 | 可复用代码 |
| --- | --- | --- | --- | --- |
| New API family | 均声明支持 | 声明支持，实际还受 status/Turnstile 约束 | 账号登录、访问令牌、Cookie、模型 Key | `newapi.go`、`newapi_credential_recovery_test.go`、`checkin_method_test.go` |
| AnyRouter | 均声明支持 | 声明支持；另有浏览器辅助 | 同 New API family | `anyrouter.go`、`platforms_test.go`、`checkin_status_test.go` |
| Veloera | 均声明支持 | 声明支持，复用状态发现 | 同 New API family | `veloera.go`、`account_identity_test.go` |
| Sub2API | 均声明支持 | 不支持 | JWT access/可选 Refresh Token，或仅模型 Key | `sub2api.go`、`sub2api_credential_lifecycle_test.go` |
| OpenAI compatible | 仅模型 | 不支持 | 仅模型 Key | `openai_compatible.go`、`openai_compatible_test.go` |

- `ProviderCapabilities`、`DetectionResult` 和可选 `CheckinMethodProvider` 已存在；站点探测已返回探测能力，不应再建立另一套写死的平台注册表。
- `site_credentials.go` 已有账号级持久租约、兑换 claim/pending、凭证代际条件保存、确认丢失恢复。无证据时不能盲目重复 Refresh Token 兑换。
- `site_credential_lifecycle_test.go` 已覆盖验证不持久化、到期恢复、恢复次数与限流；`site_provider_account_test.go` 已覆盖纯模型 Key、人工替换、一次反应式刷新、模型探测和路由 Key 局部失败。
- `AccountsPageV2.tsx` 已有“凭证”按钮、验证后保存与可选浏览器资料入口；`credentialEditor.ts` 绑定账号/输入/响应代际。后续应补准确下一步，不重新制造第二套编辑器或默认要求插件。
- `CheckinMethod` 已区分 unknown、available、disabled、turnstile、unavailable；不知道不等于禁用，浏览器辅助不等于服务端可签到。R07 的已知结果补存和未知 POST 不盲重发必须保留。

## 仍需交付的缺口

1. **稳定、按账号收窄的能力矩阵。** 现有 DTO 主要属于探测结果，前端 `siteCredentials.ts` 仍按平台名字决定选项。下一批从真实 adapter 声明、凭证类型、已观测 checkin method 推导只读能力；读取不能发上游探测，也不能把浏览器辅助或适配器的静态能力当作账号已经验证。
2. **认证拒绝与恢复动作的结构化解释。** provider 已有 CodeExpired/Unsupported/BrowserRequired/RateLimited 和 HTTP status。当前多个 401/403 路径使用 expired，不能进一步假称真实原因一定是自然到期。下一批保留原始分类证据，按有/无刷新能力、兑换结果未知、模型 Key、用户 ID 缺失区分“仅重试保存、手工替换、打开上游、等待限流”等动作；不把未知认证拒绝写成已知到期。
3. **原生资产单位和来源。** `AccountSnapshot` 目前只有 Balance/Currency；New API、Veloera、Sub2API 的既有路径返回 USD 或做固定 quota 换算，不能据此宣称原生币种、积分/配额、付款资产与用量单位已区分。新增事实必须包含来源、观察时间、单位与转换证据；没有上游版本夹具时保持 unknown，不能改写既有余额历史或把未知价格视作免费。
4. **重置时间的证据。** 当前 Site/Account 的 Timezone 和 checkin method 不构成上游实际签到重置时刻的证明。需要区分用户配置的调度时区和上游明确发布的 reset 时区/时刻；缺失保持未知，不推断为午夜。
5. **探测局部结果。** 复用既有限流/请求预算和任务结果；故障时保留旧模型事实及来源，成功的局部信息仍可查看。不引入自动停用，不改变用户手工启停意图。

## 下一批验收先行顺序

1. 服务端能力/恢复 DTO 的无网络读取测试：五个适配器、模型 Key、无刷新凭证、拒绝/未知/限流、手动停用与多账号隔离；管理员可读，普通 Token 不扩大权限，序列化不包含秘密。
2. 既有 provider 契约夹具补齐：真实 401、HTML challenge、缺用户 ID、无签到端点、模型读取失败保留既有模型；已有同类用例先复用，新增只覆盖缺失合同。
3. 控制台实际渲染能力与下一步测试，复用原凭证编辑器；新局部请求失败不拖垮整页，不发未经点击的探测/兑换/签到。
4. 原生资产/重置事实另列独立子任务，先用固定可追溯版本样本锁定来源、未知值、单位和观测时间，再实现持久化/展示；本轮不凭猜测添加上游字段。

账号能力与恢复说明已补齐[短设计](../specs/2026-12-11-l01-account-capabilities-design.md)和[逐项 TDD 计划](2026-12-11-l01-account-capabilities-plan.md)，新增只读端点和编辑器局部面板；原生资产/重置事实仍按第4项独立推进。本审计原始清单不代替子计划中的实际验收证据。
