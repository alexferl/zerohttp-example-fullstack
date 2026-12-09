import { createRouter } from "@solidjs/router"

import { About } from "./pages/About"
import { Home } from "./pages/Home"
import { Login } from "./pages/Login"
import { NotFound } from "./pages/NotFound"

export const Router = createRouter({
  routes: [
    { path: "/", component: Home },
    { path: "/login", component: Login },
    { path: "/about", component: About },
    { path: "*404", component: NotFound },
  ],
})
