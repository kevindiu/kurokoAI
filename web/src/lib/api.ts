export interface Topic {
  id: string;
  slug: string;
  title: string;
  icon: string;
  summary: string;
  pinned: boolean;
  archived: boolean;
  app_status: "none" | "building" | "ready" | "error";
  app_version: number;
  app_db_name?: string;
  app_visibility: "private" | "shared";
  share_token?: string;
  message_count: number;
  created_at: string;
  updated_at: string;
}

export interface ToolCall {
  id: string;
  name: string;
  arguments: Record<string, unknown> | string;
}

export interface Message {
  id: string;
  topic_id: string;
  role: "user" | "assistant" | "tool" | "system";
  content: string;
  tool_calls?: ToolCall[];
  tool_call_id?: string;
  meta?: { reasoning?: string };
  created_at: string;
}

export interface TopicMemory {
  id: string;
  topic_id: string;
  kind: string;
  content: string;
  pinned: boolean;
  created_at: string;
}

export interface GlobalMemory {
  id?: string;
  category: "preference" | "profile" | "workflow" | "constraint" | string;
  content: string;
  pinned: boolean;
  created_at?: string;
  updated_at?: string;
}

export interface Skill {
  id?: string;
  slug: string;
  name: string;
  description: string;
  icon: string;
  prompt_template: string;
  system_prompt: string;
  allowed_tools?: string[];
  enabled: boolean;
  created_at?: string;
  updated_at?: string;
}

export interface AppVersion {
  id: string;
  topic_id: string;
  version: number;
  changelog: string;
  build_log: string;
  status: string;
  has_db_backup?: boolean;
  created_at: string;
}

export interface TopicFile {
  id: string;
  topic_id: string;
  filename: string;
  mime_type: string;
  size_bytes: number;
  summary: string;
  created_at: string;
}

export interface ColumnSchema {
  name: string;
  data_type: string;
  nullable: boolean;
}

export interface TableSchema {
  schema: string;
  table: string;
  columns: ColumnSchema[];
  row_count: number;
}

export interface TopicDetail {
  topic: Topic;
  messages: Message[];
  versions: AppVersion[];
  files: TopicFile[];
  tables: TableSchema[] | null;
  has_preview?: boolean;
}

export interface ProviderConfig {
  id: string;
  name: string;
  kind: "openai" | "anthropic" | "gemini" | "openai_compat";
  api_key: string;
  base_url: string;
  default_model: string;
  enabled: boolean;
}

export interface FallbackRoute {
  provider: string;
  model: string;
}

export interface RoutingConfig {
  chat_provider: string;
  chat_model: string;
  fast_provider: string;
  fast_model: string;
  builder_provider: string;
  builder_model: string;
  embedding_provider: string;
  embedding_model: string;
  fallbacks?: FallbackRoute[];
  retry_attempts?: number;
  enable_prompt_cache?: boolean;
}

export interface HarnessParams {
  max_tool_steps: number;
  max_sub_agents?: number;
  sub_agent_max_steps?: number;
  compaction_trigger_ratio: number;
  compaction_keep_recent_msgs: number;
  history_fetch_limit: number;
  memory_inject_limit: number;
  tool_output_offload_bytes: number;
  chat_temperature?: number | null;
  chat_max_tokens: number;
  custom_system_prompt: string;
  mcp_deferred_threshold: number;
  hitl_approval_timeout_sec: number;
  max_inline_attachments: number;
  max_attachment_mb: number;
}

export interface TopicParams {
  candidate_topic_limit: number;
  drift_detection_enabled: boolean;
  drift_min_messages: number;
  drift_confidence_threshold: number;
  classifier_temperature: number;
}

export interface BuilderParams {
  max_build_attempts: number;
  builder_max_tokens: number;
  builder_temperature?: number | null;
  compile_timeout_sec: number;
  smoke_test_timeout_sec: number;
  offline_build: boolean;
  ast_security_scan: boolean;
  forbidden_imports: string[];
  pre_upgrade_db_snapshot: boolean;
  custom_builder_instructions: string;
}

