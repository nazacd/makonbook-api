# MakonBook admin panel

React + TypeScript + TanStack Query, built with Vite. The API embeds the
build (`embed.go`) and serves it on `ADMIN_HOST` with `/v1/admin/*`, so
page and API share one origin (spec 13, `deploy/nginx-admin.conf`).

```bash
npm ci
npm run dev        # http://localhost:5173, proxies /v1 to the API on :8080
npm run build      # into dist/app (what the API embeds)
npm run gen        # after changing api/openapi.yaml: regenerate src/api/schema.d.ts
npm run lint && npm run typecheck
```

Signing in needs `HOLLIHOP_BASE_URL` and `HOLLIHOP_AUTHKEY` on the local API
(HolliHop checks the password). Or serve the built panel from the API itself:
`ADMIN_HOST=localhost make run`, then http://localhost:8080.

- API calls go through `src/api/hooks.ts`; types come from the OpenAPI file,
  so a contract change shows up as a type error here.
- Every request carries `X-MakonBook-Admin` (CSRF; see `src/api/client.ts`).
- Times are shown in the school's time zone (`src/lib/dates.ts`).
- The panel is in English, Russian and Uzbek (spec 13.3): write the English
  through `t()` and add its Russian and Uzbek to the area's dictionary in
  `src/i18n/dict`; `src/i18n/README.md` has the rules and the glossary, and
  `npm run lint` checks every phrase. `?lang=pseudo` in `npm run dev` shows
  translated text as ⟦…⟧, so anything left in English stands out.
- The look is sat.makonbook.uz's design system (makonbook-web `docs/design.md`):
  its tokens are copied into `src/styles.css` (light and dark; the toggle is in
  the sidebar) and the logo into `src/components/brand`. Keep them in step by
  hand when the web's change.

The employees (spec 44): **Employees** (`src/staff`, the `staff` right: the
CEO, the IT moderator and managers) is everyone who works at the school, as
cards with their photo, found by name, phone or position, branch, group
(teachers, support, office and interns, read from the position, which the
staff list writes in capitals and the page shows in sentence case,
`staff/people.ts`) and whether they left. A card opens the editor in a drawer
(`Drawer` in `src/components/ui.tsx`): the details, the teacher, HolliHop
employee and panel account the person is joined to, the photo (cropped to 3 by
4 like the portraits, `src/lib/portrait.ts`; a teacher's photo is their
portrait on the results board and in the app), Mark as left and Remove.
**Profile** (`src/pages/Profile.tsx`, every role, opened from the name in the
sidebar's foot) shows the signed-in person their photo and their line on that
list, then their role and branches.
