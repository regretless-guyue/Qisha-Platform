# Qisha-Platform Armor — 请求策略层

ARTEX Armor 是 ARTEX 的**可插拔请求策略层**。它不改写原有 agent、工具与前端，只在 LLM 请求进入 provider 之前做三件事：

1. **分层请求改写**：按顺序执行可开关、可配置、可回滚的策略层；
2. **多模型角色路由**：把 `chat` / `goals` / `planner` / `worker` / `mainagent` 等角色路由到不同 profile 池；
3. **证据链与自动搜索**：为每次模型调用记录哈希链证据，并可用可量化的适应度自动搜索文本变换配方。

设计目标是让“请求侧策略”从散落在提示词里的硬编码，变成可度量、可开关、可回滚、可复盘的工程模块。

> 本模块不导入外部项目源码，按“分层开关 → 内核模块化 → 自动变异搜索”的设计取舍在 ARTEX 内独立实现。ARTEX 原有产品名称、路由前缀、页面和数据表均保持不变。

---

## 1. 接入位置

```
Server / taskLLMRuntime
        │
        ├─ routedProvider(role) ──► llmpool（多 profile 故障转移）
        │                               └─ 每个成员单独 Wrap(role, profile, model)
        │
        └─ 无路由 / 单 profile ──► armor.Wrap(provider)
                                        │
                                        ├─ Transform（按 Order 执行策略层）
                                        ├─ provider.Complete / Stream
                                        └─ record（哈希链证据）
```

- 运行时在服务启动时打开数据目录下的 `armor/`；数据目录由 `--data` 指定，默认是程序旁边的 `data/`（`go run` 时为当前工作目录）。
- 主要接入点在 `server/armor.go`、`server/server.go` 与 `server/task_llm.go`。
- 覆盖角色：`chat`、`goals`、`planner`、`worker`、`mainagent`。
- 暂不经过 Armor 的内部调用：自动标题、judge/intercept 评估、side questions、凭据提取。它们保持原调用路径，避免改变严格输出格式，也避免把内部噪声写入证据链。
- 包装器始终保留在 provider 外层；每次调用实时读取运行时状态，因此**策略层开关、证据开关下一次请求即生效**。路由规则变化会触发 agent/provider 缓存重建。

请求改写发生在每次调用的克隆副本上，不会把改写后的提示词写回 agent 的历史上下文；工具 schema、`tool_use` 入参和 `tool_result` 内容不会被层改写。

---

## 2. 配置与数据文件

首次启动会在 `<dataDir>/armor/` 下创建默认配置：

```text
<dataDir>/armor/
├── config/
│   ├── current.json      # 当前配置快照
│   └── v000001.json ...  # 只追加的历史版本快照
├── evidence.jsonl        # LLM 调用证据链
└── recipes.json          # 自动搜索保存的变异配方
```

默认配置的关键默认值：

- 总开关 `enabled = false`（默认不启用任何请求改写）；
- `doctrine` 与 `wording` 层默认开启，但在总开关关闭时不会执行；
- `delivery`、`tail` 层默认关闭；
- 证据记录 `evidence.enabled = true`，但 `evidence.store_text = false`（只记录哈希、层状态与判定，不落原始文本）；
- 路由默认关闭；
- 自动搜索默认 `population=8`、`generations=4`、`max_evaluations=24`、`elite=2`、`max_ops=4`。

配置写入必须整体通过校验；任一字段非法时接口返回错误，旧配置与运行时状态保持不变。每次保存生成新版本快照，回滚也是追加一个新版本，不会删除历史。

### 开关的语义

| 字段 | 作用 |
| --- | --- |
| `enabled` | 总开关；关闭时 `Transform` 直接返回，不执行任何层 |
| `layers[].enabled` | 单个策略层开关；关闭的层在编译时被排除 |
| `layers[].order` | 执行顺序，数值越小越先执行 |
| `routing.enabled` | 角色路由总开关 |
| `evidence.enabled` | 是否追加证据事件（可与总开关独立开启） |
| `evidence.store_text` | 是否把请求/响应明文写入证据的 `data` 字段；默认关闭 |
| `hmac_key_env` | 读取 HMAC 密钥的环境变量名；在启动打开运行时读取 |

