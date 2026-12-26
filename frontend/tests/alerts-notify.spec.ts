import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, test } from '@playwright/test';
import mysql from '../../server/node_modules/mysql2/promise.js';

const password = process.env.E2E_PASSWORD ?? '';
const suffix = Date.now().toString().slice(-8);
const prefix = `P21-E2E-${suffix}`;
const criticalTitle = `${prefix} Critical`;
const majorTitle = `${prefix} Major`;
const qualityCriticalCode = `quality.p21e2e_critical_${suffix}`;
const qualityMajorCode = `quality.p21e2e_major_${suffix}`;

function localEnv(): Record<string, string> {
  const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
  const file = path.join(root, '.env.local');
  const values: Record<string, string> = {};
  if (!fs.existsSync(file)) return values;
  for (const line of fs.readFileSync(file, 'utf8').split(/\r?\n/)) {
    const match = /^\s*([A-Z0-9_]+)\s*=\s*(.*)\s*$/.exec(line);
    if (match) values[match[1]] = match[2].replace(/^["']|["']$/g, '');
  }
  return values;
}

let conn: any;

test.describe('Plan 21 - tùy chọn thông báo cảnh báo', () => {
  test.skip(!password, 'E2E_PASSWORD is required');

  test.beforeAll(async () => {
    const env = localEnv();
    conn = await mysql.createConnection({
      host: '127.0.0.1',
      port: 3307,
      user: 'root',
      password: env.MYSQL_ROOT_PASSWORD,
      database: env.MYSQL_ADMIN_DATABASE || 'cors_admin',
      charset: 'utf8mb4'
    });
    await conn.query('DELETE FROM alerts WHERE dedupe_key LIKE ?', [`${prefix}%`]);
    await conn.query('DELETE FROM cors_runtime.quality_alerts WHERE code LIKE ?', [
      `quality.p21e2e_%_${suffix}`
    ]);
    await conn.query('DELETE FROM web_user_alert_prefs WHERE web_user_id = 1');
    await conn.query(
      `INSERT INTO alerts
        (type, event_type, level, severity, target_type, target_id, title, message,
         dedupe_key, status, unread, owner_web_user_id)
       VALUES
        ('system.p21_e2e_critical', 'system', 'critical', 'critical', 'system', NULL, ?, 'fixture critical', ?, 'open', 1, 1),
        ('relay.p21_e2e_major', 'relay', 'major', 'warning', 'relay_job', 1, ?, 'fixture major', ?, 'open', 1, 1)`,
      [criticalTitle, `${prefix}-critical`, majorTitle, `${prefix}-major`]
    );
    await conn.query(
      `INSERT INTO cors_runtime.quality_alerts
        (target_type, target_id, mountpoint_id, direction, event_type, code, level, first_seen, last_seen)
       VALUES
        ('station', 1, 0, 'ingest', 'station_alert', ?, 'critical', UTC_TIMESTAMP(3), UTC_TIMESTAMP(3)),
        ('station', 1, 0, 'ingest', 'station_alert', ?, 'major', UTC_TIMESTAMP(3), UTC_TIMESTAMP(3))`,
      [qualityCriticalCode, qualityMajorCode]
    );
  });

  test.afterAll(async () => {
    if (!conn) return;
    await conn.query('DELETE FROM alerts WHERE dedupe_key LIKE ?', [`${prefix}%`]);
    await conn.query('DELETE FROM cors_runtime.quality_alerts WHERE code LIKE ?', [
      `quality.p21e2e_%_${suffix}`
    ]);
    await conn.query('DELETE FROM web_user_alert_prefs WHERE web_user_id = 1');
    await conn.end();
  });

  test('mặc định Critical, bật/tắt mức, lưu server, lọc thủ công, empty state, Dashboard/quality', async ({
    page
  }) => {
    const errors: string[] = [];
    page.on('pageerror', (error) => errors.push(error.message));

    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto('/login');
    await page.getByLabel('Tên đăng nhập').fill('superadmin');
    await page.getByLabel('Mật khẩu').fill(password);
    await page.getByRole('button', { name: 'Đăng nhập' }).click();
    await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible();

    await page.goto('/alerts');
    await expect(page.getByRole('heading', { name: 'Cảnh báo' })).toBeVisible();
    await expect(page.getByText('Đang nhận: Critical')).toBeVisible();
    await page.getByPlaceholder('Tìm cảnh báo').fill(prefix);
    await expect(page.getByText(criticalTitle)).toBeVisible();
    await expect(page.getByText(majorTitle)).toHaveCount(0);

    // Dialog mặc định + bật Major
    await page.getByRole('button', { name: 'Thông báo', exact: true }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Tùy chọn thông báo' })).toBeVisible();
    await expect(dialog.getByRole('switch', { name: 'Bật thông báo Critical' })).toHaveAttribute(
      'aria-checked',
      'true'
    );
    await expect(dialog.getByRole('switch', { name: 'Bật thông báo Major' })).toHaveAttribute(
      'aria-checked',
      'false'
    );
    await expect(dialog.getByRole('switch', { name: 'Bật thông báo Minor' })).toHaveAttribute(
      'aria-checked',
      'false'
    );
    await expect(dialog.getByRole('switch', { name: 'Bật thông báo Info' })).toHaveAttribute(
      'aria-checked',
      'false'
    );
    for (const group of ['Hệ thống', 'Relay', 'Chất lượng']) {
      await expect(dialog.getByRole('switch', { name: `Bật thông báo nhóm ${group}` })).toHaveAttribute(
        'aria-checked',
        'true'
      );
    }
    await dialog.getByRole('switch', { name: 'Bật thông báo Major' }).click();
    await dialog.getByRole('button', { name: 'Lưu thay đổi' }).click();
    await expect(dialog).toHaveCount(0);
    await expect(page.getByText('Đang nhận: Critical + Major')).toBeVisible();
    await expect(page.getByText(majorTitle)).toBeVisible();

    // Reload => lưu server theo tài khoản
    await page.reload();
    await expect(page.getByText('Đang nhận: Critical + Major')).toBeVisible();
    await expect(page.getByText(majorTitle)).toBeVisible();

    // Reset về mặc định Critical
    await page.getByRole('button', { name: 'Thông báo', exact: true }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Mặc định (chỉ Critical)' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Lưu thay đổi' }).click();
    await expect(page.getByText('Đang nhận: Critical')).toBeVisible();
    await expect(page.getByText(majorTitle)).toHaveCount(0);

    // Lọc thủ công Level=major khác tùy chọn thông báo
    await page.getByRole('button', { name: /Bộ lọc/ }).click();
    await page.getByLabel('Level cảnh báo').selectOption('major');
    await expect(page.getByText('Đang lọc thủ công ngoài tùy chọn thông báo.')).toBeVisible();
    await expect(page.getByText(majorTitle)).toBeVisible();
    await expect(page.getByText(criticalTitle)).toHaveCount(0);
    await page.getByLabel('Level cảnh báo').selectOption('');
    await expect(page.getByText('Đang lọc thủ công ngoài tùy chọn thông báo.')).toHaveCount(0);
    await expect(page.getByText(criticalTitle)).toBeVisible();

    // Tắt hết mức => empty state
    await page.getByRole('button', { name: 'Thông báo', exact: true }).click();
    await page.getByRole('dialog').getByRole('switch', { name: 'Bật thông báo Critical' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Lưu thay đổi' }).click();
    await expect(page.getByText('Đã tắt toàn bộ thông báo cảnh báo')).toBeVisible();
    await page.getByRole('button', { name: 'Mở tùy chọn thông báo' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Mặc định (chỉ Critical)' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Lưu thay đổi' }).click();
    await expect(page.getByText('Đang nhận: Critical')).toBeVisible();
    await expect(page.getByText(criticalTitle)).toBeVisible();

    // API quality alerts: mặc định lọc critical, bật major thấy major
    const qCriticalRes = await page.request.get(
      '/api/quality/alerts?status=open&levels=critical&eventGroups=quality'
    );
    expect(qCriticalRes.status()).toBe(200);
    const qCritical = await qCriticalRes.json();
    expect(qCritical.items.every((item: any) => item.level === 'critical')).toBe(true);
    expect(qCritical.items.some((item: any) => item.code === qualityCriticalCode)).toBe(true);
    expect(qCritical.items.some((item: any) => item.code === qualityMajorCode)).toBe(false);

    const qMajorRes = await page.request.get(
      '/api/quality/alerts?status=open&levels=critical,major&eventGroups=quality'
    );
    expect(qMajorRes.status()).toBe(200);
    const qMajor = await qMajorRes.json();
    expect(qMajor.items.some((item: any) => item.code === qualityMajorCode)).toBe(true);

    // API ops dashboard: lọc incidents nhưng KPI/counts giữ nguyên
    const opsCriticalRes = await page.request.get(
      '/api/ops/dashboard?window=60&levels=critical&eventGroups=system,relay,quality'
    );
    expect(opsCriticalRes.status()).toBe(200);
    const opsCritical = await opsCriticalRes.json();
    expect(
      opsCritical.incidents.every((item: any) => item.level === 'critical')
    ).toBe(true);
    expect(opsCritical.incidentsCount.total).toBeGreaterThanOrEqual(1);
    expect(opsCritical.summary.incidents).toBe(opsCritical.incidentsCount.total);

    const opsMajorRes = await page.request.get(
      '/api/ops/dashboard?window=60&levels=critical,major&eventGroups=system,relay,quality'
    );
    const opsMajor = await opsMajorRes.json();
    expect(opsMajor.incidentsCount.total).toBe(opsCritical.incidentsCount.total);
    expect(opsMajor.summary.incidents).toBe(opsCritical.summary.incidents);
    expect(
      opsMajor.incidents.every((item: any) => ['critical', 'major'].includes(item.level))
    ).toBe(true);

    const opsNoneRes = await page.request.get(
      '/api/ops/dashboard?window=60&levels=critical&eventGroups=none'
    );
    const opsNone = await opsNoneRes.json();
    expect(opsNone.incidents).toEqual([]);
    expect(opsNone.incidentsCount.total).toBe(opsCritical.incidentsCount.total);
    expect(opsNone.summary.incidents).toBe(opsCritical.summary.incidents);

    // Dashboard UI dùng preference (đang chỉ Critical)
    await page.goto('/');
    await expect(page.getByRole('heading', { name: 'Sự cố cần xử lý' })).toBeVisible();
    await expect(page.getByText(/Theo tùy chọn thông báo/)).toBeVisible();

    // Responsive + dark mode cho dialog
    await page.goto('/alerts');
    await page.setViewportSize({ width: 390, height: 844 });
    await page.getByRole('button', { name: 'Thông báo', exact: true }).click();
    await expect(page.getByRole('dialog')).toBeVisible();
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1
    );
    expect(overflow).toBe(false);
    await page.getByRole('dialog').getByRole('button', { name: 'Hủy' }).click();
    await page.getByRole('button', { name: /Chuyển giao diện/ }).click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await page.getByRole('button', { name: 'Thông báo', exact: true }).click();
    await expect(page.getByRole('dialog')).toBeVisible();
    await page.getByRole('dialog').getByRole('button', { name: 'Hủy' }).click();

    expect(errors).toEqual([]);
  });
});
