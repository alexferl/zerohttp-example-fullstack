import { type Component, createEffect, createSignal, For, onCleanup, Show } from "solid-js"

import { ApiError, api, type Note } from "../../lib/api"
import { useSession } from "../../lib/session"

export const Home: Component = () => {
  const session = useSession()

  const [notes, setNotes] = createSignal<Note[]>([])
  const [query, setQuery] = createSignal("")
  const [loading, setLoading] = createSignal(false)
  const [error, setError] = createSignal("")

  const [title, setTitle] = createSignal("")
  const [content, setContent] = createSignal("")
  const [saving, setSaving] = createSignal(false)

  const [editingID, setEditingID] = createSignal<string | null>(null)
  const [draftTitle, setDraftTitle] = createSignal("")
  const [draftContent, setDraftContent] = createSignal("")

  // requestSeq invalidates stale responses: a slow, older search must not
  // overwrite the results for a newer query.
  let requestSeq = 0

  async function refresh(search = query()) {
    if (!session.user()) {
      requestSeq++
      setNotes([])
      return
    }
    const seq = ++requestSeq
    setLoading(true)
    setError("")
    try {
      const res = await api.listNotes(search)
      if (seq !== requestSeq) return
      setNotes(res.notes)
    } catch (err) {
      if (seq !== requestSeq) return
      setError(messageOf(err))
    } finally {
      if (seq === requestSeq) setLoading(false)
    }
  }

  // Reload when the user signs in or out.
  createEffect(session.user, (user) => {
    if (user) {
      void refresh()
    } else {
      requestSeq++
      setNotes([])
    }
  })

  // Debounced search.
  let searchTimer: ReturnType<typeof setTimeout> | undefined
  createEffect(query, (q) => {
    if (q === "" && notes().length === 0) return
    if (searchTimer) clearTimeout(searchTimer)
    searchTimer = setTimeout(() => void refresh(q), 250)
  })
  onCleanup(() => {
    if (searchTimer) clearTimeout(searchTimer)
  })

  async function handleCreate(event: SubmitEvent) {
    event.preventDefault()
    if (!title().trim()) return

    setSaving(true)
    setError("")
    try {
      await api.createNote({ title: title().trim(), content: content() })
      setTitle("")
      setContent("")
      await refresh()
    } catch (err) {
      setError(messageOf(err))
    } finally {
      setSaving(false)
    }
  }

  function startEdit(note: Note) {
    setEditingID(note.id)
    setDraftTitle(note.title)
    setDraftContent(note.content)
  }

  function cancelEdit() {
    setEditingID(null)
  }

  async function saveEdit(id: string) {
    const title = draftTitle().trim()
    if (!title) return

    setError("")
    try {
      const res = await api.updateNote(id, { title, content: draftContent() })
      setNotes((current) => current.map((n) => (n.id === id ? res.data : n)))
      setEditingID(null)
    } catch (err) {
      setError(messageOf(err))
    }
  }

  async function remove(id: string) {
    setError("")
    try {
      await api.deleteNote(id)
      setNotes((current) => current.filter((n) => n.id !== id))
    } catch (err) {
      setError(messageOf(err))
    }
  }

  return (
    <section class="home">
      <Show
        when={!session.loading() && session.user()}
        fallback={
          <Show when={!session.loading()}>
            <div class="hero">
              <h1>Notes</h1>
              <p>
                A small, complete app on top of zerohttp and Solid: cookie-based JWT sessions, CSRF protection, and a
                typed JSON API.
              </p>
              <a class="button" href="/login">
                Sign in to try it
              </a>
              <Show when={import.meta.env.DEV}>
                <p class="hint">The demo account is already filled in on the sign-in page.</p>
              </Show>
              <Show when={session.error()}>
                <p class="error" role="alert">
                  {session.error()}
                </p>
              </Show>
            </div>
          </Show>
        }
      >
        <div class="toolbar">
          <h1>Your notes</h1>
          <input
            type="search"
            placeholder="Search notes…"
            value={query()}
            onInput={(event) => setQuery(event.currentTarget.value)}
            aria-label="Search notes"
          />
        </div>

        <form class="note-form" onSubmit={handleCreate}>
          <input
            type="text"
            placeholder="Title"
            value={title()}
            onInput={(event) => setTitle(event.currentTarget.value)}
            required
            maxlength={120}
            aria-label="Note title"
          />
          <textarea
            placeholder="Write something…"
            value={content()}
            onInput={(event) => setContent(event.currentTarget.value)}
            rows={3}
            aria-label="Note content"
          />
          <button type="submit" disabled={saving()}>
            {saving() ? "Adding…" : "Add note"}
          </button>
        </form>

        <Show when={error()}>
          <p class="error" role="alert">
            {error()}
          </p>
        </Show>

        <Show when={!loading() && notes().length === 0}>
          <p class="empty">{query() ? "No notes match your search." : "No notes yet. Add one above."}</p>
        </Show>

        <ul class="notes">
          <For each={notes()}>
            {(note) => (
              <li>
                <Show
                  when={editingID() === note.id}
                  fallback={
                    <>
                      <div class="note-body">
                        <h2>{note.title}</h2>
                        <Show when={note.content}>
                          <p>{note.content}</p>
                        </Show>
                        <time datetime={note.updatedAt}>{formatDate(note.updatedAt)}</time>
                      </div>
                      <div class="note-actions">
                        <button type="button" onClick={() => startEdit(note)}>
                          Edit
                        </button>
                        <button type="button" class="danger" onClick={() => void remove(note.id)}>
                          Delete
                        </button>
                      </div>
                    </>
                  }
                >
                  <div class="note-edit">
                    <input
                      type="text"
                      value={draftTitle()}
                      onInput={(event) => setDraftTitle(event.currentTarget.value)}
                      maxlength={120}
                      aria-label="Edit title"
                    />
                    <textarea
                      value={draftContent()}
                      onInput={(event) => setDraftContent(event.currentTarget.value)}
                      rows={3}
                      aria-label="Edit content"
                    />
                    <div class="note-actions">
                      <button type="button" onClick={() => void saveEdit(note.id)}>
                        Save
                      </button>
                      <button type="button" class="secondary" onClick={cancelEdit}>
                        Cancel
                      </button>
                    </div>
                  </div>
                </Show>
              </li>
            )}
          </For>
        </ul>
      </Show>
    </section>
  )
}

function messageOf(err: unknown): string {
  if (err instanceof ApiError) return err.problem.detail ?? err.problem.title
  return err instanceof Error ? err.message : "Something went wrong."
}

function formatDate(iso: string): string {
  return new Date(iso).toLocaleString(undefined, {
    dateStyle: "medium",
    timeStyle: "short",
  })
}
