# O03 · 成套一致备份与恢复验证实施记录

**目标：** 把主库、本地库、计费 journal、站点结果 journal、结算回执、密钥版本和程序版本纳入可核对的恢复集；用零 pending 屏障和可幂等重放阻止“假成功”与双扣。

**范围：** 阶段3的O03本地交付。2026-12-14 修复把原有契约接入可执行的离线 SQLite 恢复集：停服后锁定主库和两个 journal，形成共同快照，核对摘要与密钥，在临时副本上实际验证和幂等重放。真实 MySQL/PostgreSQL、真实 WebDAV、生产切换和在线备份仍不在本地实现结论内。

## 采用方案

1. 新增 `internal/app/o03_recovery_set_test.go`，先以 RED 固定清单完整性、屏障证据一致、active WAL 拒绝、重复回执去重、站点结果 journal 幂等重放和 RPO/RTO 记录契约。
2. `internal/app/o03_recovery_set.go` 定义 `recoverySet`：主库、本地库、计费 journal、站点结果 journal、回执、密钥版本、程序版本/commit、屏障文件及零 pending 状态。
3. `createRecoveryBarrier` 要求正常关闭已完成且结果无错误，拒绝用活动实例的瞬时零 pending 冒充停写。实际离线捕获通过实例锁和三个数据库的写事务禁止其他写入，并在三个锁同时持有时创建一致快照。屏障文件独立保存，验证时与清单比对。
4. `validateRecoverySet` 拒绝缺失路径、空/非普通文件、active WAL 辅助文件、版本缺失、非阻断准入和任何 pending；`verifyRecoverySet` 对相同 ID 校验完整结算内容，相同才去重，冲突立即失败。
5. `CaptureOfflineRecoverySet` 生成版本 2 清单，绑定六项制品的字节数与 SHA-256、程序版本/commit、主密钥版本及可认证的密钥证明；不把密钥素材放进恢复集。三个源文件必须存在、互不相同、pending 为零，显式目标目录必须不存在。
6. `VerifyRecoverySetFile` 拒绝缺摘要的旧清单、目录外制品、错误密钥、错版本及摘要变化；复制到独立临时目录后运行 SQLite 完整性/schema/凭证检查，实际重放回执和两个 journal，确认 pending 归零。验证过程不修改恢复集源文件，不构造正常 Server，不访问上游。
7. 维护入口 `--check --snapshot-dir <新目录>` 实际生成恢复集；`--restore-verify --recovery-set <清单>` 实际验证。迁移与 journal 的离线批量恢复见 O04。
8. `describeRecoverySet` 保留合成演练时间记录，`TargetMet=false`；新离线报告同样保留 `target_proven=false`，本地验证不能证明 24h/30m 服务目标。

## 验证记录（2026-12-11）

- 契约测试：新增 7 项 O03 契约，RED 后转 GREEN；`go test -tags sonic ./internal/app -run TestO03` 通过。
- 真实 journal 回归：站点结果 journal 的相同 payload 重复 append 不产生重复 pending，ack 后 pending 归零。
- 完整 Go：`go test -tags sonic ./internal/...` 全包通过、0 失败。
- 静态检查：`go vet -tags sonic ./internal/...` 退出 0。
- console：`npm test` **688/688** 通过，`npm run typecheck` 退出 0。

## 残余边界

- 当前提供本地维护命令，没有新增管理员一键导出恢复集 API。纯 SQLite 的清单中 local.db 是主库在同一屏障内的第二份快照，不代表已捕获远端 Hybrid 主库。
- 新维护命令处理真实 SQLite journal 文件；旧版本 1 JSON 合约仅保留内部兼容测试，不可作为新离线恢复验收证据。
- 捕获要求停止正常服务；新版本正常启动与写维护命令共用实例锁。升级前已经运行、尚未使用此锁的旧进程仍须由操作者先正常停服，不把 SQLite 文件锁当作旧进程内存结果已排空的证据。
- 未证明真实 MySQL/PostgreSQL、真实 WebDAV、生产数据库切换、真实 RPO≤24小时/RTO≤30分钟。
- 主密钥素材本身不进入恢复清单；密钥版本只用于核对，密钥必须另行受控保存。
