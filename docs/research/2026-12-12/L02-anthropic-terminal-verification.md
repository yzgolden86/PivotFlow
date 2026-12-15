# L02 Anthropic 非流式SSE终态验证

日期2026-12-12，Asia/Shanghai。关联：[设计](../../superpowers/specs/2026-12-12-l02-anthropic-terminal-design.md)、[执行计划](../../superpowers/plans/2026-12-12-l02-anthropic-terminal-plan.md)、[上一批语料](../2026-12-11/L02-replay-corpus-verification.md)、[主账本](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)。本地子批实现、一次独立审查及最终门禁已收口；L02整体继续未完成。

## 真实失败与修复

固定手工语料`pivotflow_four_protocol_replay_v1`的Anthropic SSE共6帧。截到第三帧只有文字，截到第五帧虽有stop_reason仍缺message_stop；原Registry均向Chat/Responses/Gemini生成成功JSON。真实普通API Key代理也错误返回HTTP200、partial answer和finish_reason=stop。RED为仓库上级`.tmp-l02-terminal-red.jsonl`，其中代理两种截断均复现。

代理测试使用仓库注册的HTTP handler transport，执行真实路由、转换、缓冲和响应提交逻辑；未打开TCP监听或联系真实提供商。该本地边界证据不能外推为实际部署/CLI认证。

根因是本地独有`common/anthropic_response.go`聚合器忽略message_stop，只要message_start存在即可完成。最小修复在共享根因处加入消息生命周期检查：开始必须唯一且先于内容，完成必须唯一且有非空字符串stop_reason；提前DONE、重复开始/结束、完成后实质事件失败，不能合成默认成功。三种客户端共用该检查，无需分别修改转换器。

保留ping/注释/空帧、完整结束后的额外DONE、既有省略content_block_stop形状，以及原生JSON路径。非空stop_reason原样保留，不设置厂商枚举白名单；空答案但有真实终态仍可成功，不用“有文字”代替完成。

## 合同与阶段结果

- `TestL02AnthropicNonStreamRequiresTerminalSSE`覆盖三客户端的每个非空截断前缀、缺/空/空白/错误类型reason、重复或乱序生命周期、终态后文字/usage及提前DONE；完整/兼容形状均检查answer、3/5 usage与正确目标终态。
- `TestL02AnthropicSSEPreservesNonemptyStopReasons`核对常见reason及未知非空厂商扩展保留。
- `TestL02AnthropicTruncatedSSEProxyDoesNotReturnSuccess`真实代理检查两种截断不会返回2xx/partial answer，完整对照仍成功且只调用一次上游。

初次修复GREEN日志为`.tmp-l02-terminal-task1-green.jsonl`，同时运行上一批所有重放及既有Anthropic JSON/SSE合同，退出0。最终全仓`go test -tags sonic ./... -count=1 -json`于2026-12-12 00:35:55（Asia/Shanghai）退出0，完整日志为仓库上级`.tmp-l02-terminal-final.jsonl`；按大小写敏感的Package/Test身份统计6,625通过、6跳过、0失败，40包通过、5包无测试，所有已开始的测试和包均有终态。本批新增79个测试节点。

验证脚本逐个调用`validate_report`，核对本批3个顶层测试及上一批8个顶层测试，共11项必跑验证全部通过；同时检查6份文档的本地链接与主线40项/31勾选。验证结果保留在`.superpowers/sdd/2026-12-12-l02-anthropic-terminal-plan/final-verification.json`，脚本为同目录`verify-batch.py`。

## 独立审查与门禁

Bacon一次只读审查无Critical/Important，确认DONE不能替代终态、生命周期检查保留心跳、reason不设白名单及代理提交顺序。Minor一项延后：当前空答案控制仍包含text block，未来可加完全零block的完整消息正例；未观察到运行缺陷。原审查包、结论及逐项范围裁定保留在本计划SDD工作区，没有第二轮审查。

实际`go vet -tags sonic ./...`与`go build -tags sonic -o ../.tmp-l02-terminal-final.exe .`退出0，二进制SHA256`f531cdc2ae26d5880cbf29f3853039521acce17cc134612549bcd3e1ebeb5d68`。官方快照脚本本轮再次执行，`.tmp-l02-terminal-snapshot-audit.log`退出1，仍为Windows工作副本技能链接未恢复为symlink及既有migrate.go:1006尾空行；未进入脚本测试阶段，独立全仓Go结果另记。

本批`final-source-manifest.json`的SHA256为`5ab9fb5ae794513f5f436916f98aa0529e711764cd8080fadd5b1b5278792170`，记录固定上游commit、未提交工作区HEAD与相对上一批清单的文件身份。上一批既有文件中仅`common/anthropic_response.go`与`UPSTREAM.md`改变，再新增两份本批测试；其余已冻结文件字节保持相同。原快照和旧清单不回写，源码身份不能只用未变化的HEAD代替。定向diff检查和本批Go文件格式检查通过；全仓官方审计的两项既有阻挡仍未关闭。

## 范围与遗留

来源commit和同步日期仍按UPSTREAM固定记录，保留许可证；没有同步新代码或安装CLI。上一批来源机器清单tree字段Minor、午夜旧测试及官方快照审计链接/迁移尾空行阻塞仍单列。L02整体及外部CLI/部署实测未完成，总账31/40。
