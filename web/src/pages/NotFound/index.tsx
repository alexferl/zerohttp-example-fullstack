import type { Component } from "solid-js"

export const NotFound: Component = () => {
  return (
    <section class="not-found">
      <h1>404: Not Found</h1>
      <p>That page does not exist.</p>
      <a class="button" href="/">
        Back to notes
      </a>
    </section>
  )
}
