/**
 * Typed client for the zerohttp API.
 *
 * Three things every caller gets for free:
 * - credentials: cookies are HttpOnly, so every request asks the browser to
 *   attach them.
 * - CSRF: the token lives in a cookie JavaScript cannot read. The server
 *   echoes it in an X-CSRF-Token response header, which this client stores and
 *   sends back on mutating requests. The server rotates the token after each
 *   validated request, so the stored value is replaced with every response.
 * - session recovery: a 401 is retried once after POST /api/auth/refresh, so
 *   an expired 15-minute access token does not interrupt the user. Refreshes
 *   are serialized across tabs with the Web Locks API; a tab that waited for
 *   another tab's refresh skips its own because cookies are shared.
 */

/** A user as returned by the API. */
export interface User {
  id: string
  name: string
  email: string
  createdAt: string
}

/** A note owned by the signed-in user. */
export interface Note {
  id: string
  title: string
  content: string
  createdAt: string
  updatedAt: string
}

/** The RFC 9457 Problem Details body returned for errors. */
export interface ProblemDetails {
  type?: string
  title: string
  status: number
  detail?: string
  errors?: Record<string, string[]>
}

/** An error response from the API. */
export class ApiError extends Error {
  readonly status: number
  readonly problem: ProblemDetails

  constructor(status: number, problem: ProblemDetails) {
    super(problem.detail ?? problem.title)
    this.name = "ApiError"
    this.status = status
    this.problem = problem
  }

  /** Field-level validation messages, when present. */
  get fieldErrors(): Record<string, string[]> {
    return this.problem.errors ?? {}
  }
}

let csrfToken = ""
let refreshing: Promise<void> | null = null
let unauthorizedHandler: (() => void) | null = null

/** Returns the most recently seen CSRF token. */
export function getCSRFToken(): string {
  return csrfToken
}

/**
 * Registers a callback for a session that could not be recovered: a 401 whose
 * refresh attempt failed. Pass null to unregister. The provider uses this to
 * clear the signed-in user so the UI does not keep showing a dead session.
 */
export function setUnauthorizedHandler(handler: (() => void) | null): void {
  unauthorizedHandler = handler
}

interface RetryState {
  csrfAttempts?: number
  auth?: boolean
}

const MAX_CSRF_RETRIES = 2
const REFRESH_GRACE_MS = 10_000
const REFRESH_LOCK = "zerohttp-example-fullstack:refresh"
const REFRESH_MARKER = "zerohttp-example-fullstack:last-refresh"

function isSafeMethod(method: string): boolean {
  return method === "GET" || method === "HEAD"
}

function isAuthPath(path: string): boolean {
  return path.startsWith("/api/auth/")
}

async function problemFrom(res: Response): Promise<ProblemDetails> {
  const text = await res.text()
  if (text) {
    try {
      return JSON.parse(text) as ProblemDetails
    } catch {
      // A proxy or load balancer may answer with HTML; fall through.
    }
  }
  return { title: res.statusText || "Request failed", status: res.status }
}

async function fetchCSRFToken(): Promise<void> {
  const res = await fetch("/api/csrf", {
    headers: { Accept: "application/json" },
    credentials: "same-origin",
  })
  const header = res.headers.get("X-CSRF-Token")
  if (header) csrfToken = header
  if (!res.ok) return

  try {
    const body = (await res.json()) as { token?: string }
    if (body.token) csrfToken = body.token
  } catch {
    // The header above is enough; the body is only a convenience.
  }
}

function lastRefreshAt(): number {
  try {
    return Number(localStorage.getItem(REFRESH_MARKER) ?? "0") || 0
  } catch {
    return 0
  }
}

function markRefreshed(at: number): void {
  try {
    localStorage.setItem(REFRESH_MARKER, String(at))
  } catch {
    // Storage can be unavailable (private mode); the lock still serializes tabs.
  }
}

/**
 * Runs fn under an exclusive browser-wide lock when Web Locks is available.
 * The fallback is a normal call, which keeps older browsers working.
 */
async function withRefreshLock<T>(fn: () => Promise<T>): Promise<T> {
  if (typeof navigator === "undefined" || !navigator.locks) return fn()
  return navigator.locks.request(REFRESH_LOCK, { mode: "exclusive" }, fn) as Promise<T>
}

/**
 * Refreshes the session, sharing one in-flight request between callers in this
 * tab and serializing refreshes across tabs. The refresh endpoint is
 * CSRF-protected, so a token is fetched if none is known. The new token pair is
 * delivered as Set-Cookie headers.
 *
 * A tab that waited for another tab's refresh skips the network call: cookies
 * are shared by the browser, so retrying the original request already uses the
 * new access token.
 */
function refreshSession(): Promise<void> {
  if (!refreshing) {
    const attemptStartedAt = Date.now()
    refreshing = withRefreshLock(async () => {
      if (lastRefreshAt() > attemptStartedAt) return
      if (!csrfToken) await fetchCSRFToken()

      const res = await fetch("/api/auth/refresh", {
        method: "POST",
        headers: csrfHeaders(),
        credentials: "same-origin",
      })
      const token = res.headers.get("X-CSRF-Token")
      if (token) csrfToken = token

      if (!res.ok) {
        throw new ApiError(res.status, await problemFrom(res))
      }
      markRefreshed(Date.now())
    }).finally(() => {
      refreshing = null
    })
  }
  return refreshing
}

