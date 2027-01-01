import { test, expect, type Page } from '@playwright/test';
import { mockAccount, seedSession, envelope, userIdx } from './auth-fixture';
const admin = 'http://127.0.0.1:5175';
const user = 'http://127.0.0.1:5173';
const taskIdx = '02234567890123456';
const versionIdx = '03234567890123456';
async function adminSession(page: Page) { const exp = Math.floor(Date.now() / 1000) + 259200; const token = `e30.${Buffer.from(JSON.stringify({ iss: 'dexwallet_test', aud: ['admin-user'], sub: userIdx, auth_version: 1, iat: exp - 259200, exp })).toString('base64url')}.test-signature`; await page.addInitScript(token => { if (!localStorage.getItem('dexwallet:admin:session'))
    localStorage.setItem('dexwallet:admin:session', JSON.stringify({ generation: 'ops-admin', token })); }, token); }
const current = { idx: userIdx, email: 'admin@example.com', status: 'active', mustChangePassword: false };
test('invitation filters retain the selected friend, inclusive UTC days and page on grant return', async ({ page }) => {
  await mockAccount(page);
  await seedSession(page);
  await page.clock.setFixedTime(new Date('2026-11-19T02:00:00Z'));
  await page.setViewportSize({ width: 320, height: 568 });
  const peerIdx = '08888888888888888';
  const totals = page.getByRole('region', { name: 'Lifetime totals' }).getByRole('definition');
  const expectedTotals = ['32', '41', '9007199254740993', '287'];
  await page.route('**/api/v1/user/reward-summary', route => route.fulfill({ json: envelope({
    firstCompleted: true, proProgress: '1000', pro: false, proUnlockedAt: '',
    friendCount: 32, assistanceCount: 41, assistancePoints: '9007199254740993', commissionPoints: '287',
  }) }));
  const entry = { grantIdx: versionIdx, peerIdx, peerNickname: 'Invited friend', reason: 'commission',
    points: '20', taskTitle: 'Older task', createdAt: '2026-11-15T23:59:59Z' };
  let wrong = false;
  await page.route(`**/api/v1/user/reward-grants/${versionIdx}`, route => route.fulfill({ json: envelope({
    idx: versionIdx, taskIdx, completionIdx: '04567890123456789', taskTitle: entry.taskTitle,
    reason: entry.reason, points: wrong ? '19' : entry.points, createdAt: entry.createdAt, rewardUsd: '0.00',
    proDelta: '0', proBefore: '1000', proAfter: '1000', wasPro: false, unlockedPro: false, voucherIdx: '06567890123456789',
  }) }));
  const queries: URLSearchParams[] = [];
  await page.route('**/api/v1/user/invitation-earnings?*', route => {
    const p = new URL(route.request().url()).searchParams;
    queries.push(p);
    const latest = { ...entry, taskTitle: 'New task', grantIdx: taskIdx };
    return route.fulfill({ json: envelope({ items: [p.get('before') ? entry : latest], nextCursor: p.get('before') ? '' : taskIdx }) });
  });
  await page.route('**/api/v1/user/referral-friends?*', route => route.fulfill({ json: envelope({
    items: [{ userIdx: peerIdx, nickname: 'Invited friend', boundAt: '2026-11-14T00:00:00Z' }], nextCursor: '',
  }) }));
  await page.goto(`${user}/#/invitations`);
  await expect(totals).toHaveText(expectedTotals);
  await expect(page.getByText('New task', { exact: true })).toBeVisible();
  expect(queries[0]?.get('limit')).toBe('3');
  await page.getByRole('link', { name: /View all/ }).click();
  await page.getByRole('button', { name: 'Next page' }).click();
  await expect(page.getByText('Older task', { exact: true })).toBeVisible();
  await expect(totals).toHaveText(expectedTotals);
  await page.getByRole('link', { name: 'Direct friends' }).click();
  await expect(page.getByRole('heading', { name: 'My friends' })).toBeVisible();
  await page.getByRole('link', { name: /Invited friend/ }).click();
  const edit = page.getByRole('button', { name: /Edit filters/ });
  await edit.click();
  await expect(page.getByRole('button', {name: peerIdx})).toBeVisible();
  await page.getByRole('button', { name: 'Referral commission' }).click();
  const start = page.getByRole('button', { name: /Choose start date/ });
  const end = page.getByRole('button', { name: /Choose end date/ });
  await start.click();
  await page.getByRole('button', { name: '2026-11-01' }).click();
  await end.click();
  await page.getByRole('button', { name: 'Previous month' }).click();
  await page.getByRole('button', { name: '2026-10-31' }).click();
  await expect(page.getByRole('alert')).toContainText('The end date must be on or after the start date.');
  const apply = page.getByRole('button', { name: 'Show results' });
  await expect(apply).toBeDisabled();
  await end.click();
  await page.getByRole('button', { name: 'Next month' }).click();
  await page.getByRole('button', { name: '2026-11-15' }).click();
  await apply.click();
  await expect.poll(() => queries.at(-1)?.get('from')).toBe('2026-11-01');
  expect(queries.at(-1)?.get('before')).toBe('');
  expect(queries.at(-1)?.get('friendIdx')).toBe(peerIdx);
  expect(queries.at(-1)?.get('to')).toBe('2026-11-15');
  expect(queries.at(-1)?.get('reason')).toBe('commission');
  await page.getByRole('button', { name: 'Next page' }).click();
  await expect(page.getByText('Older task', { exact: true })).toBeVisible();
  await expect(totals).toHaveText(expectedTotals);
  const result = page.getByRole('article').getByRole('link');
  await expect(result).toHaveAttribute('href', `#/reward-grants/${versionIdx}`);
  expect(await page.evaluate(() => document.querySelector('main')!.scrollWidth <= innerWidth)).toBe(true);
  const original = page.url();
  await result.click();
  await expect(page.getByRole('definition').filter({hasText:'Invited friend'})).toBeVisible();
  await expect(page.getByText('Credited at')).toBeVisible();
  await expect(page.getByText(/23:59 UTC/)).toBeVisible();
  await page.getByRole('link', { name: 'Back', exact: true }).click();
  await expect(page).toHaveURL(original);
  await expect(page.getByText('Older task', { exact: true })).toBeVisible();
  await expect(page.getByText(/2026-11-15/)).toBeVisible();
  expect(queries.at(-1)?.get('before')).toBe(taskIdx);
  wrong = true;
  await result.click();
  await expect(page.getByRole('alert')).toContainText('does not match');
  await expect(page.getByText(/\+19/)).toHaveCount(0);
  await page.getByRole('link', {name:'Back to earnings'}).click();
  await expect(page).toHaveURL(original);
  await page.getByRole('button', { name: 'Clear filters' }).click();
  await expect(page.getByText('New task', { exact: true })).toBeVisible();
  expect(queries.at(-1)?.get('friendIdx')).toBe('');
  expect(queries.at(-1)?.get('reason')).toBe('all');
  expect(queries.at(-1)?.get('before')).toBe('');
  await expect(totals).toHaveText(expectedTotals);
});
test('invitation counters open independent earnings filters and keep all-time amounts on an empty result', async ({ page }) => {
    await mockAccount(page);
    await seedSession(page);
    let summaries = 0;
    await page.addInitScript(() => localStorage.setItem('dexwallet:user:language', 'zh-CN'));
    await page.route('**/api/v1/user/reward-summary', route => {
        summaries++;
        return route.fulfill({ json: envelope({ firstCompleted: true, pro: true, proProgress: '2250', proUnlockedAt: '2026-01-01T00:00:00Z', friendCount: 10, assistanceCount: 6, assistancePoints: '1250', commissionPoints: '96' }) });
    });
    await page.route('**/api/v1/user/invitation-earnings?*', route => {
        const reason = new URL(route.request().url()).searchParams.get('reason');
        const item = { grantIdx: versionIdx, peerIdx: userIdx, peerNickname: '小明', reason: 'assistance', points: '150', taskTitle: '关注项目频道', createdAt: '2026-11-15T00:00:00Z' };
        return route.fulfill({ json: envelope({ items: reason === 'commission' ? [] : [item] }) });
    });
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(`${user}/#/invitations`);
    await expect(page.getByText('关注项目频道')).toBeVisible();
    const totals = page.getByRole('region', { name: '累计成果' }).getByRole('definition');
    await expect(totals).toHaveText(['10', '6', '1250', '96']);
    await page.screenshot({ path: `test-results/invitation-summary-zh-${test.info().project.name}.png` });
    const initialRequests = summaries;
    await page.getByRole('link', { name: '累计分成积分' }).click();
    await expect(page.getByText('没有符合条件的收益')).toBeVisible();
    await page.getByRole('link', { name: '有效助力次数' }).click();
    await expect(page.getByRole('heading', { name: '助力收益' })).toBeVisible();
    await expect(page.getByText('关注项目频道')).toBeVisible();
    await expect(totals).toHaveText(['10', '6', '1250', '96']);
    expect(summaries).toBe(initialRequests);
});
test('invitation filter drafts, bound friends, typed IDs and reset never silently replace applied results', async ({page}) => {
  await mockAccount(page);
  await seedSession(page);
  const friend = '08901234567890123';
  const helper = '07890123456789012';
  const queries: URLSearchParams[] = [];
  await page.route('**/api/v1/user/invitation-earnings?*', route => {
    queries.push(new URL(route.request().url()).searchParams);
    return route.fulfill({json: envelope({items:[]})});
  });
  await page.route('**/api/v1/user/referral-friends?*', route => {
    const next = new URL(route.request().url()).searchParams.get('before');
    return route.fulfill({json: envelope({items:[{
      userIdx: next ? friend : taskIdx, nickname: next ? 'Mika' : 'Robin', boundAt:'2026-11-04T00:00:00Z',
    }], nextCursor: next ? '' : taskIdx})});
  });
  await page.setViewportSize({width:320,height:568});
  await page.goto(`${user}/#/invitations`);
  await expect(page.getByRole('link', {name:'Complete your first task to start inviting'})).toHaveAttribute('href', '#/tasks');
  await page.getByRole('link',{name:'Successful assists received'}).click();
  await page.getByRole('button',{name:/Filter earnings/}).click();
  const apply = page.getByRole('button',{name:'Show results'});
  await expect(apply).toBeInViewport({ratio:1});
  await page.getByRole('button',{name:'All friends'}).click();
  await page.getByRole('button',{name:'Next page'}).click();
  await page.getByRole('button',{name:/Mika/}).click();
  await page.getByRole('button',{name:friend}).click();
  const input = page.getByRole('textbox',{name:'Friend ID'});
  await expect(input).toHaveValue(friend);
  await page.getByRole('button',{name:'Clear',exact:true}).click();
  await page.getByRole('button',{name:'0',exact:true}).click();
  await expect(input).toHaveValue('0');
  const useId = page.getByRole('button',{name:'Use this ID'});
  await expect(useId).toBeDisabled();
  await input.fill(helper);
  await useId.click();
  await apply.click();
  await expect.poll(() => queries.at(-1)?.get('friendIdx')).toBe(helper);
  expect(queries.at(-1)?.get('reason')).toBe('assistance');
  const filtered = page.url();
  const edit = page.getByRole('button',{name:/Edit filters/});
  await edit.click();
  await page.getByRole('button',{name:'Reset filters'}).click();
  await expect(page.getByRole('button',{name:'All friends'})).toBeVisible();
  await page.goBack();
  await expect(edit).toBeVisible();
  await expect(page).toHaveURL(filtered);
  await expect(page.getByText(helper)).toBeVisible();
  await edit.click();
  await page.getByRole('button',{name:helper}).click();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('button',{name:helper})).toBeVisible();
  await page.getByRole('button',{name:'Reset filters'}).click();
  await apply.click();
  await expect.poll(() => queries.at(-1)?.get('friendIdx')).toBe('');
  expect(queries.at(-1)?.get('reason')).toBe('all');
  await expect(page.getByText('No invitation earnings yet.')).toBeVisible();
});

