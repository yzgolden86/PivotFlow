# PivotFlow 最终本地预览验证

日期：2026-12-13。最后复核：手机概览窄屏修复并切回正式端口后。范围：[个人体验主线总纲](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)。

## 交付结论

已用当前工作树构建并启动隔离合成数据的本地预览：

```text
http://127.0.0.1:18087/web/console/
```

登录用户为 `admin`，密码使用本次启动环境变量 `PIVOTFLOW_PASS`（`password`）。服务只监听回环地址，数据库、journal、模型目录缓存和二进制均在 `.superpowers/final-preview-20261213/`，没有连接真实站点、真实凭证或生产数据。

这次交付校正了推进顺序：最终交付先给用户可运行、可检查的本地预览；40 项账本继续约束质量和完成边界，但不要求先凑满 40/40。G02 的正式发布资源门禁、O08 的 72 小时/7 日长期观察、L02 的扩展兼容矩阵仍是发布或长期证据，不作为本地预览前置条件。

手机概览在 `390px` 下曾出现三张摘要卡被压成一字一行。修复后 `.dashboard-overview-strip` 在窄屏改为单列，三张卡均为 `362px` 宽，主值高度与行高同为 `23.25px`，保持单行；桌面布局不变。修复前截图保留为 `.superpowers/final-preview-20261213/mobile-dashboard-before-fix.png`。

## 构建与运行身份

| 项目 | 值 |
| --- | --- |
| 分支 | `feat/personal-experience-20261207` |
| 源码 HEAD | `42347b3e273311271c5a80792831531ad2866ab1` |
| 工作树 | dirty，保留既有未提交实现 |
| 控制台 | `npm run build` 从当前 `console/` 产物重建 |
| Go 构建 | `go build -tags sonic` |
| 二进制 SHA-256 | `CEE5391EF7B26E1E317C70258B940A2F89E25FA325AB4A296A2B1C8024AA6716` |
| 预览 PID | 54196 |
| 健康检查 | `/health/ready` 返回 `ready`、`blocked=[]` |
| 模型目录网络同步 | `model_catalog_sync_interval_hours=0` |

修复前二进制保留为 `.superpowers/final-preview-20261213/pivotflow-pre-dashboard-mobile-fix.exe`（SHA-256 `B068E6C95DCA75C8ECEE6763478EF824B9B9C5EA2053070238AC115FBF2C9011`）。手机修复验证期间曾在 `18088` 启动临时实例，验证后已停止；正式端口 `18087` 已停止旧进程并使用新构建重启，最终交付地址仍为 `18087`。

模型事实页使用 2026-12-09T21:18:14Z 获取并固定在 `model-catalog.json` 的本地快照，页面明确显示目录采集时间；它不是本次联网刷新，也不代表供应商当前价格。

## 合成数据

| 数据 | 数量/范围 |
| --- | --- |
| 站点 | 4 个合成站点 |
| 账号 | 6 个合成账号 |
| 渠道 | 5 个合成渠道 |
| 下游令牌 | 4 个演示令牌 |
| 上游日志 | 2,842 条固定种子日志 |
| 完整请求时间线 | 48 条合成 `request_traces`，含成功、429 重试救回、最终 500 与取消 |
| 模型事实 | 212 个本地快照模型，含供应商、参考价和采集时间 |

请求时间线中的模型、渠道、延迟和状态均为固定合成数据，用于检查页面信息组织、筛选、详情和时间线，不是实际调用结果或账单。

## 浏览器验证

使用 Chromium、无代理、独立浏览器上下文，登录后逐页等待实际标题出现并截图。

桌面 `1440×1000`，10 个页面全部通过：

- 系统概览、模型事实、模型路由、渠道分发、站点管理。
- 账号管理、请求日志、数据面板、运行健康、系统设置。
- 控制台错误 0、页面异常 0、HTTP 失败响应 0。
- 最终端口复验证据：`.superpowers/final-preview-18087-desktop-20261213/verification.json`。

手机 `390×844`，5 个代表页面全部通过：

- 系统概览、渠道分发、请求日志、模型事实、系统设置。
- 控制台错误 0、HTTP 失败响应 0。
- 页面 `scrollWidth` 均等于 `390`，没有整页横向溢出。
- 系统概览三张摘要卡为单列，宽度均为 `362`，主值高度/行高均为 `23.25px`，均为单行。
- 最终端口复验证据：`.superpowers/final-preview-18087-mobile-cdp-20261213/verification-mobile-cdp.json`。

原有桌面/手机截图保存在 `.superpowers/final-preview-20261213/`：

```text
verification.json
verification-mobile.json
dashboard.png
model-catalog.png
routing.png
channels.png
sites.png
accounts.png
logs.png
stats.png
health.png
settings.png
mobile-dashboard.png
mobile-channels.png
mobile-logs.png
mobile-model-catalog.png
mobile-settings.png
```

最终端口复验另存于：

```text
.superpowers/final-preview-18087-desktop-20261213/
.superpowers/final-preview-18087-mobile-cdp-20261213/
```

## 最终门禁

- `npm test`：`750/750` 通过，`0` 失败、`0` 跳过。
- `npm run typecheck`：应用与测试两套 TypeScript 配置均通过。
- 文档校验：`266` 个项目 Markdown 文件通过，另跳过 `9` 个仅本地 `.tmp-*` 链接。
- `/health/ready`：`ready`，`blocked=[]`。
- O08 soak 未被重启：Runner `49208`、Service `9200` 继续运行，最近样本仍由同一服务进程产生。

## 未覆盖边界

- 预览没有调用真实提供商，没有验证真实凭证、真实模型接受性、真实账单或真实故障。
- 没有执行 Docker、五平台发布、签名、升级回退或生产部署。
- 没有完成 O08 的 72 小时同服务记录，也没有执行经授权的 7 日真实部署观察。
- 模型目录快照固定在 2026-12-09，不代表当前供应商目录或价格。
- 预览进程与本机其他开发进程共用当前代码工作树，但不是正式发布制品。
