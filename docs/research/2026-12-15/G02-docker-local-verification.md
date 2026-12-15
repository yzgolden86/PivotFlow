# G02 本机 Docker 发布镜像验证

2026-12-15，Asia/Shanghai。[总账](../../superpowers/plans/2026-12-07-product-polish-master-plan.md)仍为 37/40。本机 Docker daemon `29.6.1`（`linux/amd64`）可用后，按当前工作树重建隔离 stage，分别构建 Linux amd64/arm64 发布二进制，使用发布工作流的 `docker/Dockerfile.release` 构建隔离镜像并完成禁网只读资源校验、证明核验、镜像内二进制一致性及只读运行存活测试；未推送、未发布、未触碰 VPS 或既有容器。

## 构建输入

- 工作树基于 `42347b3e273311271c5a80792831531ad2866ab1`，包含未提交改动。首轮 amd64/arm64 镜像在 Gemini `functionResponse` 转换器修复前构建；修复后重新同步源码并构建最终快照 `local-g02-docker-20261215-fix1`，本记录与 `summary.json` 以最终快照为准，旧镜像 `20261215-amd64/arm64` 作为历史证据保留。
- 隔离 stage 位于 `.superpowers/g02-docker-20261215/stage`，包含当前源码、`web/` 与 `console/` 源输入，未修改工作树文件。
- `releaseassets create/verify -root .superpowers/g02-docker-20261215/stage -commit 42347b3e…` 通过：**81 个网页文件、281 个控制台源输入**。清单文件 SHA-256 为 `3607ccf87b5dd046a40fee0d81f6bdc3b6b0d51909abb594166d3d645dd9a1f1`，规范化摘要（报告中的 `manifest_sha256`）为 `30c911f23302c24bc22ff15780ea9e72b30665473d8841b0e7ec490987b01cc7`，与此前 Windows 报告一致。
- 使用 CI 相同参数构建 Linux 发布二进制：Go `1.26.10`、`-tags sonic -trimpath`、`CGO_ENABLED=0`、`Version=local-g02-docker-20261215-fix1`、完整提交 `42347b3e…`、`BuildTime=2026-12-15 03:47:47 UTC`、`BuiltBy=docker-local`。产物：
  - `pivotflow-linux-amd64`：46,428,322 字节，SHA-256 `36f6815404405a70b7906d8f7555dad7db4c645398ec5128cd781f6e61ae5634`。
  - `pivotflow-linux-arm64`：40,370,338 字节，SHA-256 `f05b4762f94833f392af52a8583eee88d1fd2c78fcf85512add071c6e1ac7834`。
- 使用最小隔离构建上下文（`docker/Dockerfile.release` 与对应架构的 `dist/pivotflow-linux-<arch>`）和 `--build-arg TARGETARCH=<arch>` 构建镜像。基础镜像为 `alpine:3.21@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab`；BuildKit 前端为 `docker/dockerfile:1@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183`。
- 本地镜像：
  - `pivotflow-g02-local:20261215-fix1-amd64`，镜像 ID `sha256:a30460246fec096db24d98794cb16ffcba2cd20c9def1ee89b0192cc693000f7`，`linux/amd64`，大小 37,923,783 字节。
  - `pivotflow-g02-local:20261215-fix1-arm64`，镜像 ID `sha256:f2a95b499003c3381ee7eefdd9f52df40886d6fd08a733b6dd729872ae5256c6`，`linux/arm64`，大小 33,658,362 字节。
  - 两个镜像运行用户均为 `pivotflow`，标签含版本 `local-g02-docker-20261215-fix1` 与提交 `42347b3e…`；未推送到任何 registry。arm64 在 amd64 宿主机上通过 Docker 模拟运行。

## 验证结果

| 检查 | 实测 | 结果 |
| --- | --- | --- |
| 容器内禁网只读资源自检 | 两个镜像分别执行 `docker run --rm --platform linux/<arch> --network none --read-only --cap-drop ALL --security-opt no-new-privileges <image> ./pivotflow --verify-release-assets` | amd64/arm64 均退出 0；报告平台/版本/提交匹配、81 个网页文件、281 个控制台输入、规范化清单摘要 `30c911f2…`、二进制摘要分别为 `36f68154…` / `f05b4762…` |
| 证明核验 | `go run ./scripts/releaseassets attest` 对照隔离清单、报告和本地二进制 | 两架构均通过；证明记录的二进制摘要与本地一致 |
| 镜像内二进制一致性 | `docker create` + `docker cp` 提取 `/app/pivotflow` 并计算 SHA-256 | amd64 `36f68154…`、arm64 `f05b4762…`，均与本地构建逐字节一致 |
| 运行身份与权限 | 容器内 `id` 与 `stat /app/pivotflow` | 两架构均 `uid=1001(pivotflow)`、`gid=1001(pivotflow)`；二进制权限 `755`，属主 `1001:1001` |
| 只读运行存活 | 只读根文件系统、`/app/data` tmpfs（`uid=1001,gid=1001,mode=0700`）、`--cap-drop ALL`、`--security-opt no-new-privileges`、bridge 网络、临时本地随机密码与主密钥 | 两架构容器均 `running=true`；`/health/live` 200、`/health` 200、`/web/console/` 200、未认证 `/v1/models` 401；日志确认容器模式禁用进程内更新并监听 `0.0.0.0:8080` |
| 清理 | 测试容器已删除；测试结束后未保留该容器 | 本地镜像保留用于复核，未推送；未改动宿主机上既有容器和运行中的 O08/预览进程 |

本地证据目录 `.superpowers/g02-docker-20261215/` 保存最终快照的 `manifest-create-fix1.json`、`manifest-verify-fix1.json`、`docker-build-fix1-amd64.log`、`docker-build-fix1-arm64.log`、`image-fix1-*-report.json`、`image-fix1-*-attestation.json`、`image-fix1-*-attestation-check.json`、`extracted-fix1/`、`image-fix1-*-inspect.txt`、`runtime-fix1-*.log` 和更新后的 `summary.json`；此前首轮构建证据（`image-report.json`、`image-attestation.json`、`extracted/`、`runtime.log` 等）继续保留。

## 未覆盖边界

- 本批分别在 amd64 宿主机上构建并验证单架构 `linux/amd64` 与 `linux/arm64` 镜像（arm64 使用模拟执行）；未执行多架构 manifest 合并（`docker buildx imagetools`）、跨 runner 的 `docker save`/`load` 传递或 GHCR 镜像发布。
- 未执行 GitHub Actions 托管五平台构建、artifact 上传下载、`verify-dist` 全平台发布门禁、正式 tag/release 或 VPS 部署。
- 未验证根目录 `Dockerfile` 与 `docker-compose.build.yml` 的开发构建路径；本批针对发布工作流实际使用的 `docker/Dockerfile.release`。
- 镜像基于当前 dirty 工作树和本地版本标识，不等同于签名的正式发布制品；镜像仅在本地保留，未推送或被任何外部环境拉取。
- G02 仍不勾选，主线保持 37/40。