test('invitation details ignore a saved source belonging to another account', async ({page}) => {
  await mockAccount(page);
  await seedSession(page);
  const entry = { grantIdx:versionIdx, peerIdx:taskIdx, peerNickname:'Old contact', taskTitle:'Channel task',
    reason:'assistance', points:'60', createdAt:'2026-11-18T23:00:00Z' };
  await page.route('**/api/v1/user/invitation-earnings?*',route=>route.fulfill({json:envelope({items:[entry]})}));
  await page.route(`**/api/v1/user/reward-grants/${versionIdx}`,route=>route.fulfill({json:envelope({
    idx:versionIdx, taskIdx, completionIdx:'04567890123456789', taskTitle:entry.taskTitle,
    reason:entry.reason, points:entry.points, createdAt:entry.createdAt, rewardUsd:'0.00',
    proDelta:'0', proBefore:'1000', proAfter:'1000', wasPro:false, unlockedPro:false, voucherIdx:'06567890123456789',
  })}));
  await page.goto(`${user}/#/invitations`);
  await page.getByRole('article').getByRole('link').click();
  await expect(page.getByRole('definition').filter({hasText:'Old contact'})).toBeVisible();
  await page.evaluate(() => {
    const saved = history.state;
    history.replaceState({...saved, usr: {...saved.usr, owner:'01234567890123457'}}, '');
  });
  await page.reload();
  await expect(page.getByRole('heading',{name:'Channel task'})).toBeVisible();
  await expect(page.getByText('Old contact')).toHaveCount(0);
  await expect(page.getByText('Source friend')).toHaveCount(0);
});
test('task draft recovers the same request after lost response and reload, publishes with revision', async ({ page }) => {
    await adminSession(page);
    let stored: Record<string, unknown> | undefined;
    const requests: Record<string, unknown>[] = [];
    let statuses = 0;
    await page.route('**/api/v1/admin/**', route => {
        const path = new URL(route.request().url()).pathname;
        const req = route.request();
        if (path.endsWith('/current'))
            return route.fulfill({ json: envelope(current) });
        if (path.endsWith('/task-drafts')) {
            const body = req.postDataJSON();
            requests.push(body);
            stored = { ...body, idx: taskIdx, status: 'draft', revision: 1 };
            return requests.length === 1 ? route.abort('failed') : route.fulfill({ json: envelope(stored) });
        }
        if (path.endsWith('/status')) {
            statuses++;
            expect(req.postDataJSON().expectedRevision).toBe(1);
            stored = { ...stored, status: 'active', revision: 2 };
            return route.fulfill({ json: envelope(stored) });
        }
        if (path.endsWith('/completions'))
            return route.fulfill({ json: envelope({ items: [], nextCursor: '' }) });
        return route.fulfill({ json: envelope({ items: stored ? [stored] : [], nextCursor: '', writable: true }) });
    });
    await page.goto(`${admin}/tasks`);
    await page.getByRole('button', { name: 'New draft' }).click();
    const form = page.locator('form');
    await form.getByLabel('Title', { exact: true }).fill('Mock follow');
    await form.getByLabel('Description', { exact: true }).fill('Local channel example');
    await form.getByLabel('Base points', { exact: true }).fill('9007199254740993');
    await form.getByLabel('Reason', { exact: true }).fill('Mock validation');
    await form.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.getByRole('button', { name: 'Retry original request' })).toBeVisible();
    await page.reload();
    await expect(page.getByRole('button', { name: 'Retry original request' })).toBeVisible();
    await expect(page.getByLabel('Title', { exact: true })).toBeDisabled();
    await page.getByRole('button', { name: 'Retry original request' }).click();
    await expect(page.getByRole('button', { name: 'Retry original request' })).toHaveCount(0);
    expect(requests).toHaveLength(2);
    expect(requests[1]).toEqual(requests[0]);
    expect(requests[0]?.basePoints).toBe('9007199254740993');
    await page.getByLabel('Reason', { exact: true }).fill('Publish sample');
    await page.getByRole('button', { name: 'Publish / resume' }).click();
    await expect(page.getByRole('button', { name: 'Pause', exact: true })).toBeVisible();
    expect(statuses).toBe(1);
    await expect(page.getByRole('link', { name: 'View activity' })).toHaveAttribute('href', '/audits?targetRealm=task&targetIdx=' + taskIdx);
    await page.getByRole('button', { name: 'Preview', exact: true }).click();
    await expect(page.getByLabel('Title', { exact: true })).toBeDisabled();
    await expect(page.getByRole('button', { name: 'Save', exact: true })).toHaveCount(0);
    await page.getByRole('button', { name: 'Completion records', exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Completion records' })).toBeVisible();
    await page.screenshot({ path: `test-results/task-operations-${test.info().project.name}.png`, fullPage: true });
});
test('draw version save stays paused until activation and stale control never retries silently', async ({ page }) => {
    await adminSession(page);
    let version: Record<string, unknown> | undefined;
    let active = '';
    let revision = 1;
    let controls = 0;
    let conflict = true;
    await page.route('**/api/v1/admin/**', route => {
        const path = new URL(route.request().url()).pathname;
        const request = route.request();
        if (path.endsWith('/current'))
            return route.fulfill({ json: envelope(current) });
        if (path.endsWith('/draw-versions') && request.method() === 'POST') {
            version = { ...request.postDataJSON(), idx: versionIdx };
            return route.fulfill({ json: envelope(version) });
        }
        if (path.endsWith('/draw-control')) {
            controls++;
            expect(request.postDataJSON().expectedRevision).toBe(revision);
            if (conflict) {
                conflict = false;
                revision++;
                return route.fulfill({ status: 409, json: { code: 'CONFLICT', message: 'Changed', traceId: 'ops' } });
            }
            active = request.postDataJSON().versionIdx;
            revision++;
        }
        return route.fulfill({ json: envelope({ items: version ? [version] : [], currentVersionIdx: active, revision, writable: true, nextCursor: '' }) });
    });
    await page.goto(`${admin}/draw-versions`);
    await page.getByRole('button', { name: 'Create version' }).click();
    const form = page.locator('form');
    await form.getByLabel('Version name (unique)').fill('browser_candidate');
    await form.getByLabel('Reason', { exact: true }).fill('Candidate verification');
    await form.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.getByRole('button', { name: 'Activate version' })).toBeVisible();
    expect(active).toBe('');
    expect(controls).toBe(0);
    await page.getByLabel('Reason', { exact: true }).fill('Activate candidate');
    await page.getByRole('button', { name: 'Activate version' }).click();
    await expect(page.locator('[role="alert"]')).toBeVisible();
    expect(controls).toBe(1);
    await page.getByRole('button', { name: 'Refresh', exact: true }).click();
    await page.getByRole('button', { name: 'Activate version' }).click();
    await expect(page.getByRole('button', { name: 'Activate version' })).toBeDisabled();
    expect(active).toBe(versionIdx);
    await expect(page.getByRole('link', { name: 'View activity' })).toHaveAttribute('href', '/audits?targetRealm=draw_version&targetIdx=' + versionIdx);
    await expect(page.getByRole('link', { name: 'View activation and pause history' })).toHaveAttribute('href', '/audits?action=set_draw_control');
    await page.getByRole('button', { name: 'Pause', exact: true }).click();
    await expect(page.getByRole('button', { name: 'Pause', exact: true })).toBeDisabled();
    expect(active).toBe('');
});

