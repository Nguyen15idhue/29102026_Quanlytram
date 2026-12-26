# Kế hoạch 21 — Bật/tắt loại thông báo cảnh báo (mặc định chỉ Critical)

- Ngày lập: 2026-12-26
- Trạng thái: **ĐANG THỰC HIỆN** — đã được duyệt 2026-12-26
- Căn cứ:
  - Yêu cầu: bổ sung bật/tắt loại thông báo tại trang Cảnh báo; **mặc định chỉ
    bật Critical**; giảm cảnh báo rác; áp dụng luôn cho quality alerts và
    Dashboard incidents (P21-6).
  - Khảo sát production `rtktk.online` ngày 2026-12-26 (read-only):
    - `cors_admin.alerts` 24h: **3.653** cảnh báo mới (3.652 `warning` + 1
      `critical`); riêng `relay.state.backoff` **3.651**; tổng bảng **27.067**
      dòng, tất cả đang `open`.
    - Cảnh báo mới của Node bị lưu `level='minor'`, `event_type='system'` dù
      `severity` là `critical`/`warning` (`createAlertOnce` chưa ghi 2 cột này).
    - `cors_runtime.quality_alerts` 24h: **9.678** cảnh báo mở mới
      (`quality.msm_drop` 5.409, `quality.no_data` 3.130...), 17 đang mở,
      8 cảnh báo treo > 30 phút.
  - `frontend/src/pages/Alerts.tsx` chỉ gọi `GET /api/alerts`, lọc đơn
    `severity`/`level`; chưa có tùy chọn thông báo.
- Nguyên tắc bắt buộc:
  - Mock-first; test local xong mới deploy production.
  - Không chạy/sửa `relayrtcm/backup`, `relay.exe`; không chiếm `8081`/`2101`.
  - Không commit secret; không log Authorization/password/DSN.
  - Bật/tắt chỉ lọc **hiển thị/thông báo**; không xóa cảnh báo, không ngừng ghi
    DB, không tự ack/read, không tự tắt relay/station.
  - Node ghi `cors_admin`; Go ghi `cors_runtime`. Kế hoạch này **không sửa Go**.
  - Không đổi stack, không thêm Redis/Kafka/RabbitMQ/K8s/thư viện UI mới.

## 1. Quyết định đã được duyệt (2026-12-26)

| # | Quyết định |
|---|---|
| D21-1 | Thang mức chuẩn `critical > major > minor > info`; `level` là nguồn chính, legacy `severity` chỉ để tương thích/backfill |
| D21-2 | Map legacy: `critical→critical`, `warning→major`, `info→info` |
| D21-3 | “Loại thông báo” gồm 4 mức + 3 nhóm sự kiện: `Hệ thống` (`system.*`), `Relay` (`relay.*`), `Chất lượng` (`quality.*`) |
| D21-4 | Mặc định: `levels=['critical']`; `major/minor/info=OFF`; cả 3 nhóm mặc định BẬT |
| D21-5 | **Lưu preference trên server theo tài khoản web** (bảng `web_user_alert_prefs`, migration admin 050); không dùng localStorage |
| D21-6 | Toggle chỉ lọc hiển thị/thông báo; DB vẫn ghi đủ; ack/read/audit/RBAC giữ nguyên |
| D21-7 | `GET /api/alerts` thêm `levels` CSV + `eventGroups` CSV; giữ filter cũ; giá trị lạ trả `400 VALIDATION_ERROR`; `levels=none`/`eventGroups=none` trả rỗng |
| D21-8 | Chọn tay `level`/`severity` trên toolbar → ưu tiên lọc thủ công cho danh sách, bỏ qua `levels` từ preference; hiện ghi chú “Đang lọc thủ công” |
| D21-9 | Tắt hết mức (hoặc hết nhóm áp dụng cho trang) → empty state “Đã tắt toàn bộ thông báo” + nút bật lại dialog; không gọi API danh sách |
| D21-10 | `createAlertOnce` bắt buộc `eventType`, `level`; `evaluateAlerts` map: `system.go_unavailable=critical`, `system.caster_unavailable=major`, `relay.state.error=critical`, `relay.state.backoff=major` |
| D21-11 | Migration admin **049** backfill `alerts.level`/`event_type` cho dữ liệu cũ; không xóa dòng; idempotent |
| D21-12 | Không thêm browser Notification API/âm thanh/email/Telegram/web push |
| D21-13 | Không thêm index mới v1 (bảng `alerts` ~27k dòng, index hiện có đủ) |
| D21-14 | Không sửa `gnss/`, không đổi schema runtime |
| D21-15 | API preference riêng `/api/alert-prefs` (GET/PUT) cho chính user đang đăng nhập; yêu cầu `requireAuth` + CSRF; không cần permission `alerts.view` riêng (dữ liệu cá nhân, API alerts/quality vẫn tự kiểm tra quyền) |
| D21-16 | P21-6 **làm luôn**: `GET /api/quality/alerts` nhận `levels`/`eventGroups`; `GET /api/ops/dashboard` nhận `levels`/`eventGroups` lọc danh sách `incidents` (KPI/tổng hợp giữ nguyên) |
| D21-17 | Deploy production sau khi local PASS: backup tự động, migrate admin 049+050, **deploy thủ công không đụng `Caddyfile`/`Caddyfile.bak-surf` đang dirty trên VPS** (pull --ff-only, build, migrate, up -d, smoke) |
| D21-18 | Không tạo script PowerShell mới; nếu có sửa script PS phải tiếng Việt chuẩn UTF-8 BOM, output gọn tiết kiệm token |

