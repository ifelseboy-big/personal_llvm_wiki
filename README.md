# llm-wiki

`llm-wiki` 是本地优先的个人知识库工具：AI 负责整理，人负责确认。它只追求两件事：资料保存好；AI 读得懂、找得到。CLI 不调用模型，只负责安全写入、检索和格式提示。

```text
用户输入 -> Add Skill -> inbox/ -> AI 整理成草稿 -> publish --dry-run 预览
         -> 人确认 -> publish -> knowledge/ -> 自动刷新的 SQLite 索引
```

唯一的硬规则：进入 `knowledge/` 的内容必须经过人确认。`knowledge/` 中的 Markdown 是唯一事实源，人可以直接编辑；`inbox/` 是可清理的临时工作区，不进入查询。内容包规则只产生 warning，不阻止读写。Obsidian 是可选的查看工具，不是运行依赖。

category、type、类型字段、模板和 Agent Workflow 全部来自 Vault 的 `content-pack.json`。新增或修改这些内容不需要改 Go。内置 `personal` 内容包提供四个正交领域（需求开发、个人学习、配置信息、业务知识）和六种文档用途；该 JSON 是当前值域的唯一机器权威来源。

## 一键安装与升级

公开仓库无需 GitHub 登录。macOS 或 Linux 直接执行：

```bash
curl --proto '=https' --tlsv1.2 -fsSL \
  https://raw.githubusercontent.com/ifelseboy-big/personal_llvm_wiki/main/install.sh | sh
```

首次执行安装最新正式版本。以后升级只需：

```bash
llm-wiki update
```

安装器只从本项目公开 GitHub Release 下载源码，在本机使用正式 CGO 与 FTS5 参数构建，版本自检通过后才原子替换 `~/.local/bin/llm-wiki`。`llm-wiki update` 下载同一个公开安装器并更新当前 CLI 所在位置。下载、构建或校验失败时保留原有版本，默认也拒绝隐式降级；安装与升级都不修改已有 Vault，不使用 `sudo`，也不改 shell 配置。

`llm-wiki update --json` 返回 `action`、`path`、`previous_version`、`current_version` 和 `dry_run`。稳定失败码为 `UPDATE_UNSUPPORTED`、可重试的 `UPDATE_DOWNLOAD_FAILED` 与 `UPDATE_FAILED`；`--dry-run` 只确认更新目标，不联网、不写文件。

安装器会检查 `curl`、Go 1.24+、C/C++ 编译器和 `tar`，缺少依赖时直接给出错误。自定义安装目录：

```bash
curl --proto '=https' --tlsv1.2 -fsSL \
  https://raw.githubusercontent.com/ifelseboy-big/personal_llvm_wiki/main/install.sh \
  | sh -s -- --install-dir "$HOME/.local/bin"
```

需要固定正式 Release 时追加 `--version MAJOR.MINOR.PATCH`。

安装目录不在 `PATH` 时，安装器会明确提示。可直接用完整路径验证：

```bash
~/.local/bin/llm-wiki --version
```

首次创建个人 Vault，并为所用 AI 客户端安装 Skill：

```bash
~/.local/bin/llm-wiki init "$HOME/Documents/llm-wiki" \
  --name personal --template personal --register --default \
  --install-skill --skill-client codex --yes --json --no-interactive
```

Claude Code 用户将 `codex` 改为 `claude-code`。

初始化只用于全新目录；升级 CLI 不需要也不得重新初始化已有 Vault。内容包版本变化时，使用 `template upgrade` 的显式三方比较流程，不做隐式迁移。

## 开发者源码构建

- Go 1.24+
- 当前平台可用的 C/C++ 编译器
- CGO 与内嵌 SQLite FTS5/simple tokenizer

```bash
git clone https://github.com/ifelseboy-big/personal_llvm_wiki.git
cd personal_llvm_wiki
make build
make install
llm-wiki --version
```

`make build` 在当前机器生成 `./llm-wiki`；`make install` 将已构建文件复制到 `~/.local/bin/llm-wiki`。自定义安装目录可执行 `make install INSTALL_DIR=/path/to/bin`。`~/.local/bin` 需在 `PATH` 中。

构建工具链可覆盖：`make build CC=gcc CXX=g++`。项目不提供预构建二进制或交叉编译发布；一键安装器同样在目标机器从正式 Release 源码构建。运行时不需要系统 SQLite、Homebrew、Node、Python、MCP、后台服务或网络服务。

开发验收使用：

```bash
make test
make vet
```

## 命令

```text
init, locate, status, doctor, update
inbox add|list|show|clean
publish
query, show, list
index status|update|rebuild
template list|show|create|upgrade
skill status|install|update|uninstall
```

