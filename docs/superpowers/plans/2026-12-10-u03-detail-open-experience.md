# U03 · 详情页和日志打开体验实施记录

**目标：** 资源详情与完整请求弹层以对象为标题，长ID可复制且不撑坏布局；快速切换详情不会串内容；慢读、缺失记录与错误都有可恢复入口；关闭或返回后焦点回到原操作。

**范围：** 阶段2的U03。复用现有`ResourceDetails`、`OperationDetails`、`RequestHistoryView`与`requestTraceLoader`；不重做日志筛选（U04）、统计图表（U05）或设置表单（U07）。

## 采用方案

1. 共享`Modal`新增可选`id`/`eyebrow`：标题保持“站点详情/令牌详情/完整请求”等对象语义，长ID放在独立的`code.modal-title-id`轨道，支持折行与完整`title`提示。
2. `useFocusLayer`记录层打开瞬间的`document.activeElement`作为默认返回目标；显式`returnFocus`仍优先，兼容动态弹层与嵌套层。
3. 请求详情标题从`完整请求 <ID>`改为对象标题加独立ID轨道；复制诊断继续走`buildRequestDiagnostic`，只复制白名单字段与经过脱敏的尝试摘要，不复制凭证、Cookie、Authorization或原始响应体。
4. 详情布局保留摘要、事实、时间线与截断提示的分层；长列表有16rem有界滚动，窄屏降为单列；完整请求弹层在现有宽弹层规则中使用独立标题轨道。
5. 现有`requestTraceLoader`继续负责并发共享、8秒上限、三次短退避、手动重试与取消；本项不重复实现加载状态机。

## 验证记录（2026-12-10）

- RED：新增`focusLayers.test.ts`与`u03DetailExperience.test.ts`共5项契约测试，首次运行3项失败：默认焦点返回目标未捕获、弹层标题/ID轨道不存在、请求详情标题仍把长ID放在标题里。
- 目标测试：实现后`--test-name-pattern=U03`为655/655通过；完整`npm test`为**655/655**通过。
- 静态与构建：`npm run typecheck`退出0；首次`npm run build`受本机esbuild进程启动限制返回`EPERM`，显式指定`ESBUILD_BINARY_PATH`为仓库内`node_modules/@esbuild/win32-x64/esbuild.exe`后构建退出0，2028模块转换完成。
- 浏览器布局：`scripts/console_layout_smoke.py --output .tmp-u03-layout --max-seconds 240`覆盖41场景、1268条断言全部通过，95张证据图、0意外请求/变更、服务正常关闭。
- 请求详情专项：`scripts/docs_screenshots.py --request-history-qa --output .tmp-u03-detail-evidence`覆盖49项检查全部通过：弹层获得焦点、Esc后焦点返回触发行、深链接、时间线按尝试号排序、诊断JSON无注入秘密、404慢记录自动检查后显式重试成功、390/320视口无横向溢出、4条预期404浏览器事件之外无意外事件。证据含`desktop-1440-dark-detail.jpg`、`mobile-390-light-pending-404.jpg`与`mobile-320-dark-detail-timeline.jpg`。

## 残余边界

- 专项QA使用合成请求与本地静态资源；真实浏览器矩阵、真实触摸设备、真实上游慢记录和真实用户任务观察仍单独记录。
- 不声明U04日志筛选、U05统计图表、U07设置表单已完成；共享弹层样式改动仅覆盖标题轨道与焦点语义。
