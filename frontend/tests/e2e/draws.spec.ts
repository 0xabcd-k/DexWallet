import { test, expect, type Page } from '@playwright/test';
import { envelope, mockAccount, seedSession } from './auth-fixture';
const base = 'http://127.0.0.1:5173';
const versionIdx = '04444444444444444';
const result = { idx: '03333333333333333', versionIdx, versionName: 'candidate_v1', costPoints: '100', prizeCode: 'ordinary_one', rewardUsd: '0.08', symbols: [1,5,6], voucherIdx: '05555555555555555', createdAt: '2026-11-15T00:00:00Z' };
const rules = ['ordinary_one','ordinary_two','ordinary_three','small','double','large','top'].map((code,i) => ({ code, rewardUsd: ['0.08','0.09','0.10','0.12','0.20','1.00','5.00'][i], weight: [1500,5000,3000,400,90,9,1][i], symbols: [[1,5,6],[1,1,5],[1,1,1],[2,2,2],[3,3,3],[4,4,4],[7,7,7]][i] }));
async function fixture(page: Page, points = 100) {
  await mockAccount(page); await seedSession(page);
  const state = { points, posted: 0, completed: false, versionIdx, keys: [] as string[] };
  await page.route('**/api/v1/user/draw-state', route => route.fulfill({ json: envelope({ available: true, versionIdx: state.versionIdx, versionName: 'candidate_v1', costPoints: '100', rtp: '0.95', prizes: rules, points: String(state.points), rewardUsd: state.completed ? '0.08' : '0.00' }) }));
  await page.route('**/api/v1/user/draws', route => { state.posted++; state.keys.push(route.request().postDataJSON().requestKey); state.points -= 100; state.completed = true; return route.fulfill({ json: envelope(result) }); });
  await page.route('**/api/v1/user/draws?*', route => route.fulfill({ json: envelope({ items: state.completed ? [result] : [], nextCursor: '' }) }));
  await page.route(`**/api/v1/user/draws/${result.idx}`, route => route.fulfill({ json: envelope(result) }));
  return state;
}
test.use({ viewport: { width: 390, height: 844 } });
const drawButton = (page: Page) => page.getByRole('button', { name: 'Draw once for 100 points' });
async function confirmDraw(page: Page) {
  await drawButton(page).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Confirm draw' }).click();
}