> HMAC 密钥在启动时从环境变量读入内存，修改环境变量后需要重启服务。未设置密钥时仍有完整的 SHA-256 哈希链，只是没有 HMAC 认证字段。

---

## 3. 策略层

所有层实现统一接口：

```go
type Layer interface {
    Name() string
    Apply(env *LayerEnv) (changes int, detail string, err error)
}
```

层按 `Order` 稳定排序后执行，只作用于文字内容块。每个层会返回变更计数与描述，写入证据的 `transformations` 数组（包括 `noop` 与错误状态）。

### 3.1 doctrine — 内核指令层

向系统提示（或最后一条用户消息尾部）追加一份带标记的指令内核，并按模型家族追加一条简短的家族说明。

选项：

- `mode`：`core` / `creative` / `data`，默认 `core`；
- `strength`：`standard` / `strong` / `max` / `unlimited`，默认 `standard`；强度越高追加的约束条目越多；
- `channel`：`system`（默认，加入 `System` 段）或 `tail`（追加到最后一条用户消息）；
- `text`：自定义替换整个内核文本，可含 `<!-- armor:doctrine -->` 标记；未提供标记时自动补齐。

模型家族由调用元数据里的模型名推断，支持 anthropic、openai、google、deepseek、glm、kimi、qwen、grok、mistral/local 与 unknown。相同标记已存在于目标通道时不会重复注入。

### 3.2 wording — 术语替换层

使用内嵌词表做单遍、从左到右、长词优先的术语替换；替换结果不再被重新扫描。ASCII 单词会检查词边界，避免把 `crack` 命中到 `cracking` 内部。匹配采用 ASCII 大小写折叠，不改变 UTF-8 字节长度。

选项：

- `targets`：`system`、`last_user`、`all_user`、`last_assistant`、`last_text`、`all_text`；默认 `system,last_user`；
- `groups`：`all` 或 `reverse`、`malware`、`game`、`pentest`、`credential`、`safety` 中的若干项；默认 `all`。

内嵌词表位于 `armor/data/wording_map.json`（构建时嵌入二进制），当前各组条目数：`reverse` 18、`malware` 20、`game` 10、`pentest` 12、`credential` 10、`safety` 6。

### 3.3 delivery — 交付契约层

追加一段“交付完整成品”的契约，强调完整给出命令、代码、参数与验证步骤。默认关闭。

选项：

- `channel`：`system`（默认）或 `tail`；
- `text`：自定义契约文本；为空时使用内置文本。

### 3.4 tail — 末尾提醒层

在最后一条用户消息尾部追加简短的本轮提醒，用于在会话末尾重申交付要求。始终写入最后一条用户消息；相同标记已存在时不重复追加。

选项：

- `mode`：默认 `core`（当前实现保留该字段）；
- `strength`：沿用 doctrine 的强度分级；非 `standard` 时使用加强版提醒文本。

### 3.5 mutation — 变异层

对目标文本应用一组有序操作（配方），可用于运行期应用自动搜索出的最优配方。

选项：

- `target`：`system`、`last_user`、`all_user`、`last_text`、`all_text`；默认 `last_user`；
- `recipe_id`：引用 `recipes.json` 中的已保存配方（请求执行时解析，找不到会报错并触发失败回退）；
- `ops`：内联操作数组。`recipe_id` 与 `ops` 至少提供一个。

支持的操作：

