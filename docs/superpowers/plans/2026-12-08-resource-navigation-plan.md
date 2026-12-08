# R03 · 深链接定位与返回连续性实施计划

> **For agentic workers:** 使用 executing-plans、systematic-debugging、test-driven-development 和 webapp-testing；当前只实施R03，R02已于5f6ebc7完成本地提交。步骤逐项勾选，通过本项全部关口再进入R04。

**Goal:** 站点/账号/渠道的跨页定位与浏览器返回始终落在正确对象和范围，正常、隐藏、缺失、不可读取各有明确结果。

**Architecture:** 复用现有React、HashRouter与列表读取。站点/账号目标先从确认数据与完整筛选结果解析，再切页，最后在目标DOM挂载后聚焦/滚动；导航提示独立于业务错误。按resource+独立history.state条目身份保存非秘密列表视图与滚动位置，sessionStorage失败时回退有界内存。渠道保留独立编辑快照/只读诊断语义，返回时复原其完整服务端查询范围；不为导航执行管理写请求。

**Tech Stack:** 现有React/TypeScript、Node测试、Vite和Playwright；不新增依赖。

**Spec:** [总纲R03、F08、全局约束与逐项深测约定](2026-12-07-product-polish-master-plan.md)。

## Global Constraints

- 阶段0–4共40项；阶段5及团队能力暂缓，储备不计当前完成率。
- 先复现问题、固定验收，再实现；下一项产品实现必须等R03审查和深入测试通过。
- 缺失不等于读取失败；筛选隐藏不等于已删除；DOM未渲染不能用于判定数据不存在。
- 保留R01范围隔离与批量目标约定、R02共享传输取消；未知对象不打开凭证操作。
- 导航只保存搜索/筛选/排序/分页/滚动位置，不保存表单、秘密、选择集或编辑草稿。
- 减少动画时自动定位不用smooth；键盘可发现目标，滚动等待可取消，旧导航不得抢回焦点。
- 使用隔离合成数据；不真实探测/签到/调用、不推送/发布/生产变更。无新增后端持久化，数据库写失败/重启恢复不作为本项证明；浏览器重载与存储拒绝适用。

## 设计取舍

沿用现有查询参数表示目标，按历史条目保存列表视图。把所有筛选改写URL会扩大R01查询改动并影响诊断参数；只保存每页最后视图会让不同历史条目互相覆盖，因此不采用。sessionStorage用于同标签页重载连续性，拒绝存储时内存仍可返回；缓存有界，过旧条目回到正常默认范围。

## Review Focus

1. 页外目标与DOM挂载竞态：先数据判定、再切页；缺失提示不能残留。
2. 快速换目标、慢读/503、卸载/迟到结果：只允许当前目标移动焦点，错误不假称不存在。
3. 同路径不同历史条目及渠道编辑/诊断关闭：各自恢复查询范围，不重新打开已关闭编辑，不覆盖R01选择/范围保护。
4. sessionStorage写失败、损坏、超大页码/非法重复ID：安全降级，不误定位/误操作；重载可恢复有效视图。
5. 返回时数据量变化、减少动画、小屏/键盘：页码夹取到有效范围，滚动不抢焦点，目标行可读且可操作。

## Task 1 · 完整R03交付

**Files:** 修改`console/src/pages/routeNavigation.ts`/测试、SitesPage.tsx、AccountsPageV2.tsx、ChannelsPage.tsx；新增小型resourceListNavigation.ts/测试与useResourceListNavigation.ts、导航局部提示组件（按需）；新增`scripts/resource_navigation_smoke.py`；更新Makefile、验证文档、总纲与`web/console`生成物。

**Interfaces:** 消费确认inventory、visible完整列表、独立历史条目身份/search、分页大小与DOM refs；产生纯函数目标解析结果（idle/invalid/loading/unavailable/missing/hidden/found及目标页）与历史条目的非秘密视图/位置。渠道独立编辑快照仍使用既有getChannelEditor，不从当前页推断存在性。

- [x] 写浏览器回归并在当前构建复现：页外站点错误残留、筛选隐藏误报、减少动画仍smooth、离开/返回丢范围。读取失败、已删、正常目标与渠道独立读取同时固定验收。
- [x] 为目标解析、非法/重复ID、每条目独立返回状态、存储拒绝/损坏写真实行为单测；初始缺少接口为接口RED，历史身份另有真实断言RED→GREEN，核心缺陷由浏览器RED覆盖。
- [x] 实现数据优先目标状态、可取消的渲染后焦点、减少动画、局部恢复/清除筛选入口，去掉DOM不存在导致业务错误的路径。
- [x] 三页接入有界历史视图/位置；保留不同条目与渠道筛选；手动翻页不被原目标反复拉回；返回/重载/数据缩减恢复合理位置。
- [x] 浏览器覆盖正常/缺失/隐藏/读取失败重试/慢读/取消卸载/迟到成功和错误/连续换目标/手动翻页/返回与前进/重载/存储拒绝、390/1024/1280/1440、暗色/键盘/减少动画；39/39，零意外写/外网，服务关闭。
- [x] console全量595/595、类型检查/生产构建、R01全21项与R02全56项回归、本地Go构建通过；9个源码/55个资源摘要已核验，实际截图已审阅。
- [ ] 独立只读审查，关闭Critical/Important并保留Minor/真实环境边界；文档一致、本地提交，再启动R04。

**Commands / Expected:** `node --test console/src/pages/routeNavigation.test.ts console/src/pages/resourceListNavigation.test.ts`先行为断言FAIL、最终全PASS；console目录`npm test`/`npm run typecheck`/`npm run build`退出0；`python -B scripts/resource_navigation_smoke.py --root . --output <new owned dir> [--case <name>]`初始指定缺陷FAIL，最终完整矩阵零失败/意外事件且server_closed=true；R01/R02各用新输出目录；`go build -tags sonic -buildvcs=false -o <owned executable> .`退出0。

最终证据：[R03验证记录](../../research/2026-12-08/R03-verification.md)、[来源与结果摘要](../../research/2026-12-08/R03-browser-summary.json)。原始失败和复验记录保留在本项工作树SDD目录；R09现场/O08长期仍另验。