## 2. Mục tiêu

1. **M21-1** — Trang Cảnh báo có nút **“Thông báo”** mở dialog bật/tắt 4 mức
   độ + 3 nhóm sự kiện; lưu server theo tài khoản (đổi thiết bị vẫn giữ).
2. **M21-2** — Mặc định tài khoản chưa cấu hình: chỉ bật `critical`; các mức
   khác tắt; nhóm Hệ thống/Relay/Chất lượng bật; có nút “Mặc định (chỉ
   Critical)”.
3. **M21-3** — Lọc server-side `GET /api/alerts` (đa mức + nhóm) để `total`/
   phân trang đúng.
4. **M21-4** — Sửa `createAlertOnce`/`evaluateAlerts` ghi đúng `level`/
   `event_type`; backfill dữ liệu cũ bằng migration admin 049.
5. **M21-5** — P21-6: `GET /api/quality/alerts` và `/api/ops/dashboard`
   (incidents) dùng cùng bộ lọc; Dashboard mặc định chỉ hiện critical; KPI
   tổng không đổi.
6. **M21-6** — Không đổi dữ liệu/quyền: RBAC scope, ack/read/audit,
   maintenance, realtime giữ nguyên; cảnh báo bị lọc vẫn còn DB.
7. **M21-7** — Unit server, Playwright responsive/a11y/dark/light, migrate test
   local PASS; tài liệu `docs/OPS.md`, kế hoạch 21, `SESSION.md`, `TASKS.md`
   cập nhật.

## 3. Phạm vi file

### Server / DB / docs
- `db/migrations/admin/049_backfill_alerts_level_event_type.sql` (mới)
- `db/migrations/admin/050_web_user_alert_prefs.sql` (mới)
- `server/src/lib/alerts.ts` — thêm `eventType`/`level` bắt buộc, map đúng
- `server/src/lib/alertPrefs.ts` (mới) — default/validate/đọc/ghi preference
- `server/src/lib/alertFilters.ts` (mới) — parse/validate `levels`,
  `eventGroups`, helper build `WHERE`/filter incidents
- `server/src/routes/alertPrefs.ts` (mới) — `GET/PUT /api/alert-prefs`
- `server/src/routes/alerts.ts` — lọc `levels`/`eventGroups` list + count
- `server/src/routes/quality.ts` — `/quality/alerts` lọc `levels`/`eventGroups`
- `server/src/routes/ops.ts` — `/ops/dashboard` lọc `incidents` theo query;
  KPI/counts không đổi
- `server/src/app.ts` — mount `/api/alert-prefs`
- `server/tests/alertPrefs.test.ts`, `server/tests/alertFilters.test.ts`,
  cập nhật test alerts/quality/ops hiện có
- `docs/1/21_...md`, `docs/OPS.md`, `SESSION.md`, `TASKS.md`

