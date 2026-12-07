# 评估证据与边界

本轮基线为 `v0.6.6 / 5b994f248d6551f17f09e373b3d0a5e41bd2a32d`。产品源码在评估过程中未修改；不重复执行此前已经完成的发布。用户确认的目标是个人重度使用、兼顾小团队。

## 本轮实际执行

| 检查 | 结果 | 解释 |
| --- | --- | --- |
| 13个页面 × 1440/390px | 26个场景通过，未预期事件0，静态服务已关闭 | 覆盖概览、渠道、模型路由、日志、数据、健康、模型测试、站点、账号、签到、令牌、接入、设置；不能推定所有隐藏弹窗/导航都无缺陷 |
| 11个页面 × 明/暗主题视觉审计 | 22次采集；页面错误0、水平溢出0；18个小字标记 | 自动审计不能记为全绿：其中含日志“!”图标，不能都算正文缺陷；签到状态约10px文字确有可读性改进空间 |
| 完整请求日志 | 5个场景通过 | 统计慢/失败不挡列表、详情、失败尝试的桌面/手机显示 |
| 登录页 | 10个断言通过 | 1440/940/390几何、认证失败与服务异常反馈、保存的外观；不是全登录安全审计 |
| 加载资源 | 1个资源测量场景通过 | 初次站点页9项资源，encoded 192,764字节，decoded 705,682字节，DOM 2,901节点；全部49个构建资源gzip约505KiB，不是全部首屏下载 |
| 新发现复现 | 3个不良行为全部复现 | 新筛选下旧渠道仍可选；选项接口503导致余额仍加载；存在的页外站点被误报未找到。此处pass表示“复现断言成立”，不是产品通过 |

登录检查使用当前静态登录资源；控制台使用当前仓库内构建资源。所有管理API由合成数据拦截，没有运行生产后端、读取真实数据库或访问真实上游；未发起真实登录、签到、模型调用或管理写入。持久化、双节点与真实数据库故障发现基于源码审阅，本轮未运行故障注入证明。

结果汇总与原始文件SHA见 [verification-summary.json](verification-summary.json)。原始输出在仓库忽略目录 `.tmp-assessment-20261207/`，用于本机复核，不作为生产资产。

## 可重放命令

在项目根目录执行，要求已安装脚本依赖和Chromium。以下只是本轮执行记录，报告生成不会自动再次运行它们。

```powershell
python -X utf8 -B scripts/ui_design_audit.py --out .tmp-assessment-20261207/ui-design
python -X utf8 -B scripts/console_alignment_daily_smoke.py --root . --output .tmp-assessment-20261207/ui-current --visual-audit --case audit-dashboard-1440 --case audit-dashboard-390 --case audit-channels-1440 --case audit-channels-390 --case audit-routing-1440 --case audit-routing-390 --case audit-logs-1440 --case audit-logs-390 --case audit-stats-1440 --case audit-stats-390 --case audit-health-1440 --case audit-health-390 --case audit-models-1440 --case audit-models-390 --case audit-sites-1440 --case audit-sites-390 --case audit-accounts-1440 --case audit-accounts-390 --case audit-checkins-1440 --case audit-checkins-390 --case audit-tokens-1440 --case audit-tokens-390 --case audit-connect-1440 --case audit-connect-390 --case audit-settings-1440 --case audit-settings-390 --max-seconds 300
python -X utf8 -B scripts/console_history_smoke.py --root . --output .tmp-assessment-20261207/ui-history --case history-slow-stats --case history-stats-error --case history-models-detail --case history-attempt-visibility --case history-attempt-visibility-mobile
python -X utf8 -B scripts/login_reliability_smoke.py --root . --output .tmp-assessment-20261207/ui-login --case geometry --case gateway-502 --case wrong-password --case appearance
python -X utf8 -B scripts/ui_accessibility_smoke.py --root . --output .tmp-assessment-20261207/ui-metrics --group metrics
python -X utf8 -B .tmp-assessment-20261207/reproduce_ui_findings.py
```

