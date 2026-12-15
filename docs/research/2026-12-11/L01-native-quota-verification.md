# L01 原生额度与重置说明验证

日期：2026-12-11。关联：[总账](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)、[固定来源](L01-native-asset-source-audit.md)、[设计](../../superpowers/specs/2026-12-11-l01-native-quota-design.md)、[计划](../../superpowers/plans/2026-12-11-l01-native-quota-plan.md)。本批承接账号能力与provider失败保留两批；只读本地事实，不连接真实站点。

## 已验证行为

- New API成功`/api/user/self`中的原始整数JSON token独立保存。0、负数、JavaScript安全整数上下界可表达；缺失/null/字符串/小数/指数和超精度保持未知，不能从旧折算余额反推。一次GET且不增加status探测；AnyRouter不会因委托实现而继承未经核对的单位。
- 新事实沿SiteOutcome进入既有journal，SQL最新事实表与余额/任务/receipt同一事务。原生写入、账号、任务、receipt逐处失败均回滚，已知结果只重试本地保存。主库不可用后journal重开、主库commit确认丢失和journal ACK丢失均恢复相同事实。
- checked_at与observed_at分别保留最大检查水位和最后有效原生观察。失败/缺字段保留旧值并可标过期，乱序与重开不会回退；没有新字段的旧事件不制造0。旧事件固定bytes/SHA256回归通过；混合存储读取主库，不使用异步副本作已保存证明。
- 手工刷新、日采样及间隔采样传播同一事实；失败或非有限余额携带的候选被丢弃，不把错误结果保存为成功资产。原有余额与历史口径、人工启停不因原生事实变化。
- 管理员现有能力GET投影unknown/current/stale/unavailable、来源、观察时间与本地调度时区。24小时边界、将来时间和后续失败检查可解释；上游实际reset/付款资产/换算始终未知。GET不会发provider请求或泄露SQL原文。
- 原编辑器实际组件显示0/负数与额度单位，区分最近观察/过期/未知/局部不可读；旧服务响应缺可选字段仍可用，新字段坏值进入局部错误。沿用8秒超时、取消、迟到丢弃和手工输入独立性。

## TDD与原始证据

以下日志均位于仓库上级，保留原始失败而不以覆盖后的GREEN冒充测试有效性。

| 检查 | 结果 | 日志 |
| --- | --- | --- |
| 原始解析与事件校验首次 | 12失败/11通过，缺实现触发原生值遗漏及非法事实未拒绝 | `.tmp-l01-native-parser-red.jsonl` |
| 持久读合同/表首次 | 9失败/23通过，确认缺读合同/缺表 | `.tmp-l01-native-storage-red.jsonl` |
| provider/model/storage专项 | 32/32通过 | `.tmp-l01-native-storage-green.jsonl` |
| 三包完整回归 | provider/model/storage退出0，storage119.149s | 本计划SDD task-1测试记录 |
| app传播/面板首次 | 13失败/4通过；原有journal恢复场景首跑通过 | `.tmp-l01-native-app-red.jsonl` |
| app专项 | 17/17通过 | `.tmp-l01-native-app-green.jsonl` |
| 相关R07/L01/采样/任务回归 | app退出0，24.246s | 本计划SDD task-2测试记录 |
| 实际组件/reader专项 | 旧9项通过，新3项RED→GREEN，最终12/12 | `.tmp-l01-native-console-red.log`、`.tmp-l01-native-console-green.log` |
| 全仓Go | 6,385通过/6跳过/0失败，40包通过/5包无测试，未结束测试0，命令退出0 | `.tmp-l01-native-full.jsonl` |
| 全console | 707/707通过，退出0 | `.tmp-l01-native-console-full.log` |
| TypeScript / 前端build | 均退出0，构建刷新web/console | `.tmp-l01-native-typecheck.log`、`.tmp-l01-native-console-build.log` |
| Go vet / 实际构建 | 均退出0 | `.tmp-l01-native-vet.log`、`.tmp-l01-native-go-build.log` |
| 最终构建资源专项 | 主包和releaseassets共45/45通过，退出0 | `.tmp-l01-native-assets-final.jsonl` |
| 构建资源浏览器 | 14/14通过，无意外请求/页面错误，所属静态服务关闭 | `.tmp-l01-native-browser.log`、`.tmp-l01-native-browser/result.json` |
| 差异检查 | 排除既有migrate.go尾空行后退出0；CRLF提示单列 | `.tmp-l01-native-diff-warnings.log` |

最终复核：现有`verify_go_test_report.py`的验证函数逐项确认13个新增顶层Go测试全部真实运行并通过；14份相关文档139处本地链接均存在，总账复选框计数31。复核摘要为仓库上级`.tmp-l01-native-report-verification.json`。Task3结束命令再次执行全console，707/707通过，SDD ledger已有三个任务complete。

全仓统计使用Python按区分大小写的包/测试身份统计JSON终态，不使用PowerShell默认不区分大小写的hashtable。六个skip属于既有Windows权限/native样本/缺MySQL DSN边界，不计通过。新增49个Go测试节点，含已满足行为刻画，不能将全部49项称为产品修复。

实际二进制位于仓库上级`.tmp-l01-native.exe`，SHA256 `7a00d1025e9c91196384389a37877e88ba80bb1b3bba2d783edd27a33f882411`。浏览器使用本次真实构建静态资源与合成API，不冒称运行此二进制的管理端到端或实际上游实测。桌面及390px窄屏截图已目视检查。

## 审查与限制

Bernoulli独立只读审查返回Critical0/Important0/Minor2，并另跑四包目标Go与12/12前端专项通过。没有阻断项，也没有为无缺陷代码制造修复轮次。两项Minor记账延后：原生unavailable提示重试但ready分支没有就地按钮，需关闭重开；前端尚未交叉验证current与generated_at/checked_at的时间一致性，正常后端已经正确生成stale，但异常矛盾响应的防御不足。已有两批共6项Minor继续保留，总计8项，不在本批顺手修复。

审查者没有背书真实外部数据库、远端blob/部署版本、由主代理执行的全量/浏览器门禁及包外修改/备份降级。逐项裁定：SQL静态审查与SQLite模拟不代替真实DB；本地来源核对不代替部署探测；全量门禁以主代理原始日志和二进制摘要为准；配置JSON只迁移配置，原生观察属于整套主库运行记录，不能由配置合并重建，降级仍需匹配程序/journal版本。以上分别保留部署验收、来源差异、证据归属和整套恢复风险，详见本计划SDD ledger。

L01三批本地合同验收已具备：账号能力/凭证恢复、provider失败与局部模型保留、原生额度/未知reset分别有证据。按总账“本地交付与残余边界分栏”的规则，本地L01可完成，累计31/40；未核验平台/真实部署的事实继续未知，并不因勾选改变。下一项L02先形成[本地合同与快照审计起点](L02-existing-protocol-contract-audit.md)，尚未改协议产品代码。

本次只核对New API固定源码协议。其它平台原生单位、实际上游部署版本、status换算/付款资产和reset没有证据即未知；不会用本地调度时区替代。真实MySQL/PostgreSQL/WebDAV、真实磁盘、生产升级与72小时/7日没有执行。本批没有提交、推送、发布或生产操作。