test('draws once, shows seven probabilities, and reopens the same settled record without drawing again', async ({ page }) => {
  const s = await fixture(page);
  await page.goto(`${base}/#/rewards`);
  await page.getByRole('link', { name: 'Points draw' }).click();
  await expect(page.getByRole('img', { name: 'Cherries · Lemon · Grapes' })).toBeVisible();
  await expect(page.getByText('$0.08 – $5.00')).toBeVisible();
  await page.getByRole('button', { name: 'Prize rules and probabilities' }).click();
  await expect(page.getByRole('row')).toHaveCount(8);
  await expect(page.getByText('0.01%', { exact: true })).toBeVisible();
  await expect(page.getByText(/RTP 95%/)).toBeVisible();
  await page.getByRole('button', { name: 'Close' }).click();
  await drawButton(page).click();
  const confirm = page.getByRole('dialog');
  await expect(confirm).toContainText('Spend 100 task points for one draw?');
  await expect(confirm.getByText('0', { exact: true })).toBeVisible();
  await confirm.getByRole('button', { name: 'Cancel' }).click();
  expect(s.posted).toBe(0);
  await confirmDraw(page);
  await expect(page.getByRole('button', { name: 'Revealing…' })).toBeDisabled();
  await expect(page.getByText('Draw settled', { exact: true })).toBeVisible();
  const machine = page.getByRole('region', { name: 'Fruit reels' });
  await expect(machine.getByRole('img', { name: 'Cherries · Orange · Apple' })).toBeVisible();
  await expect(machine).toContainText('+$0.08');
  await expect(drawButton(page)).toHaveCount(0);
  await expect(page.getByRole('link', { name: /Ordinary I/ })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.screenshot({ path: `test-results/draw-${test.info().project.name}.png` });
  await page.getByRole('link', { name: /All draws/ }).click();
  await page.getByRole('link', { name: /Ordinary I/ }).click();
  await expect(page).toHaveURL(`${base}/#/draws/${result.idx}`);
  await page.reload();
  await expect(page.getByRole('img', { name: 'Cherries · Orange · Apple' })).toBeVisible();
  await expect(page.getByRole('definition').first()).toHaveText('100');
  await expect(page.getByText('+$0.08')).toBeVisible();
  await expect(page.getByText('candidate_v1')).toBeVisible();
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/draw-history`);
  expect(s.posted).toBe(1);
});

test('a paused prize table still allows opening a past record from a later page', async ({ page }) => {
  const s = await fixture(page);
  await page.route('**/api/v1/user/draw-state', route => route.fulfill({ json: envelope({ available: false, points: '500', rewardUsd: '0.08', prizes: [], costPoints: '100' }) }));
  await page.route('**/api/v1/user/draws?*', route => {
    const params = new URL(route.request().url()).searchParams;
    return route.fulfill({ json: envelope({ items: [result], nextCursor: params.get('before') ? '' : result.idx }) });
  });
  await page.goto(`${base}/#/draws`);
  await expect(page.getByText(/Draws are not currently available/)).toBeVisible();
  await expect(drawButton(page)).toHaveCount(0);
  await page.getByRole('link', { name: 'View draw history' }).click();
  await page.getByRole('button', { name: 'Next page' }).click();
  await expect(page.getByRole('button', { name: 'First page' })).toBeVisible();
  const original = page.url();
  await page.getByRole('link', { name: /Ordinary I/ }).click();
  await expect(page.getByText('candidate_v1')).toBeVisible();
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(original);
  expect(s.posted).toBe(0);
});

test('reduced motion reveals a confirmed result directly, never while the request is in flight', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.addInitScript(() => localStorage.setItem('dexwallet:user:language', 'zh-CN'));
  const s = await fixture(page, 1280);
  let release!: () => void;
  const gate = new Promise<void>(resolve => { release = resolve; });
  await page.route('**/api/v1/user/draws', async route => { await gate; await route.fallback(); });
  await page.goto(`${base}/#/draws`);
  await expect(page.getByText('待抽取')).toBeVisible();
  await page.screenshot({ path: `test-results/draw-ready-zh-${test.info().project.name}.png` });
  await page.getByRole('button', { name: '100 积分转一次' }).click();
  await page.getByRole('button', { name: '确认抽一次' }).click();
  await expect(page.getByRole('button', { name: '正在核对结果…' })).toBeDisabled();
  await expect(page.getByRole('img', { name: '樱桃 · 柠檬 · 葡萄' })).toBeVisible();
  await expect(page.getByText('+$0.08')).toHaveCount(0);
  release();
  await expect(page.getByText('已开奖')).toBeVisible();
  await expect(page.getByRole('link', { name: /普通一档/ })).toBeVisible();
  await expect(page.getByRole('region', { name: '水果机' }).getByRole('img', { name: '樱桃 · 橙子 · 苹果' })).toBeVisible();
  await page.screenshot({ path: `test-results/draw-result-zh-${test.info().project.name}.png` });
  expect(s.posted).toBe(1);
});