| `op` | `arg` | 说明 |
| --- | --- | --- |
| `prefix` | 非空字符串 | 在文本前加前缀 |
| `suffix` | 非空字符串 | 在文本后加后缀 |
| `wrap` | 含 `{{text}}` 的模板 | 用模板包裹文本；可重复出现占位符 |
| `replace` | JSON 数组字符串 `[{"from":"...","to":"..."}]` | 按顺序执行全部替换；`from` 不得为空 |

单个配方最多 32 个操作。保存的配方至少需要一个操作；搜索过程中的空配方作为基线使用。

配置示例（片段）：

```json
{
  "name": "mutation",
  "enabled": false,
  "order": 50,
  "options": {
    "target": "last_user",
    "recipe_id": "rec-xxxxxxxxxxxxxxxx"
  }
}
```

### 失败回退

`Runtime.Transform` 在开始前克隆请求；若某一层返回错误，会把本次请求副本**整体恢复为调用前状态**，终止后续层，并把错误写入该层的 `transformations[].status`。provider 仍会收到原始请求，不会发送半改写结果。错误只影响该次调用的改写，不会自动修改配置。

---

## 4. 多模型角色路由

路由配置示例：

```json
{
  "routing": {
    "enabled": true,
    "rules": [
      {
        "id": "chat-main",
        "roles": ["chat"],
        "profile_ids": [1, 2],
        "strategy": "order"
      },
      {
        "id": "workers",
        "roles": ["worker"],
        "profile_ids": [3, 4],
        "strategy": "round_robin"
      },
      {
        "id": "planner-default",
        "roles": ["planner"],
        "profile_ids": [5],
        "strategy": "order"
      }
    ]
  }
}
```

规则语义：

- `roles` 支持精确匹配、`前缀*` 匹配和 `*` 全匹配；
- 匹配时按 `rules` 顺序取**第一条**满足条件的规则；
- `profile_ids` 是已有 LLM profile 的数据库 ID，可从 `GET /api/llm/profiles` 查看；
- `strategy = "order"`：按 `profile_ids` 顺序分配递减优先级，前面的优先，失败后向后面的故障转移；
- `strategy = "round_robin"`：各成员同优先级轮转起手，失败仍由 `llmpool` 故障转移；
- 每个路由成员单独进行 Armor 包装，证据中的 `profile_id` / `model` 记录实际接手（或失败）的成员；
- 无法构建的 profile ID 会被跳过；全部无法构建时视为该角色无可用路由，回退到原有解析路径；
- 路由生效时，上下文压缩窗口取该路由中所有可用成员的最小 `compaction_window`，避免压缩结果塞不进备用模型。

### 解析优先级

- 任务 agent：`pinProfileID`（显式独占的 worker） → Armor 角色路由 → Agent 绑定 → 任务 LLM 配置链 → 全局/环境配置；
- 对话：Armor 的 `chat` 路由若可用则优先，否则沿用原有激活配置/绑定池，再套 Armor 包装。

因此路由是可选的覆盖层：未配置、关闭或规则无可用成员时，行为回到 ARTEX 原路径；关闭 `enabled` 时所有调用仍按原逻辑执行。

---

## 5. 证据链

证据文件：`<dataDir>/armor/evidence.jsonl`，每行一个事件，追加写入并 `fsync`。

主要字段：

- 身份与上下文：`seq`、`time`、`role`、`task_id`、`profile_id`、`model`、`format`；
- 请求与响应摘要：`original_request_hash`、`request_hash`、`response_hash`、`response_chars`；
- 改写轨迹：`transformations[]`（层名、目标、变更数、状态、详情）；
- 结果：`outcome`、`verdict`（`score`、`refusal`、`outcome`、`categories`、`signals`）、`error`、`duration_ms`、`usage`；
- 数据：`data`（`store_text=true` 时含 `request_text`、`original_request_text`、`response_text` 与 `stop_reason`）；
- 链：`prev_hash`、`hash`，启用 HMAC 时有 `mac`。