function csrfHeaders(): Record<string, string> {
  return csrfToken ? { "X-CSRF-Token": csrfToken } : {}
}

function buildHeaders(method: string, body: unknown): Record<string, string> {
  const headers: Record<string, string> = { Accept: "application/json" }
  if (body !== undefined) headers["Content-Type"] = "application/json"
  if (csrfToken && !isSafeMethod(method)) headers["X-CSRF-Token"] = csrfToken
  return headers
}

/**
 * Attempts to recover an expired access token. Returns true when the caller
 * should retry, including when another tab refreshed concurrently and the
 * shared cookies are already new. Returns false when the session is gone or
 * the refresh failed for a reason that should not end the session.
 */
async function recoverSession(): Promise<boolean> {
  try {
    await refreshSession()
    return true
  } catch (refreshErr) {
    // Only an authentication rejection means the session is gone. A 403 is a
    // CSRF race and a 5xx is a server problem; signing out for those would be
    // wrong.
    if (refreshErr instanceof ApiError && refreshErr.status === 401) {
      // Another tab may have refreshed concurrently (no Web Locks, or a race
      // before the lock was acquired): the refresh token this request used was
      // already consumed, but the shared cookies are new. Retry with them
      // instead of signing out.
      if (Date.now() - lastRefreshAt() < REFRESH_GRACE_MS) {
        return true
      }
      unauthorizedHandler?.()
    }
    return false
  }
}

/**
 * Handles a non-2xx response, retrying at most once for a rotated CSRF token
 * or an expired access token, and otherwise throwing the ApiError.
 */
async function handleFailure<T>(
  res: Response,
  method: string,
  path: string,
  body: unknown,
  state: RetryState,
): Promise<T> {
  const problem = await problemFrom(res)
  const err = new ApiError(res.status, problem)

  // The server rotates the CSRF token on every validated request. If two
  // requests overlapped, the loser retries with the newest token. A second
  // retry covers another rotation landing between the refetch and the retry.
  const csrfAttempts = state.csrfAttempts ?? 0
  if (res.status === 403 && csrfAttempts < MAX_CSRF_RETRIES && /csrf/i.test(problem.detail ?? problem.title)) {
    await fetchCSRFToken()
    return request<T>(method, path, body, { ...state, csrfAttempts: csrfAttempts + 1 })
  }

  // An expired access token is recovered transparently. Auth endpoints are
  // excluded so bad credentials are reported to the caller instead. If the
  // refresh itself fails, the session is gone: notify the provider and throw
  // the original 401. A 401 after a successful refresh means the session is
  // still unusable, so notify as well.
  if (res.status === 401 && !isAuthPath(path)) {
    if (state.auth) {
      unauthorizedHandler?.()
      throw err
    }
    if (!(await recoverSession())) throw err
    return request<T>(method, path, body, { ...state, auth: true })
  }

  throw err
}

function parseBody<T>(text: string, status: number): T {
  try {
    return JSON.parse(text) as T
  } catch {
    throw new ApiError(status, {
      title: "Unexpected response",
      status,
      detail: "The server returned a response that is not valid JSON.",
    })
  }
}

async function request<T>(method: string, path: string, body?: unknown, state: RetryState = {}): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: buildHeaders(method, body),
    credentials: "same-origin",
    body: body === undefined ? undefined : JSON.stringify(body),
  })

  const nextToken = res.headers.get("X-CSRF-Token")
  if (nextToken) csrfToken = nextToken

  if (!res.ok) return handleFailure<T>(res, method, path, body, state)
  if (res.status === 204) return undefined as T

  const text = await res.text()
  if (!text) return undefined as T
  return parseBody<T>(text, res.status)
}

/** The API surface used by the app. */
export const api = {
  /** Loads the CSRF token. Call once before the first mutating request. */
  csrf(): Promise<void> {
    return fetchCSRFToken()
  },

  register(input: { name: string; email: string; password: string }): Promise<{ data: User }> {
    return request("POST", "/api/auth/register", input)
  },

  login(input: { email: string; password: string }): Promise<{ data: User }> {
    return request("POST", "/api/auth/login", input)
  },

  logout(): Promise<void> {
    return request("POST", "/api/auth/logout")
  },

  me(): Promise<{ data: User }> {
    return request("GET", "/api/me")
  },

  listNotes(query = ""): Promise<{ notes: Note[] }> {
    const qs = query ? `?q=${encodeURIComponent(query)}` : ""
    return request("GET", `/api/notes${qs}`)
  },

  createNote(input: { title: string; content: string }): Promise<{ data: Note }> {
    return request("POST", "/api/notes", input)
  },

  updateNote(id: string, input: { title?: string; content?: string }): Promise<{ data: Note }> {
    return request("PATCH", `/api/notes/${encodeURIComponent(id)}`, input)
  },

  deleteNote(id: string): Promise<void> {
    return request("DELETE", `/api/notes/${encodeURIComponent(id)}`)
  },
}
