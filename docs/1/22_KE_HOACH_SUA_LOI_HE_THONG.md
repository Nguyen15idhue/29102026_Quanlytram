# Kế hoạch 22 — Sửa lỗi hệ thống phát hiện khi rà soát VPS

- Ngày lập: 2026-12-26
- Trạng thái: **DONE (2026-12-26)** — đã sửa code, test và deploy production
- Căn cứ: báo cáo kiểm tra production `rtktk.online` ngày 2026-12-26
- Nguyên tắc: mock-first, test local trước khi deploy; không chạy/sửa
  `relayrtcm/backup`; không commit secret; giữ ranh giới Node/Go.

## 1. Danh sách lỗi & hướng sửa

| # | Lỗi | Nguyên nhân / hướng sửa | Trạng thái |
|---|---|---|---|
| 1 | Go `corsd` OOM-kill định kỳ (16 lần; ~1–3 ngày/lần) | `relay.RunSession` tạo goroutine `<-ctx.Done()` theo context của **cả job**; mỗi phiên reconnect (24k/ngày) rò 1 goroutine giữ upstream/downstream. Sửa dùng `sessionDone` để goroutine thoát khi phiên kết thúc | CODE + TEST DONE (commit 5648fc5) |
| 2 | Ghi `quality_samples` lỗi 1264 tràn `arp_delta_m` (116 batch) | `DECIMAL(8,3)` max 99999.999; ARP delta bất thường làm cả batch INSERT fail. Clamp `arpDeltaM` trong Go về `<= 99999.999`, tính hiệu bằng float tránh tràn int64; thêm test | CODE + TEST DONE (commit 9b4d640) |
| 3 | Cảnh báo quality mở treo (8 cái >30 phút) | Target hết TTL bị `sweepTargets` xoá khỏi RAM nhưng alert đang mở không được resolve. Sửa sweep resolve toàn bộ alert mở trước khi xoá target | CODE + TEST DONE (commit bec0b70) |
| 4 | Alert storm 9.678 cảnh báo/24h | Giảm flapping: thêm `ResolveWindows` (production mặc định 6 cửa sổ = 30 s thay vì 3); giảm relay reconnect churn bằng backoff luỹ tiến cho lỗi permanent/short + `RELAY_RETRY_MAX_SEC=300`; tăng cooldown alert relay backoff Node 5→30 phút | CODE + TEST DONE (bec0b70, 431d96d) |
| 5 | Relay/station source churn ~24k phiên lỗi/24h; trạm 661/676/709 lỗi liên tục | Backoff cũ cố định 20–30 s/phiên khi EOF/short → sửa nhánh permanent/short tăng gấp đôi tới max (5 phút), station source dùng cùng RetryMax. Lỗi gốc phía upstream bên thứ ba (timeout/mountpoint/sourcetable) vẫn cần chủ tài khoản xử lý; code giảm tần suất thử lại và alert | CODE + TEST DONE; theo dõi prod |
| 6 | Backup chỉ trên cùng VPS | User xác nhận nhà cung cấp đã có bản sao lưu hằng ngày bên ngoài; không cần can thiệp | CHẤP NHẬN |
| 7 | Caddyfile dirty + route `43-240-117-54.sslip.io → surf-bot:8787` 502 | User duyệt: lưu bản dirty vào `/root/cors-caddy-backup-20261226/`, khôi phục Caddyfile theo git, xoá file backup khỏi repo, recreate/reload Caddy | DONE (config chỉ còn `rtktk.online`) |
| 8 | Cảnh báo MySQL `stats_sample_pages` lock waiting | Tắt tự động recalc stats cho bảng `rtcm_message_stats` bằng `SET PERSIST innodb_stats_auto_recalc=OFF` (không cần restart MySQL) | DONE (biến OFF, 0 warning sau deploy) |
| 9 | UFW tắt; SSH cho phép root + password | User duyệt: bật UFW default deny incoming, allow tailscale0, 24700/tcp, 80/tcp, 443/tcp+udp, **1508:1599/tcp, 2101/tcp, 8787/tcp**; đặt `PasswordAuthentication no`, `PermitRootLogin prohibit-password`, giữ key | DONE (SSH key mới kết nối OK; 80/443/1508/1509/2101/8787/24700 mở) |

## 2. File thay đổi

- `gnss/internal/relay/bridge.go`, `bridge_leak_test.go`
- `gnss/internal/quality/analyzer.go`, `analyzer_bounds_test.go`,
  `alert_lifecycle_test.go`
