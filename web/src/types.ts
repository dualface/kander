export const BOARD_STATES = ["backlog", "todo", "working", "handed_off", "review", "done"] as const;
export const ARCHIVE_STATES = ["archived", "trash"] as const;

export type Language = "cn" | "tw" | "en" | "ja" | "ko";
export type ThemeChoice = "light" | "dark" | "auto";
export type ConnectionState = "connecting" | "live" | "reconnecting";
export type ActionName = "start" | "talk" | "focus" | "pick" | "backlog" | "archive" | "trash";

export interface ProjectMeta {
  name: string;
  id: string;
  root: string;
}

export interface ProjectEntry {
  id: string;
  name: string;
  is_local_cwd: boolean;
}

export interface Meta {
  active_project: ProjectMeta;
  projects?: ProjectEntry[];
  server_url: string;
  language: string;
  supported_languages: string[];
  csrf_token: string;
  theme_default: string;
  i18n: Record<string, string>;
  capabilities: Record<string, boolean>;
}

export interface ClaimInfo {
  status: string;
  client_id: string;
  host: string;
  owner: string;
  generation: number;
  expires_at?: string;
}

export interface AgentStatus {
  class: string;
  status: string;
  runtime_state: string;
  reason: string;
  observed_at?: string;
  valid: boolean;
}

export interface TaskFlow {
  summary?: string;
  report_command?: string;
  role: string;
  members?: string[];
  previous?: string;
  next?: string;
  tail?: string;
  authorization?: string;
  status?: string;
  host?: string;
  start?: { state: string; attempt: number; order_id?: string; reason?: string };
  outcome?: string;
  finish?: string;
  reason?: string;
  action: string;
}

export interface Card {
  flow?: TaskFlow;
  handoff_report?: string;
  task_id: string;
  title: string;
  state: string;
  revision: number;
  kind?: string;
  type?: string;
  difficulty?: string;
  risk?: string;
  scale?: string;
  owner?: string;
  submitter?: string;
  assignee?: string;
  request?: boolean;
  decision_mode?: string;
  created_at?: string;
  started_at?: string;
  completed_at?: string;
  time?: string;
  result?: string;
  execution_label?: string;
  claim?: ClaimInfo;
  agent_status?: AgentStatus;
  local?: boolean;
}

export interface BoardResponse {
  project: string;
  cursor: string;
  observed_at?: string;
  warnings?: string[];
  query?: string;
  include_archived: boolean;
  trash_count: number;
  archived_count: number;
  tasks: Card[];
}

export interface OverviewCounts {
  backlog: number;
  todo: number;
  working: number;
  review: number;
}

export interface OverviewProject {
  id: string;
  name: string;
  is_local_cwd: boolean;
  counts?: OverviewCounts;
  inflight?: Card[];
  error?: string;
}

export interface OverviewResponse {
  cursor?: string;
  observed_at?: string;
  projects: OverviewProject[];
}

export interface DocumentRef {
  path: string;
  label: string;
}

export interface TaskSection {
  key: string;
  title: string;
  html: string;
}

export interface AcceptanceProgress {
  done: number;
  total: number;
}

export interface PrerequisiteRef {
  task_id: string;
  title: string;
  state: string;
  satisfied: boolean;
}

export type DecisionRecord = Record<string, unknown>;

export interface TaskDetail extends Card {
  text: string;
  sections: TaskSection[];
  acceptance: AcceptanceProgress;
  prerequisites: PrerequisiteRef[];
  documents: DocumentRef[];
  decisions: DecisionRecord[];
  available_actions: string[];
  start_problem?: string;
  talk_prompt?: string;
  warnings?: string[];
}

export interface DocumentResponse {
  path: string;
  text: string;
  html?: string;
  sha256?: string;
  revision?: number;
}

export interface EventRecord {
  seq: number;
  kind?: string;
  type: string;
  task_id?: string;
  state?: string;
  revision?: number;
  at?: string;
  actor?: string;
  data?: Record<string, unknown>;
}

export interface EventsFrame {
  cursor?: string;
  events: EventRecord[];
  has_more?: boolean;
}

export interface HistoryResponse {
  epoch?: string;
  pruned_through_seq?: number;
  head_seq?: number;
  has_more: boolean;
  next_before_seq?: number;
  events: EventRecord[];
}

export interface StartOption {
  value: string;
  label: string;
}

export interface StartOptionsResponse {
  agents: StartOption[];
  launchers: StartOption[];
}

export interface StartPreview {
  plan?: string;
  digest?: string;
  task_id: string;
  state: string;
  size?: string;
  tier?: string;
  agent: string;
  launcher: string;
  container_supported: boolean;
  startable: boolean;
  warnings?: string[];
}

export interface StartRequest {
  confirm?: string;
  agent?: string;
  launcher?: string;
  expected_revision: number;
}

export interface StartResult {
  authorization?: string;
  task_id: string;
  agent: string;
  launcher: string;
  address?: string;
  superseded?: boolean;
  warnings?: string[];
}

export interface MoveRequest {
  action: "pick" | "backlog" | "archive" | "trash";
  expected_revision: number;
  result?: string;
  reason?: string;
  decision?: string;
  duplicate_of?: string;
}

export interface MoveResult {
  task_id: string;
  state: string;
  revision: number;
}

export interface FocusResult {
  message?: string;
}

export interface ChatPreview {
  agent: string;
  launcher: string;
  container_supported: boolean;
}

export interface ChatResult {
  agent: string;
  launcher: string;
  address?: string;
  warnings?: string[];
}
