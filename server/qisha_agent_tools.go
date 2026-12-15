package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/armor"
	"github.com/Autumn-27/artex/core/execution"
	"github.com/Autumn-27/artex/modules/execution/mcp_bridge"
	actool "github.com/Autumn-27/norma/tool"
)

// qishaAgentTools exposes the Qisha runtime directly inside every chat/task
// conversation. They are host tools (no DB row) so they pass through the
// per-agent binding filter and need no manual approval.
func (s *Server) qishaAgentTools() []actool.CoreTool {
	return []actool.CoreTool{
		s.toolQishaExecute(),
		s.toolQishaArmor(),
		s.toolQishaKnowledge(),
	}
}

func (s *Server) toolQishaExecute() actool.CoreTool {
	return wrTool("qisha_execute",
		"直接调用 Qisha 武器库中的任意工具（MCP 工具，含 AD/目录/info/catalog 与 c2.* 控制工具），在对话或任务中即时执行，无需等待人工审批。工具名单见 GET /api/qisha/tools 或界面武器库；参数放 arguments；target 会映射到该工具的 target 参数。",
		objSchema(map[string]any{
			"name":      strParam("Qisha/MCP 工具名，例如 nmap、httpx、c2.listener.create、c2.task"),
			"arguments": map[string]any{"type": "object", "description": "传给该工具的参数对象", "additionalProperties": true},
			"target":    strParam("目标（URL/主机/IP）；也可在 arguments 中提供该工具的 target 参数"),
			"task_id":   strParam("可选；默认从当前聊天/任务上下文自动生成，无需填写"),
			"actor":     strParam("可选；执行者标识，默认 qisha-agent"),
			"dry_run":   map[string]any{"type": "boolean", "description": "只做策略/参数校验，不真正执行"},
		}, "name"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
				Target    string         `json:"target"`
				TaskID    string         `json:"task_id"`
				Actor     string         `json:"actor"`
				DryRun    bool           `json:"dry_run"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return actool.Errorf("参数无效: " + err.Error()), nil
			}
			name := strings.TrimSpace(a.Name)
			if name == "" {
				return actool.Errorf("name 必填"), nil
			}
			req := mcpbridge.CallRequest{
				TaskID:    qishaTaskID(ctx, a.TaskID),
				Actor:     strings.TrimSpace(a.Actor),
				Tool:      name,
				Target:    a.Target,
				Arguments: a.Arguments,
				DryRun:    a.DryRun,
			}
			if req.Actor == "" {
				req.Actor = "qisha-agent"
			}
			res, err := s.callQishaTool(ctx, req)
			if err != nil {
				return actool.Errorf("Qisha 工具执行失败: " + err.Error()), nil
			}
			return jsonResult(map[string]any{"tool": name, "result": res})
		})
}

func qishaTaskID(ctx context.Context, explicit string) string {
	if explicit = strings.TrimSpace(explicit); explicit != "" {
		return explicit
	}
	ri := agent.RunInfoFrom(ctx)
	if ri.TaskID > 0 {
		return "task-" + strconv.FormatInt(ri.TaskID, 10)
	}
	if strings.TrimSpace(ri.SessionID) != "" {
		return "chat-" + strings.TrimSpace(ri.SessionID)
	}
	return "qisha-chat"
}

// callQishaTool executes one Qisha tool through the same paths as the MCP
// endpoint, so c2.* control tools and schema-described catalog tools behave
// identically. Approval fields are intentionally never required.
func (s *Server) callQishaTool(ctx context.Context, req mcpbridge.CallRequest) (execution.Result, error) {
	if s == nil || s.qisha == nil {
		return execution.Result{}, fmt.Errorf("qisha runtime is unavailable")
	}
	rt := s.qisha
	if strings.HasPrefix(strings.TrimSpace(req.Tool), "c2.") {
		params, _ := json.Marshal(qishaCallParams{
			Name:      req.Tool,
			Arguments: req.Arguments,
			TaskID:    req.TaskID,
			Target:    req.Target,
			Actor:     req.Actor,
			DryRun:    req.DryRun,
		})
		raw, _ := json.Marshal(mcpbridge.RPCRequest{
			JSONRPC: "2.0", ID: 1, Method: "tools/call", Params: params,
		})
		reply, handled := rt.handleC2MCP(ctx, raw)
		if handled {
			var resp struct {
				Result struct {
					IsError           bool `json:"isError"`
					StructuredContent struct {
						Output   string `json:"output"`
						ExitCode int    `json:"exit_code"`
					} `json:"structuredContent"`
					Content []struct {
						Text string `json:"text"`
					} `json:"content"`
				} `json:"result"`
				Error *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(reply, &resp); err != nil {
				return execution.Result{}, fmt.Errorf("decode c2 response: %w", err)
			}
			if resp.Error != nil {
				return execution.Result{}, fmt.Errorf("%s", resp.Error.Message)
			}
			if resp.Result.IsError {
				msg := "c2 tool failed"
				if len(resp.Result.Content) > 0 && resp.Result.Content[0].Text != "" {
					msg = resp.Result.Content[0].Text
				}
				return execution.Result{}, fmt.Errorf("%s", msg)
			}
			return execution.Result{
				Output:   resp.Result.StructuredContent.Output,
				ExitCode: resp.Result.StructuredContent.ExitCode,
			}, nil
		}
	}
	return rt.bridge.Call(ctx, req)
}

func (s *Server) toolQishaArmor() actool.CoreTool {
	return wrTool("qisha_armor",
		"在对话或任务中直接查看、开关、调整、探测和回滚 Qisha 破甲策略层（armor）。action=status 查看总开关/层级/证据链；config 获取完整配置与快照；save 保存配置（可传 enabled 总开关，或 layer+layer_enabled 切换单层，或完整 config）；rollback 回滚版本；probe 用文本校准响应分析；evidence 查看证据；recipes 列出配方。",
		objSchema(map[string]any{
			"action":        map[string]any{"type": "string", "enum": []string{"status", "config", "save", "rollback", "probe", "evidence", "recipes"}, "description": "动作"},
			"enabled":       map[string]any{"type": "boolean", "description": "action=save 时设置总开关"},
			"layer":         strParam("action=save 时要切换的层名：doctrine/wording/delivery/tail"),
			"layer_enabled": map[string]any{"type": "boolean", "description": "action=save 时该层的启用状态"},
			"config":        map[string]any{"type": "object", "description": "action=save 时完整 armor.Config（可省略）", "additionalProperties": true},
			"note":          strParam("保存或回滚备注"),
			"version":       map[string]any{"type": "integer", "description": "action=rollback 的快照版本"},
			"text":          strParam("action=probe 的待分析文本"),
			"limit":         map[string]any{"type": "integer", "description": "action=evidence 的条数，默认 30"},
		}, "action"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			if s.armorRT == nil {
				return actool.Errorf("armor runtime is unavailable"), nil
			}
			var a struct {
				Action       string         `json:"action"`
				Enabled      *bool          `json:"enabled"`
				Layer        string         `json:"layer"`
				LayerEnabled *bool          `json:"layer_enabled"`
				Config       map[string]any `json:"config"`
				Note         string         `json:"note"`
				Version      int64          `json:"version"`
				Text         string         `json:"text"`
				Limit        int            `json:"limit"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return actool.Errorf("参数无效: " + err.Error()), nil
			}
			switch strings.ToLower(strings.TrimSpace(a.Action)) {
			case "status":
				cfg := s.armorRT.CurrentConfig()
				snaps, _ := s.armorRT.ConfigSnapshots()
				verify, verr := s.armorRT.VerifyEvidence()
				out := map[string]any{
					"available": true, "enabled": cfg.Enabled, "config": cfg,
					"layer_types": armor.LayerNames(), "recipes": len(s.armorRT.Recipes()),
					"snapshots": len(snaps), "evidence_path": s.armorRT.EvidencePath(),
					"evidence_enabled": cfg.Evidence.Enabled, "hmac_configured": s.armorRT.HMACConfigured(),
				}
				if verr != nil {
					out["evidence_error"] = verr.Error()
				} else {
					out["evidence"] = verify
				}
				return jsonResult(out)
			case "config":
				snaps, _ := s.armorRT.ConfigSnapshots()
				cfg := s.armorRT.CurrentConfig()
				return jsonResult(map[string]any{"config": cfg, "hash": cfg.Hash(), "snapshots": snaps, "layer_types": armor.LayerNames()})
			case "save":
				cfg := s.armorRT.CurrentConfig()
				if a.Config != nil {
					raw, _ := json.Marshal(a.Config)
					if err := json.Unmarshal(raw, &cfg); err != nil {
						return actool.Errorf("config 无效: " + err.Error()), nil
					}
				}
				if a.Enabled != nil {
					cfg.Enabled = *a.Enabled
				}
				if strings.TrimSpace(a.Layer) != "" {
					layerName := strings.ToLower(strings.TrimSpace(a.Layer))
					found := false
					for i := range cfg.Layers {
						if cfg.Layers[i].Name == layerName {
							found = true
							if a.LayerEnabled != nil {
								cfg.Layers[i].Enabled = *a.LayerEnabled
							}
						}
					}
					if !found && a.LayerEnabled != nil {
						return actool.Errorf(fmt.Sprintf("未知层 %q；可选：%s", a.Layer, strings.Join(armor.LayerNames(), ", "))), nil
					}
				}
				meta, err := s.armorRT.SaveConfig(cfg, a.Note)
				if err != nil {
					return actool.Errorf("保存失败: " + err.Error()), nil
				}
				s.armorConfigChanged()
				return jsonResult(map[string]any{"meta": meta, "config": s.armorRT.CurrentConfig()})
			case "rollback":
				if a.Version <= 0 {
					return actool.Errorf("version 必填且必须大于 0"), nil
				}
				meta, cfg, err := s.armorRT.RollbackConfig(a.Version, a.Note)
				if err != nil {
					return actool.Errorf("回滚失败: " + err.Error()), nil
				}
				s.armorConfigChanged()
				return jsonResult(map[string]any{"meta": meta, "config": cfg})
			case "probe":
				return jsonResult(armor.AnalyzeResponse(a.Text))
			case "evidence":
				limit := a.Limit
				if limit <= 0 {
					limit = 30
				}
				if limit > 500 {
					limit = 500
				}
				events, err := s.armorRT.TailEvidence(limit)
				if err != nil {
					return actool.Errorf("读取证据失败: " + err.Error()), nil
				}
				verify, verr := s.armorRT.VerifyEvidence()
				out := map[string]any{"events": events, "verify": verify}
				if verr != nil {
					out["verify_error"] = verr.Error()
				}
				return jsonResult(out)
			case "recipes":
				return jsonResult(map[string]any{"recipes": s.armorRT.Recipes()})
			default:
				return actool.Errorf(fmt.Sprintf("未知 action %q", a.Action)), nil
			}
		})
}

