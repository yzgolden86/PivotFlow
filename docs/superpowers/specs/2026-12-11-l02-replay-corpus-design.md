# L02 四协议重放语料与静态来源契约

日期2026-12-11。依据：[L02主线](../plans/2026-12-07-product-polish-master-plan.md)、[固定源码审计](../../research/2026-12-11/L02-fixed-snapshot-source-audit.md)。目标是让后续同步能用固定输入重放请求、JSON响应和SSE，并澄清Gemini/Responses方向与静态模型数据来源。

采用现有Registry和真实builtin转换器，新增独立JSON语料及边界测试。相比只增加注册计数，重放可检验内容、工具身份、usage和终态；相比安装新CLI或同步新版本，不改变用户环境、上游能力或依赖。沿用用户自主推进授权，当前工作区inline执行，不提交、推送或发布。

- 语料身份使用本地合同`pivotflow_four_protocol_replay_v1`，记录固定上游commit及本地实现摘要。输入明确为合成；固定CLI版本源码、已安装版本和真实运行证据分别记，不能把语料伪装成CLI流量。
- 四种请求包含系统指令、用户文本、同名工具定义、固定call ID与工具结果。十二有向转换分别以stream=false/true重放，校验目标模型、用户/工具语义及状态，工具参数须仍为同一个结构化对象。
- 四种原生JSON响应及SSE记录都包含相同可见文本、输入/输出token与终态。十二响应方向独立重放，检查目标协议语义、usage和完成事件，不把仅有非空输出当兼容。
- Gemini→Responses必须保持调用者stream参数，并显式请求`reasoning.summary=auto`；Responses→Gemini不向Gemini JSON伪造Responses的stream/summary控制字段。输出映射覆盖可见推理，不把encrypted carrier当可见文本。已有能力覆盖优先复用，首跑通过如实记行为刻画。
- 模型JSON按固定tree blob解码后逐组逐字段比较，记录全部移除/变更项与生效范围。只读核对，不补回两条来源不明的删除项、不扩大真实可调用模型/价格/能力。现有`LookupModelInfo`产生副本，未知模型保持nil；通过实际转换行为验证本地level合同。
- 不引入上游runtime、动态注册、认证、路由或网络刷新。来源文档矛盾以实际函数方向、固定原始差异和可执行合同为依据纠正，不改变同步commit或同步日期。

测试应捕获转换方向缺失、错误stream、漏summary、丢tool ID/参数、usage或终态等实际回归。若首跑全通过，对最关键的stream/summary做受控错误变异，观察测试RED后恢复原始字节并确认摘要，避免无谓修改产品代码。任何真正失败按TDD最小修复。

最终一轮限定范围独立审查，全仓Go、vet、实际构建，以及确定性快照审计。审计脚本若因既有全仓迁移尾空行/Windows链接失败，保留真实输出并裁定范围，不偷偷跳过。前端无变更不重复构建。总账保持31/40，L02外部CLI实测与尚未逐行解释的差异继续单列。