所有命令支持 `--wiki`、`--json`、`--no-interactive` 和 `--dry-run`。JSON stdout 只输出一个符合当前响应 Schema 的对象，diagnostic 写 stderr。

## 初始化与采集

```bash
llm-wiki init ~/wiki --name personal --no-interactive
llm-wiki inbox add ./article.pdf --title "登录功能资料" --summary "登录方案的原始资料" --wiki ~/wiki
printf '%s' '原始输入' | llm-wiki inbox add - --name note.txt --title "登录功能想法" --wiki ~/wiki
llm-wiki inbox list --status pending --wiki ~/wiki --json --no-interactive
llm-wiki inbox show <inbox-id> --wiki ~/wiki --json --no-interactive
```

Inbox 是可编辑的临时工作区。每次添加新主题创建 `inbox/YYYY-MM-DD-初步功能名称/`，例如 `inbox/2026-08-26-登录功能/`；功能名来自 `--title`，未提供时取正文一级标题或原文件名。同名主题目录追加 ` (2)`、` (3)`，不覆盖现有内容。一个 batch manifest 中相同 title 的输入共用主题目录，不同 title 分开。主题根部的 `index.md` 写入本次内容简述，并链接到笔记和附件；可用单输入 `--summary` 或 batch 每项 `summary` 提供不超过 500 字的简述，缺省时按标题和文件名生成概览。索引是可编辑的采集快照，不作为登记笔记扫描。ID 只保存在笔记 frontmatter，后续改名、在 Inbox 内移动不会改变身份。

文本和 Markdown 默认直接成为 `docs/<原文件名>.md` 的笔记正文，无须先写摘要。PDF 等二进制材料复制到同一主题的 `attachments/`，由笔记的 `payload` 引用；没有附件就不创建该目录。显式 `--note-file` 可额外提供初步整理并保留输入附件。`payload` 相对笔记所在目录，例如 `../attachments/article.pdf`；移动笔记或附件后需同步修改引用，路径规范化后必须仍在 Inbox 内。`attachments/` 和已有条目中的 `payload/` 专门保存原始材料，不扫描为登记笔记。

正文、标题、用户属性和附件可以直接编辑；无需维护正文或附件哈希。ID 与 pending/processed 状态属于系统元数据。直接放入的未登记材料不会被当成受管笔记或事实，使用 `inbox add` 登记后再参与发布。目录批量采集使用 `--batch-manifest`，每项 `note_file` 可省略；任何输入预检失败时零写入。

已有 `inbox/YYYY/MM/<id>/item.md` 与 `payload/` 可直接继续整理发布，不必迁移、改名或重新导入。旧笔记中的 `schema_version`、`content_hash`、`payload_hash`、`payload_bytes` 等字段原样保留，不参与任何判断。

`inbox show` 返回笔记 `path`、当前 `payload_path`、元数据和正文，读取不写回文件。自包含笔记的 `payload_path` 就是笔记本身。

初始化出的 Vault 包含 Capture、Organize、Maintain、Query 四个 Workflow。Agent 根据 `content-pack.json.workflows` 路由；写入 `knowledge/` 只能通过经人确认的 `publish`。

## 内容包与草稿

```bash
llm-wiki template list --wiki ~/wiki --json --no-interactive
llm-wiki template create plan --title "导出审计记录" --output ./draft.md \
  --set category=development --set description='允许审计员导出可验证记录' --wiki ~/wiki
```

category 表示知识领域，type 表示正文结构和主要用途，两者不能互相代替。内容包的公共字段、类型字段、条件必填和关系规则由 CLI 评估为 warning，出现在 `publish --dry-run` 和 `doctor` 中；生命周期字段决定默认检索是否包含该知识。未知扩展属性在草稿、发布、索引、query/show/list 中往返保留。

选择模板时按用途判断：要做什么及为什么这样做用方案说明，怎么执行用操作指南，解释主题或记录学习所得用知识笔记；设置、生效规则和事后总结分别使用配置说明、规则说明和复盘总结。一个主题中的需求、做法与选择理由可以放在同一篇文档，不必先拆成多种类型。准确类型名与字段读取 `content-pack.json.types`，不要根据旧名称猜测。

需要额外的 Inbox 初步笔记时可用 `template create capture --kind inbox`；Knowledge 的 `note` 用于形成可发布的知识正文，两者不共用模板名。

配置类草稿禁止包含密码、Token、私钥、cookie、恢复码等秘密，只记录非敏感配置、影响、验证和安全引用位置。

## 发布