### Frontend
- `frontend/src/lib/alertNotifyPrefs.ts` (mới) — type/constants/default,
  `describeAlertNotifyPrefs`, `matchesAlertNotifyPrefs`, hook React Query
  `useAlertNotifyPrefs` (GET/PUT `/api/alert-prefs`, fallback default khi lỗi)
- `frontend/src/components/AlertNotifyDialog.tsx` (mới) — dialog bật/tắt
- `frontend/src/components/ui.tsx` — thêm `ToggleSwitch` accessible
- `frontend/src/pages/Alerts.tsx` — nút “Thông báo”, chip, query lọc, empty
  state, lọc thủ công override
- `frontend/src/pages/Dashboard.tsx` — truyền prefs vào `/api/ops/dashboard`
- `frontend/src/types.ts` — type preference nếu cần
- `frontend/src/styles.css` (hoặc CSS hiện hành) — style switch/dialog/chip
- `frontend/tests/alerts-notify.spec.ts` (mới) + cập nhật test Dashboard/UI
  liên quan nếu default critical làm đổi fixture cũ
- Không sửa: `gnss/**`, `db/migrations/runtime/**`, `docker-compose*.yml`,
  `Caddyfile`, `Caddyfile.bak-surf`

## 4. Thiết kế chi tiết

### 4.1. Bảng preference (`050_web_user_alert_prefs.sql`)

```sql
CREATE TABLE IF NOT EXISTS web_user_alert_prefs (
  web_user_id BIGINT UNSIGNED NOT NULL,
  notify_levels SET('critical','major','minor','info') NOT NULL DEFAULT 'critical',
  notify_system TINYINT(1) NOT NULL DEFAULT 1,
  notify_relay TINYINT(1) NOT NULL DEFAULT 1,
  notify_quality TINYINT(1) NOT NULL DEFAULT 1,
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)
    ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (web_user_id),
  CONSTRAINT fk_web_user_alert_prefs_user
    FOREIGN KEY (web_user_id) REFERENCES web_users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
```

- Không có dòng = mặc định `levels=['critical']`, các nhóm BẬT.
- API GET trả default nếu chưa có dòng, không tự insert.
- PUT upsert (INSERT ... ON DUPLICATE KEY UPDATE); body:
  `{ levels: ['critical', ...], groups: { system: bool, relay: bool, quality: bool } }`.
  `levels` được phép rỗng `[]` (người dùng tắt hết); giá trị lạ/sai kiểu → 400.
- Preference chỉ của `req.auth.id`; không nhận userId từ client.

### 4.2. API lọc

- Helper `parseLevels(raw)` / `parseEventGroups(raw)`:
  - Rỗng/không truyền → `undefined` (không lọc — backward compatible).
  - Giá trị hợp lệ: levels `critical,major,minor,info`; groups
    `system,relay,quality`; đặc biệt `none` (một mình) → trả mảng rỗng đặc
    biệt → SQL `1=0` / kết quả rỗng.
  - Giá trị lạ → `ApiError(400,'VALIDATION_ERROR',...)`.
- `GET /api/alerts`: thêm `levels` → `a.level IN (...)`;
  `eventGroups` → OR các `a.type LIKE 'system.%'`, `'relay.%'`, `'quality.%'`
  (bọc ngoặc); `COUNT(*)` dùng đúng `where`/`params`. Filter cũ giữ nguyên.
- `GET /api/quality/alerts`: `levels` → `level IN (...)`; `eventGroups`:
  nếu không gồm `quality` hoặc `levels=none` → `1=0`; nếu gồm quality → áp
  levels bình thường. Giữ scope hiện có, `LIMIT 2000` như cũ.
- `GET /api/ops/dashboard`: nhận `levels`/`eventGroups`; sau khi build danh
  sách `incidents` (gồm admin + quality) thì lọc:
  - admin incident: group theo `type` prefix (`system`/`relay`), level map từ
    `severity` (critical→critical, warning→major, info→info) nếu thiếu;
  - quality incident: group `quality`, level từ `row.level`;
  - `levels`/`eventGroups=none` → incidents rỗng.
  - **Không đổi** `incidentsCount`, `incidentsToday`, `summary`, KPI; chỉ lọc
    mảng `incidents` trả về (và impacts tính trên incidents đã lọc).
