# O08 同服务合成持续记录：隔离修复与启动证据

日期：2026-12-13。范围：[O08 演练准备](../../superpowers/plans/2026-12-11-o08-rehearsal-preparation.md)、[产品总账](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)。

## 状态

O08 仍未完成，不计入 40 项完成率。正式 72 小时同服务合成记录已启动；经授权真实部署的 7 日观察仍未执行，不能用合成运行替代。

本轮修复了短演练中发现的外部模型目录同步：旧 runner 启动的服务仍会立即请求 `models.dev`，违反“合成、隔离、不访问真实上游”的边界。修复后服务在首次启动前已把 `model_catalog_sync_interval_hours` 写为 `0`，模型目录缓存路径也固定在本次运行目录内；服务启动后通过管理员接口再次确认该值为 `0`。重跑日志中不再出现 `model_catalog_sync` 或 `models.dev`。

## 修复内容

| 项目 | 实现 |
| --- | --- |
| 启动前配置 | `scripts/o08soak` 使用临时 SQLite 创建独立数据库，并在服务首次启动前写入 `model_catalog_sync_interval_hours=0` |
| 运行后复核 | 管理员登录后读取 `/admin/settings/model_catalog_sync_interval_hours`，非 `0` 立即失败，不继续创建渠道或负载 |
| 缓存隔离 | `PIVOTFLOW_MODEL_CATALOG_CACHE` 指向本次输出目录 `data/model-catalog.json`，不再使用仓库默认 `data/` |
| 证据字段 | `state.json` / `report.json` 记录 `model_catalog_sync_interval_hours` 与 `model_catalog_network_sync_disabled` |
| 启动入口 | 新增 `scripts/o08-soak.ps1`，支持 `-Foreground`、`-Background`、`-Status`、`-List` |

旧短演练曾在仓库 `data/model-catalog.json` 留下生成缓存；该文件已按时间戳核对后删除。它不属于源码或用户数据。

## 验证结果

定向测试：

```powershell
$env:GOPROXY='off'; $env:GOSUMDB='off'; $env:GOTOOLCHAIN='local'
$env:GOCACHE='..\.tmp-o08-go-cache'
$env:GOTMPDIR='..\.tmp-o08-go-tmp'
go test -tags sonic ./scripts/o08soak -count=1
go vet -tags sonic ./scripts/o08soak
go test -tags sonic ./internal/app -run '^TestModelCatalogSyncServerWithDisabledIntervalLoadsCacheWithoutRequest$|^TestO08ProcessRuntimeMetricsAreRealAndBounded$' -count=1
```

结果：runner 单测通过，vet 通过，app 两项定向契约通过。新增 `TestO08SoakPreseedDisablesModelCatalogNetworkSync` 验证临时库在服务启动前确实持久化为 `0`。

隔离短演练 `.tmp-o08-soak-isolated-20261213093633`：

- 真实墙钟 72.116 秒，8 个样本，同一 PID 47592，0 次重启，0 错误样本。
- 合成请求 32/32 成功，其中 12 个流式请求；上游仅收到 `/v1/chat/completions`。
- 优雅关闭成功；`result=partial_same_service_run`、`continuous_72_hours=false`、`acceptance_eligible=false`。
- `model_catalog_sync_interval_hours=0`、`model_catalog_network_sync_disabled=true`。
- `service.stderr.log` 中 `model_catalog` / `models.dev` 匹配数为 0。
- 服务 SHA-256：`6763a7b08bee99c54291bde058c8bfeda8b1bbd9008673fe39c62be378514503`。

后台启动器短演练 `.tmp-o08-soak-launcher-smoke-20261213094243`：

- `-Background` 启动成功，`-Status` 可读取状态与 runner 存活状态。
- 真实墙钟 81.880 秒，9 个样本，同一 PID 7012，0 错误样本，36/36 请求成功。
- 优雅关闭成功，日志同样无外部目录同步。

## 正式 72 小时运行

```powershell
.\scripts\o08-soak.ps1 -Background -Duration 72h -SampleInterval 1m -LoadInterval 15s
.\scripts\o08-soak.ps1 -Status
```

当前运行目录：

```text
docs/research/2026-12-13/o08-soak/run-20261213T014633Z
```

| 项目 | 值 |
| --- | --- |
| Run ID | `c182e75e44a200da` |
| Runner PID | 49208 |
| Service PID | 9200 |
| Service started at | 2026-12-13T01:46:39.8087869Z |
| Target ends at | 2026-12-16T01:46:39.8087869Z |
| Sample interval | 60 秒 |
| Load interval | 15 秒 |
| Runner SHA-256 | `7dd42a593e91bf50956fe40a00a2d3e9500751e296d245e0f7d489122c00bf51` |
| Service SHA-256 | `6763a7b08bee99c54291bde058c8bfeda8b1bbd9008673fe39c62be378514503` |
| 源码提交 | `42347b3e273311271c5a80792831531ad2866ab1` |
| 工作树状态 | dirty（固定构建仍以服务 SHA 为准） |
| 模型目录网络同步 | disabled（`0`） |

启动后首个状态样本为 `running`，服务无重启、无错误，目录同步关闭。后续必须持续检查采样缺口、进程身份变化、请求成功率、队列、journal、数据库/WAL/SHM 字节和卷剩余空间；任何重启或断档都切断同进程证据，不得拼接。

## 未完成边界

- 72 小时尚未走完；当前只证明 runner 已正确启动并进入持续采样。
- 经授权的真实部署 7 日观察未执行。
- 合成上游不是真实提供商；合成 usage 不是真实账单。
- 没有真实凭证、生产数据库、发布制品、真实磁盘故障或操作系统级断网证明。
- O08 总账复选框继续保持未勾选，完成率仍为 37/40。
