# L06 配置冲突检测与变更追踪验证记录

日期：2026-12-13。范围：[设计](../../superpowers/specs/2026-12-13-l06-config-conflict-design.md)、[实施计划](../../superpowers/plans/2026-12-13-l06-config-conflict-plan.md)、[系统配置说明](../../configuration.md)、[产品总账](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)。

## 状态与交付

L06 已完成本地契约、存储、后端事务、控制台、回归门禁与合成浏览器验收，主线累计从 **32/40 更新为 33/40**。本轮未提交、推送、发布或访问真实上游；真实 MySQL/PostgreSQL、多实例并发压力和生产部署边界保留在文末。

- `channels` 增量新增 `config_revision`，旧库迁移和新建渠道均从 `1` 开始；渠道配置、模型、Key 元数据/启停、批量策略和站点投影等可见配置变化递增 revision。
- 渠道编辑器保存携带 `expected_revision`，条件更新与模型、Key 重建/备注/策略/元数据、人工接管标记共享同一配置事务；零行条件更新返回 `409`，不覆盖较新配置。
- 设置 revision 为 `SHA-256(key + NUL + value)`，不新增数据库列。单设置保存、重置和批量保存支持 revision；批量任一冲突整批回滚。
- 409 只返回当前 revision、更新时间及脱敏字段类别，或设置变更键与 revision 指纹；不返回 API Key、OAuth 凭证、设置值或请求正文。
- 控制台收到冲突后不自动重放：渠道和设置均可“保留草稿并核对最新版本”或“使用最新配置/值”；设置“使用最新值”只替换冲突键，其他草稿继续保留。
- 备份预览/恢复把 `revision` 视为并发控制元数据，不参与配置差异或固定快照指纹，避免恢复后永久显示 `update: revision`。
- 自定义请求规则和冷却探测规则归入“渠道策略”冲突类别，避免字段提示缺失或误标为 OAuth。

## 冲突契约

- 渠道 revision 仅在渠道编辑器未携带 `expected_revision` 时保持旧调用兼容；控制台编辑器始终携带当前快照 revision。
- 完整保存先校验渠道 revision，再在同一事务内写入模型、Key 和人工接管意图；任一步失败全部回滚。OAuth 专用 `oauth_model_revision` 继续独立保护凭证/模型生命周期。
- 设置批量请求接受旧纯 map，也接受 `{values, expected_revisions}`。带版本时先校验全部键，再用精确文本 CAS 写入；冲突响应只含 `changed_keys` 和 `current_revisions`。
- 备份恢复、站点投影和后台可见配置更新会递增渠道 revision；冷却、健康、余额等运行观察不进入这一版本。

## 复核与 RED→GREEN

1. **备份恢复不收敛（Important）：** 首次 `internal/app` 全量回归中，`TestBackupPreviewReadOnlyAndStableReapplication` 显示 `channels[0] Fields:[revision]`，`TestBackupRestoreBindingUsesTargetAvailability` 三个子场景报告重复恢复不收敛。根因是新 revision 被 `channelImportFields` 当作业务字段；现从导入比较和指纹中排除，两个测试转绿。
2. **成功保存路径未覆盖（Important）：** 原测试只有旧 revision 被拒绝，未证明当前 revision 可原子保存。新增 `TestL06ChannelEditorCurrentRevisionSaveRebuildsKeysAtomically`，验证渠道与 Key 同事务更新、revision 递增且返回 200。
3. **重置 revision 未覆盖（Minor）：** 在设置测试中补充旧 revision 重置返回 409、当前 revision 重置成功并恢复默认值。
4. **策略类别缺失（Minor）：** 自定义请求规则和冷却探测规则未进入 `policy` 类别；已补齐 `reflect.DeepEqual` 比较和定向回归。

冲突响应秘密扫描覆盖渠道 Key、设置值和未知附加字段；浏览器 DOM 也未渲染模拟冲突中的额外秘密字段。

## 最终门禁

| 检查 | 命令/证据 | 实际结果 |
| --- | --- | --- |
| 定向 Go | `go test -tags sonic ./internal/storage ./internal/app -run 'L06\|TestBackupPreviewReadOnlyAndStableReapplication\|TestBackupRestoreBindingUsesTargetAvailability' -count=1 -json`；`evidence/go-targeted-final.json` | 2 包通过；14 个测试动作通过、0 失败 |
| 全仓 Go | `go test -tags sonic ./... -count=1 -timeout=20m`；`evidence/go-all-final.log` | **40 包 ok / 0 失败**，退出码 0 |
| Go 静态检查 | `go vet -tags sonic ./...`；`evidence/go-vet-final.log` | 退出码 0，无输出 |
| Go 构建 | `go build -tags sonic -o .tmp-l06-final.exe .`；`evidence/go-build-final.log` | 退出码 0；Windows 二进制 SHA-256 `9195CB7F24A5DCB14C998031F6B686703A0C143790624ED2A16D9AEA67AFF3DD` |
| 控制台全量 | `npm test`；`evidence/console-final.log` | **729/729 通过 / 0 失败** |
| 类型检查 | `npm run typecheck`；`evidence/typecheck-final.log` | 退出码 0 |
| 控制台构建 | `npm run build`；`evidence/build-final.log` | 退出码 0；生成当前嵌入资源 |
| 合成浏览器 | 已构建资源 + 本机 CDP Chromium；`evidence/browser-cdp-smoke.mjs`、`evidence/browser-final.log` | **6/6 场景通过**：渠道保留草稿、渠道使用最新、设置批量保留草稿、设置只替换冲突键、渠道移动端、设置移动端 |
| 差异检查 | `git diff --check`；`evidence/diff-check-final.log` | 退出码 0；仅既有 CRLF→LF 提示 |