test('insufficient points disables the draw and directs the user to tasks', async ({ page }) => {
  const s = await fixture(page, 37); await page.goto(`${base}/#/draws`);
  await expect(drawButton(page)).toHaveCount(0);
  await expect(page.getByRole('heading', { name: /Short by 63/ })).toBeVisible();
  await page.getByRole('link', { name: 'Earn points with tasks' }).click();
  await expect(page).toHaveURL(`${base}/#/tasks`);
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(`${base}/#/draws`);
  expect(s.posted).toBe(0);
});
test('lost response and reload retain the original key; a lookup miss never starts another draw', async ({ page }) => {
  const s = await fixture(page); let visible = false; let key = '';
  await page.route('**/api/v1/user/draws', route => { s.posted++; key = route.request().postDataJSON().requestKey; return route.abort('failed'); });
  await page.route('**/api/v1/user/draws/by-request/*', route => { expect(route.request().url()).toContain(key); return route.fulfill(visible ? { json: envelope(result) } : { status: 404, json: { code: 'NOT_FOUND', message: 'Not found', traceId: 'test' } }); });
  await page.goto(`${base}/#/draws`); await confirmDraw(page);
  await expect(page.getByRole('button', { name: 'Check original draw' })).toBeVisible(); await page.reload();
  await page.getByRole('button', { name: 'Check original draw' }).click(); await expect(page.getByRole('button', { name: 'Retry original draw' })).toBeVisible(); expect(s.posted).toBe(1);
  visible = true; await page.getByRole('button', { name: 'Check original draw' }).click();
  await expect(page.getByText('Draw settled', { exact: true })).toBeVisible(); expect(s.posted).toBe(1); await expect(page.getByRole('img', { name: 'Cherries · Orange · Apple' }).first()).toBeVisible();
});
test('a malformed response leaves the original request recoverable and retry sends the same key', async ({ page }) => {
  const s = await fixture(page);
  await page.route('**/api/v1/user/draws', route => {
    s.keys.push(route.request().postDataJSON().requestKey);
    return route.fulfill({ json: envelope(s.keys.length === 1 ? { ...result, symbols: [7, 7, 7] } : result) });
  });
  await page.goto(`${base}/#/draws`);
  await confirmDraw(page);
  await expect(page.getByRole('button', { name: 'Retry original draw' })).toBeVisible();
  await expect(page.getByText('Draw settled')).toHaveCount(0);
  await page.getByRole('button', { name: 'Retry original draw' }).click();
  await expect(page.getByText('Draw settled')).toBeVisible();
  expect(s.keys).toEqual([s.keys[0], s.keys[0]]);
});

test('a zero-weight prize does not raise the displayed reward range', async ({ page }) => {
  const s = await fixture(page);
  const prizes = rules.map(p => ({ ...p, weight: p.code === 'top' ? 0 : p.code === 'large' ? p.weight! + 1 : p.weight }));
  await page.route('**/api/v1/user/draw-state', route => route.fulfill({ json: envelope({
    available: true, versionIdx, versionName: 'no_top', costPoints: '100', rtp: '0.946', prizes, points: '123', rewardUsd: '0.00',
  }) }));
  await page.goto(`${base}/#/draws`);
  await expect(page.getByText('$0.08 – $1.00')).toBeVisible();
  await drawButton(page).click();
  await expect(page.getByRole('dialog').getByText('23', { exact: true })).toBeVisible();
  await expect(page.getByRole('dialog')).toContainText('no_top');
  expect(s.posted).toBe(0);
});

