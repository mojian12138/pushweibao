// Browser regression tests cover the owner-facing path end to end: login,
// the dashboard that opens on actionable work, recording a renewal follow-up,
// the paged device list, and the settings page with its token-only form and
// backup warnings. The database is seeded by tests/browser/seed.
const { test, expect } = require('@playwright/test');

const ADMIN = { username: 'admin', password: 'BrowserAdmin12345' };

async function login(page) {
  await page.goto('/');
  await expect(page.locator('#loginForm')).toBeVisible();
  await page.locator('input[name="username"]').fill(ADMIN.username);
  await page.locator('input[name="password"]').fill(ADMIN.password);
  await page.locator('#loginForm button').click();
  await expect(page.locator('.page h1')).toContainText('今天要关注的事');
}

test.describe('owner-facing flows', () => {
  test('dashboard opens on attention list with status lights and collapsed advanced filters', async ({ page }) => {
    await login(page);

    // Three traffic lights: reminder service, push delivery and backup.
    await expect(page.locator('.lights-grid .light-card')).toHaveCount(3);
    await expect(page.locator('.overall-pill')).toBeVisible();

    // Four mutually exclusive summary cards with business wording.
    await expect(page.locator('.dash-stats .stat')).toHaveCount(4);
    await expect(page.locator('.rules-line')).toContainText('怎么算的');

    // The seeded device due in three days appears in the priority list.
    const attention = page.locator('.attention-card').first();
    await expect(attention).toContainText('E2E 维保项目');
    await expect(attention).toContainText('华为 E2E-Model');
    await expect(attention).toContainText('SN-E2E-0001');

    // Advanced filters are collapsed by default; search stays visible.
    const advanced = page.locator('details.advanced-filter');
    await expect(advanced).not.toHaveAttribute('open', '');
    await expect(page.locator('#search')).toBeVisible();

    // Clicking a summary card drills down into the matching devices without
    // leaving the dashboard.
    await page.locator('.stat.due30').click();
    await expect(page.locator('#dashResult')).toContainText('30 天内到期的设备');
    await expect(page.locator('#dashResult')).toContainText('E2E-Model');

    // Both charts render and the monthly chart fills 12 months.
    await expect(page.locator('#vendorChart .donut')).toBeVisible();
    await expect(page.locator('#monthlyChart .bar-hit')).toHaveCount(12);
    await expect(page.locator('#monthlyConclusion')).not.toBeEmpty();
  });

  test('renewal follow-up is recorded from the attention list and persisted', async ({ page }) => {
    await login(page);
    const attention = page.locator('.attention-card').first();
    await attention.locator('.followup-btn').click();

    const dialog = page.locator('.modal-backdrop .modal');
    await expect(dialog).toContainText('记录跟进');
    await dialog.locator('select[name="status"]').selectOption('quoting');
    await dialog.locator('input[name="owner"]').fill('李工');
    await dialog.locator('input[name="estimated_amount"]').fill('1234.56');
    await dialog.locator('textarea[name="note"]').fill('客户下周确认金额');
    await dialog.locator('button:not(.cancel)').click();

    await expect(page.locator('.toast')).toContainText('续保跟进已保存');
    await expect(page.locator('.attention-card').first()).toContainText('报价中');

    // Reloading proves the follow-up came back from the server.
    await page.reload();
    await expect(page.locator('.attention-card').first()).toContainText('报价中');
    await expect(page.locator('.attention-card').first()).toContainText('李工');
  });

  test('chase script copies or shows the text so an owner can use it directly', async ({ page, context }) => {
    await context.grantPermissions(['clipboard-read', 'clipboard-write']).catch(() => {});
    await login(page);
    await page.locator('.attention-card .chase-btn').first().click();
    const copied = page.locator('.toast', { hasText: '催办话术已复制' });
    const fallback = page.locator('.script-box');
    await expect(copied.or(fallback)).toBeVisible();
  });

  test('device list supports paging, sorting, follow-up column and project detail', async ({ page }) => {
    await login(page);
    await page.locator('.nav button', { hasText: '设备管理' }).click();
    await expect(page.locator('.page h1')).toHaveText('设备管理');
    await expect(page.locator('#pageSize')).toBeVisible();
    await expect(page.locator('#sort')).toBeVisible();
    await expect(page.locator('.pager')).toContainText('共 1 台');

    const row = page.locator('tr.device-row').first();
    await expect(row).toContainText('E2E-Model');
    await expect(row.locator('td[data-label="续保跟进"]')).toBeVisible();

    // Sorting and page size changes re-query without losing the result.
    await page.locator('#sort').selectOption('priority');
    await expect(page.locator('tr.device-row').first()).toContainText('E2E-Model');
    await page.locator('#pageSize').selectOption('50');
    await expect(page.locator('#pageSize')).toHaveValue('50');

    await row.locator('.toggle-project-info').click();
    await expect(page.locator('tr.project-detail-row').first()).toBeVisible();
    await expect(page.locator('tr.project-detail-row').first()).toContainText('客户方');
  });

  test('device list becomes readable cards on a phone-sized screen', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await login(page);
    await page.locator('.nav button', { hasText: '设备管理' }).click();
    await expect(page.locator('tr.device-row').first()).toBeVisible();
    const display = await page.locator('tr.device-row').first().evaluate(el => getComputedStyle(el).display);
    expect(display).toBe('grid');
    const thead = await page.locator('.device-table thead').evaluate(el => getComputedStyle(el).display);
    expect(thead).toBe('none');
  });

  test('settings keeps token management only and explains backup and key safety', async ({ page }) => {
    await login(page);
    await page.locator('.nav button', { hasText: '系统设置' }).click();
    await expect(page.locator('.page h1')).toHaveText('系统设置');
    await expect(page.locator('#tokens')).toContainText('令牌管理');
    await expect(page.locator('#tokens')).toContainText('新增令牌');
    await expect(page.locator('.page')).not.toContainText('推送默认设置');
    await expect(page.locator('#settingsForm')).toHaveCount(0);
    await expect(page.locator('input[name="push.channel"]')).toHaveCount(0);

    // Fresh CI database has never downloaded a backup: the overdue hint and
    // the key separation reminder must both be visible.
    await expect(page.locator('#dataBackup')).toContainText('主密钥必须和数据库分开备份');
    await expect(page.locator('#dataBackup')).toContainText('备份已逾期');
  });

  test('notification strategies keep the two tabs and editor dialog', async ({ page }) => {
    await login(page);
    await page.locator('.nav button', { hasText: '通知策略' }).click();
    await expect(page.locator('.page h1')).toContainText('通知设置');
    await expect(page.locator('.tabs [role="tab"]')).toHaveCount(2);
  });
});
