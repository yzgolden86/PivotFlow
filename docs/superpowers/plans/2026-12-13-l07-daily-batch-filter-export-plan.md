# L07 日常批量、筛选与客户端配置效率实施计划

> 依据：[L07 设计](../specs/2026-12-13-l07-daily-batch-filter-export-design.md)与[总纲](2026-12-07-product-polish-master-plan.md)。按 RED→GREEN、独立审查、浏览器验收和总账更新顺序推进。

## 1. 可保存的安全筛选

- [x] 新增 `console/src/pages/savedRequestFilters.ts`：
  - 版本化 localStorage envelope。
  - 最多 8 条，名称 1–40 字，安全 ID。
  - 只接受结构化非秘密字段，不保存搜索词/URL/秘密。
  - 逐条忽略损坏记录，读写删除不抛异常。
- [x] 新增 `savedRequestFilters.test.ts`，覆盖数量、名称、损坏、重复 ID、秘密排除和存储异常。
- [x] 在 `RequestHistoryView.tsx` 工具栏加入保存、应用、删除控件；应用时 page=1 且清空 search。
- [x] 在请求历史样式补桌面/移动布局、焦点和错误提示。

## 2. 脱敏请求日志导出

- [x] 在 `admin_request_traces.go` 增加固定导出投影、2 MiB/2000 行上限和单次 offset 0 查询。
- [x] 新增 `HandleRequestTraceExport`；管理员和 dashboard 均通过共用注册函数在 `/:request_id` 前注册 `/request-traces/export`。
- [x] 扩展 handler 测试：管理员范围一致、搜索不落盘原文、无秘密字段、API Token 强制作用域、固定时间窗、行数/字节截断及额外行完整性。
- [x] 在 `console/src/types.ts`、`console/src/api.ts` 增加导出类型和可取消请求。
- [x] 在请求工具栏加入导出/取消按钮及成功、截断、取消、失败提示。
- [x] 浏览器验收：完整、截断、取消三条路径，确认下载内容文件名/提示与实际 `exported/total` 一致。

## 3. 渠道优先级行内保存

- [x] 先写失败测试：`UpdateConfigPriority` 旧 revision 不覆盖、成功递增、其他字段不变。
- [x] 为 `storage.Store`、SQL、Hybrid 和 configuration transaction wrapper 增加条件优先级更新。
- [x] 新增 `PATCH /admin/channels/:id/priority`，复用 `channelConfigConflictData` 返回脱敏 409。
- [x] 先写 handler 冲突测试，再实现成功响应和缓存失效。
- [x] 在 `ChannelsPage.tsx` 将优先级显示改为行内编辑器；409 保留草稿、显示最新 revision，并可载入最新 revision 重试。
- [x] 补移动端、键盘、网络失败和冲突恢复样式与浏览器场景；Hybrid 副本落后已有精确修复回归。

## 4. 批量任务与客户端模板验收

- [x] 复核 `SiteTaskRunner.retryFailed()` 测试，明确成功/运行/取消/未知不重发。
- [x] 复核 Connect 四模板协议、可见模型、复制/下载/掩码、秘密不进入 URL/偏好；补缺口测试。
- [x] 浏览器验证切换客户端/模型后配置与终端验证路径同步，复制反馈不含角色或秘密泄露。

## 5. 最终门禁与总账

- [x] 定向 Go 测试通过；race 未运行（本机无 `gcc`/`clang`，`CGO_ENABLED=0`），边界已单列。
- [x] 全仓 `go test -tags sonic ./...`。
- [x] console 全量、typecheck、build。
- [x] `go vet -tags sonic ./...`、Go 构建、`git diff --check`。
- [x] 运行 L07 合成浏览器场景并保存证据、摘要。
- [x] 独立审查并关闭 Critical/Important；五项 Minor 同步记录并关闭，复核无阻断项。
- [x] 更新 `docs/request-history.md`、`docs/routing.md`；复核 `docs/client-connection.md` 四模板与秘密边界，本轮仅回归、无需产品改动。
- [x] 新写 `docs/research/2026-12-13/L07-daily-batch-filter-export-verification.md`。
- [x] 只有全部验收完成才勾选总纲 L07，并将累计进度从 36/40 更新为 37/40。

## 验收命令

```powershell
go test -tags sonic ./internal/storage/... ./internal/app/...
go test -tags sonic ./...
go vet -tags sonic ./...
go build -tags sonic ./...
npm test
npm run typecheck
npm run build
git diff --check
```

浏览器和本地二进制命令在场景脚本完成后补充，所有命令保持 PowerShell。
