# 参考项目设计摘记

本文件只记录设计与工程思路，不包含第三方源码。克隆结果与 commit 见 [`references/CLONE_LOCK.md`](../references/CLONE_LOCK.md)，完整台账见 [`docs/credits/UPSTREAM.md`](credits/UPSTREAM.md)。

## 1. 工具执行与统一证据

- **HexStrike AI**：把大量工具统一成声明式 schema/manifest，按风险分级，执行前经过策略校验。本项目在 `modules/execution/mcp_bridge/` 实现 `catalog.go`、`registry.go`、`schema.go`、`bridge.go`，所有调用最后进入 `core/execution.Gateway`，不直接拼接 shell。
- **CyberStrikeAI**：C2 能力（listener/task/payload）以 MCP 工具暴露。本项目在 `modules/c2/c2mcp/tools.go` 提供 `c2.listener`、`c2.task`、`c2.payload` 三个工具，经统一网关执行并写入证据。
- **统一 Evidence JSON**：`core/evidence` 定义模块、目标、动作、证据等级（L1–L4）、PoC 引用、会话、状态等字段；JSONL 文件记录带 SHA-256 链，事件总线用于模块间解耦。

## 2. 侦察流水线与攻击面图谱

- **Reconator**：17 阶段 DAG，阶段可并行、跳过、重跑，软依赖由上游中间结果是否可用决定。本项目 `modules/recon/pipeline/recon17.go` 声明 17 个阶段及软依赖，`asset_ledger.go` 保存阶段输出，`pipeline.go` 提供可注入执行器的调度。
- **RedAmon**：fan-out/fan-in 并行侦察、失败纠错与阶段审批。对应流水线中的依赖调度、阶段状态与显式执行器注入。
- **HunterX**：工具链注册、知识图谱与攻击链分析。对应 `core/knowledge/`（资产、关系、攻击链查询）与 `modules/recon/graph/`。
- **SecOpsTM**：STRIDE + MITRE ATT&CK + D3FEND 映射、跨数据流多步攻击链、规则/LLM/RAG 混合。其仓库克隆失败（见 CLONE_LOCK），本项目只依据公开设计描述实现跨数据流关系与可达链分析，未引用其源码。

## 3. 内网/AD 横向与共享会话

- **AdStrike**：53 个 AD 工具的 MCP 暴露；枚举→凭据访问→横向→持久化→报告共享会话状态。`modules/lateral/ad_tools.go` 提供 53 个声明式元数据定义，`modules/lateral/lateral.go` 提供复用命令/凭据的接口；`core/session_state` 保存命令输出缓存与 JSON 历史，快照默认脱敏。
- 所有命令必须通过注入的 `Runner` 执行，模块本身不直接调用系统 shell；默认无真实 AD 连接配置、无硬编码凭据或内网地址。

## 4. C2 一体化

- **Sliver**：跨平台后端、transport 抽象、implant 配置与任务接口。`modules/c2/backend_sliver` 实现 `c2.Backend` 适配器，只做规格验证与调用转发，不内置真实客户端。
- **Havoc**：Windows 高对抗 OPSEC 概念；只保留接口适配与参数校验，不合并 Demon 代码。
- **emp3r0r**：Linux P2P/mesh、内存执行概念；`modules/c2/linux_mesh` 提供适配器与任务校验，不含真实 implant。
- C2 监听地址、密钥、后端实例均由宿主配置/注入，不在代码中硬编码；`c2.Dispatcher` 的所有动作通过 `core/execution.Gateway` 审计。

## 5. 红蓝紫队闭环与遥测

- **VANGUARD**：实时遥测验证、Time-to-Detect、告警缺口识别、合成规则→重放验证闭环。`modules/defense/purple_loop` 提供 detector/baseline/executor/loop 抽象与中文/英文规则样式，实际 SIEM/KQL 部署由宿主适配。
- **AutoBot**：OCSF 归一化、Sigma 规则加载、日志源插件化。`modules/defense/telemetry` 实现 `ocsf.go`、`sigma.go`、`source.go`。
- **SplitAgent / Suijin**：Red→Blue 轮次、共享上下文、响应动作（监控/阻断/修补）概念；由 `purple_loop` 的轮次、报告与响应接口承接，检测与响应保持解耦。

## 6. 技能自进化

- **JailbreakSkill**：Stage 1 UCB 技能选择；Stage 2 失败分析 → refine/combine/discover → 评估 → 回写；SKILL.md + run.py 封装。该仓库无根 LICENSE，因此**未复制代码**。
- 本项目 `core/skill_evolver/` 独立实现：`SkillStore`（技能与版本）、`SkillEvaluator`（评分/误报惩罚/成本惩罚）、`SkillMutator`（refine/combine/discover 提议）、`SkillPromoter`（shadow→promoted）、`SkillSelector`（UCB 选择）与 `Runner`。技能文件位于 `skills/evolved/`（如存在），执行时需经宿主注入评估器/运行器，不硬编码提示词。

## 7. 长程规划与形式化验证

- **PentestLLMAgent**：Task Dependency Graph 动态规划与回溯、分层多 Agent、EKG-CG 可执行知识引导命令生成、AutoPentest-Bench 13 目标/93 子任务模板。该仓库克隆失败（CLONE_LOCK），未取得源码。
- **AutoSec-Agent**：PSV（Planner-Summarizer-Validator）循环、双层预执行安全校验、相关性感知记忆压缩；未找到可克隆公开代码，按论文/设计描述实现。
- 本项目 `core/orchestrator/long_horizon/` 独立实现任务图、checkpoint 存储、规划控制器、暂停/恢复/中止与压缩记忆；`modules/audit/verifier/verifier.go` 实现 PoC 证据校验，缺少 `poc_ref` 或证据不足时降级为 `unverified`。

## 8. 基准与多模态

- **CyberExplorer**：开放环境、自主侦察与目标选择、失败模式/发现信号评估；未取得代码，`tests/benchmarks/` 采用固定的最小数据集与可重复评测流程。
- **DeepRed**：基于 writeup checkpoint 的 partial-credit 评分流水线；`tests/benchmarks/scoring.go` 独立实现 checkpoint、部分分与报告。
- **PentestLLMAgent AutoPentest-Bench**：固定目标与子任务模板；`tests/benchmarks/dataset.go` 提供结构化任务集与校验，`runner.go` 记录 ASR、发现数、误报率、证据完整率、耗时、token 成本并输出 JSON/Markdown。
- **多模态**：`modules/multimodal/` 只做 image/audio/document 输入到结构化证据的接口与注册表，不阻塞主链。
