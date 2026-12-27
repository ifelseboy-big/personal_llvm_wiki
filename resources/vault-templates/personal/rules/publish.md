# 发布规则

`publish` 是写入 `knowledge/` 的唯一方式，必须先预览、经人确认后执行。

## 草稿格式

草稿是 `knowledge/` 外的 Markdown 文件，frontmatter 至少包含 `title` 和 `type`：

```markdown
---
type: note
title: 标题
category: learning
description: 一句话说明
lifecycle: current
aliases: [同义词, English Name, 缩写]
tags: []
inbox_ids: [inbox_...]
---

# 标题

正文……
```

- 没有 `id` 的草稿新建一篇知识，ID 与路径在发布时生成；预览中的 ID 仅供展示。
- 带 `id` 的草稿更新该篇知识：以 `show` 返回的完整内容为起点修改，发布结果就是草稿内容。路径不变，旧版本保存到 `.llm-wiki/history/`。
- `inbox_ids` 声明来源。新增来源的原始附件复制到文档旁的 `<文件名>.assets/<inbox-id>/`，并在发布后把该 Inbox 标记为 processed。
- `published_at`、`updated_at`、`attachments` 由 CLI 维护，草稿中写的值会被忽略或覆盖。

## 预览与确认

```bash
llm-wiki publish a.md b.md --dry-run --wiki <vault-root> --json --no-interactive
```

预览返回每篇的 `operation`、`path`、`content`（新建）或 `diff`（更新）、`attachments` 和 `warnings`。向用户完整展示后停止；用户明确确认后去掉 `--dry-run` 执行相同命令。

## 错误与 warning

- 错误（不写入任何文件）：frontmatter 无法解析、缺少 title 或 type、type 不是小写目录名、`id` 不存在或重复、来源 Inbox 不存在、草稿位于 `knowledge/` 内。
- warning（不阻止发布）：分类或类型未声明、字段不符合内容包、标题与 H1 不一致、残留模板提示、脚注不完整、关系目标不存在或缺少反向关系。

多篇草稿逐篇写入，不做跨文件事务。中途失败时响应会列出已写入的条目；更新留有历史版本，可以安全重试。改名、移动和删除知识由用户直接操作。
