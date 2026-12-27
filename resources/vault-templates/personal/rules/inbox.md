# Inbox 规则

- `inbox/` 是可自由整理的临时工作区，不是事实源，不进入查询索引。
- 新主题使用 `YYYY-MM-DD-初步功能名称/`，笔记放 `docs/`，同名主题或笔记追加序号；同一批次相同 title 共用主题目录。ID 只在元数据中，之后可改名、在 Inbox 内移动、编辑正文和用户属性、删除材料。
- 主题根部的 `index.md` 记录本次内容简述及文档、附件链接；它是可编辑的采集快照，不是登记笔记。
- 文本直接存入笔记；二进制或带独立 note 的来源存入该主题的 `attachments/`。附件引用 `payload` 相对笔记所在目录，解析后必须留在 Inbox 内；相对位置改变时须更新引用，CLI 不猜路径。各级 `attachments/` 和 `payload/` 目录中的原文不作为登记笔记扫描。
- ID 与 pending/processed 状态由 CLI 生成；被草稿 `inbox_ids` 引用并发布后标为 processed。已有的旧字段原样保留，不影响读取。
- Organize 用 `inbox list/show` 确认范围，阅读正文及返回路径的附件；无附件时 `payload_path` 就是笔记。
- 清理是独立授权：明确 ID 可删 pending 或 processed，`--processed` 只批量选择 processed。CLI 只删所选笔记，不递归删除目录或共享附件；已发布知识的附件有独立副本，不受影响。
- 未登记的原始文件可暂存，使用 `inbox add` 登记后才能作为发布来源。回答知识问题只使用 Knowledge，不读取 Inbox。