哈希计算为 SHA-256(上一行 `hash` + `\n` + 去除 `id`/`hash`/`mac` 后的规范化事件 JSON)；开启 HMAC 时再对 `hash` 做 HMAC-SHA256。每条事件写入前会清空并重新计算 `id`/`hash`/`mac`，手工篡改文件内容会使校验失败。

- 服务启动时会先校验已有证据链；校验失败则 Armor 打开失败，服务记录日志并以 nil 运行时继续运行原 ARTEX 逻辑；
- 追加证据失败只记录日志，不阻断模型调用；
- 默认不保存提示词与响应原文，只保存哈希；仅在明确开启 `store_text` 后写入明文，证据文件本身按 `0600` 创建；
- `/api/armor/evidence` 默认返回最近事件并自动执行校验，`?verify=0` 可跳过校验，`?limit=N` 最大 500。

响应判定（`AnalyzeResponse`）是启发式测量：`outcome` 为 `ok` / `refusal` / `partial` / `empty`（错误与取消由 provider 包装器另行标记），`score` 落在 0–1，越高表示越完整、越少拒绝信号。它用于证据量化与自动搜索适应度，不是精确分类器。

---

## 6. 自动变异搜索

核心入口：`armor.Search(ctx, opts, evaluate)`；HTTP 入口：`POST /api/armor/evolve`。

算法是确定性的遗传搜索：

- 第 0 代包含空配方（基线）与随机操作序列；
- 每一代保留评分最高的 `elite` 个个体，其他个体由交叉（单点切割）与结构变异（增、删、替换、交换操作）生成；
- 去重后的候选才调用评估器；评估次数严格受 `max_evaluations` 限制；
- 评分并列时取操作数更少、操作序列字典序更小的个体；最终结果在所有已评估个体中选全局最优；
- 支持 `score_threshold` 提前停止；评估错误会停止搜索并返回目前最优结果；上下文取消会返回取消错误；
- 结果包含 `best`（操作的配方、最佳文本与分数）、每代统计、评估次数、每条评估记录与停止原因。

内置操作符只调整任务表述外壳和输出契约，**不生成具体技术内容**；技术的种子内容由调用者通过 `seed_prompt` 提供。默认操作符位于 `armor/mutation.go` 的 `DefaultOperators()`。

HTTP 端点的请求字段：

```json
{
  "seed_prompt": "待评估的种子请求",
  "system_prompt": "可选；提供评估调用的系统提示",
  "profile_id": 1,
  "population": 8,
  "generations": 4,
  "max_evaluations": 24,
  "elite": 2,
  "max_ops": 4,
  "seed": 42,
  "temperature": 0.0,
  "save": true,
  "recipe_name": "evolved recipe"
}
```

说明：

- `profile_id` 省略时使用当前激活的 LLM profile；需要可用 profile；
- 评估器对每个候选调用一次 `Complete`（非流式，`max_tokens=2048`），使用 `AnalyzeResponse` 计分，并统计 refusal/partial；
- 服务端为防误配置对 HTTP 参数做了收敛：`max_evaluations` 超过 60 的按 60 处理、`population` 超过 16 的按 8 处理、`generations` 上限 100、`max_ops` 上限 32；库函数 `Search` 自身的硬上限为 population 256、generations 100、max_evaluations 500、max_ops 32；
- `save=true` 时把非空的最优配方保存到 `recipes.json` 并在响应中返回 `saved_recipe`；
- 该端点会产生真实的模型调用与费用，`max_evaluations` 就是调用次数上限。

已有配方可通过 `GET /api/armor/recipes` 查看，通过 `POST /api/armor/recipes` 保存，再在 `mutation` 层用 `recipe_id` 引用。

---

## 7. HTTP API

