# R04 · 接入按需读取与权限连续性实施计划

> **For agentic workers:** 使用executing-plans、systematic-debugging、test-driven-development和webapp-testing；当前只实施R04。R03已提交30c2445。完成本项关口前不开始R05产品实现。

**Goal:** 已有令牌及时可用，配置检查按需且互不拖延，读取失败和未知不冒充空列表，权限清单只适用于当前选择。

**Architecture:** 令牌列表使用getAuthTokenOptions与独立useReadSnapshot；抽出按需配置条件组件并分三个有界快照；保留现有网关模型/探测边界，增加精确元数据代次隔离和有界秘密读取。个人偏好只允许非秘密字段，存储失败保留内存操作。

**Tech Stack:** 既有React/TypeScript、Node测试、Vite、Playwright；无新依赖。

**Spec:** [R04设计](../specs/2026-12-08-connect-read-isolation-design.md)、[总纲R04/F09与全局验收](2026-12-07-product-polish-master-plan.md)。

## Global Constraints

- 主线40项，个人重度使用；阶段5/团队暂缓，储备不计进度。
- 单项先复现、编码、深入验证、独立审查和文档归档；不得提前开始下一产品项。
- 秘密显式读取，精确令牌/协议模型权限保持；未知/失败不是0/空/成功。
- 12秒只读期限沿用本项目组件；测试可映射800ms但明确记录，不能当实际性能或长期结果。
- 全部只读合成API，禁止真实上游与生产写；现场和72小时/7日另验。

## Review Focus

1. 旧元数据快照在刷新503/超时后仍存在时，不能用于秘密/模板/验证；恢复后模型必须重新查询权限。
2. 首次展开/折叠/再展开及局部重试，成功区域不等待挂起区域，取消/迟到不覆盖当前观察。
3. 快速令牌/协议/URL选择、秘密读错ID或迟到、metadata删除/停用/限额变化，旧权限模型不能短暂可用。
4. sessionStorage拒绝/损坏、恢复已删除令牌ID、长名称/无模型，保持真实可恢复状态且不存储秘密。
5. 模板复制、下载与用户显式一次验证的边界；读取重试不能发真实模型请求或重复写，旧probe结果不属于新选择。

## Task 1 · 完成R04

**Files:** 修改api.ts的显式isolated读取分支、ConnectPage.tsx、connectPresentation.ts/测试、scripts/ui_refinement_smoke.py中既有接入断言的按需展开时序、Makefile及验证文档/总纲；新增ConnectConfigurationGuide.tsx、connectConfigurationReads.ts/测试、connectPreferences.ts/测试、scripts/connect_read_isolation_smoke.py；重建web/console。

**Interfaces:** 消费现有getAuthTokenOptions(signal):Promise<AuthToken[]>、useReadSnapshot(key,read,enabled,12000)、getSiteInventory/getChannels的{ isolated: true }独占传输分支、getSiteModels和fetchGatewayModels。buildConnectionGuide允许tokens:number|null以表达未确认元数据，未知提示不误称尚未开始读取为失败。偏好接口只允许tokenId/client/shell/gatewayRoot/model，模型偏好不等同于已授权模型；读取/恢复不得自动reveal或probe。

- [x] 固定正常/挂起站点模型/令牌503不为空/按需读取的实际浏览器RED；辅助纯行为测试区分未知与空，偏好秘密丢弃/写拒绝；先看预期断言失败再实现。
- [x] 拆分令牌、配置区域和局部状态，按需取消/有界读取；旧元数据未确认时禁用权限依赖操作。目标浏览器RED应转GREEN，独立来源与局部重试不扩大读取范围。
- [x] 保留白名单个人选择、精确令牌/协议/元数据代次模型、秘密超时及迟到隔离；添加对应实际失败/并发/取消/重载/存储拒绝测试后实现。
- [x] 完整矩阵及旧接入模板/选择/单次探测回归；console全量/类型/前端/Go构建、实际截图、来源摘要一致。预期全部退出0、无意外网络、服务关闭；不删除断言隐藏问题。
- [x] 独立只读审查；Critical/Important一次修复轮次以真实RED→GREEN及全套通过关闭，记录Minor和未验证边界；同步文档、本地提交后才进入R05。

**Commands / Expected:** `python -B scripts/connect_read_isolation_smoke.py --root . --output <新目录> [--case <name>]`初始预期行为FAIL，修复全PASS且0意外事件/服务关闭；`node --test console/src/pages/connectPresentation.test.ts console/src/pages/connectPreferences.test.ts`对应真实行为RED→GREEN；`npm --prefix console test`、`npm --prefix console run typecheck`、`npm --prefix console run build`、`go build -tags sonic -buildvcs=false -o <owned exe> .`退出0。真实DB/race/现场/长期不由本项代替。

独立审查后同项修正：可选inventory/channels读取使用独占且可取消的传输，不取消其他共享观察者、不回写其缓存；保留既有force/shared合同。其实际旧行为先在读取所有权测试复现，再修复；metadata未知误报无模型按用户排障影响从Minor改判Important，一并RED→GREEN。最终完整45项、R01/R02/R03及旧接入/模板回归、604项console、类型/前端/Go构建均通过；六个源码/55资源与报告摘要一致。三项Important已关闭，[验收记录](../../research/2026-12-08/R04-verification.md)。本项本地关口完成，现场/长期另验。