- `GET/PUT /api/alert-prefs` (mới): `requireAuth` + `csrfProtection`; GET trả
  `{ levels, groups, updatedAt }`; PUT validate/upsert/trả lại prefs.

### 4.3. Sửa tạo cảnh báo (`server/src/lib/alerts.ts`)

- `AlertInput` thêm `eventType: string`, `level: 'critical'|'major'|'minor'|'info'`.
- INSERT ghi thêm 2 cột; giữ `severity` cũ.
- Map: `system.go_unavailable` → `system` + `critical`;
  `system.caster_unavailable` → `system` + `major`;
  `relay.state.error` → `relay` + `critical`;
  `relay.state.backoff` → `relay` + `major`.

### 4.4. Migration admin 049 backfill

```sql
UPDATE alerts
   SET level = CASE severity
                 WHEN 'critical' THEN 'critical'
                 WHEN 'warning'  THEN 'major'
                 ELSE level
               END
 WHERE level = 'minor'
   AND severity IN ('critical', 'warning');

UPDATE alerts
   SET event_type = 'relay'
 WHERE event_type = 'system'
   AND type LIKE 'relay.%';

UPDATE alerts
   SET event_type = 'quality'
 WHERE event_type = 'system'
   AND type LIKE 'quality.%';
```

- Không sửa `status`, `acked_*`, `unread`, `read_at`, `created_at`, owner,
  company; chạy lại lần 2 = 0 dòng; kiểm tra `COUNT(*)` trước/sau bằng nhau.

### 4.5. Frontend

- `useAlertNotifyPrefs` dùng React Query:
  - `GET /api/alert-prefs`; khi loading dùng default critical-only (không gọi
    list khi chưa xong để tránh flash dữ liệu rộng); lỗi GET → fallback
    default critical-only + vẫn cho mở dialog (PUT báo lỗi rõ).
  - `PUT` khi bấm “Lưu thay đổi” trong dialog; cập nhật cache; invalidate
    `['alerts']`, `['ops-dashboard']`, `['quality-alerts']` nếu có.
  - Nút “Mặc định (chỉ Critical)” đặt lại draft `{levels:['critical'], groups
    all true}` (chưa lưu cho tới khi bấm Lưu hoặc lưu ngay? Chọn: đặt draft,
    bấm Lưu để áp dụng).
- `AlertNotifyDialog`: dùng `Modal` sẵn có; 4 switch mức (mô tả ngắn), 3 switch
  nhóm (Hệ thống/Relay/Chất lượng); nút “Mặc định (chỉ Critical)”, “Hủy”,
  “Lưu thay đổi”; loading/disabled khi lưu; toast thành công/lỗi; a11y
  `role="switch"`, `aria-checked`, focus trap/Esc; responsive 390/768/1440,
  light/dark token.
- `ToggleSwitch` thêm vào `ui.tsx` (button `role="switch"`).
- `Alerts.tsx`:
  - Nút/chip “Thông báo: Critical” hoặc “Đang nhận: Critical + Major” /
    “Đã tắt tất cả”.
  - Không có filter thủ công `level`/`severity`: gửi `levels` = levels đang
    bật; `eventGroups` = các nhóm bật (trên trang `/alerts` chỉ system/relay
    có tác dụng; nếu chỉ bật quality → empty state hướng dẫn xem Dashboard).
  - levels rỗng hoặc không còn nhóm system/relay nào bật → không gọi API,
    empty state “Đã tắt toàn bộ thông báo cảnh báo” + nút mở dialog.
  - Có filter thủ công `level` hoặc `severity` trên toolbar → bỏ `levels`/
    `eventGroups` khỏi request (chỉ dùng filter thủ công), hiện ghi chú
    “Đang lọc thủ công ngoài tùy chọn thông báo”.
  - Query key thêm `prefs`/effective filter; giữ search/status/unread/paging/
    bulk ack/ack/read-all/URL state.
- `Dashboard.tsx`: dùng `useAlertNotifyPrefs`; gọi
  `/api/ops/dashboard?window=60&levels=...&eventGroups=...`; nếu tắt hết mức
  hoặc không nhóm nào bật thì truyền `levels=none` (hoặc `eventGroups=none`)
  để incidents rỗng nhưng KPI vẫn lấy; queryKey gồm levels/groups; loading
  prefs dùng default critical.
