import { render, screen } from "@solidjs/testing-library"
import { describe, expect, it } from "vitest"

import { NotFound } from "./index"

describe("NotFound", () => {
  it("renders the 404 heading", () => {
    render(() => <NotFound />)
    expect(screen.getByRole("heading", { name: /404/i })).toBeTruthy()
  })

  it("links back home", () => {
    render(() => <NotFound />)
    const link = screen.getByRole("link", { name: /back to notes/i })
    expect(link.getAttribute("href")).toBe("/")
  })
})