草稿是 `knowledge/` 外的 Markdown 文件。没有 `id` 的草稿新建一篇知识；带已有知识 `id` 的草稿更新该文件。`inbox_ids` 声明来源 Inbox：

```markdown
---
type: plan
category: development
title: 导出审计记录
description: 允许审计员导出可验证记录
inbox_ids: [inbox_01arz3ndektsv4rrffq69g5fav]
---
# 导出审计记录
...
```

```bash
llm-wiki publish ./draft.md --dry-run --wiki ~/wiki --json --no-interactive
llm-wiki publish ./draft.md --wiki ~/wiki --json --no-interactive
```

`--dry-run` 返回每篇草稿的 `operation`（create/update）、目标 `path`、新建的完整 `content` 或更新的 `diff`、待复制的 `attachments` 与 warnings，不写任何文件。AI 必须把预览完整展示给人，人明确确认后再去掉 `--dry-run` 执行；新建预览中的 ID 只用于展示，真实发布时重新生成。

真实发布持有写锁，先预检全部草稿，任一草稿无效（`PUBLISH_DRAFT_INVALID`）时零写入。随后逐篇写入：来源 Inbox 的原始附件复制到相邻的 `<slug>--<knowledge-id>.assets/<inbox-id>/` 并写入 `attachments`；更新前把当前文件保存到 `.llm-wiki/history/<knowledge-id>/<UTC 时间戳>.md`；最后原子写入知识文件，并把来源 Inbox 标记为 processed。中途失败返回 `PUBLISH_FAILED`，details 列出已写入的草稿；已写入的更新留有历史版本，可安全重试。发布后自动增量更新索引，索引失败只产生 warning。

改名、移动、删除知识由人直接操作；人直接编辑的知识下次查询时自动进入索引。

## 查询与清理

```bash
llm-wiki query "问题" --wiki ~/wiki --json --no-interactive
llm-wiki list --wiki ~/wiki --json --no-interactive
llm-wiki show <knowledge-id> --wiki ~/wiki --json --no-interactive
llm-wiki inbox clean <inbox-id> --dry-run --wiki ~/wiki --json --no-interactive
llm-wiki inbox clean <inbox-id> --yes --wiki ~/wiki --no-interactive
```

`inbox clean <id> --yes` 可删除明确选定的 pending 或 processed 笔记；`--processed` 只批量选择 processed。清理不递归删除目录或附件，避免误删共享材料。附件可在确认用途后单独手工删除。

`query` 与 `list` 读取前自动发现新增、修改或删除的 Knowledge 并增量更新索引，无需手动 `index update`；无法解析的文件跳过并给出 warning。Query 先严格匹配，结果不足时放宽为中文两字词与英文单词匹配，默认排除失效知识。`list` 返回全部知识的标题、类型、别名、标签和内容包属性（如描述、分类），供 AI 浏览目录；`show` 直接读取 Markdown。三者都不读取 Inbox；清理 Inbox 不影响 Knowledge 与检索。

## Skill

```bash
llm-wiki skill status
llm-wiki skill install codex --yes
llm-wiki skill install claude-code --yes
llm-wiki skill update codex --yes
llm-wiki skill update claude-code --yes
```

Codex 的个人目录为 `~/.agents/skills`，Claude Code 按官方 Agent Skills 契约安装到 `~/.claude/skills`。两者都只安装 `llm-wiki-add` 与 `llm-wiki-query`；Claude Code 安装不包含 Codex 专属的 `agents/openai.yaml`。二次整理、发布和维护由 Vault 内容包中的 Workflow 与 `AGENTS.md` 约束，不安装额外 Skill。Add 和 Query Skill 也从内容包路由对应 Workflow。

## 安全边界

- instance 配置与 content pack 只接受当前 Schema 版本，不匹配直接拒绝，不做迁移。Knowledge 与 Inbox 的 frontmatter 不带版本，按字段读取，未知字段原样保留。
- 所有批量写入先全量预检；受管路径拒绝逃逸、symlink、hardlink、非普通文件和超限输入。
- `--dry-run` 不创建目录、锁、索引、注册、Skill 文件或自升级临时文件，也不发起升级网络请求。
- 私有目录默认 `0700`，受管文件默认 `0600`。
- 被覆盖的知识保存在 `.llm-wiki/history/`；SQLite 索引只保存可从 Markdown 重建的内容，不覆盖 Markdown。

架构与发布细节见 [docs/TECHNICAL_DESIGN.md](docs/TECHNICAL_DESIGN.md)，内置 personal 内容包的设计与编写要求见 [docs/PERSONAL_CONTENT_PACK.md](docs/PERSONAL_CONTENT_PACK.md)，仓库工程规范见 [AGENTS.md](AGENTS.md)。