- Không thêm localStorage.

## 5. Các bước thực hiện & kết quả

| Bước | Nội dung | Trạng thái |
|---|---|---|
| B1 | Chốt kế hoạch 21 theo quyết định đã duyệt + đọc tài liệu liên quan | DONE (commit 7054ca3) |
| B2 | P21-1: sửa `createAlertOnce`/`evaluateAlerts` + unit test | DONE — 5 test PASS, server build PASS |
| B3 | P21-2: migration 049 + 050, test migrate local | DONE — migrate admin 50/runtime 11; idempotent; backfill test PASS |
| B4 | P21-3: API lọc alerts/quality/ops + API alert-prefs + unit test | DONE — server build PASS, 55 file/271 test PASS |
| B5 | P21-4: frontend dialog/hook/Alerts/Dashboard + tsc/build | DONE — tsc + vite build PASS |
| B6 | P21-5: Playwright + full gate local, rà lỗi BE/FE, docs OPS/SESSION/TASKS | DONE — spec mới PASS; server 55 file/271 test, FE tsc/build, Go PASS; 4 fail Playwright cũ ngoài phạm vi |
| B7 | P21-6: deploy VPS (backup, migrate, build, up, smoke; không đụng Caddyfile) + docs kết quả | DONE — prod HEAD 5266d0c, admin 50, smoke PASS, Caddyfile giữ nguyên |

### Nhật ký kết quả

- **B2 (P21-1)** — `server/src/lib/alerts.ts`: `AlertInput` bắt buộc
  `eventType`/`level`; INSERT ghi thêm `event_type`, `level`; `evaluateAlerts`
  map đúng 4 loại (system go_unavailable=critical, caster_unavailable=major,
  relay error=critical, relay backoff=major). Test mới
  `server/tests/alertClassify.test.ts` (2 test) + dedupe (3 test) PASS;
  `npm run build` PASS; toàn bộ 53 file/261 test PASS.
- **B3 (P21-2)** — Thêm migration `049_backfill_alerts_level_event_type.sql`
  và `050_web_user_alert_prefs.sql`. Chạy local `docker compose run --rm
  migrate`: admin 48/49/50 applied, runtime 11; chạy lại lần 2 = 0 migration.
  `web_user_alert_prefs` tồn tại đúng SET/FK/default. Test 049 với 3 dòng
  alert giả: backoff warning→major/relay, error critical→critical/relay,
  caster warning→major/system; status/ack/unread giữ nguyên; chạy lại 049
  affected = 0; đã xoá dòng test (remaining_test=0).
- **B4 (P21-3)** — Thêm `server/src/lib/alertFilters.ts`, `alertPrefs.ts`,
  route `alertPrefs.ts` mount `/api/alert-prefs`; `/api/alerts` lọc
  `levels`/`eventGroups`; `/api/quality/alerts` lọc `levels`/`eventGroups`
  (quality-only); `/api/ops/dashboard` lọc danh sách `incidents` nhưng giữ
  nguyên `incidentsCount`/`incidentsToday`/`summary.incidents` toàn bộ. Test
  mới `alertFilters.test.ts` (5) + `alertPrefs.test.ts` (5). `npm run build`
  PASS; toàn bộ 55 file/271 test PASS.
- **B5 (P21-4)** — Thêm `frontend/src/lib/alertNotifyPrefs.ts` (GET/PUT
  `/api/alert-prefs`, default critical-only, helper levels/groups/chip),
  `AlertNotifyDialog.tsx`, `ToggleSwitch` trong `ui.tsx`, CSS token light/dark;
  `Alerts.tsx` thêm chip “Đang nhận: Critical”, nút “Thông báo”, lọc
  `levels`/`eventGroups`, empty state khi tắt hết, ghi chú lọc thủ công;
  `Dashboard.tsx` truyền prefs vào `/api/ops/dashboard` giữ nguyên KPI. Lưu
  server theo tài khoản, không dùng localStorage. `npx tsc --noEmit` + `npm
  run build` PASS.
