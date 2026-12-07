# G01 开发验证关口 · 验收记录

基线`5b994f248d6551f17f09e373b3d0a5e41bd2a32d`，独立分支`feat/personal-experience-20261207`。本项只修改CI、Makefile、测试结果检查器和说明，不修改网关业务/UI行为。Windows本地验证与GitHub托管执行分开记录。

## 实际验证

| 检查 | 结果 |
| --- | --- |
| `go test -tags sonic ./internal/... -count=1` | 全部通过；app379.507s、storage235.162s、storage/sql150.703s，本次Windows环境成绩，不是性能承诺 |
| console `npm run typecheck` | 通过，含app/test两个tsconfig |
| console `npm test` | 567通过、0失败、0跳过；故障撤销后再次通过 |
| console `npm run build` | 通过；构建与基线资源内容相同，未引入产品生成物差异 |
| `node --test web/auth/*.test.js` | 19通过、0失败 |
| `make ci-guard-test` | 15项CLI行为测试通过；初始11项先失败后通过，审查补充3个错误生命周期先失败后通过，并覆盖并行子测试pause/cont |
| `go run ...actionlint@v1.7.12 -shellcheck= -pyflakes= ...` | 两个工作流语法/表达式检查通过；没有声称已执行shellcheck/pyflakes |
| `go run ...golangci-lint@v2.12.2 run --timeout=10m` | 0 issues |
| 登录合成浏览器全场景 | 50检查通过；浏览器/服务均关闭、无外部请求 |
| 日志关键浏览器 | 慢统计、统计失败、失败尝试、手机详情4场景通过；意外事件0 |
| 扩展对齐浏览器 | 20场景通过；意外事件0、服务关闭 |
| 真实Go JSON输出正例 | 从隔离测试模块实际运行`go test -json`，检查器正确接受完整执行 |

本地详细日志、截图和JSON位于本分支`.superpowers/sdd/2026-12-08-development-gates-plan/`，包含`lifecycle-red.log`、`lifecycle-green.log`和`verified-failure-injection.json`。日常/定期CI会将数据库与浏览器证据上传为7日artifact。

## 反向验证与恢复

1. 用真实Make后端入口运行故意失败的Go断言，命令非0；恢复后为0。
2. 在console临时加入类型错误，原生`npm run typecheck`退出2并报告TS2322；移除后通过。
3. 临时加入Node失败断言，`npm test`得到567通过/1失败、退出1；移除后恢复567通过。
4. 临时将登录页最小宽度设为2000px，实际1440/940/390浏览器均发现溢出、退出1；恢复原始CSS后3尺寸均通过。
5. 检查器拒绝空/缺失/坏JSON、错误包、根测试缺失、跳过、失败、未结束子测试、重复执行和顺序错误。错误结果不回显测试Output内容。

Windows Make/MSYS shell和Python子进程调用npm的早期探针因环境原因失败，均不算有效反向验证。最终采用上述已出现预期诊断的原生命令，临时源文件/CSS全部恢复；三处探针产生的空目录已清理。

## 审查与修复

独立只读审查发现检查器仅累积成功标记，会接受不完整执行。本项补包与测试生命周期，在3个新回归先失败后完成修复，15项整套通过。race入口增加`-count=1`以强制重新运行，Linux完整工作流显式启用CGO。数据库根测试正则使用双引号，避免Windows将单引号当作模式内容而空选测试。

## 仍需单独核验的环境边界

- 本机Docker Desktop后端不可用。实际`make postgres-test`和`make mysql-test`都启动了正确测试，Go报告skip，新检查器按预期拒绝，Make退出非0。**这证明拒绝假绿，不表示两个数据库业务契约通过。** 真实数据库验证仍由CI临时服务或之后可用的隔离环境执行。
- 本机没有可用C编译器且当前CGO关闭；`go test -race`明确失败，**未将race列为通过**。Linux工作流已配置完整race及实际双库矩阵。
- 未推送或触发GitHub托管工作流，因此本项仅能声明工作流本地静态验证和各可运行入口通过，不能声明GitHub首次运行成功。
- 最终包资源一致性交给G02；G01新增的浏览器检查会随R/U任务补充各自回归，当前不提前声称这些产品问题已修复。

G01交付与本地验收完成。上述真实DB/race/托管执行边界保留在最终整体验证清单，不能被后续进度覆盖。