export interface RuntimeParams {
  app_idle_timeout_min: number;
  app_mem_limit: string;
  app_pg_max_conns: number;
  max_blob_mb: number;
  circuit_breaker_threshold: number;
  circuit_breaker_window_sec: number;
  ai_rpc_rate_limit_per_min: number;
  notify_rate_limit_per_min: number;
  cron_job_timeout_sec: number;
  sql_query_timeout_sec: number;
  sql_max_rows: number;
}

export interface RuntimeSettings {
  providers: ProviderConfig[];
  routing: RoutingConfig;
  context_budget_tokens: number;
  auto_propose_apps: boolean;
  developer_mode: boolean;
  require_mcp_approval: boolean;
  harness: HarnessParams;
  topic: TopicParams;
  builder: BuilderParams;
  runtime: RuntimeParams;
}

export interface ApprovalRequest {
  approval_id: string;
  tool_name: string;
  arguments: string;
  reason: string;
}

export interface DriftSuggestion {
  message_id: string;
  suggested_title: string;
  suggested_slug: string;
  suggested_icon: string;
  summary: string;
  reason: string;
}

export interface TopicJob {
  id: string;
  topic_id: string;
  name: string;
  cron_expr: string;
  action_type: "agent_prompt" | "app_webhook";
  payload: string;
  notify_on?: "none" | "error" | "always";
  enabled: boolean;
  last_run_at?: string;
  next_run_at?: string;
  last_status: string;
  created_at: string;
}

export interface TopicJobRun {
  id: string;
  job_id: string;
  status: string;
  output: string;
  duration_ms: number;
  started_at: string;
  finished_at?: string;
}

export interface GitCommit {
  hash: string;
  short_hash: string;
  tag?: string;
  message: string;
  date: string;
}

export interface ProcessStats {
  running: boolean;
  pid?: number;
  uptime_seconds: number;
  rss_kb: number;
  mem_limit?: string;
  cold_starts: number;
  crash_count?: number;
  circuit_open?: boolean;
  last_used?: string;
}

export interface NotificationChannel {
  id?: string;
  name: string;
  kind: "telegram" | "discord" | "slack" | "ntfy" | "webhook";
  config: Record<string, string>;
  enabled: boolean;
  created_at?: string;
}

export interface AuditLog {
  id: string;
  topic_id?: string;
  actor: string;
  action: string;
  target: string;
  detail: string;
  ip: string;
  created_at: string;
}

export interface FleetAppItem {
  topic: Topic;
  runtime: ProcessStats;
  has_preview: boolean;
  db_size_bytes: number;
  blob_count: number;
  enabled_jobs: number;
  webhook_triggers: number;
}

export interface FleetResponse {
  summary: {
    total_topics: number;
    running_apps: number;
    total_ram_kb: number;
    total_db_bytes: number;
    total_enabled_jobs: number;
    total_webhooks: number;
    est_cost_30d_usd: number;
    tokens_30d: number;
  };
  apps: FleetAppItem[];
}

export interface BlobMeta {
  id: string;
  filename: string;
  mime_type: string;
  size_bytes: number;
  url: string;
  created_at: string;
}

export interface TopicSubscription {
  id: string;
  source_topic_id: string;
  source_topic_slug: string;
  event_type: string;
  target_topic_id: string;
  target_topic_slug: string;
  target_action: "app_webhook" | "agent_prompt";
  target_payload: string;
  enabled: boolean;
  delivery_count: number;
  created_at: string;
}

export interface TopicEvent {
  id: string;
  source_topic_id: string;
  event_type: string;
  payload: unknown;
  delivered_count: number;
  created_at: string;
}

export interface TopicSecret {
  id: string;
  key: string;
  value: string;
  updated_at: string;
}

export interface TopicWebhook {
  id: string;
  name: string;
  token: string;
  action_type: "agent_prompt" | "app_webhook";
  target_path: string;
  enabled: boolean;
  trigger_count: number;
  last_triggered_at?: string;
}

