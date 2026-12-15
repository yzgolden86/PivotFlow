# L03 模型事实目录验证记录

日期：2026-12-12。本记录覆盖 L03 的只读模型事实目录批次；[实施计划](../../superpowers/plans/2026-12-12-l03-model-capability-catalog-plan.md)、[设计](../../superpowers/specs/2026-12-12-l03-model-capability-catalog-design.md)、[产品总账](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)。

后续人工可撤销覆盖、revision/CAS、撤销墓碑和控制台编辑已由[人工元数据覆盖验证记录](L03-metadata-overrides-verification.md)独立交付；本文保留当时只读子批的历史结果与边界。

## 状态与交付

只读投影、管理员接口和控制台已完成本地交付及验证。最终全仓 Go **6,717 通过 / 6 跳过 / 0 失败**，40 包通过、5 包无测试；相较此前 6,682 节点增加 35 个通过节点。主线保持 **31/40**，L03 尚未勾选；人工可撤销覆盖以及真实提供商、账单和部署观察继续单列。

- 按精确模型名展示供应商、显式统一名/别名关系、系列、输入/输出模态、上下文/输出上限、工具、结构化输出和模型推理；静态转换器思考参数另列来源。
- 公开参考价保留输入、输出、缓存读写、按次和上下文分档，未知使用空值，正数不舍入为零。渠道配置只证明配置关系，启用渠道数不等同当前调用资格。
- 已安装目录按采集时间判断新旧；缺失、超过 30 天或超前 5 分钟以上的时间标为旧值。旧值保留，能力筛选不把旧值当作当前支持。
- `GET /admin/model-catalog` 和“工具 → 模型事实”支持搜索、供应商、能力、来源、价格状态和零参考 token 价筛选；精确模型的协议/令牌观察复用既有准入和路由计算。
- 列表和单模型观察分别读取；失败保留同一范围数据，切换模型、令牌或协议时丢弃过期返回。相关渠道预览最多 20 个，可进入完整路由；目录列表默认 50、上限 100，页面每页 24。

## 独立审查与一轮修复

Hypatia（`01a26a2e-9a50-7b33-a4e9-2e5bc5d5b4dd`）对本批次源码及窄范围接入改动进行只读审查，报告 Critical 0、Important 2、Minor 0。原审查未运行测试，两项 Important 由执行者写入真实回归并观察 RED→GREEN：

1. 原目录/路由读取间接打开 OAuth/API Key 凭证。修复后 SQL 查询排除密文列，Hybrid 读取权威配置元数据，目录诊断不触发配置/凭证缓存刷新。`TestAdminModelCatalogReadsWithoutOpeningCredentials` 使用真实 SQLite 和有效封装但认证损坏的密文，证明普通凭证读取失败时目录仍能读取，元数据无凭证。首次截断夹具不满足复现条件，保留该失败记录但不计为有效 RED。
2. 原静态转换证据依赖远端供应商元数据。`TestProjectModelCatalogStaticEvidenceDoesNotRequireOfficialMetadata` 验证无远端目录时本地精确 ID 仍可提供静态证据，同时供应商、价格、模型推理和未映射变种继续未知。

`TestAdminModelCatalogMetadataDiagnosticsMatchAliasWildcardAndCachedKeyScope` 对照既有诊断检查别名、通配兜底和真实缓存 Key 范围。候选与准入计算共用，新增读取边界不修改代理转发、授权或计费公式。

原审查排除的无关既有改动和 L02 审计保持原状；整合、浏览器和文档由执行者验证，不能归为审查者运行结果。人工覆盖和真实环境证据不因合成夹具通过而完成。

## 验证与证据

本批次原始日志、审查记录和截图位于仓库 `.superpowers/sdd/2026-12-12-l03-model-capability-catalog-plan/`。现有未提交改动及证据目录保留，未创建提交、分支或发布。

