export type AppView = "projects" | "inflight" | "board" | "issues" | "settings";
export type SettingsSection = "general" | "execution" | "review" | "workflow" | "agents" | "hooks" | "doctor";

export type OptionScope = "global" | "project";
export type OptionFieldType = "enum" | "bool" | "string" | "int";
export type OptionFieldSource = "policy" | "global" | "project" | "inherited";
export type OptionSectionId = "interface" | "execution" | "review" | "review_stages" | "workflow";

export interface ValidationIssue {
  field?: string;
  message: string;
  detail?: string;
}

export interface OptionChoice {
  value: string;
  label: string;
}

export interface OptionFieldTarget {
  tier?: string;
  scale?: string;
  role?: string;
  agent?: string;
}

export interface OptionField {
  id: string;
  section: string;
  type: OptionFieldType;
  value: string | boolean | number;
  choices?: OptionChoice[];
  allow_custom?: boolean;
  source: OptionFieldSource;
  policy_backed: boolean;
  overridden: boolean;
  target?: OptionFieldTarget;
}

export interface OptionSection {
  id: string;
  has_overrides: boolean;
  fields: OptionField[];
}

export interface OptionPolicyMeta {
  bound: boolean;
  backed: boolean;
  revision: number;
  epoch?: string;
  updated_by?: string;
  updated_at?: string;
}

export interface OptionFilesMeta {
  global: string;
  project?: string;
  project_exists?: boolean;
}

export interface OptionWarning {
  level: string;
  text: string;
}

export interface OptionIgnored {
  path: string;
  kind: string;
}

export interface OptionsCatalog {
  scope: OptionScope;
  project?: string;
  policy_backed: boolean;
  policy_revision: number;
  policy: OptionPolicyMeta;
  files: OptionFilesMeta;
  sections: OptionSection[];
  warnings: OptionWarning[];
  ignored: OptionIgnored[];
}

export interface OptionChange {
  id: string;
  value: string | boolean | number;
}

export interface OptionsWriteRequest {
  scope: OptionScope;
  project?: string;
  expected_policy_revision?: number;
  changes: OptionChange[];
}

export interface OptionsWriteResponse extends OptionsCatalog {
  saved_files: string[];
  policy_written: boolean;
}

export interface OptionsResetRequest {
  project: string;
  section?: string;
}

export type FlowScale = "large" | "small";

export interface FlowExecution {
  tier: string;
  agent: string;
  model?: string;
  effort?: string;
}

export interface FlowStageNode {
  role: string;
  mode: string;
  agent: string;
  model?: string;
  effort?: string;
}

export interface FlowStage {
  name: string;
  nodes: FlowStageNode[];
}

export interface FlowLoop {
  condition: string;
  fix: string;
}

export interface FlowStep {
  kind: string;
  stage?: string;
  role?: string;
  mode?: string;
  agent?: string;
  model?: string;
  effort?: string;
  loop?: FlowLoop;
}

export interface FlowChart {
  scale: string;
  executions: FlowExecution[];
  stages: FlowStage[];
  steps: FlowStep[];
}

export interface FlowResponse {
  charts: FlowChart[];
}

export interface DoctorRunResponse {
  run_id: string;
}

export interface DoctorLine {
  seq: number;
  level: string;
  section: string;
  text: string;
}

export interface DoctorSummary {
  lines: number;
  ok: number;
  warnings: number;
  errors: number;
  actions: number;
  truncated: boolean;
  conclusion: string;
}

export interface DoctorDone {
  healthy: boolean;
  canceled: boolean;
  summary: DoctorSummary;
}

export type AgentSource = "embedded" | "global" | "global-overrides-embedded";

export interface AgentSummary {
  name: string;
  display_name?: string;
  source: AgentSource;
  builtin: boolean;
  overridden: boolean;
  path: string;
  executable?: string;
  session_mode?: string;
  supports_review: boolean;
  supports_effort: boolean;
  has_rules: boolean;
}

export interface InvalidAgentFile {
  name: string;
  path: string;
  error: string;
}

export interface AgentsListResponse {
  user_dir: string;
  agents: AgentSummary[];
  invalid: InvalidAgentFile[];
}