export interface UsageSummary {
  total_prompt_tokens: number;
  total_completion_tokens: number;
  total_est_cost_usd: number;
  total_calls: number;
  by_model: {
    provider: string;
    model: string;
    calls: number;
    prompt_tokens: number;
    completion_tokens: number;
    est_cost_usd: number;
  }[];
  by_topic: {
    topic_id: string;
    topic_title: string;
    calls: number;
    prompt_tokens: number;
    completion_tokens: number;
    est_cost_usd: number;
  }[];
}

export interface MCPServer {
  id?: string;
  name: string;
  transport: "stdio" | "http";
  command_or_url: string;
  args: string[];
  env: Record<string, string>;
  enabled: boolean;
}

export interface AppProposal {
  title: string;
  reason: string;
  features?: string[];
  spec: string;
}

export interface AGUIEvent {
  type:
    | "topic_routed"
    | "topic_drift"
    | "status"
    | "reasoning_delta"
    | "text_delta"
    | "tool_start"
    | "tool_end"
    | "subagent_start"
    | "subagent_end"
    | "approval_required"
    | "app_proposal"
    | "app_build_progress"
    | "app_ready"
    | "done"
    | "error";
  payload: Record<string, unknown>;
}

async function reqJSON<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    ...init,
    headers: {
      "Content-Type": "application/json",
      "X-Kuroko-Client": "shell",
      ...(init?.headers || {}),
    },
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error((data as { error?: string }).error || `Request failed (${res.status})`);
  }
  return data as T;
}

