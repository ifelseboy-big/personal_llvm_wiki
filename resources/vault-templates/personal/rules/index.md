# 检索索引

```text
knowledge/ -> .llm-wiki/index.sqlite -> query / list
```

- SQLite 只索引 Knowledge，不读取 Inbox、草稿、规则或视图；它可以随时删除重建。
- `query` 和 `list` 读取前会自动检查 Knowledge 文件的新增、修改和删除，并增量更新索引；手工编辑的知识在下次查询时生效。
- 无法读取的知识文件会被跳过，并以 warning 报告；修复后自动重新进入索引。
- 其他程序正在写入时，查询使用现有索引并提示结果可能不是最新。
- `show` 直接读取 Markdown。回答问题以 `show` 返回的全文为准。
- `index rebuild` 完整重建索引；`index status` 查看索引状态。

Query 依次进行严格匹配和放宽匹配（中文两字词与英文单词）。标题、别名、属性和小标题的权重高于正文，所以 `aliases` 写全常见叫法能明显提高命中率。