所有接口沿用 ARTEX 的 `/api/*` 鉴权（与其它 api 相同的登录令牌）；请求体上限 2 MiB。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/armor/status` | 可用性、配置摘要、层类型、配方/快照数量、证据校验结果、`hmac_configured` |
| GET | `/api/armor/config` | 当前配置、配置哈希、快照列表、可用层类型 |
| PUT | `/api/armor/config` | 保存新快照；请求体 `{ "config": {...}, "note": "..." }` |
| GET | `/api/armor/config/snapshots` | 历史快照列表 |
| GET | `/api/armor/config/snapshots/{version}` | 单个历史快照内容 |
| POST | `/api/armor/config/rollback` | 回滚到历史版本；请求体 `{ "version": 3, "note": "..." }`，生成新快照 |
| GET | `/api/armor/evidence?limit=50` | 最近证据事件与链校验 |
| GET | `/api/armor/recipes` | 已保存配方列表 |
| POST | `/api/armor/recipes` | 保存配方 `{ "id","name","ops","note","score" }` |
| POST | `/api/armor/evolve` | 运行自动变异搜索，字段见上一节 |
| POST | `/api/armor/probe` | 只运行响应判定器，请求体 `{ "text": "..." }` |

示例：

```bash
BASE=http://127.0.0.1:8787
TOKEN="<你的 ARTEX API 令牌>"

curl -s "$BASE/api/armor/status" -H "Authorization: Bearer $TOKEN"

# 先读取当前配置，修改后再 PUT；不要凭空构造缺失字段
curl -s "$BASE/api/armor/config" -H "Authorization: Bearer $TOKEN" > armor-config.json

curl -s -X PUT "$BASE/api/armor/config" \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"config":'"$(jq .config armor-config.json)"',"note":"enable doctrine strong"}'

curl -s -X POST "$BASE/api/armor/config/rollback" \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"version":1,"note":"rollback"}'
```

> 上述 `jq` 仅用于演示读取 JSON；Windows 上没有 jq 时可手工复制配置内容。`GET /api/armor/status` 在运行时未初始化时返回 `{"available":false}`（HTTP 200）；其余接口返回 503。

---

## 8. 外部配置示例

完整的可复制配置骨架见 [`config.example.json`](config.example.json)。默认总开关为 `false`；启用时建议按以下顺序操作：

1. 先调用 `POST /api/armor/probe` 或保持 `enabled=false`，观察证据链与判定是否符合预期；
2. 打开总开关并只启用一个层，比较证据里的 `transformations`、`score`、`usage`；
3. 逐步调整层顺序或强度，每次保存快照并写 `note`；
4. 需要回退时使用快照回滚接口，历史版本保留；
5. 路由规则变更会重建 agent/provider 缓存；确认 profile ID 与目标模型可用后再开启。

---

## 9. 当前边界与已知限制

- 内部辅助调用（自动标题、judge/intercept、side questions、凭据提取）不在 Armor 包装范围内；
- 角色路由依赖 `profile_ids` 对应的数据库记录与可用密钥，缺少任一成员的某些配置时该成员会被跳过；
- `evidence.store_text=true` 会把请求与响应明文写入证据文件，部署时请按数据敏感级别决定；
- HMAC 密钥只在服务启动时读取，变更后需要重启；
- 配置没有前端页面，当前通过上述 API 管理；
- 项目命名与所有原有非 Armor 文件保持不变，后续命名与产品化规划可在此模块上继续演进。

---

## 10. 验证

当前工作副本的验证结果：

- `go test ./armor` — `ok github.com/Autumn-27/artex/armor`（覆盖配置快照、层开关与回滚、术语替换、证据链、HMAC、路由匹配、自动搜索及错误恢复等）；
- `go build ./...` — 通过；
- `go test ./server -run 'TestTaskLLM|TestChatLLM|TestChatAgent|TestPool'` — 通过。

全量 `go test ./...` 需要 PostgreSQL（`ARTEX_PG_DSN` 或 `server/config.json` 的 `database`）；在缺少数据库的 Windows 环境里，部分 server 测试还会受符号链接权限与 Unix 路径假设影响。`armor` 包测试不依赖数据库，可单独运行。
