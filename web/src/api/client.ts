import type * as api from "./api.gen";
import type * as model from "./model.gen";

/** An answer from /api that was not a success, or no answer at all (status 0). */
export class ApiError extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
  }
}

function isErrorBody(v: unknown): v is api.ErrorResponse {
  return typeof v === "object" && v !== null && typeof (v as { error?: unknown }).error === "string";
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json" };
  if (init.body !== undefined) headers["Content-Type"] = "application/json";
  let res: Response;
  try {
    res = await fetch(path, { ...init, headers });
  } catch {
    throw new ApiError(0, "Omnidelta did not answer. Check your connection and try again.");
  }
  const text = await res.text();
  let body: unknown;
  try {
    body = text ? JSON.parse(text) : undefined;
  } catch {
    throw new ApiError(res.status, `The server sent an unreadable answer (HTTP ${res.status}).`);
  }
  if (!res.ok) {
    throw new ApiError(res.status, isErrorBody(body) ? body.error : `The request failed with HTTP ${res.status}.`);
  }
  // The shapes are generated from the Go structs that produce these answers.
  return body as T;
}

const post = (body?: unknown): RequestInit => ({ method: "POST", body: body === undefined ? undefined : JSON.stringify(body) });
const patch = (body: unknown): RequestInit => ({ method: "PATCH", body: JSON.stringify(body) });

export const client = {
  meta: () => request<api.Meta>("/api/meta"),
  workspaces: () => request<api.WorkspaceSummary[]>("/api/workspaces"),
  createWorkspace: (body: api.CreateWorkspaceRequest) => request<model.Workspace>("/api/workspaces", post(body)),
  board: (workspaceId: number) => request<api.Board>(`/api/workspaces/${workspaceId}/board`),
  moveCard: (cardId: number, body: api.MoveCardRequest) => request<model.Card>(`/api/cards/${cardId}/move`, post(body)),
  fixCard: (cardId: number) => request<model.Card>(`/api/cards/${cardId}/fix`, post()),
  attention: () => request<api.AttentionCard[]>("/api/attention"),
  githubApp: () => request<api.GitHubApp>("/api/settings/github-app"),
  connections: () => request<api.Connections>("/api/settings/connections"),
  checkConnections: () => request<api.Connections>("/api/settings/connections/check", post()),
  stack: (workspaceId: number) => request<api.Stack>(`/api/workspaces/${workspaceId}/stack`),
  mapStack: (workspaceId: number) => request<model.Workspace>(`/api/workspaces/${workspaceId}/map`, post()),
  addItem: (workspaceId: number, body: api.AddItemRequest) =>
    request<model.StackItem>(`/api/workspaces/${workspaceId}/stack/items`, post(body)),
  setItemState: (itemId: number, body: api.ItemStateRequest) => request<model.StackItem>(`/api/items/${itemId}`, patch(body)),
  setSourceStatus: (itemId: number, body: api.SourceStatusRequest) =>
    request<model.StackItem>(`/api/items/${itemId}/source`, patch(body)),
  confirmStack: (workspaceId: number) => request<api.Stack>(`/api/workspaces/${workspaceId}/stack/confirm`, post()),
  refreshSources: (workspaceId: number) => request<model.Workspace>(`/api/workspaces/${workspaceId}/sources/refresh`, post()),
  apps: (refresh = false) => request<api.Apps>(`/api/apps${refresh ? "?refresh=1" : ""}`),
  app: (owner: string, repo: string) => request<api.App>(appPath(owner, repo)),
  changeApp: (owner: string, repo: string, body: api.AppChange) => request<api.App>(appPath(owner, repo), patch(body)),
  deployApp: (owner: string, repo: string) => request<api.App>(`${appPath(owner, repo)}/deploy`, post()),
  launchApp: (owner: string, repo: string) => request<api.App>(`${appPath(owner, repo)}/launch`, post()),
  updates: (closed = false) => request<api.Updates>(`/api/updates${closed ? "?closed=1" : ""}`),
  activity: () => request<model.Activity[]>("/api/activity"),
  agent: () => request<api.Agent>("/api/agent"),
  agentSettings: () => request<model.AgentSettings>("/api/settings/agent"),
  setAgentSettings: (body: model.AgentSettings) =>
    request<model.AgentSettings>("/api/settings/agent", { method: "PUT", body: JSON.stringify(body) }),
  checkNow: () => request<api.TickResponse>("/api/tick?force=1", post()),
  flyApps: () => request<api.FlyApp[]>("/api/fly/apps"),
  fly: () => request<api.FlyStatus>("/api/settings/fly"),
  setFly: (body: api.FlySettings) => request<api.FlyStatus>("/api/settings/fly", { method: "PUT", body: JSON.stringify(body) }),
  // The public page: its data as this install makes it, or as its own Sprite serves it.
  live: (path: "/api/live" | "/live.json") => request<api.Live>(path),
  liveSettings: () => request<api.LiveStatus>("/api/settings/live"),
  setLiveSettings: (body: api.LiveSettings) => request<api.LiveStatus>("/api/settings/live", { method: "PUT", body: JSON.stringify(body) }),
  setLivePublic: (isPublic: boolean) => request<api.LiveStatus>("/api/settings/live/public", post({ public: isPublic })),
};

function appPath(owner: string, repo: string): string {
  return `/api/apps/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}`;
}
