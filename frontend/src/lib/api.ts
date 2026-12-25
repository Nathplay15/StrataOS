// Thin fetch wrapper around the StrataOS REST API.
import { lang, tr } from "./i18n";

export class ApiError extends Error {
  status: number;
  data: Record<string, unknown>;
  /** The raw technical text behind a plain message (a command's output), shown on demand. */
  detail?: string;
  constructor(status: number, message: string, data: Record<string, unknown> = {}) {
    super(message);
    this.status = status;
    this.data = data;
    if (typeof data.detail === "string" && data.detail) this.detail = data.detail;
  }
}

/** The technical detail of an error from the API, if it has one. */
export function errorDetail(e: unknown): string | undefined {
  return e instanceof ApiError ? e.detail : undefined;
}

// Bearer token for the kiosk page (/hdmi#token): set once from the URL
// fragment, sent on every API call.
let bearer: string | null = null;
export function setBearerToken(t: string | null) { bearer = t; }

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  // The server writes its errors, reasons and job titles in this language.
  const headers: Record<string, string> = { "X-Strata": "1", "Accept-Language": lang };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (bearer) headers.Authorization = `Bearer ${bearer}`;
  const res = await fetch(path, {
    method,
    credentials: "same-origin",
    headers,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  const text = await res.text();
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = text;
    }
  }
  if (!res.ok) {
    const msg = (data && typeof data === "object" && "error" in data ? String((data as { error: string }).error) : res.statusText) || tr("Error");
    if (res.status === 401 && !path.startsWith("/api/login") && !path.startsWith("/api/me") && !path.startsWith("/api/s/")) {
      window.dispatchEvent(new Event("strata:unauthorized"));
    }
    // The password must be changed first (expired, or asked by an
    // administrator while signed in): the interface shows that page.
    if (res.status === 403 && data && typeof data === "object" && "passwordChange" in data) {
      window.dispatchEvent(new CustomEvent("strata:password-change", { detail: (data as { passwordChange: string }).passwordChange }));
    }
    throw new ApiError(res.status, msg, data && typeof data === "object" ? (data as Record<string, unknown>) : {});
  }
  return data as T;
}

/** A streamed answer (Server-Sent Events): the response, body unread. */
async function stream(path: string, body: unknown, signal?: AbortSignal): Promise<Response> {
  const headers: Record<string, string> = { "X-Strata": "1", "Accept-Language": lang, "Content-Type": "application/json" };
  if (bearer) headers.Authorization = `Bearer ${bearer}`;
  const res = await fetch(path, { method: "POST", credentials: "same-origin", headers, body: JSON.stringify(body), signal });
  return streamOK(res);
}

/** Throws the API error of a streamed answer that did not start. */
export async function streamOK(res: Response): Promise<Response> {
  if (res.ok && res.body) return res;
  const data = await res.json().catch(() => null);
  throw new ApiError(res.status, data && typeof data === "object" && "error" in data ? String(data.error) : res.statusText || tr("Error"));
}

export const api = {
  stream,
  get: <T>(p: string) => request<T>("GET", p),
  post: <T>(p: string, b: unknown = {}) => {
    // Signing out also drops the offline copy of the interface (the server
    // sends Clear-Site-Data too; not every browser applies it).
    if (p === "/api/logout" && typeof caches !== "undefined") void caches.keys().then((ks) => Promise.all(ks.map((k) => caches.delete(k)))).catch(() => {});
    return request<T>("POST", p, b);
  },
  put: <T>(p: string, b: unknown = {}) => request<T>("PUT", p, b),
  del: <T>(p: string, b?: unknown) => request<T>("DELETE", p, b),
};

export function wsURL(path: string) {
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  return `${proto}//${location.host}${path}`;
}

export const q = (params: Record<string, string | number | boolean | undefined>) => {
  const u = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) if (v !== undefined && v !== "") u.set(k, String(v));
  const s = u.toString();
  return s ? `?${s}` : "";
};
