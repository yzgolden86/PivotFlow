# G01 · 日常验证前移实施计划

> 按 executing-plans 在当前独立分支逐项实施。用户已批准个人体验主线，要求每项深入测试后再进入下一项。本计划只负责G01验证基础，不修改R阶段产品行为。

**目标：** 每个PR/main变更都运行Go、console类型与单测/构建、静态登录、lint和关键合成浏览器；定期补race和真实数据库矩阵。数据库测试缺失build tag、没有执行或被跳过时必须失败。

**设计与总纲：** [个人体验工作总纲](2026-12-07-product-polish-master-plan.md)。保留现有工具链与锁文件，以可复用Makefile入口和小型Go JSON结果检查器连接工作流，不引入测试框架。

**文件责任：** `.github/workflows/test.yml`为日常检查；新增`.github/workflows/extended-test.yml`为手动/每周完整检查；`Makefile`为本地同名入口；`scripts/verify_go_test_report.py`仅验证指定包/测试的真实执行结果；`scripts/test_verify_go_test_report.py`用受控Go JSON文件调用真实CLI验证退出码；`docs/development-validation.md`说明入口、tags、证据及未运行边界。

**接口：** `python -B scripts/verify_go_test_report.py REPORT --package PACKAGE --require-test TEST`，成功退出0并打印`passed:true`及实际测试数；缺文件/空文件/坏JSON/失败/跳过/所需测试缺失/包未正常结束均非0。不回显测试Output或连接字符串。

**审查重点：** PR禁止静默跳过；必需步骤不使用continue-on-error；浏览器只用loopback合成API、输出目录独立；固定Node/Go来源一致；数据库用明确DSN，不能因Docker不可用绿过；日志制品保留失败证据；完整矩阵按风险分离但可手动运行。

### Task 1: G01 日常验证关口

- [x] 写结果检查器的CLI行为测试；先运行并观察缺少检查器导致的失败。
- [x] 实现检查器；运行正例、故障/跳过/损坏/错误包/未结束等负例，全部通过。
- [x] 修改Makefile及日常/完整工作流；日常运行所有必需快速检查，完整工作流补race、MySQL/PostgreSQL及更广浏览器。与现有release流程边界一致，G02另行处理。
- [x] 在独立worktree运行Go全internal、console typecheck/test/build、19项静态登录和选定合成浏览器；实际运行的完整结果保存到本计划workspace。
- [x] 故障注入：在任务自有临时文件中分别破坏Go断言、TS类型、Node断言、浏览器断言，确认对应入口非0，恢复后验证绿色；检查器拒绝DB跳过/空选择等假绿。
- [x] 校验workflow语法及Makefile入口；实际race/数据库能运行则执行，不能运行记录原因，不称通过。
- [x] 审查diff、更新G01验收记录和主账本后，再开始下一项产品实现。保留本地提交检查点；不推送、不发布。完整目标最终先交付本地预览供用户查看。

**通过命令：** `python -B -m unittest discover -s scripts -p test_verify_go_test_report.py -v`；`go test -tags sonic ./internal/... -count=1`；console下`npm run typecheck`、`npm test`、`npm run build`；`node --test web/auth/*.test.js`；`python -B scripts/login_reliability_smoke.py --root . --output <owned output>`；`python -B scripts/console_history_smoke.py --root . --output <owned output> --case history-slow-stats --case history-stats-error --case history-attempt-visibility --case history-models-mobile`。通过定义为命令退出0、报告存在且实际断言非0，所有故障注入按预期失败。

**结果：** G01交付和本地深入验收完成。实际记录及DB/race/托管未验证边界见[验收记录](../../research/2026-12-08/G01-verification.md)。