最终全仓 Go 日志 SHA-256：`1CC63DF2A2DFE9BDCD242F0A8B21053F18B2D90493D92BFC3C86CC4664A5F3E0`。定向 Go 日志 SHA-256：`AFDBA466707E1E129880835649CEF407BD190EEBF5BB68F8815E4EA7A42F6F0F`。控制台日志 SHA-256：`C9A776FEC46CCCBA80AB11974E96859208AC88D8617DF56A5392D4ACFDE11A80`。浏览器日志 SHA-256：`B09E7A78AA6AA57A6F57614B88F6ABF45FC3C663BDEC7BEA2C119BBBCC0A4189`。

## 源码摘要

| 文件 | SHA-256 |
| --- | --- |
| `internal/model/config.go` | `8594BA9A98FD569AE44400B71550F00DB40D8F3D53FFF745936A478E4EED28A3` |
| `internal/storage/migrate_columns.go` | `212C5A104B4F8B3304235CCA6E060538E796FF528DE66CE7A263A50A2CBE7596` |
| `internal/storage/sql/config.go` | `4A7F980639D963E7ECFE781398594BC61C1D746628ED6DB131990FFA14358687` |
| `internal/storage/sql/apikey.go` | `B747D9052A2E70E51A63466C07DC03C17438CE8697D9114AE6F71665D761CCFA` |
| `internal/storage/sql/system_settings.go` | `34BC287EBDB54AA993641D43EA6F00408B3F26B75949708503D79EFF64DF0E09` |
| `internal/app/admin_channel_conflict.go` | `9692BD86A3E78419EAB401B39AEAA92D45C7EF037F3866ED685BBE2C5C258158` |
| `internal/app/admin_setting_conflict.go` | `A9C15FD187052CF8F78AED559EB577AF1079D76C49982469BE398D778F3BB9BA` |
| `internal/app/admin_channels.go` | `22F10E71A4C7888E3521381F42B0B16181A8CD5DDE56C5CC51B4D83AE75E864E` |
| `internal/app/admin_settings.go` | `C2E7AA04C72A07630AC385757F2E547C4C0DB9094063E0C76426625D7C9C1706` |
| `internal/app/backup_preview.go` | `043169A513AE1C873C302C64892C9D844CE2AE66976AB43C7BDFBFB65E8B69B9` |
| `console/src/pages/configConflict.ts` | `5775D93547171BAD0DF4957BFC1D67BF7A99C3967A6BB67B95B355610EBA8C95` |
| `console/src/pages/ChannelsPage.tsx` | `A7F5BD1E3F343878618C78F525FC39042E85DEEBD6CC4A67608E7AF653008C41` |
| `console/src/pages/SystemSettingsPageV2.tsx` | `96A31A5C23C31EE4FC2AACC0F882708FD431CB746C71B5D17CCAC1CEB2DF8A56` |
| `console/src/pages/settingsRefinement.css` | `BF0AFF7334A01811D560D14C57697DC8482D0CC47DBB228AF3BE79DC887B15B9` |

## 浏览器证据

- `channel-conflict-desktop.jpg`：1440px 渠道编辑器显示 revision 8、名称/API Key/策略类别、草稿名称与 Key 输入均保留。
- `channel-use-latest.jpg`：选择“使用最新配置”后载入远端名称与 Key，不自动保存。
- `settings-conflict-desktop.jpg`：两项设置草稿保留，冲突面板、保存栏禁用与 revision 核对动作可见。
- `channel-conflict-mobile.jpg`、`settings-conflict-mobile.jpg`：390px 深色触屏下冲突面板完整可见，无文档级横向溢出。

浏览器只访问本机静态资源和合成 `/admin/*`、`/dashboard/*` 接口；未访问真实上游或外部服务。

## 覆盖边界

- 本轮真实数据库门禁为 SQLite，包括旧表增量迁移、条件更新、事务回滚与重启后 revision 持久化；MySQL/PostgreSQL 仅做 SQL/迁移代码与现有跨方言测试，未启动真实实例。
- 未执行真实站点自动同步、多进程并发压力、生产部署、race、200ms 网络矩阵或长期观察；合成双窗口与浏览器夹具不能替代现场证据。
- 备份恢复的 revision 排除已由 app 回归覆盖；真实 WebDAV/远端数据库导入仍需在对应环境演练。
