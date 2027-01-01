import { test, expect, type Page } from '@playwright/test';
import { envelope, mockAccount, seedSession, userIdx } from './auth-fixture';
const base = 'http://127.0.0.1:5173';
const taskIdx = '03333333333333333'; const invitationIdx = '04444444444444444'; const completionIdx = '05555555555555555';
const task = { idx: taskIdx, kind: 'telegram_channel_follow', title: 'Reward sample', description: 'No real channel subscription needed.', requiredIdentity: 'telegram', startsAt: '2026-01-01T00:00:00Z', endsAt: '2027-01-01T00:00:00Z', eligibility: 'eligible', sample: true, claimAvailable: true, rewardsAvailable: true };
const firstGrant = { idx: '06666666666666666', taskIdx, completionIdx, taskTitle: task.title, reason: 'first_task', rewardUsd: '1.00', points: '0', proDelta: '1000', proBefore: '0', proAfter: '1000', wasPro: false, unlockedPro: false, voucherIdx: '07777777777777777', createdAt: '2026-11-14T00:00:00Z' };
const completed = { idx: completionIdx, taskIdx, taskTitle: task.title, mode: 'self', participantStage: 'first', completedAt: '2026-11-14T00:00:00Z', grants: [firstGrant] };
async function fixture(page: Page, help = false, loggedIn = true) {
  const account = await mockAccount(page); account.nickname = 'Alex Chen'; account.telegram = true;
  if (loggedIn) await seedSession(page);
  const state = { completed: false, stage: 'first', posts: 0, checks: 0, invitations: 0, identityRevision: 1, commission: '0', title: task.title, description: task.description, pro: false };
  const item = () => ({ ...task, title: state.title, description: state.description, eligibility: state.completed ? 'completed' : 'eligible', claimAvailable: !state.completed });
  await page.route('**/api/v1/user/tasks?*', route => route.fulfill({ json: envelope({ items: [item()], nextCursor: '' }) }));
  await page.route(`**/api/v1/user/tasks/${taskIdx}/invitation`, route => {
    state.invitations++;
    return route.fulfill({ json: envelope({ idx: invitationIdx, taskIdx, inviterIdx: userIdx, inviterNickname: account.nickname,
      inviterAvatarUrl: '', path: `/tasks/${taskIdx}?invitationIdx=${invitationIdx}`, startParam: `task_${invitationIdx}`, url: '', telegramUrl: '' }) });
  });
  await page.route(`**/api/v1/user/tasks/${taskIdx}`, route => route.fulfill({ json: envelope(item()) }));
  await page.route(`**/api/v1/user/task-invitations/${invitationIdx}`, route => route.fulfill({ json: envelope({ idx: invitationIdx, taskIdx, inviterIdx: '08888888888888888', inviterNickname: 'Inviter Jane', inviterAvatarUrl: '', path: 'https://untrusted.example/', startParam: `task_${invitationIdx}`, url: '', telegramUrl: '' }) }));
  await page.route(`**/api/v1/user/tasks/${taskIdx}/check`, route => { state.checks++; return route.fulfill({ json: envelope({ task: item(), outcome: 'member', checkedAt: '2026-11-14T00:00:00Z' }) }); });
  await page.route(`**/api/v1/user/tasks/${taskIdx}/claim-preview?*`, route => route.fulfill({ json: envelope({ task: item(), mode: help ? 'help' : 'self', participantStage: state.stage, taskRevision: 1, identityRevision: state.identityRevision, invitationIdx: help ? invitationIdx : '', inviterIdx: help ? '08888888888888888' : '', inviterNickname: help ? 'Inviter Jane' : '', rewardUsd: state.stage === 'first' ? '1.00' : '0.00', taskPoints: help || state.stage === 'first' ? '0' : state.pro ? '350' : '100', commissionPoints: state.commission, proDelta: state.stage === 'first' ? '1000' : '0', proProgress: state.stage === 'first' ? '0' : '1000', pro: state.pro, canInvite: state.stage === 'returning' }) }));
  await page.route(`**/api/v1/user/tasks/${taskIdx}/claim`, route => { state.posts++; state.completed = true; state.stage = 'returning'; return route.fulfill({ json: envelope({ ...completed, mode: help ? 'help' : 'self' }) }); });
  await page.route('**/api/v1/user/task-completions?*', route => route.fulfill({ json: envelope({ items: state.completed ? [completed] : [], nextCursor: '' }) }));
  await page.route(`**/api/v1/user/task-completions/${completionIdx}`, route => route.fulfill({ json: envelope(completed) }));
  return state;
}
async function verify(page: Page) {
  await page.getByRole('button', { name: 'Go', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Open Telegram to start' }).click();
  await expect(page.getByRole('button', { name: /Check and claim|Confirm help/ })).toHaveCount(0);
  await page.getByRole('button', { name: 'Check membership', exact: true }).click();
  await expect(page.getByText('Follow condition met', { exact: true })).toBeVisible();
}
test.use({ viewport: { width: 390, height: 844 } });
test('first claim settles reward cash and Pro without spendable points, then history survives reload', async ({ page }) => {
  const state = await fixture(page); await page.goto(`${base}/#/tasks/${taskIdx}`);
  const rewards = page.getByRole('group', { name: 'Estimated rewards for you' });
  await expect(rewards).toContainText('$1 Withdrawable rewards');
  await expect(rewards).toContainText('Pro +1,000');
  await expect(rewards).not.toContainText('Task points');
  await expect(page.getByRole('link', { name: 'Back', exact: true })).toHaveCount(0);
  await expect(page.getByRole('link', { name: 'Go to home', exact: true })).toBeVisible();
  await page.screenshot({ path: `test-results/task-poster-${test.info().project.name}.png` });
  await verify(page);
  await expect(page.getByText('Your first completed task awards $1', { exact: false })).toBeVisible();
  expect(state.posts).toBe(0);
  await page.getByRole('button', { name: 'Check and claim rewards', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Task completed and rewards settled' })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'First task reward' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Invite a friend to this task' })).toBeVisible();
  expect(state.posts).toBe(1);
  await expect(page.getByRole('heading', { name: 'Estimated rewards for you' })).toHaveCount(0);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.screenshot({ path: `test-results/task-claim-${test.info().project.name}.png`, fullPage: true });
  await page.reload();
  await expect(page.getByText('$1.00', { exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Check and claim rewards' })).toHaveCount(0);
  await page.getByRole('link', { name: 'My completed tasks' }).click();
  await expect(page.getByRole('heading', { name: 'Task completed and rewards settled' })).toBeVisible();
  expect(state.posts).toBe(1);
});
test('old help requires explicit consent and never claims on opening an invitation', async ({ page }) => {
  const state = await fixture(page, true); state.stage = 'returning';
  await page.route(`**/api/v1/user/tasks/${taskIdx}/claim`, route => { state.posts++; return route.fulfill({ json: envelope({ ...completed, mode: 'help', participantStage: 'returning', grants: [] }) }); });
  await page.goto(`${base}/#/tasks/${taskIdx}?invitationIdx=${invitationIdx}`);
  await expect(page.getByText('Helping Inviter Jane')).toBeVisible();
  await expect(page.getByRole('group', { name: 'Estimated rewards for you' })).toHaveCount(0);
  await page.screenshot({ path: `test-results/task-help-${test.info().project.name}.png` });
  await page.getByRole('button', { name: 'Go', exact: true }).click();
  await expect(page.getByRole('dialog')).toContainText('Your friend gets the task reward');
  await page.getByRole('button', { name: 'Close' }).click();
  expect(state.checks).toBe(0);
  await verify(page);
  await expect(page.getByText('Referral commission points', { exact: false })).toHaveCount(0);
  const button = page.getByRole('button', { name: 'Confirm help', exact: true });
  await expect(button).toBeDisabled(); expect(state.posts).toBe(0);
  await expect(page.getByText('Helping Inviter Jane')).toBeVisible();
  await page.getByRole('checkbox').check(); await button.click();
  await expect(page.getByText('Your help was completed and this attempt was used.', { exact: false })).toBeVisible();
  expect(state.posts).toBe(1);
});
test('first-task context changes require a fresh help confirmation', async ({ page }) => {
  const state = await fixture(page, true);
  await page.route(`**/api/v1/user/tasks/${taskIdx}/claim`, route => { state.posts++; state.stage = 'returning'; return route.fulfill({ status: 409, json: { code: 'TASK_CONTEXT_CHANGED', message: 'Changed', traceId: 'test' } }); });
  await page.route('**/api/v1/user/task-completions/by-request/*', route => route.fulfill({ status: 404, json: { code: 'NOT_FOUND', message: 'Not found', traceId: 'test' } }));
  await page.goto(`${base}/#/tasks/${taskIdx}?invitationIdx=${invitationIdx}`);
  await verify(page);
  await page.getByRole('checkbox').check(); await page.getByRole('button', { name: 'Confirm help and claim' }).click();
  await expect(page.getByRole('button', { name: 'Go', exact: true })).toBeVisible();
  await verify(page);
  await expect(page.getByRole('checkbox')).not.toBeChecked();
  await expect(page.getByRole('button', { name: 'Confirm help', exact: true })).toBeDisabled();
  await expect(page.getByText('The task reward goes to the inviter.', { exact: false })).toBeVisible();
  expect(state.posts).toBe(1);
});
test('lost response keeps the same request through reload and lookup misses', async ({ page }) => {
  const state = await fixture(page); let requestKey = ''; let visible = false;
  await page.route(`**/api/v1/user/tasks/${taskIdx}/claim`, route => { state.posts++; requestKey = (route.request().postDataJSON() as { requestKey: string }).requestKey; return route.abort('failed'); });
  await page.route('**/api/v1/user/task-completions/by-request/*', route => {
    expect(route.request().url()).toContain(requestKey);
    return route.fulfill(visible ? { json: envelope(completed) } : { status: 404, json: { code: 'NOT_FOUND', message: 'Not found', traceId: 'test' } });
  });
  await page.goto(`${base}/#/tasks/${taskIdx}`); await verify(page); await page.getByRole('button', { name: 'Check and claim rewards' }).click();
  await expect(page.getByRole('button', { name: 'Check original result' })).toBeVisible();
  await page.reload(); await page.getByRole('button', { name: 'Check original result' }).click();
  await expect(page.getByText('A previous claim needs checking.', { exact: false })).toBeVisible();
  expect(state.posts).toBe(1); visible = true;
  await page.getByRole('button', { name: 'Check original result' }).click();
  await expect(page.getByRole('heading', { name: 'Task completed and rewards settled' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Check original result' })).toHaveCount(0);
  expect(state.posts).toBe(1);
});
test('task invitation landing resolves a specific task without automatically claiming', async ({ page }) => {
  const state = await fixture(page, true);
  await page.goto(`${base}/#/task-invitations/${invitationIdx}`);
  await expect(page).toHaveURL(new RegExp(`/tasks/${taskIdx}\\?invitationIdx=${invitationIdx}$`));
  await expect(page.getByText('Helping Inviter Jane')).toBeVisible();
  await expect(page.getByRole('group', { name: 'Estimated rewards for you' })).toContainText('Pro +1,000');
  await page.getByRole('button', { name: 'Go', exact: true }).click();
  const modal = page.getByRole('dialog');
  await expect(modal).toContainText('direct referrer');
  const box = await modal.boundingBox();
  expect(box?.width).toBeCloseTo(350, 0);
  expect(box?.x).toBeCloseTo(20, 0);
  await expect(modal.getByRole('button', { name: 'Open Telegram to start' })).toBeInViewport({ ratio: 1 });
  await page.screenshot({ path: `test-results/task-requirements-${test.info().project.name}.png` });
  await page.getByRole('button', { name: 'Close' }).click();
  await expect(page.getByRole('button', { name: 'Confirm help and claim' })).toHaveCount(0);
  expect(state.posts).toBe(0);
  expect(state.checks).toBe(0);
});

test('a self invitation drops the invitation context and uses ordinary task points', async ({ page }) => {
  const state = await fixture(page); state.stage = 'returning';
  await page.goto(`${base}/#/tasks/${taskIdx}?invitationIdx=${invitationIdx}`);
  await expect(page).toHaveURL(new RegExp(`/tasks/${taskIdx}$`));
  await expect(page.getByRole('group', { name: 'Estimated rewards for you' })).toContainText('100 Task points');
  await expect(page.getByText('Helping Inviter Jane')).toHaveCount(0);
  expect(state.posts).toBe(0);
});

test('a helper commission is separate and only shown at confirmation', async ({ page }) => {
  const state = await fixture(page, true); state.stage = 'returning'; state.commission = '12';
  await page.goto(`${base}/#/tasks/${taskIdx}?invitationIdx=${invitationIdx}`);
  await expect(page.getByText('Helping Inviter Jane')).toBeVisible();
  await expect(page.getByText(/commission/i)).toHaveCount(0);
  await verify(page);
  await expect(page.getByText('Referral commission points +12')).toBeVisible();
  expect(state.posts).toBe(0);
});

test('a shared task survives sign-in without starting or claiming it', async ({ page }) => {
  const state = await fixture(page, true, false);
  await page.goto(`${base}/#/task-invitations/${invitationIdx}`);
  await page.getByLabel('Email', { exact: true }).fill('Alice@example.com');
  await page.getByRole('button', { name: 'Send code', exact: true }).click();
  await page.getByLabel('Verification code', { exact: true }).fill('123456');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page.getByText('Helping Inviter Jane')).toBeVisible();
  await expect(page.getByRole('link', { name: 'Back', exact: true })).toHaveCount(0);
  expect(state.checks).toBe(0);
  expect(state.posts).toBe(0);
});

test('an invalid invitation offers a deliberate switch to the ordinary task', async ({ page }) => {
  const state = await fixture(page);
  await page.route(`**/api/v1/user/tasks/${taskIdx}/claim-preview?invitationIdx=${invitationIdx}`, route => route.fulfill({
    status: 409, json: { code: 'TASK_INVITATION_INVALID', message: 'Invalid invitation', traceId: 'test' },
  }));
  await page.goto(`${base}/#/tasks/${taskIdx}?invitationIdx=${invitationIdx}`);
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Go', exact: true })).toHaveCount(0);
  await page.getByRole('link', { name: 'Open this task for myself' }).click();
  await expect(page.getByRole('button', { name: 'Go', exact: true })).toBeVisible();
  expect(state.posts).toBe(0);
});

test.describe('Chinese tasks', () => {
  test.use({ locale: 'zh-CN' });
  test('a Pro task uses the quoted points once and the invitation is scoped to the selected task', async ({ page }) => {
    const state = await fixture(page);
    state.stage = 'returning';
    state.pro = true;
    state.title = '关注 Telegram 频道';
    state.description = '加入项目频道，了解最新活动和任务。';
    await page.goto(`${base}/#/tasks`);
    const row = page.getByRole('article').filter({ hasText: state.title });
    await expect(row).toContainText('350 积分');
    await expect(row).toContainText('Pro ×2');
    await row.screenshot({ path: `test-results/task-row-zh-${test.info().project.name}.png` });
    await row.getByRole('button', { name: '去邀请' }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog).toContainText(state.title);
    await expect(dialog.getByRole('textbox')).toHaveValue(`${base}/#/tasks/${taskIdx}?invitationIdx=${invitationIdx}`);
    await page.screenshot({ path: `test-results/task-share-zh-${test.info().project.name}.png` });
    expect(state.posts).toBe(0);
  });
  test('the poster and requirements use the actual task and a simulated Telegram return', async ({ page }) => {
    const state = await fixture(page, true);
    state.title = '关注 Telegram 频道';
    state.description = '加入项目频道，了解最新活动和任务。';
    await page.goto(`${base}/#/tasks/${taskIdx}?invitationIdx=${invitationIdx}`);
    await expect(page.getByText('正在帮助 Inviter Jane')).toBeVisible();
    await expect(page.getByText('$1 待提现奖励')).toBeVisible();
    await page.screenshot({ path: `test-results/task-poster-zh-${test.info().project.name}.png` });
    await page.getByRole('button', { name: 'Go', exact: true }).click();
    await expect(page.getByRole('dialog', { name: state.title })).toContainText(state.description);
    await page.screenshot({ path: `test-results/task-requirements-zh-${test.info().project.name}.png` });
    await page.getByRole('button', { name: '打开 Telegram 去完成' }).click();
    await expect(page.getByRole('button', { name: '检查关注状态' })).toBeVisible();
    expect(state.checks).toBe(0);
    expect(state.posts).toBe(0);
  });
});

test('rewards links to the poster, keeps an unchecked return and shows only the settled amount on completion', async ({ page }) => {
  const state = await fixture(page);
  await page.goto(`${base}/#/rewards`);
  const row = page.getByRole('article').filter({ hasText: task.title });
  await expect(row.getByRole('group', { name: 'Estimated rewards for you' })).toContainText('Pro +1,000');
  await expect(row.getByRole('button', { name: 'Invite' })).toHaveCount(0);
  await row.getByRole('link', { name: 'Start task' }).click();
  await page.getByRole('button', { name: 'Go', exact: true }).click();
  await page.getByRole('button', { name: 'Open Telegram to start' }).click();
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/rewards`);
  await row.getByRole('link', { name: 'Check and claim' }).click();
  const check = page.getByRole('button', { name: 'Check membership', exact: true });
  await expect(check).toBeVisible();
  expect(state.checks).toBe(0);
  expect(state.posts).toBe(0);
  await check.click();
  await page.getByRole('button', { name: 'Check and claim rewards' }).click();
  await expect(page.getByRole('heading', { name: 'First task reward' })).toBeVisible();
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(row.getByRole('button', { name: 'Completed' })).toBeDisabled();
  const earned = row.getByRole('group', { name: 'Earned' });
  await expect(earned).toContainText('$1');
  await expect(earned).toContainText('Pro +1,000');
  await expect(earned).not.toContainText('points');
  await expect(row.getByRole('button', { name: 'Invite' })).toBeVisible();
  expect(state.invitations).toBe(0);
  expect(state.checks).toBe(1);
  expect(state.posts).toBe(1);
  await row.screenshot({ path: `test-results/task-row-completed-${test.info().project.name}.png` });
});

test('a binding change invalidates a return and a completed identity with no personal receipt has no estimated award', async ({ page }) => {
  const state = await fixture(page);
  await page.goto(`${base}/#/tasks`);
  await page.getByRole('link', { name: 'Start task' }).click();
  await page.getByRole('button', { name: 'Go', exact: true }).click();
  await page.getByRole('button', { name: 'Open Telegram to start' }).click();
  state.identityRevision++;
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page.getByRole('group', { name: 'Estimated rewards for you' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Start task' })).toBeVisible();
  state.completed = true;
  await page.route('**/api/v1/user/task-completions?*', route => route.fulfill({ json: envelope({ items: [], nextCursor: '' }) }));
  const loaded = page.waitForResponse(response => response.url().includes('/task-completions?'));
  await page.reload();
  await loaded;
  await expect(page.getByRole('button', { name: 'Completed' })).toBeDisabled();
  await expect(page.getByRole('group')).toHaveCount(0);
  expect(state.posts).toBe(0);
});

test('task invitations are only created on demand and the copied link opens the same task for the invitee', async ({ page, browser }) => {
  const state = await fixture(page);
  state.stage = 'returning';
  await page.addInitScript(() => Object.defineProperty(navigator, 'clipboard', {
    value: { writeText: async (text: string) => { document.body.dataset.copied = text; } },
  }));
  await page.goto(`${base}/#/tasks?before=02222222222222222`);
  await expect(page.getByRole('group', { name: 'Estimated rewards for you' })).toContainText('100 points');
  await page.getByRole('link', { name: 'Start task' }).click();
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/tasks?before=02222222222222222`);
  const invite = page.getByRole('button', { name: 'Invite', exact: true });
  await expect(invite).toBeVisible();
  expect(state.invitations).toBe(0);
  await invite.click();
  const modal = page.getByRole('dialog', { name: 'Task invitation link' });
  await expect(modal).toContainText(task.title);
  await modal.getByRole('button', { name: 'Copy link' }).click();
  await expect(modal.getByRole('button', { name: 'Copied' })).toBeVisible();
  const shared = await page.locator('body').getAttribute('data-copied');
  expect(shared).toBe(`${base}/#/tasks/${taskIdx}?invitationIdx=${invitationIdx}`);
  expect(state.invitations).toBe(1);
  expect(state.posts).toBe(0);
  const guest = await browser.newPage({ locale: 'en-US' });
  try {
    const recipient = await fixture(guest, true);
    await guest.goto(shared!);
    await expect(guest.getByText('Helping Inviter Jane')).toBeVisible();
    await expect(guest.getByRole('button', { name: 'Go', exact: true })).toBeVisible();
    expect(recipient.checks).toBe(0);
    expect(recipient.posts).toBe(0);
  } finally { await guest.close(); }
  await modal.getByRole('link', { name: 'Invitation results' }).click();
  await expect(page).toHaveURL(`${base}/#/invitations`);
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/tasks?before=02222222222222222`);
  await expect(invite).toBeVisible();
  expect(state.invitations).toBe(1);
});

test('copy failure in task details keeps a selectable invitation link and does not create a second invitation', async ({ page }) => {
  const state = await fixture(page);
  state.stage = 'returning';
  await page.addInitScript(() => Object.defineProperty(navigator, 'clipboard', { value: undefined }));
  await page.goto(`${base}/#/tasks/${taskIdx}`);
  await page.getByRole('button', { name: 'Invite a friend to this task' }).click();
  const modal = page.getByRole('dialog', { name: 'Task invitation link' });
  await modal.getByRole('button', { name: 'Copy link' }).click();
  await expect(modal.getByRole('status')).toContainText('manually');
  await expect(modal.getByRole('textbox')).toHaveValue(`${base}/#/tasks/${taskIdx}?invitationIdx=${invitationIdx}`);
  await modal.getByRole('button', { name: 'Close' }).click();
  await expect(page.getByRole('button', { name: 'Go', exact: true })).toBeVisible();
  expect(state.invitations).toBe(1);
  expect(state.checks).toBe(0);
});

test('a late receipt can be checked after the task closes, even from another task', async ({ page }) => {
  const state = await fixture(page);
  const otherIdx = '02222222222222222';
  let key = '';
  let mismatched = true;
  await page.route(`**/api/v1/user/tasks/${taskIdx}/claim`, route => {
    state.posts++;
    key = route.request().postDataJSON().requestKey;
    return route.abort('failed');
  });
  await page.route('**/api/v1/user/task-completions/by-request/*', route => {
    expect(route.request().url()).toContain(key);
    return route.fulfill({ json: envelope(mismatched
      ? { ...completed, grants: [{ ...firstGrant, taskIdx: otherIdx }] }
      : completed) });
  });
  await page.goto(`${base}/#/tasks/${taskIdx}`);
  await verify(page);
  await page.getByRole('button', { name: 'Check and claim rewards' }).click();
  const lookup = page.getByRole('button', { name: 'Check original result' });
  await expect(lookup).toBeEnabled();
  await page.route(`**/api/v1/user/tasks/${taskIdx}`, route => route.abort('failed'));
  await page.reload();
  await lookup.click();
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(page.getByRole('heading', { name: 'First task reward' })).toHaveCount(0);
  await page.screenshot({ path: `test-results/task-unknown-${test.info().project.name}.png` });
  mismatched = false;
  state.stage = 'returning';
  state.completed = true;
  await page.goto(`${base}/#/tasks/${otherIdx}`);
  await expect(page.getByRole('link', { name: 'Open original task' })).toHaveAttribute('href', `#/tasks/${taskIdx}`);
  await lookup.click();
  await expect(page.getByRole('heading', { name: 'First task reward' })).toBeVisible();
  await page.getByRole('button', { name: 'Invite a friend to this task' }).click();
  await expect(page.getByRole('textbox')).toHaveValue(`${base}/#/tasks/${taskIdx}?invitationIdx=${invitationIdx}`);
  expect(state.posts).toBe(1);
  expect(state.invitations).toBe(1);
});

test('only a check for the selected task can open confirmation and only settled amounts reach the record', async ({ page }) => {
  const state = await fixture(page);
  state.stage = 'returning';
  let checks = 0;
  await page.route(`**/api/v1/user/tasks/${taskIdx}/check`, route => route.fulfill({ json: envelope({
    task: ++checks === 1 ? { ...task, idx: '02222222222222222' } : task,
    outcome: 'member', checkedAt: '2026-11-14T00:00:00Z',
  }) }));
  const receipt = { ...completed, participantStage: 'returning', grants: [
    { ...firstGrant, reason: 'own_task', rewardUsd: '0.00', points: '125', proDelta: '125', proBefore: '1000', proAfter: '1125' },
  ] };
  await page.route(`**/api/v1/user/tasks/${taskIdx}/claim`, route => {
    state.posts++;
    return route.fulfill({ json: envelope(receipt) });
  });
  await page.route(`**/api/v1/user/task-completions/${completionIdx}`, route => route.fulfill({ json: envelope(receipt) }));
  const list = `${base}/#/tasks?before=02222222222222222`;
  await page.goto(list);
  await page.getByRole('link', { name: 'Start task' }).click();
  const go = page.getByRole('button', { name: 'Go', exact: true });
  await go.click();
  await page.mouse.click(8, 10);
  await expect(page.getByRole('dialog')).toHaveCount(0);
  expect(checks).toBe(0);
  await go.click();
  await page.getByRole('button', { name: 'Open Telegram to start' }).click();
  const check = page.getByRole('button', { name: 'Check membership', exact: true });
  await check.click();
  await expect(page.getByRole('alert')).toBeVisible();
  const claim = page.getByRole('button', { name: 'Check and claim rewards' });
  await expect(claim).toHaveCount(0);
  await check.click();
  await expect(page.getByText('★ 100', { exact: true })).toBeVisible();
  await page.screenshot({ path: `test-results/task-ready-${test.info().project.name}.png` });
  await claim.click();
  await expect(page.getByText('★ 125', { exact: true })).toBeVisible();
  await expect(page.getByText('★ 100', { exact: true })).toHaveCount(0);
  await page.getByRole('link', { name: 'View completion record' }).click();
  await expect(page).toHaveURL(`${base}/#/task-completions/${completionIdx}`);
  await expect(page.getByText('★ 125', { exact: true })).toBeVisible();
  await expect(claim).toHaveCount(0);
  await expect(page.getByRole('link', { name: 'Back to rewards' })).toHaveAttribute('href', '#/rewards');
  const back = page.getByRole('link', { name: 'Back', exact: true });
  await back.click();
  await expect(page).toHaveURL(`${base}/#/tasks/${taskIdx}`);
  await back.click();
  await expect(page).toHaveURL(list);
  expect(state.posts).toBe(1);
});
