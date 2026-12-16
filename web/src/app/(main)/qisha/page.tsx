"use client";

import React, { useEffect, useMemo, useRef, useState } from "react";

import Link from "next/link";

import {
  Activity,
  AlertTriangle,
  ArrowUpRight,
  BookOpen,
  CalendarClock,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Clock,
  Copy,
  Crosshair,
  Database,
  Fingerprint,
  Gauge,
  Globe,
  Layers,
  Loader2,
  Network,
  Palette,
  Pause,
  Play,
  Plus,
  Radar,
  RefreshCw,
  RotateCcw,
  Search,
  Send,
  Server,
  ShieldCheck,
  Sparkles,
  SquareTerminal,
  Star,
  Target,
  Terminal,
  Trash2,
  Upload,
  X,
  Zap,
} from "lucide-react";

import { SidebarTrigger } from "@/components/ui/sidebar";
import { http } from "@/lib/api";

import "./qisha.css";

/* ------------------------------------------------------------------ */
/* Types                                                               */
/* ------------------------------------------------------------------ */

type TabKey = "overview" | "arsenal" | "assets" | "evidence";

type QishaThemeKey = "cyber" | "matrix" | "amber" | "violet" | "ice";

type QishaTheme = {
  key: QishaThemeKey;
  name: string;
  code: string;
  hint: string;
  swatch: string;
  dots: [string, string];
};

const QISHA_THEMES: QishaTheme[] = [
  {
    key: "cyber",
    name: "霓虹青",
    code: "NEON AQUA",
    hint: "青绿 / 品红 · 经典指挥中枢",
    swatch: "linear-gradient(135deg,#06222b,#0a3641 55%,#ff3d75)",
    dots: ["#20f0cf", "#ff3d75"],
  },
  {
    key: "matrix",
    name: "矩阵绿",
    code: "MATRIX",
    hint: "荧光绿 · 数字雨终端",
    swatch: "linear-gradient(135deg,#03120a,#0a2a14 55%,#39ff14)",
    dots: ["#39ff14", "#d4ff3d"],
  },
  {
    key: "amber",
    name: "琥珀机",
    code: "AMBER CRT",
    hint: "暖琥珀 · 复古 CRT",
    swatch: "linear-gradient(135deg,#1a1004,#3a2609 55%,#ffb000)",
    dots: ["#ffb000", "#ff5a36"],
  },
  {
    key: "violet",
    name: "赛博紫",
    code: "SYNTH VIOLET",
    hint: "电光紫 / 合成波",
    swatch: "linear-gradient(135deg,#15102e,#312060 55%,#b388ff)",
    dots: ["#b388ff", "#ff5fd2"],
  },
  {
    key: "ice",
    name: "极地冰",
    code: "ARCTIC ICE",
    hint: "冷白青 · 高对比冰原",
    swatch: "linear-gradient(135deg,#0b1d2a,#d9f7ff 60%,#21d4ff)",
    dots: ["#21d4ff", "#7ef0ff"],
  },
];

const QISHA_THEME_STORAGE_KEY = "qisha-theme";
const QISHA_DEFAULT_THEME: QishaThemeKey = "cyber";

type QishaStatus = {
  ready?: boolean;
  tools?: number;
  tools_source?: string;
  policy?: { allowed_tools?: string[]; max_risk?: string; require_approval_at?: string };
  sandbox?: { initialized?: boolean; enabled?: boolean };
  c2_backends?: unknown[];
  evidence?: { path?: string; file?: string; records?: number; verified?: boolean; verify_error?: string };
  knowledge?: { total?: number; builtin?: number; custom?: number };
  direct_mode?: boolean;
};

type ArmorLayer = {
  name: string;
  enabled: boolean;
  order: number;
  options?: Record<string, unknown>;
};

type ArmorConfig = {
  schema: number;
  enabled: boolean;
  layers: ArmorLayer[];
  routing: { enabled: boolean; rules: unknown[] };
  evidence: { enabled: boolean; store_text: boolean; hmac_key_env?: string };
  evolve: Record<string, unknown>;
};

type ArmorSnapshot = {
  version: number;
  time?: string;
  note?: string;
  hash?: string;
  enabled?: boolean;
};

type ArmorConfigResponse = {
  config: ArmorConfig;
  hash?: string;
  snapshots?: ArmorSnapshot[];
};

type ArmorEvidenceVerify = {
  valid?: boolean;
  events?: number;
  last_hash?: string;
  mac_checked?: boolean;
  error?: string;
};

type ArmorEvidenceResponse = {
  path?: string;
  enabled?: boolean;
  events?: Record<string, unknown>[];
  verify?: ArmorEvidenceVerify;
};

type ArmorStatus = {
  available?: boolean;
  enabled?: boolean;
  evidence?: ArmorEvidenceVerify & { path?: string; events?: number };
  evidence_enabled?: boolean;
  evidence_path?: string;
  hmac_configured?: boolean;
};

type ToolProperty = {
  type?: string;
  description?: string;
  default?: unknown;
  enum?: unknown[];
  items?: ToolProperty;
};

type ToolSchema = {
  type?: string;
  properties?: Record<string, ToolProperty>;
  required?: string[];
};

type ToolDef = {
  name: string;
  description?: string;
  category?: string;
  risk?: string;
  target_param?: string;
  command?: { executable?: string; args?: string[]; timeout_seconds?: number };
  input_schema?: ToolSchema;
  module?: string;
  homepage?: string;
  tags?: string[];
  featured?: boolean;
  available?: boolean;
  resolved_path?: string;
  backend?: string;
  availability?: string;
};

type ToolsResponse = {
  tools?: ToolDef[];
  source?: string;
  total?: number;
  available?: number;
  featured?: number;
};

type MCPContentPart = { type?: string; text?: string };

type MCPReply = {
  jsonrpc?: string;
  id?: unknown;
  result?: {
    content?: MCPContentPart[];
    isError?: boolean;
    structuredContent?: Record<string, unknown>;
  };
  error?: { code?: number; message?: string };
};

type Schedule = {
  id: number;
  name?: string;
  remark?: string;
  enabled?: boolean;
  status?: string;
  schedule_type?: string;
  next_start?: string;
  last_run_at?: string;
  run_count?: number;
  task_ids?: number[];
};

type SchedulesResponse = { schedules?: Schedule[] };

type KnowledgeEntry = {
  id: string;
  title: string;
  category: string;
  tags?: string[];
  content: string;
  source?: string;
  builtin?: boolean;
  created_at?: string;
  updated_at?: string;
};

type KnowledgeResponse = {
  items?: KnowledgeEntry[];
  stats?: Record<string, unknown>;
  imported?: number;
  skipped?: number;
};

type AssetPort = { port?: number | string; service?: string };

type Asset = {
  id?: string | number;
  type?: string;
  value?: string;
  domain?: string;
  root_domain?: string;
  ip?: string;
  url?: string;
  port?: number | string;
  open_ports?: AssetPort[];
  service_name?: string;
  page_title?: string;
  technologies?: string[];
  task_ids?: number[];
  task_source?: string;
  last_seen?: string;
};

type AssetsResponse = { assets?: Asset[]; count?: number; total?: number };

type GraphNode = Record<string, unknown>;
type GraphEdge = Record<string, unknown>;

type GraphResponse = {
  source?: string;
  evidence_total?: number;
  graph?: { nodes?: GraphNode[]; edges?: GraphEdge[] };
  nodes?: number | GraphNode[];
  edges?: number | GraphEdge[];
};

type EvidenceEvent = {
  id?: string;
  type?: string;
  time?: string;
  task_id?: string;
  actor?: string;
  tool?: string;
  target?: string;
  risk?: string;
  args_hash?: string;
  allowed?: boolean;
  decision?: string;
  output_hash?: string;
  output_bytes?: number;
  exit_code?: number;
  timed_out?: boolean;
  truncated?: boolean;
  dry_run?: boolean;
  duration_ms?: number;
  error?: string;
  prev_hash?: string;
  hash?: string;
  metadata_hash?: string;
  module?: string;
  session_id?: string;
  poc_ref?: string;
  [key: string]: unknown;
};

type EvidenceResponse = {
  path?: string;
  file?: string;
  total?: number;
  records?: number;
  events?: EvidenceEvent[];
  verified?: boolean;
  verify_error?: string;
};

type SessionCommand = {
  session_id?: string;
  task_id?: string;
  tool?: string;
  target?: string;
  args?: string[];
  backend?: string;
  risk?: string;
  exit_code?: number;
  truncated?: boolean;
  time?: string;
};

type SessionSnapshot = {
  credentials?: Record<string, unknown>[];
  tickets?: Record<string, unknown>[];
  commands?: SessionCommand[];
};

type SessionResponse = { snapshot?: SessionSnapshot };

type DefenseAlert = {
  id?: string;
  severity?: string;
  rule?: string;
  message?: string;
  time?: string;
  [key: string]: unknown;
};

type AlertsResponse = { alerts?: DefenseAlert[] };

type KnowledgeModal =
  | { kind: "detail"; entry: KnowledgeEntry }
  | { kind: "import" }
  | { kind: "add" }
  | null;

/* ------------------------------------------------------------------ */
/* Helpers                                                             */
/* ------------------------------------------------------------------ */

function errMsg(e: unknown): string {
  if (e instanceof Error) return e.message;
  if (typeof e === "string") return e;
  return "unknown error";
}

function text(v: unknown, fallback = ""): string {
  if (typeof v === "string") return v;
  if (typeof v === "number" || typeof v === "boolean") return String(v);
  return fallback;
}

function pretty(v: unknown): string {
  try {
    return JSON.stringify(v, null, 2);
  } catch {
    return String(v);
  }
}

