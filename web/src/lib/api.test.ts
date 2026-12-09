import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { ApiError, api, getCSRFToken, setUnauthorizedHandler } from "./api"

function jsonResponse(body: unknown, init: ResponseInit = {}): Response {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "Content-Type": "application/json" },
    ...init,
  })
}

describe("api client", () => {
  const fetchMock = vi.fn()

  beforeEach(() => {
    vi.stubGlobal("fetch", fetchMock)
  })

  afterEach(() => {
    fetchMock.mockReset()
    setUnauthorizedHandler(null)
    localStorage.clear()
    vi.unstubAllGlobals()
  })

  it("stores the CSRF token returned by the bootstrap endpoint", async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse({ token: "csrf-1" }, { headers: { "Content-Type": "application/json", "X-CSRF-Token": "csrf-1" } }),
    )

    await api.csrf()

    expect(getCSRFToken()).toBe("csrf-1")
  })

  it("sends the CSRF token on mutating requests", async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({}, { headers: { "X-CSRF-Token": "csrf-2" } }))
      .mockResolvedValueOnce(jsonResponse({ data: { id: "1" } }))

    await api.csrf()
    await api.createNote({ title: "Hello", content: "" })

    const [, init] = fetchMock.mock.calls[1]
    expect(init.method).toBe("POST")
    expect(init.headers["X-CSRF-Token"]).toBe("csrf-2")
    expect(init.credentials).toBe("same-origin")
  })

  it("does not send a CSRF token on reads", async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({}, { headers: { "X-CSRF-Token": "csrf-3" } }))
      .mockResolvedValueOnce(jsonResponse({ notes: [] }))

    await api.csrf()
    await api.listNotes()

    const [, init] = fetchMock.mock.calls[1]
    expect(init.headers["X-CSRF-Token"]).toBeUndefined()
  })

  it("turns a problem details body into an ApiError", async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse(
        {
          title: "Unprocessable Entity",
          status: 422,
          detail: "Validation failed",
          errors: { title: ["required"] },
        },
        { status: 422 },
      ),
    )

    const err = await api.createNote({ title: "", content: "" }).catch((e) => e)

    expect(err).toBeInstanceOf(ApiError)
    expect(err.status).toBe(422)
    expect(err.fieldErrors).toEqual({ title: ["required"] })
  })

  it("resolves to undefined on 204 responses", async () => {
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }))

    await expect(api.deleteNote("1")).resolves.toBeUndefined()
  })

  it("refreshes the session and retries once after a 401", async () => {
    fetchMock
      .mockResolvedValueOnce(
        jsonResponse(
          { title: "Unauthorized", status: 401 },
          { status: 401, headers: { "Content-Type": "application/json", "X-CSRF-Token": "csrf-401" } },
        ),
      )
      .mockResolvedValueOnce(jsonResponse({}, { headers: { "X-CSRF-Token": "csrf-refreshed" } }))
      .mockResolvedValueOnce(jsonResponse({ notes: [] }))

    const result = await api.listNotes()

    expect(result.notes).toEqual([])
    const [refreshURL, refreshInit] = fetchMock.mock.calls[1]
    expect(refreshURL).toBe("/api/auth/refresh")
    expect(refreshInit.method).toBe("POST")
    expect(refreshInit.headers["X-CSRF-Token"]).toBe("csrf-401")

    // The original request was retried after the refresh.
    const [retryURL] = fetchMock.mock.calls[2]
    expect(retryURL).toBe("/api/notes")
  })

  it("refetches the CSRF token and retries once on a CSRF 403", async () => {
    fetchMock
      .mockResolvedValueOnce(
        jsonResponse({ title: "Forbidden", status: 403, detail: "CSRF token is missing or invalid" }, { status: 403 }),
      )
      .mockResolvedValueOnce(jsonResponse({ token: "csrf-fresh" }, { headers: { "X-CSRF-Token": "csrf-fresh" } }))
      .mockResolvedValueOnce(jsonResponse({ data: { id: "1" } }))

    const result = await api.createNote({ title: "Hello", content: "" })

    expect(result.data.id).toBe("1")
    const [csrfURL] = fetchMock.mock.calls[1]
    expect(csrfURL).toBe("/api/csrf")
    const [, retryInit] = fetchMock.mock.calls[2]
    expect(retryInit.headers["X-CSRF-Token"]).toBe("csrf-fresh")
  })

  it("does not try to refresh after a failed login", async () => {
    const unauthorized = vi.fn()
    setUnauthorizedHandler(unauthorized)

    fetchMock.mockResolvedValueOnce(
      jsonResponse({ title: "Unauthorized", status: 401, detail: "Invalid email or password." }, { status: 401 }),
    )

    const err = await api.login({ email: "demo@example.com", password: "wrong" }).catch((e) => e)

    expect(err).toBeInstanceOf(ApiError)
    expect(err.status).toBe(401)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(unauthorized).not.toHaveBeenCalled()
  })

  it("notifies the session when a refresh cannot recover a 401", async () => {
    const unauthorized = vi.fn()
    setUnauthorizedHandler(unauthorized)

    fetchMock
      .mockResolvedValueOnce(jsonResponse({ token: "csrf-session" }, { headers: { "X-CSRF-Token": "csrf-session" } }))
      .mockResolvedValueOnce(jsonResponse({ title: "Unauthorized", status: 401 }, { status: 401 }))
      .mockResolvedValueOnce(jsonResponse({ title: "Unauthorized", status: 401 }, { status: 401 }))

    await api.csrf()
    const err = await api.listNotes().catch((e) => e)

    expect(err).toBeInstanceOf(ApiError)
    expect(err.status).toBe(401)
    expect(unauthorized).toHaveBeenCalledOnce()
  })

  it("does not sign out when refresh fails with a CSRF 403", async () => {
    const unauthorized = vi.fn()
    setUnauthorizedHandler(unauthorized)

    fetchMock
      .mockResolvedValueOnce(jsonResponse({ token: "csrf-session" }, { headers: { "X-CSRF-Token": "csrf-session" } }))
      .mockResolvedValueOnce(jsonResponse({ title: "Unauthorized", status: 401 }, { status: 401 }))
      .mockResolvedValueOnce(
        jsonResponse({ title: "Forbidden", status: 403, detail: "CSRF token is missing or invalid" }, { status: 403 }),
      )

    await api.csrf()
    const err = await api.listNotes().catch((e) => e)

    expect(err).toBeInstanceOf(ApiError)
    expect(err.status).toBe(401)
    expect(unauthorized).not.toHaveBeenCalled()
  })

  it("retries instead of signing out when another tab refreshed concurrently", async () => {
    const unauthorized = vi.fn()
    setUnauthorizedHandler(unauthorized)

    fetchMock
      .mockResolvedValueOnce(jsonResponse({ token: "csrf-grace" }, { headers: { "X-CSRF-Token": "csrf-grace" } }))
      .mockResolvedValueOnce(jsonResponse({ title: "Unauthorized", status: 401 }, { status: 401 }))
      .mockImplementationOnce(async () => {
        // Another tab finished a refresh while this request was in flight, so
        // this refresh presented an already-consumed token.
        localStorage.setItem("zerohttp-example-fullstack:last-refresh", String(Date.now()))
        return jsonResponse({ title: "Unauthorized", status: 401 }, { status: 401 })
      })
      .mockResolvedValueOnce(jsonResponse({ notes: [] }))

    await api.csrf()
    const result = await api.listNotes()

    expect(result.notes).toEqual([])
    expect(unauthorized).not.toHaveBeenCalled()
    expect(fetchMock.mock.calls.filter(([url]) => url === "/api/notes")).toHaveLength(2)
  })

  it("skips its own refresh when another tab already refreshed", async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ token: "csrf-tab" }, { headers: { "X-CSRF-Token": "csrf-tab" } }))
    await api.csrf()

    // Simulate another tab completing a refresh while this request waited for
    // the lock. Cookies are shared, so the retry can use the new access token.
    localStorage.setItem("zerohttp-example-fullstack:last-refresh", String(Date.now() + 60_000))

    fetchMock
      .mockResolvedValueOnce(jsonResponse({ title: "Unauthorized", status: 401 }, { status: 401 }))
      .mockResolvedValueOnce(jsonResponse({ notes: [] }))

    const result = await api.listNotes()

    expect(result.notes).toEqual([])
    expect(fetchMock.mock.calls.some(([url]) => url === "/api/auth/refresh")).toBe(false)
  })

  it("notifies when a retried request still gets a 401", async () => {
    const unauthorized = vi.fn()
    setUnauthorizedHandler(unauthorized)

    fetchMock
      .mockResolvedValueOnce(jsonResponse({ token: "csrf-x" }, { headers: { "X-CSRF-Token": "csrf-x" } }))
      .mockResolvedValueOnce(jsonResponse({ title: "Unauthorized", status: 401 }, { status: 401 }))
      .mockResolvedValueOnce(jsonResponse({}, { headers: { "X-CSRF-Token": "csrf-y" } }))
      .mockResolvedValueOnce(jsonResponse({ title: "Unauthorized", status: 401 }, { status: 401 }))

    await api.csrf()
    const err = await api.listNotes().catch((e) => e)

    expect(err).toBeInstanceOf(ApiError)
    expect(err.status).toBe(401)
    expect(unauthorized).toHaveBeenCalledOnce()
  })

  it("retries twice when CSRF rotation keeps racing", async () => {
    fetchMock
      .mockResolvedValueOnce(
        jsonResponse({ title: "Forbidden", status: 403, detail: "CSRF token is missing or invalid" }, { status: 403 }),
      )
      .mockResolvedValueOnce(jsonResponse({ token: "csrf-a" }, { headers: { "X-CSRF-Token": "csrf-a" } }))
      .mockResolvedValueOnce(
        jsonResponse({ title: "Forbidden", status: 403, detail: "CSRF token is missing or invalid" }, { status: 403 }),
      )
      .mockResolvedValueOnce(jsonResponse({ token: "csrf-b" }, { headers: { "X-CSRF-Token": "csrf-b" } }))
      .mockResolvedValueOnce(jsonResponse({ data: { id: "1" } }))

    const result = await api.createNote({ title: "Hello", content: "" })

    expect(result.data.id).toBe("1")
    const csrfCalls = fetchMock.mock.calls.filter(([url]) => url === "/api/csrf")
    expect(csrfCalls).toHaveLength(2)
    const lastCall = fetchMock.mock.calls[fetchMock.mock.calls.length - 1]
    expect(lastCall[1].headers["X-CSRF-Token"]).toBe("csrf-b")
  })

  it("turns a non-JSON success body into an ApiError", async () => {
    fetchMock.mockResolvedValueOnce(
      new Response("<html>captive portal</html>", {
        status: 200,
        headers: { "Content-Type": "text/html" },
      }),
    )

    const err = await api.listNotes().catch((e) => e)

    expect(err).toBeInstanceOf(ApiError)
    expect(err.status).toBe(200)
    expect(err.problem.title).toBe("Unexpected response")
  })
})
