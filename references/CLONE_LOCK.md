# References Clone Lock

本地 `references/` 为只读上游对照目录，**不随 GitHub 仓库发布**（仅本台账被 `.gitignore` 例外保留）。以下记录为 2026-12-15 在本机实际尝试克隆的结果；commit 均来自 `git -C references/<project> rev-parse HEAD`。不得凭猜测补写 commit。

| 项目 | 目录 | 尝试/实际 URL | HEAD | 状态与备注 |
| --- | --- | --- | --- | --- |
| RedAmon | `references/redamon` | <https://github.com/samugit83/redamon.git> | `29bce24f474244bea5dab0208ac6082fb9249302` | 已获取 commit 元数据；partial clone（blob:none）工作树未完整检出 |
| HunterX | `references/hunterx` | <https://github.com/nullc0d30/HunterX.git> | `73c28027e0523c10d742aaab31cddc5228856de1` | 已获取 commit 元数据；partial clone 工作树未完整检出 |
| Suijin | `references/suijin` | <https://github.com/0xwi11iam/Suijin.git> | `d6dcc2eec228493f081d5a8e39a28c51710db76c` | 已获取 commit 元数据；partial clone 工作树未完整检出 |
| AdStrike | `references/adstrike` | <https://github.com/capture0x/adstrike.git> | `0b316598c492aaa3b5eecfd5cc704f9b7c4c15af` | 已获取 commit 元数据；partial clone 工作树未完整检出 |
| CyberStrikeAI | `references/cyberstrikeai` | 原 <https://github.com/AIPentest/CyberStrikeAI.git> 失败；实际使用社区镜像 <https://github.com/geekjapan/CyberStrikeAI-J.git> | `8fdba57eca22ba8fc7d9bf40ea6352b761a8457a` | 镜像已获取 commit 元数据；partial clone 工作树未完整检出；原地址未验证可用 |
| HexStrike AI | `references/hexstrikeai` | <https://github.com/0x4m4/hexstrike-ai.git> | `d689933ff579d839c676c82b231f8e98326c5f04` | 已获取 commit 元数据；partial clone 工作树未完整检出 |
| Reconator | `references/reconator` | <https://github.com/rootsploit/reconator.git> | `fccb0700ff7a4ad17d612977e77a622c53d6cf9f` | 已获取 commit 元数据；partial clone 工作树未完整检出 |
| Sliver | `references/sliver` | <https://github.com/BishopFox/sliver.git> | `3811cd819c475ef0f76d080721e9c0129b77e78e` | 已获取 commit 元数据；partial clone 工作树未完整检出 |
| Havoc | `references/havoc` | <https://github.com/HavocFramework/Havoc.git> | `c84f7755a8b1c0f737576bdd3a0e982a296012f1` | 已获取 commit 元数据；partial clone 工作树未完整检出 |
| emp3r0r | `references/emp3r0r` | <https://github.com/jm33-m0/emp3r0r.git> | `29919ba3f058d24af8cdc56a3d40bde2a8628780` | 已获取 commit 元数据；partial clone 工作树未完整检出 |
| SplitAgent | `references/splitagent` | <https://github.com/NahuelGomez-Dev/SplitAgent.git> | `3dd601f4472205e92bad97270dc59c79f7b54844` | 已获取 commit 元数据；partial clone 工作树未完整检出 |
| AutoBot | `references/autobot` | <https://github.com/BitterSecurity/AutoBot.git> | `0119125b94aec630419c7c2f8197a38369574519` | 已获取 commit 元数据；partial clone 工作树未完整检出 |
| JailbreakSkill | `references/jailbreakskill` | <https://github.com/BattleWen/JailbreakSkill.git> | `2b6dc84d455937382f3fea2e96178be8133fa2c6` | 已获取工作树；仓库无根 LICENSE，仅 `data/licenses/` 含数据集许可；仅设计参考 |
| PentestLLMAgent | `references/pentestllmagent` | 尝试 <https://github.com/sanbai123/PentestLLMAgent.git> | 无有效 commit（`HEAD` 无法解析） | 克隆失败/空仓，仅 `.git` 目录；未取得源码与许可 |
| VANGUARD | `references/vanguard` | <https://github.com/usualdork/VANGUARD.git> | `990ff80f87d1f828ff469c454392db97cc541ffc` | 已获取工作树与 LICENSE（Apache-2.0） |
| SecOpsTM | `references/secopstm` | 原 <https://github.com/OWASP/SecOpsTM.git> 失败；备用尝试 <https://github.com/ellipse2v/SecOpsTM.git> | 无有效 commit（`HEAD` 无法解析） | 克隆失败/空仓，仅 `.git` 目录；未取得源码与许可 |

## 额外搜索项

- AutoSec-Agent、CyberExplorer、DeepRed：未找到可克隆的公开代码仓库，未编造地址；采用需求中描述的公开设计（见 [`docs/references_notes.md`](../docs/references_notes.md)）。
- SplitAgent 的给定地址可用，未再搜索替代。

## 许可识别摘要

- MIT：AdStrike、RedAmon、HexStrike AI、SplitAgent。
- Apache-2.0：AutoBot、CyberStrikeAI 镜像、HunterX、VANGUARD。
- GPL-3.0：emp3r0r、Havoc、Sliver。
- AGPL-3.0：Reconator（含附加条款）、Suijin；另有早期 Armor 参考 Basilisk、基础平台 ARTEX。
- 未取得：PentestLLMAgent、SecOpsTM。
- 无根 LICENSE：JailbreakSkill（仅数据集许可），未复制任何代码。
