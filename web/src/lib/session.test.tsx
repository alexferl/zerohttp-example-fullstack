import { render, screen } from "@solidjs/testing-library"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { ApiError, api, setUnauthorizedHandler } from "./api"
import { SessionProvider, useSession } from "./session"

function jsonResponse(body: unknown, init: ResponseInit = {}): Response {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "Content-Type": "application/json" },
    ...init,
  })
}

function Probe() {
  const session = useSession()
  return (
    <>
      <span>{session.user()?.name ?? "signed out"}</span>
      <span>{session.error()}</span>
    </>
  )
}

describe("SessionProvider", () => {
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

  it("clears the user when a request reports a dead session", async () => {
    fetchMock
      // Startup: CSRF bootstrap and /api/me.
      .mockResolvedValueOnce(jsonResponse({ token: "csrf-1" }, { headers: { "X-CSRF-Token": "csrf-1" } }))
      .mockResolvedValueOnce(jsonResponse({ data: { id: "1", name: "Demo User" } }))
      // The request discovers the session is gone and the refresh also fails.
      .mockResolvedValueOnce(jsonResponse({ title: "Unauthorized", status: 401 }, { status: 401 }))
      .mockResolvedValueOnce(jsonResponse({ title: "Unauthorized", status: 401 }, { status: 401 }))

    const view = render(() => (
      <SessionProvider>
        <Probe />
      </SessionProvider>
    ))

    expect(await screen.findByText("Demo User")).toBeTruthy()

    await expect(api.listNotes()).rejects.toBeInstanceOf(ApiError)

    expect(await screen.findByText("signed out")).toBeTruthy()
    view.unmount()
  })

  it("does not report an expiry for a first-time visitor", async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ token: "csrf-1" }, { headers: { "X-CSRF-Token": "csrf-1" } }))
      .mockResolvedValueOnce(jsonResponse({ title: "Unauthorized", status: 401 }, { status: 401 }))
      .mockResolvedValueOnce(jsonResponse({ title: "Unauthorized", status: 401 }, { status: 401 }))

    const view = render(() => (
      <SessionProvider>
        <Probe />
      </SessionProvider>
    ))

    expect(await screen.findByText("signed out")).toBeTruthy()
    expect(screen.queryByText(/session has expired/i)).toBeNull()
    view.unmount()
  })
})
