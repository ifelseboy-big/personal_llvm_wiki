# Query Workflow

触发：用户询问已经沉淀的知识。

1. 按 `AGENTS.md` 固定 `<vault-root>`，读取 `rules/index.md`。
2. 把问题改写成两三组检索词：原问题、核心关键词、同义词或英文/缩写。逐组运行：
   `llm-wiki query <检索词> --wiki <vault-root> --json --no-interactive`
   只有用户要求查看历史、失效或过期知识时才添加 `--include-inactive`。
3. 命中仍不理想时运行 `llm-wiki list --wiki <vault-root> --json --no-interactive`，按标题、别名和描述浏览目录挑选候选。
4. 对实际用于回答的每个 Knowledge ID 运行：
   `llm-wiki show <id> --wiki <vault-root> --json --no-interactive`
5. 只依据 `show` 返回的完整 Markdown 回答；区分直接事实、基于事实的推断和知识库未覆盖的内容，并说明争议、有效期、过期、复核等 warning。
6. 返回 Knowledge ID 与路径。没有证据时明确回答“知识库中没有足够的已发布知识”，不得用 Inbox、草稿、模板或外部常识冒充知识库结论。

Query 不写入 Knowledge 或 Inbox。用户明确要求保存回答时，转 Capture。CLI 返回错误时停止并原样报告错误码。
