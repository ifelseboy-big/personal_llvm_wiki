---
title: LLM Wiki 使用入口
aliases:
  - 知识库首页
tags:
  - llm-wiki
---

# LLM Wiki 使用入口

日常只需要两件事：让 Agent 保存资料（Add），向 Agent 提问（Query）。Agent 负责整理，你负责确认；CLI 负责安全写入和检索。

## 首次使用

```bash
llm-wiki status --wiki <vault-root> --json --no-interactive
llm-wiki doctor --wiki <vault-root> --json --no-interactive
```

doctor 为 healthy 即可使用。warning 只是提示，不影响读写。

## Add：先保存

告诉 Agent“记住/保存/收集这段内容”。资料会保存为可编辑的 pending Inbox，不会自动整理或发布。

```bash
llm-wiki inbox add ./article.pdf --title "登录功能资料" --wiki <vault-root> --json --no-interactive
llm-wiki inbox list --status pending --wiki <vault-root> --json --no-interactive
```

每次添加生成 `inbox/YYYY-MM-DD-初步功能名称/`：根部 `index.md` 记录简述和文件链接，笔记在 `docs/`，原始附件按需放在 `attachments/`。Inbox 可以随意编辑、改名、移动或删除。

## 整理与发布

让 Agent 整理指定 Inbox。它会阅读原文、查重、选择 category 和 type，在 `knowledge/` 外写好草稿，然后给你看预览：

```bash
llm-wiki publish draft.md --dry-run --wiki <vault-root> --json --no-interactive
```

预览列出每篇是新建还是更新、目标路径、完整内容或 diff、要复制的附件和 warning。你确认后 Agent 才会正式发布。更新时旧版本会保存到 `.llm-wiki/history/`，来源 Inbox 会标记为 processed，引用的附件复制到文档旁边的 `.assets/`，之后清理 Inbox 不会影响已发布内容。

按用途选择文档：方案说明、操作指南、知识笔记、配置说明、规则说明、复盘总结。具体类型名和字段以 `content-pack.json` 为准。

你也可以直接编辑 `knowledge/` 中的文件，改动会在下次查询时自动进入索引。

## Query：只回答已发布的知识

```bash
llm-wiki query "问题" --wiki <vault-root> --json --no-interactive
llm-wiki list --wiki <vault-root> --json --no-interactive
llm-wiki show <knowledge-id> --wiki <vault-root> --json --no-interactive
```

Agent 会换几组关键词检索，必要时浏览 `list` 目录，再用 `show` 读全文回答。知识库没有相关内容时会直接说明，不拿 Inbox 或常识冒充知识库结论。觉得回答有价值时，可以让 Agent 把它保存到 Inbox，之后再整理发布。

## 维护

“检查知识库”是只读操作；“处理这些问题”才会生成草稿，并同样经过预览和确认。失效、替代和合并通过生命周期与关系字段表达，不删除历史文件。

## 目录

| 目录 | 用途 |
| --- | --- |
| `inbox/` | 原始资料与初步整理，临时 |
| `knowledge/` | 经你确认的知识，唯一事实源 |
| `.llm-wiki/history/` | 被发布覆盖前的旧版本 |
| `.llm-wiki/index.sqlite` | 检索索引，可随时删除重建 |
| `content-pack.json`、`rules/`、`templates/`、`workflows/` | 分类、模板与 Agent 规则 |

Obsidian 等编辑器只是可选的查看工具，不是运行依赖。
