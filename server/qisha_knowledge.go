package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// KnowledgeEntry is one reusable methodology / payload note in the Qisha
// weapon library. Built-in entries are curated playbooks; imported entries are
// operator-owned notes and live in dataDir/qisha-knowledge.json.
type KnowledgeEntry struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Category  string    `json:"category"`
	Tags      []string  `json:"tags,omitempty"`
	Content   string    `json:"content"`
	Source    string    `json:"source,omitempty"`
	Builtin   bool      `json:"builtin"`
	CreatedAt time.Time `json:"created_at,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

type knowledgeStore struct {
	mu     sync.RWMutex
	path   string
	custom []KnowledgeEntry
	seq    uint64
}

type knowledgeFile struct {
	Version int              `json:"version"`
	Items   []KnowledgeEntry `json:"items"`
}

func newKnowledgeStore(dataDir string) (*knowledgeStore, error) {
	s := &knowledgeStore{}
	if dataDir != "" {
		s.path = filepath.Join(dataDir, "qisha-knowledge.json")
		raw, err := os.ReadFile(s.path)
		if err == nil && len(strings.TrimSpace(string(raw))) > 0 {
			var file knowledgeFile
			if jerr := json.Unmarshal(raw, &file); jerr != nil {
				return nil, fmt.Errorf("qisha knowledge: %w", jerr)
			}
			for _, item := range file.Items {
				item.Builtin = false
				if strings.TrimSpace(item.ID) == "" {
					item.ID = s.nextID()
				}
				s.custom = append(s.custom, item)
			}
		} else if err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("qisha knowledge: %w", err)
		}
	}
	return s, nil
}

func (s *knowledgeStore) nextID() string {
	if s == nil {
		return ""
	}
	n := atomic.AddUint64(&s.seq, 1)
	return fmt.Sprintf("k-%d-%d", time.Now().UnixNano(), n)
}

func (s *knowledgeStore) persistLocked() error {
	if s == nil || s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(knowledgeFile{Version: 1, Items: s.custom}, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *knowledgeStore) allLocked() []KnowledgeEntry {
	out := make([]KnowledgeEntry, 0, len(builtinKnowledge())+len(s.custom))
	out = append(out, builtinKnowledge()...)
	out = append(out, s.custom...)
	return out
}

func (s *knowledgeStore) List(category, query string) []KnowledgeEntry {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	entries := s.allLocked()
	s.mu.RUnlock()
	category = strings.TrimSpace(category)
	q := strings.ToLower(strings.TrimSpace(query))
	terms := strings.Fields(q)
	out := make([]KnowledgeEntry, 0, len(entries))
	for _, e := range entries {
		if category != "" && e.Category != category {
			continue
		}
		if len(terms) > 0 && !knowledgeMatch(e, terms) {
			continue
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Builtin != out[j].Builtin {
			return out[i].Builtin
		}
		if out[i].Category != out[j].Category {
			return out[i].Category < out[j].Category
		}
		return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title)
	})
	return out
}

func knowledgeMatch(e KnowledgeEntry, terms []string) bool {
	hay := strings.ToLower(strings.Join([]string{e.Title, e.Category, strings.Join(e.Tags, " "), e.Content, e.Source}, "\n"))
	for _, term := range terms {
		if !strings.Contains(hay, term) {
			return false
		}
	}
	return true
}

// Search ranks entries by term hits and returns short, directly usable notes.
func (s *knowledgeStore) Search(query, category string, limit int) []KnowledgeEntry {
	if s == nil {
		return nil
	}
	if limit <= 0 || limit > 50 {
		limit = 8
	}
	terms := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	s.mu.RLock()
	entries := s.allLocked()
	s.mu.RUnlock()
	type scored struct {
		e     KnowledgeEntry
		score int
	}
	var hits []scored
	for _, e := range entries {
		if category != "" && e.Category != category {
			continue
		}
		score := 0
		hayTitle := strings.ToLower(e.Title)
		hay := strings.ToLower(strings.Join([]string{e.Title, e.Category, strings.Join(e.Tags, " "), e.Content}, "\n"))
		for _, term := range terms {
			if strings.Contains(hayTitle, term) {
				score += 10
			}
			if strings.Contains(hay, term) {
				score += 2
			}
		}
		if len(terms) == 0 || score > 0 {
			hits = append(hits, scored{e: e, score: score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return strings.ToLower(hits[i].e.Title) < strings.ToLower(hits[j].e.Title)
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]KnowledgeEntry, 0, len(hits))
	for _, hit := range hits {
		out = append(out, hit.e)
	}
	return out
}

type knowledgeInput struct {
	Title    string   `json:"title"`
	Category string   `json:"category"`
	Tags     []string `json:"tags"`
	Content  string   `json:"content"`
	Source   string   `json:"source"`
}

func normalizeKnowledgeInput(in knowledgeInput) (KnowledgeEntry, error) {
	title := strings.TrimSpace(in.Title)
	content := strings.TrimSpace(in.Content)
	if title == "" || content == "" {
		return KnowledgeEntry{}, fmt.Errorf("knowledge entry needs title and content")
	}
	category := strings.TrimSpace(in.Category)
	if category == "" {
		category = "未分类"
	}
	tags := make([]string, 0, len(in.Tags))
	seen := map[string]bool{}
	for _, tag := range in.Tags {
		tag = strings.TrimSpace(tag)
		if tag != "" && !seen[strings.ToLower(tag)] {
			seen[strings.ToLower(tag)] = true
			tags = append(tags, tag)
		}
	}
	now := time.Now().UTC()
	return KnowledgeEntry{
		Title:     title,
		Category:  category,
		Tags:      tags,
		Content:   content,
		Source:    strings.TrimSpace(in.Source),
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

func (s *knowledgeStore) Add(inputs []knowledgeInput) (imported, skipped int, added []KnowledgeEntry, err error) {
	if s == nil {
		return 0, 0, nil, fmt.Errorf("knowledge store is unavailable")
	}
	if len(inputs) == 0 {
		return 0, 0, nil, fmt.Errorf("no knowledge entries supplied")
	}
	if len(inputs) > 500 {
		return 0, 0, nil, fmt.Errorf("at most 500 knowledge entries per import")
	}
	prepared := make([]KnowledgeEntry, 0, len(inputs))
	for _, in := range inputs {
		entry, nerr := normalizeKnowledgeInput(in)
		if nerr != nil {
			return 0, 0, nil, nerr
		}
		prepared = append(prepared, entry)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	type dedupe struct{ title, content string }
	existing := map[dedupe]bool{}
	for _, e := range s.allLocked() {
		existing[dedupe{strings.ToLower(strings.TrimSpace(e.Title)), strings.ToLower(strings.TrimSpace(e.Content))}] = true
	}
	for _, entry := range prepared {
		key := dedupe{strings.ToLower(entry.Title), strings.ToLower(entry.Content)}
		if existing[key] {
			skipped++
			continue
		}
		entry.ID = s.nextID()
		existing[key] = true
		s.custom = append(s.custom, entry)
		added = append(added, entry)
		imported++
	}
	if imported > 0 {
		if perr := s.persistLocked(); perr != nil {
			s.custom = s.custom[:len(s.custom)-imported]
			return 0, skipped, nil, perr
		}
	}
	return imported, skipped, added, nil
}

func (s *knowledgeStore) Delete(id string) error {
	if s == nil {
		return fmt.Errorf("knowledge store is unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range builtinKnowledge() {
		if e.ID == id {
			return fmt.Errorf("built-in knowledge entries cannot be deleted")
		}
	}
	for i, e := range s.custom {
		if e.ID == id {
			removed := s.custom[i]
			s.custom = append(s.custom[:i], s.custom[i+1:]...)
			if err := s.persistLocked(); err != nil {
				s.custom = append(s.custom[:i], append([]KnowledgeEntry{removed}, s.custom[i:]...)...)
				return err
			}
			return nil
		}
	}
	return os.ErrNotExist
}

func (s *knowledgeStore) Stats() map[string]any {
	if s == nil {
		return map[string]any{"total": 0, "builtin": 0, "custom": 0, "categories": map[string]int{}}
	}
	s.mu.RLock()
	entries := s.allLocked()
	s.mu.RUnlock()
	categories := map[string]int{}
	custom := 0
	for _, e := range entries {
		categories[e.Category]++
		if !e.Builtin {
			custom++
		}
	}
	return map[string]any{
		"total":      len(entries),
		"builtin":    len(entries) - custom,
		"custom":     custom,
		"categories": categories,
		"path":       s.path,
	}
}

func (s *Server) qishaKnowledgeList(w http.ResponseWriter, r *http.Request) {
	rt := s.qishaRuntimeOr503(w)
	if rt == nil {
		return
	}
	if rt.knowledge == nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": []KnowledgeEntry{}, "stats": map[string]any{"total": 0}})
		return
	}
	q := r.URL.Query()
	items := rt.knowledge.List(strings.TrimSpace(q.Get("category")), q.Get("q"))
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"stats": rt.knowledge.Stats(),
	})
}

func (s *Server) qishaKnowledgeImport(w http.ResponseWriter, r *http.Request) {
	rt := s.qishaRuntimeOr503(w)
	if rt == nil {
		return
	}
	if rt.knowledge == nil {
		writeErr(w, http.StatusServiceUnavailable, "knowledge store is unavailable")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "read import body: "+err.Error())
		return
	}
	if len(body) > 4<<20 {
		writeErr(w, http.StatusRequestEntityTooLarge, "import exceeds 4 MiB")
		return
	}
	inputs, err := parseKnowledgeImport(body, r.URL.Query().Get("format"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	imported, skipped, added, err := rt.knowledge.Add(inputs)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"imported": imported,
		"skipped":  skipped,
		"items":    added,
		"stats":    rt.knowledge.Stats(),
	})
}

func (s *Server) qishaKnowledgeDelete(w http.ResponseWriter, r *http.Request) {
	rt := s.qishaRuntimeOr503(w)
	if rt == nil {
		return
	}
	if rt.knowledge == nil {
		writeErr(w, http.StatusServiceUnavailable, "knowledge store is unavailable")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, "knowledge id is required")
		return
	}
	if err := rt.knowledge.Delete(id); err != nil {
		if os.IsNotExist(err) {
			writeErr(w, http.StatusNotFound, "knowledge entry not found")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "stats": rt.knowledge.Stats()})
}

func parseKnowledgeImport(raw []byte, format string) ([]knowledgeInput, error) {
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "jsonl" || format == "ndjson" {
		var inputs []knowledgeInput
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var one knowledgeInput
			if err := json.Unmarshal([]byte(line), &one); err != nil {
				return nil, fmt.Errorf("invalid jsonl line: %w", err)
			}
			inputs = append(inputs, one)
		}
		return inputs, nil
	}
	var top any
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, fmt.Errorf("import data must be a JSON object or array")
	}
	if obj, ok := top.(map[string]any); ok {
		if list, ok := obj["items"].([]any); ok {
			top = list
		} else {
			top = []any{obj}
		}
	}
	list, ok := top.([]any)
	if !ok {
		return nil, fmt.Errorf("import data must be a JSON object or array of objects")
	}
	inputs := make([]knowledgeInput, 0, len(list))
	for i, rawItem := range list {
		obj, ok := rawItem.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("item %d is not an object", i+1)
		}
		inputs = append(inputs, knowledgeInput{
			Title:    knowledgeStringValue(obj["title"]),
			Category: knowledgeStringValue(obj["category"]),
			Tags:     stringSliceValue(obj["tags"]),
			Content:  knowledgeStringValue(obj["content"]),
			Source:   knowledgeStringValue(obj["source"]),
		})
	}
	return inputs, nil
}

func knowledgeStringValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func stringSliceValue(v any) []string {
	switch x := v.(type) {
	case string:
		parts := strings.Split(x, ",")
		out := make([]string, 0, len(parts))
		for _, part := range parts {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	default:
		return nil
	}
}

func builtinKnowledge() []KnowledgeEntry {
	src := "Qisha 内置整理 / 参考 swisskyrepo/PayloadsAllTheThings (MIT)"
	pat := func(url string) string {
		return src + " — https://github.com/swisskyrepo/PayloadsAllTheThings/blob/master/" + url
	}
	now := time.Unix(0, 0).UTC()
	entry := func(id, title, category, tags, content, source string) KnowledgeEntry {
		return KnowledgeEntry{
			ID: "builtin-" + id, Title: title, Category: category,
			Tags: strings.Split(tags, ","), Content: strings.TrimSpace(content),
			Source: source, Builtin: true, CreatedAt: now, UpdatedAt: now,
		}
	}
	return []KnowledgeEntry{
		entry("recon", "资产测绘与侦察工作流", "侦察与资产", "recon,subdomain,httpx,gau,js",
			`1. 被动收集：子域名、历史 URL、证书透明日志、公开代码与搜索引擎；记录来源与时间。
