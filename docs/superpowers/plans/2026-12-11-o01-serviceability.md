# O01 · 可服务性检测与标准观测实施记录

**目标：** 分离存活与就绪语义，让就绪状态反映结算准入；给监控身份提供只读运行快照，同时保持凭证与配置不可写/不可读。

**范围：** 阶段3的O01本地交付。本轮实现 Go 后端探针与系统诊断读取，未接入 Prometheus/OTel 导出器，未实测外部告警 60 秒送达，也未声称现场监控已部署。

## 采用方案

1. 新增 `internal/app/o01_serviceability_test.go`，先锁定三项 RED：live/ready 端点分离、结算阻断时 readiness 503 且 liveness 仍为 200、诊断令牌能读取只读运行指标且未授权/写请求被拒绝。
2. `HandleLiveness` 不访问数据库和计费状态，只回答进程可服务；`HandleReadiness` 读取计费准入状态，blocked/closing 时返回固定的 `admission=blocked` 和 `blocked` 组件列表。
3. 保留旧 `GET /health` 的数据库连接探针语义；新增 `GET /health/live` 与 `GET /health/ready`，便于编排系统按用途区分探针。
4. 新增 `GET /system-api/runtime-metrics`，复用现有 `RequireSystemAccessToken(metrics.read)` 与 `collectRuntimeMetrics` 的脱敏字段，不新增写路由，不返回凭据。
5. 在 `docs/runtime-health.md` 记录探针语义、恢复行为和系统诊断令牌边界。

## 验证记录（2026-12-11）

- 契约测试：新增 3 项 O01 契约，RED 后转 GREEN；目标包 `go test -tags sonic ./internal/app -run TestO01` 通过。
- 完整 Go：`go test -tags sonic ./internal/...` 全包通过、0 失败。
- 静态检查：`go vet -tags sonic ./internal/...` 退出 0。
- console：`npm test` **688/688** 通过，`npm run typecheck` 退出 0。
- 浏览器布局：U10/U11 既有 47 场景、1290 断言回归未受本轮后端改动影响。

## 残余边界

- Prometheus/OTel 适配与标准化导出格式尚未实现；本轮只提供可由采集器转换的安全 JSON 快照。
- 关键持续异常 60 秒内告警、真实监控拓扑、告警送达与长时使用未验证。
- 请求/尝试、首字/总时延的字段定义沿用现有请求历史与数据面板语义，未在本轮另建指标模型。
- 外部告警与现场部署需单独授权，不以本地合成测试替代。
