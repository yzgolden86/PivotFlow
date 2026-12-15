# G02 Release Assets Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让验证后的同一份 web 资源进入所有发布二进制和容器，错误时在公开发布前失败。

**Architecture:** verify 一次构建并冻结源码/资源清单，各平台下载该产物并运行最终程序检查实际嵌入内容。容器只构建和检查一次，发布时加载已检查镜像。

**Tech Stack:** Go 标准库、现有 GitHub Actions、现有 Docker 流程；不新增依赖。

**Spec:** [资源一致性设计](../specs/2026-12-11-g02-release-assets-design.md)。

## v0.7.0 发布验收

2026-12-15 18:06（北京时间），GitHub 发布稳定版 `v0.7.0`。G02 已验收，个人体验发布范围完成 39/39。下文的本地实施限制和历次待验记录按各自执行时间保留。[正式发布](https://github.com/yzgolden86/PivotFlow/releases/tag/v0.7.0) · [任务总账](2026-12-07-product-polish-master-plan.md)

### 版本与构建

- 远端标签 `v0.7.0` 解析到 `84ed8c11b8d5550a40fcfd9881be4be0e47c69ff`。发布工作流从 `main` 的 `a26448e2ecfd08faab0779628bb12c66be4a7301` 手动触发，构建源码锁定到标签提交。两个提交之间的差异限于换行规则、发布工作流和两份测试脚本。
- Windows 默认导出时，`LICENSE-Inter.txt` 多出 92 个 CR，`releaseassets verify` 拒绝该输入。用 `git -c core.autocrlf=false -c core.eol=lf archive` 从标签导出 `console/`，配合该次运行的 `release-web.zip` 解出的 `web/`，`verify` 通过。早期 Windows 本地快照中的 `brand-mark.svg`、`brand-wordmark.svg` 和 `favicon.svg` 也仅有换行差异。
- 托管构建固定 Windows 检出为 LF，统一 amd64 镜像构建、发布和加载环境为 `ubuntu-24.04`，arm64 使用 `ubuntu-24.04-arm`。主分支的 Go、控制台、lint、PostgreSQL 集成和浏览器测试 5/5 通过。发布任务 11/11 通过，包含五个平台原生程序自检和两种架构的镜像检查。[主分支测试](https://github.com/yzgolden86/PivotFlow/actions/runs/49511492767) · [发布运行](https://github.com/yzgolden86/PivotFlow/actions/runs/49511515511)

### 发布后复核

从 GitHub Release 下载全部 12 个附件，逐一核对 GitHub 提供的 SHA-256。`checksums.txt` 内的 11 项与本地文件全部匹配。`release-assets.json` 和托管网页快照内的清单字节一致，文件 SHA-256 为 `482414ff35c0d3b4ff35d5d440e882cb6013bb971d623fa79480fab25641c585`。五个平台报告均绑定同一份清单，含 281 个控制台输入与 81 个网页文件，规范化摘要为 `a8ceb66b7b52a7f70879ffbc1fa19a935a57bf73381284ce004dbe89a93d595a`。

| 程序 | 文件字节数 | SHA-256 |
| --- | ---: | --- |
| `pivotflow-darwin-amd64` | 47,388,080 | `1b7d64118121d5e6fd0f3dcb19d2768f9e361ec75fae19a19179d535d88b9826` |
| `pivotflow-darwin-arm64` | 41,533,314 | `1f9080c9f2c00ded2f3c050a35a63a34b5a359e1d174ecbfde16c40d6e081edf` |
| `pivotflow-linux-amd64` | 46,428,322 | `9c51e7032eb843d65e5b87e558765d8757e8aaeecb457df9518ce7354dbef034` |
| `pivotflow-linux-arm64` | 40,370,338 | `870be97b0664a12753928a5ff594b5fbd5fff04dbcb20967b387849e995a0529` |
| `pivotflow-windows-amd64.exe` | 47,154,688 | `d4a5e3fb4d966490e99d64cb5489e8fe1290efccab46acebaa8e6994824b1072` |

本地将五个程序和对应的 `.assets.json` 放入 `verified-dist/`，用托管构建的清单执行 `go run ./scripts/releaseassets verify-dist`，返回 `{"verified_binaries":5}`。在 Windows 原生运行下载的程序 `--verify-release-assets`，用 `attest` 重建的 67,989 字节证明与发布附件逐字节一致。`go test -tags sonic ./internal/releaseassets ./scripts/releaseassets . -run '^TestG02' -count=1 -timeout=5m` 三包通过。

### 容器

两个托管 runner 分别执行了禁网只读资源自检、`/health/live` 探测、容器内程序与 Linux 发布文件的字节比对及 `attest`。发布任务核对镜像归档、证明、平台和镜像 ID，跨 runner 加载已验证镜像。发布日志和 GHCR 回读的摘要一致。两份镜像配置均指向 `v0.7.0` 和标签提交，运行用户为 `pivotflow`。[镜像发布日志](https://github.com/yzgolden86/PivotFlow/actions/runs/49511515511/job/152438729355)

| `ghcr.io/yzgolden86/pivotflow` | GHCR 摘要 |
| --- | --- |
| `v0.7.0` 与 `latest`（发布时） | `sha256:de8b6cbf9eea2bed8d43e0b7019f62c09135af29e431992d7866ed70ce63322d` |
| `linux/amd64` | `sha256:fa349a6f31327ee11f6759759fc53834c15dee9b4672d74863a9635b964f82b3` |
| `linux/arm64` | `sha256:e82f48de6d68900d718f6f7a29d9aa79efcd9b71063801600a0fe8e3e599a027` |

本轮容器运行证据来自 GitHub Actions，发布后通过 `docker buildx imagetools inspect` 读取 GHCR。VPS 上的实际部署及日常运行观察另行跟踪。

## Global Constraints

- 沿用独立源码副本/分支，不提交、不推送、不发布、不操作生产数据。
- 普通启动不要求开发构建已有清单；检查命令不得读取 `.env`、数据库或启动后台任务。
- 摘要不等于签名；跨平台/镜像/首次托管执行与本地结果分栏记录。
- 保留已有修改和失败证据；不格式化无关迁移入口。

## Review Focus

- 混入旧 web artifact 或旧 console 输入：verify 与实际嵌入检查均必须拒绝。
- 缺失/额外资源、非法/重复路径与符号链接：不能缩小检查集合冒充完整验证。
- 正确资源配错误 commit、平台、版本或换包二进制：attest/verify-dist 必须拒绝。
- 只检查源码而未运行最终程序：发布依赖必须消费实际报告及二进制摘要。
- 镜像检查后重建或失败后仍发布：发布必须加载已测镜像，并依赖所有前置门禁。

## Task 1: 清单与最终程序检查

**Files:** 新增 `internal/releaseassets/manifest.go`、`manifest_test.go`、`release_assets.go`、`release_assets_test.go`；修改 `main.go`。

**Interfaces:** `Create(web, source fs.FS, commit string) (Manifest, error)`、`Verify(web fs.FS, Manifest) error`、`VerifySource(source fs.FS, Manifest) error`、`Inspect(web fs.FS, Identity) (Report, error)`；root `runReleaseAssetsCommand(args []string, web fs.FS, output io.Writer) (bool, int)`。

- [x] 临时文件/嵌入夹具行为测试：正常清单、源码陈旧、内容/集合改变、非法结构、错误身份、入口无副作用。
- [x] `go test -tags sonic ./internal/releaseassets . -run 'TestG02' -count=1`，确认缺失行为 RED。
- [x] 实现最小清单/校验和启动前检查，重新运行同命令至 GREEN。

## Task 2: 制品证明与流程

**Files:** 新增 `scripts/releaseassets/main.go`、`main_test.go`；修改 `.github/workflows/release.yml`、`Makefile`、`.github/workflows/test.yml`、`docs/upgrade.md`。

**Interfaces:** create/verify/attest/verify-dist；固定五个平台文件名；report 包含实际平台/运行版本/commit 与已核验清单；attestation 绑定报告和最终二进制摘要。

- [x] CLI 行为测试先 RED：真实临时目录 roundtrip、错误平台/版本/commit、缺报告、换包、缺/额外制品。
- [x] 实现 CLI，运行 `go test -tags sonic ./internal/releaseassets ./scripts/releaseassets . -count=1` 至 GREEN。
- [x] 改为一次验证前端 artifact，五平台原生运行、发布前 verify-dist、镜像禁网/只读检查并保存原镜像。
- [x] 校验 YAML 语法与实际命令，本地原生程序 create→build→inspect→attest→篡改拒绝，保存证据。

## Task 3: 整合审查与总账

- [x] 收集一个独立只读审查，重要问题先 RED 后 GREEN；不重复审查已关闭 O06/O07。
- [x] 运行相关 Go 测试、全仓 vet 与必要构建；只在新风险/失败时扩大重复测试。
- [x] 记录本地与未执行的托管/镜像边界、同步文档和主账本，不把准备完成计作未执行的验收。

## 执行账本

Ruling: 沿用用户已授权的主计划设计和当前独立源码副本直接实施 — 用户要求常规工作按计划持续推进，避免逐项确认 — 若实现选择不合适，改动可在本地审查后调整，没有外部发布副作用。

Pre-flight: 清单→CLI→最终程序报告→工作流共用同一 `Manifest`/`Report`/`Identity`；生成清单自身不参与资源摘要，以免自引用。全仓 Go 已在上一批门禁通过；本机 Docker 引擎未运行，镜像实测不能完成。

Task 1: complete — 本地清单/嵌入夹具及 root 行为测试 RED→GREEN，原始日志位于仓库上级 `.tmp-g02-manifest-red.log`、`.tmp-g02-manifest-behavior-red.log`、`.tmp-g02-manifest-green.log`。

Task 2: complete locally — CLI 先 RED→GREEN；最终程序真实检查与证明、ZIP 传递同内容、错误提交/参数/平台及检查后换包拒绝均实际执行。本地二进制使用 `g02-local-verification`，工作树含未提交修改，不是公开版本或可复现发布证明。

Final: fixed detached report accepted a replacement binary — `TestG02AttestationRejectsBinaryReplacementBeforeAttestation` 与 root 报告自带执行文件摘要断言 RED→GREEN；最终真实程序报告与 `Get-FileHash` 一致，换包在生成证明前被拒绝。仍不宣称报告已被签名或身份认证。

Final: fixed symlink at console/public omitted from build inputs — `TestG02SourceRootsRejectSymlinksBeforeInputFiltering/public` RED→GREEN；src/public 根条目在过滤前拒绝非目录。

Final: fixed traversal order rejecting a sibling file/directory — `TestG02ManifestSortsPathsIndependentlyOfDirectoryTraversal` RED→GREEN；扫描结果按完整路径排序，不依赖递归遍历顺序。

Ruling: 程序实际报告携带自身文件 SHA-256，attest/verify-dist 均核对 — 采用审查建议中的内容绑定方案，避免检查后证明前换包；不把一个内容摘要当作来源认证 — 恶意构造报告仍需可信 CI/签名来源治理，本项不扩展签名设计。

Ruling: 后续 checkout 固定 metadata 已核对的完整 commit，Windows 在 checkout 前关闭 autocrlf — 确保 tag 后移和平台换行不会让不同输入冒充同一验证产物 — 增加原生 runner/制品传递成本，平台不可用时发布保守失败。

独立审查仅一轮，无未关闭的 Critical/Important/Minor。审查未执行的托管/native transfer、Docker save/load/run、公开发布、数据库恢复、签名和生产部署均保留为边界；未把其他线程的修改纳入本项审查。

最终目标门禁 `go test -tags sonic ./internal/releaseassets ./scripts/releaseassets . -count=1 -json`：**68 个测试通过（含子测试），3 包通过，0 失败/跳过**；全仓 vet 退出 0。真实最终 Windows 二进制核对 **76 个 web 文件、252 个 console 输入**，摘要 `927db0607022f7a292e133f241f82f2ff732a62010db3c6030b125514dbffd20`，资源清单摘要 `922b89062e387c67da7b98154d9a3c9f51479349fc2d7c810cc9a5bcf2544560`，隔离运行目录无数据/配置文件。最终证据在仓库上级 `.tmp-g02-native-final2/`、`.tmp-g02-target-final.jsonl`、`.tmp-g02-vet-final.log`。此前 `.tmp-g02-native-final/` 保留检查后证明前换包拒绝证据；`.tmp-g02-review-red.log`、`.tmp-g02-review-green.jsonl` 保留三项审查的 RED/GREEN。生成清单已归档并从开发源码树移除，避免留下陈旧发布清单。

## 全仓复验结果与既有失败

两轮均执行 `go test -tags sonic ./... -count=1 -json`，没有删除失败或把定向通过覆盖原失败：

| 轮次 | 结果 | 原始证据（仓库上级） |
| --- | --- | --- |
| G02 首轮全仓 | 退出 1；6,263 通过、6 跳过、2 失败；39 包通过、1 包失败、5 个无测试包 | `.tmp-g02-full-final.jsonl` |
| 三项审查修复后全仓 | 退出 1；6,269 通过、6 跳过、1 失败；39 包通过、1 包失败、5 个无测试包；无未结束包/测试 | `.tmp-g02-full-post-review.jsonl` |
| O02 定向 10 次 | 退出 0；10 次均通过 | `.tmp-g02-o02-recheck.jsonl` |
| R07 定向 5 次 | 退出 1；2 次通过、3 次失败 | `.tmp-g02-r07-recheck.jsonl` |
| R07/O02 补验 | R07/O02 定向 10 次共 70 项通过；全仓 6,271 项通过、6 项跳过、0 项失败；40 包通过、5 包跳过；全仓 vet 退出 0 | `.tmp-r07-shutdown-followup-green.jsonl`、`.tmp-r07-shutdown-full-final.jsonl`、`.tmp-r07-shutdown-vet-final.log` |

首轮失败：`TestO02QueueBacklogAndFailuresAreVisibleAndBounded` 与已知 `TestR07ShutdownRetriesVolatileOutcomeBeforeClosingResources`。第二轮 O02 通过，只剩 R07。六个 skip 与上一批相同：Windows 权限 2 项、native fixture 3 项、未配置 MySQL 1 项，不计入通过。

O02 原断言期望 queue_pressure，实际为 warning/recent_drop；两次运行时的队列采样状态不同，定向 10 次通过。本项不改通知队列行为或削弱断言。

R07 失败断言位于 `site_outcome_service_test.go:417`。源码核对显示，等待循环条件 `!journalClosed && !storeClosed` 在第一个关闭标志出现后结束，紧接着断言要求两个都已经关闭；生产 finalizer 本来依次关闭 journal 和 store，测试 helper 又在真实 journal.Close 完成前设置首标志。这解释了可复现的观察窗口；本项不修改既有 R07 测试或关闭逻辑，不把它报告为已修复。后续应在独立 R07 补验中固定“finalizer 完成”合同，不能通过放宽保存/关闭断言掩盖产品问题。

Ruling: 当前全仓门禁明确保持失败，停止无依据的整仓反复重跑，G02 不计完成 — 两轮与定向复查已确认既有 R07 关闭观察时序问题，继续重跑不能替代修复或合同验证 — 保守延后 G02 完成与产品新实现，但保留真实结果和既有功能。

本批 YAML 两个工作流语法及依赖无环检查通过；更新的本地文档链接均可解析；新增 Go 文件 gofmt 检查通过。`git diff --check` 排除既有 `internal/storage/migrate.go:1005` 尾空行后通过，全仓检查不写成全绿。本轮没有前端源码改动，沿用 O06/O07 已核验的 console 695/695、typecheck/build，不无理由重复前端构建。

补验更新：R07 测试观察合同已在独立计划 [R07 关闭恢复门禁补验](2026-12-11-r07-shutdown-observation-followup.md) 修正；真实结果恢复、receipt 落库、journal 排空和资源关闭顺序均保留断言。原始全仓失败及定向波动证据仍完整保留；新全仓复验 6,271 项通过、6 项跳过、0 项失败，`go vet` 退出 0。独立审查 0 Critical/Important、1 Minor（延后，详情见补验计划）。

当前状态：本地 R07 门禁已通过，但 Task 3 仍待首次托管五平台与容器镜像执行；本机 Docker 引擎未运行，未执行公开发布。G02 仍不计入完成率。L01 后端快照进入实现阶段，原生资产/重置事实仍另行验收。

2026-12-13 重验：`go test -tags sonic ./internal/releaseassets ./scripts/releaseassets . -count=1` 与对应 `go vet` 均退出 0；随后全仓 `go test -tags sonic ./... -count=1` 与 `go vet -tags sonic ./...` 也退出 0。`com.docker.service` 为 `Stopped`，当前会话无权启动；`docker info` 仍报告 `dockerDesktopLinuxEngine` 管道不存在。因此未执行镜像构建/运行，也未重做已由本地证据覆盖的五平台原生传递；首次托管执行和发布仍需授权与可用 runner。

2026-12-15 镜像发布链补验：`.github/scripts/prepare-release-images.sh` 与 `scripts/releaseassets/images_test.go` 增加 17 个镜像传输异常/正常场景（缺失、篡改、校验文件错误、原生/镜像证明不符、非法镜像 ID、加载失败、检查失败、身份或平台不符、检查后替换镜像/ID/证明/摘要、非法及空摘要等）与精确 Docker 调用顺序断言；`TestG02ImagePublicationOrder` 核对镜像检查、原生证明、保存、`verify-dist`、发布、登录、加载、标记与推送顺序。RED 日志 `.superpowers/g02-gemini-tools-20261215/g02-specific-red.log` 记录 6 个诊断缺口；GREEN 目标 `go test -p 2 -tags sonic ./internal/releaseassets ./scripts/releaseassets . -count=1 -timeout=5m` 三包通过（`.superpowers/g02-gemini-tools-20261215/g02-target-final.log`）。发布工作流 YAML 解析通过（6 个 job），`.github/scripts/prepare-release-images.sh` 的 `bash -n` 通过。全仓 `go test -p 2 -tags sonic ./... -count=1 -timeout=25m -json` 7,176 通过、7 跳过、0 失败，43 个包通过、5 个无测试包；`go vet` 退出 0（`.superpowers/g02-gemini-tools-20261215/go-all-current.jsonl`、`go-vet-current.log`）。本机 Docker 引擎仍不可用（`docker info` 报 `dockerDesktopLinuxEngine` 管道不存在，`com.docker.service` 为 `Stopped`），镜像构建/运行、托管五平台传递与正式发布仍未执行；G02 不计完成。

2026-12-15 本机 Docker 实测：Docker daemon `29.6.1`（`linux/amd64`）可用后，按当前 dirty 工作树 `42347b3e…` 重新建立隔离 stage（当前源码、81 个网页文件、281 个控制台输入，清单文件 SHA-256 `3607ccf8…`、规范化摘要 `30c911f2…`），以 CI 相同参数构建 Linux amd64 二进制 `1a8b920f…`。使用 `docker/Dockerfile.release` 构建 `pivotflow-g02-local:20261215-amd64`（镜像 ID `sha256:35f657b2…`）。容器内 `--network none --read-only --cap-drop ALL --security-opt no-new-privileges ./pivotflow --verify-release-assets` 退出 0，`releaseassets attest` 通过，镜像内 `/app/pivotflow` 与本地构建逐字节一致；只读根文件系统、`/app/data` tmpfs、`--cap-drop ALL`、`no-new-privileges` 和临时随机凭据下，`/health/live`、`/health`、`/web/console/` 均返回 200，未认证 `/v1/models` 返回 401，测试容器已删除且未推送镜像。证据见 `.superpowers/g02-docker-20261215/` 与[验证记录](../../research/2026-12-15/G02-docker-local-verification.md)。未执行 arm64/多平台构建、托管五平台 artifact 传递、`docker save/load` 跨 runner 传递、GHCR 发布、正式 tag/release 或 VPS 部署；G02 仍不勾选，主线保持 37/40。

2026-12-15 本机 Docker 最终快照与 arm64 补验：Gemini `functionResponse` 转换器修复后，重新同步隔离 stage 并以相同参数重建最终 Linux 二进制：amd64 `36f6815404405a70b7906d8f7555dad7db4c645398ec5128cd781f6e61ae5634`（46,428,322 字节）、arm64 `f05b4762f94833f392af52a8583eee88d1fd2c78fcf85512add071c6e1ac7834`（40,370,338 字节），清单仍为 81 个网页文件/281 个输入、规范化摘要 `30c911f2…`。构建本地镜像 `pivotflow-g02-local:20261215-fix1-amd64`（ID `sha256:a30460246fec096db24d98794cb16ffcba2cd20c9def1ee89b0192cc693000f7`，37,923,783 字节）与 `pivotflow-g02-local:20261215-fix1-arm64`（ID `sha256:f2a95b499003c3381ee7eefdd9f52df40886d6fd08a733b6dd729872ae5256c6`，33,658,362 字节）。两架构均通过容器内禁网只读 `--verify-release-assets`（退出 0）、`releaseassets attest`、镜像内 `/app/pivotflow` 与本地构建逐字节一致、`uid=1001(pivotflow)`/`755` 权限检查，以及只读根文件系统 + `/app/data` tmpfs（`uid=1001,gid=1001,mode=0700`）下的运行存活检查（`/health/live`、`/health`、`/web/console/` 200，未认证 `/v1/models` 401）；arm64 在 amd64 宿主机模拟运行，测试容器全部删除且未推送。全仓 Go 7,188 通过、7 跳过、0 失败，`go vet` 退出 0。证据见 `.superpowers/g02-docker-20261215/` 与[验证记录](../../research/2026-12-15/G02-docker-local-verification.md)。未执行多架构 manifest 合并、托管五平台 artifact 传递、`docker save/load` 跨 runner 传递、GHCR 发布、正式 tag/release 或 VPS 部署；G02 仍不勾选，主线保持 37/40。
