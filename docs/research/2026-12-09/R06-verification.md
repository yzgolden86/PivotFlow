# R06 · 渠道 OAuth 持久恢复验证

日期：2026-12-09（Asia/Shanghai）。父提交：`504e8fda4a7e0d558618d1832af9a80e31a118f2`。范围只包含阶段0–4个人主线中的 R06。完成此项后个人主线累计 **8/40**；阶段5 T01/T02、团队能力与储备未启动且不计入分母。

## 交付行为

Codex 与 Antigravity OAuth 刷新现在通过渠道/Refresh Token 代次的持久 claim 串行化；恢复记录中的前态及已知候选均以 AES-GCM 密封。claim 未确认时不发兑换请求；`started`/`unknown` 不按时间自动重试。已返回的候选只允许恢复保存/元数据，不再次兑换。凭证以 CAS 发布，人工替换或删除、旧 attempt 迟到写和双 manager 交错不能覆盖新意图。Hybrid 的凭证读取、claim 与恢复均以主库为权威。

Antigravity 元数据路径不再暗中刷新；Codex 模型目录仅在整套默认列表或旧通配选择跟随套餐变化，自定义限制不会被扩展。OAuth 编辑器首次读取只读状态，额度读取需要明确点击。刷新后会协调模型草稿；并发发生不同更改时要求选择保留草稿或最新模型，刷新期间禁止保存，过期 revision 会拒绝覆盖。

## RED → GREEN 与独立审查

- 一次性上游 + 临时 SQLite 先复现保存失败后重兑、未知结果重兑、元数据失败丢失已返回凭证、人工替换被旧刷新覆盖、双 manager 竞争，以及启动未确认却发 HTTP。`backend-initial-red.log`、`generation-red.log`、`backend-contract-reconfirmed-red.log`、`recovery-api-loopback-red.log` 保留原始失败。
- 存储测试验证密文持久化、缺 cipher/错密钥/损坏密文拒绝、pending 不可变、并发 claim 唯一胜者、凭证及模型 CAS；SQLite 关闭重开后从同一候选恢复。Hybrid 主库故障不回退到可能过期的副本。
- 独立后端审查发现 5 项 Important：旧 manager 的内存候选与 durable stage 竞争、慢刷新扩大手工模型权限、无效密封 pending 先发布、GET 隐藏只存在内存中的已知结果、MySQL 零 affected rows 误判模型 CAS。每项均有针对性失败复现及 GREEN 记录，包括非轮换 Refresh Token 的新代次交错。
- 独立 UI 审查发现 1 项 Important：仅编辑渠道名称后保存会用旧模型草稿回滚刷新刚写入的目录。修复用实际浏览器 RED 重现、OAuth 模型 revision 写保护及冲突选择验证；其余字段草稿保留。

## 最终验证

| 关口 | 结果 | 证据 |
| --- | --- | --- |
| Go 全量 `./internal/... -count=1 -json` | 5,858 个 test/subtest 通过；6 项环境/样本 skip；0 失败 | `.superpowers/sdd/2026-12-08-channel-oauth-recovery-plan/go-full-delivery.jsonl` |
| Go 报告完整性 | app/storage/sql 中指定 R06 测试及完整包均通过 | 同目录 `go-report-gates-final.json`（每个 required test 分别校验） |
| Go vet / golangci-lint | 通过；lint 0 issues | `go-vet-final-rerun.log`、`lint-clean.log` |
| Console | 633/633；typecheck 和生产构建通过 | `console-final-rerun.log`、`typecheck-final-rerun.log`、`console-build-final-rerun.log` |
| Auth 与验证工具 | Node 20/20；CI guards 15/15；个人基线工具 24/24 | `auth-final-rerun.log`、`ci-guards-final-rerun.log`、`baseline-tools-final-rerun.log` |
| R06 实际浏览器 | 27/27；0 page error/意外请求；静态服务正常关闭 | `browser-final-review/result.json` |
| R01–R05 和登录回归 | 21/21、56/56、48/48、45/45、29/29、登录53/53；各静态服务关闭 | 同 SDD 目录 `regression-R01`…`regression-R05`、`regression-login` |
| 浏览器对比度 | 确认按钮亮色正常/hover 17.207:1；暗色正常/hover 15.5:1 | `browser-final-review/result.json` 及对应截图 |
| 完整程序运行 | 新建隔离 SQLite/密钥启动；health、嵌入 console/index 和 JS、管理员登录、受保护渠道读取、登出与登出后401均通过 | `runtime-verified/result.json` |
| 可执行与嵌入资源 | `pivotflow-r06-delivery.exe` 64,032,768 bytes；56 项 web 资源摘要见机器记录 | `go-build-delivery.log`、本目录 `R06-verification-summary.json` |

### 边界与尚未验证项

本机没有 Docker daemon，未运行实际 MySQL/PostgreSQL 集成；Windows Go 环境没有可用 C 编译工具链，`-race` 无法运行。MySQL 受影响行数和条件锁的边界有确定性 SQL driver 测试，不把它称为真实 MySQL 测试。完整程序用临时 SQLite 运行；最终运行验收使用拒绝代理拦截网关外部HTTP，并让父进程仅对loopback绕过系统代理；Windows 验收器最后使用进程终止 API 清理服务，所以本记录不声称运行进程的操作系统优雅关闭已被实测。只读模型目录同步通过拒绝代理阻断；没有调用 OAuth 提供商或模型上游。

真实部署、部署后实际凭证观察、72小时/7日运行仍按总纲单独待核验。未推送、发版或修改生产系统；本地运行的隔离数据库和临时密钥不用于用户数据。

## 可复查材料

- 设计：[R06 设计](../../superpowers/specs/2026-12-08-channel-oauth-recovery-design.md)
- 子计划：[R06 实施计划](../../superpowers/plans/2026-12-08-channel-oauth-recovery-plan.md)
- 完整机器证据索引：[R06 验证摘要](R06-verification-summary.json)

## 校准与原始失败

完整 Go 测试命令已结束且 JSON 包终态完整；最初追加的检查器命令遗漏 `--require-test`，整个 shell 因检查器参数错误返回非0。随后按5个必需测试分别调用检查器，5个结果均为通过，保存在 `go-report-gates-final.json`。不把命令包装器失败隐藏成首次全绿。

R04 回归初次44/45，局部重试的请求计数窗口碰到独立的600ms外壳预取。原始请求轨迹、单独复跑及最终45/45保留；脚本改为观察到外壳预取后再测局部重试，产品读取逻辑未因这个测试波动修改。新增截图初次遗漏fixture输出路径，产生5个AttributeError；修正绑定后R06全27项通过。PowerShell运行检查初次错误解析API封装/代理未绕过，没有完整结果；最终改用正确API封装与独立loopback客户端，并保留各次目录。

本地构建默认VCS探测会走到未被当前进程信任的主仓库，`go build`最初因此失败。最终本地命令显式使用 `-buildvcs=false`，父提交、源码/测试与制品摘要由验证清单记录；该二进制是本地验收制品，未冒充正式带签名版本。全量lint最后为0 issues；本地v2.13.2与CI固定v2.12.2分别记录，未声称托管CI已执行。
