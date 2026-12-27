---
name: llm-wiki-query
description: 用户询问个人知识库中已经沉淀的知识时使用。
---

1. 运行 `llm-wiki locate --json --no-interactive` 定位 Vault，把返回的 `wiki.path` 固定为 `<vault-root>`，并读取 Vault `AGENTS.md` 与 `content-pack.json`。
2. 从 `content-pack.json.workflows` 路由并完整执行 Query Workflow。
3. 把问题改写成两三组检索词（原问题、核心关键词、同义词或英文/缩写），逐组运行 `llm-wiki query <检索词> --wiki <vault-root> --json --no-interactive`；命中不理想时用 `llm-wiki list` 浏览目录。
4. 对采用的 Knowledge ID 运行 `llm-wiki show <id> --wiki <vault-root> --json --no-interactive` 读取完整 Markdown。
5. 只根据 `show` 返回的 Knowledge 回答，返回 Knowledge ID 与路径，保留争议、有效期和复核 warning。
6. 不读取 `inbox/`，不写文件。用户明确要求保存回答时，改用 llm-wiki-add。
7. CLI 返回错误时停止并原样报告错误码。

索引会在查询前自动刷新；回答以 `show` 返回的 Markdown 为准。