2. 生存与指纹：httpx 批量探测状态码/标题/TLS/技术栈，whatweb/技术指纹交叉确认。
3. 接口发现：从 JS bundle 提取 api/v1 路径、参数名、GraphQL、WebSocket；用 gau/wayback 补历史入口。
4. 去重与分层：按根域、资产类型、端口、状态、技术栈建资产表；只对“高价值/可验证”入口深挖。
5. 输出：资产、入口、参数、认证状态、发现时间、证据链接，形成可复测清单。`,
			src),
		entry("sqli", "SQL 注入检测与利用清单", "注入", "sqli,sqlmap,union,blind,boolean,time",
			`入口判断：单双引号、反斜杠、分号、注释符、算术表达式前后响应差异；参数位置覆盖 GET/POST/JSON/Header/Cookie。
	DBMS 指纹：数据库类型决定报错语法、注释符、字符串拼接与函数；先识别再选载荷。
	常用验证：
	- 布尔：' AND '1'='1 与 ' AND '1'='2 对比（注意正确 URL 编码）。
	- 报错：' AND extractvalue(1,concat(0x7e,(SELECT version())))-- -
	- 时间：' AND SLEEP(5)-- -（先确认基线耗时与重复性）
	- UNION：先求列数与回显位，再做数据提取。
	工程化：sqlmap 先低风险探测，再按 DBMS/注入点定制 --technique=tamper；盲注优先 OAST/时间确认，避免盲目全量跑。
	证据：保存原始请求、响应差异、时间基线、DBMS 版本与受影响对象；报告写清触发参数和复现步骤。`, pat("SQL%20Injection/README.md")),
		entry("xss", "XSS 上下文与绕过基线", "Web 漏洞", "xss,dom,csp,encoding,sanitizer",
			`先判上下文：HTML 文本、属性值、URL、JS 字符串、事件处理器、DOM sink（innerHTML/eval/location）。
	最小验证：HTML 文本 <script>alert(1)</script> 或 <img src=x onerror=alert(1)>；属性内用 \" 闭合；JS 字符串内用 ';(function(){alert(1)})();//。
	测试点：反射点、存储点、文件上传预览、URL fragment、postMessage、markdown 渲染与富文本。
	绕过思路：大小写/双写、HTML 实体、JS Unicode、SVG、事件属性、模板语法；先看响应编码与过滤行为，不盲堆载荷。
	证据：记录未编码位置、浏览器上下文、最终执行效果与影响（数据读取/会话风险）；不要只交一个 alert 弹窗。`, pat("XSS%20Injection/README.md")),
		entry("ssrf", "SSRF 内网与元数据探测", "服务端漏洞", "ssrf,metadata,gopher,dns,redirect",
			`输入点：URL 抓取、图片/文件上传预览、webhook、PDF 生成、代理、导入导出、PDF/XML 解析。
	基线验证：替换 url 为 http://127.0.0.1:PORT/、http://[::1]/、localhost、组织内域；用 OAST/自建回调确认出网与回显差异。
	绕过思路：短链/DNS 重绑定/302 跳转、IPv6 与整数 IP 表示、URL 用户信息、CRLF、gopher/文件协议（视客户端支持）。
	元数据：先探测云厂商端点，再读角色凭据；IMDSv2 需 PUT 获取 token；只持有证明泄漏所需的最小证据。
	排查：区分“服务端访问失败”“前端仅校验”“网络出口策略”；记录 DNS 解析与响应时间帮助确认。`, pat("Server%20Side%20Request%20Forgery/README.md")),
		entry("lfi", "文件包含与路径穿越", "服务端漏洞", "lfi,rfi,traversal,php-filter,log-poison",
			`路径穿越基线：../../../../etc/passwd（Linux）、..\\..\\windows\\win.ini（Windows）、URL 编码与双重编码变体；注意规范化层级。
	PHP 包装器：php://filter/convert.base64-encode/resource=index.php 读源码；检查 allow_url_include 再考虑 RFI。
	日志投毒：User-Agent/Referer 写入可读日志，再 LFI 包含日志；确认日志路径与权限。
	文件上传联动：确认临时文件、扩展名过滤与解析位置；不要盲猜路径，使用报错与源码反馈。
	证据：请求编码原文、服务端解析结果、读取到的文件路径与内容摘要。`, pat("File%20Inclusion/README.md")),
		entry("cmdi", "命令注入与参数注入", "注入", "command injection,blind,argument,shell",
			`先找输入点：文件名、域名解析、ping/traceroute、模板、压缩/解压参数。
	基线：;id、|id、&& id、$(id)、反引号；测试前记录正常输出与反射位置。
	盲注：sleep 5 或 OAST 回调，比较响应延迟与 DNS 请求；过滤绕过可尝试换行、无空格 IFS、花括号展开、引号与转义。
	参数注入：目标程序把参数当开关时，尝试 --help、-o、文件路径注入；注意与原业务参数的组合。
	证据：输入、注入位置、时间差/回连、执行用户与权限；报告区分直接 RCE、回显与仅 OAST 证明。`, pat("Command%20Injection/README.md")),
		entry("upload", "文件上传绕过与验证", "Web 漏洞", "upload,extension,mime,polyglot,htaccess",
			`先确认：上传存储路径、文件名处理、扩展名白名单/黑名单、MIME 校验、图片二次渲染、访问 URL 与解析容器。
	常见测试：大小写/双扩展/尾随空格点号、.htaccess 覆盖、图片内嵌脚本、Content-Type 与魔数不一致、分片或 PUT 上传。
	验证顺序：上传 -> 获取返回 URL/路径 -> GET 访问 -> 观察是否解析；不要假设上传成功就等于 RCE。
	证据：原始 multipart、文件名、服务器返回路径、访问结果、解析器错误或执行输出。`, pat("Upload%20Insecure%20Files/README.md")),
		entry("idor", "越权与对象级访问控制", "访问控制", "idor,bfla,access-control,api",
			`测试矩阵：同一账号 vs 另一账号、不同角色、匿名用户；对象 ID、父资源 ID、租户 ID、批量接口。
	手法：替换路径/JSON/表单/GraphQL 参数中的数字、UUID、邮箱、租户；尝试 GET/PUT/PATCH/DELETE 与批量操作；不要忽略导出/下载接口。
	判据：返回数据、状态码、提示语、可修改性与副作用四类证据；避免只凭 200 认定越权。
	报告：标明角色 A/B、请求前后对象、可读取或修改的字段、是否影响其他租户。`, pat("Insecure%20Direct%20Object%20References/README.md")),
		entry("auth", "认证、会话与逻辑漏洞", "访问控制", "auth,jwt,reset,mfa,race",
			`认证面：默认口令/弱口令、注册与邀请、找回密码、验证码/OTP、绑定与换绑、记住我、第三方登录。
	JWT：检查 alg/none、签名密钥强度、kid/jku 注入、过期与撤销、Refresh Token 轮换；先确认服务器实际校验路径。
	流程：验证码重放与并发（race）、步骤跳过、参数篡改、邮箱/手机号规范化差异、IDOR 联动。
	证据：请求序列、状态变化、令牌/会话前后差异、影响账号与修复建议。`, src),
		entry("ad", "Active Directory 侦察与攻击路径", "内网与AD", "ad,kerberos,ldap,bloodhound,adcs,delegation",
			`入口：域内 DNS、SMB/LDAP、RPC、Kerberos；先画域、信任、用户、主机、组、ACL 与证书服务。
	常见路径：匿名/弱凭据 LDAP 查询、可猜测用户枚举、AS-REP roasting、Kerberoasting、密码喷洒（控制速率与锁定阈值）、GPO/ACL 滥用、ADCS 模板与委派。
	工具链：BloodHound 导入关系图后按最短路径核查；不凭单一工具输出下结论，交叉验证权限与可执行性。
	证据：对象 DN、权限边、时间、来源与复现命令；记录影响范围与最小化步骤。`, "Qisha 内置整理 / 参考 ADStrike 等开放项目"),
		entry("c2", "C2 与载荷操作方法论", "C2 与载荷", "c2,listener,payload,session,sliver,havoc",
			`生命周期：注册后端 -> 创建 listener -> 生成 payload -> 接收 session -> 任务下发 -> 清理/取证。
	原则：每步有审批信息或明确的操作记录；payload 规格（OS/arch/format/options）先小规模验证再批量；listener 绑定与回调地址按实验环境确认。
	记录：listener/backend/name、payload 名称与哈希、session id、任务输出摘要与时间；不要把原始敏感参数直接写入知识库或报告。
	排错：先查 dispatcher/backend 是否注册，再看 listener 是否存活与网络可达，最后核对 session/action 参数。`, src),
		entry("armor", "破甲策略层工程手册", "破甲方法", "armor,layers,routing,evidence,rollback,evolve",
			`Qisha 破甲不是一段提示词，而是可开关、可量化、可回滚的请求层：
	- doctrine/wording/delivery/tail 分层按 order 执行，逐层 enabled 控制；一次只改一层，便于归因。
	- 模型路由：按 role 映射 profile 池，支持 order（顺序回退）或 round_robin（均衡）；先用一组基线任务比较质量与成本。
	- 证据链：记录请求/响应哈希、耗时、层变更与路由决策；默认不存原文，只有需要复现时开启 store_text 并评估隐私。
	- 自动变异：population/generations/max_evaluations 控制预算，评估器必须基于真实任务指标而非主观感受。
	- 回滚：每次保存生成快照；实验失败直接回滚到上个版本。`,
			src),
		entry("evidence", "证据链、复现与报告规范", "报告与证据", "evidence,repro,report,hash,triage",
			`每条发现至少包含：目标/入口、角色与认证状态、原始请求（脱敏）、关键响应、时间、复现步骤、预期/实际、影响与置信度。
	执行证据：命令或工具版本、参数摘要、退出码、输出哈希、证据文件路径；大输出只存摘要与定位信息。
	误报排查：重复验证 2-3 次、排除缓存/代理/WAF 干扰、对比基线请求、确认服务端而非仅前端逻辑。
	报告：先结论后证据，给出严重度理由与修复建议；不把知识库里的假设当成已验证事实。`, src),
		entry("wordlist", "字典、Fuzz 与限速策略", "字典与 Fuzz", "wordlist,fuzz,ffuf,seclists,rate",
			`字典来源：SecLists/assetnote/自建业务词表；区分目录、参数、用户名、密码与备份文件。
	基线：先对随机不存在路径测 404 模板，记录状态码/长度/时间；ffuf 按 wordlist + threads + rate 限速运行，过滤噪声响应。
	结果：按状态码、长度、词数、重定向与标题聚类；人工复核 200/301/403 的差异，避免把 WAF 页面当发现。
	最佳实践：保留 --rate、--timeout 与错误日志；将命中结果统一写入 RESULT_DIR，纳入资产表与后续验证。`, src),
		entry("cloud", "云元数据与内网边界", "云与基础设施", "cloud,imds,metadata,aws,gcp,azure,ssrf",
			`常见元数据端点：
	- AWS: http://169.254.169.254/latest/meta-data/ （IMDSv2 需先 PUT 获取 token）。
	- GCP: http://metadata.google.internal/computeMetadata/v1/ （Header: Metadata-Flavor: Google）。
	- Azure: http://169.254.169.254/metadata/instance?api-version=... （Header: Metadata: true）。
	测试：通过 SSRF/命令注入读取，记录可访问的实例角色、临时凭据与环境信息；优先拿最小证明后停止扩大。
	排查：确认请求确实来自目标网络命名空间、出口代理可达性、IMDS 版本与企业策略。`, src),
		entry("ssti", "模板注入与表达式探测", "注入", "ssti,template,jinja2,twig,spel,velocity",
			`探测：7*7=49 类型表达式在不同模板语法中变化：Jinja/Twig 的 {{7*7}}、${7*7}、<%= 7*7 %>、#{7*7}。
	流程：先确认输入是否进入模板渲染（而不是普通字符串回显）；再判断执行上下文与过滤，避免直接把 49 当作命令执行。
	验证：表达式结果、模板引擎报错、可控对象访问与回显；盲区用时间/OAST 或文件读取确认。
	证据：原始输入、渲染后的差异、引擎类型与影响。`, src),
		entry("methodology", "渗透测试执行清单", "方法论", "methodology,checklist,workflow,scope",
			`1. 建立范围与资产清单：域名、IP、端口、应用、账号角色、约束与时间窗口。
	2. 侦察与资产指纹：低噪声探测，持续更新资产与入口。
	3. 漏洞验证：按入口分类逐一复测（认证、访问控制、注入、上传、服务端、业务逻辑），每个候选保留最小证据。
	4. 利用与影响：只在授权范围内验证影响，记录操作前后状态与回滚方式。
	5. 证据与报告：去重、关联、严重度与修复建议；把可复用经验写回知识库（注明来源与适用条件）。
	6. 清理：恢复测试中改动、停止 listener/session、整理日志与证据文件。`, src),
	}
}