- **B6 (P21-5)** — Rà soát BE/FE + test local:
  - Phát hiện & sửa lỗi BE khi test API thật: `qualityAlertFilterSql` dùng
    alias `a.level` trong khi bảng `quality_alerts` không có alias → 500
    `Unknown column 'a.level'`; sửa dùng cột `level` không alias, thêm test.
    Sau sửa `/api/quality/alerts?levels=critical&eventGroups=quality` trả 200.
  - Test tích hợp API local: prefs mặc định critical-only → PUT → GET;
    `/api/alerts` lọc levels/groups, `total` đúng, invalid trả 400; `/api/ops/
    dashboard` lọc incidents nhưng `incidentsCount`/`summary.incidents` giữ
    nguyên; `/api/quality/alerts` lọc levels và `none`.
  - Playwright mới `frontend/tests/alerts-notify.spec.ts`:
    **PASS** (mặc định Critical, bật Major + lưu server qua reload, reset mặc
    định, lọc thủ công override, tắt hết empty state, API quality/ops
    dashboard, responsive 390/dark).
  - Playwright liên quan (`alerts-notify`, `dashboard`, `phase7-11`,
    `realtime`, `ui`, `p1-bulk`, `navigation`, `quality`, `system-ops`):
    **PASS 15/15** sau khi bật đủ `gnss` local (lỗi `ETIMEDOUT` trước đó là
    do thiếu dịch vụ local, không phải lỗi code).
  - Full Playwright local: **92 passed / 5 failed / 1 skipped**; chạy lại riêng
    nhóm fail: `p1-rbac` PASS; còn **4 fail cũ ngoài phạm vi** (p1-mountpoint
    listener auto-map, p1-ntrip-acl listenerIds, p1-station-fix 409
    caster_username immutable, timeline reason fixture) — trùng nhóm đã ghi
    nhận từ P19/P20, không liên quan Plan 21.
  - Full gate: server `npm run build` PASS, **55 file/271 test PASS**;
    frontend `tsc --noEmit` + `vite build` PASS; `go test ./...` PASS (không
    sửa Go); migration local 049/050 PASS.
  - Cập nhật `docs/OPS.md` mục 12, `SESSION.md`, `TASKS.md`.
- **B7 (P21-6)** — Deploy production `rtktk.online` (VPS `43.240.117.54`):
  - Backup trước deploy: `/opt/cors/backups/cors-prod-20261226-133953.sql.gz`
    (sha256 `6ac56860…6ae653ea0`, `BACKUP_OK`).
  - `git fetch/pull --ff-only origin main`: VPS `5a01ce6` → `5266d0c` (24 file),
    giữ nguyên `Caddyfile` dirty + `Caddyfile.bak-surf` (không dùng `update.sh`
    để tránh dừng vì dirty).
  - Build `migrate`, `server`, `web-prod`; chạy migrate: admin 049 + 050 applied
    → schema admin **50**, runtime **11**; `web_user_alert_prefs` tồn tại,
    `prefs_rows = 0` (mặc định critical-only).
  - `up -d --remove-orphans`: chỉ recreate `migrate`, `server`, `web-prod`;
    `caddy`, `gnss`, `mysql` giữ nguyên uptime.
  - DB trước migrate: 27.168 alert (toàn bộ `level=minor`, `event_type=system`,
    `status=open`). Sau migrate + server mới: **27.174** (không mất dòng; 4
    critical + 27.170 major; `relay` 27.166 / `system` 8; +6 alert mới do nguồn
    chạy tiếp tục sinh sau migrate).
  - Smoke: server `/health` 200 schema 50 db ok; Go `/health` 200 schema 11
    relayDegraded=false; public `/` 200, `/guide/` 200; `/api/alert-prefs` và
    `/api/alerts` chưa đăng nhập 401; bundle mới có chuỗi “Tùy chọn thông báo”,
    “Mặc định (chỉ Critical)”, “Bật thông báo”; log server/web 5 phút sau
    deploy không có error/fatal; tất cả container healthy.
  - Rollback code: `git checkout 5a01ce6` + build/up thủ công tương tự (migration
    049/050 additive/backfill tương thích ngược; restore backup nếu cần).

## 6. Checklist kiểm thử

### Server unit
- `createAlertOnce` INSERT có `event_type`/`level` đúng; `evaluateAlerts` map 4
  trường hợp đúng critical/major.