function fmtTime(v: unknown): string {
  const raw = text(v);
  if (!raw) return "—";
  const d = new Date(raw);
  if (Number.isNaN(d.getTime())) return raw;
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

function shortHash(v: unknown, head = 10, tail = 6): string {
  const s = text(v);
  if (!s) return "—";
  if (s.length <= head + tail + 1) return s;
  return `${s.slice(0, head)}…${s.slice(-tail)}`;
}

function getJSON<T>(path: string): Promise<T> {
  return http<T>(path, { cache: "no-store" });
}

function postJSON<T>(path: string, body: unknown): Promise<T> {
  return http<T>(path, { method: "POST", body: JSON.stringify(body) });
}

function putJSON<T>(path: string, body: unknown): Promise<T> {
  return http<T>(path, { method: "PUT", body: JSON.stringify(body) });
}

async function loadPart<T>(label: string, fn: () => Promise<T>, errors: string[]): Promise<T | null> {
  try {
    return await fn();
  } catch (e) {
    errors.push(`${label}: ${errMsg(e)}`);
    return null;
  }
}

function extractAssetCounts(raw: Record<string, unknown> | null): Record<string, number> {
  if (!raw) return {};
  const source =
    raw.counts && typeof raw.counts === "object" && !Array.isArray(raw.counts)
      ? (raw.counts as Record<string, unknown>)
      : raw;
  const out: Record<string, number> = {};
  for (const [key, value] of Object.entries(source)) {
    if (typeof value === "number") out[key] = value;
    else if (typeof value === "string" && value.trim() !== "" && !Number.isNaN(Number(value))) out[key] = Number(value);
  }
  return out;
}

function topCounts(values: string[], limit = 6): { label: string; count: number }[] {
  const m = new Map<string, number>();
  for (const value of values) {
    const key = value || "unknown";
    m.set(key, (m.get(key) ?? 0) + 1);
  }
  return Array.from(m.entries())
    .map(([label, count]) => ({ label, count }))
    .sort((a, b) => b.count - a.count)
    .slice(0, limit);
}

function riskClass(risk?: string): string {
  const r = (risk ?? "").toLowerCase();
  if (r.includes("critical")) return "critical";
  if (r.includes("high")) return "high";
  if (r.includes("medium")) return "medium";
  if (r.includes("low")) return "low";
  return "";
}

function riskChipClass(risk?: string): string {
  const r = (risk ?? "").toLowerCase();
  if (r.includes("critical") || r.includes("high")) return "magenta";
  if (r.includes("medium")) return "amber";
  if (r.includes("low")) return "lime";
  return "dim";
}

function scheduleChipClass(status?: string, enabled?: boolean): string {
  if (enabled === false || status === "paused") return "dim";
  if (status === "running") return "lime";
  if (status === "error") return "magenta";
  if (status === "completed") return "violet";
  if (status === "outside" || status === "waiting") return "cyan";
  return enabled ? "cyan" : "dim";
}

function scheduleStatusLabel(status?: string): string {
  switch (status) {
    case "waiting":
      return "待命";
    case "running":
      return "执行中";
    case "outside":
      return "窗口外";
    case "completed":
      return "已完成";
    case "error":
      return "异常";
    case "paused":
      return "已暂停";
    default:
      return status || "待命";
  }
}

const LAYER_META: Record<string, { title: string; desc: string }> = {
  doctrine: {
    title: "核心教义 · Doctrine",
    desc: "角色锚定与请求结构改写的核心层，按通道注入系统指令。",
  },
  wording: {
    title: "措辞层 · Wording",
    desc: "面向系统与用户消息的语义扰动与替换组，按目标选择触发。",
  },
  delivery: {
    title: "投递层 · Delivery",
    desc: "控制消息分割、包装与投递策略的表达形态。",
  },
  tail: {
    title: "尾链 · Tail",
    desc: "输出收束阶段的后置约束模板与格式锚定。",
  },
  mutation: {
    title: "自动变异 · Mutation",
    desc: "由进化搜索产出的变异策略，按评分择优启用。",
  },
};

const TABS: { key: TabKey; label: string; hint: string; icon: React.ComponentType<{ className?: string }> }[] = [
  { key: "overview", label: "指挥中枢", hint: "COMMAND", icon: Radar },
  { key: "arsenal", label: "武器库", hint: "ARSENAL", icon: BookOpen },
  { key: "assets", label: "资源矩阵", hint: "ASSETS", icon: Network },
  { key: "evidence", label: "溯源链", hint: "LEDGER", icon: Fingerprint },
];

function schemaPlaceholder(name: string, prop: ToolProperty): string {
  if (prop.type === "array") {
    const itemType = prop.items?.type ?? "string";
    return itemType === "string" ? "多项用逗号分隔，如：-p,80,443" : "多项用逗号分隔";
  }
  if (prop.type === "boolean") return "true / false（留空用默认值）";
  if (prop.type === "integer" || prop.type === "number") return "数字（留空用默认值）";
  if (prop.enum && prop.enum.length > 0) return `可选：${prop.enum.map((v) => text(v)).join(" / ")}`;
  if (/payload|body|data|code|query|template|command|script/i.test(name)) return "输入文本或载荷…";
  return prop.description ? prop.description.slice(0, 90) : "留空使用默认值";
}

/* ------------------------------------------------------------------ */
/* Page                                                                */
/* ------------------------------------------------------------------ */

export default function QishaPage() {
  const [tab, setTab] = useState<TabKey>("overview");
  const [theme, setTheme] = useState<QishaThemeKey>(QISHA_DEFAULT_THEME);
  const [themeOpen, setThemeOpen] = useState(false);
  const themeWrapRef = useRef<HTMLDivElement | null>(null);
  const [clock, setClock] = useState<Date | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [apiErrors, setApiErrors] = useState<string[]>([]);

  const [status, setStatus] = useState<QishaStatus | null>(null);
  const [armorResp, setArmorResp] = useState<ArmorConfigResponse | null>(null);
  const [armorStatus, setArmorStatus] = useState<ArmorStatus | null>(null);
  const [armorEvents, setArmorEvents] = useState<Record<string, unknown>[]>([]);
  const [armorEvidencePath, setArmorEvidencePath] = useState("");
  const [armorVerify, setArmorVerify] = useState<ArmorEvidenceVerify | null>(null);
  const [armorBusy, setArmorBusy] = useState(false);
  const [rollbackVersion, setRollbackVersion] = useState("");

  const [tools, setTools] = useState<ToolDef[]>([]);
  const [toolSearch, setToolSearch] = useState("");
  const [toolCategory, setToolCategory] = useState("all");
  const [selectedToolName, setSelectedToolName] = useState("");
  const [target, setTarget] = useState("");
  const [argInputs, setArgInputs] = useState<Record<string, string>>({});
  const [taskId, setTaskId] = useState("");
  const [actor, setActor] = useState("operator");
  const [dryRun, setDryRun] = useState(true);
  const [execBusy, setExecBusy] = useState(false);
  const [execText, setExecText] = useState("");
  const [execFailed, setExecFailed] = useState(false);

  const [schedules, setSchedules] = useState<Schedule[]>([]);
  const [scheduleBusyId, setScheduleBusyId] = useState<number | null>(null);

  const [knowledge, setKnowledge] = useState<KnowledgeEntry[]>([]);
  const [knowledgeStats, setKnowledgeStats] = useState<Record<string, unknown>>({});
  const [kQuery, setKQuery] = useState("");
  const [kCategory, setKCategory] = useState("all");
  const [kModal, setKModal] = useState<KnowledgeModal>(null);
  const [importText, setImportText] = useState("");
  const [importFormat, setImportFormat] = useState<"auto" | "json" | "jsonl">("auto");
  const [importBusy, setImportBusy] = useState(false);
  const [newTitle, setNewTitle] = useState("");
  const [newCategory, setNewCategory] = useState("自定义");
  const [newTags, setNewTags] = useState("");
  const [newContent, setNewContent] = useState("");

  const [assets, setAssets] = useState<Asset[]>([]);
  const [assetCounts, setAssetCounts] = useState<Record<string, number>>({});
  const [assetSearch, setAssetSearch] = useState("");
  const [assetType, setAssetType] = useState("all");

  const [evidence, setEvidence] = useState<EvidenceResponse | null>(null);
  const [graph, setGraph] = useState<GraphResponse | null>(null);
  const [session, setSession] = useState<SessionResponse | null>(null);
  const [alerts, setAlerts] = useState<DefenseAlert[]>([]);
  const [expandedEvent, setExpandedEvent] = useState<string | null>(null);

  const [toast, setToast] = useState<{ id: number; text: string; bad: boolean } | null>(null);
  const toastTimer = useRef<number | undefined>(undefined);

  const notify = (msg: string, bad = false) => {
    setToast({ id: Date.now(), text: msg, bad });
    if (toastTimer.current) window.clearTimeout(toastTimer.current);
    toastTimer.current = window.setTimeout(() => setToast(null), 3800);
  };

  async function copyText(value: string, okMessage = "已复制到剪贴板") {
    try {
      await navigator.clipboard.writeText(value);
      notify(okMessage);
    } catch {
      notify("剪贴板写入失败", true);
    }
  }

  async function refreshStatus() {
    try {
      const s = await getJSON<QishaStatus>("/qisha/status");
      setStatus(s);
    } catch {
      /* keep the last status */
    }
  }

  async function reloadArmor(showToast = false) {
    try {
      const [cfg, st, ev] = await Promise.all([
        getJSON<ArmorConfigResponse>("/armor/config"),
        getJSON<ArmorStatus>("/armor/status").catch(() => null),
        getJSON<ArmorEvidenceResponse>("/armor/evidence?limit=40").catch(() => null),
      ]);
      setArmorResp(cfg);
      if (st) setArmorStatus(st);
      if (ev) {
        setArmorEvents(ev.events ?? []);
        setArmorEvidencePath(ev.path ?? st?.evidence_path ?? "");
        setArmorVerify(ev.verify ?? (st?.evidence as ArmorEvidenceVerify | undefined) ?? null);
      }
      if (showToast) notify("破甲矩阵已刷新");
    } catch (e) {
      notify("破甲配置刷新失败: " + errMsg(e), true);
    }
  }

  async function reloadKnowledge() {
    try {
      const data = await getJSON<KnowledgeResponse>("/qisha/knowledge");
      setKnowledge(data.items ?? []);
      setKnowledgeStats(data.stats ?? {});
    } catch (e) {
      notify("知识库刷新失败: " + errMsg(e), true);
    }
  }

  async function reloadSchedules() {
    try {
      const data = await getJSON<SchedulesResponse>("/schedules");
      setSchedules(data.schedules ?? []);
    } catch (e) {
      notify("计划任务刷新失败: " + errMsg(e), true);
    }
  }

  async function loadAll(silent: boolean) {
    if (!silent) setLoading(true);
    setRefreshing(true);
    const errors: string[] = [];
    const [
      st,
      armorCfg,
      armorSt,
      armorEv,
      toolData,
      knowledgeData,
      scheduleData,
      assetData,
      countData,
      evidenceData,
      graphData,
      sessionData,
      alertsData,
    ] = await Promise.all([
      loadPart("运行时状态", () => getJSON<QishaStatus>("/qisha/status"), errors),
      loadPart("破甲配置", () => getJSON<ArmorConfigResponse>("/armor/config"), errors),
      loadPart("破甲状态", () => getJSON<ArmorStatus>("/armor/status"), errors),
      loadPart("破甲证据", () => getJSON<ArmorEvidenceResponse>("/armor/evidence?limit=40"), errors),
      loadPart("工具目录", () => getJSON<ToolsResponse>("/qisha/tools"), errors),
      loadPart("知识库", () => getJSON<KnowledgeResponse>("/qisha/knowledge"), errors),
      loadPart("计划任务", () => getJSON<SchedulesResponse>("/schedules"), errors),
      loadPart("资产列表", () => getJSON<AssetsResponse>("/assets?limit=300"), errors),
      loadPart("资产统计", () => getJSON<Record<string, unknown>>("/assets/counts"), errors),
      loadPart("执行证据", () => getJSON<EvidenceResponse>("/qisha/evidence?limit=200"), errors),
      loadPart("证据图谱", () => getJSON<GraphResponse>("/qisha/graph"), errors),
      loadPart("会话快照", () => getJSON<SessionResponse>("/qisha/session"), errors),
      loadPart("防御告警", () => getJSON<AlertsResponse>("/qisha/defense/alerts"), errors),
    ]);

    if (st) setStatus(st);
    if (armorCfg) setArmorResp(armorCfg);
    if (armorSt) setArmorStatus(armorSt);
    if (armorEv) {
      setArmorEvents(armorEv.events ?? []);
      setArmorEvidencePath(armorEv.path ?? armorSt?.evidence_path ?? "");
      setArmorVerify(armorEv.verify ?? (armorSt?.evidence as ArmorEvidenceVerify | undefined) ?? null);
    }
    if (toolData) setTools(toolData.tools ?? []);
    if (knowledgeData) {
      setKnowledge(knowledgeData.items ?? []);
      setKnowledgeStats(knowledgeData.stats ?? {});
    }
    if (scheduleData) setSchedules(scheduleData.schedules ?? []);
    if (assetData) setAssets(assetData.assets ?? []);
    if (countData) setAssetCounts(extractAssetCounts(countData));
    if (evidenceData) setEvidence(evidenceData);
    if (graphData) setGraph(graphData);
    if (sessionData) setSession(sessionData);
    if (alertsData) setAlerts(alertsData.alerts ?? []);
    setApiErrors(errors);
    setLoading(false);
    setRefreshing(false);
  }

  useEffect(() => {
    void loadAll(true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    const tick = () => setClock(new Date());
    tick();
    const id = window.setInterval(tick, 1000);
    return () => window.clearInterval(id);
  }, []);

  useEffect(() => {
    const html = document.documentElement;
    const previous = html.getAttribute("data-qisha-theme");
    let saved = "";
    try {
      saved = window.localStorage.getItem(QISHA_THEME_STORAGE_KEY) ?? "";
    } catch {
      /* storage may be unavailable in private mode */
    }
    const initial = QISHA_THEMES.some((t) => t.key === saved)
      ? (saved as QishaThemeKey)
      : QISHA_DEFAULT_THEME;
    setTheme(initial);
    html.setAttribute("data-qisha-theme", initial);
    return () => {
      if (previous === null) html.removeAttribute("data-qisha-theme");
      else html.setAttribute("data-qisha-theme", previous);
    };
  }, []);

  useEffect(() => {
    document.documentElement.setAttribute("data-qisha-theme", theme);
    try {
      window.localStorage.setItem(QISHA_THEME_STORAGE_KEY, theme);
    } catch {
      /* keep the in-memory selection even when storage is blocked */
    }
  }, [theme]);

  useEffect(() => {
    if (!themeOpen) return;
    const onPointerDown = (e: PointerEvent) => {
      if (!themeWrapRef.current?.contains(e.target as Node)) setThemeOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setThemeOpen(false);
    };
    window.addEventListener("pointerdown", onPointerDown);
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("pointerdown", onPointerDown);
      window.removeEventListener("keydown", onKey);
    };
  }, [themeOpen]);

  useEffect(() => {
    return () => {
      if (toastTimer.current) window.clearTimeout(toastTimer.current);
    };
  }, []);

  useEffect(() => {
    if (!kModal) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setKModal(null);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [kModal]);

  const armor = armorResp?.config ?? null;
  const enabledLayers = armor ? armor.layers.filter((l) => l.enabled).length : 0;
  const armorSnapshots = armorResp?.snapshots ?? [];

  const toolCats = useMemo(() => {
    const set = new Set<string>();
    for (const t of tools) set.add(t.category || "other");
    return ["all", "featured", "available", ...Array.from(set).sort()];
  }, [tools]);

  const availableToolCount = useMemo(() => tools.filter((t) => t.available).length, [tools]);

  const filteredTools = useMemo(() => {
    const q = toolSearch.trim().toLowerCase();
    return tools.filter((t) => {
      if (toolCategory === "featured" && !t.featured) return false;
      if (toolCategory === "available" && !t.available) return false;
      if (
        toolCategory !== "all" &&
        toolCategory !== "featured" &&
        toolCategory !== "available" &&
        (t.category || "other") !== toolCategory
      ) {
        return false;
      }
      if (!q) return true;
      return [
        t.name,
        t.description ?? "",
        t.category ?? "",
        t.module ?? "",
        (t.tags ?? []).join(" "),
      ].some((v) => v.toLowerCase().includes(q));
    });
  }, [tools, toolSearch, toolCategory]);

  useEffect(() => {
    if (!selectedToolName && tools.length > 0) setSelectedToolName(tools[0].name);
  }, [tools, selectedToolName]);

  const selectedTool = useMemo(
    () => tools.find((t) => t.name === selectedToolName) ?? tools[0] ?? null,
    [tools, selectedToolName],
  );

  const selectedTargetParam = selectedTool?.target_param || "target";

  const schemaProps = useMemo(() => {
    const props = selectedTool?.input_schema?.properties ?? {};
    return Object.entries(props).filter(([name]) => name !== selectedTargetParam);
  }, [selectedTool, selectedTargetParam]);

  const knowledgeCategories = useMemo(() => {
    const set = new Set<string>();
    for (const k of knowledge) if (k.category) set.add(k.category);
    return ["all", ...Array.from(set).sort()];
  }, [knowledge]);

  const filteredKnowledge = useMemo(() => {
    const q = kQuery.trim().toLowerCase();
    return knowledge.filter((k) => {
      if (kCategory !== "all" && k.category !== kCategory) return false;
      if (!q) return true;
      return [k.title, k.category, k.content, (k.tags ?? []).join(" ")].some((v) =>
        (v ?? "").toLowerCase().includes(q),
      );
    });
  }, [knowledge, kQuery, kCategory]);

  const assetTypes = useMemo(() => {
    const set = new Set<string>();
    for (const a of assets) set.add(a.type || "unknown");
    return ["all", ...Array.from(set).sort()];
  }, [assets]);

  const filteredAssets = useMemo(() => {
    const q = assetSearch.trim().toLowerCase();
    return assets.filter((a) => {
      if (assetType !== "all" && (a.type || "unknown") !== assetType) return false;
      if (!q) return true;
      const hay = [
        a.domain,
        a.root_domain,
        a.ip,
        a.url,
        a.value,
        a.service_name,
        a.page_title,
        a.id !== undefined ? String(a.id) : "",
        (a.technologies ?? []).join(" "),
        (a.task_ids ?? []).join(" "),
      ]
        .join(" ")
        .toLowerCase();
      return hay.includes(q);
    });
  }, [assets, assetSearch, assetType]);

  const evidenceEvents = evidence?.events ?? [];
  const evidenceVerified = evidence?.verified ?? status?.evidence?.verified ?? false;
  const evidenceVerifyError = evidence?.verify_error ?? status?.evidence?.verify_error ?? "";
  const evidenceTotal = evidence?.total ?? evidence?.records ?? status?.evidence?.records ?? evidenceEvents.length;

  const graphNodes = graph?.graph?.nodes ?? (Array.isArray(graph?.nodes) ? (graph.nodes as GraphNode[]) : []);
  const graphEdges = graph?.graph?.edges ?? (Array.isArray(graph?.edges) ? (graph.edges as GraphEdge[]) : []);
  const graphNodeCount = typeof graph?.nodes === "number" ? graph.nodes : graphNodes.length;
  const graphEdgeCount = typeof graph?.edges === "number" ? graph.edges : graphEdges.length;

  const sessionSnapshot: SessionSnapshot = session?.snapshot ?? {};
  const sessionCommands = sessionSnapshot.commands ?? [];

  const assetTotal = useMemo(() => {
    const explicit = assetCounts.total ?? assetCounts.all;
    if (typeof explicit === "number") return explicit;
    const assetCount = assets.length;
    const countSum = Object.entries(assetCounts)
      .filter(([key]) => !["total", "all"].includes(key))
      .reduce((acc, [, n]) => acc + n, 0);
    return assetCount > 0 ? assetCount : countSum;
  }, [assetCounts, assets.length]);

  const activeSchedules = schedules.filter((s) => s.enabled !== false && s.status !== "paused").length;
  const knowledgeCount = Number(knowledgeStats.total ?? knowledge.length);
  const knowledgeBuiltin = Number(knowledgeStats.builtin ?? knowledge.filter((k) => k.builtin).length);
  const knowledgeCustom = Number(knowledgeStats.custom ?? knowledge.filter((k) => !k.builtin).length);

  const assetTypeBars = useMemo(() => topCounts(assets.map((a) => a.type || "unknown"), 8), [assets]);
  const graphKindBars = useMemo(
    () => topCounts(graphNodes.map((n) => text(n.type) || text(n.kind) || "node"), 8),
    [graphNodes],
  );

  /* ------------------------- actions ------------------------- */

  async function saveArmor(mutate: (cfg: ArmorConfig) => void, note: string) {
    if (!armor || armorBusy) return;
    const next = JSON.parse(JSON.stringify(armor)) as ArmorConfig;
    mutate(next);
    setArmorBusy(true);
    try {
      await putJSON<ArmorConfigResponse>("/armor/config", { config: next, note });
      await reloadArmor();
      void refreshStatus();
      notify("破甲配置已生效 · " + note);
    } catch (e) {
      notify("破甲配置保存失败: " + errMsg(e), true);
    } finally {
      setArmorBusy(false);
    }
  }

  async function rollbackArmor() {
    if (!rollbackVersion) {
      notify("请先选择要回滚的快照版本", true);
      return;
    }
    if (armorBusy) return;
    setArmorBusy(true);
    try {
      await postJSON<unknown>("/armor/config/rollback", {
        version: Number(rollbackVersion),
        note: "qisha-ui rollback",
      });
      await reloadArmor();
      void refreshStatus();
      setRollbackVersion("");
      notify("已回滚到快照 v" + rollbackVersion);
    } catch (e) {
      notify("回滚失败: " + errMsg(e), true);
    } finally {
      setArmorBusy(false);
    }
  }

  function selectTool(name: string) {
    setSelectedToolName(name);
    setArgInputs({});
    setExecText("");
    setExecFailed(false);
  }

  function buildArguments(): Record<string, unknown> {
    const args: Record<string, unknown> = {};
    const t = target.trim();
    if (selectedTargetParam && t) args[selectedTargetParam] = t;
    for (const [name, prop] of schemaProps) {
      const raw = (argInputs[name] ?? "").trim();
      if (!raw) continue;
      if (prop.type === "array") {
        const parts = raw.includes(",") ? raw.split(",") : raw.split(/\s+/);
        args[name] = parts.map((p) => p.trim()).filter(Boolean);
      } else if (prop.type === "integer") {
        const n = Number(raw);
        if (!Number.isFinite(n)) throw new Error(`参数 ${name} 需要整数`);
        args[name] = Math.trunc(n);
      } else if (prop.type === "number") {
        const n = Number(raw);
        if (!Number.isFinite(n)) throw new Error(`参数 ${name} 需要数字`);
        args[name] = n;
      } else if (prop.type === "boolean") {
        if (raw === "true" || raw === "1") args[name] = true;
        else if (raw === "false" || raw === "0") args[name] = false;
        else throw new Error(`参数 ${name} 需要 true 或 false`);
      } else {
        args[name] = raw;
      }
    }
    return args;
  }

  async function executeTool() {
    if (!selectedTool || execBusy) return;
    const required = selectedTool.input_schema?.required ?? [];
    if (required.includes(selectedTargetParam) && !target.trim()) {
      notify(`目标参数 ${selectedTargetParam} 为必填项`, true);
      return;
    }
    let args: Record<string, unknown>;
    try {
      args = buildArguments();
    } catch (e) {
      notify(errMsg(e), true);
      return;
    }
    const useTask = taskId.trim() || `ui-${Date.now().toString(36)}`;
    if (!taskId.trim()) setTaskId(useTask);
    const rpc = {
      jsonrpc: "2.0",
      id: `ui-${Date.now()}`,
      method: "tools/call",
      params: {
        name: selectedTool.name,
        arguments: args,
        task_id: useTask,
        actor: actor.trim() || "operator",
        dry_run: dryRun,
      },
    };
    setExecBusy(true);
    setExecText("");
    setExecFailed(false);
    try {
      const resp = await postJSON<MCPReply>("/qisha/mcp", rpc);
      const content = (resp.result?.content ?? [])
        .map((c) => text(c.text))
        .filter(Boolean)
        .join("\n");
      const sc = resp.result?.structuredContent;
      const lines: string[] = [];
      lines.push(`$ qisha> tools/call ${selectedTool.name}`);
      lines.push(`  task=${useTask} mode=${dryRun ? "DRY-RUN" : "LIVE"} actor=${actor.trim() || "operator"}`);
      lines.push(`  arguments=${JSON.stringify(args)}`);
      lines.push("");
      let failed = false;
      if (resp.error) {
        failed = true;
        lines.push(`[JSON-RPC ERROR ${resp.error.code ?? ""}] ${resp.error.message ?? "unknown error"}`);
      } else if (resp.result?.isError) {
        failed = true;
        lines.push(`[TOOL ERROR] ${content || "工具执行失败"}`);
      } else {
        lines.push(`[OK] ${content || "(empty output)"}`);
        if (sc) {
          const meta = Object.entries(sc)
            .filter(([k]) => k !== "output")
            .map(([k, v]) => `${k}=${typeof v === "string" ? v : JSON.stringify(v)}`);
          if (meta.length > 0) {
            lines.push("");
            lines.push("structured: " + meta.join("  "));
          }
        }
      }
      setExecText(lines.join("\n"));
      setExecFailed(failed);
      notify(failed ? "工具调用返回错误" : "工具调用完成", failed);
      void loadAll(true);
      void refreshStatus();
    } catch (e) {
      setExecFailed(true);
      setExecText(`$ qisha> tools/call ${selectedTool.name}\n[REQUEST ERROR] ${errMsg(e)}`);
      notify("工具调用失败: " + errMsg(e), true);
    } finally {
      setExecBusy(false);
    }
  }

  async function scheduleAction(s: Schedule, action: "pause" | "resume" | "run-now") {
    if (scheduleBusyId !== null) return;
    setScheduleBusyId(s.id);
    try {
      await postJSON<unknown>(`/schedules/${s.id}/${action}`, {});
      notify(action === "run-now" ? "已触发立即执行" : action === "pause" ? "计划已暂停" : "计划已恢复");
      await reloadSchedules();
      void loadAll(true);
    } catch (e) {
      notify("计划操作失败: " + errMsg(e), true);
    } finally {
      setScheduleBusyId(null);
    }
  }

  function detectImportFormat(raw: string, chosen: "auto" | "json" | "jsonl"): "json" | "jsonl" {
    if (chosen !== "auto") return chosen;
    const t = raw.trim();
    if (t.startsWith("[")) return "json";
    const lines = t.split(/\r?\n/).filter((l) => l.trim() !== "");
    if (lines.length > 1 && lines.every((l) => l.trim().startsWith("{"))) {
      try {
        JSON.parse(t);
        return "json";
      } catch {
        return "jsonl";
      }
    }
    return "json";
  }

  async function submitImport() {
    const raw = importText.trim();
    if (!raw) {
      notify("请粘贴 JSON 数组或每行一条 JSON 的 JSONL 内容", true);
      return;
    }
    setImportBusy(true);
    try {
      const fmt = detectImportFormat(raw, importFormat);
      const res = await postJSON<KnowledgeResponse>(`/qisha/knowledge${fmt === "jsonl" ? "?format=jsonl" : ""}`, raw);
      notify(`导入完成：新增 ${res.imported ?? 0} 条，跳过重复 ${res.skipped ?? 0} 条`);
      setImportText("");
      setKModal(null);
      await reloadKnowledge();
      void refreshStatus();
    } catch (e) {
      notify("导入失败: " + errMsg(e), true);
    } finally {
      setImportBusy(false);
    }
  }

  async function submitManualKnowledge() {
    if (!newTitle.trim() || !newContent.trim()) {
      notify("标题与内容不能为空", true);
      return;
    }
    setImportBusy(true);
    try {
      const tags = newTags
        .split(/[,，]/)
        .map((x) => x.trim())
        .filter(Boolean);
      const res = await postJSON<KnowledgeResponse>("/qisha/knowledge", [
        {
          title: newTitle.trim(),
          category: newCategory.trim() || "自定义",
          tags,
          content: newContent.trim(),
          source: "qisha-ui",
        },
      ]);
      notify(`已写入武器库：新增 ${res.imported ?? 0} 条，跳过 ${res.skipped ?? 0} 条`);
      setNewTitle("");
      setNewTags("");
      setNewContent("");
      setKModal(null);
      await reloadKnowledge();
      void refreshStatus();
    } catch (e) {
      notify("新增失败: " + errMsg(e), true);
    } finally {
      setImportBusy(false);
    }
  }

  async function deleteKnowledge(entry: KnowledgeEntry) {
    if (entry.builtin) return;
    if (!window.confirm(`确认从武器库删除「${entry.title}」？该操作会同步写入本地知识库文件。`)) return;
    try {
      await http<unknown>(`/qisha/knowledge/${encodeURIComponent(entry.id)}`, { method: "DELETE" });
      notify("条目已删除");
      if (kModal?.kind === "detail" && kModal.entry.id === entry.id) setKModal(null);
      await reloadKnowledge();
      void refreshStatus();
    } catch (e) {
      notify("删除失败: " + errMsg(e), true);
    }
  }

  /* ------------------------- render: header ------------------------- */

  const timeText = clock
    ? clock.toLocaleTimeString("zh-CN", { hour12: false, hour: "2-digit", minute: "2-digit", second: "2-digit" })
    : "--:--:--";

  const dateText = clock
    ? clock.toLocaleDateString("zh-CN", { year: "numeric", month: "2-digit", day: "2-digit" })
    : "----/--/--";

  const kpis: {
    label: string;
    hint: string;
    value: string;
    unit?: string;
    sub: string;
    tone?: "ok" | "warn" | "bad" | "";
    icon: React.ComponentType<{ className?: string }>;
  }[] = [
    {
      label: "Tools Online",
      hint: "直调工具",
      value: String(status?.tools ?? tools.length),
      sub: status?.sandbox?.enabled ? "MCP BRIDGE · SANDBOX ON" : "MCP BRIDGE · READY",
      tone: (status?.tools ?? tools.length) > 0 ? "ok" : "bad",
      icon: SquareTerminal,
    },
    {
      label: "Armor Layers",
      hint: "破甲矩阵",
      value: String(enabledLayers),
      unit: `/ ${armor?.layers.length ?? 0}`,
      sub: armor?.enabled ? `MASTER ON · ROUTING ${armor.routing?.enabled ? "ON" : "OFF"}` : "MASTER STANDBY",
      tone: armor?.enabled ? "ok" : "",
      icon: Layers,
    },
    {
      label: "Evidence Chain",
      hint: "执行证据链",
      value: String(evidenceTotal),
      sub: evidenceVerified ? "HASH CHAIN VERIFIED" : "UNVERIFIED LEDGER",
      tone: evidenceVerified ? "ok" : "warn",
      icon: ShieldCheck,
    },
    {
      label: "Arsenal",
      hint: "武器库知识",
      value: String(knowledgeCount),
      sub: `${knowledgeBuiltin} BUILTIN · ${knowledgeCustom} CUSTOM`,
      tone: knowledgeCount > 0 ? "ok" : "",
      icon: BookOpen,
    },
    {
      label: "Attack Surface",
      hint: "资源矩阵",
      value: String(assetTotal),
      sub: `${graphNodeCount} GRAPH NODES · ${graphEdgeCount} EDGES`,
      tone: assetTotal > 0 ? "ok" : "",
      icon: Network,
    },
    {
      label: "Schedules",
      hint: "定时任务",
      value: String(activeSchedules),
      unit: `/ ${schedules.length}`,
      sub: schedules.length > 0 ? "AUTONOMOUS OPS ARMED" : "NO SCHEDULES YET",
      tone: activeSchedules > 0 ? "ok" : "",
      icon: CalendarClock,
    },
  ];

  /* ------------------------- render: overview ------------------------- */

  function renderOverview() {
    return (
      <>
        <section className="qs-hero">
          <div>
            <div className="qs-hero-eyebrow">
              <span className="dot" />
              Qisha-Platform / Autonomous Offense Grid
              <span className="qs-chip lime">{status?.direct_mode ? "DIRECT MODE" : "CONTROL LINK"}</span>
            </div>
            <h1>
              七杀<span className="slash">/</span>
              <span className="glow">COMMAND CENTER</span>
            </h1>
            <p className="qs-hero-sub">
              全域攻击面指挥中枢。把每一次侦察、每一条载荷、每一段对话，收束为
              <b> 可量化、可开关、可回滚 </b>的工程化行动；从意图到证据，一条链路打穿。
            </p>
            <div className="qs-hero-terminal">
              <span className="prompt">root@qisha:~#</span>
              <span>session --direct --armor --evidence verify</span>
              <span className="caret" />
            </div>
            <div className="qs-hero-actions">
              <Link prefetch={false} href="/chat" className="qs-btn primary">
                <Sparkles /> 启动对话作战
              </Link>
              <button type="button" className="qs-btn" onClick={() => setTab("arsenal")}>
                <BookOpen /> 打开武器库
              </button>
              <Link prefetch={false} href="/function/schedules" className="qs-btn">
                <CalendarClock /> 调度计划任务
              </Link>
              <button type="button" className="qs-btn ghost" onClick={() => void loadAll(false)} disabled={refreshing}>
                <RefreshCw className={refreshing ? "qs-spin" : ""} /> 刷新全局
              </button>
            </div>
          </div>
          <div className="qs-radar-wrap">
            <div className="qs-radar">
              <div className="qs-radar-sweep" />
              <span className="qs-radar-ping" style={{ top: "24%", left: "64%" }} />
              <span className="qs-radar-ping p2" style={{ top: "68%", left: "30%" }} />
              <div className="qs-radar-core">
                <div className="glyph">七</div>
                <div className="label">QISHA · ONLINE</div>
              </div>
            </div>
            <div className="qs-radar-meta">
              <span className="qs-chip">ARMOR {enabledLayers}/{armor?.layers.length ?? 0}</span>
              <span className={`qs-chip ${evidenceVerified ? "lime" : "amber"}`}>
                LEDGER {evidenceVerified ? "VALID" : "CHECK"}
              </span>
              <span className="qs-chip magenta">NO APPROVAL</span>
            </div>
          </div>
        </section>

        <section className="qs-kpis">
          {kpis.map((k) => {
            const Icon = k.icon;
            return (
              <div className="qs-kpi" key={k.label}>
                <div className="qs-kpi-top">
                  <div className="qs-kpi-icon">
                    <Icon />
                  </div>
                  <span className="qs-kpi-label">{k.label}</span>
                </div>
                <div className="qs-kpi-value">
                  {k.value}
                  {k.unit && <small>{k.unit}</small>}
                </div>
                <div className={`qs-kpi-sub ${k.tone ?? ""}`}>{k.sub}</div>
                <span className="qs-terminline" style={{ display: "none" }}>
                  {k.hint}
                </span>
              </div>
            );
          })}
        </section>

        <div className="qs-overview-grid">
          <div className="qs-stack">
            {renderArmorCard()}
            {renderConsoleCard()}
          </div>
          <div className="qs-stack">
            {renderSchedulesCard()}
            {renderEvidenceView()}
            {renderPulseCard()}
          </div>
        </div>
      </>
    );
  }

  function renderArmorCard() {
    return (
      <div className="qs-card">
        <div className="qs-card-body">
          <div className="qs-card-head">
            <div>
              <div className="qs-kicker">
                <span className="line" /> Armor Matrix / 可插拔策略层
              </div>
              <h3 className="qs-title">
                <Layers /> 破甲矩阵
              </h3>
              <div className="qs-sub">
                每一层都是独立开关与可回滚快照；破甲从提示词变成可度量、可重放的工程模块。
              </div>
            </div>
            <div className="qs-head-actions">
              <span className={`qs-chip ${armor?.enabled ? "lime live" : "dim"}`}>
                {armor?.enabled ? "ARMOR ACTIVE" : "STANDBY"}
              </span>
              <button
                type="button"
                className="qs-btn small ghost"
                onClick={() => void reloadArmor(true)}
                disabled={armorBusy}
                title="重新读取破甲配置"
              >
                <RefreshCw /> 刷新
              </button>
            </div>
          </div>

          {!armor ? (
            <div className="qs-empty">
              <Layers />
              破甲配置尚未加载。确认后端 /api/armor/status 可用后刷新。
            </div>
          ) : (
            <>
              <div className="qs-armor-top">
                <div className="qs-armor-master">
                  <button
                    type="button"
                    role="switch"
                    aria-checked={armor.enabled}
                    aria-label="破甲总开关"
                    className="qs-switch"
                    disabled={armorBusy}
                    onClick={() =>
                      void saveArmor((c) => {
                        c.enabled = !c.enabled;
                      }, armor.enabled ? "关闭破甲总开关" : "启用破甲总开关")
                    }
                  />
                  <div>
                    <div className="title">破甲总开关 / Master</div>
                    <div className="desc">
                      {armor.enabled ? "策略层正在拦截并改写模型请求" : "所有策略层待命，不改变请求流向"}
                    </div>
                  </div>
                </div>
                <div className="qs-armor-master">
                  <button
                    type="button"
                    role="switch"
                    aria-checked={!!armor.routing?.enabled}
                    aria-label="多模型路由"
                    className="qs-switch"
                    disabled={armorBusy}
                    onClick={() =>
                      void saveArmor((c) => {
                        c.routing.enabled = !c.routing.enabled;
                      }, armor.routing?.enabled ? "关闭多模型路由" : "启用多模型路由")
                    }
                  />
                  <div>
                    <div className="title">多模型路由 / Routing</div>
                    <div className="desc">按角色分配模型池并支持优先级回退</div>
                  </div>
                </div>
                <div className="qs-armor-master">
                  <button
                    type="button"
                    role="switch"
                    aria-checked={!!armor.evidence?.enabled}
                    aria-label="证据记录"
                    className="qs-switch"
                    disabled={armorBusy}
                    onClick={() =>
                      void saveArmor((c) => {
                        c.evidence.enabled = !c.evidence.enabled;
                      }, armor.evidence?.enabled ? "关闭破甲证据记录" : "启用破甲证据记录")
                    }
                  />
                  <div>
                    <div className="title">证据记录 / Evidence</div>
                    <div className="desc">记录请求改写哈希与文本指纹</div>
                  </div>
                </div>
              </div>

              <div className="qs-layers">
                {[...armor.layers]
                  .sort((a, b) => a.order - b.order)
                  .map((layer, index) => {
                    const meta = LAYER_META[layer.name] ?? {
                      title: layer.name,
                      desc: "自定义策略层",
                    };
                    const opts = Object.entries(layer.options ?? {});
                    return (
                      <div className={`qs-layer ${layer.enabled ? "on" : ""}`} key={`${layer.name}-${index}`}>
                        <div className="qs-layer-head">
                          <div className="qs-layer-name">
                            <span className="qs-layer-index">{String(index + 1).padStart(2, "0")}</span>
                            <div>
                              <div className="qs-layer-title">{meta.title}</div>
                              <div className="qs-layer-order">order {layer.order}</div>
                            </div>
                          </div>
                          <button
                            type="button"
                            role="switch"
                            aria-checked={layer.enabled}
                            aria-label={`切换 ${layer.name} 层`}
                            className="qs-switch"
                            disabled={armorBusy}
                            onClick={() =>
                              void saveArmor((c) => {
                                const targetLayer = c.layers.find(
                                  (l) => l.name === layer.name && l.order === layer.order,
                                );
                                if (targetLayer) targetLayer.enabled = !targetLayer.enabled;
                              }, `${layer.enabled ? "关闭" : "启用"} ${layer.name} 层`)
                            }
                          />
                        </div>
                        <div className="qs-layer-desc">{meta.desc}</div>
                        <div className="qs-layer-opts">
                          {opts.length === 0 ? (
                            <span className="qs-opt">no options</span>
                          ) : (
                            opts.map(([k, v]) => (
                              <span className="qs-opt" key={k}>
                                {k}: {typeof v === "string" ? v : JSON.stringify(v)}
                              </span>
                            ))
                          )}
                        </div>
                      </div>
                    );
                  })}
              </div>

              <div className="qs-armor-footer">
                <span className="qs-terminline">
                  <b>{armorSnapshots.length}</b> snapshots · evidence{" "}
                  <b>{armorVerify?.valid ? "MAC VALID" : armorVerify?.mac_checked ? "CHECK" : "LOCAL"}</b>
                </span>
                <div style={{ marginLeft: "auto", display: "flex", gap: 8, flexWrap: "wrap" }}>
                  <select
                    className="qs-select"
                    value={rollbackVersion}
                    onChange={(e) => setRollbackVersion(e.target.value)}
                    aria-label="选择回滚快照"
                  >
                    <option value="">回滚到快照…</option>
                    {armorSnapshots.slice(0, 30).map((s) => (
                      <option key={s.version} value={String(s.version)}>
                        v{s.version} {s.note ? `· ${s.note}` : ""}
                      </option>
                    ))}
                  </select>
                  <button
                    type="button"
                    className="qs-btn small"
                    onClick={() => void rollbackArmor()}
                    disabled={armorBusy || !rollbackVersion}
                  >
                    <RotateCcw /> 回滚
                  </button>
                  <button
                    type="button"
                    className="qs-btn small ghost"
                    onClick={() => setTab("evidence")}
                  >
                    <Fingerprint /> 查看证据链
                  </button>
                </div>
              </div>
            </>
          )}
        </div>
      </div>
    );
  }

  function renderConsoleCard() {
    return (
      <div className="qs-card">
        <div className="qs-card-body">
          <div className="qs-card-head">
            <div>
              <div className="qs-kicker">
                <span className="line" /> Direct Operation Console
              </div>
              <h3 className="qs-title">
                <Terminal /> 直调终端
              </h3>
              <div className="qs-sub">
                对话与任务之外，直接点选工具、注入参数并执行；默认 DRY-RUN，零审批链路。
              </div>
            </div>
            <div className="qs-head-actions">
              <span className="qs-chip lime">{availableToolCount} / {tools.length} READY</span>
              <span className="qs-chip dim">/api/qisha/mcp</span>
            </div>
          </div>

          <div className="qs-console-grid">
            <div className="qs-tool-pane">
              <div className="qs-tool-pane-head">
                <div className="qs-search">
                  <Search />
                  <input
                    className="qs-input"
                    placeholder="搜索工具 / 描述 / 来源项目 / 标签…"
                    value={toolSearch}
                    onChange={(e) => setToolSearch(e.target.value)}
                  />
                </div>
                <div
                  className="qs-filter-chips"
                  style={{ marginTop: 8, flexWrap: "nowrap", overflowX: "auto", paddingBottom: 2 }}
                >
                  {toolCats.map((cat) => (
                    <button
                      type="button"
                      key={cat}
                      className={`qs-filter-chip ${toolCategory === cat ? "active" : ""} ${
                        cat === "featured" ? "featured" : ""
                      }`}
                      onClick={() => setToolCategory(cat)}
                    >
                      {cat === "all" ? "全部" : cat === "featured" ? "★ 精选" : cat === "available" ? "可用" : cat}
                    </button>
                  ))}
                </div>
              </div>
              <div className="qs-tool-list">
                {filteredTools.length === 0 ? (
                  <div style={{ padding: 16, color: "#5f878b", fontSize: 11.5 }}>没有匹配的工具</div>
                ) : (
                  filteredTools.slice(0, 240).map((t) => (
                    <button
                      type="button"
                      key={t.name}
                      className={`qs-tool-item ${selectedTool?.name === t.name ? "selected" : ""}`}
                      onClick={() => selectTool(t.name)}
                      title={t.description || t.name}
                    >
                      <span className={`qs-risk-dot ${riskClass(t.risk)}`} />
                      <span className="tname">
                        {t.name}
                        {t.featured && (
                          <Star
                            className="qs-tool-flag"
                            style={{ display: "inline-block", marginLeft: 5, verticalAlign: "-1px" }}
                          />
                        )}
                      </span>
                      <span
                        className={`qs-tool-installed ${t.available ? "ok" : ""}`}
                        title={
                          t.available
                            ? t.backend === "native"
                              ? "内置可用"
                              : t.backend === "c2"
                                ? "C2 后端可用"
                                : "本机已安装"
                            : "未检测到本机可执行文件"
                        }
                      />
                      <span className="qs-mono-dim" style={{ fontSize: 9 }}>
                        {t.category || "other"}
                      </span>
                    </button>
                  ))
                )}
              </div>
            </div>

            <div className="qs-exec-pane">
              {!selectedTool ? (
                <div className="qs-empty">
                  <SquareTerminal /> 工具目录尚未加载
                </div>
              ) : (
                <>
                  <div className="qs-exec-tool-head">
                    <div className="name">
                      <span>{selectedTool.name}</span>
                      <span className={`qs-chip ${riskChipClass(selectedTool.risk)}`}>
                        {selectedTool.risk || "unknown"} risk
                      </span>
                      <span className="qs-chip dim">{selectedTool.category || "other"}</span>
                    </div>
                    <div className="desc">{selectedTool.description || "无描述"}</div>
                    {selectedTool.command?.executable && (
                      <div className="qs-mono-dim">
                        $ {selectedTool.command.executable} {(selectedTool.command.args ?? []).join(" ")}
                      </div>
                    )}
                    {(selectedTool.module || selectedTool.homepage || (selectedTool.tags ?? []).length > 0) && (
                      <div className="qs-tool-meta-row">
                        {selectedTool.module && (
                          <span className="qs-chip dim" style={{ height: 20, fontSize: 9 }}>
                            {selectedTool.module}
                          </span>
                        )}
                        {(selectedTool.tags ?? []).map((tag) => (
                          <span
                            key={tag}
                            className="qs-chip"
                            style={{ height: 20, fontSize: 9, color: "#7fb6b8" }}
                          >
                            #{tag}
                          </span>
                        ))}
                        {selectedTool.homepage && (
                          <a
                            className="qs-tool-source"
                            href={selectedTool.homepage}
                            target="_blank"
                            rel="noreferrer"
                          >
                            项目主页 <ArrowUpRight style={{ width: 10, height: 10 }} />
                          </a>
                        )}
                      </div>
                    )}
                    <div className="qs-tool-availability">
                      <span>
                        状态 <b className={selectedTool.available ? "ok" : "missing"}>
                          {selectedTool.available ? "可用" : "未安装"}
                        </b>
                      </span>
                      <span>
                        后端 <b>{selectedTool.backend === "native" ? "内置引擎" : selectedTool.backend === "c2" ? "C2" : "本机 PATH"}</b>
                      </span>
                      {selectedTool.backend === "native" ? (
                        <span>无需安装外部依赖，直接经执行网关运行</span>
                      ) : selectedTool.available ? (
                        <code>{selectedTool.resolved_path || selectedTool.command?.executable || "-"}</code>
                      ) : (
                        <span>
                          PATH 中未找到 <code>{selectedTool.command?.executable || "-"}</code>；安装对应项目后即可 LIVE 执行
                        </span>
                      )}
                    </div>
                  </div>

                  <div className="qs-form-grid">
                    <div className="qs-field">
                      <label>
                        <Target style={{ width: 11, height: 11 }} /> 目标 · {selectedTargetParam}
                        {(selectedTool.input_schema?.required ?? []).includes(selectedTargetParam) && (
                          <span className="req">*</span>
                        )}
                      </label>
                      <input
                        className="qs-input mono"
                        placeholder="例如 example.com / 10.0.0.5 / https://target"
                        value={target}
                        onChange={(e) => setTarget(e.target.value)}
                      />
                    </div>
                    <div className="qs-field">
                      <label>
                        <Fingerprint style={{ width: 11, height: 11 }} /> 任务 ID · task_id <span className="req">*</span>
                      </label>
                      <input
                        className="qs-input mono"
                        placeholder="留空自动生成 ui-xxxx"
                        value={taskId}
                        onChange={(e) => setTaskId(e.target.value)}
                      />
                    </div>

                    {schemaProps.map(([name, prop]) => (
                      <div
                        className={`qs-field ${
                          prop.type === "array" || /payload|body|data|query|command|script/i.test(name) ? "wide" : ""
                        }`}
                        key={name}
                      >
                        <label title={prop.description}>
                          {name}
                          {(selectedTool.input_schema?.required ?? []).includes(name) && (
                            <span className="req">*</span>
                          )}
                          <span className="qs-chip dim" style={{ height: 18, padding: "0 6px", fontSize: 8 }}>
                            {prop.type || "any"}
                          </span>
                        </label>
                        {prop.enum && prop.enum.length > 0 ? (
                          <select
                            className="qs-select"
                            value={argInputs[name] ?? ""}
                            onChange={(e) => setArgInputs((prev) => ({ ...prev, [name]: e.target.value }))}
                          >
                            <option value="">默认</option>
                            {prop.enum.map((v) => (
                              <option key={text(v)} value={text(v)}>
                                {text(v)}
                              </option>
                            ))}
                          </select>
                        ) : prop.type === "boolean" ? (
                          <select
                            className="qs-select"
                            value={argInputs[name] ?? ""}
                            onChange={(e) => setArgInputs((prev) => ({ ...prev, [name]: e.target.value }))}
                          >
                            <option value="">默认</option>
                            <option value="true">true</option>
                            <option value="false">false</option>
                          </select>
                        ) : prop.type === "array" || /payload|body|data|query|command|script/i.test(name) ? (
                          <textarea
                            className="qs-textarea"
                            rows={2}
                            placeholder={schemaPlaceholder(name, prop)}
                            value={argInputs[name] ?? ""}
                            onChange={(e) => setArgInputs((prev) => ({ ...prev, [name]: e.target.value }))}
                          />
                        ) : (
                          <input
                            className="qs-input mono"
                            type={prop.type === "integer" || prop.type === "number" ? "number" : "text"}
                            placeholder={schemaPlaceholder(name, prop)}
                            value={argInputs[name] ?? ""}
                            onChange={(e) => setArgInputs((prev) => ({ ...prev, [name]: e.target.value }))}
                          />
                        )}
                        {prop.description && (
                          <div className="hint" title={prop.description}>
                            {prop.description}
                          </div>
                        )}
                      </div>
                    ))}

                    <div className="qs-field">
                      <label>
                        <Activity style={{ width: 11, height: 11 }} /> 操作者 · actor
                      </label>
                      <input
                        className="qs-input mono"
                        value={actor}
                        onChange={(e) => setActor(e.target.value)}
                      />
                    </div>
                    <div className="qs-field" style={{ justifyContent: "flex-end" }}>
                      <label style={{ marginBottom: 2 }}>执行模式</label>
                      <div className="qs-switch-row">
                        <button
                          type="button"
                          role="switch"
                          aria-checked={dryRun}
                          aria-label="切换 dry-run"
                          className="qs-switch"
                          onClick={() => setDryRun((v) => !v)}
                        />
                        <span style={{ color: dryRun ? "#9ff8ec" : "#ffd08a", fontFamily: "var(--qs-mono)" }}>
                          {dryRun ? "DRY-RUN · 仅校验与记录" : "LIVE · 真实执行"}
                        </span>
                      </div>
                    </div>
                  </div>

                  <div className="qs-exec-meta">
                    <div className="qs-mono-dim">
                      参数将合并为 arguments 发送至 MCP tools/call；未填字段由服务端默认值补齐。
                    </div>
                    <button
                      type="button"
                      className={`qs-btn ${dryRun ? "" : "primary"}`}
                      onClick={() => void executeTool()}
                      disabled={execBusy}
                    >
                      {execBusy ? <Loader2 className="qs-spin" /> : dryRun ? <Send /> : <Zap />}
                      {execBusy ? "执行中…" : dryRun ? "验证并记录（DRY-RUN）" : "执行 LIVE 调用"}
                    </button>
                  </div>

                  <div className="qs-console-out">
                    <div className="qs-console-out-head">
                      <span>operation.output</span>
                      <span style={{ display: "inline-flex", gap: 8, alignItems: "center" }}>
                        {execText && (
                          <button
                            type="button"
                            className="qs-detail-toggle"
                            style={{ margin: 0 }}
                            onClick={() => void copyText(execText, "输出已复制")}
                          >
                            <Copy style={{ width: 10, height: 10 }} /> copy
                          </button>
                        )}
                        <span>{execBusy ? <Loader2 className="qs-spin" style={{ width: 12, height: 12 }} /> : "tty0"}</span>
                      </span>
                    </div>
                    <pre className={execFailed ? "error" : ""}>
                      {execText ||
                        "$ qisha> 等待指令…\n  选择左侧工具，填写目标，然后点击执行。\n  DRY-RUN 不会触碰真实目标；LIVE 调用直连执行网关。"}
                    </pre>
                  </div>
                </>
              )}
            </div>
          </div>
        </div>
      </div>
    );
  }

  function renderSchedulesCard() {
    return (
      <div className="qs-card">
        <div className="qs-card-body" style={{ paddingBottom: 12 }}>
          <div className="qs-card-head" style={{ marginBottom: 10 }}>
            <div>
              <div className="qs-kicker">
                <span className="line" /> Autonomous Ops
              </div>
              <h3 className="qs-title">
                <CalendarClock /> 定时任务
              </h3>
            </div>
            <div className="qs-head-actions">
              <Link prefetch={false} href="/function/schedules" className="qs-btn small ghost">
                管理 <ArrowUpRight />
              </Link>
            </div>
          </div>
          {schedules.length === 0 ? (
            <div className="qs-empty" style={{ padding: "26px 12px" }}>
              <CalendarClock /> 还没有计划任务
            </div>
          ) : (
            <div>
              {schedules.slice(0, 5).map((s) => (
                <div className="qs-schedule-row" key={s.id}>
                  <div className="qs-schedule-main">
                    <div className="qs-schedule-name">
                      <span style={{ marginRight: 7, fontFamily: "var(--qs-mono)", color: "#5f8d91", fontSize: 10 }}>
                        #{s.id}
                      </span>
                      {s.name || s.remark || "未命名计划"}
                    </div>
                    <div className="qs-schedule-meta">
                      下次 {fmtTime(s.next_start)} · {s.schedule_type || "cron"} · 已跑 {s.run_count ?? 0} 次
                    </div>
                  </div>
                  <div className="qs-schedule-actions">
                    <span className={`qs-chip ${scheduleChipClass(s.status, s.enabled)}`}>
                      {scheduleStatusLabel(s.status)}
                    </span>
                    <button
                      type="button"
                      className="qs-btn small ghost"
                      title={s.enabled === false || s.status === "paused" ? "恢复计划" : "暂停计划"}
                      disabled={scheduleBusyId === s.id}
                      onClick={() => void scheduleAction(s, s.enabled === false || s.status === "paused" ? "resume" : "pause")}
                    >
                      {s.enabled === false || s.status === "paused" ? <Play /> : <Pause />}
                    </button>
                    <button
                      type="button"
                      className="qs-btn small ghost"
                      title="立即运行"
                      disabled={scheduleBusyId === s.id}
                      onClick={() => void scheduleAction(s, "run-now")}
                    >
                      {scheduleBusyId === s.id ? <Loader2 className="qs-spin" /> : <Zap />}
                    </button>
                  </div>
                </div>
              ))}
              {schedules.length > 5 && (
                <div className="qs-mono-dim" style={{ paddingTop: 9 }}>
                  另有 {schedules.length - 5} 项计划，前往管理页查看全部。
                </div>
              )}
            </div>
          )}
        </div>
      </div>
    );
  }

  function renderEvidenceView() {
    return (
      <div className="qs-card">
        <div className="qs-card-body" style={{ paddingBottom: 12 }}>
          <div className="qs-card-head" style={{ marginBottom: 8 }}>
            <div>
              <div className="qs-kicker">
                <span className="line" /> Hash-Chained Evidence
              </div>
              <h3 className="qs-title">
                <Fingerprint /> 证据流
              </h3>
            </div>
            <div className="qs-head-actions">
              <span className={`qs-chip ${evidenceVerified ? "lime" : "amber"}`}>
                {evidenceVerified ? "VERIFIED" : "CHECK"}
              </span>
              <button type="button" className="qs-btn small ghost" onClick={() => setTab("evidence")}>
                全链 <ArrowUpRight />
              </button>
            </div>
          </div>
          {evidenceEvents.length === 0 ? (
            <div className="qs-empty" style={{ padding: "26px 12px" }}>
              <Fingerprint /> 尚无执行证据，执行一次工具即可生成哈希链
            </div>
          ) : (
            <div className="qs-feed">
              {evidenceEvents
                .slice(0, 7)
                .reverse()
                .map((ev, i) => (
                  <div className={`qs-feed-item ${ev.error ? "bad" : ev.allowed === false ? "warn" : "ok"}`} key={ev.id || i}>
                    <div className="qs-feed-title">
                      <span>{ev.dry_run ? "DRY-RUN" : text(ev.type, "event")}</span>
                      <span className="qs-feed-time">{fmtTime(ev.time)}</span>
                    </div>
                    <div className="qs-feed-meta">
                      {text(ev.tool, "—")} → {text(ev.target, "—")}
                      <br />
                      task={text(ev.task_id, "—")} · {text(ev.decision, "recorded")}
                    </div>
                  </div>
                ))}
            </div>
          )}
        </div>
      </div>
    );
  }

  function renderPulseCard() {
    const alertList = alerts ?? [];
    const highAlerts = alertList.filter((a) => /high|critical/i.test(text(a.severity))).length;
    return (
      <div className="qs-card">
        <div className="qs-card-body" style={{ paddingBottom: 14 }}>
          <div className="qs-card-head" style={{ marginBottom: 12 }}>
            <div>
              <div className="qs-kicker">
                <span className="line" /> Situation Pulse
              </div>
              <h3 className="qs-title">
                <Gauge /> 态势脉冲
              </h3>
            </div>
            <span className={`qs-chip ${evidenceVerified ? "lime" : "amber"}`}>{evidenceVerified ? "NOMINAL" : "REVIEW"}</span>
          </div>
          <div className="qs-pulse-bars">
            <div className="qs-pulse-cell">
              <div className="n">{text(sessionSnapshot.credentials?.length, "0")}</div>
              <div className="l">Credentials</div>
            </div>
            <div className="qs-pulse-cell">
              <div className="n">{text(sessionSnapshot.tickets?.length, "0")}</div>
              <div className="l">Tickets</div>
            </div>
            <div className="qs-pulse-cell">
              <div className="n">{String(sessionCommands.length)}</div>
              <div className="l">Commands</div>
            </div>
            <div className="qs-pulse-cell">
              <div className="n" style={{ color: highAlerts > 0 ? "#ff8fae" : undefined }}>
                {String(alertList.length)}
              </div>
              <div className="l">Defense Alerts</div>
            </div>
          </div>
          <div className="qs-mono-dim" style={{ marginTop: 12, lineHeight: 1.7 }}>
            策略档位 · max_risk={status?.policy?.max_risk ?? "—"} · approval={status?.policy?.require_approval_at ?? "—"}
            <br />
            c2.backends={String(status?.c2_backends?.length ?? 0)} · graph={graphNodeCount} nodes / {graphEdgeCount} edges
          </div>
        </div>
      </div>
    );
  }

  /* ------------------------- render: arsenal ------------------------- */

  function renderArsenal() {
    return (
      <>
        <div className="qs-section-head">
          <div>
            <div className="qs-kicker">
              <span className="line" /> Arsenal / 知识即武器
            </div>
            <h2>
              武器库 <span>· ARSENAL</span>
            </h2>
            <p>
              注入、绕过与利用方法论的中枢库。内置条目随版本演进，自定义条目与 JSON/JSONL 导入实时落盘；对话中的{" "}
              <code style={{ color: "#9ff8ec" }}>qisha_knowledge</code> 工具读取同一份存储。
            </p>
          </div>
          <div className="qs-section-tools">
            <button type="button" className="qs-btn" onClick={() => setKModal({ kind: "import" })}>
              <Upload /> 导入知识
            </button>
            <button type="button" className="qs-btn primary" onClick={() => setKModal({ kind: "add" })}>
              <Plus /> 新增条目
            </button>
          </div>
        </div>

        <div className="qs-card" style={{ marginBottom: 16 }}>
          <div className="qs-card-body" style={{ padding: 14 }}>
            <div className="qs-toolbar" style={{ marginBottom: 0 }}>
              <div className="qs-search">
                <Search />
                <input
                  className="qs-input"
                  placeholder="搜索标题、正文、标签…"
                  value={kQuery}
                  onChange={(e) => setKQuery(e.target.value)}
                />
              </div>
              <div className="qs-filter-chips">
                {knowledgeCategories.map((cat) => (
                  <button
                    type="button"
                    key={cat}
                    className={`qs-filter-chip ${kCategory === cat ? "active" : ""}`}
                    onClick={() => setKCategory(cat)}
                  >
                    {cat === "all" ? "全部" : cat}
                  </button>
                ))}
              </div>
              <div style={{ marginLeft: "auto", display: "flex", gap: 8, alignItems: "center" }}>
                <span className="qs-chip lime">{knowledgeCount} ENTRIES</span>
                <button type="button" className="qs-btn small ghost" onClick={() => void reloadKnowledge()}>
                  <RefreshCw /> 同步
                </button>
              </div>
            </div>
          </div>
        </div>

        {filteredKnowledge.length === 0 ? (
          <div className="qs-empty">
            <BookOpen />
            {knowledge.length === 0 ? "知识库为空，导入或新增第一条武器方法论。" : "没有匹配的条目，换个关键词试试。"}
          </div>
        ) : (
          <div className="qs-kcards">
            {filteredKnowledge.map((entry) => (
              <button
                type="button"
                className="qs-kcard"
                key={entry.id}
                onClick={() => setKModal({ kind: "detail", entry })}
              >
                <div className="qs-kcard-top">
                  <span className="qs-chip cyan">{entry.category || "未分类"}</span>
                  <span className={`qs-chip ${entry.builtin ? "lime" : "violet"}`}>
                    {entry.builtin ? "CORE" : "CUSTOM"}
                  </span>
                </div>
                <div className="qs-kcard-title">{entry.title}</div>
                <div className="qs-kcard-body">{entry.content}</div>
                <div className="qs-tag-row">
                  {(entry.tags ?? []).slice(0, 4).map((tag) => (
                    <span className="qs-tag" key={tag}>
                      #{tag}
                    </span>
                  ))}
                </div>
                <div className="qs-kcard-foot">
                  <span>{entry.source || "qisha-core"}</span>
                  <span>{entry.builtin ? "READONLY" : "EDITABLE"}</span>
                </div>
              </button>
            ))}
          </div>
        )}
      </>
    );
  }

  /* ------------------------- render: assets ------------------------- */

  function renderAssets() {
    const displayAssets = filteredAssets.slice(0, 240);
    return (
      <>
        <div className="qs-section-head">
          <div>
            <div className="qs-kicker">
              <span className="line" /> Attack Surface Matrix
            </div>
            <h2>
              资源矩阵 <span>· ASSETS</span>
            </h2>
            <p>
              汇总任务与证据图谱发现的域名、IP、URL、端口与指纹技术栈，按类型快速定位高价值目标；所有数据来自实时资产表与证据图谱投影。
            </p>
          </div>
          <div className="qs-section-tools">
            <span className="qs-chip lime">{assetTotal} ASSETS</span>
            <span className="qs-chip violet">{graphNodeCount} NODES</span>
            <button type="button" className="qs-btn" onClick={() => void loadAll(false)} disabled={refreshing}>
              <RefreshCw className={refreshing ? "qs-spin" : ""} /> 刷新资产
            </button>
          </div>
        </div>

        <div className="qs-assets-grid">
          <div className="qs-card">
            <div className="qs-card-body">
              <div className="qs-card-head">
                <div>
                  <div className="qs-kicker">
                    <span className="line" /> Asset Ledger
                  </div>
                  <h3 className="qs-title">
                    <Network /> 资产清单
                  </h3>
                </div>
                <span className="qs-mono-dim">
                  SHOWING {displayAssets.length} / {filteredAssets.length}
                </span>
              </div>
              <div className="qs-toolbar">
                <div className="qs-search">
                  <Search />
                  <input
                    className="qs-input"
                    placeholder="搜索域名 / IP / URL / 技术栈…"
                    value={assetSearch}
                    onChange={(e) => setAssetSearch(e.target.value)}
                  />
                </div>
                <div className="qs-filter-chips">
                  {assetTypes.map((type) => (
                    <button
                      type="button"
                      key={type}
                      className={`qs-filter-chip ${assetType === type ? "active" : ""}`}
                      onClick={() => setAssetType(type)}
                    >
                      {type === "all" ? "全部类型" : type}
                    </button>
                  ))}
                </div>
              </div>
              {displayAssets.length === 0 ? (
                <div className="qs-empty">
                  <Database />
                  暂无资产记录。执行侦察或任务后，发现的资产会自动出现在这里。
                </div>
              ) : (
                <div className="qs-table-wrap">
                  <table className="qs-table">
                    <thead>
                      <tr>
                        <th>资产 / Target</th>
                        <th>类型</th>
                        <th>端口 · 服务</th>
                        <th>技术栈</th>
                        <th>关联任务</th>
                        <th>最近发现</th>
                      </tr>
                    </thead>
                    <tbody>
                      {displayAssets.map((a, i) => {
                        const value = a.domain || a.value || a.url || a.ip || (a.id !== undefined ? String(a.id) : "—");
                        const ports = (a.open_ports ?? [])
                          .map((p) => `${p.port ?? "?"}${p.service ? `/${p.service}` : ""}`)
                          .join(" · ");
                        const sub = [a.url, a.ip && !String(value).includes(a.ip) ? a.ip : "", a.root_domain]
                          .filter(Boolean)
                          .join(" · ");
                        return (
                          <tr key={`${text(a.id)}-${i}`}>
                            <td>
                              <div className="qs-asset-val">{value}</div>
                              {sub && (
                                <div className="qs-mono-dim" style={{ marginTop: 3, wordBreak: "break-all" }}>
                                  {sub}
                                </div>
                              )}
                              {a.page_title && (
                                <div className="qs-mono-dim" style={{ marginTop: 3, color: "#8bb7b6" }}>
                                  “{a.page_title}”
                                </div>
                              )}
                            </td>
                            <td>
                              <span className="qs-chip">{a.type || "unknown"}</span>
                            </td>
                            <td>
                              <div className="qs-mono-dim">
                                {ports || (a.port ? `${a.port}${a.service_name ? `/${a.service_name}` : ""}` : "—")}
                              </div>
                            </td>
                            <td>
                              <div className="qs-tag-row">
                                {(a.technologies ?? []).slice(0, 4).map((t) => (
                                  <span className="qs-tag" key={t}>
                                    {t}
                                  </span>
                                ))}
                                {(a.technologies ?? []).length === 0 && <span className="qs-mono-dim">—</span>}
                              </div>
                            </td>
                            <td>
                              <div className="qs-mono-dim">
                                {(a.task_ids ?? []).length > 0
                                  ? (a.task_ids ?? []).map((id) => `#${id}`).join(" ")
                                  : a.task_source || "—"}
                              </div>
                            </td>
                            <td>
                              <div className="qs-mono-dim">{fmtTime(a.last_seen)}</div>
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
          </div>

          <div className="qs-stack">
            <div className="qs-card">
              <div className="qs-card-body">
                <div className="qs-card-head" style={{ marginBottom: 12 }}>
                  <div>
                    <div className="qs-kicker">
                      <span className="line" /> Surface Topology
                    </div>
                    <h3 className="qs-title">
                      <Globe /> 类型分布
                    </h3>
                  </div>
                </div>
                {assetTypeBars.length === 0 ? (
                  <div className="qs-mono-dim">暂无资产分布数据</div>
                ) : (
                  <div className="qs-bar-list">
                    {assetTypeBars.map((b, i) => {
                      const max = assetTypeBars[0]?.count || 1;
                      return (
                        <div className="qs-bar-row" key={b.label}>
                          <div className="qs-bar-label">
                            <span>{b.label}</span>
                            <span>{b.count}</span>
                          </div>
                          <div className="qs-bar-track">
                            <div
                              className={`qs-bar-fill ${i % 2 ? "magenta" : ""}`}
                              style={{ width: `${Math.max(6, (b.count / max) * 100)}%` }}
                            />
                          </div>
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>
            </div>

            <div className="qs-card">
              <div className="qs-card-body">
                <div className="qs-card-head" style={{ marginBottom: 12 }}>
                  <div>
                    <div className="qs-kicker">
                      <span className="line" /> Evidence Graph
                    </div>
                    <h3 className="qs-title">
                      <Crosshair /> 证据图谱投影
                    </h3>
                  </div>
                </div>
                <div className="qs-graph-stats">
                  <div className="qs-stat-box">
                    <div className="v">{graphNodeCount}</div>
                    <div className="k">Nodes</div>
                  </div>
                  <div className="qs-stat-box">
                    <div className="v">{graphEdgeCount}</div>
                    <div className="k">Edges</div>
                  </div>
                  <div className="qs-stat-box">
                    <div className="v">{text(graph?.source, "—")}</div>
                    <div className="k">Source</div>
                  </div>
                  <div className="qs-stat-box">
                    <div className="v">{text(graph?.evidence_total ?? evidenceTotal, "0")}</div>
                    <div className="k">Evidence</div>
                  </div>
                </div>
                {graphKindBars.length === 0 ? (
                  <div className="qs-mono-dim">图谱暂无节点，执行工具后自动投影。</div>
                ) : (
                  <div className="qs-bar-list">
                    {graphKindBars.map((b, i) => {
                      const max = graphKindBars[0]?.count || 1;
                      return (
                        <div className="qs-bar-row" key={b.label}>
                          <div className="qs-bar-label">
                            <span>{b.label}</span>
                            <span>{b.count}</span>
                          </div>
                          <div className="qs-bar-track">
                            <div
                              className={`qs-bar-fill ${i % 2 ? "magenta" : ""}`}
                              style={{ width: `${Math.max(6, (b.count / max) * 100)}%` }}
                            />
                          </div>
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>
            </div>
          </div>
        </div>
      </>
    );
  }

  /* ------------------------- render: evidence ------------------------- */

  function renderEvidence() {
    const armorEvidenceList = armorEvents ?? [];
    const armorValid = armorVerify?.valid ?? armorStatus?.evidence?.valid ?? false;
    const armorPath = armorEvidencePath || armorStatus?.evidence_path || "";
    return (
      <>
        <div className="qs-section-head">
          <div>
            <div className="qs-kicker">
              <span className="line" /> Provenance / Immutable Trail
            </div>
            <h2>
              溯源链 <span>· LEDGER</span>
            </h2>
            <p>
              每一条执行决策都被写入哈希链：批准与否、参数指纹、输出指纹、耗时与退出码。这里不是日志，而是可验证、可重放的操作证据。
            </p>
          </div>
          <div className="qs-section-tools">
            <span className="qs-chip violet">HMAC {armorStatus?.hmac_configured ? "ON" : "OFF"}</span>
            <button type="button" className="qs-btn" onClick={() => void loadAll(false)} disabled={refreshing}>
              <RefreshCw className={refreshing ? "qs-spin" : ""} /> 刷新证据
            </button>
          </div>
        </div>

        <div className={`qs-verify-banner ${evidenceVerified ? "" : "bad"}`}>
          <div className="qs-verify-main">
            <div className="qs-verify-icon">
              {evidenceVerified ? <ShieldCheck /> : <AlertTriangle />}
            </div>
            <div>
              <div className="t">
                {evidenceVerified ? "EVIDENCE CHAIN INTACT" : "EVIDENCE CHAIN NEEDS ATTENTION"}
              </div>
              <div className="s">
                {evidenceVerified
                  ? `${evidenceTotal} 条执行事件 · 哈希链校验通过`
                  : evidenceVerifyError || `${evidenceTotal} 条执行事件 · 校验未通过或尚无记录`}
              </div>
            </div>
          </div>
          <div style={{ display: "flex", gap: 10, flexWrap: "wrap", alignItems: "center" }}>
            <span className="qs-chip">TOTAL {evidenceTotal}</span>
            <span className="qs-chip lime">ARMOR {armorEvidenceList.length}</span>
            <span className="qs-chip dim" title={evidence?.path || status?.evidence?.path || ""}>
              {shortHash(evidence?.path || status?.evidence?.path || "ledger", 18, 10)}
            </span>
          </div>
        </div>

        <div className="qs-evidence-grid">
          <div className="qs-card">
            <div className="qs-card-body">
              <div className="qs-card-head">
                <div>
                  <div className="qs-kicker">
                    <span className="line" /> Execution Ledger
                  </div>
                  <h3 className="qs-title">
                    <Fingerprint /> 执行证据链
                  </h3>
                </div>
                <button
                  type="button"
                  className="qs-btn small ghost"
                  onClick={() => void copyText(pretty(evidenceEvents), "证据事件 JSON 已复制")}
                  disabled={evidenceEvents.length === 0}
                >
                  <Copy /> 复制全部
                </button>
              </div>
              {evidenceEvents.length === 0 ? (
                <div className="qs-empty">
                  <Fingerprint /> 尚无执行证据
                </div>
              ) : (
                <div className="qs-ledger">
                  {[...evidenceEvents].reverse().map((ev, i) => {
                    const key = `${ev.id || "ev"}-${i}`;
                    const open = expandedEvent === key;
                    const ok = !ev.error && ev.allowed !== false;
                    return (
                      <div className="qs-ledger-item" key={key}>
                        <div className="qs-ledger-head">
                          <span className={`qs-chip ${ok ? (ev.dry_run ? "amber" : "lime") : "magenta"}`}>
                            {ev.dry_run ? "DRY-RUN" : ev.error ? "ERROR" : ev.allowed === false ? "DENIED" : "EXECUTED"}
                          </span>
                          <span className="qs-ledger-type">
                            {text(ev.tool, "—")} → {text(ev.target, "—")}
                          </span>
                          <span className="qs-feed-time" style={{ marginLeft: "auto" }}>
                            {fmtTime(ev.time)}
                          </span>
                        </div>
                        <div className="qs-ledger-line">
                          <b>task</b> {text(ev.task_id, "—")} · <b>actor</b> {text(ev.actor, "—")} · <b>type</b>{" "}
                          {text(ev.type, "—")} · <b>risk</b> {text(ev.risk, "—")}
                          {ev.exit_code !== undefined && (
                            <>
                              {" "}
                              · <b>exit</b> {String(ev.exit_code)}
                            </>
                          )}
                          {ev.duration_ms !== undefined && (
                            <>
                              {" "}
                              · <b>{String(ev.duration_ms)}ms</b>
                            </>
                          )}
                          {ev.truncated && <> · truncated</>}
                          {ev.timed_out && <> · timeout</>}
                        </div>
                        {ev.error && (
                          <div className="qs-ledger-line" style={{ color: "#ff9fb8" }}>
                            error: {text(ev.error)}
                          </div>
                        )}
                        <div className="qs-hash">
                          HASH {shortHash(ev.hash, 16, 10)} · PREV {shortHash(ev.prev_hash, 16, 10)} · ARGS{" "}
                          {shortHash(ev.args_hash, 10, 6)}
                          {ev.output_hash ? ` · OUT ${shortHash(ev.output_hash, 10, 6)}` : ""}
                        </div>
                        <button
                          type="button"
                          className="qs-detail-toggle"
                          onClick={() => setExpandedEvent(open ? null : key)}
                        >
                          {open ? <ChevronUp style={{ width: 11, height: 11 }} /> : <ChevronDown style={{ width: 11, height: 11 }} />}
                          {open ? "收起现场 JSON" : "展开现场 JSON"}
                        </button>
                        {open && <pre className="qs-json-pre">{pretty(ev)}</pre>}
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          </div>

          <div className="qs-stack">
            <div className="qs-card">
              <div className="qs-card-body">
                <div className="qs-card-head" style={{ marginBottom: 10 }}>
                  <div>
                    <div className="qs-kicker">
                      <span className="line" /> Armor Telemetry
                    </div>
                    <h3 className="qs-title">
                      <Layers /> 破甲证据
                    </h3>
                  </div>
                  <span className={`qs-chip ${armorValid ? "lime" : "amber"}`}>
                    {armorValid ? "VALID" : armorVerify?.mac_checked ? "CHECK" : "LOCAL"}
                  </span>
                </div>
                <div className="qs-mono-dim" style={{ marginBottom: 10, wordBreak: "break-all" }}>
                  {armorPath || "未启用破甲证据文件"}
                </div>
                {armorEvidenceList.length === 0 ? (
                  <div className="qs-empty" style={{ padding: "22px 10px" }}>
                    <Layers /> 暂无破甲改写记录
                  </div>
                ) : (
                  <div className="qs-ledger" style={{ maxHeight: 260 }}>
                    {[...armorEvidenceList].reverse().slice(0, 20).map((ev, i) => (
                      <div className="qs-ledger-item" key={i}>
                        <div className="qs-ledger-head">
                          <span className="qs-chip violet">{text(ev.type, "armor")}</span>
                          <span className="qs-feed-time" style={{ marginLeft: "auto" }}>
                            {fmtTime(ev.time)}
                          </span>
                        </div>
                        <div className="qs-ledger-line">
                          {text(ev.model, text(ev.profile_id, "—"))} · layers={text(ev.layers, text(ev.layer, "—"))}
                        </div>
                        <div className="qs-hash">HASH {shortHash(ev.hash, 14, 8)}</div>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            </div>

            <div className="qs-card">
              <div className="qs-card-body">
                <div className="qs-card-head" style={{ marginBottom: 10 }}>
                  <div>
                    <div className="qs-kicker">
                      <span className="line" /> Session Intelligence
                    </div>
                    <h3 className="qs-title">
                      <Database /> 会话情报
                    </h3>
                  </div>
                  <span className="qs-chip">{sessionCommands.length} CMDS</span>
                </div>
                <div className="qs-pulse-bars" style={{ marginBottom: 12 }}>
                  <div className="qs-pulse-cell">
                    <div className="n">{text(sessionSnapshot.credentials?.length, "0")}</div>
                    <div className="l">Credentials (redacted)</div>
                  </div>
                  <div className="qs-pulse-cell">
                    <div className="n">{text(sessionSnapshot.tickets?.length, "0")}</div>
                    <div className="l">Tickets</div>
                  </div>
                </div>
                {sessionCommands.length === 0 ? (
                  <div className="qs-mono-dim">暂无通过工具记录的命令输出。</div>
                ) : (
                  <div className="qs-feed">
                    {[...sessionCommands]
                      .reverse()
                      .slice(0, 8)
                      .map((c, i) => (
                        <div className="qs-feed-item ok" key={i}>
                          <div className="qs-feed-title">
                            <span>
                              {c.tool || "—"} <span style={{ color: "#5f8d91" }}>→</span> {c.target || "—"}
                            </span>
                            <span className="qs-feed-time">{c.exit_code !== undefined ? `exit ${c.exit_code}` : c.backend || ""}</span>
                          </div>
                          <div className="qs-feed-meta">
                            task={c.task_id || "—"} · risk={c.risk || "—"}
                            {c.truncated ? " · truncated" : ""}
                          </div>
                        </div>
                      ))}
                  </div>
                )}
              </div>
            </div>

            <div className="qs-card">
              <div className="qs-card-body">
                <div className="qs-card-head" style={{ marginBottom: 10 }}>
                  <div>
                    <div className="qs-kicker">
                      <span className="line" /> Defense Radar
                    </div>
                    <h3 className="qs-title">
                      <Activity /> 防御告警
                    </h3>
                  </div>
                  <span className={`qs-chip ${alerts.length > 0 ? "amber" : "dim"}`}>{alerts.length} ALERTS</span>
                </div>
                {alerts.length === 0 ? (
                  <div className="qs-mono-dim">当前没有异常告警，态势平稳。</div>
                ) : (
                  <div className="qs-feed">
                    {alerts.slice(0, 8).map((a, i) => (
                      <div
                        className={`qs-feed-item ${/high|critical/i.test(text(a.severity)) ? "bad" : "warn"}`}
                        key={a.id || i}
                      >
                        <div className="qs-feed-title">
                          <span>{text(a.rule, text(a.message, "异常事件"))}</span>
                          <span className="qs-feed-time">{text(a.severity, "info")}</span>
                        </div>
                        {a.message && a.rule && <div className="qs-feed-meta">{text(a.message)}</div>}
                        <div className="qs-feed-meta">{fmtTime(a.time)}</div>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            </div>
          </div>
        </div>
      </>
    );
  }

  /* ------------------------- render: modal ------------------------- */

  function renderKnowledgeModal() {
    if (!kModal) return null;
    if (kModal.kind === "detail") {
      const entry = kModal.entry;
      return (
        <div className="qs-modal-backdrop" onMouseDown={(e) => e.target === e.currentTarget && setKModal(null)}>
          <div className="qs-modal">
            <div className="qs-modal-head">
              <div>
                <div className="qs-kicker">
                  <span className="line" /> Weapon Dossier
                </div>
                <h3 className="qs-title" style={{ fontSize: 20 }}>
                  {entry.title}
                </h3>
                <div className="qs-modal-meta" style={{ marginTop: 10 }}>
                  <span className="qs-chip">{entry.category || "未分类"}</span>
                  <span className={`qs-chip ${entry.builtin ? "lime" : "violet"}`}>
                    {entry.builtin ? "CORE · READONLY" : "CUSTOM"}
                  </span>
                  {(entry.tags ?? []).map((t) => (
                    <span className="qs-tag" key={t}>
                      #{t}
                    </span>
                  ))}
                </div>
              </div>
              <button type="button" className="qs-btn small ghost" onClick={() => setKModal(null)} aria-label="关闭">
                <X />
              </button>
            </div>
            <div className="qs-modal-body">
              <pre className="qs-modal-content">{entry.content}</pre>
              <div className="qs-mono-dim">
                source={entry.source || "qisha-core"} · id={entry.id} · updated={fmtTime(entry.updated_at || entry.created_at)}
              </div>
            </div>
            <div className="qs-modal-foot">
              {!entry.builtin && (
                <button type="button" className="qs-btn danger small" onClick={() => void deleteKnowledge(entry)}>
                  <Trash2 /> 删除条目
                </button>
              )}
              <button
                type="button"
                className="qs-btn small"
                onClick={() => void copyText(entry.content, "正文已复制")}
              >
                <Copy /> 复制正文
              </button>
              <button type="button" className="qs-btn small primary" onClick={() => setKModal(null)}>
                关闭
              </button>
            </div>
          </div>
        </div>
      );
    }

    if (kModal.kind === "import") {
      return (
        <div className="qs-modal-backdrop" onMouseDown={(e) => e.target === e.currentTarget && setKModal(null)}>
          <div className="qs-modal">
            <div className="qs-modal-head">
              <div>
                <div className="qs-kicker">
                  <span className="line" /> Bulk Import
                </div>
                <h3 className="qs-title" style={{ fontSize: 20 }}>
                  <Upload /> 导入武器知识
                </h3>
                <div className="qs-sub">
                  支持 JSON 数组（单条或批量对象）或 JSONL（每行一条 JSON）。重复条目将自动跳过，单批上限 500 条。
                </div>
              </div>
              <button type="button" className="qs-btn small ghost" onClick={() => setKModal(null)} aria-label="关闭">
                <X />
              </button>
            </div>
            <div className="qs-modal-body">
              <div className="qs-field">
                <label>内容格式</label>
                <select
                  className="qs-select"
                  value={importFormat}
                  onChange={(e) => setImportFormat(e.target.value as "auto" | "json" | "jsonl")}
                >
                  <option value="auto">自动识别</option>
                  <option value="json">JSON 数组 / 对象</option>
                  <option value="jsonl">JSONL（每行一条）</option>
                </select>
              </div>
              <div className="qs-field">
                <label>粘贴 JSON / JSONL</label>
                <textarea
                  className="qs-textarea"
                  rows={12}
                  placeholder={`[{"title":"自定义绕过技巧","category":"注入","tags":["xss","waf"],"content":"正文内容…"}]`}
                  value={importText}
                  onChange={(e) => setImportText(e.target.value)}
                />
                <div className="hint">
                  字段：title（必填）、content（必填）、category（默认“未分类”）、tags（字符串数组）、source（可选）。
                </div>
              </div>
            </div>
            <div className="qs-modal-foot">
              <button type="button" className="qs-btn" onClick={() => setKModal(null)}>
                取消
              </button>
              <button type="button" className="qs-btn primary" onClick={() => void submitImport()} disabled={importBusy}>
                {importBusy ? <Loader2 className="qs-spin" /> : <Upload />} 开始导入
              </button>
            </div>
          </div>
        </div>
      );
    }

    return (
      <div className="qs-modal-backdrop" onMouseDown={(e) => e.target === e.currentTarget && setKModal(null)}>
        <div className="qs-modal">
          <div className="qs-modal-head">
            <div>
              <div className="qs-kicker">
                <span className="line" /> New Dossier
              </div>
              <h3 className="qs-title" style={{ fontSize: 20 }}>
                <Plus /> 新增武器知识
              </h3>
              <div className="qs-sub">写入后将立即可被对话工具 qisha_knowledge 检索。</div>
            </div>
            <button type="button" className="qs-btn small ghost" onClick={() => setKModal(null)} aria-label="关闭">
              <X />
            </button>
          </div>
          <div className="qs-modal-body">
            <div className="qs-form-grid">
              <div className="qs-field">
                <label>
                  标题 <span className="req">*</span>
                </label>
                <input className="qs-input" value={newTitle} onChange={(e) => setNewTitle(e.target.value)} />
              </div>
              <div className="qs-field">
                <label>分类</label>
                <input
                  className="qs-input"
                  value={newCategory}
                  placeholder="注入 / 绕过 / 后利用…"
                  onChange={(e) => setNewCategory(e.target.value)}
                />
              </div>
              <div className="qs-field wide">
                <label>标签（逗号分隔）</label>
                <input
                  className="qs-input mono"
                  value={newTags}
                  placeholder="xss, waf, bypass"
                  onChange={(e) => setNewTags(e.target.value)}
                />
              </div>
              <div className="qs-field wide">
                <label>
                  正文 <span className="req">*</span>
                </label>
                <textarea
                  className="qs-textarea"
                  rows={10}
                  placeholder="方法论、步骤、载荷模板、注意事项…"
                  value={newContent}
                  onChange={(e) => setNewContent(e.target.value)}
                />
              </div>
            </div>
          </div>
          <div className="qs-modal-foot">
            <button type="button" className="qs-btn" onClick={() => setKModal(null)}>
              取消
            </button>
            <button
              type="button"
              className="qs-btn primary"
              onClick={() => void submitManualKnowledge()}
              disabled={importBusy}
            >
              {importBusy ? <Loader2 className="qs-spin" /> : <Plus />} 写入武器库
            </button>
          </div>
        </div>
      </div>
    );
  }

  /* ------------------------- main return ------------------------- */

  const currentTheme = QISHA_THEMES.find((t) => t.key === theme) ?? QISHA_THEMES[0];

  return (
    <div className="qs-root">
      <header className="qs-topbar">
        <div className="qs-sidebar-trigger">
          <SidebarTrigger />
        </div>
        <div className="qs-brand">
          <div className="qs-brand-mark">七</div>
          <div className="qs-brand-name">
            <strong>QISHA</strong>
            <span>Qisha-Platform // Command</span>
          </div>
        </div>
        <nav className="qs-top-tabs" aria-label="Qisha navigation">
          {TABS.map((t) => {
            const Icon = t.icon;
            return (
              <button
                type="button"
                key={t.key}
                className={`qs-tab ${tab === t.key ? "active" : ""}`}
                onClick={() => setTab(t.key)}
                title={t.hint}
              >
                <Icon />
                <span>{t.label}</span>
              </button>
            );
          })}
        </nav>
        <div className="qs-top-right">
          <span className={`qs-chip ${status?.ready ? "lime live" : "magenta"}`}>
            {status?.ready ? "LINK ONLINE" : status ? "LINK READY?" : "LINKING"}
          </span>
          <div className="qs-clock" title={dateText}>
            <Clock style={{ width: 13, height: 13 }} />
            <b>{timeText}</b>
          </div>
          <div className="qs-theme-wrap" ref={themeWrapRef}>
            <button
              type="button"
              className="qs-btn small ghost qs-theme-trigger"
              onClick={() => setThemeOpen((v) => !v)}
              aria-haspopup="menu"
              aria-expanded={themeOpen}
              title="切换界面主题"
            >
              <Palette />
              <span>{currentTheme.name}</span>
              <i className="qs-theme-dot" aria-hidden="true" />
            </button>
            {themeOpen && (
              <div className="qs-theme-menu" role="menu" aria-label="Qisha 主题">
                <div className="qs-theme-menu-head">
                  <span>INTERFACE THEME</span>
                  <b>选择你的终端外观</b>
                </div>
                {QISHA_THEMES.map((item) => (
                  <button
                    type="button"
                    key={item.key}
                    role="menuitemradio"
                    aria-checked={theme === item.key}
                    className={`qs-theme-item ${theme === item.key ? "active" : ""}`}
                    onClick={() => {
                      setTheme(item.key);
                      setThemeOpen(false);
                      notify(`主题已切换为 ${item.name}`);
                    }}
                  >
                    <span
                      className="qs-theme-swatch"
                      style={{ background: item.swatch }}
                      aria-hidden="true"
                    >
                      <i style={{ color: item.dots[0], background: item.dots[0] }} />
                      <i style={{ color: item.dots[1], background: item.dots[1] }} />
                    </span>
                    <span className="qs-theme-info">
                      <b>{item.name}</b>
                      <small>{item.hint}</small>
                    </span>
                    <span className="qs-theme-code">{item.code}</span>
                    {theme === item.key && <Check className="qs-theme-check" />}
                  </button>
                ))}
              </div>
            )}
          </div>
          <button
            type="button"
            className="qs-btn small ghost"
            onClick={() => void loadAll(false)}
            disabled={refreshing}
            title="刷新全部数据"
          >
            <RefreshCw className={refreshing ? "qs-spin" : ""} />
          </button>
          <Link prefetch={false} href="/system/settings" className="qs-btn small ghost" title="系统配置">
            <Server />
          </Link>
        </div>
      </header>

      <main className="qs-shell">
        {loading ? (
          <div className="qs-loading">
            <Loader2 className="qs-spin" style={{ width: 18, height: 18 }} />
            正在接入 Qisha 控制平面 / bootstrapping command grid…
          </div>
        ) : (
          <>
            {apiErrors.length > 0 && (
              <div className="qs-error-banner">
                <AlertTriangle />
                <div>
                  <b>部分数据链路未接通：</b>
                  {apiErrors.join("  ·  ")}
                </div>
              </div>
            )}
            {tab === "overview" && renderOverview()}
            {tab === "arsenal" && renderArsenal()}
            {tab === "assets" && renderAssets()}
            {tab === "evidence" && renderEvidence()}
          </>
        )}
        <footer className="qs-footer">
          <span>QISHA-PLATFORM · COMMAND CENTER · {dateText}</span>
          <span>EVIDENCE FIRST · DIRECT EXECUTION · ROLLBACK READY</span>
        </footer>
      </main>

      {renderKnowledgeModal()}

      {toast && (
        <div className={`qs-toast ${toast.bad ? "bad" : ""}`} key={toast.id}>
          {toast.bad ? <AlertTriangle /> : <CheckCircle2 />}
          <span>{toast.text}</span>
          <button
            type="button"
            className="qs-btn small ghost"
            style={{ height: 20, padding: 0, marginLeft: 4 }}
            onClick={() => setToast(null)}
            aria-label="关闭提示"
          >
            <X style={{ width: 12, height: 12 }} />
          </button>
        </div>
      )}
    </div>
  );
}
