# L07 日常批量、筛选与客户端配置效率验证

## 结论

L07 的本地验收完成：可保存的安全请求筛选、按当前范围导出的脱敏日志、带 revision 的渠道优先级行内保存，以及既有批量失败重试和 Connect 客户端模板回归均通过。第一轮独立审查发现的导出完整性、Hybrid 副本落后和真实路由注册三项 Important 均已 RED→GREEN，复核未再发现 Critical/Important；五项 Minor 同步关闭。所有验证只使用合成 API、本地构建资源和临时 SQLite；没有访问真实上游、生产数据库、真实凭证或账单系统。

工作分支为 `feat/personal-experience-20261207`，基线提交 `42347b3e273311271c5a80792831531ad2866ab1`。工作树包含此前任务的大量未提交改动，本次没有 commit、push 或 deploy。

## 交付范围

### 可保存筛选

- 新增版本化 localStorage envelope，键为 `pivotflow.saved-request-filters.v1`。
- 最多 8 条，名称 1–40 字符；同名保存覆盖原范围。
- 只保存 `range`、`outcome`、`upstreamFailuresOnly`、`authTokenId`、`model`、`clientProtocol`。
- 不保存搜索原文、页面地址、请求正文、令牌明文、Header 或凭证。
- 损坏版本、损坏单条、重复 ID 和非法字段逐条忽略；存储不可用或写入失败不阻塞页面。
- 应用筛选回到第 1 页并清空搜索；URL 继续作为刷新、返回和深链接的真实来源。
- 控制台工具栏支持保存、应用和删除；390px 视口下菜单不横向溢出。

### 脱敏请求日志导出

- 新增 `GET /admin/request-traces/export`，管理员与 dashboard 路由均在 `/:request_id` 前注册。
- 复用请求历史的筛选校验、固定时间窗和 API Token 身份隔离；固定从 offset 0 读取，不受当前列表页码影响。
- 单次最多 2000 行或 2 MiB，以先达到的限制为准；多取一行用于判断行数截断。
- 完整性以同一查询额外取回的一行显式判断；即使独立计数在并发删除中偏小，也会校正总数并保守标记截断，不会把刚好达到行数上限说成完整，也不会因 `exported > total` 丢弃文件。
- 下载文档只包含固定请求摘要字段，不包含 `auth_token_id`、正文、Header、endpoint、Key/URL 序号、凭证或原始上游错误文本。
- 管理员可导出实际模型与渠道标签；API Token 会话继续使用不含路由身份的安全投影。
- 前端使用 `AbortController`；支持完整、截断和取消三态。成功提示显示「已导出 X/Y」，截断时明确「不是完整结果」，取消不创建文件。
- 前端解析器显式构造白名单字段，未知附加字段不会透传到下载对象；下载使用紧凑 JSON，避免缩进绕过 2 MiB 的单次数据预算。

### 渠道优先级行内保存

- 新增 `PATCH /admin/channels/:id/priority`，要求正整数 `expected_revision`。
- SQL 条件更新只改 `priority`、`updated_at` 和递增后的 `config_revision`；旧 revision 返回既有脱敏 409。
- Hybrid 模式主库成功后按主库权威结果精确回写本地副本，不再用写入前 revision 做副本 CAS；新增两个独立 SQLite 的正常镜像和副本落后修复测试。
- 控制台支持行内编辑、保存、取消；409 保留草稿、显示最新 revision，并可用同一草稿按最新 revision 重试。
- 409 后继续编辑不会丢失已知最新 revision；表单提交和重试均使用该 revision，直到成功或取消。
- 390px 视口仍保留优先级控件，支持键盘 Enter 进入编辑、Escape 取消，且编辑器不横向溢出。

### 既有能力回归

- `SiteTaskRunner.retryFailed()` 仍只重试确认失败和部分成功项，不重发成功、运行、取消或未知项。
- Connect 四客户端仍使用各自实际协议、可见模型和终端验证路径；秘密不进入 URL、页面存储或持久偏好。

