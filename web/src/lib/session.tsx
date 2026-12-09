import { createContext, createSignal, onCleanup, type ParentComponent, useContext } from "solid-js"

import { ApiError, api, setUnauthorizedHandler, type User } from "./api"

interface Session {
  /** The signed-in user, or null when signed out. */
  user: () => User | null
  /** True until the initial /api/me check settles. */
  loading: () => boolean
  /** A non-fatal error, e.g. the API being unreachable or the session expiring. */
  error: () => string
  login: (email: string, password: string) => Promise<void>
  register: (name: string, email: string, password: string) => Promise<void>
  logout: () => Promise<void>
}

const SessionContext = createContext<Session | null>(null)

/**
 * SessionProvider loads the current user once at startup. Because the auth
 * cookies are HttpOnly, JavaScript cannot tell whether it is signed in; it
 * asks the API instead.
 */
export const SessionProvider: ParentComponent = (props) => {
  const [user, setUser] = createSignal<User | null>(null)
  const [loading, setLoading] = createSignal(true)
  const [error, setError] = createSignal("")

  // A request can discover that the session is gone (refresh failed). Clear
  // the user so the header and pages stop acting signed in. Ignore failures
  // during the initial check: a first-time visitor is simply signed out, not
  // expired.
  let initialized = false
  setUnauthorizedHandler(() => {
    if (!initialized) return
    setUser(null)
    setError("Your session has expired. Please sign in again.")
  })
  onCleanup(() => setUnauthorizedHandler(null))

  api
    .csrf()
    .then(() => api.me())
    .then((res) => setUser(res.data))
    .catch((err) => {
      // 401 is the expected signed-out state. Anything else (the API being
      // down, for example) is worth surfacing to the user.
      if (err instanceof ApiError && err.status === 401) return
      setError(err instanceof Error ? err.message : "Could not reach the API.")
    })
    .finally(() => {
      initialized = true
      setLoading(false)
    })

  const session: Session = {
    user,
    loading,
    error,
    async login(email, password) {
      const res = await api.login({ email, password })
      setError("")
      setUser(res.data)
    },
    async register(name, email, password) {
      const res = await api.register({ name, email, password })
      setError("")
      setUser(res.data)
    },
    async logout() {
      await api.logout()
      setUser(null)
      setError("")
      // Re-arm the CSRF token for the next sign-in.
      await api.csrf()
    },
  }

  // In Solid 2 the context object is the provider component itself.
  return <SessionContext value={session}>{props.children}</SessionContext>
}

/** Returns the session. Must be called under a SessionProvider. */
export function useSession(): Session {
  const session = useContext(SessionContext)
  if (!session) throw new Error("useSession must be used within a SessionProvider")
  return session
}
