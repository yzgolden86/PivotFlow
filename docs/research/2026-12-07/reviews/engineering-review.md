**PivotFlow 工程成熟度与路线图评估，2026-12-07**

评估对象：`E:/Dev/tools/api/PivotFlow`，分支 `main`，HEAD `5b994f248d6551f17f09e373b3d0a5e41bd2a32d`，本地标签 `v0.6.6`。审阅前及写报告前工作区均为干净状态。所有链接与行号对应这个提交，不沿用其他工作树或历史委派消息中的结论。

结论：当前代码已具备功能较完整的个人／单实例小团队网关基础，尤其在凭证保护、令牌授权、可靠结算、故障观察和恢复边界说明方面有实际实现。下一阶段应优先补齐会话撤销、部署默认值、发布产物一致性与持续验证。多人管理、跨实例协调需要明确新增契约；不能仅凭支持 PostgreSQL/MySQL 就认定具备多租户或主动—主动高可用能力。

本轮仅阅读代码、测试源码、文档和本地 Git 元数据；未读取 `.env`、生产数据库或私有凭据，未运行测试、构建、浏览器、服务或外部写操作，未启动其他代理。下述“高确定性”指源码与调用链能够支持结论，不代表已复现线上事故。没有确认无需前置条件即可利用的严重远程漏洞；未核验线上部署、GitHub 分支保护或已发布二进制。验收标准均为建议的后续目标，尚未执行。

**已经实现、值得保留的基础。**

