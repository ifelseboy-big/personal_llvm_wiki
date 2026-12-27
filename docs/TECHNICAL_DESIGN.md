# llm-wiki 技术设计

## 1. 目标与边界

llm-wiki 是本地优先的个人知识库工具：AI 负责整理，人负责确认。它只追求两件事：资料保存好；AI 读得懂、找得到。CLI 不调用模型，只负责安全写入、检索和格式提示。

唯一的硬规则：**进入 `knowledge/` 的内容必须经过人确认**。AI 先用 `publish --dry-run` 生成预览，人明确确认后才执行 `publish`。人可以直接编辑 `knowledge/` 中的文件，人的编辑本身视为已审核。除此之外，格式、字段和关系规则只产生 warning，不阻止读写。

| 层 | 属性 | 写入方式 |
| --- | --- | --- |
| `inbox/` | 临时材料，先保存再整理 | `inbox add/clean`，或人与获授权 Agent 直接编辑 |
| `knowledge/` | 已确认的知识，唯一事实源 | 经人确认的 `publish`；人可直接编辑 |
| `.llm-wiki/history/` | knowledge 被覆盖前的旧版本 | `publish` |
| `.llm-wiki/index.sqlite` | 可删除重建的检索索引 | `internal/index`；读取时发现过期自动刷新 |
| 内容包受管文件 | 分类、类型、模板、规则与 Workflow | `template` 安装与升级 |

Knowledge 必须自包含：引用的附件随文档复制，清理 Inbox 不影响已发布内容。Obsidian 等编辑器只是可选的查看和编辑工具，不是运行依赖。

CLI 无法验证调用者是不是人。人工确认由 Vault 的 Workflow 和 Skill 约束 AI 执行；AI 客户端自身的命令权限确认是第二层保障。

## 2. 分层与包边界

1. Core：安全写入、Inbox、发布、检索索引和内容包规则评估。
2. Vault 内容包：分类、类型、字段规则、模板、Agent 路由与 Workflow。
3. Skills：Codex 与 Claude Code 的 Add/Query 入口，路由到 Vault Workflow 并调用 CLI。

包依赖白名单与第三方依赖归属见仓库根 `AGENTS.md` 第 4 节，由架构测试强制。要点：只有 `internal/index` 与 `internal/sqlite3simple` 依赖 SQLite；业务包不依赖 `internal/app`；错误码、退出码、Cobra 和 stdout/stderr 映射只在 app 层。

Go Core 不得出现内容包中的 category、type、模板名、类型字段或状态值枚举；这些语义只来自 `content-pack.json`。

## 3. 格式与版本

- `llm-wiki.toml` 实例配置与用户注册表由 CLI 独占生成；schema_version 不匹配时明确报错，不做迁移。
- CLI 响应 JSON 与 Inbox batch manifest 带 schema_version，供 AI 稳定解析。
- 内容包版本与实例记录不一致时只提示运行 `template upgrade`，不阻止任何命令。
- Knowledge 与 Inbox 的 frontmatter 不带格式版本，也不保存内容哈希；按字段读取，未知字段原样保留。

各协议的当前版本只由对应 Schema 与代码常量定义，文档不复制数值。

## 4. Vault 布局与内容包

```text
<vault>/
  llm-wiki.toml
  content-pack.json
  AGENTS.md
  LLM-WIKI.md
  workflows/
  templates/
  rules/
  views/
  inbox/
    YYYY-MM-DD-初步功能名称/
      index.md
      docs/<original-stem>.md
      attachments/<original>                                      # 仅在需要时
  knowledge/
    <type>/<slug>--<knowledge-id>.md
    <type>/<slug>--<knowledge-id>.assets/<inbox-id>/<original>   # 仅在需要时
  .llm-wiki/
    history/<knowledge-id>/<timestamp>.md
    locks/
    template-state.json
    template-base/<version>/
    index.sqlite
```

`llm-wiki.toml` 的 `template.name`、`template.version`、`template.content_pack` 记录已安装的内容包。内嵌 `template.toml` 声明包版本、机器策略文件和全部受管文件；Core 不根据包名选择行为。

`content-pack.json` 遵守 `schemas/content-pack.schema.json`，声明：

