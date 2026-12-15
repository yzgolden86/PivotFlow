# O07 清楚且可验证的更新中心实现与验证

日期：2026-12-11

## 目标与边界

- 按[产品体验主线计划](2026-12-07-product-polish-master-plan.md) O07，把版本检查从“发现新版本”提升为保守、可核验、不能误报的更新中心。
- 保留用户稳定版偏好：只把 `vX.Y.Z` 识别为稳定标签；beta/RC/main 和未分类标签不得成为稳定渠道的可升级目标。
- 只读优先：控制台“立即检查”只请求发布元数据，不下载制品、不运行迁移、不替换程序、不重启服务；自动应用保持关闭。
- checksum 只证明制品字节与发布页校验文件一致，不证明签名；实际签名与签名身份未核验时，界面不得显示“已验证签名”。
- 升级前检查没有真实数据库/备份/新调用/凭证轮换数据源时，统一显示 `unknown/blocked`，不能伪造 `ready`。

## 实现

- `internal/version/o07_release_readiness.go`：新增 `ReleaseClass`、`ReleaseArtifact`、`ArtifactIdentity`、`UpgradeReadiness` 与 `ReleaseInspection`。重新从目标 tag 和有效 channel 推导发布类别，拒绝伪造的 stable 标记和无效语义版本；SHA-256 必须是 64 位十六进制，并核对制品名与预期 GOOS/GOARCH。schema、备份代际/只读、升级后新调用和凭证轮换仍须有明确证据。
- `internal/version/release_latest.go`：稳定渠道对最终重定向标签再次检查，beta、RC、main、无效语义版本不会被当作稳定目标，失败可继续下一发布源。
- `internal/version/updater.go`：暴露 `ReleaseChannel()`，让 API 使用实际检查器渠道。可选的程序替换路径必须提供 readiness 回调，绑定实际目标、运行版本、平台与已下载校验摘要，并在替换前通过全部门禁。未接入证据时不能更换程序；产品入口继续保持只读。失败保存错误，但不刷新上一次成功检查时间。
- `internal/app/o07_release_payload.go`：把发布类别、制品身份和升级前检查映射为只读 JSON；当前检查没有下载 checksum 或签名材料，因此 `artifact.verified=false`、`signature_verified=false`、`upgrade_readiness.ready=false`。
- `internal/app/admin_stats.go`：`HandlePublicVersion` 与 `HandleCheckForUpdates` 对同一个已知目标返回一致类别；失败保留旧目标和成功时间，同时暴露 `last_error`/`error`，`has_update=false`，不把旧结果称为新发现。
- 控制台 `types.ts`、`SystemSettingsPageV2.tsx` 与 `styles.css`：更新面板显示稳定版/预发布版/未分类、checksum/签名未验证、升级前检查清单和阻断原因，并明确“不会自动下载、替换或重启”。
- `docs/upgrade.md`：修正普通启动与 O04 维护入口的参数边界，补充更新中心只做只读检查的说明。

## TDD 与验证

先写 `internal/version/o07_release_readiness_test.go`、`internal/app/o07_update_center_test.go` 与 `console/src/pages/o07UpdateCenter.test.ts` 的固定契约，确认 RED 后实现到 GREEN。覆盖：

- stable/preview/beta/RC/main 的发布分类；checksum 未验证的制品身份被拒绝；签名验证不得从 checksum 推断。
- schema 不兼容、稳定渠道预发布、缺少备份代际、备份非只读、升级后新调用与凭证轮换均阻断。
- 公共版本 API 对 `main` 只报“未分类”，不报稳定版；制品不冒充 checksum/签名已验证；升级前检查保持 blocked。
- 检查更新端点只请求发布元数据，不请求 checksum 或二进制；稳定渠道拒绝 beta 重定向，保留当前已知版本并提示检查失败；预览渠道的 RC 保持预发布。
- 程序替换路径分别注入缺证据、schema 不兼容、错误目标/运行版本/平台/校验/制品/渠道，均不替换隔离的旧二进制、不进入待重启状态；合法既有 updater 合同通过。
- 真实渲染控制台 `UpdatePanel`，验证每个清单字段和状态的中文标签、未知 fallback、错误优先于缓存更新提示、检查按钮禁用及只读边界；前端本轮行为测试不使用源码 regex。

命令与结果：

```powershell
go test -C $root -tags sonic ./internal/version -run TestO07 -count=1
go test -C $root -tags sonic ./internal/app -run 'TestCheckForUpdates|TestPublicVersion|TestO07' -count=1
go vet -C $root -tags sonic ./internal/version ./internal/app
node --test "$root\console\src\pages\o07UpdateCenter.test.ts"
npm --prefix "$root\console" test
npm --prefix "$root\console" run typecheck
```

七项审查缺口均先运行失败行为测试后修复。目标测试、version 全包（8.477 秒）、vet、实际渲染的 console O07 测试通过；补测最近成功检查标签及无观察/无效时间不显示后，整合后的 console 全量 695/695、typecheck、build 通过。最终全仓 `go test -tags sonic ./... -count=1 -json` 退出 0，6,211 通过、6 跳过、0 失败，无未结束包/测试；全仓 vet 与后端 build 退出 0。[整合证据与跳过项](../../research/2026-12-11/O06-O07-verification.md)。

## 残余边界

- 未实现签名或签名身份的实际核验；界面只显示 checksum 未确认/签名未验证，不把发布页信息升级为“已验证”。
- 未启用自动下载、替换、迁移或重启；检查更新端点保持只读。
- 数据库兼容性、备份代际/只读、升级后新调用与凭证轮换没有真实部署数据源，当前只能阻断并要求按升级文档人工核对，不能替代隔离演练。
- 未做真实公开版本、容器 digest、WebDAV 备份或生产升级/回退演练；这些仍是 O08 与现场授权的边界。