- 凭证使用 AES-256-GCM、随机 nonce 和版本 AAD；自动创建密钥文件使用 `0600`。启动工厂配置凭证加密失败会返回错误。证据：[internal/site/credential/cipher.go:132](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/site/credential/cipher.go#L132)、[cipher.go:172](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/site/credential/cipher.go#L172)、[internal/storage/factory.go:60](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/factory.go#L60)。这是实装能力；密钥与数据库共同失窃、主密钥遗失仍需部署与恢复策略处理。
- 管理员、API Token 自助会话和独立系统诊断令牌有后端边界。管理员中间件检查角色；请求历史强制覆盖客户端传入的 Token 范围，并检查详情归属；诊断令牌按 scope 校验。证据：[internal/app/auth_service.go:317](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/auth_service.go#L317)、[internal/app/admin_request_traces.go:135](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/admin_request_traces.go#L135)、[admin_request_traces.go:193](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/admin_request_traces.go#L193)、[internal/app/admin_system_access_tokens.go:22](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/admin_system_access_tokens.go#L22)。因此不能评价为“没有权限隔离”。
- 计费有独立持久 journal、WAL/FULL、事务回执与幂等结算；恢复发生在 HTTP 监听前，journal 故障会停止新请求准入。证据：[internal/accounting/journal.go:470](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/accounting/journal.go#L470)、[internal/storage/sql/token_settlement.go:202](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/sql/token_settlement.go#L202)、[internal/app/billing_service.go:135](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/billing_service.go#L135)、[billing_service.go:397](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/billing_service.go#L397)。测试源码覆盖模糊提交、重启恢复及 journal 故障：[internal/app/billing_service_test.go:76](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/billing_service_test.go#L76)。本轮未执行这些测试。
- Provider 传输在连接地址与跳转处实施检查；官方镜像非 root，Compose 去除 capabilities 并禁止提权。证据：[internal/site/provider/transport.go:47](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/site/provider/transport.go#L47)、[transport.go:84](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/site/provider/transport.go#L84)、[docker/Dockerfile.release:17](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/docker/Dockerfile.release#L17)、[docker-compose.yml:8](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/docker-compose.yml#L8)。这里仅确认读到的 Provider 路径，不宣称所有出站路径均已完整审计。
- 已有版本化运行健康快照、后台丢弃／失败／积压统计、配置备份回读校验和详细恢复文档；发布依赖后端测试、前端验证与 lint，并生成 checksums。证据：[internal/app/runtime_health.go:49](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/runtime_health.go#L49)、[docs/security.md:34](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/docs/security.md#L34)、[.github/workflows/release.yml:102](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/.github/workflows/release.yml#L102)、[release.yml:182](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/.github/workflows/release.yml#L182)、[release.yml:199](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/.github/workflows/release.yml#L199)。这不是“无测试、无监控、无备份”的项目。

**以下收敛为 8 项重要风险，按实际使用条件评定。**

1. **管理员会话撤销不完整。严重度：高；个人与小团队均适用。**

   事实与证据：启动读取新管理密码后，仍无条件加载数据库中未过期的 Web 会话；管理员会话只验证角色、`AuthTokenID=0` 与有效期，未绑定密码版本。见 [internal/app/server.go:143](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/server.go#L143)、[internal/app/auth_service.go:123](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/auth_service.go#L123)、[auth_service.go:220](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/auth_service.go#L220)、[internal/storage/sql/web_sessions.go:72](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/sql/web_sessions.go#L72)。有效期为 24 小时：[internal/config/defaults.go:103](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/config/defaults.go#L103)。另一个同类缺口是退出登录：删除持久会话失败仅记 WARN，仍返回成功；重启可再次加载该未过期记录：[auth_service.go:670](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/auth_service.go#L670)。

   影响与边界：已泄露的管理员会话可能在修改密码并重启后继续有效，或在持久删除失败后恢复有效。高确定性的源码行为；需要既有有效会话／存储失败等条件，不是登录绕过。浏览器还将 bearer 放在 localStorage：[web/auth/login.js:52](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/web/auth/login.js#L52)、[console/src/api.ts:149](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/console/src/api.ts#L149)；这扩大同源脚本失陷后的凭据暴露面，但本轮未确认 XSS，公告组件已有 sanitize。

   实现建议：增加管理员会话代际和明确的“撤销全部会话”；密码变更时推进代际，旧记录不能重新装载。退出成功需对应持久撤销，失败返回可辨识错误并保留可恢复的撤销状态。后续迁移 HttpOnly/Secure 会话时同步处理 Origin/CSRF，而不是仅换存储位置。

   可量化验收：登录后更换密码并重启，全部旧管理员会话返回 401；注入会话删除失败时不得返回“已持久退出”，恢复存储并重启后旧会话仍为 401；正常 API Token 自助会话不被误判成管理员。

2. **通用部署默认值容易越过预期的 HTTPS／代理边界。严重度：中；暴露公网并经 HTTP 使用时影响高。**

   事实与证据：发布 Compose 默认映射 `8080:8080`，应用默认监听 `:8080` 并使用 `ListenAndServe`；默认信任多个完整私网网段及共享地址空间。见 [docker-compose.yml:14](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/docker-compose.yml#L14)、[main.go:167](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/main.go#L167)、[main.go:194](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/main.go#L194)、[main.go:50](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/main.go#L50)。文档已经准确要求本机绑定或防火墙隔离：[docs/deployment.md:58](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/docs/deployment.md#L58)。

   影响与边界：照默认配置部署到开放 VPS，后端可能可绕过 Caddy 直接访问；若用户直接通过 HTTP 登录／调用，凭证没有传输加密。落在默认可信来源网段的其他客户端还可影响 `ClientIP`，而登录限速用这个值分桶：[internal/app/auth_service.go:552](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/auth_service.go#L552)。高确定性的配置事实；不证明当前线上已暴露，也不能称为直接绕过应用鉴权。

   实现建议：提供默认本机绑定的 VPS Compose 配置，外部直接访问作为显式选择；可信代理默认收窄到回环或明确配置的代理地址，并给出容器内代理的配置示例。

   可量化验收：推荐 VPS 配置下，从另一台机器访问 8080 失败而 HTTPS 正常；未信任来源伪造 `X-Forwarded-For` 不改变限速身份；明确授权的 Caddy 来源仍正确恢复客户端地址。

3. **多人管理仍共用一个全权身份，缺少可归因的管理变更审计。严重度：中；两人以上共同管理时适用，单人使用可后置。**

   事实与证据：管理员使用一个环境变量密码；WebSession 仅记录角色与下游 Token ID，没有管理员主体 ID；整个 `/admin` 组统一使用全权管理员检查。见 [internal/app/server.go:143](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/server.go#L143)、[server.go:1099](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/server.go#L1099)、[internal/model/web_session.go:16](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/model/web_session.go#L16)、[internal/storage/schema/tables.go:171](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/schema/tables.go#L171)。登录记录只有 IP 等信息：[internal/app/auth_service.go:638](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/auth_service.go#L638)。已检查角色、路由和迁移注册，未见独立管理员身份、操作角色或管理审计表；普通请求日志、站点任务记录不能替代它们。

   影响与边界：协作者要么使用受限只读诊断 Token，要么拿到全部管理权限；无法可靠回答谁修改路由、导出秘密或撤销令牌。身份粒度结论确定性高；“未见审计链”限定于本轮读到的实现，不否认运维侧可能另有代理日志。下游 Token 权限和自助数据隔离已存在，不属于这个缺口。

   实现建议：需要共同管理时先增加具名管理员与最小的 owner/operator/viewer 权限；将写操作、秘密 reveal/export 和授权变更写入带主体、目标、结果、时间、请求 ID 的脱敏审计记录。只读排障继续使用已有系统诊断 Token。

   可量化验收：viewer 对全部管理写接口与秘密导出／显示接口均被拒绝；operator 无法修改授权；两名管理员执行相同操作可唯一归因；审计不出现 bearer、上游 Key 或备份明文。无需为此先建设完整租户平台。

4. **远端数据库支持尚不等于跨实例授权、限额和会话协调。严重度：中；准备部署第二个活动实例时升为发布前置条件。**

   事实与证据：API Token 权限与浏览器会话读取本进程 map；权限重载在初始化、本机 CRUD／恢复等调用中触发，未见周期广播或跨节点失效路径。见 [internal/app/auth_service.go:200](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/auth_service.go#L200)、[auth_service.go:399](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/auth_service.go#L399)、[auth_service.go:685](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/auth_service.go#L685)、[internal/app/admin_auth_tokens.go:422](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/admin_auth_tokens.go#L422)。Token 并发、渠道并发和 RPM 都是进程内计数：[auth_service.go:949](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/auth_service.go#L949)、[internal/app/channel_concurrency_limiter.go:25](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/channel_concurrency_limiter.go#L25)、[internal/app/channel_rpm_limiter.go:30](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/channel_rpm_limiter.go#L30)。混合存储 Web 会话甚至只在本地 SQLite：[internal/storage/hybrid_store.go:1362](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/hybrid_store.go#L1362)。

   影响与边界：节点 A 撤销 Token 不会自动刷新 B 的内存；新浏览器会话可能换节点失效；配置限额可能被多个实例分别消费。高确定性的架构推导，未运行双节点实验。已有数据库站点任务租约：[internal/app/site_task_queue.go:163](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/site_task_queue.go#L163)，不能笼统说“完全没有分布式协调”；账本也有幂等回执。文档明确费用限额是软限额：[docs/reliability.md:13](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/docs/reliability.md#L13)。

   实现建议：近期明确支持单活动实例并给出备份／备用机流程。确有双活动需求时再做权限版本传播、会话共享／亲和性契约及共享准入计数；不要把 sticky session 当作撤销一致性的解决方案。

   可量化验收：若宣称双活动支持，A 撤销 Token 后 B 在约定上限内拒绝新请求，建议不超过 5 秒；全局并发设 2 时双节点合计最多准入 2 个；跨节点登录、配置预览及 WS 重连有明确且可测试的行为。

5. **容器健康检查与实际可服务状态存在断层。严重度：中；无人值守运行时重要。**

   事实与证据：`/health` 只做 100ms 的 `store.Ping`；混合存储只 ping 本地 SQLite。见 [internal/app/admin_stats.go:407](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/admin_stats.go#L407)、[internal/storage/hybrid_store.go:1469](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/hybrid_store.go#L1469)。journal 故障可让代理返回 503，但不参与这项检查：[internal/app/billing_service.go:397](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/billing_service.go#L397)。健康页确实知道 billing blocked 等状态：[internal/app/runtime_health.go:146](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/runtime_health.go#L146)；然而 `/system-api/metrics` 是请求聚合统计，不是运行健康快照：[internal/app/admin_system_access_tokens.go:325](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/admin_system_access_tokens.go#L325)。已有 webhook 类型是低余额与签到失败：[internal/app/admin_webhook.go:20](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/admin_webhook.go#L20)。

   影响与边界：容器可显示健康，而新调用因账本准入失败全部被拒绝；远端主库失联也可能未反映在健康检查中。高确定性；主库失联不一定要求立即停用数据面，必须结合 journal 可用性与产品降级策略判断。不能把此发现表述成“缺少监控”。

   实现建议：分开 liveness 与 readiness；readiness 纳入关闭／准入状态，依赖降级以固定原因呈现。给现有系统诊断 Token 增加运行健康读取范围，输出积压年龄、未持久数、损失计数；提供最小外部轮询告警示例即可，无需先建设完整可观测平台。

   可量化验收：故障注入后，billing blocked 时 readiness 返回 503、liveness 仍能反映进程存活；恢复后 readiness 回到 200；关键异常持续 60 秒内触发告警；监控身份不能读取秘密或写配置。

6. **发布工作流没有强制证明“验证过的前端”就是“二进制嵌入的前端”。严重度：中；每次发布均适用。**

   事实与证据：verify job 执行 `make verify-web`，其 `console-check` 会重建 `web/console`；build job 从标签独立 checkout，仅运行 Go build。见 [.github/workflows/release.yml:105](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/.github/workflows/release.yml#L105)、[release.yml:139](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/.github/workflows/release.yml#L139)、[release.yml:164](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/.github/workflows/release.yml#L164)、[Makefile:98](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/Makefile#L98)、[console/vite.config.ts:8](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/console/vite.config.ts#L8)。Go 嵌入的是 checkout 中的 `web`：[embed.go:8](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/embed.go#L8)。verify job 没有构建后检查生成目录差异，也没有把重建资源传给 build job。

   影响与边界：若提交了 console 源码而遗漏对应生成资源，verify 可验证新 UI，发布二进制却携带旧 UI。高确定性的流程缺口；没有证明 v0.6.6 已发生错配。发布脚本已有工作区变更拒绝机制，是有效缓解：[.agents/skills/pivotflow-release/scripts/release.sh:529](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/.agents/skills/pivotflow-release/scripts/release.sh#L529)；但工作流也接受直接标签及 workflow_dispatch，不强制经过该脚本。

   实现建议：在工作流中重建一次前端并作为受校验 artifact 提供给所有 Go 构建，或强制重建后检查跟踪／未跟踪资源均无差异。为最终包记录源码提交和前端资源清单摘要。

   可量化验收：只改 console 源码、故意保留旧 `web/console` 的合成发布必须失败或明确打包新资源；每个平台二进制与容器内资源清单 SHA-256 和验证清单一致；发布检查覆盖最终包，而不只覆盖源码目录。

7. **常规 CI 保护明显小于现有测试能力，复杂改动的反馈偏晚。严重度：中；持续维护的重要瓶颈。**

   事实与证据：PR／main 工作流只有 PostgreSQL 集成 job，执行 `TestPostgres`；完整 backend、前端和 lint 在发布工作流才出现。见 [.github/workflows/test.yml:16](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/.github/workflows/test.yml#L16)、[test.yml:50](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/.github/workflows/test.yml#L50)、[.github/workflows/release.yml:102](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/.github/workflows/release.yml#L102)。已有 race 目标与 MySQL 集成测试，但两份工作流均未运行 race、MySQL 集成或浏览器 smoke：[Makefile:108](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/Makefile#L108)、[internal/storage/migrate_mysql_test.go:1](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/migrate_mysql_test.go#L1)。PostgreSQL 测试实质覆盖迁移及运行查询，不能贬为只有连接测试。浏览器脚本存在，未进入工作流不等于从未有人执行。

   影响与边界：授权、重试、结算与前端交互回归可在合入后积累到发版才暴露；普通 Go 测试不会自动包含带专用 build tag 的 MySQL 测试。流程事实确定性高，分支保护与当前 CI 通过状态未核验。部分前端测试直接解析 CSS 源码，如 [console/src/pages/responsiveGridCascade.test.ts:24](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/console/src/pages/responsiveGridCascade.test.ts#L24)，有价值但不证明真实浏览器布局与交互。

   实现建议：把现成 backend、前端 typecheck/node:test、lint 提前到 PR；高风险路径增量运行已有 race 子集和合成浏览器 smoke；MySQL 集成与完整迁移／恢复矩阵放到定期及发布任务。保留统一的结果清单，明确跳过项，不用源码断言替代渲染验证。

   可量化验收：故意破坏 Go 单测、TS 类型或已选浏览器关键流程时 PR 必须红；必跑项不能静默 skip；发布记录包含 SQLite/PostgreSQL/MySQL、race 与最终包 smoke 的提交、命令和结果。首批浏览器流程覆盖登录、权限边界、路由诊断和恢复预览即可。

8. **整机恢复和迁移仍较依赖人工组合，缺少独立维护入口。严重度：中；升级、磁盘故障或迁机时重要。**

   事实与证据：自动备份调度调用 WebDAV 配置导出；JSON 明确不含运行账本／历史：[internal/app/admin_backup.go:823](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/admin_backup.go#L823)、[docs/security.md:30](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/docs/security.md#L30)。代码已有 `VACUUM INTO` 与快照完整性校验，但搜索调用链仅发现存储 API，未见串起主库、journal、密钥版本与恢复清单的生产入口：[internal/storage/sql/sqlite_snapshot.go:13](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/sql/sqlite_snapshot.go#L13)、[internal/storage/sqlite_snapshot.go:18](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/sqlite_snapshot.go#L18)。启动路径创建存储并进入迁移，随后构造 Server 启动维护任务，再监听 HTTP：[main.go:101](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/main.go#L101)、[internal/app/server.go:340](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/server.go#L340)。文档也明确没有 dry-run／migration-only，且没有通用 down engine：[docs/backup-recovery.md:78](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/docs/backup-recovery.md#L78)、[docs/upgrade.md:86](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/docs/upgrade.md#L86)。

   影响与边界：只有“WebDAV 已校验”不能证明整机可恢复；用新程序试启动克隆也可能启动外部维护任务；普通运维容易漏掉独立计费 journal、匹配密钥或精确旧产物。高确定性的功能边界，中等确定性的操作风险推断。已有清晰 runbook 和快照能力，缺的是可执行的组合与演练证据，不是“完全没有恢复方案”。

   实现建议：先实现离线维护命令或独立工具：停止写入／确认无未持久事件后生成成套备份清单，验证文件、版本、摘要和解密能力；提供不启动 scheduler／上游网络的迁移与恢复检查入口。继续用匹配快照回退，不强求通用逆迁移。

   可量化验收：在隔离环境从成套材料恢复后，配置、账本回执与待处理数一致；重放同一 journal 不重复扣费；维护模式向上游／Webhook／WebDAV 发起的请求数为 0；恢复记录实际耗时和数据时点。个人部署可先把“每日完整备份、RPO≤24h、RTO≤30min”设为目标并经演练校准，不能现在宣称达到。

**维护性判断与实施顺序。**

代码有 AuthService、LogService、ConfigService、站点 Provider、存储与协议注册等分工，转换核心还记录上游来源：[internal/app/server.go:40](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/app/server.go#L40)、[internal/protocol/cliproxy/UPSTREAM.md:5](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/protocol/cliproxy/UPSTREAM.md#L5)。同时，`Server` 聚合大量缓存、队列与生命周期状态，站点控制文件 2,325 行、主样式表 7,784 行；存储接口注释说明合并子接口是有意选择：[internal/storage/store.go:15](https://github.com/yzgolden86/PivotFlow/blob/5b994f248d6551f17f09e373b3d0a5e41bd2a32d/internal/storage/store.go#L15)。这些是变更影响面较大的信号，不足以单独证明架构错误，因此没有凑成第九项风险。

建议先建立第 6、7 项的自动证据，再在触及功能时按授权、结算、站点维护等边界逐步抽取依赖与生命周期；CSS 同样按页面／组件收敛，保留共享 tokens。不要仅为减少文件行数拆文件。每次抽取的验收应验证受影响的授权、取消、故障重试、结算幂等和浏览器行为仍符合契约。

- **近期稳定化：**完成第 1 项会话撤销；给第 2 项提供安全部署配置；把第 6 项产物一致性和第 7 项基础 PR 验证变成流程约束。浏览器会话存储加固与撤销设计一起评估。
- **随后完善运维：**完成第 5 项可服务性探测／受限监控接口，以及第 8 项整机恢复维护入口与演练。先支持实际使用的一种存储拓扑，再扩展矩阵。
- **按需求扩展：**出现共同管理需求再落地第 3 项；第二个活动实例上线前必须解决第 4 项。否则继续保留单活动实例部署，减少维护负担。

**企业能力边界。** 本轮未见组织／租户资源归属体系、SSO/OIDC、细粒度团队 RBAC 或不可篡改审计链。它们不应作为个人网关“不成熟”的扣分项，也不应在 README 未写时直接判缺失；这里的判断来自角色、身份、路由与 schema。现有 API Token 模型／协议／渠道权限足以支持共享调用额度的一部分需求，但不等于相互不信任租户的管理隔离。严格预付费余额、跨节点硬配额、零停机升级、灾备 SLA、合规审计应在明确产品需求后单独立项。

本报告没有确认依赖漏洞，也没有验证公开镜像签名、线上负载容量、实际 RPO/RTO 或所有管理接口的完整安全性。所列风险以当前源码证据和明确触发条件为边界；所有验收尚待在自有合成环境执行。
