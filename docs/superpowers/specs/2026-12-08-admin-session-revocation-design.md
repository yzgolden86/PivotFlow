# R05 · 管理员会话撤销与浏览器会话保护设计

依据已授权总纲R05/F03；R04已本地提交`fe4029c`并关闭全部本地关口；R05已完成本地验收，累计7/40。该设计记录R05的实现依据与边界。用户授权自主作常规实现选择并要求逐项深入验收，以下为实现者选择，不声称用户逐一指定接口。

## 意图与现状

个人用户更换配置中的管理员密码并重启，或明确退出所有管理员会话后，旧授权必须持续失效。当前WebSession只记录角色、所有者与过期；启动无条件加载所有未过期会话。退出先删内存、忽略DB删除错误，前端finally总清本地状态并跳转；登录落库失败也仍发成功。这些路径不能证明持久结果。

## 方案取舍

只删除管理员会话不能可靠绑定以后配置密码变化；以密码的快速散列作代际会暴露弱口令离线验证。选择独立持久管理员状态：随机64字符generation与bcrypt密码验证值；WebSession增加仅服务端可见的admin_generation。启动将配置密码与持久bcrypt验证值比较：同密码沿用代际，变化则CAS发布新代际。首次升级不接受无代际的旧管理员会话；API Token自助会话不迁移、不失效。状态与会话都存在同一会话数据库，Hybrid都走本地SQLite，避免远端配置副本撤销迟到。状态不属于可导出的普通系统设置，不返回密码验证值或代际。

全部退出通过CAS旋转代际；持久确认后再发布内存与移除旧管理员会话。管理员登录、初始化与全部退出在本实例串行，阻止迟到登录把旧代际重新发布。CAS不确定后只在独立有界读确认结果才报告成功；若无法判断则管理授权关闭，明确503并允许正确密码登录时恢复确认。初始化读写失败也不能接受旧管理员会话。近期仍为单活动实例，不承诺双活动跨进程实时撤销。

## 行为合同

- 同配置密码重启允许已保存的新代际会话恢复；改密码/全部退出后，全部旧管理员Bearer都401，重启不复活。重新登录生成新会话，新配置密码之外不接受旧密码。旧无代际管理员会话首次升级需重新登录；Token自助归属/到期/权限与代理API行为保留。
- 登录只有持久写入确认后才发布内存并返回token，写失败503，无成功token；结果未知不能通过重放已生成身份扩大授权。
- 单会话退出执行幂等持久删除后才确认成功。删除错误时独立有界读取若证实记录已不存在可确认；否则503说明退出未完成，不宣称持久撤销。本地/服务端保留会话以便显式重试，存储恢复后同一Bearer重试可成功；确认退出后的重启仍401。所有写都失败时不可能承诺已持久撤销，必须把这个边界告诉用户。
- `POST /admin/sessions/revoke-all`仅当前管理员可用，包含当前会话；在串行锁内再次校验授权，已撤销的迟到请求不得旋转新代际。API Token自助会话不能调用该管理接口。
- 浏览器退出遇到503、断网、超时、无效响应时留在当前界面显示可重试错误。仅后端明确确认后清本地会话/跳登录；旧退出响应不得清除另一窗口刚发布的新会话。重复点击只保留一个在途动作，明确全部退出有确认和取消入口。
- 同源浏览器控制动作检查Origin及Fetch Metadata；跨源和null Origin拒绝，不接受用宽松CORS/可信任转发头绕过。无Origin/Fetch Metadata的显式Bearer非浏览器客户端保留兼容，登录只接受JSON。没有环境自动携带的Cookie授权，Token代理API不新增浏览器专用限制。

## Cookie与CSRF评估

2026-12-08核对OWASP Session Management与CSRF Cheat Sheet：HttpOnly/Secure/SameSite Cookie可减少脚本窃取会话风险，但需要完整同步迁移登录页、console、Token自助、多窗口及旧Bearer，并定义反代TLS来源和CSRF边界。当前R05先完成独立可验的持久撤销和真实退出，保留既有显式Bearer合同并加强浏览器来源检查；不把localStorage称为可抵抗XSS，也不把同源检查称为XSS防护。不在本项作半套Cookie迁移，Cookie迁移是明确保留的安全增强判断，若以后实施必须包含CSRF和旧会话迁移全套关口；不因此勾选任何储备功能。

官方资料：OWASP Session Management Cheat Sheet，https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html；Cross-Site Request Forgery Prevention Cheat Sheet，https://cheatsheetseries.owasp.org/cheatsheets/Cross-Site_Request_Forgery_Prevention_Cheat_Sheet.html。

## 深入验收

先用真实临时SQLite和实际AuthService复现密码变更重启旧Bearer仍200、退出删除失败仍200、登录写失败仍发token，再实现。扩展同密码重启/变更回旧密码/首次升级/API Token隔离/到期、全部退出持久恢复、CAS并发/提交确认丢失/读失败/取消与迟到登录。浏览器验证退出失败/重试/超时/取消/迟到新会话保护、全部退出确认、390/1440及键盘，无真实凭证或上游；实际后端重启测试独立于纯合成UI。相关全量Go/console/auth脚本、类型/build、独立审查/修复及证据一致后才关闭R05并开始R06。真实MySQL/Postgres/race环境和现场/72小时/7日仍单列。


## Completion note

R05 was closed on 2026-12-08 after local SQLite/AuthService, browser, full Go, console, build, and independent review gates passed. Final evidence: `docs/research/2026-12-08/R05-verification.md`. Real databases, race, deployment observation, multi-active behavior, Cookie/CSRF migration, and 72-hour/7-day operation remain separate validation scopes.