不良行为复现脚本首次运行在结束挂起请求时出现Playwright清理告警；已在自有临时脚本中显式完成拦截请求并重新执行，最终3项复现成立且无清理告警。没有修改产品代码来获得这些结果。

`scripts/console_ui_smoke.py --help`要求真实服务密码，该脚本没有运行，也没有设置或读取真实密码。没有重跑全量Go测试、真实数据库矩阵、负载测试或长期运行演练。本报告不声称这些检查已通过。

## 代表截图

本机可打开以下合成截图，均为当前资源实际渲染。图中日期/金额/账号由fixtures提供，不可拿不同脚本的模拟数值互相对账或诊断真实计费。

- [登录桌面](../../../.tmp-assessment-20261207/ui-login/login-1440.jpeg)
- [日志详情](../../../.tmp-assessment-20261207/ui-history/history-models-detail.jpg)
- [手机日志](../../../.tmp-assessment-20261207/ui-history/history-attempt-visibility-mobile.jpg)
- [手机设置](../../../.tmp-assessment-20261207/ui-current/audit-settings-390-top.jpg)
- [数据面板](../../../.tmp-assessment-20261207/ui-current/audit-stats-1440-top.jpg)
- [模型清单](../../../.tmp-assessment-20261207/ui-current/audit-models-1440-top.jpg)
- [错误筛选下旧渠道可选](../../../.tmp-assessment-20261207/ui-reproductions/channel-scope-adverse.jpg)
- [余额加载错误](../../../.tmp-assessment-20261207/ui-reproductions/stats-options-failure.jpg)
- [错误的站点未找到提示](../../../.tmp-assessment-20261207/ui-reproductions/site-deep-link.jpg)

## 独立审查

三份原始审查报告归档如下，固定到同一提交。报告中的“测试覆盖”如果没有明确说本轮执行，表示阅读测试源码，不是测试结果。

- [后端功能与可靠性审查](reviews/backend-review.md)
- [安全、部署、发布与维护审查](reviews/engineering-review.md)
- [UI源码与旧路线完成情况](reviews/ui-source-review.md)

主评估复核了重要代码路径并将其中三个UI问题做了浏览器复现。没有把未经证实的潜在影响写成已经发生的线上事故。

## 同类产品资料

公开GitHub API读取了7个仓库的仓库元数据、近期8个release（不足8个则取实际数量）、最近5个commit与README，采集时间约2026-12-07 05:52 UTC。字段化记录见 [market-source-index.json](market-source-index.json)。

Release列表顺序不总等于稳定版顺序：All API Hub的nightly不能当最新稳定版；LiteLLM的dev与LTS分开；New API名称仍为RC；Bifrost为多模块tag；Octopus只指用户给出的原仓库。

官方文档还覆盖LiteLLM、Bifrost、Portkey、Helicone、OpenRouter的当前功能和许可边界。关键页面直接链接在[主报告](assessment.md)，原文抓取保存在 `.tmp-assessment-20261207/sources/`。默认搜索后端曾返回模型不存在，研究改用可用的公开GitHub API、Exa/网页抓取及官方文档，没有改动用户搜索配置。

公开UI图片从固定commit或官方文档URL下载，已实际查看，来源与SHA见 [public-image-sources.json](public-image-sources.json)。这里只评版式，不把旧截图当最新功能证据，也不声称已体验商业付费后台。未核验竞争产品的实际吞吐/稳定性，未使用星数或厂商营销基准作性能排名。

## 本轮没有结论的领域

真实部署的余额无数据根因、长期Sub2API续期成功率、真实数据库延迟和并发容量、故障恢复耗时、所有依赖的漏洞扫描、所有外发路径安全性、已发布包与源码逐文件一致、商业产品所有版本的功能/价格。后续实施和现场验收必须补证据，不能把本轮的合成UI测试外推到这些方面。
