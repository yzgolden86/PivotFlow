# 开发验证入口

日常PR/main自动执行Go单测、console类型检查/单测/生产构建、静态登录测试、Go lint、关键合成浏览器及真实PostgreSQL契约。每周和手动触发的Extended verification再执行全量race、MySQL/PostgreSQL矩阵及更广浏览器场景。测试数量随代码增长，实际数量以每次报告为准。

## 本地入口

先在console目录执行`npm ci`。Go版本来自`go.mod`，CI采用Node24和Python3.13；浏览器依赖固定在`scripts/requirements-browser.txt`，使用`python -m pip install -r scripts/requirements-browser.txt`及`python -m playwright install --with-deps chromium`安装。

| 命令 | 范围与通过条件 |
| --- | --- |
| `make verify-fast` | Go internal全量、结果检查器与基线工具单测、静态登录、console类型/单测/构建；任何非0均失败 |
| `make baseline-test` | 确定性规模/关联/10万请求遍历、CLI与报告完整性 |
| `make browser-baseline` | 四种固定规模×五页×桌面/手机×三次，记录截图/环境/资源摘要和观测时间 |
| `make browser-smoke` | 渠道OAuth状态核对/显式刷新/已知结果恢复/草稿模型冲突、管理员全部退出/退出失败重试/迟到新会话保护、接入令牌与条件独立读取/权限切换、深链接定位/返回/重载、渠道范围、独立读取/局部重试/超时、登录、失败尝试和手机详情；只用loopback与合成API，不读真实数据 |
| `make postgres-test` | `sonic postgres_integration`及TestPostgres；真实包和所需测试必须完整通过，跳过即失败 |
| `make mysql-test` | `sonic mysql_integration`及TestMySQL；真实包和所需测试必须完整通过，跳过即失败 |
| `make race-fast` / `make race` | 高价值子集/全internal race；需要Go支持的C编译工具链 |
| `make verify-extended` | 快速集、race子集、两个数据库、关键浏览器与个人规模基线；必须全部具备环境且通过 |

Windows PowerShell可直接执行上表目标里的Go/Node/Python命令。GNU Make通常使用POSIX shell；缺少该环境时不把shell启动失败称为产品失败。可以设置`PYTHON`、`GOTAGS`、`CI_RESULTS`和race并行度，不修改锁文件。浏览器输出目录每次使用新路径，尤其登录脚本会拒绝覆写旧证据目录。

## 不允许静默跳过

数据库tests保留本地开发时Docker不可用可skip的原合同；CI/Make入口另外验证`go test -json`。`verify_go_test_report.py`要求指定包和根测试真实成功，拒绝空文件、选错tag、跳过根/子测试、失败、损坏或未完成的报告。Go命令退出码和JSON检查必须同时成功；检查器不会回显包含连接信息的测试Output字段。

`CI_RESULTS`默认`.tmp-ci`，数据库JSON和浏览器报告/截图由工作流按失败同样保留7日。数据库DSN仅指向CI临时服务；开发者如自行指定DSN，应使用隔离测试库。集成测试会建立和迁移其合成数据，不能指向生产库。

## 验证记录

每项修复先固定具体失败行为，再完成局部测试和整套相关测试；必要时注入超时、取消、迟到响应、并发、写失败或重启。用临时故障让检查失败、恢复后再通过，证明检查能发现问题。合成浏览器结果不代表生产数据库性能或长期稳定性；CI流程修改的本地验证与GitHub托管实际执行分别记录，未经推送不会声称已在GitHub跑过。

G01实施计划：[日常验证前移](superpowers/plans/2026-12-08-development-gates-plan.md)。完整范围与进度：[个人体验总纲](superpowers/plans/2026-12-07-product-polish-master-plan.md)。最终先交付隔离数据的本地预览供用户审阅。

固定输入、重放及故障索引：[个人使用验收基线](testing/personal-baseline.md)。

管理员会话的持久代际、首次升级重新登录、TLS 反代来源与故障恢复见[管理员会话保护](admin-session-security.md)；R05最终证据见[验证记录](research/2026-12-08/R05-verification.md)。本地Go会话/迁移验证使用临时SQLite；浏览器会话动作使用合成接口，两个关口互不替代。

渠道OAuth的状态、密钥与恢复流程见[渠道凭证恢复](channel-oauth-recovery.md)，R06本地验收见[验证记录](research/2026-12-09/R06-verification.md)。恢复仅补存已知结果，未知兑换不会自动重试。
