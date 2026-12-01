# ADR 0011 — Admin v2: design system, users with roles and tenant isolation, folder upload

- Status: accepted
- Date: 2026-12-01

## Context
Phase 12 opens the admin panel (ADR 0010) to the pilot's own staff: every customer (tenant) gets
its own admins, editors and viewers, and content teams upload whole course folders at once. The
panel was built for a handful of platform operators; it had no roles, no tenant boundary and
single-file upload only. It also needed a modern, consistent look.

## Decision

### Design (approved 2026-12-01, palette B "modern blue")
- One stylesheet with design tokens as CSS variables (`light-dark()` + `color-scheme`), a
  4/8 px spacing grid, 1px borders, no decorative gradients (only the primary button), system
  font stack at 400/600. Theme light/dark/system stored per user (`admins.theme`) and rendered
  server-side (`<html data-theme>`), so there is no flash and no inline script.
- Collapsible sidebar (state in a non-secret cookie, rendered server-side), off-canvas drawer on
  mobile (`inert` main content, Escape closes), tables become cards on phones.
- Icons: Microsoft Fluent Emoji 3D (MIT) — only the used ones, 48/96 px WebP with width
  descriptors so nothing is upscaled (helper refuses sizes > 48 px); Lucide (ISC) as an inline
  SVG sprite. Both vendored by `web/admin/vendor_icons.py`; licences next to the files.
- CSP unchanged (no inline script/style, no external origins).
- Three palettes were compared on a temporary dev-only page; B won and the others were removed.

### Users, roles, tenant isolation
- The `admins` table holds every panel account (name kept to avoid churn). New columns: `role`
  (`platform_admin`, `tenant_admin`, `tenant_editor`, `tenant_viewer`), `tenant_id`, `require_2fa`,
  `invited_by`; `password_hash` is NULL until an invite is accepted. A **database CHECK** enforces
  "platform_admin ⇔ no tenant"; the session loader additionally drops any account that violates it.
- **Permissions** are one table (`internal/admin/roles.go`): view, upload, edit, keys, webhooks,
  users, audit, tenants. Every route group declares its permission (`require`, 403). Menus and
  buttons use the same table but only for hiding.
- **Tenant scope** comes from the session's account row on every request (`scopeOf`): nil for a
  platform_admin, otherwise the user's tenant. Every list query takes it as a parameter; every
  object handler loads the object and answers **404** if it is outside the scope (no existence
  oracle). Writes use `tenantFor(scope, form)`: a tenant user's form value is ignored; only a
  platform_admin may choose a tenant. Role changes and disabling take effect on the next request
  (the account is re-read for every request; disabling also deletes sessions).
- Rules: tenant admins manage only their tenant's users and only tenant roles; nobody changes their
  own role, disables themselves or resets their own 2FA in user management; platform ↔ tenant
  role changes are not possible (invite a new user). The last active platform_admin and the last
  active tenant_admin of a tenant cannot be demoted or disabled: the check locks the active
  admins' rows (`SELECT … FOR UPDATE`) in the same transaction, so two admins demoting each other
  concurrently cannot both succeed (tested).
- **Invites** instead of passwords: admins never see or set another user's password. Creating a
  user creates a pending account plus a single-use link (32 random bytes, only the SHA-256 is
  stored, 48 h, a new link revokes the old one). The token is in the URL **fragment**
  (`/admin/invite#…`), so it never reaches access logs, proxies or Referer headers; the page posts
  it with the form (login-CSRF protected, per-IP rate limited). The password policy is checked
  before the invite is consumed; consumption is one conditional `UPDATE … WHERE used_at IS NULL
  AND expires_at > now RETURNING` (single use even under races). Disabled users cannot accept.
  Invited users have `require_2fa`: until TOTP is enrolled only the account page is reachable,
  and it cannot be turned off. A platform admin's break-glass for lost passwords remains the
  operator CLI (`mediactl admin set-password`), outside the web UI.
- **Audit**: every entry records the tenant it concerns (`admin_audit_log.tenant_id`; the
  object's tenant when a platform admin acts on it) and the client IP; tenant admins see only
  their tenant's entries. Permission denials are audited (`access.denied`).

### Folders and folder upload
- `folders` (per tenant, nested, max 20 levels, names unique per parent case-insensitively,
  1–255 characters without slashes/control characters). **Composite foreign keys**
  `(tenant_id, parent_id)` and `(tenant_id, folder_id)` make a parent or a video folder in another
  tenant impossible in the database, below the handler checks (`folderInScope` → 404).
- Browsing lives in the Videos page (breadcrumbs, folder tiles, the folder's own videos); any
  search filter switches to a flat search over the tenant that names each video's folder.
  Create/rename/move (cycle and depth checks) need `edit`; deleting a non-empty folder needs a
  confirmation enforced by the server (GET confirmation page, POST with `confirm=1`); its videos
  are soft-deleted exactly like single deletes (events, purge jobs), the folders cascade.
- Upload: files, multiple files, folders through `webkitdirectory` and drag-and-drop
  (`webkitGetAsEntry`, `readEntries` until empty). Only video files are queued (extension + MIME);
  the server still validates every file with ffprobe. `POST /admin/upload/folders` creates the
  folder paths below the chosen folder (get-or-create, idempotent) and the browser maps each file
  to its folder. Title = file name without extension (server-side).
- Duplicate names: `video.Service.CreateIn` checks for an existing live video with the same title
  in the folder **after locking the tenant row** (the quota check already does), so the check is
  serialised per tenant: `reject` → 409 and the browser asks skip / replace / keep both (with
  "apply to all"); `replace` soft-deletes the old video(s) in the same transaction (needs `edit`);
  `keep` picks the first free "title (n)". The public API keeps allowing duplicate titles.
- Queue: at most 3 parallel tus uploads (8 MiB chunks), per-file and overall progress, pause/resume
  all, retry failed, state in `localStorage`. Browsers do not keep file handles across a reload,
  so after a reload unfinished items wait until the same files are chosen or dropped again; they
  are matched by tenant, destination, relative path, size and mtime and resume from the server's
  offset (tus fingerprint includes the video id). Upload tokens live 24 h; older items start over.
- tus `Location` now follows the request origin (relative base path, forwarded headers only behind
  a trusted proxy). The absolute `PUBLIC_BASE_URL` broke uploads from a second origin of the same
  deployment under `connect-src 'self'`.

### Test links (added 2026-12-01)
- The video page can issue the same short-lived playback URLs the API gives a tenant's backend
  (embed page with a `met.` token, or the nginx `secure_link` HLS URL), so staff can check a
  video or an embed without writing code. Own permission `links` (platform_admin, tenant_admin,
  tenant_editor), the video's tenant from the scoped lookup, lifetimes limited to 5 min / 1 h /
  24 h (the API's maximum), a fresh token per click, the generator's email in the watermark.
- Every generation is audited (kind, lifetime, expiry; the token itself is a credential and is
  never logged) and rate-limited per user. Links cannot be revoked before they expire — the
  same property as API-issued links, hence the short lifetimes.

## Consequences
- A new admin route without an entry in the test's route→permission table fails
  `TestRoleMatrix`; IDOR tests cover every object kind. This is the guard against regressions.
- Tenant users see jobs, storage and failures of their tenant only (queue counts are joined to
  the owning video or webhook delivery).
- Platform admins still see everything; there is no "acting as tenant" mode. Grafana links are
  shown to platform admins only (Grafana shows every tenant's metrics).
- Folder upload after a reload needs the user to choose the same files again (documented in the
  UI); a File System Access API based resume would be Chromium-only.
