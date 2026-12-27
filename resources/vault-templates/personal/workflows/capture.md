# Capture / Add Workflow

触发：用户明确要求记住、保存、收集或稍后整理内容，包括要求保存一次查询的回答。

1. 按 `AGENTS.md` 定位并固定 `<vault-root>`，读取 `rules/inbox.md`。
2. 为输入确定简短的初步功能名称，使用 `--title`；能从输入确认内容时提供一句 `--summary`，否则省略。简述不替代原文，不要求完成整理。
3. 文件输入执行：
   `llm-wiki inbox add <file> --title <初步功能名称> --summary <内容简述> --wiki <vault-root> --json --no-interactive`
4. 文本通过 stdin 输入时必须提供名称：
   `llm-wiki inbox add - --name <name> --title <初步功能名称> --summary <内容简述> --source <source> --wiki <vault-root> --json --no-interactive`
5. 用户另行提供初步笔记时可加 `--note-file <note>`；不得用摘要替换用户输入。多文件或目录输入先生成 batch manifest，同一主题的条目使用相同 title，每项可带 `summary`，再执行 `inbox add --batch-manifest <manifest.json>`。

```json
{
  "schema_version": 1,
  "items": [
    { "input": "source/file.pdf", "title": "登录功能资料", "summary": "登录方案的原始资料", "source": "用户提供" }
  ]
}
```

相对路径以 batch manifest 所在目录为基准，`note_file` 可省略。CLI 拒绝敏感文件时停止并报告，不得自动添加 `--allow-sensitive`。

保存查询回答时，把回答正文连同引用的 Knowledge ID 作为 stdin 文本保存，`--source` 写明来自查询；只在用户明确要求时保存。

成功后核对 JSON 中的 Inbox ID、`item_path`、`payload_path` 和 `pending` 状态。Capture 不选择 category/type、不写草稿、不发布。保存授权不等于整理或发布授权。
