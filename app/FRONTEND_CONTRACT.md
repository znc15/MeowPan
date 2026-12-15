# MeowPan Frontend Real-API & R1–R10 / U26 / U27 Contract

Reference spec: `K:\MeowPan\MeowPan-Design-Plan.md` (Sections 1, 2, 4.3, 5) and `K:\MeowPan\app\src\lib\api.ts` + `K:\MeowPan\app\src\lib\store.tsx`.

## Design & Visual Rules (STRICT)
1. **Preserve the Material Design 3 visual language in `tokens.css`** (`md-shell`, `md-sheet`, `md-container`, `md-card`, `md-btn-filled`, `md-btn-tonal`, `md-btn-text`, `md-chip`, `md-nav-pill`, `md-dialog`, `md-dropdown-menu`).
2. **Radix UI Colors semantic status tokens**: For new status badges, alerts, admin metrics, and Drive connection states, use `.mp-status-success`, `.mp-status-warn`, `.mp-status-error`, `.mp-status-info` and `--rx-*` variables from `src/styles/radix-semantic.css`.
3. **Copy & Typography Rules**:
   - NO middle dot (`·`) as a visual separator in UI copy (use clean spacing `gap-2` or `/`).
   - Do NOT write redundant business-rule prose or filler explanations in pages/dialogs; convey rules via input constraints, inline field errors, confirmation counts, and actionable error messages.
   - Brand name: `MeowPan` (replacing sample `CloudVault` / fake numbers / fake SHA-256 32-hex / demo credentials).
   - Minimum text size `12px` (`text-[12px]`) for readable UI labels; max 4 font sizes per viewport.
   - Use `0.5px` hairlines (`.mp-hairline-b`, `.mp-hairline-t`, `.mp-hairline`) for subtle dividers; keep transitions <= 250ms `ease-out` (`.mp-transition`).
   - Distinguish `null` / "暂无数据" from `0` (never show `0` when a metric or quota limit is unknown/unlimited).
4. **R1–R10 Requirements**:
   - **R1**: Narrow/tablet search bar keeps >=120px net text width (expands on focus); `<1280px` InspectorPanel opens as a slide-over drawer (`w-[min(320px,100vw)]`) with backdrop & Esc close.
   - **R2**: Filter chips use `.mp-chip-strip` (`shrink-0 whitespace-nowrap`, horizontal scroll on mobile); `<640px` show view switcher ONLY in `SheetHeader` (hide topbar view toggle on `<sm`); table scrolls horizontally within its wrapper.
   - **R3**: Guest Share, Download, and ApiDocs headers must NEVER cause horizontal page overflow at 390px (truncate brand, shorten back/enter button text on narrow with full `aria-label`, code blocks scroll inside `overflow-x-auto`).
   - **R4**: Guest share overlay/route (`/s/:token`) and Auth overlay (`/login`) must isolate focus and NOT leak workspace data behind them; NO prefilled demo email/password, NO "skip login" bypass; extraction code shown ONCE on share creation; sensitive actions require explicit confirmation.
   - **R5**: Real backend data only; hide unlaunched billing/download entries when `state.features.billing_enabled` / `download_enabled` is false; ApiDocs loads real `/api/v1/openapi.yaml`.
   - **R6**: Feature flags control nav & actions (`state.features.offline_enabled`: when false, mobile bottom dock 2nd slot shows "传输" instead of "离线", keeping 4 slots!). Settings unified on `policies` tab for Storage & Google Drive Connections. Login displays only real enabled OAuth providers from `state.oauthProviders`.
   - **R7**: Keyboard accessible cards/rows (`tabIndex={0}`, Space select, Enter open), touch-friendly `更多` action button on cards, `aria-label` on all icon buttons, `aria-modal="true"` on modals, `aria-live="polite"` on toasts.
   - **R8**: Task pipeline has `overflow-x-auto` local scroll; bottom floating bars (`SelectionBar`, `TransferWidget`) stay clear of `#mobile-bottom-nav` (`bottom-[86px] lg:bottom-6`) and never overlap each other.
   - **R9**: Respect `prefers-reduced-motion` (`.mp-transition` handles this).
   - **R10**: 0.5px dividers, Radix status tokens, clean typography hierarchy.
5. **No `any`**, relative imports only, do NOT modify `src/lib/api.ts`, `src/lib/types.ts`, `src/lib/store.tsx`, `src/styles/tokens.css`, or `src/App.tsx` (owned by coordinator). Run `cd K:\MeowPan\app && npx tsc -b && npm run lint` before reporting back!