## 自动化门禁

| 门禁 | 结果 |
| --- | --- |
| console 全量 `npm test` | 749/749 通过 |
| console `npm run typecheck` | 通过 |
| console `npm run build` | 通过 |
| L07 筛选/导出定向 Node 测试 | 10/10 通过 |
| L07 浏览器 smoke | 8/8 通过，0 意外事件，服务器正常关闭 |
| Connect 只读隔离 smoke | 45/45 通过，0 失败 |
| 全仓 `go test -tags sonic ./... -count=1` | 全部包通过；app 428.687s、storage 272.134s、storage/sql 119.459s |
| `go vet -tags sonic ./...` | 通过 |
| `go build -tags sonic ./...` | 退出码 0；仅有模块缓存 stat 写权限提示 |
| `git diff --check` | 退出码 0；仅有既有 CRLF 转换提示 |

`go vet` 首轮发现 L07 handler 测试复制了含 mutex 的 `model.Config`；测试改为只解析 `priority/revision` 字段后，定向测试与全仓 vet 均通过。

独立审查首轮发现：导出多取一行未参与完整性判断、Hybrid 副本可能永久落后、路由顺序测试未覆盖生产真实注册。三项均先建立可失败回归再修复；复核确认没有剩余 Critical/Important。另关闭 409 revision 展示、冲突后继续编辑丢失 revision、取消竞态提示、缩进放大下载体积和无效 `custom` 范围标签五项 Minor。

## 浏览器证据

- `docs/research/2026-12-13/l07-browser-smoke/result.json`
- `docs/research/2026-12-13/l07-browser-smoke/saved-filters.jpg`
- `docs/research/2026-12-13/l07-browser-smoke/export-complete.jpg`
- `docs/research/2026-12-13/l07-browser-smoke/export-truncated.jpg`
- `docs/research/2026-12-13/l07-browser-smoke/export-cancel.jpg`
- `docs/research/2026-12-13/l07-browser-smoke/priority-success.jpg`
- `docs/research/2026-12-13/l07-browser-smoke/priority-conflict.jpg`
- `docs/research/2026-12-13/l07-browser-smoke/saved-filters-mobile.jpg`
- `docs/research/2026-12-13/l07-browser-smoke/priority-mobile.jpg`
- `docs/research/2026-12-13/l07-connect-smoke-final/result.json`

对应 smoke 脚本为 `scripts/l07_daily_batch_filter_export_smoke.py`。脚本只允许合成优先级 PATCH，导出和列表均由拦截的合成响应提供。

## 审查与边界

本轮定向审查未发现 Critical 或 Important 阻断项：

- 导出路由顺序、API Token 强制作用域、固定窗口、行数/字节截断和禁止字段均有 Go 与前端回归。
- 前端导出解析不再使用整对象类型断言，未知字段被显式丢弃。
- Hybrid 优先级镜像使用两个独立 SQLite 验证 revision 一致，旧 revision 不会改动任一存储。
- 手机端只暴露低风险优先级控件，不同时显示 URL、模型、限额等高风险字段。

剩余边界：

- 未运行真实 MySQL/PostgreSQL 双库、生产权限矩阵、真实反向代理或真实下载网络中断。
- 未用真实上游验证导出中的实际模型/渠道标签；浏览器验收使用合成数据。
- 未执行真实 Connect 凭证读取、真实 CLI 请求或真实模型费用验证。
- 未运行 race：本机没有 `gcc`/`clang` 且 `CGO_ENABLED=0`；不把未运行的 race 写成通过。
- 未 commit、push、deploy；没有生产现场观察。

L07 本地完成，不改变 G02 的托管五平台/容器边界、O08 的 72 小时/7 日观察边界，以及 L02 的真实 CLI/提供商矩阵边界。
