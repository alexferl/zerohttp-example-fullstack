import type { Component } from "solid-js"

export const About: Component = () => {
  return (
    <section class="about">
      <h1>About this example</h1>
      <p>
        A full-stack starter: a <strong>Solid + Vite</strong> single-page app served by a <strong>zerohttp</strong> Go
        server. The built frontend is embedded in the binary, so production is one process with no separate web server.
      </p>

      <h2>What it demonstrates</h2>
      <ul>
        <li>
          <strong>Cookie sessions.</strong> Access and refresh JWTs are HttpOnly and SameSite, issued by{" "}
          <code>zerohttp/middleware/jwtauth</code>.
        </li>
        <li>
          <strong>CSRF protection.</strong> <code>zerohttp/middleware/csrf</code> guards every mutating request; the
          client echoes the rotating token from a response header.
        </li>
        <li>
          <strong>Typed API.</strong> Handlers and schemas come from one set of Go structs via <code>openapi</code>,
          mirrored by a small typed client in <code>web/src/lib/api.ts</code>.
        </li>
        <li>
          <strong>Secure defaults.</strong> Security headers, body limits, request IDs, panic recovery, compression, and
          health checks are on out of the box.
        </li>
      </ul>

      <h2>Links</h2>
      <ul class="links">
        <li>
          <a href="/api/openapi.json" target="_blank" rel="noreferrer">
            OpenAPI document
          </a>
        </li>
        <li>
          <a href="https://github.com/zerohttp-dev/zerohttp" target="_blank" rel="noreferrer">
            zerohttp
          </a>
        </li>
        <li>
          <a href="https://solidjs.com" target="_blank" rel="noreferrer">
            Solid
          </a>
        </li>
      </ul>
    </section>
  )
}