test('version changes require another explicit click after showing the new rules', async ({ page }) => {
  const s = await fixture(page); const newVersion = '06666666666666666';
  await page.route('**/api/v1/user/draws', route => { s.posted++; s.versionIdx = newVersion; return route.fulfill({ status: 409, json: { code: 'DRAW_VERSION_CHANGED', message: 'Changed', traceId: 'test' } }); });
  await page.route('**/api/v1/user/draws/by-request/*', route => route.fulfill({ status: 404, json: { code: 'NOT_FOUND', message: 'Missing', traceId: 'test' } }));
  await page.goto(`${base}/#/draws`); await confirmDraw(page);
  await expect(page.getByText('Prize rules changed.', { exact: false })).toBeVisible(); await expect(page.getByRole('button', { name: 'Draw once for 100 points' })).toBeEnabled(); expect(s.posted).toBe(1);
});
test('two tabs prepare a single pending draw and share its recovery', async ({ page, context }) => {
  const first = await fixture(page); const secondPage = await context.newPage(); const second = await fixture(secondPage);
  await page.route('**/api/v1/user/draws', route => { first.posted++; return route.abort('failed'); });
  await secondPage.route('**/api/v1/user/draws', route => { second.posted++; return route.abort('failed'); });
  await Promise.all([page.goto(`${base}/#/draws`), secondPage.goto(`${base}/#/draws`)]);
  await Promise.all([confirmDraw(page), confirmDraw(secondPage)]);
  await expect(page.getByRole('button', { name: 'Check original draw' })).toBeVisible(); await expect(secondPage.getByRole('button', { name: 'Check original draw' })).toBeVisible(); expect(first.posted + second.posted).toBe(1);
});
test('a concurrent balance decrease refreshes the shortfall after a definitive refusal', async ({ page }) => {
  const s = await fixture(page);
  await page.route('**/api/v1/user/draws', route => { s.posted++; s.points = 20; return route.fulfill({ status: 422, json: { code: 'INSUFFICIENT_BALANCE', message: 'Insufficient', traceId: 'test' } }); });
  await page.route('**/api/v1/user/draws/by-request/*', route => route.fulfill({ status: 404, json: { code: 'NOT_FOUND', message: 'Missing', traceId: 'test' } }));
  await page.goto(`${base}/#/draws`); await confirmDraw(page);
  await expect(page.getByRole('heading', { name: /Short by 80/ })).toBeVisible();
  await expect(drawButton(page)).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Retry original draw' })).toHaveCount(0); expect(s.posted).toBe(1);
});

test('a same-tier wrong amount stays pending and the original draw can be checked while paused', async ({ page }) => {
  const s = await fixture(page, 250);
  let key = '';
  await page.route('**/api/v1/user/draws', route => {
    s.posted++;
    key = route.request().postDataJSON().requestKey;
    return route.fulfill({ json: envelope({ ...result, rewardUsd: '5.00' }) });
  });
  await page.goto(`${base}/#/draws`);
  await confirmDraw(page);
  const lookup = page.getByRole('button', { name: 'Check original draw' });
  await expect(lookup).toBeVisible();
  await expect(page.getByText('+$5.00')).toHaveCount(0);
  await page.route('**/api/v1/user/draw-state', route => route.fulfill({ json: envelope({
    available: false, points: '150', rewardUsd: '0.08', prizes: [], costPoints: '100',
  }) }));
  await page.route(`**/api/v1/user/draws/by-request/${key}`, route => route.fulfill({ json: envelope(result) }));
  await page.reload();
  await lookup.click();
  const machine = page.getByRole('region', { name: 'Fruit reels' });
  await expect(machine).toContainText('+$0.08');
  await expect(machine).toContainText('150');
  await expect(page.getByRole('button', { name: 'Prize rules and probabilities' })).toHaveCount(0);
  await page.getByRole('link', { name: 'View draw record' }).click();
  await expect(page.getByText('candidate_v1')).toBeVisible();
  expect(s.posted).toBe(1);
});

test('short screens show the actions above Home and returning from confirmation never submits', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 568 });
  const s = await fixture(page, 1280);
  await page.goto(`${base}/#/rewards`);
  await page.getByRole('link', { name: 'Points draw' }).click();
  await expect(drawButton(page)).toBeInViewport({ ratio: 1 });
  await drawButton(page).click();
  const confirmation = page.getByRole('dialog');
  await expect(confirmation).toContainText('1,280');
  await expect(confirmation).toContainText('1,180');
  await expect(confirmation.getByRole('button', { name: 'Confirm draw' })).toBeInViewport({ ratio: 1 });
  await page.goBack();
  await expect(drawButton(page)).toBeEnabled();
  await expect(page).toHaveURL(`${base}/#/draws`);
  await page.getByRole('button', { name: 'Prize rules and probabilities' }).click();
  await expect(page.getByRole('row')).toHaveCount(8);
  await page.keyboard.press('Escape');
  await expect(drawButton(page)).toBeEnabled();
  expect(s.posted).toBe(0);
});
