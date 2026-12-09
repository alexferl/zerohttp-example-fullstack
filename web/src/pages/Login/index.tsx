import { useNavigate } from "@solidjs/router"
import { type Component, createSignal, Show } from "solid-js"

import { ApiError } from "../../lib/api"
import { useSession } from "../../lib/session"

type Mode = "login" | "register"

// The demo account is seeded only when the backend runs in development mode.
// Vite's dev server mirrors that convention for the prefilled form; production
// builds start empty.
const demoMode = import.meta.env.DEV

export const Login: Component = () => {
  const navigate = useNavigate()
  const session = useSession()

  const [mode, setMode] = createSignal<Mode>("login")
  const [name, setName] = createSignal("")
  const [email, setEmail] = createSignal(demoMode ? "demo@example.com" : "")
  const [password, setPassword] = createSignal(demoMode ? "password123" : "")
  const [error, setError] = createSignal("")
  const [fieldErrors, setFieldErrors] = createSignal<Record<string, string[]>>({})
  const [busy, setBusy] = createSignal(false)

  const submitLabel = () => {
    if (busy()) return "One moment…"
    return mode() === "login" ? "Sign in" : "Create account"
  }

  function switchMode(next: Mode) {
    setMode(next)
    setError("")
    setFieldErrors({})
  }

  async function handleSubmit(event: SubmitEvent) {
    event.preventDefault()
    setBusy(true)
    setError("")
    setFieldErrors({})

    try {
      if (mode() === "register") {
        await session.register(name(), email(), password())
      } else {
        await session.login(email(), password())
      }
      navigate("/")
    } catch (err) {
      if (err instanceof ApiError) {
        setFieldErrors(err.fieldErrors)
        setError(err.problem.detail ?? err.problem.title)
      } else {
        setError(err instanceof Error ? err.message : "Something went wrong.")
      }
    } finally {
      setBusy(false)
    }
  }

  return (
    <section class="auth">
      <h1>{mode() === "login" ? "Sign in" : "Create an account"}</h1>

      <div class="tabs" role="tablist">
        <button
          type="button"
          role="tab"
          aria-selected={mode() === "login" ? "true" : "false"}
          class={mode() === "login" ? "active" : ""}
          onClick={() => switchMode("login")}
        >
          Sign in
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={mode() === "register" ? "true" : "false"}
          class={mode() === "register" ? "active" : ""}
          onClick={() => switchMode("register")}
        >
          Register
        </button>
      </div>

      <form onSubmit={handleSubmit}>
        <Show when={mode() === "register"}>
          <label>
            Name
            <input
              type="text"
              value={name()}
              onInput={(event) => setName(event.currentTarget.value)}
              autocomplete="name"
              required
            />
            <FieldErrors messages={fieldErrors().name} />
          </label>
        </Show>

        <label>
          Email
          <input
            type="email"
            value={email()}
            onInput={(event) => setEmail(event.currentTarget.value)}
            autocomplete="email"
            required
          />
          <FieldErrors messages={fieldErrors().email} />
        </label>

        <label>
          Password
          <input
            type="password"
            value={password()}
            onInput={(event) => setPassword(event.currentTarget.value)}
            autocomplete={mode() === "login" ? "current-password" : "new-password"}
            required
            minlength={8}
          />
          <FieldErrors messages={fieldErrors().password} />
        </label>

        <Show when={error()}>
          <p class="error" role="alert">
            {error()}
          </p>
        </Show>

        <button type="submit" disabled={busy()}>
          {submitLabel()}
        </button>
      </form>

      <Show when={demoMode && mode() === "login"}>
        <p class="hint">Demo account: demo@example.com / password123</p>
      </Show>
    </section>
  )
}

function FieldErrors(props: { messages?: string[] }) {
  return (
    <Show when={props.messages?.length}>
      <span class="field-error">{props.messages?.join(", ")}</span>
    </Show>
  )
}