| 检查 | 命令/证据 | 本轮结果 |
| --- | --- | --- |
| 模型、元数据与路由定向 | `go test -tags sonic ./internal/model ./internal/util ./internal/app -run 'TestModelCatalogMetadata\|TestProjectModelCatalog\|TestCloneModelCatalogFacts\|TestAdminModelCatalog\|TestBuildChannelRouteDiagnostics\|TestModelRoute' -count=1`；`final-targeted.log` | 三包通过 |
| 全仓 Go | `GOMAXPROCS=4 go test -tags sonic -p 2 -parallel 8 -timeout 25m -count=1 -json ./...`；`go-full-final.jsonl` | 6,717 通过 / 6 跳过 / 0 失败；40 包通过、5 包无测试 |
| 控制台定向 | Node runner，新增事实呈现/真实卡片渲染及现有路由、导航、价格呈现；`console-focused.log` | 35/35 |
| 控制台全量 | `cd console && npm test`；`console-full.log` | 715/715 |
| 类型检查 | `cd console && npm run typecheck`；`typecheck.log` | 通过 |
| 控制台构建 | `cd console && npm run build`；`console-build-final.log` | 通过，嵌入资源更新 |
| Go 静态检查/构建 | `go vet -tags sonic ./...`、`go build -tags sonic -o <本批次证据目录>/l03-final.exe .`；`vet-final.log`、`go-build-final.log` | 通过 |
| 合成浏览器 | `python -B scripts/l03_model_catalog_smoke.py --output <本批次证据目录>/browser-built-final` | 11/11；外部请求/变更/WebSocket 异常 0，自有服务器已关闭 |
| 本批次空白检查 | `scoped-diff-check.log` | 通过；仅既有 CRLF→LF 提示 |

第一次全仓检查使用默认十分钟包超时，在 `TestDashboardChannelFilterOptionsUseBoundToken` 执行期间达到包总超时，未在超时前记录单项测试失败。该失败完整保存在 `go-full.jsonl`，不算通过；最终运行限制包/测试并发并扩展包超时，app 包在 737.205 秒完成，全仓退出码 0。中间 `review-green.log` 的 storage 两包没有匹配定向测试，不能充当 storage 套件验证；最终全仓检查已实际执行这些包。

`final-verification.json` 逐行解析最终 Go JSON，确认上述 6 项必跑核心回归确实通过，且没有失败包/节点；同时核对最终浏览器 11 场景和异常计数。Go 最终日志 SHA256 为 `3fed734ec7744b0f016d17918c6095be4de217f49353f32a46f0dc5772aa093d`，构建二进制 SHA256 为 `0d95f4fcb96c729d3b6d56adec9fb2a6b7df09da10c86ee4608b7f5acb164b95`；构建和浏览器日志摘要也保存在该报告中。

浏览器场景覆盖桌面、390px 深色触屏、能力/零价/旧价筛选、Key×模型×协议范围、首次失败重试、目录/观察/坏响应失败保留、迟到响应隔离、分页搜索和无效范围阻断。第一次运行 10/11 的唯一失败来自夹具未提供所选令牌，已修正合成令牌 ID 后复跑；原失败截图和结果保留。最终运行使用最新构建，真实页面截图经目视检查。

## 判断边界与后续

- models.dev 是现有第三方厂商参考目录快照，不是实际付款或渠道价目；沿用既有可计费模型解析政策，不声称覆盖全部远端模型。内置计费回退不伪装成远端元数据。
- 固定 CLIProxy 注册表只提供转换能力证据；不推断真实 CLI、提供商接受性、模型可调用性或账号套餐权限。
- 目录读取不探测上游，不触发价目同步，不解密凭证，不推进 Key/URL 游标，也不改变 `/v1/models`、令牌白名单和渠道候选。真实请求仍会重新检查运行时条件。
- 本批次采用单模型范围观察，避免全目录逐行诊断；列表元数据筛选不作为授权筛选。
- 人工覆盖与撤销需要后续独立增量实现；L03 保持未完成。L02 来源身份/真实兼容边界、O08 持续观察及其余总账任务没有在本批次被替代或勾选。
