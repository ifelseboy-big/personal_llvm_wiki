---
name: llm-wiki-add
description: 用户明确要求记住、收集、保存或加入稍后整理的信息时使用，包括要求保存一次查询的回答。
---

1. 运行 `llm-wiki locate --json --no-interactive` 定位 Vault，把返回的 `wiki.path` 固定为 `<vault-root>`。
2. 读取 Vault `AGENTS.md` 与 `content-pack.json`，从 `workflows` 路由并完整执行 Capture Workflow。
3. 完整保存用户明确提供的文本、文件或目录内容，确定简短的初步功能名称。能从输入确认内容时写一句简述；不能可靠判断时省略。简述不得替代原文。
4. 单输入调用 `llm-wiki inbox add <file|-> --title <初步功能名称> --summary <内容简述> --wiki <vault-root> --json --no-interactive`；stdin 必须带 `--name`。目录批量采集用 `--batch-manifest`，同一主题的条目使用相同 title。
5. 不写草稿、不写 `knowledge/`、不运行 `publish`。
6. 返回笔记路径和 `pending` 状态，说明它可继续编辑整理，尚未成为知识。

不得用摘要替换用户输入。用户另行提供初步笔记时可使用 `--note-file`。
