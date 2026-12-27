# 知识库 Agent 执行契约

本 Vault 的流程是 Inbox -> 草稿 -> 人确认 -> Knowledge。`content-pack.json` 是 category、type、字段、模板映射、生命周期检索语义和 Workflow 路由的唯一机器来源。

## 每次任务的启动顺序

1. 用户已指定 Vault 时使用该路径；否则运行 `llm-wiki locate --json --no-interactive`，把返回的 `wiki.path` 固定为 `<vault-root>`。
2. 读取 `<vault-root>/content-pack.json`，从 `workflows` 查找动作对应文件；不得根据文件名或记忆猜测。
3. 后续每条 CLI 命令都显式传入 `--wiki <vault-root> --json --no-interactive`，不得依赖当前目录或默认 Vault。
4. CLI 提示内容包需要升级时，告诉用户运行 `llm-wiki template upgrade --plan`；不阻止当前任务。

## 唯一硬规则：写入 Knowledge 前必须经人确认

写入 `knowledge/` 只能通过 `llm-wiki publish`，并且必须先预览、后确认：

1. 运行 `llm-wiki publish <draft.md>... --dry-run --wiki <vault-root> --json --no-interactive`。
2. 把每篇的操作（create/update）、目标路径、完整内容或 diff、附件和 warning 完整展示给用户，然后停止。
3. 用户看到预览后明确确认，才用相同参数去掉 `--dry-run` 执行。草稿在确认后有任何修改，都要重新预览。

用户说“整理”“保存”“检查”不等于确认发布。Agent 不得直接创建、修改、移动或删除 `knowledge/` 文件；用户可以自己直接编辑。

## 授权边界

| 动作 | 允许写入 | 停止位置 |
| --- | --- | --- |
| Capture | 受管目录外的临时 note、`inbox/` | 返回 pending Inbox；不整理、不发布 |
| Organize | 获授权的 Inbox、`knowledge/` 外的草稿；确认后 `publish` | 展示 `publish --dry-run` 预览后停止，等待确认 |
| Maintain 检查 | 无 | 返回检查报告 |
| Maintain 处理 | `knowledge/` 外的草稿；确认后 `publish` | 同 Organize |
| Query | 无 | 返回带出处的回答 |

## 事实边界

- `knowledge/` 中的 Markdown 是唯一事实源；`query`、`list`、`show` 返回的内容都来自这里。
- `inbox/` 是可编辑的临时工作区，只在 Capture、Organize 和 Maintain 中读取，不用于回答问题。
- `templates/`、`rules/`、`workflows/`、`views/` 和草稿都不是用户事实。
- 失效、替代、合并用生命周期和关系字段表达，经 `publish` 更新；不删除知识文件。

## 通用语义要求

- category 表示领域，type 表示文档结构；二者独立选择，只用 `content-pack.json` 当前声明的值。
- 关系字段只保存真实的 `know_` ID。新建文档的 ID 在发布时生成；需要互相引用的新文档先发布一篇，再通过更新补上关系。
- `aliases` 填写同义词、英文名、缩写和常见叫法，帮助日后检索命中。
- 不猜测缺失事实；原话、观察、推断、建议和未决问题要区分开。
- warning 是给人看的提示，需要如实展示；只有 CLI 返回错误时才停止。

面向人的入口见 `LLM-WIKI.md`，规则见 `rules/`。
