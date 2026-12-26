export type IssueStateFilter = "open" | "closed" | "all";
export type IssueActionName = "import" | "takeover" | "refine" | "result";

export interface IssueRepository {
  host: string;
  owner: string;
  name: string;
  url: string;
  private: boolean;
}

export interface IssueBoundCard {
  task_id: string;
  state: string;
  work_done: number;
  work_total: number;
  work_excluded: number;
  work_ready: boolean;
  result_pending: boolean;
}

export interface IssueListItem {
  number: number;
  title: string;
  state: string;
  url: string;
  labels: string[];
  updated_at: string;
  bound_card?: IssueBoundCard | null;
}

export interface IssuesListResponse {
  repository: IssueRepository;
  state: IssueStateFilter;
  query: string;
  labels: string[];
  more: boolean;
  issues: IssueListItem[];
  warnings?: string[];
}

export interface IssueComment {
  author: string;
  body: string;
  html: string;
  created_at: string;
  url: string;
}

export interface IssueDetailResponse {
  repository: IssueRepository;
  number: number;
  title: string;
  state: string;
  author: string;
  url: string;
  labels: string[];
  assignees: string[];
  body: string;
  html: string;
  created_at: string;
  updated_at: string;
  fetched_at: string;
  from_cache: boolean;
  comments_loaded: boolean;
  comments: IssueComment[];
  bound_card?: IssueBoundCard | null;
  available_actions: IssueActionName[];
  warnings?: string[];
}

export interface IssueImportRequest {
  type?: string;
  large?: boolean;
  comments?: boolean;
  language?: string;
  difficulty?: string;
  risk?: string;
  scale?: string;
}

export interface IssueImportResponse {
  task_id: string;
  state: string;
  path: string;
  existing: boolean;
  source_key: string;
  source_url: string;
  comments_loaded: boolean;
}

export interface IssueActionRequest {
  agent?: string;
  launcher?: string;
  operation_id?: string;
}

export interface IssueActionResponse {
  number: number;
  task_id: string;
  agent: string;
  launcher: string;
  address: string;
  warnings?: string[];
}
