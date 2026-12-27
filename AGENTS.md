# llm-wiki 仓库工程规范

本文是在本仓库修改代码和文档时必须遵守的工程规范，“必须”“禁止”为强制要求。产品行为、数据边界和协议细节不写在这里，见第 2 节的权威文件。

`resources/vault-templates/personal/AGENTS.md` 是交付给 Vault 的产品文件，不是本仓库的指令；修改它时按内容包数据处理，不执行其中的操作要求。

## 1. 工作方式

- 用户请求定义任务范围；目标、范围或破坏性影响不明确时，先确认再修改。
- 只修改完成目标所需的文件，保留无关的工作区改动。
- 未经明确要求，禁止提交、推送或改写 Git 历史。提交信息使用 Conventional Commits 前缀：`feat`、`fix`、`refactor`、`docs`、`test`、`build`。
- 行为变化先改权威文件再改实现。实现、Schema、模板和文档冲突时同步修正，禁止只改一侧。
- 只实现当前契约，禁止新增旧版本读取、字段猜测或迁移分支。哪些数据按版本拒绝、哪些例外，见 `docs/TECHNICAL_DESIGN.md` 第 3 节。

## 2. 权威来源

| 范围 | 权威文件 |
| --- | --- |
| 产品入口与命令面 | `README.md` |
| 架构、数据与写入边界、事务、索引、CLI 约定、版本策略 | `docs/TECHNICAL_DESIGN.md` |
| 序列化与机器协议 | `schemas/*.schema.json` |
| personal 内容包设计与编写要求 | `docs/PERSONAL_CONTENT_PACK.md` |
| personal 内容包文件清单与机器策略 | `resources/vault-templates/personal/` 下的 `template.toml`、`content-pack.json` |
| 构建、安装与验收命令 | `Makefile` |

文档不复制版本号、字段枚举等机器值，需要时引用对应 Schema、代码常量或 `content-pack.json`。

## 3. 构建

| 项目 | 要求 |
| --- | --- |
| Go | 1.24+ |
| 目标平台 | 当前机器的 `GOOS/GOARCH`；正式支持 macOS 与 Linux |
| CGO | `CGO_ENABLED=1`，使用 Go 默认 C/C++ 工具链或显式 `CC`/`CXX` |
| 构建标签 | `fts5 sqlite_omit_load_extension` |

构建和测试一律通过 `make` 目标执行。裸跑 `go test ./...` 缺少 CGO 配置与标签，不构成验收。

## 4. 依赖

### 4.1 内部包

下表是生产代码允许的仓库内依赖白名单，`make agents-check` 会解析此表并与实际 import 比对。第一列写包的仓库相对路径，第二列写包名（目录名），没有依赖写“无”；表格单元只能写包名，不加说明文字。新增包或依赖边时，先确认分层合理再改表。

| 包 | 允许依赖 |
| --- | --- |
| `cmd/llm-wiki` | `app` |
| `resources` | 无 |
| `internal/fsutil` | 无 |
| `internal/selfupdate` | 无 |
| `internal/sqlite3simple` | 无 |
| `internal/config` | `fsutil` |
| `internal/document` | `fsutil` |
| `internal/governance` | `config`、`document`、`fsutil` |
| `internal/templates` | `config`、`document`、`fsutil`、`governance`、`resources` |
| `internal/skill` | `document`、`fsutil`、`resources` |
| `internal/vault` | `config`、`document`、`fsutil`、`templates` |
| `internal/inbox` | `config`、`document`、`fsutil`、`vault` |
| `internal/promote` | `config`、`document`、`fsutil`、`governance`、`inbox`、`vault` |
| `internal/index` | `config`、`document`、`fsutil`、`governance`、`sqlite3simple`、`vault` |
| `internal/app` | `config`、`document`、`fsutil`、`governance`、`inbox`、`index`、`promote`、`selfupdate`、`skill`、`templates`、`vault` |

### 4.2 受限第三方包

下表中的第三方包只能被列出的包导入，同样由 `make agents-check` 校验。结合 4.1，SQLite 只出现在 `internal/sqlite3simple` 与 `internal/index`。

| 第三方包 | 允许导入的包 |
| --- | --- |
| `github.com/mattn/go-sqlite3` | `sqlite3simple` |
| `github.com/spf13/cobra` | `app` |

- 禁止引入无必要的第三方依赖。修改 `go.mod` 或 `go.sum` 后执行 `go mod tidy` 与 `make mod-verify`。
- 普通 Vault 操作不得新增外部数据库、常驻服务、解释器或网络依赖。

## 5. Go 编码