for (const sample of [
    {network: 'Solana', assetId: 'solana-devnet:sol', recipient: '8TvEi1cXCtMdkYdTruvxUNQNqBXyCkeiUMcFBUZYbH9r', signature: '4XiXjhvMfwj9v1TLZaheorDWX35DN12mhFYoa6sGKom2t9ptgkzw1ioQ2K5ayzFqsM9s3GfLZxyDZHGjFs4R2eWy', explorer: 'https://explorer.solana.com/tx/'},
    {network: 'Nile', assetId: 'tron-nile:trx', recipient: 'TDHZum2JgP2ZgfnveW9f3VM3UjaafdJXio', signature: 'ab'.repeat(32), explorer: 'https://nile.tronscan.org/#/transaction/'},
    {network: 'TON USDT', assetId: 'ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e', recipient: '0:' + '3'.repeat(64), signature: '12'.repeat(32), tonReceiptHash: '34'.repeat(32), explorer: 'https://testnet.tonviewer.com/transaction/'},
]) {
    test(`administrator can release the remaining ${sample.network} withdrawal fee for a platform failure`, async ({ page }) => {
        await adminSession(page);
        const order = { idx: taskIdx, assetId: sample.assetId, status: 'failure_review', recipient: sample.recipient,
            totalUsd: '5.00', feeQuantity: '0.000005', feeUsd: '0.02', txSignature: sample.signature, tonReceiptHash: sample.tonReceiptHash,
            failureActualFeeQuantity: '0.000005', failureActualFeeUsd: '0.02', failureHeldUsd: '0.02', failureReturnedUsd: '4.98' };
        const reviews: unknown[] = [];
        await page.route('**/api/v1/admin/**', route => {
            const path = new URL(route.request().url()).pathname;
            if (path.endsWith('/current')) return route.fulfill({ json: envelope(current) });
            if (path.endsWith('/withdrawals')) return route.fulfill({ json: envelope({ items: reviews.length ? [] : [{ order, userIdx }], nextCursor: '' }) });
            if (path.endsWith('/withdrawals/' + taskIdx + '/review') && route.request().method() === 'POST') {
                reviews.push(route.request().postDataJSON());
                return route.fulfill({ json: envelope({ ...order, status: 'failed' }) });
            }
            return route.abort();
        });
        await page.goto(admin + '/withdrawals');
        await page.getByRole('button', { name: 'Open application' }).click();
        const receipt = sample.tonReceiptHash ?? sample.signature;
        await expect(page.getByRole('link', {name: receipt})).toHaveAttribute('href', sample.explorer + receipt + (sample.network === 'Solana' ? '?cluster=devnet' : ''));
        if (sample.network === 'Nile') {
            await expect(page.getByText('TRON Nile · ' + order.recipient)).toBeVisible();
            await expect(page.getByText(/actual.*0.000005 TRX/i)).toBeVisible();
        }
        await expect(page.getByText(/\$0\.02.*\$4\.98/)).toBeVisible();
        const release = page.getByRole('button', { name: 'Platform fault · release fee' });
        await expect(release).toBeDisabled();
        await page.getByLabel('Review reason').fill('Platform caused the transfer failure');
        await release.click();
        await expect(page.getByRole('status')).toContainText('Failed withdrawal settled');
        expect(reviews).toEqual([{ decision: 'platform_fault', reason: 'Platform caused the transfer failure' }]);
        await expect(page.getByRole('button', { name: 'Open application' })).toHaveCount(0);
    });
}
