# Third-Party Notices

Qisha-Platform is a secondary development based on **ARTEX 0.3.39** (upstream: <https://github.com/Autumn-27/ARTEX>), distributed under the **GNU Affero General Public License v3.0** (see [`LICENSE`](LICENSE)). Upstream ARTEX copyright and license attribution are retained.

## Status of `third_party/`

**No upstream source code is currently copied into `third_party/`.** The directory contains only [`third_party/CREDITS.md`](third_party/CREDITS.md), which records early architecture inspirations. All new modules in this repository (Armor, execution bridge, graph, C2 adapters, purple loop, skill evolution, long-horizon planning, verifier, benchmark and multimodal interfaces) are independent implementations written for this project. Therefore there are no third-party source paths, LICENSE files or `MODIFICATIONS.md` files to list under `third_party/<project>/` yet.

The upstream projects below were consulted as design/reference material. Their names and licenses are listed for attribution; their licenses continue to govern their own repositories, not this independently written code. Exact commits, URLs, borrowed concepts and modification notes are recorded in [`docs/credits/UPSTREAM.md`](docs/credits/UPSTREAM.md).

| 上游项目 | 许可证 | 代码是否进入本仓库 | `third_party/` 源文件路径 |
| --- | --- | --- | --- |
| ARTEX (base platform) | AGPL-3.0 | 是（基础平台源码；新增代码按 AGPL-3.0） | 仓库主体，不是 `third_party/` 子目录 |
| RedAmon | MIT | 否，仅设计参考 | — |
| HunterX | Apache-2.0 | 否，仅设计参考 | — |
| Suijin | AGPL-3.0 | 否，仅设计参考 | — |
| AdStrike | MIT | 否，仅设计参考 | — |
| CyberStrikeAI（社区镜像 geekjapan/CyberStrikeAI-J） | Apache-2.0 | 否，仅设计参考 | — |
| HexStrike AI | MIT | 否，仅设计参考 | — |
| Reconator | AGPL-3.0（LICENSE 含附加条款；API 标注 NOASSERTION） | 否，仅设计参考 | — |
| Sliver | GPL-3.0 | 否，仅设计参考 | — |
| Havoc | GPL-3.0 | 否，仅设计参考 | — |
| emp3r0r | GPL-3.0 | 否，仅设计参考 | — |
| SplitAgent | MIT | 否，仅设计参考 | — |
| AutoBot | Apache-2.0 | 否，仅设计参考 | — |
| JailbreakSkill | 仓库无根 LICENSE（仅数据集有许可） | 否，因许可不明只作设计参考 | — |
| PentestLLMAgent | 未取得（克隆失败） | 否 | — |
| VANGUARD | Apache-2.0 | 否，仅设计参考 | — |
| SecOpsTM | 未取得（克隆失败） | 否 | — |
| AutoSec-Agent / CyberExplorer / DeepRed | 未定位到可克隆代码，按公开设计描述实现 | 否 | — |
| psnb-obs / SLB-Agent / Basilisk（早期 Armor 参考） | MIT / MIT / AGPL-3.0 | 否，仅设计参考 | — |

## Future transplantation rule

If code from any upstream project is later copied or adapted into this repository:

1. Put it under `third_party/<project>/` with the original `LICENSE`, copyright notices, exact commit hash and a `MODIFICATIONS.md` describing every change.
2. Update this file with the source file paths, copyright holder and applicable license.
3. Update [`docs/credits/UPSTREAM.md`](docs/credits/UPSTREAM.md).
4. Keep GPL/AGPL code isolated and ensure the combined distribution complies with AGPL-3.0 (this repository already uses AGPL-3.0).
5. Never copy code from repositories without a clear license (for example, JailbreakSkill's root code license is absent).

## Upstream license texts

The full license texts are available in each upstream repository at the commit listed in [`docs/credits/UPSTREAM.md`](docs/credits/UPSTREAM.md). This repository does not bundle upstream license files because it does not bundle upstream source files other than the base ARTEX project governed by the root `LICENSE`.