export const api = {
  authStatus: () =>
    reqJSON<{ password_enabled: boolean; authenticated: boolean }>("/api/auth/status"),
  login: (password: string) =>
    reqJSON<{ authenticated: boolean }>("/api/auth/login", {
      method: "POST",
      body: JSON.stringify({ password }),
    }),
  logout: () => reqJSON("/api/auth/logout", { method: "POST" }),

  listTopics: (includeArchived = false) =>
    reqJSON<{ topics: Topic[] }>(`/api/topics${includeArchived ? "?archived=true" : ""}`),
  getTopic: (id: string) => reqJSON<TopicDetail>(`/api/topics/${id}`),
  updateTopic: (id: string, patch: Partial<Topic>) =>
    reqJSON<{ topic: Topic }>(`/api/topics/${id}`, {
      method: "PATCH",
      body: JSON.stringify(patch),
    }),
  deleteTopic: (id: string) => reqJSON(`/api/topics/${id}`, { method: "DELETE" }),
  mergeTopic: (targetId: string, sourceTopicId: string) =>
    reqJSON<{ merged: boolean }>(`/api/topics/${targetId}/merge`, {
      method: "POST",
      body: JSON.stringify({ source_topic_id: sourceTopicId }),
    }),
  splitTopic: (
    sourceTopicId: string,
    payload: {
      from_message_id: string;
      title: string;
      slug: string;
      icon: string;
      summary: string;
    }
  ) =>
    reqJSON<{ topic: Topic }>(`/api/topics/${sourceTopicId}/split`, {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  approveTool: (approvalId: string, approved: boolean) =>
    reqJSON<{ resolved: boolean }>("/api/ag-ui/approve", {
      method: "POST",
      body: JSON.stringify({ approval_id: approvalId, approved }),
    }),

  uploadFile: async (topicId: string, file: File) => {
    const fd = new FormData();
    fd.append("file", file);
    const res = await fetch(`/api/topics/${topicId}/files`, {
      method: "POST",
      headers: { "X-Kuroko-Client": "shell" },
      body: fd,
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || "Upload failed");
    return data as { file: TopicFile };
  },

  buildTopicApp: (topicId: string, spec: string, changelog?: string) =>
    reqJSON<{ topic: Topic; result: { version: number; url: string } }>(
      `/api/topics/${topicId}/app/build`,
      {
        method: "POST",
        body: JSON.stringify({ spec, changelog }),
      }
    ),
  rollbackTopicApp: (topicId: string, version: number, restoreDB = false) =>
    reqJSON<{ topic: Topic }>(`/api/topics/${topicId}/app/rollback`, {
      method: "POST",
      body: JSON.stringify({ version, restore_db: restoreDB }),
    }),
  getAppSource: (topicId: string) =>
    reqJSON<{ source: string; version: number }>(`/api/topics/${topicId}/app/source`),

  getSettings: () => reqJSON<{ settings: RuntimeSettings }>("/api/settings"),
  saveSettings: (settings: RuntimeSettings) =>
    reqJSON<{ settings: RuntimeSettings }>("/api/settings", {
      method: "PUT",
      body: JSON.stringify(settings),
    }),
  resetSettingsDefaults: () =>
    reqJSON<{ settings: RuntimeSettings }>("/api/settings/reset-defaults", {
      method: "POST",
    }),
  testProvider: (provider: ProviderConfig, model?: string) =>
    reqJSON<{ ok: boolean; error?: string }>("/api/settings/test-provider", {
      method: "POST",
      body: JSON.stringify({ provider, model }),
    }),

  listMCP: () =>
    reqJSON<{ servers: MCPServer[]; tools: { name: string; description: string }[] }>("/api/mcp"),
  saveMCP: (server: MCPServer) =>
    reqJSON<{ server: MCPServer }>("/api/mcp", {
      method: "POST",
      body: JSON.stringify(server),
    }),
  deleteMCP: (id: string) => reqJSON(`/api/mcp/${id}`, { method: "DELETE" }),

  // Per-Topic Cron Jobs
  listJobs: (topicId: string) =>
    reqJSON<{ jobs: TopicJob[] }>(`/api/topics/${topicId}/jobs`),
  createJob: (
    topicId: string,
    payload: {
      name: string;
      cron_expr: string;
      action_type: "agent_prompt" | "app_webhook";
      payload: string;
      notify_on?: "none" | "error" | "always";
    }
  ) =>
    reqJSON<{ job: TopicJob }>(`/api/topics/${topicId}/jobs`, {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  updateJob: (topicId: string, jobId: string, patch: Partial<TopicJob>) =>
    reqJSON<{ job: TopicJob }>(`/api/topics/${topicId}/jobs/${jobId}`, {
      method: "PATCH",
      body: JSON.stringify(patch),
    }),
  deleteJob: (topicId: string, jobId: string) =>
    reqJSON(`/api/topics/${topicId}/jobs/${jobId}`, { method: "DELETE" }),
  runJobNow: (topicId: string, jobId: string) =>
    reqJSON<{ run: TopicJobRun; error?: string }>(
      `/api/topics/${topicId}/jobs/${jobId}/run`,
      { method: "POST" }
    ),
  listJobRuns: (topicId: string, jobId: string) =>
    reqJSON<{ runs: TopicJobRun[] }>(`/api/topics/${topicId}/jobs/${jobId}/runs`),

  // Embedded Git
  gitLog: (topicId: string) =>
    reqJSON<{ commits: GitCommit[] }>(`/api/topics/${topicId}/git/log`),
  gitDiff: (topicId: string, fromRef: string, toRef: string) =>
    reqJSON<{ diff: string }>(
      `/api/topics/${topicId}/git/diff?from=${encodeURIComponent(fromRef)}&to=${encodeURIComponent(toRef)}`
    ),

  // Runtime Telemetry & Controls
  runtimeStatus: (topicId: string) =>
    reqJSON<{ status: ProcessStats }>(`/api/topics/${topicId}/runtime/status`),
  runtimeRestart: (topicId: string) =>
    reqJSON<{ status: ProcessStats }>(`/api/topics/${topicId}/runtime/restart`, {
      method: "POST",
    }),
  runtimeSleep: (topicId: string) =>
    reqJSON<{ status: ProcessStats }>(`/api/topics/${topicId}/runtime/sleep`, {
      method: "POST",
    }),

  // Secrets Vault
  listSecrets: (topicId: string) =>
    reqJSON<{ secrets: TopicSecret[] }>(`/api/topics/${topicId}/secrets`),
  upsertSecret: (topicId: string, key: string, value: string) =>
    reqJSON<{ secrets: TopicSecret[] }>(`/api/topics/${topicId}/secrets`, {
      method: "POST",
      body: JSON.stringify({ key, value }),
    }),
  deleteSecret: (topicId: string, key: string) =>
    reqJSON(`/api/topics/${topicId}/secrets/${encodeURIComponent(key)}`, {
      method: "DELETE",
    }),

  // Inbound Webhooks
  listWebhooks: (topicId: string) =>
    reqJSON<{ webhooks: TopicWebhook[] }>(`/api/topics/${topicId}/webhooks`),
  createWebhook: (
    topicId: string,
    payload: { name: string; action_type: "agent_prompt" | "app_webhook"; target_path: string }
  ) =>
    reqJSON<{ webhook: TopicWebhook }>(`/api/topics/${topicId}/webhooks`, {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  deleteWebhook: (topicId: string, hookId: string) =>
    reqJSON(`/api/topics/${topicId}/webhooks/${hookId}`, { method: "DELETE" }),

  // SQL Playground
  runTopicSQL: (topicId: string, sql: string, allowWrite: boolean) =>
    reqJSON<{ columns: string[]; rows: unknown[][]; rows_affected: number }>(
      `/api/topics/${topicId}/db/query`,
      { method: "POST", body: JSON.stringify({ sql, allow_write: allowWrite }) }
    ),

  // Usage Ledger
  getUsage: (days = 30, topicId?: string) =>
    reqJSON<{ usage: UsageSummary; days: number }>(
      `/api/usage?days=${days}${topicId ? `&topic_id=${topicId}` : ""}`
    ),

  // Outbound Notification Channels & Security Audit Log
  listNotifications: () =>
    reqJSON<{ channels: NotificationChannel[] }>("/api/notifications"),
  saveNotification: (channel: NotificationChannel) =>
    reqJSON<{ channels: NotificationChannel[] }>("/api/notifications", {
      method: "POST",
      body: JSON.stringify(channel),
    }),
  deleteNotification: (id: string) =>
    reqJSON(`/api/notifications/${id}`, { method: "DELETE" }),
  testNotification: (channel: NotificationChannel) =>
    reqJSON<{ ok: boolean; error?: string }>("/api/notifications/test", {
      method: "POST",
      body: JSON.stringify(channel),
    }),
  listAuditLogs: (limit = 100) =>
    reqJSON<{ logs: AuditLog[] }>(`/api/audit?limit=${limit}`),

  // Fleet Control Plane
  getFleet: () => reqJSON<FleetResponse>("/api/fleet"),
  sleepAllFleet: () => reqJSON<{ slept: number }>("/api/fleet/sleep-all", { method: "POST" }),

  // Per-Topic Blob Storage
  listBlobs: (topicId: string) =>
    reqJSON<{ blobs: BlobMeta[] }>(`/api/topics/${topicId}/blobs`),
  deleteBlob: (topicId: string, blobId: string) =>
    reqJSON(`/api/topics/${topicId}/blobs/${encodeURIComponent(blobId)}`, {
      method: "DELETE",
    }),

  // Code IDE & Preview Deployments
  saveAndBuildSource: (topicId: string, source: string, changelog: string, preview: boolean) =>
    reqJSON<{ topic: Topic; has_preview: boolean; result: { url: string; version: number } }>(
      `/api/topics/${topicId}/app/source`,
      { method: "POST", body: JSON.stringify({ source, changelog, preview }) }
    ),
  promotePreview: (topicId: string, changelog?: string) =>
    reqJSON<{ topic: Topic; has_preview: boolean }>(
      `/api/topics/${topicId}/app/preview/promote`,
      { method: "POST", body: JSON.stringify({ changelog: changelog || "" }) }
    ),
  discardPreview: (topicId: string) =>
    reqJSON<{ discarded: boolean }>(`/api/topics/${topicId}/app/preview`, {
      method: "DELETE",
    }),

  // Cross-Topic Event Bus
  listSubscriptions: (topicId: string) =>
    reqJSON<{ subscriptions: TopicSubscription[] }>(`/api/topics/${topicId}/subscriptions`),
  createSubscription: (
    topicId: string,
    payload: {
      event_type: string;
      target_topic_id: string;
      target_action: "app_webhook" | "agent_prompt";
      target_payload: string;
    }
  ) =>
    reqJSON<{ subscriptions: TopicSubscription[] }>(`/api/topics/${topicId}/subscriptions`, {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  deleteSubscription: (topicId: string, subId: string) =>
    reqJSON(`/api/topics/${topicId}/subscriptions/${subId}`, { method: "DELETE" }),
  listEvents: (topicId: string) =>
    reqJSON<{ events: TopicEvent[] }>(`/api/topics/${topicId}/events`),
  publishEvent: (topicId: string, eventType: string, payload: unknown) =>
    reqJSON<{ delivered: number }>(`/api/topics/${topicId}/events/publish`, {
      method: "POST",
      body: JSON.stringify({ event_type: eventType, payload }),
    }),

  // Reusable Slash Commands & Skills
  listSkills: (enabledOnly = false) =>
    reqJSON<{ skills: Skill[] }>(`/api/skills${enabledOnly ? "?enabled=true" : ""}`),
  saveSkill: (skill: Skill) =>
    reqJSON<{ skill: Skill; skills: Skill[] }>("/api/skills", {
      method: "POST",
      body: JSON.stringify(skill),
    }),
  deleteSkill: (id: string) => reqJSON(`/api/skills/${id}`, { method: "DELETE" }),

  // Two-Tier Memory System (Global Profile + Per-Topic Inspector)
  listGlobalMemories: () => reqJSON<{ memories: GlobalMemory[] }>("/api/memories/global"),
  saveGlobalMemory: (mem: GlobalMemory) =>
    reqJSON<{ memory: GlobalMemory; memories: GlobalMemory[] }>("/api/memories/global", {
      method: "POST",
      body: JSON.stringify(mem),
    }),
  deleteGlobalMemory: (id: string) =>
    reqJSON(`/api/memories/global/${id}`, { method: "DELETE" }),

  listTopicMemories: (topicId: string) =>
    reqJSON<{ memories: TopicMemory[] }>(`/api/topics/${topicId}/memories`),
  createTopicMemory: (
    topicId: string,
    payload: { kind: string; content: string; pinned?: boolean }
  ) =>
    reqJSON<{ memory: TopicMemory; memories: TopicMemory[] }>(
      `/api/topics/${topicId}/memories`,
      { method: "POST", body: JSON.stringify(payload) }
    ),
  updateTopicMemory: (
    topicId: string,
    memId: string,
    patch: { content?: string; kind?: string; pinned?: boolean }
  ) =>
    reqJSON<{ memory: TopicMemory }>(`/api/topics/${topicId}/memories/${memId}`, {
      method: "PATCH",
      body: JSON.stringify(patch),
    }),
  deleteTopicMemory: (topicId: string, memId: string) =>
    reqJSON(`/api/topics/${topicId}/memories/${memId}`, { method: "DELETE" }),
};

export async function streamAGUIChat(
  payload: {
    topic_id?: string;
    message: string;
    file_ids?: string[];
    skill_slug?: string;
    regenerate?: boolean;
    edit_message_id?: string;
  },
  onEvent: (ev: AGUIEvent) => void,
  signal?: AbortSignal
): Promise<void> {
  const res = await fetch("/api/ag-ui/chat", {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-Kuroko-Client": "shell",
    },
    body: JSON.stringify(payload),
    signal,
  });

  if (!res.ok || !res.body) {
    const err = await res.json().catch(() => ({ error: `HTTP ${res.status}` }));
    throw new Error(err.error || "Chat stream failed");
  }

  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";

  while (true) {
    const { done, value } = await reader.read();
    if (done) break;
    buffer += decoder.decode(value, { stream: true });

    let sepIdx: number;
    while ((sepIdx = buffer.indexOf("\n\n")) !== -1) {
      const frame = buffer.slice(0, sepIdx);
      buffer = buffer.slice(sepIdx + 2);
      for (const line of frame.split("\n")) {
        if (line.startsWith("data:")) {
          const jsonStr = line.slice(5).trim();
          if (!jsonStr) continue;
          try {
            const parsed = JSON.parse(jsonStr) as AGUIEvent;
            onEvent(parsed);
          } catch {
            // ignore partial/malformed frame
          }
        }
      }
    }
  }
}
