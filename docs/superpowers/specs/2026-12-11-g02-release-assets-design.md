# G02 · 发布资源一致性设计

日期：2026-12-11。依据：[主计划 G02](../plans/2026-12-07-product-polish-master-plan.md)。主线已授权持续实施，沿用现有独立源码副本和分支，常规实现选择不再次请求确认。

## 问题与目标

现有 release 的 verify 重建 console，而各平台 build 独立 checkout 并直接嵌入跟踪中的 `web`，因此验证的资源可能没有进入发布程序。目标是一次前端构建、固定源码/资源 SHA-256、所有最终二进制及镜像在发布前证明使用同一份资源。失败阻断发布。

## 方案与取舍

- 采用：verify 构建一次并上传不可变 web artifact，build 下载完整 web 快照替换 checkout 里的旧 web。清单绑定完整 Git commit、console 构建输入摘要与完整 web 资源清单；后续不再重建前端。
- 单纯检查生成物 Git diff 也能阻断陈旧资源，但要求每次先提交生成物且受构建环境影响，不满足直接消费同一验证产物的目标。
- 各平台重新构建前端会重复编译并引入环境差异，不采用。

## 接口和证明链

1. 标准库 `internal/releaseassets` 计算排序后的路径/字节/SHA-256 清单。console 输入只读取 `src/`、`public/`、HTML、package/lock、Vite 和 TypeScript 配置，排除 node_modules、本地临时输出；web 除生成清单本身外完整纳入。拒绝非普通文件、非法/重复路径、非法摘要与缺少 console 入口。
2. `scripts/releaseassets` 提供 create、verify、attest、verify-dist。create 在构建后生成 `web/release-assets.json`；verify 对照源码、资源和期望 commit。attest 比对程序实际报告、运行版本/commit/平台及预期清单，并核对报告自带的实际执行文件 SHA-256 与待证明二进制；执行检查与生成证明之间换包也拒绝。verify-dist 在发布前检查五个平台文件与证明。
3. 最终程序增加 `--verify-release-assets`：在 banner、`.env`、数据库、HTTP 和后台工作之前处理，读取嵌入资源和自身执行文件摘要并输出 JSON，不输出文件系统路径。缺清单、资源被改、运行 commit 不符或额外参数均非零退出。普通启动不要求开发构建已有清单。
4. 五个平台在对应原生 runner 上实际运行最终程序得到资源报告；报告、二进制和证明一起上传。release 必须等待全部校验。
5. Linux 两种镜像先只在 CI 本地构建；禁网/只读运行资源检查，并核对镜像中的二进制字节与已验证文件。保存这份已验证镜像，发布阶段加载原镜像，禁止重新构建后冒充已测镜像。公开发布仍由原有 tag/manual 触发授权流程决定，本轮只修改流程。

## 验收与边界

行为测试用实际临时文件验证源码改变但旧生成物保留、资源增加/缺失/改写、非法清单、错误 commit/平台/版本、二进制换包或证明缺失均被拒绝。真实 Windows 本地产物实际执行检查；跨平台 runner 和镜像门禁首次托管执行单列。本机 Docker 引擎未运行，不启动或安装 Docker，不声称已验证镜像。

不引入依赖、不签名、不上传、不发布、不改变生产数据；摘要是内容一致性证明，不是签名或来源身份认证。保留现有 checksum、版本分类与镜像别名摘要校验。O08 长期观察不由本项代替。
