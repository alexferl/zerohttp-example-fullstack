import { useLocation, useNavigate } from "@solidjs/router"
import { type Component, Show } from "solid-js"

import { useSession } from "../lib/session"

export const Header: Component = () => {
  const location = useLocation()
  const navigate = useNavigate()
  const session = useSession()

  const isActive = (pathname: string) => location.pathname === pathname

  async function handleLogout() {
    try {
      await session.logout()
      navigate("/")
    } catch {
      // Leave the session in place so the user can retry.
    }
  }

  return (
    <header>
      <nav>
        <a href="/" class={isActive("/") ? "active" : ""}>
          Notes
        </a>
        <a href="/about" class={isActive("/about") ? "active" : ""}>
          About
        </a>
      </nav>

      <nav class="account">
        <Show when={!session.loading()}>
          <Show
            when={session.user()}
            fallback={
              <a href="/login" class={isActive("/login") ? "active" : ""}>
                Sign in
              </a>
            }
          >
            {(user) => (
              <>
                <span class="whoami">{user().name}</span>
                <button type="button" class="link" onClick={handleLogout}>
                  Sign out
                </button>
              </>
            )}
          </Show>
        </Show>
      </nav>
    </header>
  )
}
