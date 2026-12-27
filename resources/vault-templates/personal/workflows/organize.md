# Organize Workflow

触发：用户要求整理明确的 Inbox ID 或明确授权的 pending 集合。

## 准备草稿

1. 按 `AGENTS.md` 固定 `<vault-root>`，读取 `content-pack.json`、`rules/content.md`、`rules/quality.md` 与 `rules/publish.md`。
2. 用 `inbox list --status pending` 确认范围；对每个目标执行 `inbox show <id>`，阅读正文；有附件时按返回的 `payload_path` 读取。无法读取或理解某种格式时停止并说明，不得仅凭摘要补齐原文事实。
3. 可按授权直接编辑或移动 Inbox 材料。
4. 用 `query`（换两三组关键词）和 `list` 查找相同主题、可合并、冲突或可能被替代的 Knowledge；对候选执行 `show`。
5. 决定新建、更新、拆分或合并。为每篇独立选择 category 和 type，并给出简短理由。
6. 新建草稿执行 `template create <type> --title <title> --output <draft> --set category=<category> --set description=<description> ...`；更新草稿以 `show` 返回的完整 frontmatter 和正文为起点，保留 `id`。
7. 在 `knowledge/` 外补全草稿：
   - frontmatter 的 `inbox_ids` 列出本篇使用的来源 Inbox ID；
   - `aliases` 填写同义词、英文名、缩写和常见叫法；
   - 删除 `llm-wiki:prompt` 注释和未解析变量，关系只写已存在的 `know_` ID，事实不足时保留未决问题。

## 预览与确认

8. 运行 `llm-wiki publish <draft.md>... --dry-run --wiki <vault-root> --json --no-interactive`。
9. 向用户展示每篇的操作、目标路径、完整内容（新建）或 diff（更新）、待复制附件和全部 warning，并说明来源 Inbox 与语义决策。然后停止，等待确认。
10. 用户明确确认后，用相同草稿去掉 `--dry-run` 执行。确认前修改了草稿，必须重新预览。
11. 返回 Knowledge ID、路径、历史版本路径、processed 的 Inbox 和 warning。中途失败时如实报告已写入和未写入的草稿。

warning 不阻止发布，但要让用户看到；用户要求修正时改草稿后重新预览。
