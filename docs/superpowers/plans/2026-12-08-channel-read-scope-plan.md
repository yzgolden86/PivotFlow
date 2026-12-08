# R01 · 渠道读取范围与操作对象一致

> 使用executing-plans、test-driven-development与webapp-testing；G03本地验收和提交04eeb52已完成。当前只修复R01，后续R02/R03不混入本项。

**目标：** 搜索、状态、来源、排序、页码和页大小组成完整范围；跨范围尚未读取成功时没有旧行或本页选择可操作，同范围刷新保留可识别的快照。跨页选择保留，改变匹配条件清空选择，批量操作使用固定ID集合。

**架构：** 沿用React/Go和已有useReadSnapshot的按key投影/请求代际原则。渠道页有需要await的保存后刷新、API缓存和局部状态更新，采用轻量纯函数snapshot状态模块，不为此扩大现有共享hook签名。getChannels强制读取可替换同key挂起请求，旧请求不能回写新缓存。写成功后按最新范围重新确认，旧范围回调不能跳过当前范围刷新；搜索草稿从输入时即隔离旧行。其余站点/账号列表为同一完整资产集合的本地筛选，不存在本次跨范围服务端旧行问题；局部读取失败归R02。

**文件：** 新增`console/src/pages/channelReadSnapshot.ts`及行为单测；修改`ChannelsPage.tsx`的读取状态与选择/分页；`console/src/api.ts`的force/in-flight缓存保护及已有API测试；新增`scripts/channel_read_scope_smoke.py`的合成故障浏览器；构建更新`web/console`；文档和本计划证据。

**接口：** `ChannelReadState`包含key、可选data、loading/error与请求generation；`channelReadKey(filters)`覆盖全部六个过滤/分页字段；`beginChannelRead`同范围保留快照、跨范围仅可使用匹配缓存；`settleChannelRead`只接受当前key/generation；`channelReadView`在key不符时立即投影无data的读取状态；`updateChannelRead`仅修改当前范围已确认data。全部纯函数被实际页面调用。请求等待12秒有界，卸载/新读取取消当前观察者，迟到结果不写当前状态。

**选择约定（实现判断）：** 页码/页大小/排序改变保留显式ID选择；搜索/状态/来源改变清空选择；尚未获得当前范围数据时本页全选及批量提交禁用。保持当前“当前页/另外N项”的跨页数量和清空入口，批量开始时复制ID集合；失败保留选择便于重试。

## Task 1: 范围、请求、缓存与选择

- [x] 新增浏览器hold/503跨筛选复现，观察旧可操作行导致失败；纯状态测试覆盖完整key、跨范围、同范围、过期/取消/失败。
- [x] 实现纯snapshot状态及页面接线，修复旧finally清理新读取的loading；首次/跨范围失败有重试，超时有限结束。
- [x] API行为测试先暴露force复用挂起请求与旧请求缓存回写，再修正request身份保护。
- [x] 实际浏览器覆盖1440/390、状态/搜索/来源/排序/分页/页大小、失败/重试、旧响应迟到、同范围刷新、超时取消、跨页选择和固定批量ID；写提交与切范围/旧读迟到交错、刷新先读到提交结果时计数不双算。
- [x] 相关与全量console单测、typecheck、build、原跨页选择/基线浏览器回归；独立只读审查后修正、记录证据和本地提交，再进入R02。

**命令：** console目录`node --test src/pages/channelReadSnapshot.test.ts`、`npm test`、`npm run typecheck`、`npm run build`；根目录`python -B scripts/channel_read_scope_smoke.py --root . --output <owned new dir>`。G03相关profile/browser回归另记录。写失败/重启对本项UI内存读取不适用，HTTP写失败和新浏览器context恢复有独立行为验收；不能算后端持久恢复。

**审查重点：** 同范围刷新与跨范围不能同一清空策略；改变页码时不能被未知total提前压回第一页；旧成功/失败/finally不覆盖新范围；强制读取后旧缓存不反向写入；操作开始后的范围变化不把旧读取投到新范围。

**验收结果：** [R01深入验证](../../research/2026-12-08/R01-verification.md)，21/21浏览器、40/40基线及5组交互、576/576 console、类型检查与构建通过；独立审查发现已用RED→GREEN关闭。本项完成后进入R02。