export interface AgentDetailResponse {
  name: string;
  source: AgentSource;
  builtin: boolean;
  overridden: boolean;
  path: string;
  raw: string;
  definition: Record<string, unknown>;
}

export interface AgentPutResponse extends AgentDetailResponse {
  created: boolean;
}

export interface AgentDeleteResponse {
  name: string;
  deleted: boolean;
  restored_builtin: boolean;
}

export interface AgentCheckStep {
  name: string;
  status: string;
  detail: string;
}

export interface AgentCheckPreview {
  start?: string[];
  resume?: string[];
  env?: Record<string, string>;
  session_settings?: string;
  review_args?: string[];
  review_env?: Record<string, string>;
  review_prompt_files?: Record<string, string>;
}

export interface AgentCheckResponse {
  agent: string;
  passed: boolean;
  error?: string;
  steps: AgentCheckStep[];
  preview?: AgentCheckPreview;
}

export type HookScope = "worker" | "server";
export type HookScopeFilter = "all" | "worker" | "server";

export interface HookCounts {
  pending: number;
  running: number;
  retry_wait: number;
  succeeded: number;
  dead: number;
}

export interface HookSummary {
  scope: HookScope;
  name: string;
  file: string;
  display_name?: string;
  mode: string;
  enabled: boolean;
  active: boolean;
  events: string[];
  projects: string[];
  counts: HookCounts;
  last_seq: number;
  lag: number;
  reset_count: number;
}

export interface HookServerScopeInfo {
  available: boolean;
  reason?: string;
  online: boolean;
}

export interface HookWorkerServiceInfo {
  checked: boolean;
  installed: boolean;
}

export interface HookHint {
  code: string;
  message: string;
}

export interface HooksListResponse {
  hooks: HookSummary[];
  server_scope_available: boolean;
  server_scope: HookServerScopeInfo;
  worker_service?: HookWorkerServiceInfo;
  hints: HookHint[];
  warnings: string[];
  directories?: Record<string, string>;
}

export interface HookCursor {
  server_key: string;
  epoch: string;
  last_seq: number;
  reset_count: number;
}

export interface HookDetailResponse extends HookSummary {
  valid: boolean;
  definition: Record<string, unknown>;
  env_references?: Record<string, string[]>;
  cursors?: HookCursor[];
  warnings: string[];
}

export interface HookPutResponse {
  scope: HookScope;
  name: string;
  created: boolean;
  hook: HookDetailResponse;
  reload: string;
  reload_error?: string;
}

export interface HookDeleteResponse {
  scope: HookScope;
  name: string;
  deleted: boolean;
  reload: string;
  reload_error?: string;
}

export interface HookTestWebhookPreview {
  method: string;
  url: string;
  headers: Record<string, string>;
  signed: boolean;
  payload_length: number;
}

export interface HookTestExecPreview {
  command: string;
  args: string[];
  cwd?: string;
  stdin?: string;
  custom_env?: Record<string, string>;
  injected_env?: Record<string, string>;
}

export interface HookTestResponse {
  dry_run: boolean;
  scope: HookScope;
  hook: string;
  mode: string;
  matched: boolean;
  reason: string;
  event: Record<string, unknown>;
  webhook?: HookTestWebhookPreview;
  exec?: HookTestExecPreview;
  problems: string[];
}

export interface HookDelivery {
  scope: HookScope;
  id: number;
  server_key: string;
  hook_name: string;
  event_id: string;
  seq: number;
  event_type: string;
  project_id: string;
  status: string;
  dead: boolean;
  attempts: number;
  max_attempts: number;
  last_status_code: number;
  last_error: string;
  created_at: string;
  updated_at: string;
}

export interface HookDeliveriesResponse {
  deliveries: HookDelivery[];
  server_scope_available: boolean;
  warnings: string[];
}

export interface HookRetryRequest {
  scope: HookScope;
  delivery_id?: number;
  hook_name?: string;
  all_dlq?: boolean;
}

export interface HookRetryResponse {
  scope: HookScope;
  online: boolean;
  requeued: number;
  delivery_ids: number[];
}

export interface HookReloadResponse {
  scope: HookScope;
  online: boolean;
  loaded: number;
  failed: number;
  hooks: {
    name: string;
    display_name?: string;
    mode: string;
    enabled: boolean;
    active: boolean;
  }[];
  warnings: string[];
}
