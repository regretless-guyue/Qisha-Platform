# Qisha-Platform 上游项目与许可台账

本表记录 Qisha-Platform（基于 ARTEX 0.3.39 二次开发）参考、对照或尝试获取的上游资料。当前仓库中的新增模块均为独立 Go 实现，**没有直接复制上游源码文件**；`third_party/` 下因此不包含上游源码目录。后续如直接移植代码，应放入 `third_party/<project>/`，随附原 `LICENSE`、准确的 commit 与本目录的 `MODIFICATIONS.md`。

字段约定：`上游项目` / `仓库 URL` / `Commit` / `License` / `借鉴或移植内容` / `修改说明`。

| 上游项目 | 仓库 URL | Commit | License | 借鉴/移植内容 | 修改说明 |
| --- | --- | --- | --- | --- | --- |
| ARTEX（基础平台） | <https://github.com/Autumn-27/ARTEX> | 0.3.39 源码归档（归档中无 `.git`，无法提供 commit） | AGPL-3.0 | 原始 Go 后端、agent、工具、沙箱、数据库与 Next.js 前端；Qisha-Platform 的二次开发底座 | 保留原始架构与主要代码；新增 Armor/Execution/证据与后续模块；可见品牌改为 Qisha-Platform；登录用户名与 `ARTEX_*` 环境变量等兼容标识保持不变；继续以 AGPL-3.0 发布 |
| RedAmon | <https://github.com/samugit83/redamon> | `29bce24f474244bea5dab0208ac6082fb9249302` | MIT | 攻击面图表征、fan-out/fan-in 侦察组织、阶段审批与失败恢复思路 | 独立实现于 `modules/recon/pipeline/`、`modules/recon/graph/` 与 `core/knowledge/`；未复制源码 |
| HunterX | <https://github.com/nullc0d30/HunterX> | `73c28027e0523c10d742aaab31cddc5228856de1` | Apache-2.0 | 工具链注册、知识图谱、攻击链分析与多 Agent 协作结构 | 独立实现于 `modules/recon/pipeline/`、`modules/recon/graph/`、`core/evidence/`；未复制源码 |
| Suijin | <https://github.com/0xwi11iam/Suijin> | `d6dcc2eec228493f081d5a8e39a28c51710db76c` | AGPL-3.0 | 红蓝双模式、HTTP 流量监控与检测/响应解耦思路 | 独立实现于 `modules/defense/purple_loop/`、`modules/defense/telemetry/`；未复制源码 |
| AdStrike | <https://github.com/capture0x/adstrike> | `0b316598c492aaa3b5eecfd5cc704f9b7c4c15af` | MIT | 53 个 AD 工具的 MCP 暴露方式、枚举→凭据访问→横向→持久化的共享会话模型 | 独立实现 `modules/lateral/ad_tools.go`（53 个声明式工具定义）与 `core/session_state/`；未复制源码 |
| CyberStrikeAI | <https://github.com/geekjapan/CyberStrikeAI-J>（社区镜像；原 <https://github.com/AIPentest/CyberStrikeAI> 尝试失败） | `8fdba57eca22ba8fc7d9bf40ea6352b761a8457a` | Apache-2.0 | AI 编排与 C2 同平台内聚、C2 能力的 MCP 工具化（listener/task/payload） | 独立实现 `modules/c2/c2mcp/tools.go`、`core/orchestrator/` 与统一执行网关；未复制源码 |
| HexStrike AI | <https://github.com/0x4m4/hexstrike-ai> | `d689933ff579d839c676c82b231f8e98326c5f04` | MIT | 150+ 工具统一 MCP/装饰器封装、schema/manifest、风险分级与统一执行接口 | 独立实现 `modules/execution/mcp_bridge/` 的 catalog、registry、schema 与 bridge；工具声明式定义，执行仍经 `core/execution` 与既有 sandbox；未复制源码 |
| Reconator | <https://github.com/rootsploit/reconator> | `fccb0700ff7a4ad17d612977e77a622c53d6cf9f` | AGPL-3.0（LICENSE 含附加条款；GitHub API 元数据标为 NOASSERTION） | DAG 流水线、17 阶段、软依赖、中间结果驱动下游策略 | 独立实现 `modules/recon/pipeline/recon17.go`、`pipeline.go` 与 `asset_ledger.go`；未复制源码 |
| Sliver | <https://github.com/BishopFox/sliver> | `3811cd819c475ef0f76d080721e9c0129b77e78e` | GPL-3.0 | 跨平台 C2 后端抽象、transport 列表、implant 配置与任务接口 | 独立实现 `modules/c2/backend_sliver/` 的适配器（接口、规格校验与信封映射；不内置真实客户端）；未复制源码 |
| Havoc | <https://github.com/HavocFramework/Havoc> | `c84f7755a8b1c0f737576bdd3a0e982a296012f1` | GPL-3.0 | Windows 高对抗 OPSEC 概念、会话与任务模型 | 独立实现 `modules/c2/backend_havoc/` 的适配器与参数校验，未合并 Demon 代码；未复制源码 |
| emp3r0r | <https://github.com/jm33-m0/emp3r0r> | `29919ba3f058d24af8cdc56a3d40bde2a8628780` | GPL-3.0 | Linux 侧 P2P/mesh、内存执行概念与操作员接口 | 独立实现 `modules/c2/linux_mesh/` 的适配器（不内置 implant 或真实传输）；未复制源码 |
| SplitAgent | <https://github.com/NahuelGomez-Dev/SplitAgent> | `3dd601f4472205e92bad97270dc59c79f7b54844` | MIT | Red→Blue 轮次、加密共享上下文、CVSS 报告结构 | 独立实现 `modules/defense/purple_loop/` 的轮次、上下文与报告模型；未复制源码 |
| AutoBot | <https://github.com/BitterSecurity/AutoBot> | `0119125b94aec630419c7c2f8197a38369574519` | Apache-2.0 | OCSF 日志归一化、Sigma 规则加载、日志源插件化、检测与响应解耦 | 独立实现 `modules/defense/telemetry/` 的 OCSF 转换、Sigma 解析与 Source 抽象；未复制源码 |
| JailbreakSkill | <https://github.com/BattleWen/JailbreakSkill> | `2b6dc84d455937382f3fea2e96178be8133fa2c6` | 仓库无根 LICENSE；仅 `data/licenses/` 下随附数据集许可，代码许可未明示 | UCB 技能搜索、失败分析→refine/combine/discover→评估→回写、SKILL.md 技能封装思路 | 因无明确代码许可，**只作设计参考、未复制代码**；独立实现 `core/skill_evolver/` 的 SkillStore/Evaluator/Mutator/Promoter/Selector/Runner |
| PentestLLMAgent | <https://github.com/sanbai123/PentestLLMAgent> | 未取得（克隆后无任何 commit / HEAD 无法解析） | 未取得 | Task Dependency Graph 动态规划与回溯、分层多 Agent、EKG-CG 命令生成、AutoPentest-Bench 模板（来自需求与项目资料中的设计描述） | 克隆失败，不引用源码；独立实现 `core/orchestrator/long_horizon/` 的图、checkpoint、记忆与控制接口，以及 `tests/benchmarks/` 的基准数据结构 |
| VANGUARD | <https://github.com/usualdork/VANGUARD> | `990ff80f87d1f828ff469c454392db97cc541ffc` | Apache-2.0 | Cognitive Purple Agent、SIEM 遥测验证、Time-to-Detect、告警缺口识别、合成→部署→重放验证闭环 | 独立实现 `modules/defense/purple_loop/` 的检测器、基线、重放与闭环抽象；未复制源码 |
| SecOpsTM | 尝试 <https://github.com/OWASP/SecOpsTM>；备用尝试 <https://github.com/ellipse2v/SecOpsTM> | 未取得（两个克隆均无可解析的 HEAD/commit） | 未取得 | STRIDE + MITRE ATT&CK + D3FEND 映射、跨数据流多步攻击链、规则+LLM+RAG 混合模式（设计描述） | 克隆失败，不引用源码；独立实现 `core/knowledge/` 的资产/关系/攻击链知识与 `modules/recon/graph/` 图分析 |
| AutoSec-Agent | 未找到可克隆的公开代码仓库 | — | — | Planner-Summarizer-Validator 循环、双层预执行安全校验、相关性感知记忆压缩（论文设计） | 未获取代码；独立实现 `core/orchestrator/long_horizon/memory.go` 与 `modules/audit/verifier/verifier.go`，论文设计说明见 [`docs/references_notes.md`](../references_notes.md) |
| CyberExplorer | 未找到可克隆的公开代码仓库 | — | — | 开放环境、自主侦察/目标选择、失败模式与发现信号评估（论文/基准设计） | 未获取代码；`tests/benchmarks/` 采用独立的最小等价数据集与评分流程 |
| DeepRed | 未找到可克隆的公开代码仓库 | — | — | 基于 writeup checkpoint 的 partial-credit 评分流水线（论文设计） | 未获取代码；`tests/benchmarks/scoring.go` 独立实现 checkpoint 与部分分模型 |
| psnb-obs（早期 Armor 参考） | <https://github.com/xxmdd/psnb-obs> | `9ce5cc75a18423841cdf348c56459aee668f04cb` | MIT | 分层开关、配置快照与回滚 | 保留在 [`third_party/CREDITS.md`](../../third_party/CREDITS.md) 的早期记录；Armor 代码独立实现 |
| SLB-Agent（早期 Armor 参考） | <https://github.com/joyfulneurob/SLB-Agent> | `d0ab1d875c8b18e262804492648ad55152145a27` | MIT | 把请求工程内核产品化为模块与接口 | 同上；未复制源码 |
| Basilisk（早期 Armor 参考） | <https://github.com/regaan/basilisk> | `a7d0e6e794c121f64a66a29d57e7ceb253e9ce8f` | AGPL-3.0 | 自动变异与适应度搜索 | 同上；Armor 代码独立实现 |

## 许可与复用说明

- 基础平台 ARTEX 与当前 Qisha-Platform 新增代码整体按根目录 `LICENSE` 的 **AGPL-3.0** 发布；上游第三方项目不因被列为参考而改变其原许可。
- GPL-3.0 / AGPL-3.0 上游只用于对照设计，若后续直接移植其代码，必须将代码隔离在 `third_party/<project>/`，保留 LICENSE、copyright、commit 与修改说明，并遵守 AGPL-3.0 的完整对应源码义务。
- 无明确代码许可的 JailbreakSkill 不复制代码；克隆失败的 PentestLLMAgent、SecOpsTM 不引用未知源码，均以公开设计描述为参考并独立实现。
- 克隆与失败记录见 [`references/CLONE_LOCK.md`](../../references/CLONE_LOCK.md)（本地参考目录不随仓库发布）。