- 修改过的 Go 文件执行 `gofmt -w`。
- 可预期的失败返回 `error`，下层用 `%w` 保留错误链。`internal/app` 以外的包禁止 `panic`、写 stdout/stderr 或调用 `os.Exit`；输出、错误码和退出码映射只在 `internal/app`。
- 分支判断使用 `errors.Is/As` 或明确的错误类型，禁止依赖错误文本。
- 时间通过参数或 options 注入；测试使用固定时间。
- 文件列表、warning 和并列结果必须稳定排序。
- Inbox 与 Knowledge 文档的 frontmatter 统一由 `internal/document` 解析和渲染。
- Go 代码禁止硬编码内容包中的 category、type、类型字段、模板名或生命周期值；这些语义只来自 `content-pack.json`。

## 6. 文件写入

- 路径先用 `filepath` 规范化，再用 `internal/fsutil` 校验 root containment；禁止用字符串前缀判断包含关系。
- 拒绝绝对路径逃逸、符号链接组件、多重硬链接、非普通文件和超限输入。
- 单文件写入使用 `fsutil.AtomicWrite` 或 `document.AtomicWrite`；目录替换在同一文件系统 staging 后 rename。
- 写实例前持有独占写锁；批量写入先预检全部输入，任一失败时零写入。
- 私有目录默认 `0700`，受管文件默认 `0600`，不得放宽已有的更严格权限。
- 删除与覆盖只作用于已解析、已校验的具体路径。
- 日志和错误 details 禁止记录正文、密钥、token 或完整查询。

各数据层的唯一写入者、事务状态机和恢复规则见 `docs/TECHNICAL_DESIGN.md`；改变这些行为必须先改设计文档。

## 7. 测试

- 测试使用 `t.TempDir()`，不得写仓库目录或用户目录。
- 修改进程环境或全局状态的测试不得并行。
- 改动必须同时覆盖成功路径、拒绝路径和磁盘状态（零写入、未改动文件）。
- 能自动验证的规则优先补测试或检查命令，不只写文字。

## 8. 变更同步

| 改动 | 必须同步 |
| --- | --- |
| 命令、参数、错误码、退出码、JSON 字段 | `internal/app`、`README.md`、`schemas/response.schema.json`、协议测试、e2e |
| instance 配置 | `internal/config`、`schemas/instance.schema.json`、技术设计、配置测试 |
| frontmatter 或通用治理执行器 | `internal/document`、`internal/governance`、`schemas/frontmatter.schema.json`、`schemas/content-pack.schema.json`、内容包设计、promote/query/index 测试 |
| Promotion 格式 | `internal/promote`、`schemas/promotion.schema.json`、事务与 e2e 测试 |
| 索引 schema、planner、tokenizer | 版本常量、重建判定、召回/排序/漂移测试 |
| personal 内容包 | `template.toml` 清单与版本、`content-pack.json`、init/upgrade/e2e 测试 |
| 嵌入 Skill | Skill 版本、frontmatter、client 目标、安装/更新/卸载测试 |
| 任一协议、内容包或 Skill 版本 | `tests/architecture/contracts_test.go` 中的当前版本 |
| 包结构或依赖边 | 本文第 4 节 |

## 9. 验收

所有代码改动至少执行：

```bash
make test
make vet
git diff --check
```

按风险追加：

| 风险范围 | 追加验收 |
| --- | --- |
| 路径、写入、inbox、promote、事务 | 拒绝路径、零写入、锁冲突与恢复测试；`make test-race` |
| index、query、tokenizer | 召回、稳定排序、漂移与删除重建测试；`make build` |
| 内容包、governance、Schema | `make schema-check`；init/upgrade/e2e 测试 |
| 构建、自升级、安装器、依赖 | `make installer-check`、`make mod-verify`、`make test-race`；`make build` 后用 `make install INSTALL_DIR=<临时目录>` 做 `--version` smoke |
| 本文件或包结构 | `make agents-check` |

`make verify` 一次运行全部静态检查与测试。无法执行的验收必须明确报告。

## 10. 完成条件

1. 实现覆盖用户目标，没有越出授权范围。
2. 测试证明成功路径、拒绝路径和磁盘状态。
3. 代码、版本常量、Schema、模板和权威文档一致。
4. 工作区没有本任务产生的构建物、缓存、日志或临时 Vault；`make clean` 删除构建产物。
5. 已检查 `git status --short` 和完整 diff；提交时还须检查 staged diff。

## 11. 维护本文件

- 只记录跨模块、影响实现决策的工程规范。产品行为、字段枚举、命令帮助和算法细节写在第 2 节的权威文件。
- 不记录任务背景、变更日志或已失效规则；规则失效时直接删除。
- 修改后执行 `make agents-check`，它校验仓库中 `AGENTS.md` 的分布，以及第 4 节两张表与实际 import 一致。
