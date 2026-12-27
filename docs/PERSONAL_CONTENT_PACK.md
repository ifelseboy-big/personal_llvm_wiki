# personal 内容包设计

personal 是数据驱动的 Vault 内容包，不是 Go Core 中的产品分支。源文件只有一份，位于 `resources/vault-templates/personal/`，构建时嵌入二进制。本文记录设计意图与编写要求，不复制分类、类型或字段枚举。

## 定位

- 四个 category 表示需求开发、个人学习、配置信息和业务知识领域。
- 六个 type 按读者用途组织文档，category 与 type 正交；需求、方案和选择理由不强制分篇，个人操作与多人流程共用步骤结构，概念解释与学习所得共用知识笔记。
- Capture、Organize、Maintain、Query 四个 Workflow 负责语义工作，CLI 负责安全写入与检索。每个 Workflow 固定 Vault root、使用可复制执行的 JSON/no-interactive 命令，并定义授权与失败停止条件。
- 新增或修改分类、类型、字段、模板和 Workflow 只改内容包数据，不改 Go。

## 目录与所有权

`template.toml` 的 `managed_files` 是唯一受管清单，`content_pack` 指向机器策略。

安装或升级可以写受管策略、规则、模板、Workflow、说明和可选视图，但不得写入 `inbox/` 或 `knowledge/`。冲突通过安装基线识别，不覆盖用户修改。

## 唯一机器语义

`content-pack.json` 遵守 `schemas/content-pack.schema.json`，并唯一声明：

- content pack identity（name 与 version）；
- category 与 type；
- 公共字段、类型字段、条件必填、关系、草稿默认关系和生命周期召回语义；
- type 到模板的映射；
- Capture、Organize、Maintain、Query Workflow 路由。

Markdown 规则只能解释如何使用该文件，不维护第二份枚举。内容包文件本身结构错误或引用路径不安全时 Core 拒绝加载；对 Knowledge 的规则（未知 type/category、字段类型、条件必填、关系）只产生 warning，由人在发布预览或 `doctor` 中决定是否修改。内容包版本与实例记录不一致时只提示升级。

## 内容质量

六种 Knowledge 模板必须包含适用条件、边界、来源或证据、验证或复核要求，而不是空标题集合。配置说明必须禁止密码、Token、私钥、cookie、恢复码等秘密，只记录非敏感值、影响、验证和安全引用位置。

模板正文先呈现该类型的核心答案，再展开依据与细节：方案说明呈现问题、目标与当前选择，操作指南呈现目标与入口，知识笔记呈现结论或定义，配置说明与规则说明呈现适用事实，复盘总结呈现结果与经验。尚未决定或验证的内容必须在开头如实标明。

一个主题按主要用途选择模板，不因出现需求、设计、决策、概念或协作步骤而强制拆篇。方案的实现细节与备选比较、指南的多人交接、笔记的学习过程按实际材料展开；缺失材料保留未决，不为覆盖合并后的全部用途编造内容。

未标注“按需”的章节保留其核心问题，使用短段落、明确标签、步骤或表格提供可填写的结构；按需内容不适用时删除，确实相关但信息不足时记为未决。表格用于比较、判定、交接或验证，不要求将解释性内容全部表格化。不得为补齐结构编造事实、指标、备选、批准、责任人或实测结果。

各模板以 `llm-wiki:prompt` 承载选型、填写与完成检查指引。发布前删除所有提示、空白占位、未使用的表格行与不适用的按需内容，保留可独立阅读的正文；来源应有精确定位，验证方法、计划与实际结果应明确区分。这些是内容编写与审查要求；类型字段仅由机器策略声明，不在 Go 中固定章节或类型语义。

未知用户属性全链路保留。relation 属性保存稳定 `know_` ID；`inbox_ids` 记录来源 Inbox，引用的附件随文档复制，均不依赖 Inbox 永久存在。`aliases` 写入同义词、缩写和中英文名，提升检索命中。

## Agent Workflow

Vault `AGENTS.md` 必须根据机器策略路由，把解析出的 Vault root 显式传给后续所有 CLI 命令，并写明唯一硬规则：写入 Knowledge 前必须经人确认。Capture 完整保存原始输入并正确处理 stdin/batch；Organize 从 `inbox show` 返回的路径读取材料，选择正交 category/type 写成草稿，运行 `publish --dry-run` 并完整展示预览后停止，人明确确认后才执行 `publish`；Maintain 检查阶段零写入，修正同样经过预览与确认；Query 只使用 `query`、`list`、`show` 返回的 Knowledge，不读取 Inbox。

新建知识的 ID 在发布时才生成；需要互相引用的新知识先发布，再用一次更新补齐关系。Agent 不得隐藏发布 warning、部分写入或索引失败。

## 独立性

内容包不得要求 Obsidian、`.obsidian/`、Bases、社区插件或模板变量才能生成、验证、发布、查询和维护 Knowledge。`views/` 可删除且不影响正确性。