- `categories` 领域与 `types` 文档结构，两者正交；
- 公共字段与类型字段规则：`string`、`string_list`、`enum`、`date`、`boolean`、`integer`，以及单字段等值条件 `required_when`；
- `relations` 稳定 ID 关系字段与可选 reciprocal；
- `lifecycle` 失效、争议与有效期字段，供检索过滤；
- `quality` 写作检查项；
- `workflows` 路由与 type 到模板的映射。

加载内容包时校验 JSON 结构、路径安全和交叉引用。这是 CLI 能够工作的前提，失败时报错。Markdown 规则只解释如何使用该文件，不复制分类、类型或字段枚举。

## 5. Inbox

### 5.1 数据模型

Inbox 是可变工作区，不是事实。新增主题目录按 `YYYY-MM-DD-初步功能名称` 命名；日期来自采集时间，名称优先使用显式 title、正文一级标题、原文件名。批量采集中相同 title 的输入共用目录，不同 title 分开；再次添加同名主题或文档重名时追加人可读序号。主题根部生成普通 Markdown `index.md`，记录本次添加的简述及文档、附件链接；索引不含受管 ID，不作为登记笔记扫描。登记笔记放在主题目录的 `docs/`，附件按需放在并列的 `attachments/`。预览与实际写入复用相同目标解析，不覆盖已有文件。读取不要求固定目录或文件名，创建后的改名与 Inbox 内移动不影响身份。

笔记 frontmatter 保存稳定 `inbox_` ID、title、source、captured_at、media_type、original_name、可选 payload 与 pending/processed 状态；processed 另含 processed_at 与关联 Knowledge ID。用户属性往返保留。旧笔记中的 schema_version、正文与附件哈希等字段原样保留，不参与任何判断。

文本输入默认完整保存为规范化 Markdown 正文，原文中的 frontmatter 也作为输入内容保留；显式 note_file 的用户 frontmatter 属性并入笔记。二进制输入或显式提供 note 的输入按原始字节复制到所属主题的 `attachments/`，没有附件时不创建该目录。payload 相对笔记所在目录，可使用 `..` 指向同级附件目录，但规范化后必须位于 Inbox 内；相对位置变化时须更新引用。各级 attachments 与 payload 目录只保存原始材料，不作为笔记扫描。已有 `YYYY/MM/<id>/item.md` 与 `payload/` 使用相同解析逻辑。

用户与获授权 Agent 可直接编辑正文、标题、用户属性和附件，改名、移动或删除材料。稳定 ID 与 pending/processed 状态由 CLI 生成。未登记的普通文件可留在 Inbox；使用 add 登记后才能作为发布来源，不从路径或内容猜测身份。

### 5.2 Add

单文件或 stdin Add 在首次持久化前读取并预检全部输入与输出路径，写入时持有实例独占锁。stdin 只允许显式 `-`，且必须提供 name。简述可由 `--summary` 提供；缺省时索引按标题和文件名生成概览，不替代完整原始输入。note_file 可选。

目录批量输入通过 batch manifest，每项 input 可带可选 note、summary 和元数据。全部输入先校验重复、类型、大小、敏感文件、symlink/hardlink，再在同一文件系统暂存完整文件。逐文件以不可覆盖的安装操作提交；任一失败回滚本次新增文件与空目录，不删相邻文件。同一批次按 title 归入主题目录，每个主题只生成一份索引。

dry-run 复用相同规划和校验，但不创建锁或目录。

### 5.3 List、Show 与 Clean

List 根据 frontmatter 中的 ID 识别登记笔记，允许 Inbox 内除附件目录外的任意位置；重复 ID 报错。普通未登记文件不构成损坏。Show 返回笔记正文、元数据与附件的安全路径，不写回文件。

Clean 接受明确 ID 或 `--processed`。明确 ID 可选 pending/processed，批量选择仅取 processed；先完成全部笔记的路径、文件类型与重复 ID 预检。真实删除要求 `--yes`。不删除父目录，也不删除可能共享的附件。批量 Clean 先把选定笔记 rename 到同文件系统的临时目录，中途失败按相反顺序移回，全部成功后删除临时目录。它不写 Knowledge 或索引。

## 6. Knowledge

### 6.1 文件格式

Knowledge 是带 YAML frontmatter 的 Markdown。CLI 生成并维护的字段只有：

