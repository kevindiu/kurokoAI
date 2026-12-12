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
  created_at: string;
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

export interface RoutingConfig {
  chat_provider: string;
  chat_model: string;
  fast_provider: string;
  fast_model: string;
  builder_provider: string;
  builder_model: string;
  embedding_provider: string;
  embedding_model: string;
}

export interface RuntimeSettings {
  providers: ProviderConfig[];
  routing: RoutingConfig;
  context_budget_tokens: number;
  auto_propose_apps: boolean;
  developer_mode: boolean;
  require_mcp_approval: boolean;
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
    | "text_delta"
    | "tool_start"
    | "tool_end"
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
};

export async function streamAGUIChat(
  payload: { topic_id?: string; message: string; file_ids?: string[] },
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