- `gnss/internal/relay/retry.go`, `retry_test.go`
- `gnss/internal/config/config.go`, `gnss/cmd/corsd/main.go`
- `server/src/lib/alerts.ts`
- `docs/OPS.md`, `SESSION.md`, `TASKS.md`, file này

## 3. Kiểm thử local

- `go vet ./...` PASS; `go test ./... -count=1` PASS toàn bộ package.
- Test mới:
  - `TestRunSessionDoesNotLeakGoroutineOnEarlyClose` (30 phiên EOF liên tiếp,
    chênh goroutine ≤ 5) — trước sửa rò 30 goroutine.
  - `TestARPDeltaClampedToStoredColumnLimit`: delta cực lớn clamp đúng
    99999.999; delta thường 0.3 giữ nguyên.
  - `TestSweepTargetsResolvesOpenAlerts`: target hết TTL → alert mở được
    resolve, `openAlerts=0`.
  - `TestResolveWindowsDelaysResolve`: alert chỉ đóng sau 6 cửa sổ OK.
  - `TestRetryBaseDelay` bổ sung permanent/short tăng gấp đôi + cap 5 phút.
- Server: `npm run build` PASS; **55 file/271 test PASS**.
- Frontend không đổi; đã build/test ở Plan 21.

## 4. Deploy & kết quả VPS

- Pre-deploy backup: `/opt/cors/backups/cors-prod-20261226-140146.sql.gz`
  (sha256 `813cc719…ecc6f7b8`); backup offsite hằng ngày do nhà cung cấp VPS
  đảm nhiệm (user xác nhận, không cần can thiệp).
- Caddy: lưu `Caddyfile.dirty` + `Caddyfile.bak-surf` vào
  `/root/cors-caddy-backup-20261226/`; khôi phục `Caddyfile` theo git; pull
  main lên `431d96d` (repo VPS sạch); phát hiện container caddy giữ mount cũ
  inode nên đã `up -d --force-recreate caddy`; config loaded chỉ còn
  `rtktk.online`, hết route `43-240-117-54.sslip.io`/502.
- Build `server`, `migrate`, `gnss` (gnss dùng `--build-arg GOPROXY=https://goproxy.io,direct`
  do proxy mặc định bị treo); `SET PERSIST innodb_stats_auto_recalc=OFF`
  (verify OFF); `up -d --remove-orphans` recreate `gnss` + `server` (không đụng
  `mysql`/`web-prod`/`caddy` cho tới bước recreate caddy).
- Security: UFW active (default deny incoming; allow tailscale0, 24700/tcp,
  80/tcp, 443/tcp, 443/udp, **1508:1599/tcp, 2101/tcp, 8787/tcp**); SSH backup
  config tại `/root/cors-ssh-backup-20261226/`, hiệu lực
  `passwordauthentication no`, `permitrootlogin without-password`,
  `pubkeyauthentication yes`; kết nối SSH key mới OK; kiểm tra từ ngoài các
  cổng 80/443/1508/1509/2101/8787/24700 đều mở.
- **Sự cố sau deploy (2026-12-27)**: bản UFW đầu tiên chỉ allow 24700/80/443,
  thiếu 1508–1599/2101 nên UFW chặn kết nối hairpin từ container tới caster
  nội bộ qua public IP `43.240.117.54:1508/1509` → 29 relay job backoff,
  chỉ 14 streaming. Khắc phục: thêm `ufw allow 1508:1599/tcp`, `2101/tcp`,
  `8787/tcp`; test container→43.240.117.54:1509 `TCP_OK`; restart `gnss` để
  reconnect ngay; xác nhận **45 streaming / 5–8 backoff hoặc connecting**
  (các job còn lỗi là upstream bên thứ ba), 46 phiên mở. Bài học: khi bật UFW
  phải allow đủ dải listener NTRIP và kiểm tra cả hairpin nội bộ container.
- Smoke sau deploy: server `/health` 200 schema 50 db ok; Go `/health` 200
  schema 11 `relayDegraded=false`; `https://rtktk.online/` 200, `/guide/` 200,
  `/api/alerts` unauth 401; tất cả container healthy; `corsd` khởi động lại
  sạch (restart 0, RSS ~34 MB sau ~1 phút so với ~300–368 MB trước đây khi chạy
  12 h); log server/gnss/caddy 10 phút sau deploy không có error/store fail;
  MySQL 0 warning `too long lock waiting`; VPS `git status` sạch.
- Lưu ý còn lại (ngoài code): upstream bên thứ ba của một số relay/trạm
  (512/459/502/509/661/676/709...) vẫn có thể lỗi kết nối do phía cung cấp;
  code giờ backoff tới 5 phút/lần và giảm alert, không tự sửa được cấu hình/
  server bên thứ ba.
