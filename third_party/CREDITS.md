# Third-Party Design Credits

> 本文件保留早期 Armor / Qisha 扩展层的架构借鉴记录（核心优先参考 psnb-obs、SLB-Agent、Basilisk，以及部分后续参考项目）。完整的 16 个项目、克隆失败记录、论文参考与许可台账见 [`docs/credits/UPSTREAM.md`](../docs/credits/UPSTREAM.md)、[`references/CLONE_LOCK.md`](../references/CLONE_LOCK.md) 与根目录 [`THIRD_PARTY_NOTICES.md`](../THIRD_PARTY_NOTICES.md)。

ARTEX 的 Armor / Qisha 扩展层为独立实现。下列项目仅作为架构、接口与工程思路参考，未将第三方源代码直接复制进本仓库。各项目的许可与版本记录如下，便于后续核查与合规复用。

> 本仓库原有代码继续遵循根目录 [`LICENSE`](../LICENSE)（GNU AGPL v3）。若后续直接引入下列项目的代码或文本，应同时遵循对应项目的许可条款并保留其版权声明。

## 核心借鉴项目（按约定优先级）

| 项目 | 仓库 | Commit | 许可 | 借鉴内容 |
| --- | --- | --- | --- | --- |
| psnb-obs | <https://github.com/xxmdd/psnb-obs> | `9ce5cc75a18423841cdf348c56459aee668f04cb` | MIT | 分层开关、配置快照与回滚思路（→ `armor/` 策略层与配置管理） |
| SLB-Agent | <https://github.com/joyfulneurob/SLB-Agent> | `d0ab1d875c8b18e262804492648ad55152145a27` | MIT | 将请求工程内核产品化为模块与接口的思路（→ 模块化包、HTTP API、执行边界） |
| Basilisk | <https://github.com/regaan/basilisk> | `a7d0e6e794c121f64a66a29d57e7ceb253e9ce8f` | AGPL-3.0 | 自动变异与适应度搜索思路（→ `armor/mutation.go`、`/api/armor/evolve`、`/api/armor/probe`） |

## 补充参考项目

| 项目 | 仓库 | Commit | 许可 | 参考方向 |
| --- | --- | --- | --- | --- |
| Redamon | <https://github.com/samugit83/redamon> | `29bce24f474244bea5dab0208ac6082fb9249302` | MIT | 侦察编排与资产图组织方式 |
| HunterX | <https://github.com/nullc0d30/HunterX> | `73c28027e0523c10d742aaab31cddc5228856de1` | Apache-2.0 | 工作流与工具注册结构 |
| Suijin | <https://github.com/0xwi11iam/Suijin> | `d6dcc2eec228493f081d5a8e39a28c51710db76c` | AGPL-3.0 | 自动化流程与模块边界 |
| AdStrike | <https://github.com/capture0x/adstrike> | `0b316598c492aaa3b5eecfd5cc704f9b7c4c15af` | MIT | 攻防任务编排思路 |
| CyberStrikeAI | <https://github.com/geekjapan/CyberStrikeAI-J> | `8fdba57eca22ba8fc7d9bf40ea6352b761a8457a` | Apache-2.0 | 工具执行、授权门与记录接口参考（上游 AIPentest/CyberStrikeAI 已不可访问，此处取社区镜像） |
| HexStrikeAI | <https://github.com/0x4m4/hexstrike-ai> | `d689933ff579d839c676c82b231f8e98326c5f04` | MIT | 工具封装与执行服务结构 |
| Reconator | <https://github.com/rootsploit/reconator> | `fccb0700ff7a4ad17d612977e77a622c53d6cf9f` | AGPL-3.0（LICENSE 含附加条款；API 元数据为 NOASSERTION） | 侦察数据模型与证据组织参考 |
| Sliver | <https://github.com/BishopFox/sliver> | `3811cd819c475ef0f76d080721e9c0129b77e78e` | GPL-3.0 | C2 后端抽象与任务模型参考 |
| Havoc | <https://github.com/HavocFramework/Havoc> | `c84f7755a8b1c0f737576bdd3a0e982a296012f1` | GPL-3.0 | C2 会话与任务概念参考 |
| emp3r0r | <https://github.com/jm33-m0/emp3r0r> | `29919ba3f058d24af8cdc56a3d40bde2a8628780` | GPL-3.0 | 会话状态与横向原语参考 |
| SplitAgent | <https://github.com/NahuelGomez-Dev/SplitAgent> | `3dd601f4472205e92bad97270dc59c79f7b54844` | MIT | Agent 模块拆分方式参考 |
| AutoBot | <https://github.com/BitterSecurity/AutoBot> | `0119125b94aec630419c7c2f8197a38369574519` | Apache-2.0 | 自动化流程与工具接口参考 |

## 说明

- 版本记录来自编写时本地参考副本的 `git rev-parse HEAD`；后续代码若继续演进，以本项目当时的实际依赖版本为准。
- 若发现某段实现实际上与第三方代码高度相似而未被上述列表覆盖，应在发布前补充署名或替换为独立实现。
- 许可全文归各项目所有；本仓库未随附第三方许可文件，因为未内置第三方源码。