- `GET /api/alerts`: `levels=critical` chỉ critical; `levels=critical,major`
  cả hai; `eventGroups` lọc `system.*`/`relay.*`; kết hợp AND; `total` khớp
  không lệch phân trang; `levels=foo` → 400; `levels=none` rỗng; filter cũ
  (`level`, `severity`, `eventType`, `status`, `unread`, `q`) vẫn đúng; RBAC
  scope/companyId giữ nguyên.
- `/api/quality/alerts`: `levels`/`eventGroups`, `none`, invalid 400, scope.
- `/api/ops/dashboard`: lọc incidents theo levels/groups, KPI/counts không
  đổi, impacts đúng incidents đã lọc.
- `/api/alert-prefs`: GET default khi chưa có dòng; PUT validate/upsert/trả
  đúng; levels rỗng `[]` được lưu; invalid 400; chỉ sửa user hiện tại.
- Migration local: 049 backfill affected rows, rerun 0 dòng, không mất dòng,
  status/ack/unread không đổi; 050 tồn tại + FK + default; migrate idempotent.

### Frontend / Playwright
- Trang `/alerts` lần đầu: chỉ hiện critical; major/minor/info ẩn; chip đúng.
- Dialog: mặc định chỉ Critical bật; bật Major → Lưu → list hiện major + reload
  giữ trạng thái; tắt hết → empty state; “Mặc định (chỉ Critical)” hoạt động;
  PUT lỗi hiện toast lỗi và không áp dụng draft.
- Lọc thủ công `Level=major` khi prefs chỉ critical → hiện major + ghi chú
  thủ công; bỏ filter quay về prefs.
- Dashboard: mặc định chỉ incidents critical; bật Major/quality hiện thêm;
  KPI/counts không đổi khi đổi prefs; tắt hết incidents rỗng.
- Không hồi quy ack/bulk ack/read-all/unread/search/pagination.
- Responsive 1440/768/390, light/dark, a11y focus trap/Esc/role switch.
- Gate: `cd server && npm run build && npm test`; `cd frontend && npx tsc
  --noEmit && npm run build`; Playwright spec liên quan + regression; Go test
  không đổi (chạy xác nhận).

## 7. Deploy production (sau local PASS)

1. Backup mới bằng `/opt/cors/backup.sh`; kiểm tra file `.sha256`.
2. VPS: `git fetch origin main` + `git pull --ff-only origin main` (không đụng
   `Caddyfile`/`Caddyfile.bak-surf` đang dirty; nếu pull chạm file đó sẽ dừng
   và báo, không reset).
3. `docker compose -f docker-compose.prod.yml build server web-prod migrate`
   (không build/restart gnss/mysql/caddy nếu không cần).
4. `docker compose -f docker-compose.prod.yml run --rm migrate` — áp dụng 049,
   050; schema admin = 50.
5. `docker compose -f docker-compose.prod.yml up -d --remove-orphans` (giữ
   nguyên Caddyfile hiện tại; không sửa file dirty).
6. Smoke: `/health` (schema 50, db ok), Go `/health` ok, public HTTPS 200,
   schema_migrations admin 49/50, `/api/alert-prefs` 401 unauth, trang web
   bundle mới, kiểm tra log lỗi.
7. Rollback: revert commit code; migration 049/050 additive/backfill không phá
   tương thích; restore backup nếu cần.

## 8. Rủi ro & giảm thiểu

| Rủi ro | Giảm thiểu |
|---|---|
| Backfill 049 đổi level lịch sử | Chỉ sửa dòng `level='minor'` có severity critical/warning; backup; đối chiếu count trước/sau; test local trước |
| Preference server lỗi/không có bảng | GET fallback default critical-only; PUT trả lỗi rõ; migration 050 có trong cùng deploy trước khi server mới chạy |
| Tắt hết rồi quên | Chip “Đã tắt tất cả”, empty state có nút mở dialog; không ẩn DB/audit |
| Dashboard đổi mặc định làm vỡ test cũ | Cập nhật Playwright/fixture theo hành vi mới; kiểm tra KPI không đổi |
| Deploy gặp repo dirty Caddyfile | Deploy thủ công không dùng `update.sh`; không sửa/reset Caddyfile; nếu `pull` chạm file dirty → dừng báo cáo |
| Quên truyền eventType/level khi thêm alert mới | `AlertInput` bắt buộc field; unit test map |
