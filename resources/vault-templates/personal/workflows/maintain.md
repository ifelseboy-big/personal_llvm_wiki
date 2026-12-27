# Maintain Workflow

触发：用户要求检查或处理过期、冲突、重复、错误或需要更新的 Knowledge。

## 检查阶段

1. 按 `AGENTS.md` 固定 `<vault-root>`，读取 `content-pack.json` 的生命周期和关系声明。
2. 运行 `doctor` 获取全库诊断与 warning；用 `list --include-inactive` 和针对性的 `query --include-inactive` 查找候选，并对采用的 ID 执行 `show`。
3. 区分失效、争议、未生效、已过期、复核到期、重复和内容冲突；保留证据与分歧，不静默选择一方。
4. 用户只要求检查、审计或建议时，输出 ID、路径、诊断、影响和建议后停止，零写入。

## 处理阶段

5. 只有用户明确要求处理时才继续。用户提供了新证据时，先通过 Capture 保存为 Inbox，再在草稿的 `inbox_ids` 中引用。
6. 以 `show` 返回的内容为起点准备更新草稿；失效、替代或合并通过生命周期与关系字段表达，不删除文件。涉及 reciprocal 关系时，相关文档的草稿一起发布。
7. 按 Organize 的“预览与确认”步骤发布。

所有命令显式带 `--wiki <vault-root> --json --no-interactive`。Maintain 不直接重命名、移动、修改或删除 `knowledge/`。
