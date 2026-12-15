# U01 · 建立可复用的界面与状态规范实施记录

**目标：** 为页头、工具栏、列表行、状态、详情、空/错/加载、提示与切换控件提供一组可复用语义；一页样例在明暗主题、舒适/紧凑密度下可读可达。

**范围：** 阶段2的U01。只建立共享样式契约和样例路由；不批量重写各业务页，不把预览路由加入正式导航。

## 采用方案

1. 在`styles.css`增加`--space-xs`…`--space-xxl`语义别名，映射到既有4/8/12/16/24/32间距令牌；正文/辅助字号采用14/16/12px边界。
2. 增加`.pf-page`、`.pf-toolbar`、`.pf-row`、`.pf-detail`、`.pf-state`、`.pf-switch`与两种密度变量；样例页局部切换`data-density`即可生效。
3. 新增`/design-system`样例路由，集中展示页头、工具栏、列表行、状态、详情、空/错/加载、提示和切换控件；复用`PageHeader`/`OperationNotice`，不引入新组件库。
4. 修复审计发现的签到说明与请求步骤符号10px小字：整体提升到12px；预览中的状态徽章、主按钮与暗色文字继续走既有主题令牌。
5. `ui_design_audit.py`纳入样例页，验证明暗两档无小字、溢出、图标错位或报错，并验证密度切换改变页面间距；无导航高亮的预览页不再误报色调不一致。

## 验证记录（2026-12-10）

- RED：`u01DesignSystem.test.ts`先因缺少令牌、样例路由与语义标签失败；`ui_design_audit.py`首次运行发现签到/日志页共18处10px可读性问题。
- 目标测试：`console/src/pages/u01DesignSystem.test.ts` 5/5通过；`npm test`总计645/645通过。
- 静态与构建：`npm run typecheck`、`npm run build`均退出0。
- 浏览器：`ui_design_audit.py --out .tmp-u01-design-audit-final5`覆盖12个路由×明暗2档共24页；`passed=true`，24张截图，`smallText=0`、`overflow=0`、`centeredIconIssues=0`、`toneMismatch=0`、`density=0`，页面错误0。
- 视觉复核：查看`design-system-light.png`与`design-system-dark.png`，确认主按钮、状态徽章、说明文字与三种状态框在明暗主题下可读。

## 残余边界

- 本项完成的是可复用规范和一页样例；U02–U10的逐页迁移与真实用户任务验收仍按各自任务单独记录。
- 审计使用合成数据、内置Chromium和本地静态资源；不替代真实部署、真实浏览器矩阵或长期现场观察。