- `id`：`know_` 开头的稳定 ID，创建时生成；
- `published_at`、`updated_at`；
- `inbox_ids`：可选，来源 Inbox ID 列表；
- `attachments`：可选，随文档复制的附件相对路径列表。

`title` 与 `type` 必填；`category`、`description`、`aliases`、`tags`、生命周期与关系字段由内容包声明；其他用户属性原样保留。

### 6.2 规则评估

内容包规则由 `internal/governance` 统一评估为 warning：未知 category 或 type、字段类型或枚举不符、条件必填缺失、标题与首个 H1 不一致、残留模板变量或 `llm-wiki:prompt` 提示、脚注不完整、关系目标不存在或 reciprocal 不对称。warning 出现在 `publish --dry-run` 预览和 `doctor` 中，由人决定是否修改。

只有会让文件无法读取或无法引用的情况才是错误：frontmatter 无法解析、缺少 `title` 或 `type`、`type` 不是安全的目录名、ID 格式错误、ID 重复。

### 6.3 关系与生命周期

关系只用稳定 Knowledge ID，路径、标题和 wikilink 不参与。生命周期按内容包声明计算失效、争议、未生效、已过期和复核到期；默认检索排除失效、未生效与已过期的知识，`--include-inactive` 查看全部。Core 不认识具体状态值。

### 6.4 附件

草稿通过 `inbox_ids` 声明来源。发布时，来源 Inbox 引用的原始附件复制到文档相邻的 `<slug>--<id>.assets/<inbox-id>/`，相对路径写入 `attachments`。同一 Inbox 被多篇文档引用时各自保存副本。清理 Inbox 不影响这些副本。

## 7. 发布

```text
llm-wiki publish <draft.md>... [--dry-run]
```

草稿是 `knowledge/` 外的 Markdown 文件。没有 `id` 的草稿新建一篇知识；`id` 指向已有知识时更新该文件。

### 7.1 预览与确认

`--dry-run` 返回每篇草稿的操作类型（create/update）、目标路径、完整内容（create）或与当前文件的 diff（update）、待复制的附件和 warning，不写任何文件。AI 把预览完整展示给人；人明确确认后，AI 用相同参数去掉 `--dry-run` 执行。预览与执行复用同一套目标解析逻辑；新建预览中的 ID 只用于展示，真实发布时重新生成，路径中的 slug 与目录不变。

### 7.2 写入

真实执行在实例独占写锁内进行：

1. 预检全部草稿：frontmatter 可解析、必填字段齐全、目标路径安全、更新目标存在、来源 Inbox 与附件可读。任一失败则零写入。
2. 逐篇写入：先复制附件；更新时把当前文件复制到 `.llm-wiki/history/<id>/<UTC 时间戳>.md`（同一秒重复时追加序号）；再原子写入知识文件。新建时生成 ID 与路径，更新时路径保持不变。
3. 把来源 Inbox 标记为 processed 并记录 Knowledge ID。
4. 增量更新索引；索引失败只产生 warning，不回滚已写入的知识。

多篇草稿逐个原子写入，不做跨文件事务。中途失败时，响应列出已写入和未写入的草稿；更新会留下历史版本，可以安全重试。

改名、移动、删除知识由人直接操作。AI 让知识失效时，通过发布更新生命周期字段，不删除文件。

## 8. 检索与索引

索引只包含 Knowledge 的文档、chunk、FTS 全文索引与完整元数据，可随时删除重建，不保存无法从 Markdown 恢复的数据，也不包含 Inbox。

`query` 与 `list` 读取前按路径、大小和修改时间比较 Knowledge 文件与索引记录，发现新增、修改或删除时自动增量更新索引；无法解析或 ID 重复的文件跳过并返回 warning，不影响其他文档。拿不到写锁时使用现有索引并返回 warning。索引 schema、分词器、查询规划或内容包变化时自动完整重建。`index rebuild` 在临时数据库完整构建后原子替换。

Query 流程：

1. 规范化问题，去掉问句词；
2. 严格匹配：FTS5 加 simple 中文分词，按标题、属性、小标题、正文加权排序；
3. 结果不足时放宽为中文两字词与英文单词的任意匹配；
4. 按生命周期过滤；
5. 返回命中片段、行号与元数据。