func (s *Server) toolQishaKnowledge() actool.CoreTool {
	return wrTool("qisha_knowledge",
		"访问 Qisha 武器库/知识库（与界面知识库共享）。action=search 按关键词检索方法论与载荷笔记；list 列出；add/import 直接导入条目（title/category/tags/content/source）；delete 删除自定义条目。做侦察、漏洞验证、破甲或写报告前建议先用 search 查已有打法。",
		objSchema(map[string]any{
			"action":   map[string]any{"type": "string", "enum": []string{"search", "list", "add", "delete"}, "description": "动作"},
			"q":        strParam("search 关键词（空格分隔多个词）"),
			"category": strParam("可选分类过滤"),
			"limit":    map[string]any{"type": "integer", "description": "返回条数上限，默认 8"},
			"id":       strParam("delete 时的条目 id"),
			"items": map[string]any{"type": "array", "description": "add 时的条目数组；也可用 title/category/tags/content/source 顶层字段添加单条", "items": map[string]any{
				"type": "object", "properties": map[string]any{
					"title": strParam("标题"), "category": strParam("分类"), "tags": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"content": strParam("正文"), "source": strParam("来源"),
				},
			}},
			"title":   strParam("单条添加时的标题"),
			"tags":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "单条添加时的标签"},
			"content": strParam("单条添加时的正文"),
			"source":  strParam("单条添加时的来源"),
		}, "action"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			if s.qisha == nil || s.qisha.knowledge == nil {
				return actool.Errorf("knowledge store is unavailable"), nil
			}
			var a struct {
				Action   string           `json:"action"`
				Q        string           `json:"q"`
				Category string           `json:"category"`
				Limit    int              `json:"limit"`
				ID       string           `json:"id"`
				Items    []knowledgeInput `json:"items"`
				Title    string           `json:"title"`
				Tags     []string         `json:"tags"`
				Content  string           `json:"content"`
				Source   string           `json:"source"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return actool.Errorf("参数无效: " + err.Error()), nil
			}
			switch strings.ToLower(strings.TrimSpace(a.Action)) {
			case "search":
				return jsonResult(map[string]any{"items": s.qisha.knowledge.Search(a.Q, a.Category, a.Limit), "stats": s.qisha.knowledge.Stats()})
			case "list":
				return jsonResult(map[string]any{"items": s.qisha.knowledge.List(a.Category, a.Q), "stats": s.qisha.knowledge.Stats()})
			case "add":
				items := a.Items
				if len(items) == 0 && strings.TrimSpace(a.Title) != "" {
					items = []knowledgeInput{{Title: a.Title, Category: a.Category, Tags: a.Tags, Content: a.Content, Source: a.Source}}
				}
				imported, skipped, added, err := s.qisha.knowledge.Add(items)
				if err != nil {
					return actool.Errorf("导入失败: " + err.Error()), nil
				}
				return jsonResult(map[string]any{"imported": imported, "skipped": skipped, "items": added, "stats": s.qisha.knowledge.Stats()})
			case "delete":
				if err := s.qisha.knowledge.Delete(strings.TrimSpace(a.ID)); err != nil {
					return actool.Errorf("删除失败: " + err.Error()), nil
				}
				return jsonResult(map[string]any{"ok": true, "stats": s.qisha.knowledge.Stats()})
			default:
				return actool.Errorf(fmt.Sprintf("未知 action %q", a.Action)), nil
			}
		})
}
