# G03 · 个人体验固定验收基线

> 使用executing-plans；前项G01已完成本地验收，提交cf5ebf6。当前只建设基线，不提前修改R/U阶段的产品行为。

**目标：** 固定空项目、1站点、20站点/100账号/100渠道/1000模型/10万请求摘要、120站点分页的合成输入；以当前生产构建记录桌面与手机的真实浏览器结果、环境、资源身份与本地性能样本，后续每项复用相同输入。

**文件责任：** `scripts/personal_baseline_data.py`为无外部依赖、固定时点、确定性fixture与有界请求分页；`scripts/personal_baseline_api.py`为纯数据只读适配，列表/汇总/详情/诊断不借无关模板；`scripts/test_personal_baseline_*.py`测试规模、引用关系、混合结果、分页及不可变性；`scripts/personal_baseline_smoke.py`复用既有静态服务/浏览器隔离，不访问真实管理/上游；`docs/testing/personal-baseline.md`保存场景入口与故障索引；证据在本计划workspace。

**接口：** `build_fixture(profile: str) -> dict`返回sites/accounts/channels/models及请求总数；`request_page(profile: str, offset: int, limit: int, outcome: str='') -> dict`返回items/total/offset/limit，limit1–200，非法参数明确拒绝；`fixture_identity(profile: str) -> str`标识固定算法/时点/配置。profile为empty/single/personal/pagination。请求页按索引生成，不能为取20条先生成10万完整对象。

**验收：** fixture内容可重放、数量和引用一致、URL全部example.invalid、无可用凭证；初始CLI/单测先失败再实现；正常页0/1/大量数据在1440/390宽度可读且无页面溢出/意外请求。环境包含系统/CPU数/内存、Node/Go/Python/浏览器、源码提交与构建摘要、网络模拟方式、每次可用时间与DOM节点数。先记录本机零网络延迟合成基线，不能据此承诺真实数据库p95。200ms网络、状态/恢复问题的适用故障在后续R任务各自复现并挂入场景索引。

**审查重点：** 空fixture不借旧模板数据；账号/渠道/模型关联完整；10万请求不是虚假count而是完整可分页生成的确定性集合；分页无重复/漏项；不因测试读取真实账户；结果与失败/取消/恢复覆盖状态准确分栏。

### Task 1: G03 固定输入与浏览器基线

- [x] 先写规模、关联、分页/边界、确定性和无秘密的行为测试并观察失败。
- [x] 实现fixture及索引分页，整套行为测试通过。
- [x] 增加合成浏览器入口，复用已构建资源与只读API保护，固定日期，采集桌面/手机与重复样本。
- [x] 运行全部profiles与实际浏览器；保存环境、资源SHA、每场景时间/截图/请求、错误与有界限制；核对精确行数和身份并启用`--interactions`验收分页/筛选/详情/诊断。
- [x] 固化401/429/超时/慢读/写失败/重启的场景索引，指向可实际执行的现有Go/浏览器测试；未在本项运行的准确标明。
- [x] 审查、验证脚本与文档、更新总账本和本地提交后，再进入R01产品修复。

**命令：** `python -B -m unittest discover -s scripts -p test_personal_baseline_data.py -v`；`python -B scripts/personal_baseline_smoke.py --root . --output <owned output> --repeats 3`；脚本`--help`/`--list-cases`不启动浏览器。正常与失败记录明确，不能将已知R问题临时改fixture掩盖。

**验收结果：** [G03深入验证](../../research/2026-12-08/G03-verification.md)，全部本地关口通过；真实DB/race/现场/长期边界保持单列。