`show` 直接读取 Markdown，返回全文、元数据与生命周期判断。`list` 返回全部有效知识的 ID、标题、类型、路径、别名、标签、更新时间，以及内容包声明的属性（如描述、分类），作为 AI 的目录入口；`--include-inactive` 包含失效知识。

## 9. CLI、模板与 Workflow

```text
init, locate, status, doctor, update
inbox add|list|show|clean
publish
query, show, list
index status|update|rebuild
template list|show|create|upgrade
skill status|install|update|uninstall
```

JSON stdout 恰好一个对象；warnings 与 affected_files 永远是数组。诊断写 stderr。JSON 模式自动关闭颜色与交互。`--no-interactive` 不等待任何输入；只有显式 `inbox add -` 读取 stdin。dry-run 不写文件，不创建 Vault、锁、索引、注册或 Skill 文件；预览与真实执行复用同一目标解析逻辑。

`doctor` 报告配置、内容包、Inbox 与 Knowledge 的错误和 warning，以及索引状态；只有第 6.2 节列出的错误使其不健康。

`update` 是独立的 CLI 自升级用例，不解析或写入 Vault。它定位并解析当前真实可执行文件，限定 macOS/Linux 与 `llm-wiki` 文件名，通过受限 HTTPS 请求下载公开 `main` 的 `install.sh`，限制响应大小并校验 shell 入口和 NUL，然后在 `0700` 临时目录执行。安装器失败时现有二进制保持不变；成功后再次执行目标二进制并校验语义版本。JSON 返回 `check|current|updated`、前后版本、规范路径和 dry-run；dry-run 不访问网络或创建临时文件。

内容模板只从已安装内容包的 `templates/` 目录或所选内嵌包的 manifest 发现，不直接引用 personal 路径。模板安装与升级只管理 manifest 声明的文件，不写 Inbox 或 Knowledge。

Vault 包含 Capture（保存）、Organize（整理并发布）、Maintain（检查与修正）、Query（查询）四个 Workflow。Organize 与 Maintain 写入 Knowledge 时都必须先预览、取得人的确认，再发布。Add/Query Skill 读取对应 Workflow，把 CLI 当作安全底座。

Skill client 名固定为 `codex` 与 `claude-code`。Codex 个人目标是 `~/.agents/skills`，并包含 `agents/openai.yaml`；Claude Code 个人目标按 Agent Skills 契约使用 `~/.claude/skills`，只安装跨客户端 Skill 文件。每个 client 在自己的目标内维护独立 manifest、锁、所有权哈希、冲突保护和安装/更新/卸载生命周期。`init --install-skill --skill-client <client>` 只安装显式选择的一个 client。

## 10. 平台、安全与隐私

项目通过 Public GitHub 仓库的正式 Release 源码匿名分发，不提供预构建二进制。一键安装器通过公开 HTTPS 解析最新版本或接受显式 `MAJOR.MINOR.PATCH`，下载标签归档，拒绝危险归档路径、链接、隐式降级和非本项目 Go module，并在临时目录构建。它使用 Go 1.24+、CGO、`fts5 sqlite_omit_load_extension` 与固定 simple tokenizer；新二进制通过版本自检后，才在安装目录内原子替换旧版本。安装失败不得破坏现有 CLI，也不得读取、修改或迁移 Vault。

安装器不提升权限、不修改 shell 配置，默认目标是 `~/.local/bin/llm-wiki`。普通 Vault 运行时不依赖外部 SQLite、解释器、MCP、常驻服务或网络服务；只有显式 `update` 需要公开 HTTPS、POSIX shell 以及源码构建工具链。

- 所有写入目标通过 filepath 规范化、root containment 和逐组件 symlink 检查；不使用字符串前缀判断包含关系。
- 受管文件拒绝多重 hardlink、非普通文件和大小超限。
- CLI 写操作在首次持久化前完成全量预检并持有独占锁；单文件写入一律原子替换。
- 私有目录默认 0700，受管文件默认 0600，保留更严格的权限。
- 错误和日志不记录正文、查询全文、token 或密钥；SQLite 只保存可从 Knowledge 重建的内容。
- 删除只作用于已经解析并验证的具体 Inbox 笔记文件，禁止递归删除其父目录或附件。
