# L02 静态模型目录来源核对

日期：2026-12-11。关联：[固定快照索引](L02-fixed-snapshot-source-audit.md)、[重放验证](L02-replay-corpus-verification.md)、[主账本](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)。本记录只读比较固定来源，不同步最新版本、不修改目录条目、不判断真实模型可调用性。

## 固定来源身份

上游`caidaoli/CLIProxyAPI`固定commit为`2b9a9d23d2226efdea25d9710f217208cb52ff8b`，tree为`e0511108bb3dcf21b2f1186508c603c1d32174cf`，归档SHA256为`ef68dc3a84d581cefc4b162a0bf2294470d2be825d36cd862b1d61186995ad08`。使用上一批已保存归档和完整tree，未把文件名或tag当作来源证明。

| 记录 | 路径/摘要 |
| --- | --- |
| 上游JSON | `internal/registry/models/models.json` |
| 实际计算并匹配tree的Git blob | `4ba10e229f79bb328261007c0ee5602c75354ca8` |
| 上游JSON SHA256 | `483f7fb1b0f159bcda08c01ea91e21162b8f50ad34e83b7d7884e6a5384525c7` |
| 本地JSON | `internal/protocol/cliproxy/registry/models/models.json` |
| 本地JSON SHA256 | `fe9a598ab1ce4c76bf96b6cbccf5f4988fe2711116f4cf4ce717617d8da1f9d0` |
| 机器清单SHA256 | `84d7a9c3f55a99d3e9ffba4fd5494890abd20883283ec46ced40390e1dbb8871` |

本批工作区`.superpowers/sdd/2026-12-11-l02-replay-corpus-plan/`保留`model-source-audit.py`及其实际执行产物`model-source-audit.json`。脚本从tar读取原始字节，先计算`SHA1(blob + 长度 + NUL + 内容)`与固定tree比对，再对12组逐条比较全部JSON字段与条目顺序，并检查组内ID唯一。

独立审查Minor（延后）：机器清单的`upstream_tree`直接复制保存的tree API响应`sha`，其值实际是上述commit，不能当作真实tree身份；真实tree以保存的commit对象`commit.tree.sha`及本表为准。该字段误标不改变原始blob匹配与目录逐字段比较，保留原清单/摘要和限制，后续来源生成器修正另记，不改写本批原始证据。

## 全部差异

| 分组 | 本地/上游数量 | 差异 |
| --- | --- | --- |
| claude | 14/15 | 仅移除`claude-opus-5` |
| gemini | 12/12 | 全部字段与顺序相同 |
| vertex | 19/19 | 全部字段与顺序相同 |
| gemini-cli | 7/7 | 全部字段与顺序相同 |
| aistudio | 14/14 | 全部字段与顺序相同 |
| codex-free | 5/5 | 全部字段与顺序相同 |
| codex-team | 7/7 | 全部字段与顺序相同 |
| codex-plus | 8/8 | 全部字段与顺序相同 |
| codex-pro | 8/8 | 全部字段与顺序相同 |
| kimi | 8/8 | 全部字段与顺序相同 |
| antigravity | 11/12 | 仅移除`gemini-3.6-flash-high` |
| xai | 9/9 | 全部字段与顺序相同 |

无新增条目，无保留条目的字段变化或顺序变化。删除原因未查明，不补回，也不把相邻diff hunk误称为上一条thinking字段修改。该结论补足上一批“尚未找到字节完全相同JSON”的来源空缺；字节摘要不同有明确结构化差异，不据此推断有意政策。

## 实际生效范围与行为

本地`registry/models.go`只解码claude、gemini、vertex、aistudio及四组codex，共8组；gemini-cli、kimi、antigravity、xai未进入此静态转换查找。其`ModelInfo`只消费ID、Name与Thinking能力，未引入动态注册、网络刷新、路由授权或价格。

实际调用点为`claude/gemini`、`claude/openai/chat-completions`、`claude/openai/responses`及`gemini/claude`请求转换器。Claude→Gemini会通过base model查询level能力，不能把未消费antigravity组中的删除项等同于带后缀模型完全不可转换。

`TestL02ReplayModelLookupIsolation`修改返回的ID、Thinking和Levels后重新查找，再实际转换adaptive medium到`gemini-3-pro`，确认level仍按声明钳制为low；未知模型和错误provider保持nil。既有`TestRegistry_TranslateRequest_AnthropicToGemini3_UsesThinkingLevel`覆盖缺省、有效level、上下限、平局向下与suffix；本批最终门禁同时运行。静态查找通过不代表这些模型在实际账户/站点可用。

## 来源文档修正

`UPSTREAM.md`分清Gemini→Responses保持stream且显式summary=auto，与逆向Responses→Gemini不注入Responses控制字段；追加Claude→Responses保留stream参数的本地修补及OAuth传输边界。固定commit、同步日期和许可证不改。其余41个生产文件的全部差异语义仍属后续审查，L02不因此提前完成。
