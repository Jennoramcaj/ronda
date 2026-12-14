---
name: inertia-frontend
description: Builds Inertia v3, Vue 3, TypeScript, and Tailwind frontend pages and forms in a Laravel for Go application. Use when creating or editing files under resources/js/, resources/css/, resources/views/, or wiring Inertia responses and shared props.
---

# Inertia Frontend (Vue 3 + TypeScript + Vite Plus)

Consult `<docs>/inertia.md` (via `.agents/skills/writing-laravel-go-apps/scripts/docs-path.sh`) for Laravel for Go's server-side Inertia integration (rendering, deferred/live props, flash data, error pages, SSR, and testing). The installed docs show React examples; the server side is identical for Vue. For client-side Inertia v3 APIs (`@inertiajs/vue3`, `<Form>`, `useForm`, persistent layouts, manual visits, scroll management), consult the official Inertia docs at https://inertiajs.com/docs/v3 and pick the Vue tab—just note that server-side examples there are written in Laravel PHP, so always check the installed `<docs>/inertia.md` for the Go API.

## Layout

- `resources/js/app.ts` — Inertia client entry point. `@inertiajs/vite` resolves pages from `resources/js/pages/**/*.vue`, so `createInertiaApp` needs no `resolve`.
- `resources/js/pages/` — Page components matching `inertia.Render("Posts/Index", ...)` → `resources/js/pages/Posts/Index.vue`.
- `resources/js/pages/Error.vue` — Custom Inertia error page.
- `resources/views/app.html` — Root HTML template. It loads `resources/js/app.ts` and the page's `.vue` file with `vite`; there is no `viteReactRefresh` (Vue HMR needs no preamble).
- `resources/css/app.css` — Tailwind CSS v4 entry point.
- `bootstrap/app.go` — `inertia.Middleware` configuration, shared props (`share`), and error page.

Put reusable components in `resources/js/components/`, layouts in `resources/js/layouts/`, composables in `resources/js/composables/`, and shared types in `resources/js/types/`. Keep types used by only one page in the page file.

## Ronda Conventions

