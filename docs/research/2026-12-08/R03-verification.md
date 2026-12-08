# R03 · 深链接定位与返回连续性验证记录

状态：交付与本地验收完成，个人主线累计5/40。执行目录为`PivotFlow/.worktrees/personal-experience-20261207`；原始证据保留在该工作树的`.superpowers/sdd/2026-12-08-resource-navigation-plan/`。最终先交付本地预览的总目标继续，当前不代表完整40项版本已交付。

## 交付与验收范围

站点/账号从完整、确认成功的inventory解析目标，按完整筛选顺序定位页，再等待DOM挂载后聚焦与滚动。加载、不可用、不存在、被隐藏、参数无效和正常目标分别呈现；隐藏目标可清除筛选并定位。自动定位只完成一次，不拉回用户的后续手动分页；同时遵守系统和应用减少动画设置。

三个资源列表按独立history条目保存非秘密搜索、筛选、排序、页码、每页数及滚动位置；原生Hash链接独立标记条目并保留Router元数据。sessionStorage容量/权限拒绝时退回有界内存。关闭/保存过的自动打开意图被消费，返回或重载不会复活已关闭弹窗；切换对象先协调旧弹窗。渠道编辑器独立有界读取目标并核对ID，缺失/错误不提供空白可写表单；添加账号的强制读取同样有12秒期限、取消与迟到隔离。

## 失败证据与修复

| 问题 | 真实失败证据 | 最终证据 |
| --- | --- | --- |
| 页外存在目标误报未找到、筛选隐藏无恢复 | `browser-red-strict` | `browser-reviewed-final-48/result.json` |
| 减少动画仍smooth、返回/重载丢位置 | `browser-red`及`reload-diagnostic` | 同上 |
| 原生Hash条目Router key均为default，覆盖历史 | `history-diagnostic`及`history-identity-red.log`真实断言 | helper单测及完整48项 |
| 空inventory/Pagination抢先将保存页归1 | `browser-initial-29`与重载诊断 | 完整48项及失败后重试用例 |
| 渠道404显示空白可写表单、挂起无期限 | `browser-initial-29` | missing/timeout/mismatch/late用例 |
| 已关闭渠道/凭证意图返回后重开 | `review-red`真实dialog断言及`review-intent-unit-red.log`真实存储断言 | `review-green`8/8及完整48项 |
| 初始失败inventory覆盖保存页、站点旧对象弹窗残留、添加账号等待无界 | `review-red`对应预期断言失败 | 专项8/8及完整48项 |
| 已关闭A、打开B不关闭后Back到A仍残留B | `review-transition-red`预期0弹窗而实际1 | `review-transition-green`3/3及完整48项，含Forward及跨页返回 |

helper最初因接口不存在的RED不冒充行为复现。添加账号关闭子用例早期错误预期50行（该站点实际1行），修正后的前测又遇到Page.goto超时；二者均不作为该子场景行为RED。意图消费这一修复家族的RED来自渠道/凭证的实际浏览器断言及存储断言，添加账号关闭/重载作为补充GREEN覆盖。

修复后完整47项曾为46/47：减少动画测试等到了旧1119目标的滚动，再过滤当前1118得到空数组。现明确等待当前1118的滚动，保留非smooth与焦点断言。原失败报告`browser-review-final-47`保留，最终采用后续完整48项报告；未将旧失败改写为成功。

## 最终验证

| 命令/范围 | 结果 | 证据 |
| --- | --- | --- |
| `python -B scripts/resource_navigation_smoke.py --root . --output <新目录>` | 48/48，0意外事件，服务关闭 | `browser-reviewed-final-48/result.json` |
| R01完整浏览器回归 | 21/21，0意外事件，服务关闭 | `r01-reviewed-final/result.json` |
| R02完整浏览器回归 | 56/56，0意外事件，服务关闭 | `r02-reviewed-final/result.json` |
| `npm --prefix console test` | 595/595，失败/取消/跳过均0 | `console-reviewed-final.log` |
| `npm --prefix console run typecheck` | app/test均通过，退出0 | `typecheck-reviewed-final.log` |
| `npm --prefix console run build` | 最后产品代码构建通过，退出0 | `build-review-transition.log` |
| `go build -tags sonic -buildvcs=false -o <本项exe> .` | 嵌入最终前端构建通过，退出0 | `go-build-reviewed-final.log`与`pivotflow-r03-final.exe` |
| 产物/来源核对 | 9个产品源码、实际测试脚本、55个构建资源与最终报告一致 | `final-identity.json`、[可追溯摘要](R03-browser-summary.json) |

构建资源摘要为`9df259afe637f83a1ed4614e4a6dc0ee522c638e107de218ffebdb23806a12ce`。浏览器运行基于父提交`5f6ebc7`加本项改动，准确源码/测试散列和报告SHA见JSON摘要，随后本地提交归档。已实际查看390宽目标/隐藏提示、渠道不可写错误状态及站点历史切换截图；目标可见可聚焦、提示可操作、无页面水平溢出，截图不替代交互断言。

## 独立审查和保留事项

Goodall（`01a254ac-e429-76f3-8f9a-863062380846`）只读审查：无Critical，四项Important均经一次修复轮次与最终全套测试关闭。其独立重跑的为审查前16项目标单测；完整浏览器/console/类型/构建由执行者运行并核对摘要，不冒充审查者独立重跑。额外历史转换缺陷属于同一意图消费修复轮次，已有真实RED→GREEN。

**保留Minor：** sessionStorage被人工/外部破坏后，共用枚举白名单可能接受另一个资源专用的状态/排序。正常界面不能生成这些值；选择有效筛选可恢复，后续按资源校验，不混入本次Important修复。R02重复浏览器门禁仍使用新的`CI_RESULTS`路径，避免覆盖证据。

## 验证边界与裁定

- 全部API为合成拦截，不含真实凭证、上游探测/签到/模型调用、OAuth或真实配额。只允许loopback合成读取，外部请求、模型调用、写请求和WebSocket均有守卫。
- 渠道列表为200ms合成延迟，inventory为0ms；12000ms产品超时在测试中映射为800ms。正常/失败/取消/迟到/并发、存储写拒绝和重载覆盖不等同于实际部署性能。
- 本项没有后端持久化变更；数据库/磁盘满/后端重启不在本项认证范围。导航期间管理写的完成/冲突仍由R06/R07/L06等任务验证，未被只读导航测试证明。
- 选择同标签页session连续性；新标签页/设备/浏览器会话丢失不承诺继承。被有界缓存淘汰或history.replaceState不可写时保留默认/降级行为，不能保证精确位置。
- 完整读屏、200%文字与所有主题组合仍按U01–U10核验；本项实际截图和键盘操作不冒充全面无障碍认证。
- 真实DB、race、托管CI、生产部署/发布、R09现场与O08的72小时/7日分别待验。Docker/C工具链环境边界未改变。未推送、发版或变更生产，未以短测替代长期运行。
