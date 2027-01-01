import { test, expect } from '@playwright/test';
import { envelope, mockAccount, seedSession } from './auth-fixture';

const base = 'http://127.0.0.1:5173';
const summary = {
  firstCompleted: true, proProgress: '1500', pro: false, proUnlockedAt: '',
  friendCount: 2, assistanceCount: 1, assistancePoints: '100', commissionPoints: '30',
};

test('rewards separate spendable points, Pro progress and actual grants on the recommended tasks', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.addInitScript(() => localStorage.setItem('dexwallet:user:language', 'zh-CN'));
  const account = await mockAccount(page);
  account.nickname = 'Kelly';
  account.telegram = true;
  await seedSession(page);
  await page.route('**/api/v1/user/accounts', route => route.fulfill({ json: envelope({ accounts: [
    { kind: 'usd_balance', unit: 'USD', balance: '0.00', heldBalance: '0.00', totalBalance: '0.00' },
    { kind: 'reward_usd', unit: 'USD', balance: '18.60', heldBalance: '0.00', totalBalance: '18.60' },
    { kind: 'task_points', unit: 'POINT', balance: '1280', heldBalance: '0', totalBalance: '1280' },
  ] }) }));
  await page.route('**/api/v1/user/reward-summary', route => route.fulfill({ json: envelope(summary) }));
  const items = ['关注官方频道', '关注社区频道', '关注活动频道', '关注新频道'].map((title, i) => ({
    idx: '0333333333333333' + i, title, description: '加入频道获取奖励', sample: false,
    eligibility: i === 1 ? 'completed' : 'eligible', rewardsAvailable: true, requiredIdentity: 'telegram',
  }));
  await page.route('**/api/v1/user/tasks?*', route => {
    const limit = new URL(route.request().url()).searchParams.get('limit');
    return route.fulfill({ json: envelope({ items: items.slice(0, Number(limit)), nextCursor: '' }) });
  });
  for (const task of items) {
    await page.route(`**/api/v1/user/tasks/${task.idx}/claim-preview?*`, route => route.fulfill({ json: envelope({
      task, mode: 'self', participantStage: 'returning', taskPoints: '200', rewardUsd: '0.00', proDelta: '200', commissionPoints: '0', pro: false, canInvite: true,
    }) }));
  }
  const receipt = {
    idx: '05555555555555555', taskIdx: items[1]!.idx, taskTitle: items[1]!.title,
    mode: 'self', participantStage: 'returning', completedAt: '2026-12-15T00:00:00Z',
  };
  const grant = {
    taskIdx: receipt.taskIdx, completionIdx: receipt.idx, voucherIdx: '07777777777777777',
    rewardUsd: '0.00', wasPro: false, unlockedPro: false, proBefore: '1000',
  };
  await page.route('**/api/v1/user/task-completions?*', route => route.fulfill({ json: envelope({
    items: [{ ...receipt, grants: [
      { ...grant, idx: '06666666666666666', reason: 'commission', points: '30', proDelta: '0', proAfter: '1000' },
      { ...grant, idx: '06666666666666667', reason: 'own_task', points: '125', proDelta: '125', proAfter: '1125' },
    ] }], nextCursor: '',
  }) }));
  await page.goto(`${base}/#/rewards`);
  await expect(page.getByRole('region', { name: '待提现奖励' })).toContainText('18.60 USD');
  await expect(page.getByRole('region', { name: '任务积分' })).toContainText('1,280 积分');
  await expect(page.getByRole('region', { name: 'Pro 权益' })).toContainText('1,500 / 2,000');
  await expect(page.getByRole('progressbar')).toHaveJSProperty('position', 0.75);
  const cards = page.getByRole('article');
  await expect(cards).toHaveCount(3);
  await expect(cards.first()).toContainText('200 积分');
  await expect(cards.nth(1).getByRole('button', { name: '已完成' })).toBeDisabled();
  await expect(cards.nth(1).getByRole('group', { name: '已获得' })).toContainText('125 积分');
  await expect(cards.nth(1).getByRole('button', { name: '去邀请' })).toBeVisible();
  await expect(cards.last()).toContainText('200 积分');
  await page.screenshot({ path: `test-results/rewards-overview-${test.info().project.name}.png` });
  await page.getByRole('link', { name: '全部任务' }).click();
  await expect(cards).toHaveCount(4);
  await page.getByRole('link', { name: '返回', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/rewards`);
  await page.getByRole('link', { name: '邀请成果' }).click();
  await expect(page).toHaveURL(`${base}/#/invitations`);
});

test('invalid Pro data is retryable independently and permanent Pro has no progress meter', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 });
  await mockAccount(page);
  await seedSession(page);
  let unavailable = true;
  await page.route('**/api/v1/user/reward-summary', route => route.fulfill({ json: envelope(unavailable
    ? { ...summary, proProgress: 'unknown' }
    : { ...summary, proProgress: '2050', pro: true, proUnlockedAt: '2026-12-04T00:00:00Z' }) }));
  await page.goto(`${base}/#/rewards`);
  const pro = page.getByRole('region', { name: 'Pro status' });
  await expect(pro.getByRole('alert')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Withdraw', exact: true })).toBeEnabled();
  await expect(page.getByRole('link', { name: 'All tasks' })).toBeVisible();
  unavailable = false;
  await pro.getByRole('button').click();
  await expect(pro).toContainText('Permanent');
  await expect(pro).toContainText('Task rewards ×2');
  await expect(pro.getByRole('progressbar')).toHaveCount(0);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.screenshot({ path: `test-results/rewards-active-${test.info().project.name}.png` });
  await page.route('**/api/v1/user/account-entries?*', route => route.fulfill({
    json: envelope({ entries: [], nextCursor: '' }),
  }));
  await page.getByRole('link', { name: 'View records' }).click();
  await expect(page).toHaveURL(`${base}/#/records?kind=task_points`);
  await expect(page.getByText('No account changes yet.')).toBeVisible();
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/rewards`);
});