- **Persistent layouts:** `createInertiaApp({ layout })` in `resources/js/app.ts` picks the layout from the page name: `auth/*` and `invitations/*` get `layouts/GuestLayout.vue`, `Error` none, everything else `layouts/AppLayout.vue`. Pages don't declare a layout; add a new prefix there if a group of pages needs another one.
- **Shared props** are typed once in `resources/js/types/inertia.d.ts` (`InertiaConfig.sharedPageProps` and `flashDataType`): `auth.user`, `auth.passwordConfirmedUntil`, `organizations`, and on `/orgs/{organization}` routes `organization` (with the user's `role`) and `projects`. Read them with `usePage().props`; never add secrets there.
- **Components:** shadcn-vue primitives live in `resources/js/components/ui/` (added with `npx shadcn-vue@latest add <name>`, configured by `components.json`); the app's own components in `resources/js/components/` compose them: `Button` (`href` renders an Inertia `Link`), `TextField` and `SelectField` (label, error, hint; work uncontrolled inside `<Form>` or with `v-model`), `Card` (title, description, `actions` slot, `flush`), `PageHeader`, `StatTiles`, `EmptyState`, `BackLink`, `Dialog`, `Dropdown` + `DropdownItem`, `Badge`, `DataTable`, `MetricTable`, `StatusMessage`. Reuse them before writing markup.
- **Theme:** colours are CSS variables in `resources/css/app.css` (shadcn names plus `--data-*` for data and `--op-*` for span families); never hard-code Tailwind palette colours (`gray-*`, `indigo-*`). Dark is the `.dark` class on `<html>` (`composables/useTheme.ts`); charts read colours with `cssColor('var(--…)')` and depend on `isDark` to redraw.
- **Navigation** is in `layouts/AppLayout.vue`: organization and project switchers, then the context tabs (project tabs from the shared `currentProject`, organization tabs, account tabs). Pages start with `PageHeader`, never their own tab bars.
- **Sensitive actions** (routes behind `middleware.RequirePassword`) go through `ConfirmsPassword`: `<ConfirmsPassword v-slot="{ confirm }">` and call `confirm(action)`; it asks for the password only when the last confirmation is older than 15 minutes.
- **Telemetry views:** the issue pages render events only from `telemetry.EventView` (`resources/js/types/issues.ts`), every value as text; `StackTrace`, `PairsTable` and `RelativeTime` cover stack traces, key/value pairs and times. Charts are `Sparkline` and `IssueChart`, loaded with `defineAsyncComponent` because ECharts is large, on the modules registered in `resources/js/lib/echarts.ts` only; size a chart through a wrapper element, since vue-echarts' unlayered `100%` sizes win over Tailwind utilities.
- **Polling and deferred props:** the Vue API is in `node_modules/@inertiajs/vue3/types` (the installed docs show React). Poll one prop with `usePoll(15000, { only: ['issues'] }, { background: 'pause' })`; deferred props load by themselves after the page mounts, so guard them with `v-if` and a skeleton.
- Styling: system font stack and theme tokens; the `dark:` variant follows the `.dark` class, rarely needed since the tokens already switch.
- UI text is in English.

## Backend-to-Frontend Conventions

- Render pages from `web` routes using `inertia.Render("Resource/Page", inertia.Props{...})`. Inertia routes must run `inertia.Middleware` (registered on the `web` middleware group in `bootstrap/app.go`).
- Pass only the props the page needs—avoid exposing sensitive fields (mark secret model fields with `json:"-"`).
- Use the `Share` function on `inertia.Middleware` in `bootstrap/app.go` for shared props, such as an authenticated user summary or the app name.
- For a one-time message after a form submission, call `inertia.Flash` before returning the redirect. Read the message from `usePage().flash` and check its type before rendering it, for example with `typeof toast === 'string'`.
- The starter's `props.status` comes from session flash, such as a notice set with `With` on an expired-page redirect. See `inertia.md#expired-pages` in the installed docs for that pattern.
- Return `web.Redirect(...)` or `web.RedirectRoute(...)` after `POST`/`PUT`/`PATCH`/`DELETE` handlers so Inertia follows the redirect cleanly. Validation errors automatically redirect back with errors attached to the form.

## Vue, Inertia v3 & Tailwind v4 Conventions

- Write every component as a single-file component with `<script setup lang="ts">`. No Options API, no plain-JS `<script>`.
- Type every page component's props with `defineProps<{ ... }>()` to match the Go `inertia.Props{...}` payload. Use `withDefaults` only for genuinely optional props.
- **Never use `v-html`.** User-supplied and telemetry content (messages, stack traces, SQL, URLs, tags) is always rendered as text with `{{ }}` or bound attributes. Syntax highlighting, if ever added, must work on already-escaped text.
- Always use Inertia's `<Link>` component from `@inertiajs/vue3` (not `<a>` tags) for internal links so navigation stays client-side.
- Prefer Inertia's `<Form>` component from `@inertiajs/vue3` for form submissions (it handles CSRF, validation errors, `processing`, and resets cleanly; read them through its slot props, e.g. `<Form v-slot="{ errors, processing }">`). Use `useForm` only when you need programmatic control, and never submit raw `<form>` elements without Inertia.
- Read shared props with `usePage()` from `@inertiajs/vue3` and wrap derived values in `computed`.
- Always handle the initial `undefined` state with a loading or skeleton state when rendering deferred props (`<Deferred>` with a `#fallback` slot, or a `v-if` guard).
- Configure Tailwind CSS v4 theme tokens in `resources/css/app.css` with `@import "tailwindcss";` and `@theme` (do not create a `tailwind.config.js`). Avoid deprecated v3 utilities (`bg-opacity-*` → `bg-blue-500/50`, `flex-shrink-*` → `shrink-*`, `flex-grow-*` → `grow-*`), prefer `gap-*` over margins for spacing between siblings, and match existing `dark:` variants if the app supports dark mode.
- If SSR is enabled, keep initial server and client renders identical—pass timestamps, locale, or random values from Go props, or initialize browser-only state inside `onMounted`.
- If frontend changes aren't appearing or you hit a Vite manifest error, run `npm run build` (or ensure `npm run dev` is running).

## Verification Commands

```sh
npm run types:check   # vue-tsc --noEmit (checks .ts and .vue templates)
npm run check         # Vite Plus lint/format check (covers .vue script blocks)
npm run build         # Production frontend build
npm run build:ssr     # Production client + SSR build
```
