# Qisha-Platform 扩展层：可插拔策略、多模型路由与执行证据链

> Qisha-Platform（七杀平台）是基于 ARTEX 0.3.39 二次开发的项目名与产品名；`Qisha` 同时作为新增执行/证据层的 API 命名空间，`Armor` 作为请求策略层名称。原有 ARTEX agent 主循环、既有工具与页面保持不变。

Qisha-Platform 在不改写 ARTEX 主循环和既有工具的前提下，把“请求改造 / 模型路由 / 工具执行 / 证据记录 / 侦察 / 攻防编排 / 评测”拆成可开关、可量化、可回滚的独立模块。Armor 默认总开关关闭，不改写请求；Qisha 执行层默认开启证据记录（不落原始参数/输出），并采用直执模式：`max_risk=critical`、`require_approval_at=none`。策略文件仍可通过工具/目标白名单与 `max_risk` 收紧范围，但不能重新打开人工审批门。

---

## 1. 设计来源与借鉴优先级

按照约定的优先级，扩展层先吸收以下参考项目的设计，所有新增代码均为本仓库独立实现，未直接复制第三方源码：

| 优先级 | 参考项目 | 吸收的设计 | 在 Qisha-Platform 中的落点 |
| --- | --- | --- | --- |
| 1 | [psnb-obs](https://github.com/xxmdd/psnb-obs) | 分层开关、配置快照与回滚 | `armor/` 的五类策略层、`/api/armor/config` 快照与回滚、证据链事件 |
| 2 | [SLB-Agent](https://github.com/joyfulneurob/SLB-Agent) | 把策略内核产品化为可编排模块 | `core/execution` 统一网关、`modules/execution/mcp_bridge`、`server/qisha.go` HTTP 接口 |
| 3 | [Basilisk](https://github.com/regaan/basilisk) | 自动变异与适应度搜索 | `armor/mutation.go`、`/api/armor/evolve`、`/api/armor/probe` 与配方库 |

第二轮参考项目（完整 commit、许可与设计摘记见 [`docs/credits/UPSTREAM.md`](credits/UPSTREAM.md)、[`docs/references_notes.md`](references_notes.md)、[`references/CLONE_LOCK.md`](../references/CLONE_LOCK.md)）：

- RedAmon、HunterX、Suijin、AdStrike、CyberStrikeAI、HexStrike AI、Reconator、Sliver、Havoc、emp3r0r、SplitAgent、AutoBot、JailbreakSkill、VANGUARD；
- PentestLLMAgent、SecOpsTM、AutoSec-Agent、CyberExplorer、DeepRed 的公开设计描述（前两者克隆失败，后三者未找到可克隆代码）。

### 改动切口

- **不重写 ARTEX**：原有 agent、工具、页面与数据库结构保持不变；新增能力通过 `Server` 持有独立运行时并注册 `/api/armor/*`、`/api/qisha/*` 路由接入。
- **可插拔、可开关、可回滚**：Armor 策略层按 `order` 执行，每层独立开关；配置保存生成快照，回滚生成新快照而非删除历史。
- **可量化**：证据记录请求/响应哈希、层变更、适应度评分与 token 用量；`evolve` 按评分搜索配方，`probe` 可单独评估判定器。
- **统一执行边界**：MCP 工具与 C2 任务都经过同一个 `execution.Gateway`，先过策略、后执行、再写证据。

---

## 2. 总体结构

```mermaid
flowchart LR
  LLM["LLM 请求"] --> AR["armor 策略层\n五类层 + 角色路由 + 配置快照"]
  AR --> OA["原有 ARTEX agent / provider"]
  AR --> EV["armor 证据链\nevidence.jsonl"]

  MCP["/api/qisha/mcp\nJSON-RPC (MCP)"] --> BR["mcp_bridge\nschema / argv 模板"]
  BR --> GW["execution.Gateway\nScopePolicy + Recorder"]
  C2["c2.Dispatcher\n(后端由宿主注入)"] --> GW
  GW --> EX["qishaExecutor\n本地 argv / ARTEX sandbox / 内置原生工具 / C2 Registry"]
  GW --> QE["qisha-evidence.jsonl\nSHA-256 链"]
  EX --> SS["session_state\n可复用命令 / 凭据脱敏"]
  QE --> GR["/api/qisha/graph\n资产关系图"]
  SS --> MON["defense.Monitor"]
```

`armor` 与 `qisha` 两条链路相互独立但共享同一套 `dataDir` 约定：模型侧策略和证据放在 `<dataDir>/armor/`，工具执行侧的工具表、策略、知识库与证据放在 `<dataDir>/`。执行器按优先级选择：内置原生工具（6 个，零外部依赖）→ ARTEX sandbox（已初始化且启用时）→ 本机 argv 执行回退（`sandbox enabled=false` 时自动启用，无 shell 拼接、带超时与输出上限）→ C2 分发器。前端 `/qisha` 指挥中枢已把 Armor 开关/回滚、工具直调终端、武器库知识库、定时任务、资产矩阵与证据链/会话/告警汇总到一个页面，并在顶栏提供 5 套可切换的主题（霓虹青 / 矩阵绿 / 琥珀机 / 赛博紫 / 极地冰，选择持久化到浏览器 localStorage）；其余扩展包（侦察流水线、C2 适配器、防御遥测、技能进化、长程规划、验证器、基准、多模态）当前仍以可独立测试的 Go 包为主，尚未全部接入后台循环。

---

## 3. 模块清单

| 目录 / 文件 | 作用 | 入口与边界 |
| --- | --- | --- |
| `armor/` | 可插拔请求策略层、多模型角色路由、证据链、自动变异搜索 | 详细配置、层语义与限制见 [`armor/README.md`](../armor/README.md) |
| `core/execution/` | 统一执行网关：`Request` / `Policy` / `Executor` / `Recorder` / `Event`，作用域策略与文件/内存证据记录 | 所有工具执行必须经过 `Gateway.Execute` |
| `core/evidence/` | 统一 Evidence JSON（L1–L4 证据等级、模块、目标、动作、PoC 引用、会话、状态）与事件总线 | 库级模块，供新能力使用；默认 JSONL 记录仍为执行层格式 |
| `core/c2/` | C2 后端抽象、注册表与任务分发器；通过 `c2.task` / `c2.listener` / `c2.payload` 走同一网关 | 默认不注册任何真实后端，由宿主调用 `qishaRuntime.AddC2Backend` 注入 |
| `core/session_state/` | 会话态：命令输出缓存、凭据/ticket 记录（默认脱敏，`Snapshot(false)` 隐藏敏感值） | 内存存储，进程重启后清空；`/api/qisha/session` 只输出脱敏快照 |
| `core/knowledge/` | 资产关系图、攻击链路径查询与攻击面汇总 | 库级模块，可被侦察/规划层调用 |
| `core/orchestrator/long_horizon/` | 长程任务图、checkpoint 持久化、规划/恢复/压缩记忆 | 库级模块，执行器由宿主注入 |
| `core/skill_evolver/` | 技能选择（UCB）、评估、变异（refine/combine/discover）与晋升（shadow→promoted） | 库级模块；不会自动执行未经评估的技能 |
| `modules/execution/mcp_bridge/` | MCP 工具 schema 校验、argv 模板展开、`initialize` / `ping` / `tools/list` / `tools/call` JSON-RPC 处理；内置 244 个工具定义（含 6 个 Qisha Native 原生工具，并带 `featured`/`module`/`availability` 元数据） | 不直接执行命令，只调用 `execution.Gateway` |
| `core/execution/local.go` | 本机 argv 执行器：`exec.CommandContext` + 受控环境变量 + 超时 + 输出上限/截断标记；Windows 使用 Job Object 清理子进程树 | 仅在 ARTEX sandbox 未启用时作为回退，禁止路径/分隔符型可执行文件名 |
| `server/qisha_native.go` | 6 个无外部依赖的原生工具：DNS 解析、TCP 端口扫描、HTTP 探测、TLS 检查、WHOIS（TCP 43 查询）、JWT 离线解析（不校验签名）；全部走同一网关与证据链 | 不依赖 nmap/httpx/nuclei 等外部二进制 |
| `modules/c2/c2mcp/` | `c2.listener` / `c2.task` / `c2.payload` 三个 MCP 工具定义与注册 | 只转发到 `c2.Dispatcher` → 网关 |
| `modules/c2/backend_sliver/`、`backend_havoc/`、`linux_mesh/` | Sliver / Havoc / emp3r0r 风格的 `c2.Backend` 适配器接口与参数校验 | 库级适配器，不内置具体 C2 客户端或二进制；由宿主注入真实 transport/client |
| `modules/lateral/`、`modules/lateral/ad_tools.go` | 横向复用原语：凭据/ticket 校验、命令复用；53 个 AD 工具声明式元数据 | 库级模块，不绑定具体 C2 后端，不直接调用 shell |
| `modules/recon/pipeline/` | 17 阶段侦察 DAG（软依赖、可跳过、可重跑）与阶段资产台账 | 库级模块，执行器由宿主注入 |
| `modules/recon/graph/` | 资产/关系图模型 | `/api/qisha/graph` 从执行证据构建简版图；完整模型在库中另有实现 |
| `modules/defense/` | 异常行为监控与告警 `Monitor` | `/api/qisha/defense/alerts` 返回内存中的告警 |
| `modules/defense/telemetry/` | Sigma 规则解析、OCSF 事件转换与来源抽象 | 库级模块，未接入后台循环或页面 |
| `modules/defense/purple_loop/` | 紫色循环：检测器、基线与执行器抽象、检测评分 | 库级模块，用于自动化验证与测试 |
| `modules/audit/verifier/` | PoC 证据校验（证据等级与 `poc_ref` 检查，不足时降级为未验证） | 库级模块，由宿主接入任务流 |
| `modules/multimodal/` | image/audio/document 输入抽取到结构化证据的接口与注册表 | 库级模块，默认不阻塞主链 |
| `tests/benchmarks/` | 基准数据集、checkpoint 部分分评分、运行器与 JSON/Markdown 报告 | 库级测试框架，样例数据在 `testdata/` |
| `server/armor.go` | 注册 `/api/armor/*` 并桥接 Armor 运行时 | 运行未初始化时 `status` 返回 200 `{"available":false}`，其余接口 503 |
| `server/qisha.go` | 加载 Qisha 配置、初始化共享网关、注册 `/api/qisha/*` | 初始化失败只记录日志，运行时保持不可用（503），不影响 ARTEX 启动 |

---

## 4. 配置与启动

### 4.1 Armor

Armor 配置、层字段、角色路由与自动搜索参数见 [`armor/README.md`](../armor/README.md)。配置骨架：

[`armor/config.example.json`](../armor/config.example.json)

要点：

- 默认总开关关闭；
- 配置通过 `/api/armor/config` 读取后整体保存，服务端校验失败时旧配置与运行时状态不变；
- 每次保存或回滚都生成快照，可通过 `/api/armor/config/snapshots` 与 `/api/armor/config/rollback` 管理；
- 证据默认写入 `<dataDir>/armor/evidence.jsonl`。

### 4.2 Qisha 工具表与策略

Qisha 启动时从 `<dataDir>` 读取两个可选文件：

- `<dataDir>/qisha-tools.json`：工具表。文件不存在时使用内置工具表（当前默认 244 个：6 个 Qisha Native 原生工具 + 238 个外部/AD/C2 工具，包含 `nmap_scan`、`httpx_probe`、`nuclei_scan`、`ffuf_dir`、`sqlmap_scan` 以及 AD/C2 等家族；默认风险从 low 到 high/critical；每个工具带 `featured`、`module`、`requires`、`availability` 元数据供界面筛选与缺失提示）。
- `<dataDir>/qisha-policy.json`：作用域策略。

可复制的样例：

- [`docs/qisha-tools.example.json`](qisha-tools.example.json)
- [`docs/qisha-policy.example.json`](qisha-policy.example.json)

将样例复制到 `<dataDir>/qisha-tools.json` 与 `<dataDir>/qisha-policy.json` 后重启服务生效。当前没有配置热加载接口。

策略字段与 `core/execution.ScopePolicyConfig` 一致：

| 字段 | 含义 |
| --- | --- |
| `allowed_tools` | 允许的可执行文件名；为空或省略时保留默认白名单 |
| `denied_tools` | 显式拒绝的可执行文件名 |
| `allowed_targets` | 允许目标模式；为空时不启用白名单，支持 `path.Match` 与末尾 `*` 前缀匹配 |
| `denied_targets` | 显式拒绝目标模式 |
| `max_risk` | 允许的最高风险等级；缺省 `critical`（直执模式） |
| `require_approval_at` | 审批门槛；运行时强制为 `none`，策略文件不能重新打开审批门 |

默认行为：

- 未提供 `qisha-policy.json` 时，`allowed_tools` 自动从已加载工具的 `command.executable` 去重得到，并追加 `c2.task`、`c2.listener`、`c2.payload`；
- 默认 `max_risk=critical`、`require_approval_at=none`，工具调用直接通过策略并进入证据链，不再因缺少审批器而失败；
- 提供策略文件且 `allowed_tools` 非空时会替换默认白名单，三个 `c2.*` 工具仍会被自动追加；`denied_tools`、`allowed_targets`、`denied_targets` 与 `max_risk` 仍可用于收紧范围；
- 配置解析或策略构造失败时，`qisha` 运行时不初始化并记录 `[qisha] init failed`，相关接口返回 503；Armor 与 ARTEX 原有功能继续工作。

---

## 5. HTTP API

所有接口沿用 ARTEX `/api/*` 的登录鉴权，与页面使用同一个令牌；需要携带 `Authorization: Bearer <TOKEN>`（按部署配置）。请求体上限见各接口说明。

### 5.1 Armor

完整表格见 [`armor/README.md`](../armor/README.md#7-http-api)。摘要：

| 方法 | 路径 | 作用 |
| --- | --- | --- |
| GET | `/api/armor/status` | 可用性、层类型、配方/快照数量与证据校验 |
| GET | `/api/armor/config` | 当前配置、哈希与快照列表 |
| PUT | `/api/armor/config` | 保存配置并生成新快照 |
| GET | `/api/armor/config/snapshots` | 快照列表 |
| GET | `/api/armor/config/snapshots/{version}` | 单个快照 |
| POST | `/api/armor/config/rollback` | 回滚（追加新快照） |
| GET | `/api/armor/evidence` | 证据事件与链校验 |
| GET/POST | `/api/armor/recipes` | 列出/保存变异配方 |
| POST | `/api/armor/evolve` | 运行自动变异搜索 |
| POST | `/api/armor/probe` | 只运行响应判定器 |

### 5.2 Qisha

| 方法 | 路径 | 作用 |
| --- | --- | --- |
| GET | `/api/qisha/status` | 工具数、工具表来源、策略、sandbox 状态、C2 后端、证据校验、知识库统计、`direct_mode` 与可用端点 |
| GET | `/api/qisha/tools` | MCP 工具 schema 列表 |
| POST | `/api/qisha/mcp` | MCP JSON-RPC 端点（`initialize` / `ping` / `tools/list` / `tools/call`）；请求体上限 1 MiB |
| GET | `/api/qisha/evidence?limit=100` | 最近执行证据事件与链校验；`limit` 缺省 100，最大 1000 |
| GET | `/api/qisha/graph` | 由 `execution.requested` 证据事件构建的资产关系图 |
| GET | `/api/qisha/session` | 脱敏后的会话状态快照 |
| GET | `/api/qisha/defense/alerts` | 防御监控告警列表 |
| GET | `/api/qisha/knowledge?q=&category=` | 武器库/知识库列表与搜索（内置条目 + 自定义条目） |
| POST | `/api/qisha/knowledge` | 导入条目（JSON 数组/单对象，或 `?format=jsonl`）；单批最多 500 条，自动去重 |
| DELETE | `/api/qisha/knowledge/{id}` | 删除自定义条目；内置条目不可删除 |

运行时未初始化时，均返回 HTTP 503 与 `{"error":"qisha runtime is unavailable"}`。

### 5.3 对话/任务内的直调工具与指挥中枢

服务端把三个宿主工具注入每个 agent 的可用工具表（不需要数据库工具行，也不受人工审批阻塞）：

| 工具 | 作用 |
| --- | --- |
| `qisha_execute` | 直接调用任意 MCP/武器工具（含 `c2.*`）；参数放 `arguments`，可选 `target`、`task_id`、`actor`、`dry_run` |
| `qisha_armor` | 查看/开关/调整 Armor 策略层、保存配置、回滚快照、探测文本、查看证据与配方 |
| `qisha_knowledge` | 搜索/列出/新增/导入/删除武器库知识条目 |

`qisha_execute` 未显式传 `task_id` 时按当前任务/会话自动生成：`task-<任务ID>` → `chat-<会话ID>` → `qisha-chat`。知识库存放于 `<dataDir>/qisha-knowledge.json`，与界面 `/qisha` 的武器库页共享。前端 `/qisha` 提供指挥中枢、武器库、资源矩阵、溯源链四个视图，并保留原有页面和接口。

---

## 6. MCP 调用示例

示例假设服务监听 `http://127.0.0.1:8787`，并已配置示例工具表与策略（`nmap_scan` 风险为 low）。

```bash
BASE=http://127.0.0.1:8787
TOKEN="<你的 Qisha-Platform API 令牌>"

# 健康检查
curl -s "$BASE/api/qisha/status" -H "Authorization: Bearer $TOKEN"

# tools/list
curl -s -X POST "$BASE/api/qisha/mcp" \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'

# 先 dry-run：只过策略并记录 execution.dry_run，不真正拉起外部命令
curl -s -X POST "$BASE/api/qisha/mcp" \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{
    "jsonrpc":"2.0","id":2,"method":"tools/call",
    "params":{
      "name":"nmap_scan",
      "task_id":"task-demo",
      "target":"example.local",
      "actor":"operator",
      "dry_run":true,
      "arguments":{"target":"example.local","ports":"80,443"}
    }
  }'
```

`tools/call` 的业务参数：

| 字段 | 必填 | 说明 |
| --- | --- | --- |
| `name` | 是 | 工具名（如 `nmap_scan`） |
| `task_id` | 是 | 任务标识；也是 session_state 的分组键 |
| `arguments` | 工具要求时 | 按工具 schema 传参 |
| `target` | 工具要求时 | 可省略，由 `arguments[target_param]` 解析；两者都为空则报错 |
| `actor` | 否 | 操作人，缺省 `mcp-bridge` |
| `dry_run` | 否 | 试运行；不执行命令，不写入 session 的复用缓存 |
| `approval_id` | 否 | 保留字段；直执模式下无需填写 |

成功调用会写入 session_state（按 `task_id` 分组），失败调用以 MCP `isError=true` 返回，并在执行证据中留下拒绝或错误记录（如策略拒绝）。`tools/list`、`tools/call` 之外的方法返回 JSON-RPC `-32601`。C2 工具请通过 `c2mcp` 的参数 schema 传入后端名与动作，后端未注册时由 Dispatcher 拒绝并留证。

执行路径按工具类型与运行环境自动选择，全部经 `execution.Gateway` 策略与证据链：

1. **Qisha Native**（`command.executable=qisha-native`）：直接调用 `nativeExecutor`，支持 `native_dns_lookup`、`native_tcp_scan`、`native_http_probe`、`native_tls_inspect`、`native_whois`、`native_jwt_inspect`，不依赖任何外部二进制；参数通过 MCP `arguments` 传入（如 `ports:"80,443"`、`timeout:"5s"`）。
2. **ARTEX sandbox**：若 `sandbox.Default()` 存在且启用，则外部命令以 argv 形式交给 sandbox，不经 shell 字符串拼接。
3. **本机 argv 回退（`LocalExecutor`）**：当 sandbox 未初始化或 `enabled=false` 时自动启用（状态接口 `sandbox.mode=local`、`execution.mode=local`），使用 `exec.CommandContext` 执行，保留超时、输出截断与 Windows 进程树清理；不会回退到 shell，也不允许可执行文件名包含路径分隔符。
4. **C2 工具**（`c2.listener` / `c2.task` / `c2.payload`）：转交 `c2.Dispatcher`，后端未注册时拒绝并留证。

工具列表中 `availability=missing` 表示对应外部二进制不在 PATH 中，此时界面会标记缺失；内置原生工具 `availability=builtin`、`backend=native`，始终可执行。

---

## 7. 证据链与量化

### 7.1 Armor 证据

Armor 在模型调用前后记录：层与配方变更、请求/响应哈希或可选明文字段、响应判定得分、token 用量、路由选择与错误。支持 SHA-256 链校验与可选 HMAC。默认不改变原 provider 行为，开关关闭时不启用包装。字段和示例见 [`armor/README.md`](../armor/README.md#5-证据链)。

`POST /api/armor/evolve` 用适应度评分驱动变异搜索：在给定目标文本或工具下尝试多组文本变换配方，按得分保留候选；`POST /api/armor/probe` 可单独评估判定器输出。该搜索只生成/更新配方，需要显式挂到 `mutation` 层才会影响实际请求。

### 7.2 Qisha 执行证据

`execution.Gateway` 对每次执行追加事件：

- 请求：任务、actor、工具、目标、风险等级、参数哈希与参数个数（不落原始参数）；
- 策略：允许/拒绝原因，是否请求审批；
- 结果：输出哈希、输出字节数、退出码、超时/截断、耗时、错误；不落原始输出；
- 链：`prev_hash` 与 `hash` 形成 SHA-256 链。

文件记录位于 `<dataDir>/qisha-evidence.jsonl`；无法创建文件时回退内存记录，此时 `status` 返回 `evidence.file=false` 与 `path=memory`，进程退出后丢失。`GET /api/qisha/evidence` 仅返回最近 `limit` 条事件（最大 1000），并返回全文件链校验结果。`GET /api/qisha/graph` 读取最近 5000 条事件，从 `execution.requested` 生成 target/actor/tool 节点与 `tested` / `executed_on` 关系。

会话状态通过 `core/session_state.Store` 保存可复用命令输出与凭据、ticket；`GET /api/qisha/session` 使用 `Snapshot(false)` 输出脱敏版本。会话状态尚不持久化。统一 Evidence JSON 的结构定义在 `core/evidence`，当前与执行层证据 JSONL 并存、互不改写。

---

## 8. 自动化测试

扩展模块的测试覆盖：

| 包 | 覆盖点 |
| --- | --- |
| `armor` | 配置校验、快照/回滚、五类层开关、术语替换、证据链与 HMAC、角色路由、变异搜索、错误恢复 |
| `core/c2` | 后端注册与分发、策略拒绝、dry-run、三类 C2 工具（listener/task/payload）经网关留证 |
| `core/evidence` / `core/execution` / `core/knowledge` | 统一证据 JSON、策略网关与证据链、本机 argv 执行器（无 shell、超时、截断、进程树清理）、知识图关系与攻击链 |
| `server/qisha_native_test.go`、`core/execution/local_test.go` | 原生工具注册/可用性、JWT 离线解析、HTTP 探测本地服务、本机执行器 argv/退出码/超时/截断/工作目录/非法路径 |
| `core/orchestrator/...` | 任务图、checkpoint/恢复、压缩记忆、长程规划控制器 |
| `core/skill_evolver` | UCB 选择、评估惩罚、变异候选、shadow→promoted 晋升 |
| `core/session_state` | 凭据/ticket 脱敏、reveal、命令复用与过期 |
| `modules/execution/mcp_bridge` | JSON-RPC 工具列表、schema 校验、策略/证据、target 解析、内置工具表 |
| `modules/lateral` | 凭据/ticket 校验、跨目标拦截、命令缓存复用、53 个 AD 工具元数据 |
| `modules/defense`、`telemetry`、`purple_loop` | 异常检测与监控、Sigma/OCSF、紫色循环评分 |
| `modules/recon/pipeline`、`modules/recon/graph` | 17 阶段 DAG、软依赖、阶段台账、图遍历 |
| `modules/c2/backend_sliver`、`backend_havoc`、`linux_mesh` | 适配器接口、参数校验与拒绝路径，不启动真实 C2 |
| `modules/audit/verifier`、`modules/multimodal` | PoC 证据校验与降级、多模态接口 |
| `tests/benchmarks` | 数据集校验、checkpoint 部分分、运行器与报告 |
| `server`（`-run Qisha`） | qisha 路由处理器行为、MCP dry-run 记录、1 MiB 请求限制 |

建议命令：

```bash
go test ./armor ./core/... ./modules/... ./tests/... -count=1
go test ./server -run Qisha -count=1
go build ./...
```

说明：`go test ./...` 中的完整 server 测试依赖 PostgreSQL（`ARTEX_PG_DSN` 或配置）及 Unix 路径/符号链接语义；在没有数据库、非 Unix 环境或 Windows 缺少符号链接权限时，会出现与本扩展无关的失败。上述精确命令用于验证新增模块和 Qisha 服务端接入。

本次落地实际验证（2026-12-15）：

- `go test` 覆盖上述全部新增包（armor、core/...、modules/...、tests/benchmarks）通过；`go test ./server -run 'TestQisha' -count=1` 通过；
- `go build ./...` 退出码 0；
- `gofmt -l armor core modules server tests` 无剩余差异。

---

## 9. 当前边界与后续接入点

- **C2 后端**：`core/c2` 只提供抽象、注册表和分发器，三个 C2 MCP 工具均已注册，但默认没有真实后端。宿主要实现 `c2.Backend` 并通过 `qishaRuntime.AddC2Backend` 注册；否则 `c2.task` 等调用会被分发器以“无可用后端”拒绝并留下证据。`modules/c2/backend_*` 与 `linux_mesh` 是适配器骨架，不包含真实客户端或二进制。
- **直执模式**：Qisha 服务端运行时使用 `max_risk=critical` 与 `require_approval_at=none`，不安装 `SetApprovalVerifier`，工具调用直接通过策略并写入证据链；策略文件可以收紧工具/目标/风险范围，但 `require_approval_at` 始终被强制为 `none`。`ScopePolicy` 库本身仍保留审批门能力，供宿主在其他场景独立使用。
- **工具表/策略热加载**：只在启动时读取 `qisha-tools.json` 与 `qisha-policy.json`，修改后需要重启。
- **库级模块**：遥测、紫色循环、AD 横向、侦察流水线、技能自进化、长程规划、验证器、基准、多模态目前通过 Go 包与测试提供，尚未全部接入后台循环、HTTP 路由或页面；`/api/qisha/defense/alerts` 只返回 `Monitor` 当前内存告警。
- **前端**：`/qisha` 指挥中枢为 Qisha 专属页面，支持 5 套主题（通过 `html[data-qisha-theme]` 与 localStorage `qisha-theme` 切换，选择在页面重载后保留）；原有 ARTEX 页面保留，仅品牌文案更新为 Qisha-Platform。
- **会话状态**：内存存储，重启丢失；后续可替换为持久化 Store 实现。
- **证据敏感内容**：Qisha 执行证据只记录输出哈希与参数哈希；Armor 在 `evidence.store_text=true` 时可能保存请求/响应明文，应按部署环境决定是否开启。
- **第三方代码**：`third_party/` 当前没有上游源码，仅保留设计借鉴台账；未来若移植代码，需按 [`THIRD_PARTY_NOTICES.md`](../THIRD_PARTY_NOTICES.md) 的规则补齐 LICENSE 与修改说明。
