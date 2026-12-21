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
