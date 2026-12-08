# R05 · 管理员会话撤销与浏览器会话保护验证记录

状态：**本地实现与深入验收完成，已关闭 R05，累计 7/40。** 本记录只覆盖本地临时 SQLite、合成浏览器和 loopback 运行；真实部署观察、72 小时/7 日运行、真实 MySQL/PostgreSQL、race 和多实例实时撤销仍分别核验，不由本项替代。父提交为 R04 的 `fe4029c`，当前实现提交见总纲进度记录。

## 交付内容

- 管理员会话绑定随机持久代际，密码变更、全部退出和重启后旧 Bearer 不复活；同密码重启保留已确认会话，密码改回旧值也不恢复旧代际。
- 管理员状态使用同一会话权威库；Hybrid 模式下会话和撤销状态都走本地 SQLite，不从远端普通设置副本恢复。
- 登录在 WebSession 持久写确认后才发布内存授权；写失败返回 503，不发可用 token。退出在持久删除确认后才清本地会话；提交确认丢失时用独立有界读取核实，结果未知保留重试并不假成功。
- 全部退出在串行锁内重新校验当前代际，包含当前会话；迟到请求、CAS 失败、取消和存储不可用都不能恢复旧授权。
- 浏览器动作严格检查 Origin/Fetch Metadata；显式 Bearer 且无浏览器来源头的客户端保持兼容。反向代理可设置固定、严格校验的 `PIVOTFLOW_PUBLIC_ORIGIN`；非法配置返回 503，不信任任意 `Forwarded`。
- 前端退出为单飞动作，失败、超时、坏响应、浏览器存储拒绝和移动端场景保留可重试路径；旧响应不会清理另一窗口的新会话。管理员全部退出提供确认、取消、键盘、手机和“重新检查登录状态”。启动重查遇到身份交错时忽略旧响应，独立验证新身份后再渲染。
- 确认按钮正常、悬停、等待状态在亮暗主题下保持实测最低对比度 6.824:1；等待状态保持不透明且可读。

## RED → GREEN 证据

- `backend-initial-red.log`：真实临时 SQLite/AuthService 先复现密码变更后旧 Bearer 仍 200、删除失败仍 200、登录写失败仍 200；实现后对应行为已纳入 `backend-expanded.jsonl` 与最终全量回归。
- `backend-contract-red.log`：全部退出路由缺失、跨源/null Origin 被接受；实现后路由、来源拒绝和状态不变测试通过。
- `backend-lifecycle-initial.log`：CAS 已知未改变时错误清掉当前会话；改为保留重试身份后 `backend-lifecycle-green.log` 通过。
- `browser-behavior-red`、`browser-expanded-red`：失败退出仍跳转、迟到响应清新会话、移动遮罩挡住重试、短暂页外提示不可恢复；最终持续内联错误、移动重试和迟到隔离通过。
- `browser-contrast-behavior-red`：确认按钮亮暗主题最低对比度约 1.15:1/1.16:1；最终 29 项浏览器矩阵的正常/悬停/等待实测均为 6.824:1。
- `review-public-origin-red.log`、`review-public-origin-expanded-red.log`：合法 TLS 终止来源被 403、非法来源配置被接受、环境变量修改可覆盖运行中配置；新增固定来源验证后相关后端测试通过。
- `review-startup-origin-ui-red.log`：实际入口旧 401/旧 200 身份竞态与 403 错误分类失败；最终 `review-startup-origin-ui-green.log` 27/27，浏览器 recheck 两种旧响应均通过。

## 最终验证

| 关口 | 结果 | 证据 |
| --- | --- | --- |
| R05 Go 定向套件 | 通过，0 失败 | `backend-review-green.jsonl` |
| Go `./internal/...` 全量 | 0 失败；35 个包通过事件，5 个包跳过事件，6 个测试因环境/样本跳过 | `go-regression-final.jsonl` |
| Console 全量 | 621/621 | `console-reviewed-final.log` |
| Web auth Node 测试 | 20/20 | `auth-final.log` |
| Console 类型检查 | 退出 0 | `typecheck-reviewed-final.log` |
| Console 生产构建 | 退出 0 | `console-build-final.log` |
| Go 可执行文件构建 | 退出 0，63,991,808 bytes | `go-build-final.log`、`pivotflow-r05-final.exe` |
| R05 实际浏览器 | 29/29，0 unexpected，服务已关闭 | `browser-reviewed-final-29/result.json` |
| 登录实际浏览器 | 53/53，0 fatal，浏览器和服务已关闭 | `login-reviewed-final/result.json` |
| R04 当前构建回归 | 45/45，0 unexpected，服务已关闭 | `r04-reviewed-final-rerun/result.json` |
| R03 当前构建回归 | 48/48，0 unexpected，服务已关闭 | `r03-reviewed-final-rerun/result.json` |
| R02 当前构建回归 | 56/56，0 unexpected，服务已关闭 | `r02-reviewed-final-rerun/result.json` |
| R01 当前构建回归 | 21/21，0 unexpected，服务已关闭 | `r01-reviewed-final-rerun/result.json` |

构建后的浏览器资源为 55 个文件，摘要 SHA-256 为 `cf4590eded8f8542b8084a9cb97548d3bb3a2f1949f8273d04fbbbf08bd15e40`；浏览器报告同时记录测试脚本和产品源码摘要。R04 曾有一次 `config-channels-failure-retry` 的观察窗口波动，三次聚焦重跑和随后整套 45/45 重跑均通过；该失败原始日志保留，不能把第一次失败从历史中删除。

## 明确边界

本项没有迁移到 HttpOnly Cookie，也没有把显式 Bearer/localStorage 说成可抵抗 XSS；Cookie/CSRF/旧会话迁移需作为完整独立安全项目。当前只支持单活动实例；没有真实 MySQL/PostgreSQL、race、部署反向代理现场或多实例实时撤销证据。合成浏览器证明的是 UI/请求合同，临时 SQLite/AuthService 证明的是持久会话合同，二者不互相冒充。未执行推送、发版、生产变更或真实上游调用。
