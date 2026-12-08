# R02 · 独立读取、局部恢复与真实未知状态

> 使用 executing-plans、systematic-debugging、test-driven-development 与 webapp-testing。R01于1eb47f5完成验收提交，当前只实施R02。

**目标：** 数据面板、上游日志/进行中和签到中心的每个读取都有独立有界状态；某个依赖慢/503不隐藏已成功内容。当前范围快照可保留并明确过期，首次失败不假空/0，局部重试只读取对应依赖，缺失余额可由轮询恢复。

**Spec：** 总纲R02/F02及逐项深测约定；R09现场余额诊断、U04筛选视觉、R07后端签到持久化仍归各自任务。

**选择与架构：** 采用现有useReadSnapshot的12秒时限、范围投影、取消/代际保护；不引入新状态库、不等待allSettled整体收集。Stats主数据、dashboard汇总、range选项、trend独立；余额记录不依赖请求筛选，接受已成功stats和每分钟/回可见时的独立记录读取，轮询可初始化缺失记录。同范围降级读取保留已确认余额，主读进行中轮询不重叠；新前台读使旧轮询失效。Logs主列表与range bootstrap、自动刷新设置独立；设置失败不声称已关闭自动刷新。进行中及调试读取同样有界和可重试。签到inventory与attempts独立，缺少inventory仍可看明确账号ID的历史，但禁止用未知账号执行签到；有inventory而历史失败仍可操作账号。缓存force替换挂起请求并以promise身份保护回写/清理。

**文件：** StatsPage.tsx、LogsPage.tsx、CheckinsPage.tsx；balanceHistoryPolling.ts/测试、balanceHistorySnapshot.ts/测试；api.ts、siteReadCache.test.ts；共享局部读取反馈组件；scripts/local_read_isolation_smoke.py；Makefile、web/console、验收文档与总账本。

**读取界面约定：** 首次/跨范围错误显示“—”及局部重试；同范围有数据时保留数据并在区域内注明上次快照。选项不可用只禁用依赖它的选择器，固定选项/主内容可用；已选值始终可识别。余额始终有成功、空、待加载、失败四类出口，失败不能一直“正在读取”。历史/进行中失败不可当无记录。记录来源账号未知时显示ID及不可操作原因，不假造站点。

## Task 1：独立读取与深度验收

- [x] 浏览器先固定统计选项503、dashboard503、stats503/余额停转、日志bootstrap503、签到attempts503/inventory503的失败行为，真实运行RED后才改产品。
- [x] 实际API测试暴露inventory/attempts的force挂起和旧缓存回写；补轮询忙时跳过及缺失余额首次降级快照测试，运行RED。
- [x] 将读取分开，成功区域立即就绪；补局部加载/错误/重试、同范围快照提示及未知数字；局部重试、主读超时和缓存替换均有界；正常返回不伪造错误。
- [x] 深入浏览器逐个故障依赖，覆盖正常/慢/503/超时、只重试故障区域、同范围失败保留、跨范围拒绝旧成功/旧错误、卸载/返回、手动与轮询竞争、余额首次失败后恢复、缓存挂起强制恢复和签到未知账号不能写；1440/1280/1024/390、暗色/键盘实际检查。
- [x] console全量单测/typecheck/build、R01/完整请求独立加载/余额既有交互回归、Go本地构建；证据文档已同步。
- [x] 独立只读审查完成并关闭Critical/Important发现，更新总纲/子计划/进度后本地提交，再启动R03。

**命令与预期：** `python -B scripts/local_read_isolation_smoke.py --root . --output <new owned dir> [--case <case>]`初始明确行为失败，最终全矩阵0失败/意外事件且服务关闭。console `node --test src/siteReadCache.test.ts src/pages/balanceHistoryPolling.test.ts src/pages/balanceHistorySnapshot.test.ts`从指定断言失败到全通过；`npm test`、`npm run typecheck`、`npm run build`均退出0。R01/既有history与balance脚本复用已确认参数。

**最新验证：** [R02深入验证](../../research/2026-12-08/R02-verification.md)，审查修复后56项浏览器、587项console测试、15项目标行为测试及R01/余额/请求历史回归通过；Important已关闭，默认输出目录复用的Minor延期并记录新CI_RESULTS用法。

**Review focus：** 成功区域不得因旁支挂起而等待；重试只影响自己并可替换未结束传输；范围切换立即隔离旧数值/标签；计时器/轮询卸载清理且旧结果不能覆盖新结果；读取未知不能激活签到写入或假造0。写/磁盘故障与后端重启不适用于本项无新增持久化的读取改动，HTTP读失败、前端重载/卸载和写前可操作对象仍必须测试。无真实上游、DB/现场/长期完成声明。
