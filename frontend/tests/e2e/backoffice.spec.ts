import { generateKeyPairSync } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { test, expect, type Page } from '@playwright/test';
import type { AdminExceptionItem, AdminReviewItem, ManagedMerchantData, MerchantOrderExportRow, AccountEntry, ManagedUserDetails, AdminTreasuryData, TreasuryMove, AdminChainUsdData, AdminReceiptReconciliationData, AdminReconciliationData, AdminChannelHealthData, AdminDeliveryData, AdminPaymentReviewData, AdminWorkbenchData, AdminWorkbenchItem, MerchantDashboardData, MerchantIntegrationData, MerchantFundsData, MerchantStatementItem, SolSettlementData, MerchantOnboardingData, SettlementAddressVersion, MerchantAPICredentialData, MerchantOrderData } from '../../packages/api-contract/src/platform';
import { envelope, mockAccount, seedSession, userIdx } from './auth-fixture';

function token(realm: string, version: number) {
  const exp = Math.floor(Date.now() / 1000) + 259200;
  return `e30.${Buffer.from(JSON.stringify({ iss: 'dexwallet_test', aud: [`${realm}-user`], sub: userIdx, auth_version: version, iat: exp - 259200, exp })).toString('base64url')}.test-signature`;
}
const emptyDashboard: MerchantDashboardData = {
  state: 'active', merchantIdx: userIdx, displayName: 'Paper Shop', reason: '', asOf: Date.UTC(2026, 11, 22, 8, 30),
  orderCount: 0, todayPaidCount: 0, todayPaidUsd: '0.00', openCount: 0, processingCount: 0, refundingCount: 0,
  refundingUsd: '0.00', attentionCount: 0, refundHeldUsd: '0.00', settlementHeldUsd: '0.00', availableUsd: '0.00',
};

const emptyIntegration: MerchantIntegrationData = {
  checkoutReturn: { targetUrl: '', allowedUrls: [], version: 0 },
  state: 'active', displayName: 'Paper Shop', reason: '', currentVersion: 0, latestVersion: 0, addresses: [],
  balancePaymentsEnabled: true,
  credential: { merchantIdx: userIdx, canManage: true, state: 'none', version: 0, fingerprint: '', audience: 'local:merchant_api' },
  webhook: { available: false, version: 0, endpoint: '', publicKey: '', audience: '', testState: 'none', testCreatedAt: 0 },
};

const emptyWorkbench: AdminWorkbenchData = {
  asOf: Date.UTC(2026, 11, 22, 8, 30), review: 0, payment: 0, refund: 0, settlement: 0, delivery: 0, items: [],
};

const balanced: AdminReconciliationData = {
  asOf: emptyWorkbench.asOf, availableUsd: '9007199254740993.01', heldUsd: '1.00', rewardUsd: '0.25',
  payableUsd: '12.50', refundHeldUsd: '0.00', settlementHeldUsd: '10.00',
  user: 0, merchant: 0, document: 0, voucher: 0, items: [],
};

async function mockBackoffice(page: Page, realm: string) {
  const state = {
    version: 1,
    mustChangePassword: true,
    password: 'Temporary-password-123',
    failures: 0,
    loseCreateReply: false,
    merchants: [] as {
      idx: string;
      email: string;
      status: string;
      mustChangePassword: boolean;
    }[],
  };
  await page.route(`**/api/v1/${realm}/**`, async (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname.split(`/${realm}`)[1];
    const input = req.postDataJSON() ?? {};
    const fail = (status: number, code: string) =>
      route.fulfill({
        status,
        json: { code, message: 'test error', traceId: 'backoffice-test' },
      });
    const ok = (data: unknown) => route.fulfill({ json: envelope(data) });
    const issue = () => {
      const raw = token(realm, state.version);
      return route.fulfill({
        headers: { 'X-Access-Token': raw },
        json: envelope({
          accessToken: raw,
          userIdx,
          expiresAt: JSON.parse(
            Buffer.from(raw.split('.')[1]!, 'base64url').toString(),
          ).exp,
        }),
      });
    };
    if (path === '/auth/code') {
      if (input.password !== state.password) {
        state.failures++;
        return fail(400, 'AUTH_PROOF_INVALID');
      }
      return ok({
        challenge: 'a'.repeat(64),
        expiresAt: Math.floor(Date.now() / 1000) + 300,
      });
    }
    if (path === '/auth/login') {
      if (input.password !== state.password || input.code !== '123456') {
        state.failures++;
        return fail(400, 'AUTH_PROOF_INVALID');
      }
      return issue();
    }
    let claims;
    try {
      claims = JSON.parse(
        Buffer.from(
          req.headers().authorization!.split('.')[1]!,
          'base64url',
        ).toString(),
      );
    } catch {
      return fail(401, 'UNAUTHENTICATED');
    }
    if (
      claims.auth_version !== state.version ||
      claims.aud[0] !== `${realm}-user`
    )
      return fail(401, 'UNAUTHENTICATED');
    if (realm === 'merchant' && path === '/dashboard') return ok(emptyDashboard);
    if (realm === 'merchant' && path === '/integration') return ok(emptyIntegration);
    if (path === '/current')
      return ok({
        idx: userIdx,
        email: `${realm}@example.com`,
        status: 'active',
        mustChangePassword: state.mustChangePassword,
      });
    if (path === '/password') {
      if (input.oldPassword !== state.password)
        return fail(400, 'AUTH_PROOF_INVALID');
      state.password = input.password;
      state.mustChangePassword = false;
      state.version++;
      return issue();
    }
    if (state.mustChangePassword) return fail(403, 'PERMISSION_DENIED');
    if (realm === 'admin' && path === '/reconciliation') return ok(balanced);
    if (realm === 'admin' && path === '/channel-health') return ok({ asOf: emptyWorkbench.asOf, rateSource: 'none', channels: [] });
    if (realm === 'admin' && path === '/workbench') return ok({ ...emptyWorkbench, items: [] });
    if (path === '/accounts') return ok({ items: state.merchants });
    if (path === '/merchants') {
      const row = {
        idx: '01234567890123457',
        email: input.email,
        status: 'active',
        mustChangePassword: true,
      };
      state.merchants.push(row);
      if (state.loseCreateReply) return fail(500, 'INTERNAL_ERROR');
      return ok(row);
    }
    if (path === '/audits') return ok({ state: 'ready', hasMore: false, limit: 50, items: [{
      id: 1, actorRealm: 'admin', actorIdx: userIdx, action: 'change_status',
      targetRealm: 'merchant', targetIdx: userIdx, targetEmail: 'shop@example.com',
      beforeValue: 'active', afterValue: 'disabled', reason: 'manual reason',
      result: 'success', traceId: 'audit-test', createdAt: 1700000000,
    }] });
    return fail(404, 'NOT_FOUND');
  });
  return state;
}
for (const [realm, port] of [
  ['admin', 5175],
  ['merchant', 5174],
] as const) {
  test(`${realm}: password plus email code, forced change, persistence and logout`, async ({
    page,
  }) => {
    const state = await mockBackoffice(page, realm);
    await page.goto(`http://127.0.0.1:${port}/settings`);
    await expect(
      page.getByRole('heading', {
        name: realm === 'admin' ? 'Platform sign in' : 'Merchant sign in',
      }),
    ).toBeVisible();
    await page
      .getByLabel('Email', { exact: true })
      .fill(`${realm}@example.com`);
    await page.getByLabel('Password', { exact: true }).fill('wrong-password');
    await page
      .getByRole('button', { name: 'Verify password and send code' })
      .click();
    await expect(page.getByRole('alert')).toBeVisible();
    await expect(page.getByLabel('Email verification code')).toHaveCount(0);
    await page.getByLabel('Password', { exact: true }).fill(state.password);
    await page
      .getByRole('button', { name: 'Verify password and send code' })
      .click();
    await page.getByLabel('Email verification code').fill('000000');
    await page.getByRole('button', { name: 'Sign in', exact: true }).click();
    await expect(page.getByRole('alert')).toBeVisible();
    await page.getByLabel('Email verification code').fill('123456');
    await page.getByRole('button', { name: 'Sign in', exact: true }).click();
    await expect(
      page.getByText(
        'Change your temporary password before using backoffice features.',
      ),
    ).toBeVisible();
    await page.getByLabel('Current password').fill(state.password);
    await page.getByLabel('New password').fill('Changed-password-456');
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.getByRole('status')).toHaveText('Saved.');
    await expect(
      page.getByText(
        'Change your temporary password before using backoffice features.',
      ),
    ).toHaveCount(0);
    await page.reload();
    await expect(
      page.getByRole('heading', { name: 'Settings', exact: true }),
    ).toBeVisible();
    expect(state.failures).toBe(2);
    await expect(
      page.getByRole('button', { name: /all devices/i }),
    ).toHaveCount(0);
    if (realm === 'admin') {
      await page.goto(`http://127.0.0.1:${port}/accounts`);
      await page
        .getByRole('button', { name: 'Create merchant account' })
        .click();
      await page.getByLabel('Email', { exact: true }).fill('new@example.com');
      await page.getByLabel('Temporary password').fill('New-merchant-password');
      await page.getByLabel('Reason', { exact: true }).fill('onboard');
      await page.getByRole('button', { name: 'Confirm', exact: true }).click();
      await expect(
        page.getByRole('cell', { name: 'new@example.com' }),
      ).toBeVisible();
      expect(state.merchants).toHaveLength(1);
      await page.goto(`http://127.0.0.1:${port}/audits`);
      await expect(
        page.getByRole('heading', { name: 'Activity log' }),
      ).toBeVisible();
      await page.goto(`http://127.0.0.1:${port}/settings`);
    }
    await page.getByRole('button', { name: 'Sign out', exact: true }).click();
    await page.reload();
    await expect(
      page.getByRole('button', { name: 'Verify password and send code' }),
    ).toBeVisible();
  });
  test(`${realm}: wrong-audience saved credential and external return path are rejected`, async ({
    page,
  }) => {
    await mockBackoffice(page, realm);
    await page.addInitScript(
      ({ realm, raw }) =>
        localStorage.setItem(
          `dexwallet:${realm}:session`,
          JSON.stringify({ generation: 'seed', token: raw }),
        ),
      { realm, raw: token(realm === 'admin' ? 'merchant' : 'admin', 1) },
    );
    await page.goto(
      `http://127.0.0.1:${port}/login?returnTo=https://example.com/`,
    );
    await expect(
      page.getByRole('button', { name: 'Verify password and send code' }),
    ).toBeVisible();
    await page
      .getByLabel('Email', { exact: true })
      .fill(`${realm}@example.com`);
    await page
      .getByLabel('Password', { exact: true })
      .fill('Temporary-password-123');
    await page
      .getByRole('button', { name: 'Verify password and send code' })
      .click();
    await page.getByLabel('Email verification code').fill('123456');
    await page.getByRole('button', { name: 'Sign in', exact: true }).click();
    await expect(page).toHaveURL(`http://127.0.0.1:${port}/settings`);
  });
}

test('admin: uncertain create result guides verification and audit states follow language', async ({ page }) => {
  const state = await mockBackoffice(page, 'admin');
  state.mustChangePassword = false;
  state.loseCreateReply = true;
  await page.addInitScript(raw => localStorage.setItem('dexwallet:admin:session',
    JSON.stringify({ generation: 'seed', token: raw })), token('admin', 1));
  await page.goto('http://127.0.0.1:5175/accounts');
  await page.getByRole('button', { name: 'Create merchant account' }).click();
  await page.getByLabel('Email', { exact: true }).fill('uncertain@example.com');
  await page.getByLabel('Temporary password').fill('New-password-123');
  await page.getByLabel('Reason', { exact: true }).fill('onboard');
  await page.getByRole('button', { name: 'Confirm', exact: true }).click();
  await expect(page.getByRole('alert')).toContainText('Check the current state or sign in again before retrying');
  await page.getByRole('button', { name: 'Cancel', exact: true }).click();
  await page.getByRole('button', { name: 'Try again', exact: true }).click();
  await expect(page.getByRole('cell', { name: 'uncertain@example.com' })).toBeVisible();
  expect(state.merchants).toHaveLength(1);
  await page.goto('http://127.0.0.1:5175/audits');
  await page.getByRole('button', { name: 'Expand row' }).click();
  await expect(page.getByText('Before: Active', { exact: true })).toBeVisible();
  await expect(page.getByText('After: Disabled', { exact: true })).toBeVisible();
  await page.getByRole('combobox', { name: 'Language' }).selectOption('zh-CN');
  await expect(page.getByText('变更前: 正常', { exact: true })).toBeVisible();
  await expect(page.getByText('变更后: 已禁用', { exact: true })).toBeVisible();
  await expect(page.getByText('操作原因: manual reason', { exact: true })).toBeVisible();
});

test('admin audit filters keep the first record boundary and export only the applied scope', async ({ page }) => {
  await openAdminSession(page);
  const queries: URLSearchParams[] = [];
  const row = {
    id: 87, actorRealm: 'admin', actorIdx: userIdx, action: 'assign_limit_plan', targetRealm: 'user',
    targetIdx: userIdx, targetEmail: '', beforeValue: 'Default', afterValue: '', reason: '  =SUM(2,3) "review"',
    result: 'unknown', traceId: 'audit-x', createdAt: 1700000000,
  };
  let tooMany = false;
  await page.route('**/api/v1/admin/audits?*', route => {
    const p = new URL(route.request().url()).searchParams;
    queries.push(p);
    if (p.get('mode') === 'export') return route.fulfill({ json: envelope({
      state: tooMany ? 'too_many' : 'ready', hasMore: false, limit: 1000, items: tooMany ? [] : [row],
    }) });
    if (p.get('traceId') === 'broken') return route.fulfill({ status: 500, json: { ...envelope(null), code: 'INTERNAL_ERROR' } });
    const second = p.get('page') === '2';
    return route.fulfill({ json: envelope({ state: 'ready', limit: 50, hasMore: !second, items: [
      second ? { ...row, id: 37, traceId: 'audit-y', reason: 'second page' } : row,
    ] }) });
  });
  const scope = { targetRealm: 'user', targetIdx: userIdx, action: 'assign_limit_plan' };
  await page.goto('http://127.0.0.1:5175/audits?' + new URLSearchParams(scope));
  await expect(page.getByRole('cell', { name: 'Outcome unknown' })).toBeVisible();
  await expect(page.getByLabel('Target idx', { exact: true })).toHaveValue(userIdx);
  await expect(page.getByRole('combobox', { name: 'Action', exact: true })).toHaveValue('assign_limit_plan');
  await page.getByLabel('Actor type').selectOption('admin');
  await page.getByLabel('Actor idx').fill(userIdx);
  await page.getByRole('combobox', { name: 'Result', exact: true }).selectOption('unknown');
  await page.getByLabel('Activity from (UTC)').fill('2023-11-14');
  await page.getByLabel('Activity through (UTC)').fill('2023-11-14');
  const generate = page.getByRole('button', { name: 'Export results (CSV)' });
  await expect(generate).toHaveCount(0);
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  await expect(generate).toBeEnabled();
  const filters = { ...scope, actorRealm: 'admin', actorIdx: userIdx, result: 'unknown', fromDate: '2023-11-14', toDate: '2023-11-14' };
  expect(Object.fromEntries(queries.at(-1)!)).toEqual({ ...filters, page: '1' });
  const next = page.getByRole('button', { name: 'Next', exact: true });
  await next.click();
  await expect(page.getByRole('button', { name: 'Previous', exact: true })).toBeEnabled();
  await expect(next).toBeDisabled();
  await page.getByRole('button', { name: 'Expand row' }).click();
  await expect(page.getByText('Reason: second page')).toBeVisible();
  expect(Object.fromEntries(queries.at(-1)!)).toEqual({ ...filters, page: '2', throughId: '87' });
  await generate.click();
  const download = page.waitForEvent('download');
  await page.getByRole('link', { name: 'Download CSV (1)' }).click();
  const csv = await readFile((await (await download).path())!, 'utf8');
  expect(Object.fromEntries(queries.at(-1)!)).toEqual({ ...filters, page: '1', throughId: '87', mode: 'export' });
  expect(csv).toContain("\"'  =SUM(2,3) \"\"review\"\"\"");
  expect(csv).toContain('2023-11-14 22:13:20 UTC');
  expect(csv).toContain('audit-x');
  expect(csv).toContain('Outcome unknown');
  tooMany = true;
  await generate.click();
  await expect(page.getByText('More than 1000 records match.', { exact: false })).toBeVisible();
  await expect(page.getByRole('link', { name: /Download CSV/ })).toHaveCount(0);
  await page.getByRole('link', { name: 'View activity for this request' }).click();
  await expect(page.getByLabel('Trace ID', { exact: true })).toHaveValue('audit-y');
  await expect(generate).toBeEnabled();
  expect(Object.fromEntries(queries.at(-1)!)).toEqual({ traceId: 'audit-y', page: '1' });
  await page.getByLabel('Trace ID', { exact: true }).fill('broken');
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(generate).toHaveCount(0);
  await expect(page.getByRole('cell', { name: 'Outcome unknown' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Reset filters' }).click();
  await expect(generate).toBeEnabled();
  expect(Object.fromEntries(queries.at(-1)!)).toEqual({ page: '1' });
});

test('administrator creates an immutable plan and assigns it with previous plan and reason', async ({ page }) => {
  const state = await mockBackoffice(page, 'admin'); state.mustChangePassword = false;
  await page.addInitScript(({ token, idx }) => { localStorage.setItem('dexwallet:admin:session', JSON.stringify({ generation: 'plan-test', token })); }, { token: token('admin', 1), idx: userIdx });
  const initial = { idx: '01111111111111111', name: 'Default', minAmount: '0.01', maxAmount: '100.00', dailyOutgoingLimit: '500.00' };
  const plans = [initial]; let current = initial; let assignment: unknown;
  const resetAt = '2027-01-01T00:00:00Z';
  const policy = () => ({ plan: current, usedToday: '400.00', remainingToday: current.idx === initial.idx ? '100.00' : '200.00', resetAt, restrictedUntil: '' });
  await page.route('**/api/v1/admin/transfer-limit-plans/preview', route => {
    const input = route.request().postDataJSON();
    expect(input.basePlanIdx).toBe(initial.idx);
    expect(input.candidate).toEqual({ name: 'Reviewed', minAmount: '0.01', maxAmount: '100.00', dailyOutgoingLimit: '600.00' });
    return route.fulfill({ json: envelope({ basePlan: initial, baseUserCount: 27, candidate: input.candidate }) });
  });
  await page.route('**/api/v1/admin/users/*/transfer-limit-plan/preview?*', route => {
    expect(new URL(route.request().url()).searchParams.get('planIdx')).toBe(plans[1]!.idx);
    return route.fulfill({ json: envelope({ current: policy(), proposed: plans[1], remainingAfter: '200.00', maxBefore: '100.00', maxAfter: '100.00' }) });
  });
  await page.route('**/api/v1/admin/transfer-limit-plans*', route => {
    if (route.request().method() === 'GET') return route.fulfill({ json: envelope({ plans, defaultPlan: initial, hasMore: false }) });
    const input = route.request().postDataJSON(); expect(input.requestKey.length).toBeGreaterThanOrEqual(16);
    const plan = { idx: '02222222222222222', name: input.name, minAmount: input.minAmount, maxAmount: input.maxAmount, dailyOutgoingLimit: input.dailyOutgoingLimit }; plans.push(plan);
    return route.fulfill({ json: envelope(plan) });
  });
  await page.route('**/api/v1/admin/users/lookup', route => {
    expect(route.request().postDataJSON()).toEqual({ by: 'idx', value: userIdx });
    return route.fulfill({ json: envelope(managedPayer) });
  });
  await page.route('**/api/v1/admin/users/*/account-entries*', route => route.fulfill({ json: envelope({ entries: [], nextCursor: '' }) }));
  await page.route('**/api/v1/admin/users/*/transfer-limit-plan', route => {
    if (route.request().method() === 'PUT') { assignment = route.request().postDataJSON(); current = plans[1]!; }
    return route.fulfill({ json: envelope(policy()) });
  });
  await page.goto('http://127.0.0.1:5175/limits');
  await page.getByLabel('Plan name', { exact: true }).fill('Reviewed'); await page.getByLabel('Daily outgoing limit (USD)').fill('600.00');
  const publish = page.getByRole('button', { name: 'Confirm creation' });
  await expect(publish).toHaveCount(0);
  await page.getByRole('button', { name: 'Validate and preview' }).click();
  await expect(page.getByText('27 users currently have the baseline plan.', { exact: false })).toBeVisible();
  expect(plans).toHaveLength(1);
  await publish.click();
  await expect(page.getByText('Created Reviewed ·', { exact: false })).toBeVisible();
  expect(current).toEqual(initial);
  await page.getByRole('button', { name: 'Compare limits' }).click();
  await expect(page.getByRole('row', { name: /Daily outgoing limit/ })).toContainText('600.00');
  await expect(page.getByRole('listitem').filter({ hasText: 'Reviewed ·' }).getByRole('link', { name: 'View activity' }))
    .toHaveAttribute('href', '/audits?targetRealm=limit_plan&targetIdx=' + plans[1]!.idx);
  await page.getByRole('link', { name: 'Product users', exact: true }).click(); await page.getByLabel('Account ID', { exact: true }).fill(userIdx); await page.getByRole('button', { name: 'Search', exact: true }).click();
  const panel = page.locator('section').filter({ has: page.getByRole('heading', { name: 'User transfer limits', exact: true }) }).last();
  await panel.getByRole('combobox').selectOption(plans[1]!.idx); await panel.getByLabel('Reason', { exact: true }).fill('Reviewed user activity');
  await expect(panel.getByText('Used today 400.00', { exact: false })).toBeVisible();
  await expect(panel.getByRole('row', { name: /Remaining today/ })).toContainText('200.00');
  expect(assignment).toBeUndefined();
  await panel.getByRole('button', { name: 'Confirm assignment', exact: true }).click();
  await expect(panel.getByRole('link', { name: 'View assignment history' }))
    .toHaveAttribute('href', '/audits?targetRealm=user&targetIdx=' + userIdx + '&action=assign_limit_plan');
  await expect(panel.getByText('remaining 200.00 USD', { exact: false })).toBeVisible(); expect(assignment).toEqual({ planIdx: plans[1]!.idx, expectedPlanIdx: initial.idx, expectedUsedToday: '400.00', expectedResetAt: resetAt, reason: 'Reviewed user activity' });
});

test('limit plan validation, baseline changes and unknown creation reuse the exact reviewed amounts', async ({ page }) => {
  await openAdminSession(page);
  const initial = { idx: '01234567890123450', name: 'Standard', minAmount: '0.10', maxAmount: '85.00', dailyOutgoingLimit: '420.00' };
  const other = { ...initial, idx: '01234567890123451', name: 'Higher', dailyOutgoingLimit: '9007199254740993.01' };
  const requests: Record<string, string>[] = [];
  await page.route('**/api/v1/admin/transfer-limit-plans*', route => {
    if (route.request().method() === 'GET') return route.fulfill({ json: envelope({ plans: [other, initial], defaultPlan: initial, hasMore: false }) });
    const input = route.request().postDataJSON();
    requests.push(input);
    if (requests.length === 1) return route.abort();
    return route.fulfill({ json: envelope({ ...input, idx: '01234567890123452' }) });
  });
  await page.route('**/api/v1/admin/transfer-limit-plans/preview', route => {
    const body = route.request().postDataJSON();
    if (body.candidate.maxAmount === '0.01') {
      return route.fulfill({ status: 400, json: { code: 'INVALID_ARGUMENT', message: 'bad', traceId: 'preview' } });
    }
    return route.fulfill({ json: envelope({ basePlan: body.basePlanIdx === initial.idx ? initial : other, baseUserCount: 4,
      candidate: { ...body.candidate, name: body.candidate.name.trim() } }) });
  });
  await page.goto('http://127.0.0.1:5175/limits');
  const max = page.getByLabel('Per-transfer maximum (USD)', { exact: true });
  const validate = page.getByRole('button', { name: 'Validate and preview' });
  const publish = page.getByRole('button', { name: 'Confirm creation' });
  await expect(max).toHaveValue('85.00');
  await page.getByLabel('Plan name', { exact: true }).fill('  Exact  ');
  await max.fill('0.01');
  await validate.click();
  await expect(page.getByRole('alert')).toContainText('Check the name');
  await expect(publish).toHaveCount(0);
  await max.fill('10.00');
  await validate.click();
  await expect(publish).toBeEnabled();
  await max.fill('11.00');
  await expect(publish).toHaveCount(0);
  await validate.click();
  await expect(publish).toBeEnabled();
  await page.getByRole('button', { name: 'Use as baseline and copy amounts' }).click();
  await expect(publish).toHaveCount(0);
  await expect(page.getByLabel('Daily outgoing limit (USD)', { exact: true })).toHaveValue(other.dailyOutgoingLimit);
  await validate.click();
  await publish.click();
  await expect(max).toBeDisabled();
  await page.getByRole('button', { name: 'Retry original creation' }).click();
  await expect(page.getByText('Created Exact ·', { exact: false })).toBeVisible();
  expect(requests).toHaveLength(2);
  expect(requests[0]).toEqual(requests[1]);
  expect(requests[0]).toMatchObject({ name: 'Exact', dailyOutgoingLimit: other.dailyOutgoingLimit, maxAmount: '85.00' });
});

test('limit plan impact distinguishes a small remainder, exhausted quota and stale usage', async ({ page }) => {
  await openAdminSession(page);
  const standard = { idx: '01234567890123450', name: 'Standard', minAmount: '0.01', maxAmount: '80.00', dailyOutgoingLimit: '100.00' };
  const small = { ...standard, name: 'Small', idx: '01234567890123451', minAmount: '10.00', dailyOutgoingLimit: '85.00' };
  const exhausted = { ...small, name: 'Tight', idx: '01234567890123452', dailyOutgoingLimit: '80.00' };
  const current = { plan: standard, usedToday: '80.00', remainingToday: '20.00', resetAt: '2027-01-01T00:00:00Z',
    restrictedUntil: '', merchantPaymentRestricted: true };
  let writes = 0;
  await page.route('**/api/v1/admin/users/lookup', r => r.fulfill({ json: envelope(managedPayer) }));
  await page.route('**/api/v1/admin/users/*/account-entries*', r => r.fulfill({ json: envelope({ entries: [], nextCursor: '' }) }));
  await page.route('**/api/v1/admin/transfer-limit-plans*', r => r.fulfill({ json: envelope({ plans: [standard, small, exhausted], defaultPlan: standard, hasMore: false }) }));
  await page.route('**/api/v1/admin/users/*/transfer-limit-plan', r => {
    if (r.request().method() === 'GET') return r.fulfill({ json: envelope(current) });
    writes++;
    current.usedToday = '81.00'; current.remainingToday = '19.00';
    return r.fulfill({ status: 409, json: { code: 'CONFLICT', message: 'usage', traceId: 'plan' } });
  });
  await page.route('**/api/v1/admin/users/*/transfer-limit-plan/preview?*', r => {
    const partial = new URL(r.request().url()).searchParams.get('planIdx') === small.idx;
    return r.fulfill({ json: envelope({ current, proposed: partial ? small : exhausted,
      remainingAfter: partial ? '5.00' : '0.00', maxBefore: '20.00', maxAfter: '0.00' }) });
  });
  await page.goto('http://127.0.0.1:5175/users');
  await page.getByLabel('Account ID', { exact: true }).fill(userIdx);
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  const panel = page.locator('section').filter({ has: page.getByRole('heading', { name: 'User transfer limits', exact: true }) }).last();
  const pick = panel.getByRole('combobox');
  const confirm = panel.getByRole('button', { name: 'Confirm assignment' });
  await pick.selectOption(small.idx);
  await expect(panel.getByRole('alert')).toContainText('below the new minimum');
  await expect(panel.getByText('Merchant payments remain restricted.')).toBeVisible();
  await expect(panel.getByRole('row', { name: /Maximum now/ })).toContainText('0.00');
  await pick.selectOption(exhausted.idx);
  await expect(panel.getByRole('alert')).toContainText('meets or exceeds');
  await expect(confirm).toBeDisabled();
  await panel.getByLabel('Reason', { exact: true }).fill('Smaller plan');
  await confirm.click();
  await expect(panel.getByRole('alert')).toContainText('Refresh and review');
  await expect(confirm).toBeDisabled();
  await panel.getByRole('button', { name: 'Refresh plan and usage' }).click();
  await expect(panel.getByText('Used today 81.00', { exact: false })).toBeVisible();
  await expect(pick).toHaveValue('');
  await expect(confirm).toBeDisabled();
  expect(writes).toBe(1);
});

const managedPayer: ManagedUserDetails = {
  restrictions: { revision: 0, scopes: [] },
  idx: userIdx, nickname: 'Payer', status: 'active', createdAt: Date.UTC(2026, 10, 1),
  email: 'owner@example.com', telegramId: '9007199254740993', telegramUsername: 'book_reader',
  restrictedUntil: Date.UTC(2027, 1, 1), proProgress: '2010', proUnlockedAt: Date.UTC(2026, 11, 1),
  completedTasks: 8, directReferrals: 2, parentIdx: '01234567890123459',
  accounts: [
    { kind: 'usd_balance', unit: 'USD', balance: '9007199254740993.01', heldBalance: '0.02', totalBalance: '9007199254740993.03' },
    { kind: 'reward_usd', unit: 'USD', balance: '1.00', heldBalance: '0.00', totalBalance: '1.00' },
    { kind: 'task_points', unit: 'POINT', balance: '250', heldBalance: '0', totalBalance: '250' },
  ],
};

test('managed user search keeps exact identities, scopes activity and confirms the selected account', async ({ page }) => {
  await openAdminSession(page);
  const profile = { ...managedPayer };
  let changed = false;
  await page.route('**/api/v1/admin/users/lookup', route => {
    expect(route.request().method()).toBe('POST');
    const body = route.request().postDataJSON();
    if (body.by === 'email') return route.fulfill({ status: 404, json: { code: 'NOT_FOUND', traceId: 'detached', message: 'missing' } });
    expect(body).toEqual(changed ? { by: 'idx', value: userIdx } : { by: 'telegram', value: managedPayer.telegramId });
    return route.fulfill({ json: envelope(profile) });
  });
  await page.route('**/api/v1/admin/users/*/transfer-limit-plan', route => route.fulfill({ json: envelope({
    plan: { name: 'Standard', idx: '01234567890123457', minAmount: '0.01', maxAmount: '100.00', dailyOutgoingLimit: '500.00' },
    usedToday: '10.00', remainingToday: '490.00', resetAt: '2027-01-31T00:00:00Z', restrictedUntil: '2027-02-01T00:00:00Z',
  }) }));
  await page.route('**/api/v1/admin/transfer-limit-plans*', route => route.fulfill({ json: envelope({ plans: [] }) }));
  const row: AccountEntry = { kind: 'usd_balance', unit: 'USD', idx: '01234567890123455', activity: 'posted',
    balanceAfter: '80.00', voucherIdx: '01234567890123456', businessIdx: '01234567890123457', action: 'post',
    businessType: 'merchant_refund', direction: 'in', amount: '12.50', createdAt: '2026-12-01T10:20:30Z', balancePart: 'available' };
  await page.route('**/api/v1/admin/users/*/account-entries*', route => {
    const { pathname, searchParams } = new URL(route.request().url());
    expect(pathname).toContain('/users/' + userIdx + '/');
    if (searchParams.has('kind')) {
      expect(searchParams.get('kind')).toBe('task_points');
      expect(searchParams.has('before')).toBe(false);
      return route.fulfill({ json: envelope({ entries: [], nextCursor: '' }) });
    }
    const earlier = searchParams.get('before') === row.idx;
    const entry = earlier ? { ...row, businessType: 'payment', direction: 'out', balanceAfter: '67.50' } : row;
    return route.fulfill({ json: envelope({ entries: [entry], nextCursor: earlier ? '' : row.idx }) });
  });
  await page.route('**/api/v1/admin/user/status', route => {
    expect(route.request().postDataJSON()).toEqual({ idx: userIdx, status: 'disabled', reason: 'Support review' });
    changed = true;
    profile.status = 'disabled';
    return route.fulfill({ json: envelope({ idx: userIdx, nickname: 'Payer', status: profile.status }) });
  });
  await page.goto('http://127.0.0.1:5175/users');
  await page.getByLabel('Find by').selectOption('telegram');
  await page.getByLabel('Telegram user ID', { exact: true }).fill(managedPayer.telegramId!);
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.getByText('9007199254740993 · @book_reader')).toBeVisible();
  await expect(page.getByText('9007199254740993.01 USD')).toBeVisible();
  await expect(page.getByText(/2010 · Unlocked/)).toBeVisible();
  const entries = page.getByRole('region', { name: 'Account activity' });
  await expect(entries.getByText('+12.50 USD')).toBeVisible();
  await page.screenshot({ path: `test-results/managed-user-${test.info().project.name}.png`, fullPage: true });
  await entries.getByRole('button', { name: 'Next' }).click();
  await expect(entries.getByText('−12.50 USD')).toBeVisible();
  await entries.getByRole('button', { name: 'Task points' }).click();
  await expect(entries.getByText('No entries for this account')).toBeVisible();
  const access = page.locator('section.bo-form').filter({ hasText: 'Account access' });
  const disable = access.getByRole('button', { name: 'Disable' });
  await expect(disable).toBeDisabled();
  await access.getByLabel('Reason').fill('Support review');
  await disable.click();
  await expect(access.getByText('Disable user ' + userIdx + '?')).toBeVisible();
  expect(changed).toBe(false);
  await access.getByRole('button', { name: 'Confirm' }).click();
  await expect(access.getByRole('button', { name: 'Enable' })).toBeVisible();
  await expect(page.getByText(/Payments are restricted/)).toBeVisible();
  await page.getByLabel('Find by').selectOption('email');
  await expect(entries).toHaveCount(0);
  await page.getByLabel('Email', { exact: true }).fill('detached@example.com');
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(page.getByText('owner@example.com')).toHaveCount(0);
  await expect(access).toHaveCount(0);
  expect(page.url()).not.toContain('detached');

  await page.route('**/api/v1/admin/reconciliation?*', route => route.fulfill({ json: envelope({
    ...balanced, user: 1, items: [{ kind: 'user_held', idx: userIdx, recordedUsd: '0.02', expectedUsd: '0.01', differenceUsd: '0.01' }],
  }) }));
  await page.getByRole('link', { name: 'USD reconciliation', exact: true }).click();
  await page.locator('main').getByRole('link', { name: userIdx, exact: true }).click();
  await expect(page.getByLabel('Account ID', { exact: true })).toHaveValue(userIdx);
  await expect(access.getByRole('button', { name: 'Enable' })).toBeVisible();
  await expect(entries.getByText('+12.50 USD')).toBeVisible();
});

test('managed user restrictions require confirmation and refresh after a concurrent change', async ({ page }) => {
  await openAdminSession(page);
  const profile = { ...managedPayer };
  await page.route('**/api/v1/admin/users/lookup', route => {
    expect(route.request().postDataJSON()).toEqual({ by: 'idx', value: userIdx });
    return route.fulfill({ json: envelope(profile) });
  });
  await page.route('**/api/v1/admin/users/*/account-entries*', route => route.fulfill({ json: envelope({ entries: [], nextCursor: '' }) }));
  await page.route('**/api/v1/admin/transfer-limit-plans*', route => route.fulfill({ json: envelope({ plans: [] }) }));
  await page.route('**/api/v1/admin/users/*/transfer-limit-plan', route => route.fulfill({ json: envelope({
    plan: { name: 'Standard', idx: '01234567890123457', minAmount: '0.01', maxAmount: '100.00', dailyOutgoingLimit: '500.00' },
    usedToday: '0.00', remainingToday: '500.00', resetAt: '2027-01-31T00:00:00Z', restrictedUntil: '',
  }) }));
  let writes = 0;
  await page.route('**/api/v1/admin/users/' + userIdx + '/transaction-restrictions', route => {
    const revision = writes++;
    expect(route.request().method()).toBe('PUT');
    expect(route.request().postDataJSON()).toEqual({
      scope: 'withdrawal', operation: revision === 0 ? 'restrict' : 'restore', revision, reason: 'Review ' + revision,
    });
    if (revision === 1) {
      profile.restrictions = { revision: 2, scopes: ['withdrawal', 'transfer'] };
      return route.fulfill({ status: 409, json: { code: 'CONFLICT', traceId: 'concurrent', message: 'conflict' } });
    }
    profile.restrictions = { revision: revision + 1, scopes: [revision === 0 ? 'withdrawal' : 'transfer'] };
    return route.fulfill({ json: envelope(profile.restrictions) });
  });
  await page.goto('http://127.0.0.1:5175/users');
  await page.getByLabel('Account ID', { exact: true }).fill(userIdx);
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  const panel = page.getByRole('region', { name: 'Transaction restrictions' });
  const withdrawal = panel.getByRole('button', { name: /USD withdrawals/ });
  const transfer = panel.getByRole('button', { name: /Personal USD transfers/ });
  async function change(revision: number) {
    await withdrawal.click();
    const review = panel.getByRole('button', { name: 'Review change' });
    await expect(review).toBeDisabled();
    await panel.getByLabel('Reason for this restriction change').fill('Review ' + revision);
    await review.click();
    expect(writes).toBe(revision);
    await panel.getByRole('button', { name: revision === 0 ? 'Confirm restriction' : 'Confirm restoration' }).click();
  }
  await change(0);
  await expect(withdrawal).toContainText('Restricted');
  await expect(transfer).toContainText('Unrestricted');
  await change(1);
  await panel.getByRole('button', { name: 'Check user restrictions again' }).click();
  await expect(transfer).toContainText('Restricted');
  await change(2);
  await expect(withdrawal).toContainText('Unrestricted');
  await expect(transfer).toContainText('Restricted');
  expect(writes).toBe(3);
});

async function openAdminSession(page: Page) {
  (await mockBackoffice(page, 'admin')).mustChangePassword = false;
  await page.addInitScript(raw => localStorage.setItem('dexwallet:admin:session',
    JSON.stringify({ generation: 'workbench', token: raw })), token('admin', 1));
}

test('exception desk posts the original USD credit and shows its voucher', async ({ page }) => {
  await openAdminSession(page);
  const item: AdminExceptionItem = {
    kind: 'sol_credit', idx: '01234567890123457', depositOrderIdx: 'b'.repeat(32), signature: 'verified-signature',
    network: 'solana-devnet', assetId: 'solana-devnet:sol', recipient: 'vault', sender: 'original-wallet',
    payerIdx: '01234567890123458', userIdx: '01234567890123459', quantity: '0.000333333', amountUsd: '0.97',
    gasUsd: '0.03', usdPerCoin: '3000', gasUsdPerCoin: '3000', feeSol: '0.00001', revision: 2,
    createdAt: emptyWorkbench.asOf, slot: 991, position: 0, issues: ['pending_credit'],
    canCredit: true, canReviewReturn: false, canAllocate: false, canMatch: false,
  };
  const blocked = { ...item, idx: '01234567890123460', canCredit: false, issues: ['assigned_credit'] };
  let posted = 0;
  await page.route('**/api/v1/admin/exceptions?*', route => {
    expect(new URL(route.request().url()).searchParams.get('scope')).toBe('credit');
    return route.fulfill({ json: envelope({ asOf: emptyWorkbench.asOf, items: posted ? [blocked] : [item, blocked], hasMore: false, liabilities: [] }) });
  });
  await page.route('**/api/v1/admin/exceptions/' + item.idx + '/credit-sol-deposit', route => {
    expect(route.request().postDataJSON()).toEqual({ orderIdx: item.depositOrderIdx, userIdx: item.userIdx,
      signature: item.signature, amountUsd: '0.97', revision: 2, reason: 'verified the original quote' });
    posted++;
    return route.fulfill({ json: envelope({ orderIdx: item.depositOrderIdx, userIdx: item.userIdx, amountUsd: '0.97',
      creditedAt: emptyWorkbench.asOf, voucherIdx: '01234567890123461' }) });
  });
  await page.goto('http://127.0.0.1:5175/exceptions?scope=credit');
  const review = page.getByRole('button', { name: 'Review evidence' });
  await review.first().click();
  const drawer = page.getByRole('dialog');
  await expect(drawer).toContainText('0.00001');
  await expect(drawer).toContainText('0.97');
  const submit = drawer.getByRole('button', { name: 'Post USD credit' });
  await expect(submit).toBeDisabled();
  await drawer.getByLabel('Evidence for credit').fill('verified the original quote');
  await submit.click();
  await expect(page.getByText('Credit 0.97 USD to ' + item.userIdx, { exact: false })).toBeVisible();
  await page.getByRole('button', { name: 'Confirm', exact: true }).click();
  await expect(page.getByText('Voucher 01234567890123461', { exact: false })).toBeVisible();
  await expect(review).toHaveCount(1);
  await review.click();
  await expect(drawer).toContainText('Credit unavailable');
  await expect(submit).toHaveCount(0);
  expect(posted).toBe(1);
});

test('exception desk compares exact transfers and assigns only the selected event', async ({ page }) => {
  await openAdminSession(page);
  const item: AdminExceptionItem = {
    kind: 'receipt', canReviewReturn: false, canAllocate: false, canMatch: false, idx: '01234567890123457', signature: 'receipt-hash', assetId: 'solana-devnet:sol', recipient: 'registered-address',
    sender: 'actual-wallet', expectedSender: 'expected-wallet', expectedAssetId: 'solana-devnet:sol', quantity: '9007199.254740992',
    expectedQuantity: '9007199.254740993', revision: 0, eventKind: 'solana_instruction', position: 0,
    createdAt: emptyWorkbench.asOf, issues: ['underpaid', 'late', 'wrong_sender'],
  };
  const other = { ...item, idx: '01234567890123458', position: 1, issues: ['duplicate'] };
  const payout: AdminExceptionItem = {
    kind: 'settlement', canReviewReturn: false, canAllocate: false, canMatch: false, idx: '01234567890123459', signature: 'original-payout', assetId: 'base-sepolia:eth', recipient: 'destination',
    amountUsd: '22.00', revision: 0, position: 0, createdAt: emptyWorkbench.asOf, issues: ['pending_payout'],
  };
  await page.route('**/api/v1/admin/exceptions?*', route => {
    const query = new URL(route.request().url()).searchParams;
    const items = query.get('scope') === 'payout' ? [payout] :
      query.get('dueOnly') === 'true' && item.owner ? [other] : [item, other];
    const liabilities = [{ network: 'solana-devnet', assetId: item.assetId, quantity: '18014398.509481984', eventCount: 2 }];
    return route.fulfill({ json: envelope({ asOf: emptyWorkbench.asOf, items, hasMore: false, liabilities }) });
  });
  await page.route('**/api/v1/admin/exceptions/' + item.idx + '/assign', route => {
    const schedule = { owner: 'Shift A', missingEvidence: 'Missing block', nextCheckAt: Date.UTC(2026, 11, 22, 10) };
    expect(route.request().method()).toBe('POST');
    expect(route.request().postDataJSON()).toEqual({ kind: 'receipt', signature: item.signature, revision: 0, ...schedule });
    Object.assign(item, schedule, { revision: 1, operator: userIdx });
    return route.fulfill({ json: envelope({ revision: 1 }) });
  });
  await page.goto('http://127.0.0.1:5175/exceptions');
  const row = page.getByRole('row').filter({ hasText: 'Underpaid' });
  await expect(row).toContainText('Late');
  await row.getByRole('button', { name: 'Review evidence' }).click();
  const drawer = page.getByRole('dialog');
  await expect(drawer.getByText('9007199.254740993')).toBeVisible();
  await expect(drawer.getByText('solana_instruction · 0')).toBeVisible();
  await expect(drawer.getByText('expected-wallet')).toBeVisible();
  await expect(drawer.getByRole('button', { name: 'Verify and link receipt' })).toHaveCount(0);
  await drawer.getByLabel('Owner or team').fill('Shift A');
  await drawer.getByLabel('Missing evidence').fill('Missing block');
  await drawer.getByLabel('Next check (UTC)').fill('2026-12-22T10:00');
  await drawer.getByRole('button', { name: 'Save review schedule' }).click();
  await expect(row).toContainText('Shift A');
  const onlyDue = page.getByLabel('Only unassigned or due');
  await onlyDue.click();
  await expect(onlyDue).toBeChecked();
  await expect(row).toHaveCount(0);
  await expect(page.getByText('18014398.509481984')).toBeVisible();
  await expect(page.getByText('Request already paid')).toBeVisible();
  await page.getByRole('button', { name: 'Pending payouts' }).click();
  await expect(page).toHaveURL(/scope=payout.*dueOnly=true/);
  await expect(page.getByText('22.00 USD')).toBeVisible();
  await page.getByRole('button', { name: 'Review evidence' }).click();
  await expect(drawer.getByText('original-payout')).toBeVisible();
  await expect(drawer.getByLabel('Owner or team')).toHaveValue('');
  await expect(drawer.getByRole('button', { name: /retry|approve|release|send payout/i })).toHaveCount(0);
});

test('exception desk assigns only merchant principal and keeps excess pending', async ({ page }) => {
  await openAdminSession(page);
  const r: AdminExceptionItem = {
    kind: 'receipt', idx: '01234567890123457', requestIdx: '01234567890123458', signature: 'merchant-receipt',
    assetId: 'solana-devnet:sol', recipient: 'merchant-address', sender: 'payer', expectedSender: 'payer',
    expectedAssetId: 'solana-devnet:sol', quantity: '12', expectedQuantity: '10', excessQuantity: '2',
    liabilityQuantity: '12', canReviewReturn: false, canAllocate: true, canMatch: false, revision: 2, position: 0,
    createdAt: emptyWorkbench.asOf, issues: ['overpaid'], merchantIdx: '01234567890123459',
  };
  let splits = 0;
  let reviewed = false;
  let authorized = false;
  await page.route('**/api/v1/admin/exceptions/' + r.idx + '/review-return', route => {
    expect(route.request().postDataJSON()).toEqual({ requestIdx: r.requestIdx, signature: r.signature,
      reason: 'wallet checked', responsibility: 'payer', revision: 2 });
    reviewed = true;
    return route.fulfill({ json: envelope({ eventIdx: r.idx, requestIdx: r.requestIdx }) });
  });
  await page.route('**/api/v1/admin/exceptions?*', route => {
    const item = splits ? { ...r, issues: ['excess_pending'], canAllocate: false, allocatedQuantity: '10', liabilityQuantity: '2',
      canReviewReturn: !reviewed, ...(reviewed ? { returnState: authorized ? 'authorized' : 'ready', returnResponsibility: 'payer' } : {}) } : r;
    return route.fulfill({ json: envelope({ asOf: emptyWorkbench.asOf, items: [item], hasMore: false,
      liabilities: [{ network: 'solana-devnet', assetId: r.assetId, quantity: item.liabilityQuantity, eventCount: 1 }] }) });
  });
  await page.route('**/api/v1/admin/exceptions/' + r.idx + '/allocate', route => {
    expect(route.request().method()).toBe('POST');
    expect(route.request().postDataJSON()).toEqual({
      requestIdx: r.requestIdx, signature: r.signature, reason: 'merchant receipt checked', revision: 2,
    });
    splits++;
    return route.fulfill({ json: envelope({ eventIdx: r.idx, requestIdx: r.requestIdx }) });
  });
  await page.goto('http://127.0.0.1:5175/exceptions');
  const open = page.getByRole('button', { name: 'Review evidence' });
  await open.click();
  const drawer = page.getByRole('dialog');
  const split = drawer.getByRole('button', { name: 'Split overpayment' });
  await expect(split).toBeDisabled();
  await drawer.getByLabel('Reason', { exact: true }).fill(' merchant receipt checked ');
  await split.click();
  await expect(page.getByText('Assign 10 solana-devnet:sol from event', { exact: false })).toContainText('keep 2 solana-devnet:sol pending?');
  expect(splits).toBe(0);
  await page.getByRole('button', { name: 'Confirm', exact: true }).click();
  await expect(page.getByText('No refund was sent.', { exact: false })).toBeVisible();
  await expect(page.locator('.ex-totals strong')).toHaveText('2');
  await expect(page.getByRole('row').filter({ hasText: 'Excess pending' }).getByText('2', { exact: true })).toBeVisible();
  await open.click();
  const quantity = (label: string) => drawer.locator('dl > div').filter({ has: page.getByText(label, { exact: true }) }).locator('dd');
  await expect(quantity('Assigned to request')).toHaveText('10');
  await expect(quantity('Original quantity received')).toHaveText('12');
  await expect(quantity('Pending quantity')).toHaveText('2');
  await expect(split).toHaveCount(0);
  await expect(drawer.getByRole('button', { name: 'Verify and link receipt' })).toHaveCount(0);
  const review = drawer.getByRole('button', { name: 'Record responsibility' });
  await expect(review).toBeDisabled();
  await drawer.getByLabel('Payer pays').check();
  await expect(review).toBeDisabled();
  await drawer.getByLabel('Evidence for responsibility and wallet safety').fill('wallet checked');
  await review.click();
  await expect(page.getByText('Event ' + r.idx, { exact: false })).toContainText('2 SOL pending for payer');
  expect(reviewed).toBe(false);
  await page.getByRole('button', { name: 'Confirm', exact: true }).click();
  await expect(page.getByText('Awaiting original wallet signature')).toBeVisible();
  authorized = true;
  await page.reload();
  await expect(page.getByText('Approved by original wallet, awaiting platform signature')).toBeVisible();
  await expect(page.locator('.ex-totals strong')).toHaveText('2');
  expect(splits).toBe(1);
});

for (const { symbol, assetId, returnKind } of [
  { symbol: 'TON', assetId: 'ton-testnet:ton', returnKind: 'duplicate' },
  { symbol: 'test USDT', assetId: 'ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e', returnKind: 'late' },
  { symbol: 'ETH', assetId: 'base-sepolia:eth', returnKind: 'duplicate' },
  { symbol: 'USDC', assetId: 'base-sepolia:usdc', returnKind: 'late' },
  { symbol: 'SOL', assetId: 'solana-devnet:sol', returnKind: 'duplicate' },
  { symbol: 'USDC', assetId: 'solana-devnet:usdc', returnKind: 'duplicate' },
  { symbol: 'test USDT', assetId: 'solana-devnet:usdt:2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5', returnKind: 'late' },
].flatMap(row => [
  row, { ...row, returnKind: 'underpaid' }, ...(row.symbol === 'SOL' ? [{ ...row, returnKind: 'late' }] : []),
])) test('exception desk reviews a full ' + returnKind + ' ' + assetId + ' payment', async ({ page }) => {
  await openAdminSession(page);
  const base = assetId.startsWith('base-sepolia:');
  const ton = assetId.startsWith('ton-testnet:');
  const row: AdminExceptionItem = {
    kind: 'receipt', idx: '01234567890123457', requestIdx: '01234567890123458', signature: 'second-transfer',
    assetId, recipient: 'merchant-address', sender: 'payer', expectedSender: 'payer',
    expectedAssetId: assetId, quantity: '0.7', expectedQuantity: returnKind === 'underpaid' ? '1' : returnKind === 'late' ? '0.4' : '0.7',
    ...(returnKind === 'underpaid' ? { canPrepareSupplement: true, canReviewShortfall: true, shortQuantity: '0.3' } : {}),
    liabilityQuantity: '0.7', canReviewReturn: true, canAllocate: false, canMatch: false, returnKind,
    revision: 2, position: base && symbol === 'USDC' ? 5 : 0, createdAt: emptyWorkbench.asOf, issues: [returnKind],
  };
  await page.route('**/api/v1/admin/exceptions?*', route => route.fulfill({ json: envelope({
    asOf: emptyWorkbench.asOf, items: [row], hasMore: false,
    liabilities: [{ network: ton ? 'ton-testnet' : base ? 'base-sepolia' : 'solana-devnet', assetId: row.assetId, quantity: row.liabilityQuantity, eventCount: 1 }],
  }) }));
  const path = '/api/v1/admin/exceptions/' + row.idx + '/review-return';
  await page.route('**' + path, route => route.fulfill({ json: envelope({ eventIdx: row.idx, requestIdx: row.requestIdx }) }));
  await page.goto('http://127.0.0.1:5175/exceptions');
  await page.getByRole('button', { name: 'Review evidence' }).click();
  const drawer = page.getByRole('dialog');
  const title = returnKind === 'underpaid' ? 'underpayment refund' : returnKind + ' payment refund';
  const refund = drawer.locator('article').filter({ has: page.getByRole('heading', { name: (ton ? 'TON Testnet ' : base ? 'Base Sepolia ' : 'Devnet ') + symbol + ' ' + title }) });
  await expect(refund).toBeVisible();
  if (returnKind === 'underpaid') await expect(refund).toContainText('Any unsigned shortfall quote will expire');
  await expect(drawer.getByRole('button', { name: 'Split overpayment' })).toHaveCount(0);
  await refund.getByLabel('Payer pays').check();
  await refund.getByLabel('Evidence for responsibility and wallet safety').fill('wallet checked');
  await drawer.getByRole('button', { name: 'Record responsibility' }).click();
  await expect(page.getByText('Event ' + row.idx, { exact: false })).toContainText('0.7 ' + symbol + ' pending for payer');
  const request = page.waitForRequest('**' + path);
  await page.getByRole('button', { name: 'Confirm', exact: true }).click();
  expect((await request).postDataJSON()).toEqual({ requestIdx: row.requestIdx, signature: row.signature,
    revision: 2, returnKind, responsibility: 'payer', reason: 'wallet checked' });
});

for (const { symbol, assetId } of [
  { symbol: 'ETH', assetId: 'base-sepolia:eth' },
  { symbol: 'USDC', assetId: 'base-sepolia:usdc' },
  { symbol: 'TON', assetId: 'ton-testnet:ton' },
  { symbol: 'test USDT', assetId: 'ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e' },
  { symbol: 'USDC', assetId: 'solana-devnet:usdc' },
  { symbol: 'test USDT', assetId: 'solana-devnet:usdt:2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5' },
]) test('exception desk separates the ' + assetId + ' overpayment from failed refund fees', async ({ page }) => {
  await openAdminSession(page);
  const row: AdminExceptionItem = {
    kind: 'receipt', idx: '01234567890123457', requestIdx: '01234567890123458', signature: 'merchant-receipt',
    assetId, recipient: 'merchant-address', sender: 'payer', expectedSender: 'payer',
    expectedAssetId: assetId, quantity: '0.7', expectedQuantity: '0.1', excessQuantity: '0.6',
    allocatedQuantity: '0.1', liabilityQuantity: '0.584537', canReviewReturn: true, canAllocate: false, canMatch: false,
    revision: 2, position: 0, createdAt: emptyWorkbench.asOf, issues: ['excess_pending'], returnState: 'fee_review',
    returnSignature: 'failed-token-return', returnResponsibility: 'payer', returnFee: '0.000005', returnCharged: '0.015463',
  };
  await page.route('**/api/v1/admin/exceptions?*', route => route.fulfill({ json: envelope({
    asOf: emptyWorkbench.asOf, items: [row], hasMore: false,
    liabilities: [{ network: assetId.split(':')[0]!, assetId: row.assetId, quantity: row.liabilityQuantity, eventCount: 1 }],
  }) }));
  await page.goto('http://127.0.0.1:5175/exceptions');
  await page.getByRole('button', { name: 'Review evidence' }).click();
  const drawer = page.getByRole('dialog');
  const network = assetId.startsWith('ton-testnet:') ? 'TON Testnet' : assetId.startsWith('base-sepolia:') ? 'Base Sepolia' : 'Devnet';
  await expect(drawer.getByText(network + ' ' + symbol + ' overpayment refund')).toBeVisible();
  const amount = (label: string) => drawer.locator('dl > div').filter({ has: page.getByText(label, { exact: true }) }).locator('dd');
  if (symbol === 'test USDT' && network === 'Devnet') await expect(amount('Project token mint')).toHaveText(assetId.split(':')[2]!);
  if (symbol === 'test USDT' && network === 'TON Testnet') await expect(amount('Test USDT master contract')).toHaveText(assetId.slice('ton-testnet:usdt:'.length));
  await expect(amount('Pending refund in ' + symbol)).toHaveText('0.584537');
  await expect(amount('Last network fee in ' + (network === 'TON Testnet' ? 'TON' : network === 'Base Sepolia' ? 'ETH' : 'SOL'))).toHaveText('0.000005');
  await expect(amount('Total charged to payer in ' + symbol)).toHaveText('0.015463');
});

for (const [assetId, receiptMint] of [
  ['ton-testnet:ton', undefined],
  ['ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e', '0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e'],
  ['base-sepolia:eth', undefined], ['base-sepolia:usdc', '0x036cbd53842c5426634e7929541ec2318f3dcf7e'],
  ['solana-devnet:sol', undefined], ['solana-devnet:usdc', '4zMMC9srt5Ri5X14GAgXhaHii3GnPAEERYPJgZJDncDU'],
] as const) test('exception desk proposes an exact ' + assetId + ' supplement and keeps both receipts pending', async ({ page }) => {
  await openAdminSession(page);
  const base = assetId.startsWith('base-sepolia:');
  const ton = assetId.startsWith('ton-testnet:');
  const network = ton ? 'ton-testnet' : base ? 'base-sepolia' : 'solana-devnet';
  const second = '01234567890123460';
  const row: AdminExceptionItem = {
    kind: 'receipt', idx: '01234567890123457', requestIdx: '01234567890123458', signature: 'first-receipt',
    network, assetId, ...(receiptMint ? { receiptMint } : {}), recipient: 'registered-address', sender: 'payer', expectedSender: 'payer',
    expectedAssetId: assetId, quantity: '0.7', expectedQuantity: '1', shortQuantity: '0.3',
    liabilityQuantity: '0.7', canReviewReturn: false, canAllocate: false, canMatch: false, canPrepareSupplement: true,
    revision: 2, position: 0, eventKind: ton ? (receiptMint ? 'ton_jetton' : 'ton_incoming') : base ? (receiptMint ? 'evm_log' : 'evm_value') : 'solana_instruction', createdAt: emptyWorkbench.asOf, issues: ['underpaid'], merchantIdx: userIdx,
  };
  let pairs = 0;
  await page.route('**/api/v1/admin/exceptions?*', route => {
    const item = pairs ? { ...row, canPrepareSupplement: false, supplementPartnerIdx: second } : row;
    return route.fulfill({ json: envelope({ asOf: emptyWorkbench.asOf, items: [item], hasMore: false,
      liabilities: [{ network, assetId: row.assetId, quantity: '1', eventCount: 2 }] }) });
  });
  await page.route('**/api/v1/admin/exceptions/' + row.idx + (ton ? '/prepare-ton-supplement' : base ? '/prepare-base-supplement' : '/prepare-sol-supplement'), route => {
    expect(route.request().postDataJSON()).toEqual({ requestIdx: row.requestIdx, signature: row.signature,
      reason: 'verified both receipts', secondEventIdx: second, revision: 2 });
    pairs++;
    return route.fulfill({ json: envelope({ eventIdx: row.idx, requestIdx: row.requestIdx }) });
  });
  await page.goto('http://127.0.0.1:5175/exceptions');
  await page.getByRole('button', { name: 'Review evidence' }).click();
  const drawer = page.getByRole('dialog');
  const submit = drawer.getByRole('button', { name: 'Request wallet confirmation' });
  if (receiptMint) await expect(drawer.getByText(receiptMint, { exact: true })).toBeVisible();
  await expect(drawer.getByText('0.3', { exact: true })).toBeVisible();
  await drawer.getByLabel('Reason', { exact: true }).fill('verified both receipts');
  await drawer.getByLabel('Second receipt idx').fill(row.idx);
  await expect(submit).toBeDisabled();
  await drawer.getByLabel('Second receipt idx').fill(second);
  await submit.click();
  await expect(page.getByText('Ask the wallet to apply', { exact: false })).toContainText(second);
  await page.getByRole('button', { name: 'Confirm', exact: true }).click();
  await expect(page.getByText('awaits wallet confirmation', { exact: false })).toBeVisible();
  await expect(page.getByText('Receipts · 2')).toBeVisible();
  await page.getByRole('button', { name: 'Review evidence' }).click();
  await expect(drawer.getByText(second)).toBeVisible();
  await expect(submit).toHaveCount(0);
  expect(pairs).toBe(1);
});

test('exception desk rechecks the original request and refreshes the full pending liability', async ({ page }) => {
  await openAdminSession(page);
  const r: AdminExceptionItem = {
    kind: 'receipt', idx: '01234567890123457', requestIdx: '01234567890123458', signature: 'original-receipt',
    assetId: 'solana-devnet:sol', recipient: 'registered-address', sender: 'payer', expectedSender: 'payer',
    expectedAssetId: 'solana-devnet:sol', quantity: '0.000000001', expectedQuantity: '0.000000001',
    liabilityQuantity: '0.000000001', canReviewReturn: false, canAllocate: false, canMatch: true, revision: 2, position: 0, eventKind: 'solana_instruction',
    createdAt: emptyWorkbench.asOf, issues: ['unmatched'], userIdx,
  };
  let links = 0;
  await page.route('**/api/v1/admin/exceptions?*', route => {
    const liabilities = [{ network: 'solana-devnet', assetId: r.assetId, quantity: r.quantity, eventCount: 1 }];
    return route.fulfill({ json: envelope({ asOf: emptyWorkbench.asOf, items: links ? [] : [r],
      hasMore: false, liabilities: links ? [] : liabilities }) });
  });
  await page.route('**/api/v1/admin/exceptions/' + r.idx + '/match', route => {
    expect(route.request().method()).toBe('POST');
    expect(route.request().postDataJSON()).toEqual({
      requestIdx: r.requestIdx, signature: r.signature, reason: 'original transfer verified', revision: 2,
    });
    links++;
    return route.fulfill({ json: envelope({ eventIdx: r.idx, requestIdx: r.requestIdx }) });
  });
  await page.goto('http://127.0.0.1:5175/exceptions');
  await expect(page.getByText('Receipts · 1')).toBeVisible();
  await page.getByRole('button', { name: 'Review evidence' }).click();
  const drawer = page.getByRole('dialog');
  const link = drawer.getByRole('button', { name: 'Verify and link receipt' });
  await expect(link).toBeDisabled();
  await drawer.getByLabel('Reason', { exact: true }).fill(' original transfer verified ');
  await link.click();
  await expect(page.getByText('Check event ' + r.idx, { exact: false })).toContainText(r.requestIdx!);
  expect(links).toBe(0);
  await page.getByRole('button', { name: 'Confirm', exact: true }).click();
  await expect(page.getByText('No pending external receipts.')).toBeVisible();
  await expect(page.getByText('Receipt ' + r.idx + ' is linked', { exact: false })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Review evidence' })).toHaveCount(0);
  expect(links).toBe(1);
});

test('review desk opens the exact request and returns to its filtered page after review', async ({ page }) => {
  await openAdminSession(page);
  const application: AdminReviewItem = { kind: 'balance_refund', idx: '01234567890123457', orderNo: 'book-77',
    merchantIdx: userIdx, state: 'pending', amountUsd: '12.50', heldUsd: '12.50', submittedAt: emptyWorkbench.asOf, reason: 'Two copies' };
  let resolved = false;
  await page.route('**/api/v1/admin/reviews?*', route => {
    expect(route.request().method()).toBe('GET');
    const query = new URL(route.request().url()).searchParams;
    const refund = query.get('scope') === 'refund';
    const first = query.get('page') === '1';
    const rows: AdminReviewItem[] = [
      { kind: 'withdrawal', idx: '04567890123456789', userIdx, state: 'failure_review', amountUsd: '80.00', heldUsd: '0.02',
        submittedAt: emptyWorkbench.asOf, assetId: 'solana-devnet:sol', recipient: 'wallet-for-review' },
      { kind: 'reward', idx: '05567890123456789', userIdx, state: 'pending_review', amountUsd: '2.00', heldUsd: '2.00',
        submittedAt: emptyWorkbench.asOf, reason: 'Manual review requested' },
      { kind: 'settlement', idx: '06567890123456789', merchantIdx: userIdx, state: 'pending', amountUsd: '9007199254740993.01',
        heldUsd: '9007199254740993.01', submittedAt: emptyWorkbench.asOf },
      application,
    ];
    return route.fulfill({ json: envelope({ hasMore: refund && first, items: !refund ? rows : first ?
      [{ ...application, orderNo: 'book-55', idx: '01234567890123456' }] : resolved ? [] : [application] }) });
  });
  await page.route('**/api/v1/admin/balance-refunds?*', route => {
    expect(new URL(route.request().url()).searchParams.get('focusIdx')).toBe(application.idx);
    return route.fulfill({ json: envelope({ items: [{ ...application, reviewedAt: 0, createdAt: application.submittedAt,
      merchantName: 'Book shop', paymentIdx: '01234567890123458', payerIdx: '01234567890123459' }] }) });
  });
  await page.goto('http://127.0.0.1:5175/overview');
  await page.getByRole('link', { name: 'Review desk', exact: true }).click();
  await expect(page.getByText('On hold · 0.02 USD')).toBeVisible();
  await expect(page.getByText('9007199254740993.01 USD', { exact: true })).toBeVisible();
  const withdrawal = page.getByRole('row').filter({ hasText: 'Failed · fee review' });
  await expect(withdrawal.getByRole('link')).toHaveAttribute('href', '/withdrawals?focusIdx=04567890123456789');
  await withdrawal.getByRole('button', { name: 'Details' }).click();
  await expect(page.getByText('wallet-for-review')).toBeVisible();
  await page.screenshot({ path: `test-results/reviews-${test.info().project.name}.png`, fullPage: true });
  await page.getByRole('combobox', { name: 'Review category' }).selectOption('refund');
  await expect(page.getByText('book-55')).toBeVisible();
  await page.getByRole('button', { name: 'Next', exact: true }).click();
  await expect(page.getByText('book-77')).toBeVisible();
  const url = page.url();
  expect(url).toContain('scope=refund&page=2');
  await page.getByRole('link', { name: 'Review request' }).click();
  await expect(page.getByText('Two copies')).toBeVisible();
  await expect(page.getByLabel('Decision reason')).toBeVisible();
  resolved = true;
  await page.getByRole('link', { name: 'Back to review desk' }).click();
  await expect(page).toHaveURL(url);
  await expect(page.getByText(/No items remain on this page/)).toBeVisible();
  await expect(page.getByText('book-77')).toHaveCount(0);
});

test('review desk history preserves each decision, shows current state separately and fails visibly', async ({ page }) => {
  await openAdminSession(page);
  const order: AdminReviewItem = { kind: 'settlement', idx: '01234567890123457', merchantIdx: userIdx,
    state: 'retry_ready', amountUsd: '32.00', submittedAt: emptyWorkbench.asOf - 60000, reviewedAt: emptyWorkbench.asOf };
  let failed = false;
  await page.route('**/api/v1/admin/reviews?*', route => {
    const query = new URL(route.request().url()).searchParams;
    if (query.get('view') === 'pending') return route.fulfill({ json: envelope({ items: [], hasMore: false }) });
    expect(query.get('scope')).toBe('settlement');
    if (failed) return route.fulfill({ status: 503, json: { code: 'SERVICE_UNAVAILABLE', message: 'unavailable', traceId: 'review' } });
    const items: AdminReviewItem[] = [
      { ...order, action: 'fee_decision', after: 'platform', operatorName: 'Operator A', reviewReason: 'Original evidence', reference: 'original-attempt' },
      { ...order, action: 'approve_sol_settlement', before: 'pending quote=first-quote', after: 'approved quote=first-quote',
        reviewerIdx: userIdx, reviewReason: 'Verified address', traceId: 'first-approval' },
    ];
    return route.fulfill({ json: envelope({ items, hasMore: false }) });
  });
  await page.goto('http://127.0.0.1:5175/reviews?scope=settlement');
  await expect(page.getByText('No requests awaiting review.')).toBeVisible();
  await page.getByRole('button', { name: 'Review history' }).click();
  await expect(page.getByText('Platform bears the fee')).toBeVisible();
  await expect(page.getByText('Approved, awaiting payout request')).toBeVisible();
  await expect(page.getByText('Nonpayment verified, awaiting retry')).toHaveCount(2);
  await expect(page.getByRole('link', { name: 'Review request' })).toHaveCount(0);
  await page.getByRole('row').filter({ hasText: 'first-quote' }).getByRole('button', { name: 'Details' }).click();
  await expect(page.getByText('Verified address')).toBeVisible();
  await expect(page.getByText('first-approval')).toBeVisible();
  await expect(page.getByRole('link', { name: 'View activity for this request' })).toHaveAttribute('href', '/audits?traceId=first-approval');
  await expect(page.getByText('Original evidence')).toHaveCount(0);
  await page.getByRole('row').filter({ hasText: 'Platform bears the fee' }).getByRole('button', { name: 'Details' }).click();
  await expect(page.getByText('original-attempt')).toBeVisible();
  failed = true;
  await page.getByRole('button', { name: /Refresh/ }).click();
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(page.getByText('Verified address')).toHaveCount(0);
  await expect(page.getByText('No recorded decisions.')).toHaveCount(0);
});

test('operations inbox preserves filters and targets the exact refund, even beyond the first page', async ({ page }) => {
  await openAdminSession(page);
  const idx = '01234567890123457';
  const row: AdminWorkbenchItem = { kind: 'balance_refund', idx, state: 'pending', merchantIdx: userIdx,
    amountUsd: '12.50', orderNo: 'books-42', sinceAt: emptyWorkbench.asOf - 3900000 };
  let resolved = false;
  await page.route('**/api/v1/admin/workbench?*', route => {
    expect(route.request().method()).toBe('GET');
    const query = new URL(route.request().url()).searchParams;
    const items = query.get('page') === '2' && !resolved ? [row] : [];
    return route.fulfill({ json: envelope({ ...emptyWorkbench, refund: resolved ? 50 : 51, items }) });
  });
  await page.route('**/api/v1/admin/balance-refunds?*', route => {
    const query = new URL(route.request().url()).searchParams;
    expect(query.get('focusIdx')).toBe(idx);
    expect(query.get('page')).toBe('1');
    return route.fulfill({ json: envelope({ items: [{ ...row, reason: 'Duplicate purchase', reviewedAt: 0, createdAt: row.sinceAt,
      merchantName: 'Book shop', paymentIdx: '01234567890123458', payerIdx: '01234567890123459' }] }) });
  });
  await page.goto('http://127.0.0.1:5175/overview');
  const refunds = page.getByRole('button', { name: 'Refunds 51' });
  await refunds.click();
  await expect(refunds).toHaveAttribute('aria-pressed', 'true');
  await page.getByLabel('Waiting time').selectOption('newest');
  await page.getByRole('button', { name: 'Next', exact: true }).click();
  await expect(page.getByText('books-42')).toBeVisible();
  await expect(page.getByText('1 h 5 min')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Next', exact: true })).toBeDisabled();
  await expect(page.getByText('12.50 USD')).toBeVisible();
  const url = page.url();
  expect(url).toContain('scope=refund&sort=newest&page=2');
  await page.getByRole('link', { name: 'Open record' }).click();
  await expect(page.getByText('Duplicate purchase')).toBeVisible();
  await expect(page.getByLabel('Decision reason')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Next', exact: true })).toHaveCount(0);
  resolved = true;
  await page.getByRole('link', { name: 'Back to operations inbox' }).click();
  await expect(page).toHaveURL(url);
  await expect(page.getByText(/No items remain on this page/)).toBeVisible();
  await page.getByRole('button', { name: 'Previous', exact: true }).click();
  await expect(page.getByText('No matching items.')).toBeVisible();
});

test('operations inbox shows evidence after a refresh and links to the original delivery', async ({ page }) => {
  await openAdminSession(page);
  const common = { merchantIdx: userIdx, idx: '01234567890123457', orderNo: 'book-09', sinceAt: emptyWorkbench.asOf };
  const items: AdminWorkbenchItem[] = [
    { ...common, kind: 'payment', state: 'overdue', amountUsd: '9007199254740993.01', reference: 'original-signature' },
    { ...common, kind: 'receipt', state: 'source_review', quantity: '0.000000001', assetId: 'solana-devnet:sol', reference: 'observed / solana_instruction #2' },
    { ...common, kind: 'delivery', state: 'attention', version: 2, attempts: 6, httpStatus: 503, reason: 'http_error', amountUsd: '12.50' },
  ];
  let failed = true;
  await page.route('**/api/v1/admin/workbench?*', route => failed ?
    route.fulfill({ status: 503, json: { code: 'SERVICE_UNAVAILABLE', message: 'offline', traceId: 'inbox' } }) :
    route.fulfill({ json: envelope({ ...emptyWorkbench, payment: 2, delivery: 1, items }) }));
  await page.goto('http://127.0.0.1:5175/overview');
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(page.getByText('No matching items.')).toHaveCount(0);
  failed = false;
  await page.getByRole('button', { name: 'Refresh' }).click();
  await expect(page.getByText('Past deadline, outcome unknown')).toBeVisible();
  await expect(page.getByText('9007199254740993.01 USD')).toBeVisible();
  await expect(page.getByText('0.000000001')).toBeVisible();
  await expect(page.getByRole('link', { name: 'Open record' })).toHaveCount(0);
  const details = page.getByRole('button', { name: 'Details', exact: true });
  await expect(details).toHaveCount(items.length);
  for (const _row of items) await details.first().click();
  await expect(page.getByText('original-signature')).toBeVisible();
  await expect(page.getByText('observed / solana_instruction #2')).toBeVisible();
  await expect(page.getByText(/6 attempts · HTTP 503/)).toBeVisible();
  await expect(page.getByText(/A new URL version requires confirmation/)).toBeVisible();
  await expect(page.getByRole('link', { name: 'View delivery' })).toHaveAttribute('href', '/delivery-review?eventIdx=' + common.idx);
  await expect(page.locator('main form')).toHaveCount(0);
});

const deliveryEvent = '01234567890123459';
const deliveryPath = '**/api/v1/admin/deliveries/' + deliveryEvent;
const failedDelivery: AdminDeliveryData = {
  eventIdx: deliveryEvent, eventType: 'payment.refunded', eventVersion: 2, merchantIdx: userIdx, merchantName: 'Paper Shop',
  orderNo: 'invoice-12', orderIdx: '01234567890123457', paymentIdx: '01234567890123458', refundIdx: '01234567890123460',
  state: 'attention', amountUsd: '12.50', createdAt: emptyWorkbench.asOf - 7200000, attempts: 6, endpointVersion: 4,
  currentVersion: 4, retryStatus: 'ready', history: [{
    attempt: 6, endpointVersion: 4, startedAt: emptyWorkbench.asOf - 1000, finishedAt: emptyWorkbench.asOf,
    outcome: 'http_error', httpStatus: 503,
  }],
};

test('delivery review queues the original refund only after confirmation and returns to the filtered inbox', async ({ page }) => {
  await openAdminSession(page);
  const url = 'http://127.0.0.1:5175/overview?scope=delivery&sort=newest&page=1';
  let queued = false;
  await page.route('**/api/v1/admin/workbench?*', route => route.fulfill({ json: envelope(queued ? emptyWorkbench : {
    ...emptyWorkbench, delivery: 1, items: [{ kind: 'delivery', idx: deliveryEvent, state: 'attention', version: 2, attempts: 6 }],
  }) }));
  await page.route(deliveryPath + '?*', route => route.fulfill({ json: envelope(queued ?
    { ...failedDelivery, state: 'pending', retryStatus: 'inactive' } : failedDelivery) }));
  await page.route(deliveryPath + '/retry', route => {
    expect(route.request().method()).toBe('POST');
    expect(route.request().postDataJSON()).toEqual({ expectedAttempts: 6, expectedVersion: 4, reason: 'Receiver recovered' });
    expect(queued).toBe(false);
    queued = true;
    return route.fulfill({ json: envelope({ eventIdx: deliveryEvent }) });
  });
  await page.goto(url);
  await page.getByRole('link', { name: 'View delivery' }).click();
  await expect(page.getByText('payment.refunded · v2')).toBeVisible();
  await expect(page.getByText(failedDelivery.refundIdx!, { exact: true })).toBeVisible();
  await expect(page.getByRole('cell', { name: '503', exact: true })).toBeVisible();
  const retry = page.getByRole('button', { name: 'Retry delivery' });
  await page.getByLabel('Reason', { exact: true }).fill('  ');
  await expect(retry).toBeDisabled();
  await page.getByLabel('Reason', { exact: true }).fill(' Receiver recovered ');
  await retry.click();
  await expect(page.getByText('Retry event ' + deliveryEvent + ' using URL version 4?')).toBeVisible();
  expect(queued).toBe(false);
  await page.getByRole('button', { name: 'Confirm', exact: true }).click();
  await expect(page.getByText(/original event was queued/)).toBeVisible();
  await expect(page.getByText('Pending', { exact: true })).toBeVisible();
  await expect(retry).toHaveCount(0);
  await page.getByRole('link', { name: 'Back to operations inbox' }).click();
  await expect(page).toHaveURL(url);
  await expect(page.getByText('No matching items.')).toBeVisible();
});

test('delivery review blocks stale retries and leaves a changed destination to the merchant', async ({ page }) => {
  await openAdminSession(page);
  let changed = false;
  await page.route(deliveryPath + '?*', route => route.fulfill({ json: envelope(changed ?
    { ...failedDelivery, retryStatus: 'changed', currentVersion: 5 } : failedDelivery) }));
  await page.route(deliveryPath + '/retry', route => {
    changed = true;
    return route.fulfill({ status: 409, json: { code: 'CONFLICT', message: 'changed', traceId: 'stale' } });
  });
  await page.goto('http://127.0.0.1:5175/delivery-review?eventIdx=' + deliveryEvent);
  await page.getByLabel('Reason', { exact: true }).fill('Recovered');
  const retry = page.getByRole('button', { name: 'Retry delivery' });
  await retry.click();
  await page.getByRole('button', { name: 'Confirm', exact: true }).click();
  await expect(page.getByText(/Refresh and check the event status/)).toBeVisible();
  await expect(retry).toBeDisabled();
  await page.getByRole('button', { name: 'Refresh' }).click();
  await expect(page.getByText(/merchant must confirm the current URL/)).toBeVisible();
  await expect(retry).toHaveCount(0);
});

const reviewOrder = '01234567890123457';
const reviewQuote = 'a'.repeat(32);
const reviewTime = emptyWorkbench.asOf;
const reviewPath = '**/api/v1/admin/payment-reviews/' + reviewOrder;
const initialReview: AdminPaymentReviewData = {
  orderIdx: reviewOrder, quoteIdx: reviewQuote, orderNo: 'book-91', merchantIdx: userIdx, merchantName: 'Paper Shop',
  amountUsd: '10.00', createdAt: reviewTime - 3600000, expiresAt: reviewTime - 120000, asOf: reviewTime,
  assetId: 'solana-devnet:sol', expectedQuantity: '0.001234567', principalHeldUsd: '2.00', failureHeldUsd: '0.01',
  executionState: 'submitted', signature: 'signed-payment', checkedSlot: 90321, lastValidHeight: 90110,
  reviewAfter: reviewTime - 60000, canAssign: true, history: [],
};

test('Treasury requests restrict routes, show separate costs and require a second administrator', async ({ page }) => {
  await openAdminSession(page);
  const assetId = 'solana-devnet:usdc';
  const balances = [{ assetId, quantity: '12.345678', queriedAt: reviewTime, errorCode: 'NONE' }];
  const report: AdminTreasuryData = {
    network: 'solana-devnet', asOf: reviewTime, endpointConfigured: true, registeredCount: 1, hasMore: false,
    assets: [], wallets: [{ address: 'collection', roles: ['registered'], balances }, { address: 'payout', roles: ['withdrawal', 'registered'], balances },
      { address: 'settlement', roles: ['settlement'], balances }, { address: 'sponsor', roles: ['sponsor'], balances }],
  };
  const row: TreasuryMove = { idx: '1000000000000001', state: 'pending', purpose: 'sweep', network: report.network,
    sender: 'collection', recipient: 'payout', assetId, quantity: '10.000001', feeSol: '0.000005', fundingSol: '0.00203928',
    signature: '', actualFeeSol: '', fundedSol: '', finishedAt: 0,
    reason: 'Pool proceeds', applicantIdx: userIdx, createdAt: reviewTime, reviewerIdx: '', reviewReason: '',
    reviewedAt: 0, updatedAt: reviewTime, cancelReason: '', canCancel: true, canReview: false };
  await page.route('**/api/v1/admin/reconciliation/treasury?*', route => route.fulfill({ json: envelope(report) }));
  let items: TreasuryMove[] = [];
  const approved: TreasuryMove = { ...row, state: 'approved', canCancel: false, reviewerIdx: '1000000000000002', reviewedAt: reviewTime, reviewReason: 'Checked funds' };
  let reviews = 0;
  await page.route('**/api/v1/admin/reconciliation/treasury/moves**', route => {
    const req = route.request();
    if (req.method() === 'GET') return route.fulfill({ json: envelope({ items, enabled: true, hasMore: false }) });
    expect(req.method()).toBe('POST');
    if (req.url().endsWith('/moves')) {
      expect(req.postDataJSON()).toEqual({ purpose: 'sweep', sender: 'collection', recipient: 'payout', assetId,
        quantity: row.quantity, reason: row.reason, requestKey: expect.stringMatching(/^[a-f0-9]{64}$/) });
      items = [row];
    } else {
      expect(req.url()).toContain('/moves/' + row.idx + '/review');
      expect(req.postDataJSON()).toEqual({ decision: 'approve', reason: 'Checked funds', expectedState: 'pending' });
      reviews++;
      items = [approved];
    }
    return route.fulfill({ json: envelope(items[0]) });
  });
  await page.goto('http://127.0.0.1:5175/reconciliation?book=treasury');
  await page.getByRole('button', { name: 'Sweeps and reserve transfers' }).click();
  const source = page.getByLabel('Source wallet');
  const target = page.getByLabel('Destination payout wallet');
  await expect(source.locator('option')).toHaveText(['—', 'collection']);
  await page.getByRole('button', { name: 'Reserve transfer', exact: true }).click();
  await expect(source.locator('option')).toHaveText(['—', 'payout', 'settlement']);
  await source.selectOption('payout');
  await expect(target.locator('option')).toHaveText(['—', 'settlement']);
  await page.getByRole('button', { name: 'Collection sweep' }).click();
  await source.selectOption('collection');
  await target.selectOption('payout');
  await page.getByLabel('Asset and source balance').selectOption(assetId);
  await page.getByLabel('Transfer quantity').fill(row.quantity);
  await page.getByLabel('Request reason').fill(row.reason);
  await page.getByRole('button', { name: 'Estimate costs and request review' }).click();
  await expect(page.getByText('0.00203928 SOL')).toBeVisible();
  await expect(page.getByText('0.000005 SOL')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Withdraw request' })).toBeDisabled();
  const approve = page.getByRole('button', { name: 'Approve request' });
  await expect(approve).toHaveCount(0);
  items = [{ ...row, canCancel: false, canReview: true }];
  await page.getByRole('button', { name: 'Open requests' }).click();
  await expect(approve).toBeDisabled();
  await page.getByLabel('Review notes').fill('Checked funds');
  await approve.click();
  await expect(page.getByText('Approved, awaiting execution')).toBeVisible();
  await expect(approve).toHaveCount(0);
  expect(reviews).toBe(1);
  await expect(page.getByRole('link', { name: 'View activity', exact: true })).toHaveAttribute('href', '/audits?targetRealm=treasury_move&targetIdx=' + row.idx);
  const sending: TreasuryMove = { ...approved, state: 'sending', signature: 'original-devnet-signature' };
  items = [sending];
  await page.getByRole('button', { name: 'Open requests' }).click();
  await expect(page.getByText('Signed, awaiting confirmation')).toBeVisible();
  await expect(page.getByText('original-devnet-signature')).toBeVisible();
  await expect(page.getByText('Actual network fee', { exact: false })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Withdraw request' })).toHaveCount(0);
  items = [{ ...sending, state: 'delivered', actualFeeSol: '0.000005', fundedSol: '0', finishedAt: reviewTime + 60000 }];
  await page.getByRole('button', { name: 'All records' }).click();
  await expect(page.getByText('Delivered', { exact: true })).toBeVisible();
  await expect(page.getByText('Account reserve added 0 SOL')).toBeVisible();
  await expect(page.getByText('Actual network fee 0.000005 SOL')).toBeVisible();
});

test('Treasury requests show Base fee budgets and actual ETH separately from USDC', async ({ page }) => {
  await openAdminSession(page);
  const network = 'base-sepolia';
  const report: AdminTreasuryData = { network, asOf: reviewTime, endpointConfigured: true, registeredCount: 0, hasMore: false, assets: [], wallets: [] };
  const row: TreasuryMove = { idx: '1000000000000001', state: 'delivered', purpose: 'rebalance', network,
    sender: 'source', recipient: 'target', assetId: 'base-sepolia:usdc', quantity: '1.000001', feeSol: '', fundingSol: '',
    signature: 'original-base-hash', actualFeeSol: '', fundedSol: '', feeEth: '0.000000123456789123', actualFeeEth: '0.000000123456789012',
    finishedAt: reviewTime, reason: 'Fund payouts', applicantIdx: userIdx, createdAt: reviewTime, reviewerIdx: '1000000000000002',
    reviewReason: 'Checked', reviewedAt: reviewTime, updatedAt: reviewTime, cancelReason: '', canReview: false, canCancel: false };
  await page.route('**/api/v1/admin/reconciliation/treasury?*', route => route.fulfill({ json: envelope(report) }));
  await page.route('**/api/v1/admin/reconciliation/treasury/moves?*', route => {
    const query = new URL(route.request().url()).searchParams;
    expect(query.get('network')).toBe(network);
    return route.fulfill({ json: envelope({ items: query.get('scope') === 'all' ? [row] : [], enabled: true, hasMore: false }) });
  });
  await page.goto('http://127.0.0.1:5175/reconciliation?book=treasury&network=base-sepolia');
  await page.getByRole('button', { name: 'Sweeps and reserve transfers' }).click();
  await page.getByRole('button', { name: 'All records' }).click();
  await expect(page.getByText('1.000001 base-sepolia:usdc', { exact: false })).toBeVisible();
  await expect(page.getByText('original-base-hash')).toBeVisible();
  await expect(page.getByText('0.000000123456789123 ETH')).toBeVisible();
  await expect(page.getByText('Actual network fee 0.000000123456789012 ETH')).toBeVisible();
  await expect(page.locator('.tr-moves')).not.toContainText('SOL');
  await expect(page.getByRole('button', { name: 'Withdraw request' })).toHaveCount(0);
});

test('Treasury requests show Nile resource estimates and a solid zero burn', async ({ page }) => {
  await openAdminSession(page);
  const network = 'tron-nile';
  const report: AdminTreasuryData = { network, asOf: reviewTime, endpointConfigured: true, registeredCount: 0, hasMore: false, assets: [], wallets: [] };
  const row: TreasuryMove = { idx: '1000000000000001', state: 'delivered', purpose: 'rebalance', network,
    sender: 'source', recipient: 'target', assetId: 'tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn', quantity: '1.000001', feeSol: '', fundingSol: '',
    signature: 'original-nile-id', actualFeeSol: '', fundedSol: '', feeCapTrx: '3.345', energyLimitTrx: '3',
    estimatedFeeTrx: '1.5', firstReceiptFeeTrx: '0.7', actualFeeTrx: '0',
    finishedAt: reviewTime, reason: 'Fund payouts', applicantIdx: userIdx, createdAt: reviewTime, reviewerIdx: '1000000000000002',
    reviewReason: 'Checked', reviewedAt: reviewTime, updatedAt: reviewTime, cancelReason: '', canReview: false, canCancel: false };
  await page.route('**/api/v1/admin/reconciliation/treasury?*', route => route.fulfill({ json: envelope(report) }));
  await page.route('**/api/v1/admin/reconciliation/treasury/moves?*', route => {
    const query = new URL(route.request().url()).searchParams;
    expect(query.get('network')).toBe(network);
    return route.fulfill({ json: envelope({ items: query.get('scope') === 'all' ? [row] : [], enabled: true, hasMore: false }) });
  });
  await page.goto('http://127.0.0.1:5175/reconciliation?book=treasury&network=tron-nile');
  await page.getByRole('button', { name: 'Sweeps and reserve transfers' }).click();
  await page.getByRole('button', { name: 'All records' }).click();
  await expect(page.getByText('1.000001 tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn', { exact: false })).toBeVisible();
  await expect(page.getByText('original-nile-id')).toBeVisible();
  await expect(page.getByText('Network budget without free resources 3.345 TRX')).toBeVisible();
  await expect(page.getByText('Included Energy burn limit 3 TRX')).toBeVisible();
  await expect(page.getByText('Estimated burn at current resources 1.5 TRX')).toBeVisible();
  await expect(page.getByText('Included first receipt premium 0.7 TRX')).toBeVisible();
  await expect(page.getByText('Actual network fee 0 TRX')).toBeVisible();
  await expect(page.locator('.tr-moves')).not.toContainText('SOL');
  await expect(page.getByRole('button', { name: 'Withdraw request' })).toHaveCount(0);
});

test('Treasury requests separate TON wallet gain from Jetton funding and prior storage', async ({ page }) => {
  await openAdminSession(page);
  const network = 'ton-testnet';
  const report: AdminTreasuryData = { network, asOf: reviewTime, endpointConfigured: true, registeredCount: 0, hasMore: false, assets: [], wallets: [] };
  const row: TreasuryMove = { idx: '1000000000000001', state: 'delivered', purpose: 'rebalance', network,
    sender: 'source', recipient: 'target', assetId: 'ton-testnet:ton', quantity: '1.000001', feeSol: '', fundingSol: '',
    signature: 'signed-ton-body', actualFeeSol: '', fundedSol: '', feeCapTon: '0.001', estimatedFeeTon: '0.00038',
    estimatedGainTon: '0.99996', actualGainTon: '0.99995', actualFeeTon: '0.000387735', storageTon: '0.000000008',
    finishedAt: reviewTime, reason: 'Fund payouts', applicantIdx: userIdx, createdAt: reviewTime, reviewerIdx: '1000000000000002',
    reviewReason: 'Checked', reviewedAt: reviewTime, updatedAt: reviewTime, cancelReason: '', canReview: false, canCancel: false };
  const { estimatedGainTon, actualGainTon, ...common } = row;
  const token: TreasuryMove = { ...common, idx: '1000000000000003', assetId: 'ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e',
    signature: 'signed-token-body', estimatedFundingTon: '0.000974433', fundedTon: '0' };
  await page.route('**/api/v1/admin/reconciliation/treasury?*', route => route.fulfill({ json: envelope(report) }));
  await page.route('**/api/v1/admin/reconciliation/treasury/moves?*', route => {
    const query = new URL(route.request().url()).searchParams;
    expect(query.get('network')).toBe(network);
    return route.fulfill({ json: envelope({ items: query.get('scope') === 'all' ? [row, token] : [], enabled: true, hasMore: false }) });
  });
  await page.goto('http://127.0.0.1:5175/reconciliation?book=treasury&network=ton-testnet');
  await page.getByRole('button', { name: 'Sweeps and reserve transfers' }).click();
  await page.getByRole('button', { name: 'All records' }).click();
  await expect(page.getByText('1.000001 ton-testnet:ton', { exact: false })).toBeVisible();
  await expect(page.getByText('signed-ton-body')).toBeVisible();
  const native = page.locator('.tr-moves article').filter({ hasText: 'signed-ton-body' });
  await expect(native).toContainText('Estimated gain after recipient fees 0.99996 TON');
  await expect(native).toContainText('Actual recipient gain 0.99995 TON');
  await expect(native).toContainText('Actual sending fee 0.000387735 TON');
  await expect(native).toContainText('Prior sender storage fees 0.000000008 TON');
  await expect(native).not.toContainText('Estimated token account funding');
  const jetton = page.locator('.tr-moves article').filter({ hasText: 'signed-token-body' });
  await expect(jetton).toContainText('Estimated token account funding 0.000974433 TON');
  await expect(jetton).toContainText('Actual token account funding 0 TON');
  await expect(jetton).not.toContainText('recipient gain');
  await expect(page.locator('.tr-moves')).not.toContainText('SOL');
});

test('Treasury reconciliation separates payout coverage, missing balances and in-flight transfers', async ({ page }) => {
  await openAdminSession(page);
  const report: AdminTreasuryData = {
    network: 'base-sepolia', asOf: reviewTime, endpointConfigured: true, registeredCount: 6, hasMore: true,
    assets: [
      { assetId: 'base-sepolia:eth', pending: '2', pendingCount: 1, reserved: '1', inFlight: '0', internalInFlight: '0', refundOverlap: '1',
        payoutBalance: '1.999999999999999999', headroom: '-0.000000000000000001', issues: ['deficit'] },
      { assetId: 'base-sepolia:usdc', pending: '8', pendingCount: 3, reserved: '6', inFlight: '6', internalInFlight: '0', refundOverlap: '0',
        payoutBalance: '', headroom: '', issues: ['no_balance', 'in_flight'] },
    ],
    wallets: [{ address: 'treasury-one', roles: ['withdrawal', 'settlement'], balances: [
      { assetId: 'base-sepolia:eth', quantity: '1.999999999999999999', queriedAt: reviewTime, errorCode: 'NONE' },
      { assetId: 'base-sepolia:usdc', quantity: '', queriedAt: reviewTime, errorCode: 'UPSTREAM_UNAVAILABLE' },
    ] }],
  };
  await page.route('**/api/v1/admin/reconciliation?*', route => route.fulfill({ json: envelope(balanced) }));
  await page.route('**/api/v1/admin/reconciliation/treasury?*', route => {
    const query = new URL(route.request().url()).searchParams;
    expect(route.request().method()).toBe('GET');
    if (query.get('network') === 'solana-devnet') {
      return route.fulfill({ json: envelope({ ...report, network: 'solana-devnet', assets: [], wallets: [], endpointConfigured: false }) });
    }
    if (query.get('network') !== 'base-sepolia') return route.fulfill({ status: 503 });
    return route.fulfill({ json: envelope({ ...report, hasMore: query.get('page') === '1' }) });
  });
  await page.goto('http://127.0.0.1:5175/reconciliation');
  await page.getByRole('link', { name: 'Platform wallets and reserves' }).click();
  await expect(page.getByText('No node configured for this network. Only local records are available.')).toBeVisible();
  await page.getByRole('button', { name: 'Base Sepolia' }).click();
  for (const text of ['-0.000000000000000001', 'Principal shortfall', 'In flight · 6', 'Signature or delivery unresolved',
    'Incomplete payout balance', 'Withdrawals · Merchant settlements', 'Balance unavailable · UPSTREAM_UNAVAILABLE']) {
    await expect(page.getByText(text, { exact: true })).toBeVisible();
  }
  await page.getByRole('button', { name: 'Next', exact: true }).click();
  await expect(page).toHaveURL(/network=base-sepolia&page=2/);
  await expect(page.getByText('treasury-one')).toBeVisible();
  await page.getByRole('button', { name: 'TON Testnet' }).click();
  await expect(page).toHaveURL(/network=ton-testnet&page=1/);
  await expect(page.getByText('Reconciliation unavailable. Run the check again.')).toBeVisible();
  await expect(page.getByText('treasury-one')).toHaveCount(0);
});

test('Chain USD reconciliation shows split amounts and voucher conflicts without rounding', async ({ page }) => {
  await openAdminSession(page);
  const report: AdminChainUsdData = {
    asOf: reviewTime, issueCount: 1, count: 1, deposits: 0, payments: 1, hasMore: false,
    items: [{ kind: 'merchant', network: 'base-sepolia', assetId: 'base-sepolia:eth', quoteIdx: 'signed-quote',
      transaction: 'receipt-hash', quantity: '0.001234567890123456', orderIdx: 'order-idx', orderNo: 'SHOP-01',
      userIdx, merchantIdx: 'merchant-idx', chainUsd: '9.01', balanceUsd: '0.99', expectedUsd: '10.00',
      recordedUsd: '10.00', postedUsd: '9.01', voucherIdx: 'source-voucher', linkedVoucherIdx: 'other-voucher',
      observed: true, issues: ['link', 'amount'] }],
  };
  await page.route('**/api/v1/admin/reconciliation?*', route => route.fulfill({ json: envelope(balanced) }));
  await page.route('**/api/v1/admin/reconciliation/chain-usd?*', route => {
    const query = new URL(route.request().url()).searchParams;
    expect(route.request().method()).toBe('GET');
    expect(query.get('page')).toBe('1');
    expect(['issues', 'deposit']).toContain(query.get('scope'));
    return route.fulfill({ json: envelope(query.get('scope') === 'deposit' ? { ...report, count: 0, items: [] } : report) });
  });
  await page.goto('http://127.0.0.1:5175/reconciliation');
  await page.getByRole('link', { name: 'Chain receipts and USD credits' }).click();
  await expect(page.getByRole('button', { name: 'Differences' })).toHaveAttribute('aria-pressed', 'true');
  for (const value of ['0.001234567890123456', 'Chain + balance · 9.01 + 0.99', 'Expected · 10.00', 'Posted · 9.01',
    'source-voucher', 'Linked by order · other-voucher', 'Voucher link mismatch', 'Credit amount mismatch']) {
    await expect(page.getByText(value, { exact: true })).toBeVisible();
  }
  await page.getByRole('button', { name: 'Deposits', exact: true }).click();
  await expect(page).toHaveURL(/scope=deposit/);
  await expect(page.getByText('No credits found')).toBeVisible();
  await expect(page.getByText('source-voucher')).toHaveCount(0);
});

test('Receipt reconciliation preserves atoms and opens the selected pending event', async ({ page }) => {
  await openAdminSession(page);
  const eventIdx = '01234567890123457';
  const asset = { network: 'base-sepolia', assetId: 'base-sepolia:usdc', mint: 'test-token', decimals: 6 };
  const amounts = { receivedAtoms: '9007199254740993000001', allocatedAtoms: '9007199254740992000000',
    refundedAtoms: '880000', chargedAtoms: '20000', pendingAtoms: '100002', reservedAtoms: '0', differenceAtoms: '-1' };
  const report: AdminReceiptReconciliationData = {
    asOf: reviewTime, issueCount: 1, count: 1, hasMore: false,
    totals: [{ ...asset, external: amounts, internalAtoms: '5000000', managedAtoms: '0', eventCount: 2, issueCount: 1 }],
    items: [{ ...asset, eventIdx, requestIdx: userIdx, signature: 'original-hash', eventKind: 'evm_log',
      position: 4, source: 'external', amounts, issues: ['amount'], canReview: true }],
  };
  await page.route('**/api/v1/admin/reconciliation?*', route => route.fulfill({ json: envelope(balanced) }));
  await page.route('**/api/v1/admin/reconciliation/receipts?*', route => {
    expect(route.request().method()).toBe('GET');
    const query = new URL(route.request().url()).searchParams;
    expect(query.get('page')).toBe('1');
    expect(['issues', 'pending']).toContain(query.get('scope'));
    return route.fulfill({ json: envelope(report) });
  });
  await page.route('**/api/v1/admin/exceptions?*', route => {
    const params = new URL(route.request().url()).searchParams;
    expect(params.get('eventIdx')).toBe(eventIdx);
    expect(params.get('scope')).toBe('receipt');
    return route.fulfill({ json: envelope({ items: [], liabilities: [], hasMore: false, asOf: reviewTime }) });
  });
  await page.goto('http://127.0.0.1:5175/reconciliation');
  await page.getByRole('link', { name: 'Receipt reconciliation' }).click();
  await expect(page.getByRole('button', { name: 'Differences' })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByText('9007199254740993.000001', { exact: true }).first()).toBeVisible();
  await expect(page.getByText('-0.000001', { exact: true })).toHaveCount(2);
  await expect(page.getByText('Unbalanced receipt')).toBeVisible();
  await page.getByRole('button', { name: 'Pending', exact: true }).click();
  await expect(page).toHaveURL(/scope=pending/);
  await expect(page.getByText('evm_log #4')).toBeVisible();
  await page.getByRole('link', { name: 'Inspect receipt' }).click();
  await expect(page.getByText(eventIdx, { exact: true })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Show all pending receipts' })).toBeVisible();
});

test('Receipt reconciliation does not report a clean balance on a failed read', async ({ page }) => {
  await openAdminSession(page);
  await page.route('**/api/v1/admin/reconciliation/receipts?*', route => route.fulfill({ status: 503 }));
  await page.goto('http://127.0.0.1:5175/reconciliation?book=receipts');
  await expect(page.getByText('Reconciliation unavailable. Run the check again.')).toBeVisible();
  await expect(page.getByText('No receipt allocation differences')).toHaveCount(0);
});

test('USD reconciliation keeps amounts exact, filters differences and traces the original voucher', async ({ page }) => {
  await openAdminSession(page);
  const report: AdminReconciliationData = { ...balanced, user: 1, document: 1, items: [
    { kind: 'user_available', idx: userIdx, recordedUsd: '9007199254740993.01',
      expectedUsd: '9007199254740993.00', differenceUsd: '0.01' },
    { kind: 'payment', idx: reviewOrder, merchantIdx: userIdx, orderNo: 'book-91',
      recordedUsd: '12.50', expectedUsd: '12.51', differenceUsd: '-0.01' },
  ] };
  await page.route('**/api/v1/admin/reconciliation*', route => {
    const url = new URL(route.request().url());
    const items = url.searchParams.get('scope') === 'document' ? report.items.slice(1) : report.items;
    return route.fulfill({ json: envelope({ ...report, items }) });
  });
  await page.route('**/api/v1/admin/reconciliation/evidence?*', route => {
    expect(new URL(route.request().url()).search).toBe('?kind=payment&idx=' + reviewOrder + '&page=1');
    expect(route.request().method()).toBe('GET');
    return route.fulfill({ json: envelope({ hasMore: false, items: [
      { businessType: 'payment', businessIdx: userIdx, voucherIdx: '01234567890123459', orderNo: 'book-91',
        action: 'post', amountUsd: '12.50', account: 'merchant_payable', at: reviewTime },
    ] }) });
  });
  const url = 'http://127.0.0.1:5175/overview?scope=payment&sort=newest&page=1';
  await page.goto(url);
  await expect(page.getByRole('alert')).toHaveText('USD discrepancies to review · 2');
  await page.getByRole('link', { name: 'View reconciliation' }).click();
  await expect(page.getByText('9007199254740993.00', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Transactions · 1' }).click();
  await expect(page.getByText('User available balance')).toHaveCount(0);
  await expect(page.getByText('-0.01', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Inspect', exact: true }).click();
  const evidence = page.getByRole('region', { name: 'Related records' });
  await expect(evidence.getByText('01234567890123459')).toBeVisible();
  await expect(evidence.getByText('12.50 USD')).toBeVisible();
  await page.getByRole('link', { name: 'Back to operations inbox' }).click();
  await expect(page).toHaveURL(url);
  await expect(page.getByRole('button', { name: 'Payment tracking 0' })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByLabel('Waiting time')).toHaveValue('newest');
  await expect(page.getByText('No matching items.')).toBeVisible();
  await expect(page.getByRole('alert')).toHaveText('USD discrepancies to review · 2');
});

test('USD reconciliation errors stay separate from the inbox and never report a clean result', async ({ page }) => {
  await openAdminSession(page);
  let online = false;
  await page.route('**/api/v1/admin/reconciliation*', route => online ?
    route.fulfill({ json: envelope(balanced) }) :
    route.fulfill({ status: 503, json: { code: 'SERVICE_UNAVAILABLE', message: 'offline', traceId: 'usd' } }));
  await page.goto('http://127.0.0.1:5175/overview');
  await expect(page.getByRole('alert')).toContainText('Reconciliation unavailable');
  await expect(page.getByText('No matching items.')).toBeVisible();
  await page.getByRole('link', { name: 'View reconciliation' }).click();
  await expect(page.getByText('No internal USD discrepancies found')).toHaveCount(0);
  await expect(page.getByText(/Reconciliation unavailable/)).toBeVisible();
  online = true;
  await page.getByRole('button', { name: 'Run again' }).click();
  await expect(page.getByText('No internal USD discrepancies found')).toBeVisible();
  await expect(page.getByText('9007199254740993.01')).toBeVisible();
});

test('channel health separates rate, scan and review alerts and opens the original payment', async ({ page }) => {
  await openAdminSession(page);
  const url = 'http://127.0.0.1:5175/overview?scope=delivery&sort=newest&page=1';
  const snapshot: AdminChannelHealthData = {
    asOf: reviewTime, rateSource: 'kraken', channels: [
      { networkId: 'solana-devnet', endpointConfigured: true, rates: [{ symbol: 'SOL', state: 'current' }],
        polls: [{ task: 'scan', state: 'ok', lastSuccessAt: reviewTime }], dueCount: 2,
        oldestDueAt: reviewTime - 100000, orderIdx: reviewOrder, quoteIdx: reviewQuote },
      { networkId: 'base-sepolia', endpointConfigured: true, dueCount: 0,
        rates: [{ symbol: 'ETH', state: 'unavailable' }, { symbol: 'USDC', state: 'unavailable' }],
        polls: [{ task: 'scan', state: 'failed', asset: 'ETH', lastFailureAt: reviewTime },
          { task: 'scan', state: 'ok', asset: 'USDC', lastSuccessAt: reviewTime }] },
      { networkId: 'tron-nile', endpointConfigured: false, polls: [], rates: [], dueCount: 0 },
      { networkId: 'ton-testnet', endpointConfigured: true, rates: [{ symbol: 'TON', state: 'unknown' }],
        polls: [{ task: 'verify', state: 'stalled' }], dueCount: 0 },
    ],
  };
  await page.route('**/api/v1/admin/channel-health', route => route.fulfill({ json: envelope(snapshot) }));
  await page.route(reviewPath + '?*', route => {
    expect(new URL(route.request().url()).search).toBe('?quoteIdx=' + reviewQuote);
    return route.fulfill({ json: envelope(initialReview) });
  });
  await page.goto(url);
  const panel = page.getByRole('region', { name: 'Testnet payment channels' });
  await expect(panel.getByRole('alert')).toHaveText('Needs attention · Solana Devnet / Base Sepolia / TON Testnet');
  await panel.getByRole('button', { name: 'View channels' }).click();
  await expect(panel.getByText('Due for review · 2')).toBeVisible();
  await expect(panel.getByText('Merchant payments are preview only')).toBeVisible();
  await expect(panel.getByText('USDC Scan · Poll succeeded')).toBeVisible();
  await expect(panel.getByText('ETH Scan · Poll failed')).toBeVisible();
  await expect(panel.getByText(/Last failure/)).toBeVisible();
  await expect(panel.getByText(/USDC · Asset or gas rate missing/)).toBeVisible();
  await expect(panel.getByText('TON · Rate lookup failed')).toBeVisible();
  await expect(panel.getByText('Verification · Update overdue')).toBeVisible();
  await panel.getByRole('link', { name: 'Review oldest payment' }).click();
  await expect(page.getByText('signed-payment', { exact: true }).first()).toBeVisible();
  await page.getByRole('link', { name: 'Back to operations inbox' }).click();
  await expect(page).toHaveURL(url);
  await expect(page.getByRole('button', { name: 'Webhook issues 0' })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByLabel('Waiting time')).toHaveValue('newest');
  await expect(page.getByText('No matching items.')).toBeVisible();
  await expect(panel.getByRole('alert')).toContainText('Solana Devnet');
});

test('channel health automatically discards stale results after an error and keeps the inbox available', async ({ page }) => {
  await openAdminSession(page);
  await page.clock.install();
  let offline = false;
  const eventIdx = '01234567890123458';
  await page.route('**/api/v1/admin/channel-health', route => offline ?
    route.fulfill({ status: 503, json: { code: 'SERVICE_UNAVAILABLE', message: 'offline', traceId: 'channels' } }) :
    route.fulfill({ json: envelope({ asOf: reviewTime, rateSource: 'test_sheet', channels: [
      { networkId: 'base-sepolia', endpointConfigured: false, polls: [], rates: [],
        dueCount: 1, oldestDueAt: reviewTime, orderIdx: reviewOrder, eventIdx },
    ] }) }));
  await page.goto('http://127.0.0.1:5175/overview');
  const panel = page.getByRole('region', { name: 'Testnet payment channels' });
  await panel.getByRole('button', { name: 'View channels' }).click();
  const link = panel.getByRole('link', { name: 'Review oldest independent return' });
  await expect(link).toHaveAttribute('href', '/payment-review?orderIdx=' + reviewOrder + '&eventIdx=' + eventIdx);
  offline = true;
  await page.clock.fastForward(31000);
  await expect(panel.getByText(/Channel status is unavailable/)).toBeVisible();
  await expect(link).toHaveCount(0);
  await expect(page.getByText('No matching items.')).toBeVisible();
  offline = false;
  await page.getByRole('button', { name: 'Refresh' }).click();
  await expect(link).toBeVisible();
});

test('payment review credits the full merchant amount with the original split and shows the voucher', async ({ page }) => {
  await openAdminSession(page);
  const row: AdminPaymentReviewData = {
    ...initialReview, userIdx, balanceUsd: '2.00', chainUsd: '8.00', finalizedSlot: 91234, networkFeeSol: '0.00001',
    executionState: 'finalized', solCreditState: 'ready', canAssign: false,
    history: [{ revision: 1, owner: 'Ops', operator: userIdx, nextCheckAt: reviewTime, missingEvidence: 'Awaiting confirmation', createdAt: reviewTime }],
  };
  await page.route(reviewPath + '?*', route => route.fulfill({ json: envelope(row) }));
  let posts = 0;
  await page.route(reviewPath + '/credit-sol', route => {
    expect(route.request().method()).toBe('POST');
    expect(route.request().postDataJSON()).toEqual({
      quoteIdx: reviewQuote, merchantIdx: row.merchantIdx, userIdx, amountUsd: '10.00', balanceUsd: '2.00',
      signature: row.signature, reason: 'Original payment verified', revision: 1,
    });
    posts++;
    return route.fulfill({ json: envelope({
      orderIdx: reviewOrder, merchantIdx: row.merchantIdx, amountUsd: '10.00', voucherIdx: '01234567891234567', creditedAt: reviewTime,
    }) });
  });
  await page.route('**/api/v1/admin/workbench?*', route => route.fulfill({ json: envelope({
    ...emptyWorkbench, payment: 1, items: [{
      kind: 'payment', idx: reviewOrder, quoteIdx: reviewQuote, orderNo: row.orderNo, state: 'credit_review',
    }],
  }) }));
  await page.goto('http://127.0.0.1:5175/overview?scope=payment');
  await expect(page.getByText('Received, awaiting credit review')).toBeVisible();
  await page.getByRole('link', { name: 'Review evidence' }).click();
  await expect(page.getByText('8.00 USD', { exact: true })).toBeVisible();
  await expect(page.getByText('0.00001 SOL')).toBeVisible();
  await expect(page.getByText('91234')).toBeVisible();
  const credit = page.getByRole('button', { name: 'Credit merchant payable' });
  await expect(credit).toBeDisabled();
  await page.getByLabel('Reason', { exact: true }).fill(' Original payment verified ');
  await credit.click();
  await expect(page.getByText(/Credit 10.00 USD for order book-91 to Paper Shop/)).toBeVisible();
  expect(posts).toBe(0);
  await page.getByRole('button', { name: 'Confirm', exact: true }).click();
  await expect(page.getByText(/credited 10.00 USD.*Voucher 01234567891234567/)).toBeVisible();
  await expect(credit).toHaveCount(0);
  expect(posts).toBe(1);
});

test('payment review with inconsistent merchant evidence does not offer a credit', async ({ page }) => {
  await openAdminSession(page);
  await page.route(reviewPath + '?*', route => route.fulfill({ json: envelope({
    ...initialReview, userIdx, executionState: 'finalized', solCreditState: 'blocked', canAssign: false,
  }) }));
  await page.goto('http://127.0.0.1:5175/payment-review?orderIdx=' + reviewOrder + '&quoteIdx=' + reviewQuote);
  await expect(page.getByText(/Check the original payment, receipt allocation/)).toBeVisible();
  await expect(page.locator('main form')).toHaveCount(0);
});

test('payment review records the original signature, UTC schedule and revision and returns to the inbox', async ({ page }) => {
  await openAdminSession(page);
  const detail = { ...initialReview };
  const url = 'http://127.0.0.1:5175/overview?scope=payment&sort=newest&page=1';
  await page.route('**/api/v1/admin/workbench?*', route => {
    const last = detail.history.at(-1);
    return route.fulfill({ json: envelope({ ...emptyWorkbench, payment: 1, items: [{
      kind: 'payment', idx: reviewOrder, quoteIdx: reviewQuote, orderNo: detail.orderNo,
      state: 'overdue', reviewOwner: last?.owner, reviewDueAt: last?.nextCheckAt ?? detail.reviewAfter,
    }] }) });
  });
  await page.route(reviewPath + '?*', route => {
    expect(new URL(route.request().url()).search).toBe('?quoteIdx=' + reviewQuote);
    return route.fulfill({ json: envelope(detail) });
  });
  const nextCheckAt = Date.UTC(2026, 11, 22, 9, 45);
  let saves = 0;
  await page.route(reviewPath + '/assign', route => {
    expect(route.request().method()).toBe('POST');
    expect(route.request().postDataJSON()).toEqual({ quoteIdx: reviewQuote, signature: 'signed-payment', owner: 'Night shift',
      revision: 0, missingEvidence: 'Missing block 90322', nextCheckAt });
    saves++;
    detail.history = [{ revision: 1, operator: userIdx, owner: 'Night shift', missingEvidence: 'Missing block 90322',
      nextCheckAt, createdAt: reviewTime }];
    return route.fulfill({ json: envelope({ revision: 1 }) });
  });
  await page.goto(url);
  await expect(page.getByText('Unassigned', { exact: true })).toBeVisible();
  await page.getByRole('link', { name: 'Review evidence' }).click();
  await expect(page.getByText('0.001234567', { exact: true })).toBeVisible();
  await expect(page.getByText('0.01 USD')).toBeVisible();
  await expect(page.getByText('90321')).toBeVisible();
  await page.getByLabel('Owner or team').fill(' Night shift ');
  await page.getByLabel('Missing evidence').fill('Missing block 90322');
  await page.getByLabel('Next check (UTC)').fill('2026-12-22T08:20');
  const save = page.getByRole('button', { name: 'Save review schedule' });
  await expect(save).toBeDisabled();
  await page.getByLabel('Next check (UTC)').fill('2026-12-22T09:45');
  await save.click();
  await expect(page.getByText('Handoff history')).toBeVisible();
  await expect(page.getByText(/Recorded by/)).toContainText(userIdx);
  await page.getByRole('link', { name: 'Back to operations inbox' }).click();
  await expect(page).toHaveURL(url);
  await expect(page.getByText('Review scheduled')).toBeVisible();
  await expect(page.getByText('Night shift')).toBeVisible();
  expect(saves).toBe(1);
});

test('payment review keeps a separate receipt distinct from the outgoing signature and blocks stale changes', async ({ page }) => {
  await openAdminSession(page);
  const eventIdx = '01234567890123458';
  let closed = false;
  await page.route('**/api/v1/admin/workbench?*', route => route.fulfill({ json: envelope({ ...emptyWorkbench,
    payment: 1, items: [{ kind: 'receipt', idx: reviewOrder, eventIdx, state: 'verified' }] }) }));
  await page.route(reviewPath + '?*', route => {
    expect(new URL(route.request().url()).search).toBe('?eventIdx=' + eventIdx);
    if (closed) return route.fulfill({ status: 404, json: { code: 'NOT_FOUND', message: 'closed', traceId: 'closed' } });
    const data: AdminPaymentReviewData = { ...initialReview, eventIdx, signature: 'return-signature', receiptSignature: 'incoming-signature',
      receiptState: 'verified', eventKind: 'solana_instruction', quantity: '0.000000001', sender: 'payer-wallet',
      fundingHeldUsd: '0.30', returnHeldUsd: '0.03',
      history: [{ revision: 2, operator: 'ops', owner: 'North', missingEvidence: 'Finality', nextCheckAt: reviewTime, createdAt: reviewTime - 60000 }] };
    return route.fulfill({ json: envelope(data) });
  });
  await page.route(reviewPath + '/assign', route => {
    expect(route.request().postDataJSON()).toEqual({ eventIdx, signature: 'return-signature', revision: 2, owner: 'North',
      missingEvidence: 'Finality', nextCheckAt: Date.UTC(2026, 11, 22, 10) });
    closed = true;
    return route.fulfill({ status: 409, json: { code: 'CONFLICT', message: 'changed', traceId: 'stale' } });
  });
  await page.goto('http://127.0.0.1:5175/overview');
  await page.getByRole('link', { name: 'Review evidence' }).click();
  await expect(page.getByText('incoming-signature')).toBeVisible();
  await expect(page.getByText('return-signature')).toBeVisible();
  await expect(page.getByText('solana_instruction #0')).toBeVisible();
  await expect(page.getByText('Return account reserve held').locator('..')).toContainText('0.30 USD');
  await expect(page.getByText('Return fee held', { exact: true }).locator('..')).toContainText('0.03 USD');
  await page.getByLabel('Next check (UTC)').fill('2026-12-22T10:00');
  const save = page.getByRole('button', { name: 'Save review schedule' });
  await save.click();
  await expect(page.getByText(/Refresh and check the original/)).toBeVisible();
  await expect(save).toBeDisabled();
  await page.getByRole('button', { name: 'Refresh' }).click();
  await expect(page.getByText(/no longer pending/)).toBeVisible();
  await expect(save).toHaveCount(0);
});

test('payment review waits for the Base review time even past the order deadline', async ({ page }) => {
  await openAdminSession(page);
  await page.route(reviewPath + '?*', route => route.fulfill({ json: envelope({
    ...initialReview, canAssign: false, assetId: 'base-sepolia:eth', signature: 'base-tx', reviewAfter: reviewTime + 60000,
  }) }));
  await page.goto('http://127.0.0.1:5175/payment-review?orderIdx=' + reviewOrder + '&quoteIdx=' + reviewQuote);
  await expect(page.getByText('base-tx')).toBeVisible();
  await expect(page.getByText(/Read only. Assignment/)).toBeVisible();
  await expect(page.locator('main form')).toHaveCount(0);
});

for (const item of [
  { title: 'Base payment transaction hash', assetId: 'base-sepolia:eth', signature: '0x' + 'c'.repeat(64), eventIdx: '' },
  { title: 'TON return message body hash', assetId: 'ton-testnet:ton', signature: 'd'.repeat(64), eventIdx: '01234567890123458' },
]) {
  test('payment review assigns the original ' + item.title, async ({ page }) => {
    await openAdminSession(page);
    const { assetId, signature, eventIdx } = item;
    const target = eventIdx ? { eventIdx } : { quoteIdx: reviewQuote };
    const incoming = 'e'.repeat(64);
    let assigned = false;
    await page.route(reviewPath + '?*', route => route.fulfill({ json: envelope({
      ...initialReview, assetId, signature, eventIdx, checkedSlot: undefined, lastValidHeight: undefined,
      receiptSignature: eventIdx ? incoming : undefined,
      history: assigned ? [{ revision: 1, owner: 'Ops', operator: userIdx, missingEvidence: 'Delivery',
        nextCheckAt: Date.UTC(2026, 11, 22, 10), createdAt: reviewTime }] : [],
    }) }));
    await page.route(reviewPath + '/assign', route => {
      expect(route.request().postDataJSON()).toEqual({ ...target, signature, revision: 0, owner: 'Ops',
        missingEvidence: 'Delivery', nextCheckAt: Date.UTC(2026, 11, 22, 10) });
      assigned = true;
      return route.fulfill({ json: envelope({ revision: 1 }) });
    });
    const query = eventIdx ? '&eventIdx=' + eventIdx : '&quoteIdx=' + reviewQuote;
    await page.goto('http://127.0.0.1:5175/payment-review?orderIdx=' + reviewOrder + query);
    await expect(page.getByText(item.title).locator('..')).toContainText(signature);
    if (eventIdx) await expect(page.getByText(incoming)).toBeVisible();
    await page.getByLabel('Owner or team').fill('Ops');
    await page.getByLabel('Missing evidence').fill('Delivery');
    await page.getByLabel('Next check (UTC)').fill('2026-12-22T10:00');
    await page.getByRole('button', { name: 'Save review schedule' }).click();
    await expect(page.getByText('Handoff history')).toBeVisible();
  });
}

test('operations inbox passes the settlement address version and does not substitute a later submission', async ({ page }) => {
  await openAdminSession(page);
  const row: AdminWorkbenchItem = { kind: 'address', idx: userIdx, merchantIdx: userIdx, version: 2, state: 'pending' };
  await page.route('**/api/v1/admin/workbench?*', route =>
    route.fulfill({ json: envelope({ ...emptyWorkbench, review: 1, items: [row] }) }));
  await page.route('**/api/v1/admin/settlement-addresses?*', route => {
    const query = new URL(route.request().url()).searchParams;
    expect(query.get('focusIdx')).toBe(userIdx);
    expect(query.get('version')).toBe('2');
    return route.fulfill({ json: envelope({ items: [] }) });
  });
  await page.goto('http://127.0.0.1:5175/overview');
  await expect(page.getByText('Time unavailable')).toBeVisible();
  await page.getByRole('link', { name: 'Open record' }).click();
  await expect(page.getByRole('link', { name: 'View full queue' })).toHaveAttribute('href', '/settlement-addresses');
  await expect(page.getByLabel('Decision reason')).toHaveCount(0);
});

test('enterprise binding, merchant application and platform review share the same profile', async ({ page }) => {
  const admin = await mockBackoffice(page, 'admin'), merchant = await mockBackoffice(page, 'merchant');
  admin.mustChangePassword = merchant.mustChangePassword = false;
  const shop = { idx: userIdx, email: 'merchant@example.com', status: 'active', mustChangePassword: false, enterpriseIdx: '' };
  admin.merchants.push(shop);
  let row: MerchantOnboardingData = {
    accountEmail: shop.email, enterpriseIdx: '', merchantIdx: '', revision: 0, state: 'unbound', details: {}, reason: '',
  };
  for (const realm of ['admin', 'merchant']) {
    await page.addInitScript(({ realm, raw }) => localStorage.setItem('dexwallet:' + realm + ':session',
      JSON.stringify({ generation: 'seed', token: raw })), { realm, raw: token(realm, 1) });
  }
  await page.route('**/api/v1/admin/enterprise-bindings', route => {
    expect(route.request().postDataJSON().accountIdx).toBe(shop.idx);
    shop.enterpriseIdx = '01234567890123458';
    row = { ...row, state: 'ready', enterpriseIdx: shop.enterpriseIdx };
    return route.fulfill({ json: envelope(row) });
  });
  await page.route('**/api/v1/merchant/onboarding', route => {
    if (route.request().method() === 'POST') {
      const req = route.request().postDataJSON();
      expect(req.revision).toBe(row.revision);
      row = { ...row, details: req.details, merchantIdx: '01234567890123459', revision: row.revision + 1,
        state: req.operation === 'submit' ? 'pending' : 'draft', reason: '' };
    }
    return route.fulfill({ json: envelope(row) });
  });
  await page.route('**/api/v1/admin/merchant-applications?*', route => route.fulfill({ json: envelope({ items: [row] }) }));
  await page.route('**/api/v1/admin/merchant-applications/*/review', route => {
    const req = route.request().postDataJSON();
    expect(req.revision).toBe(row.revision);
    row = { ...row, state: req.decision === 'approve' ? 'active' : 'returned', reason: req.reason, revision: row.revision + 1 };
    return route.fulfill({ json: envelope(row) });
  });
  const merchantUrl = 'http://127.0.0.1:5174/onboarding', queue = 'http://127.0.0.1:5175/merchant-applications';
  await page.goto(merchantUrl);
  await expect(page.getByText(/Ask a platform administrator/)).toBeVisible();
  await page.goto('http://127.0.0.1:5175/accounts');
  await page.getByRole('button', { name: 'Bind enterprise' }).click();
  await page.getByLabel('Reason', {exact:true}).fill('Existing main account');
  await page.getByRole('button', { name: 'Confirm', exact: true }).click();
  await expect(page.getByText(shop.enterpriseIdx || '01234567890123458', { exact: false })).toBeVisible();
  await page.goto(merchantUrl);
  await expect(page.getByLabel('Contact email')).toHaveValue(shop.email);
  await page.getByLabel('Registered enterprise name').fill('Sample Enterprise');
  await page.getByRole('button', { name: 'Save draft' }).click();
  await expect(page.getByText('Draft', {exact:true})).toBeVisible();
  for (const [label, value] of Object.entries({
    'Registration jurisdiction': 'CN', 'Registration number': 'Reg-01', 'Contact name': 'Alice',
    'Merchant display name': 'Store', 'Business purpose': 'Books',
  })) await page.getByLabel(label).fill(value);
  await page.getByRole('button', { name: 'Submit application' }).click();
  await expect(page.getByText('Awaiting review')).toBeVisible();
  await page.goto(queue);
  await page.getByRole('button', { name: /expand row/i }).click();
  await page.getByLabel('Decision reason').fill('Add the category');
  await page.getByRole('button', { name: 'Return for changes' }).click();
  await expect(page.getByRole('cell', { name: 'Returned for changes', exact: true })).toBeVisible();
  await page.goto(merchantUrl);
  await expect(page.getByText('Add the category')).toBeVisible();
  await page.getByLabel('Business purpose').fill('Books and magazines');
  await page.getByRole('button', { name: 'Submit application' }).click();
  await expect(page.getByText('Awaiting review')).toBeVisible();
  await page.goto(queue);
  await page.getByRole('button', { name: /expand row/i }).click();
  await expect(page.getByText('Books and magazines')).toBeVisible();
  await page.getByLabel('Decision reason').fill('Details checked');
  await page.getByRole('button', { name: 'Approve application' }).click();
  await expect(page.getByRole('cell', { name: 'Enabled', exact: true })).toBeVisible();
  await page.goto(merchantUrl);
  await expect(page.getByText('Enabled', {exact:true})).toBeVisible();
  await expect(page.getByText(row.merchantIdx)).toBeVisible();
});

test('settlement review switches the effective address and preserves the earlier version', async ({ page }) => {
  for (const realm of ['admin', 'merchant']) {
    const state = await mockBackoffice(page, realm);
    state.mustChangePassword = false;
    await page.addInitScript(({ realm, raw }) => localStorage.setItem('dexwallet:' + realm + ':session',
      JSON.stringify({ generation: 'settlement-test', token: raw })), { realm, raw: token(realm, 1) });
  }
  const network = 'base-sepolia', assetId = network + ':usdc', merchantIdx = userIdx;
  const first = '0x1111111111111111111111111111111111111111', second = '0x2222222222222222222222222222222222222222';
  const versions: SettlementAddressVersion[] = [{ merchantIdx, network, assetId, address: first, version: 1, state: 'approved', reason: 'Verified' }];
  await page.route('**/api/v1/merchant/settlement-addresses', route => {
    if (route.request().method() === 'POST') {
      expect(route.request().postDataJSON()).toEqual({ merchantIdx, expectedVersion: 1, network, assetId, address: second });
      const row: SettlementAddressVersion = { merchantIdx, network, assetId, address: second, version: 2, state: 'pending', reason: '' };
      versions.push(row);
      return route.fulfill({ json: envelope(row) });
    }
    const latest = versions[versions.length - 1]!, current = versions.filter(v => v.state === 'approved').at(-1)!;
    return route.fulfill({ json: envelope({ merchantIdx, latestVersion: latest.version, currentVersion: current.version,
      versions: latest === current ? [latest] : [latest, current], canSubmit: latest.state !== 'pending', assets: [{ network, assetId, symbol: 'USDC' }] }) });
  });
  await page.route('**/api/v1/merchant/settlement-addresses/1', route => route.fulfill({ json: envelope(versions[0]) }));
  await page.route('**/api/v1/admin/settlement-addresses?*', route => route.fulfill({ json: envelope({ items: versions.filter(v => v.state === 'pending') }) }));
  await page.route('**/api/v1/admin/settlement-addresses/*/2/review', route => {
    expect(route.request().postDataJSON()).toEqual({ decision: 'approve', reason: 'Verified new recipient' });
    const row = versions[1]!;
    row.state = 'approved'; row.reason = 'Verified new recipient';
    return route.fulfill({ json: envelope(row) });
  });
  const merchant = 'http://127.0.0.1:5174/settlement-addresses';
  await page.goto(merchant);
  await expect(page.getByText(first, { exact: true })).toBeVisible();
  await page.getByRole('combobox', { name: 'Network', exact: true }).selectOption(network);
  await page.getByRole('combobox', { name: 'Asset', exact: true }).selectOption(assetId);
  await page.getByLabel('Destination address', { exact: true }).fill(second);
  await page.getByRole('button', { name: 'Submit address for review' }).click();
  await expect(page.getByText('Awaiting review', { exact: true })).toBeVisible();
  await expect(page.getByText(first, { exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Submit address for review' })).toHaveCount(0);
  await page.goto('http://127.0.0.1:5175/settlement-addresses');
  await expect(page.getByText(second, { exact: true })).toBeVisible();
  await expect(page.getByText(assetId, { exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Approve address' })).toBeDisabled();
  await page.getByLabel('Decision reason').fill('Verified new recipient');
  await page.getByRole('button', { name: 'Approve address' }).click();
  await expect(page.getByText('No addresses awaiting review')).toBeVisible();
  await page.goto(merchant);
  await expect(page.getByText(second, { exact: true })).toBeVisible();
  await expect(page.getByText(first, { exact: true })).toHaveCount(0);
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.getByText(first, { exact: true })).toBeVisible();
});

test('merchant integration returns to setup after sign-in and handles unconfigured delivery', async ({ page }) => {
  const state = await mockBackoffice(page, 'merchant');
  state.mustChangePassword = false;
  const target = 'http://127.0.0.1:5174/integration';
  await page.goto(target);
  await page.getByLabel('Email', { exact: true }).fill('merchant@example.com');
  await page.getByLabel('Password', { exact: true }).fill(state.password);
  await page.getByRole('button', { name: 'Verify password and send code' }).click();
  await page.getByLabel('Email verification code').fill('123456');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page).toHaveURL(target);
  await expect(page.getByText('No key registered')).toBeVisible();
  await expect(page.getByText('No approved settlement address yet')).toBeVisible();
  await page.getByRole('tab', { name: 'Verify webhooks' }).click();
  await expect(page.getByRole('tabpanel')).toContainText('Delivery is paused');
  await expect(page.getByRole('button', { name: 'Copy example' })).toHaveCount(0);
});

test('merchant return page is selected from approved pages and disabling it requires confirmation', async ({ page }) => {
  (await mockBackoffice(page, 'merchant')).mustChangePassword = false;
  await page.addInitScript(raw => localStorage.setItem('dexwallet:merchant:session',
    JSON.stringify({ generation: 'checkoutReturn', token: raw })), token('merchant', 1));
  const target = 'https://shop.example/receipt';
  let checkoutReturn = { version: 0, targetUrl: '', allowedUrls: [target] };
  const current = () => envelope({ ...emptyIntegration, checkoutReturn });
  await page.route('**/api/v1/merchant/integration', route => route.fulfill({ json: current() }));
  await page.route('**/api/v1/merchant/checkout-return', route => {
    const enabling = checkoutReturn.version === 0;
    expect(route.request().method()).toBe('POST');
    expect(route.request().postDataJSON()).toEqual({ merchantIdx: userIdx, expectedVersion: checkoutReturn.version,
      reason: enabling ? 'New checkout' : 'Retire page',
      ...(enabling ? { operation: 'save', targetUrl: target } : { operation: 'disable' }) });
    checkoutReturn = { ...checkoutReturn, version: checkoutReturn.version + 1, targetUrl: enabling ? target : '' };
    return route.fulfill({ json: current() });
  });
  await page.goto('http://127.0.0.1:5174/integration');
  const select = page.getByRole('combobox', { name: 'Return page' });
  await expect(select.locator('option')).toHaveText(['No return link', target]);
  await select.selectOption(target);
  const save = page.getByRole('button', { name: 'Save', exact: true });
  await expect(save).toBeDisabled();
  await page.getByLabel('Reason', { exact: true }).fill('New checkout');
  await save.click();
  await expect(page.locator('.mi-return code')).toHaveText(target);
  checkoutReturn.allowedUrls = [];
  await page.getByRole('button', { name: 'Refresh' }).click();
  await expect(page.getByText('Page no longer approved')).toBeVisible();
  await select.selectOption('');
  await page.getByLabel('Reason', { exact: true }).fill('Retire page');
  const disable = page.getByRole('button', { name: 'Disable', exact: true });
  await expect(disable).toBeDisabled();
  await page.getByRole('checkbox', { name: /previous orders/ }).check();
  await disable.click();
  await expect(select).toHaveCount(0);
  await expect(page.getByText('No return link')).toBeVisible();
  expect(checkoutReturn.version).toBe(2);
});

test('merchant integration scopes settings, examples and webhook tests to the current versions', async ({ page }) => {
  (await mockBackoffice(page, 'merchant')).mustChangePassword = false;
  await page.addInitScript(raw => {
    localStorage.setItem('dexwallet:merchant:session', JSON.stringify({ generation: 'integration', token: raw }));
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: async (text: string) => {
      if (text.includes('private.pem')) throw new Error('clipboard denied');
      sessionStorage.setItem('example', text);
    } } });
  }, token('merchant', 1));
  let data: MerchantIntegrationData | undefined;
  await page.route('**/api/v1/merchant/integration', route => {
    expect(route.request().method()).toBe('GET');
    return data ? route.fulfill({ json: envelope(data) }) :
      route.fulfill({ status: 503, json: { code: 'SERVICE_UNAVAILABLE', message: 'offline', traceId: 'integration' } });
  });
  await page.goto('http://127.0.0.1:5174/integration');
  await expect(page.getByRole('alert')).toBeVisible();
  const refresh = page.getByRole('button', { name: 'Refresh' });
  data = { ...emptyIntegration, state: 'returned', reason: 'Update the registration' };
  await refresh.click();
  await expect(page.getByText(data.reason)).toBeVisible();
  await expect(page.getByRole('link', { name: 'View application' })).toHaveAttribute('href', '/onboarding');
  await expect(page.getByRole('link', { name: 'Merchant API credential' })).toHaveCount(0);
  const first: SettlementAddressVersion = { merchantIdx: userIdx, version: 2, network: 'base-sepolia',
    assetId: 'base-sepolia:usdc', address: '0x1111111111111111111111111111111111111111', state: 'approved', reason: '' };
  const next: SettlementAddressVersion = { ...first, version: 3, state: 'pending', address: '0x2222222222222222222222222222222222222222' };
  data = { ...emptyIntegration, state: 'paused', reason: 'Confirm ownership', balancePaymentsEnabled: false,
    currentVersion: 2, latestVersion: 3, addresses: [next, first],
    credential: { ...emptyIntegration.credential, version: 4, state: 'active', fingerprint: 'abc'.repeat(21) + '0' },
    webhook: { version: 2, available: true, endpoint: 'https://shop.example/notify', audience: 'test:merchant_webhook',
      publicKey: 'platformKey', testState: 'delivered', testCreatedAt: Date.UTC(2026, 11, 22, 5) } };
  await refresh.click();
  await expect(page.getByText(/Confirm ownership/)).toBeVisible();
  await expect(page.getByText('Delivered', { exact: true })).toBeVisible();
  await expect(page.getByText('2026-12-22 05:00:00 UTC')).toBeVisible();
  await expect(page.getByRole('link', { name: 'Settlement addresses' })).toHaveAttribute('href', '/settlement-addresses');
  await expect(page.getByText(first.address).locator('..')).toContainText('Approved');
  await expect(page.getByText(next.address).locator('..')).toContainText('Awaiting review');
  await expect(page.locator('pre').first()).toContainText(userIdx + ' 4 local:merchant_api private.pem');
  const copy = page.getByRole('button', { name: 'Copy example' });
  await copy.first().click();
  await expect(page.getByText(/Clipboard unavailable/)).toBeVisible();
  await page.getByRole('tab', { name: 'Create and close orders' }).click();
  await copy.click();
  const example = () => page.evaluate(() => JSON.parse(sessionStorage.getItem('example')!));
  expect(await example()).toMatchObject({ orderNo: 'books-12', amountUsd: '12.50', methods: ['balance'] });
  await page.getByRole('tab', { name: 'Verify webhooks' }).click();
  await copy.click();
  expect(await example()).toEqual({ merchantIdx: userIdx, audience: data.webhook.audience, publicKey: data.webhook.publicKey });
  data = { ...emptyIntegration, credential: { ...emptyIntegration.credential, state: 'revoked', version: 5 },
    webhook: { ...data.webhook, version: 3, testState: 'none', testCreatedAt: 0 } };
  await refresh.click();
  await expect(page.getByText('No test for this URL version')).toBeVisible();
  await expect(page.getByText('Revoked', { exact: true })).toBeVisible();
  await expect(page.locator('pre')).toHaveCount(0);
  await expect(page.getByText('Delivered', { exact: true })).toHaveCount(0);
});

test('merchant registers only a public key and confirms credential rotation and revocation', async ({ page }) => {
  const merchant = await mockBackoffice(page, 'merchant');
  merchant.mustChangePassword = false;
  await page.addInitScript(raw => localStorage.setItem('dexwallet:merchant:session', JSON.stringify({ generation: 'keys', token: raw })), token('merchant', 1));
  const keys = Array.from({ length: 2 }, () => generateKeyPairSync('ec', { namedCurve: 'P-256' }).publicKey.export({ type: 'spki', format: 'pem' }).toString().trim());
  let row: MerchantAPICredentialData = { merchantIdx: userIdx, audience: 'local_merchant_api', version: 0, canManage: true, state: 'none', fingerprint: '' };
  let changes = 0;
  await page.route('**/api/v1/merchant/api-credential', route => {
    if (route.request().method() === 'POST') {
      const body = route.request().postDataJSON();
      expect(body.merchantIdx).toBe(userIdx);
      expect(body.expectedVersion).toBe(row.version);
      expect(body.reason).toBe('integration');
      if (body.operation === 'register') expect(body.publicKey).toBe(keys[changes]);
      else { expect(body.operation).toBe('revoke'); expect(body.publicKey).toBeUndefined(); }
      changes++;
      row = { ...row, version: changes, state: body.operation === 'register' ? 'active' : 'revoked',
        fingerprint: body.operation === 'register' ? 'fingerprint-' + changes : '' };
    }
    return route.fulfill({ json: envelope(row) });
  });
  await page.goto('http://127.0.0.1:5174/overview');
  await page.getByRole('link', { name: 'Integration settings' }).click();
  await page.getByRole('link', { name: 'Merchant API credential' }).click();
  await expect(page.getByText('No key registered')).toBeVisible();
  const input = page.getByLabel('Enterprise public key (PEM)');
  await input.fill('-----BEGIN PRIVATE KEY-----');
  await expect(input).toHaveValue('');
  await expect(page.getByRole('alert')).toContainText('PUBLIC KEY');
  expect(changes).toBe(0);
  await input.fill(keys[0]!);
  await page.getByLabel('Reason', { exact: true }).fill('integration');
  await page.getByRole('button', { name: 'Register public key' }).click();
  await expect(page.getByText('fingerprint-1')).toBeVisible();
  await page.getByText('Enterprise server integration', { exact: true }).click();
  const sample = page.getByRole('link', { name: 'Download the signed request example' });
  await expect(sample).toHaveAttribute('download', 'merchant_api_check.mjs');
  const response = await page.request.get(new URL((await sample.getAttribute('href'))!, page.url()).href);
  expect(response.status()).toBe(200);
  expect(await response.text()).toContain("from 'node:crypto'");
  await expect(page.locator('pre')).toContainText(userIdx + ' 1 ' + row.audience);
  await input.fill(keys[1]!);
  await page.getByLabel('Reason', { exact: true }).fill('integration');
  await expect(page.getByRole('button', { name: 'Rotate key' })).toBeDisabled();
  await page.getByRole('checkbox', { name: /version 1/ }).check();
  await page.getByRole('button', { name: 'Rotate key' }).click();
  await expect(page.getByText('fingerprint-2')).toBeVisible();
  await page.getByRole('combobox', { name: 'Credential action' }).selectOption('revoke');
  await page.getByLabel('Reason', { exact: true }).fill('integration');
  await page.getByRole('checkbox', { name: /version 2/ }).check();
  await page.getByRole('button', { name: 'Revoke credential' }).click();
  await expect(page.getByText('Revoked', { exact: true })).toBeVisible();
  await page.reload();
  await expect(page.getByText('Revoked', { exact: true })).toBeVisible();
  expect(changes).toBe(3);
});

test('merchant dashboard shows posted income and preserves filtered order links', async ({ page }) => {
  (await mockBackoffice(page, 'merchant')).mustChangePassword = false;
  await page.addInitScript(raw => localStorage.setItem('dexwallet:merchant:session', JSON.stringify({ generation: 'dashboard', token: raw })), token('merchant', 1));
  const data: MerchantDashboardData = { ...emptyDashboard, orderCount: 83, todayPaidCount: 19, todayPaidUsd: '1294.50',
    openCount: 12, processingCount: 2, refundingCount: 1, refundingUsd: '12.50', attentionCount: 1,
    refundHeldUsd: '0.00', settlementHeldUsd: '200.00', availableUsd: '1940.90' };
  const order: MerchantOrderData = {
    idx: userIdx, orderNo: 'books-12', merchantName: data.displayName, title: 'Sketchbook', amountUsd: '12.50',
    methods: ['balance'], note: '', validMinutes: 15, state: 'paid', createdAt: data.asOf - 900000,
    expiresAt: data.asOf, postedAt: data.asOf - 300000, payUrl: '', telegramUrl: '',
    webhookAttention: true, refundState: 'awaiting_funds',
  };
  await page.route('**/api/v1/merchant/dashboard', route => route.fulfill({ json: envelope(data) }));
  await page.route('**/api/v1/merchant/orders?*', route => {
    const view = new URL(route.request().url()).searchParams.get('view');
    return route.fulfill({ json: envelope({ items: view === 'processing' ? [] : [order] }) });
  });
  await page.route('**/api/v1/merchant/orders/books-12', route => route.fulfill({ json: envelope(order) }));
  await page.goto('http://127.0.0.1:5174/overview');
  await expect(page.getByRole('link', { name: /Available to settle/ })).toContainText('1,940.90');
  await expect(page.getByRole('link', { name: /Available to settle/ })).toHaveAttribute('href', '/settlements');
  await expect(page.getByRole('link', { name: /Payments today/ })).toContainText('1,294.50');
  await expect(page.getByRole('link', { name: /Refunds in progress/ })).toContainText('12.50');
  await expect(page.getByRole('link', { name: 'Review webhook failure' })).toHaveAttribute('href', '/webhook?orderNo=books-12');
  await expect(page.getByRole('button', { name: 'Needs attention' })).toHaveAttribute('aria-pressed', 'true');
  await page.getByRole('combobox').selectOption('zh-CN');
  await expect(page.getByRole('link', { name: /退款中/ })).toContainText('原单合计 12.50');
  await expect(page.getByRole('link', { name: '退款进度 · 待补资' })).toBeVisible();
  await page.getByRole('combobox').selectOption('en');
  await page.getByRole('link', { name: 'View full list' }).click();
  await expect(page.getByLabel('Filter orders')).toHaveValue('attention');
  await page.getByRole('link', { name: 'books-12' }).click();
  await expect(page).toHaveURL(/orders\/view\/books-12\?view=attention$/);
  await page.locator('.desktop-page').getByRole('link', { name: 'Payment orders', exact: true }).click();
  await expect(page.getByLabel('Filter orders')).toHaveValue('attention');
  await page.getByLabel('Filter orders').selectOption('processing');
  await expect(page.getByText('No matching orders')).toBeVisible();
  await page.getByRole('link', { name: 'Overview' }).click();
  await page.getByRole('link', { name: /Payments today/ }).click();
  await expect(page.getByLabel('Filter orders')).toHaveValue('today');
  await expect(page.getByText('2026-12-22 08:25:00 UTC')).toBeVisible();
  await page.goto('http://127.0.0.1:5174/orders?view=today&page=2');
  await page.getByLabel('Merchant order number', { exact: true }).fill(order.orderNo);
  await expect(page.getByRole('link', { name: 'Open by merchant order number' })).toHaveAttribute('href', '/orders/view/books-12?view=today&page=2');
  await page.getByRole('link', { name: 'books-12' }).click();
  await page.locator('.desktop-page').getByRole('link', { name: 'Payment orders', exact: true }).click();
  await expect(page).toHaveURL(/orders\?view=today&page=2$/);
  await expect(page.getByRole('link', { name: 'books-12' })).toBeVisible();
  await expect(page.getByLabel('Filter orders')).toHaveValue('today');
});

test('merchant dashboard handles an outage, setup, paused collection and first order', async ({ page }) => {
  (await mockBackoffice(page, 'merchant')).mustChangePassword = false;
  await page.addInitScript(raw => localStorage.setItem('dexwallet:merchant:session', JSON.stringify({ generation: 'setup', token: raw })), token('merchant', 1));
  let data: MerchantDashboardData | undefined;
  await page.route('**/api/v1/merchant/dashboard', route => data ? route.fulfill({ json: envelope(data) }) :
    route.fulfill({ status: 503, json: { code: 'SERVICE_UNAVAILABLE', message: 'offline', traceId: 'dashboard' } }));
  await page.goto('http://127.0.0.1:5174/overview');
  await expect(page.getByRole('alert')).toBeVisible();
  const refresh = page.getByRole('button', { name: 'Refresh' });
  const create = page.getByRole('link', { name: 'Create payment order' });
  data = { ...emptyDashboard, state: 'returned', reason: 'Update registration', asOf: 0 };
  await refresh.click();
  await expect(page.getByText(data.reason)).toBeVisible();
  await expect(create).toHaveCount(0);
  await expect(page.getByRole('link', { name: /Available to settle/ })).toHaveCount(0);
  data = { ...emptyDashboard, state: 'paused', reason: 'Under review', availableUsd: '24.00' };
  await refresh.click();
  await expect(page.getByRole('status')).toContainText(data.reason);
  await expect(page.getByRole('link', { name: /Available to settle/ })).toContainText('24.00');
  await expect(create).toHaveCount(0);
  data = emptyDashboard;
  await refresh.click();
  await expect(page.getByText(/your first payment QR code/)).toBeVisible();
  await expect(create).toBeVisible();
});

test('merchant order filters, complete CSV export and payment timeline follow the selected scope', async ({ page }) => {
  (await mockBackoffice(page, 'merchant')).mustChangePassword = false;
  await page.addInitScript(raw => localStorage.setItem('dexwallet:merchant:session', JSON.stringify({ generation: 'history', token: raw })), token('merchant', 1));
  const at = Date.UTC(2026, 11, 22, 12);
  const order: MerchantOrderData = {
    idx: userIdx, orderNo: 'books-A', title: '=SUM(2,3) "纸张"\nA', merchantName: 'Paper Shop', note: 'private-note',
    amountUsd: '12.50', state: 'paid', paidMethod: 'combined', methods: ['combined'], feeUsd: '0.03', validMinutes: 15,
    createdAt: at, expiresAt: at + 900000, postedAt: at + 5000, refundState: 'refunded', deliveryState: 'attention',
    webhookAttention: true, payUrl: 'https://example.test/private-link', telegramUrl: '', paidBalanceUsd: '2.00', paidChainUsd: '10.50',
    timeline: [
      { kind: 'created', at }, { kind: 'paid', at: at + 5000 }, { kind: 'refund_submitted', at: at + 6000 },
      { kind: 'refund_approved', at: at + 7000 }, { kind: 'refunded', at: at + 8000 },
      { kind: 'delivery_attempt', at: at + 9000, attempt: 2, eventVersion: 2, outcome: 'timeout' },
    ],
  };
  const expected = {
    orderNo: order.orderNo, orderIdx: order.idx, createdFrom: '2026-12-01', createdTo: '2026-12-22',
    minUsd: '12.00', maxUsd: '12.50', paymentState: 'paid', refundState: 'refunded', deliveryState: 'attention',
  };
  let exports = 0;
  await page.route('**/api/v1/merchant/orders?*', route => {
    const params = new URL(route.request().url()).searchParams;
    const match = Object.entries(expected).every(([k, v]) => params.get(k) === v);
    return route.fulfill({ json: envelope({ items: match ? [order] : [] }) });
  });
  await page.route('**/api/v1/merchant/orders/books-A', route => route.fulfill({ json: envelope(order) }));
  await page.route('**/api/v1/merchant/order-export?*', route => {
    expect(Object.fromEntries(new URL(route.request().url()).searchParams)).toEqual(expected);
    exports++;
    if (exports === 1) return route.fulfill({ status: 503, json: { code: 'SERVICE_UNAVAILABLE', message: 'offline', traceId: 'orders' } });
    if (exports === 2) return route.fulfill({ json: envelope({ state: 'too_many', limit: 1000, items: [] }) });
    return route.fulfill({ json: envelope({ state: 'ready', limit: 1000, items: [order] }) });
  });
  await page.goto('http://127.0.0.1:5174/orders');
  await page.getByLabel('Merchant order number', { exact: true }).fill(expected.orderNo);
  await page.getByLabel('Platform order ID').fill(expected.orderIdx);
  await page.getByLabel('Created from (UTC)').fill(expected.createdFrom);
  await page.getByLabel('Created through (UTC)').fill(expected.createdTo);
  await page.getByLabel('Minimum (USD)').fill(expected.minUsd);
  await page.getByLabel('Maximum (USD)').fill(expected.maxUsd);
  await page.getByLabel('Order status').selectOption('paid');
  await page.getByLabel('Refund status').selectOption('refunded');
  await page.getByLabel('Webhook status').selectOption('attention');
  const generate = page.getByRole('button', { name: 'Export results (CSV)' });
  await expect(generate).toHaveCount(0);
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  const detail = page.getByRole('link', { name: order.orderNo, exact: true });
  await expect(detail).toBeVisible();
  await generate.click();
  await expect(page.getByRole('alert')).toBeVisible();
  await generate.click();
  await expect(page.getByText(/Narrow the filters/)).toBeVisible();
  await expect(page.getByRole('link', { name: /Download CSV/ })).toHaveCount(0);
  await generate.click();
  const download = page.waitForEvent('download');
  await page.getByRole('link', { name: 'Download CSV (1)' }).click();
  const file = await download;
  expect(file.suggestedFilename()).toBe('orders.csv');
  const csv = await readFile((await file.path())!, 'utf8');
  expect(csv).toContain("\"'=SUM(2,3) \"\"纸张\"\"\nA\"");
  expect(csv).toContain('2026-12-22 12:00:05 UTC');
  expect(csv).not.toContain('private-');
  await detail.click();
  await expect(page.getByText('10.50', { exact: true })).toBeVisible();
  await expect(page.getByText('2026-12-22 12:15:00 UTC', { exact: true })).toBeVisible();
  const events = page.locator('.bo-timeline');
  await expect(events.getByRole('listitem')).toHaveCount(6);
  await expect(events).toContainText('Refund approved for payout');
  await expect(events).toContainText('Refund completed');
  await expect(events).toContainText('Refund webhook attempt 2 · Timed out');
  await page.locator('.desktop-page').getByRole('link', { name: 'Payment orders', exact: true }).click();
  await expect(page.getByLabel('Created through (UTC)')).toHaveValue(expected.createdTo);
  await expect(detail).toBeVisible();
  await page.getByRole('button', { name: 'Reset filters' }).click();
  await expect(page).toHaveURL(/\/orders$/);
  await expect(page.getByLabel('Refund status')).toHaveValue('');
});

test('merchant shares a fixed order and the payer can inspect it and see its closure', async ({ page }) => {
  const merchant = await mockBackoffice(page, 'merchant');
  merchant.mustChangePassword = false;
  await page.addInitScript(raw => localStorage.setItem('dexwallet:merchant:session', JSON.stringify({ generation: 'orders', token: raw })), token('merchant', 1));
  await mockAccount(page);
  await seedSession(page);
  const share = '1234567890abcdef1234567890abcdef';
  const origin = 'http://127.0.0.1:5173';
  const order: MerchantOrderData = {
    idx: userIdx, orderNo: 'books-12', merchantName: 'Paper Shop', title: 'Sketchbook', amountUsd: '12.50',
    methods: ['balance'], note: 'Private shelf reference', validMinutes: 15, state: 'open', createdAt: Date.now(),
    expiresAt: Date.now() + 900000, payUrl: origin + '/#/checkout/' + share, telegramUrl: '',
  };
  await page.route('**/api/v1/merchant/onboarding', route => route.fulfill({ json: envelope({ state: 'active' }) }));
  await page.route('**/api/v1/merchant/orders', route => {
    expect(route.request().postDataJSON()).toEqual({ orderNo: order.orderNo, title: order.title, note: order.note, amountUsd: '12.50', validMinutes: 15, methods: ['balance'] });
    return route.fulfill({ json: envelope(order) });
  });
  await page.route('**/api/v1/merchant/orders?*', route => route.fulfill({ json: envelope({ items: [order] }) }));
  await page.route('**/api/v1/merchant/orders/books-12', route => route.fulfill({ json: envelope(order) }));
  await page.route('**/api/v1/merchant/orders/books-12/close', route => {
    expect(route.request().method()).toBe('POST');
    order.state = 'closed';
    return route.fulfill({ json: envelope(order) });
  });
  const lookups: string[] = [];
  await page.route('**/api/v1/user/merchant-checkout', route => {
    lookups.push(route.request().postDataJSON().code);
    return route.fulfill({ json: envelope({ idx: order.idx, merchantName: order.merchantName, title: order.title,
      amountUsd: order.amountUsd, methods: order.methods, state: order.state, expiresAt: order.expiresAt, shareToken: share }) });
  });
  await page.goto('http://127.0.0.1:5174/overview');
  await page.getByRole('link', { name: 'Create payment order' }).click();
  await page.getByLabel('Merchant order number').fill(order.orderNo);
  await page.getByLabel('Item title').fill(order.title);
  await page.getByLabel('Order amount (USD)').fill(order.amountUsd);
  await page.getByLabel('Internal merchant note').fill(order.note);
  await page.getByRole('button', { name: 'Create payment order' }).click();
  await expect(page.getByText(order.note)).toBeVisible();
  await expect(page.getByRole('link', { name: 'Open checkout' })).toHaveAttribute('href', order.payUrl);
  await expect(page.locator('canvas')).toBeVisible();
  const download = page.waitForEvent('download');
  await page.getByRole('button', { name: 'Save QR code' }).click();
  const png = await download;
  expect(png.suggestedFilename()).toBe(order.orderNo + '.png');
  const image = await readFile((await png.path())!);
  const userModules = createRequire(new URL('../../apps/user/package.json', import.meta.url));
  await page.addScriptTag({ path: userModules.resolve('@zxing/browser/umd/zxing-browser.min.js') });
  const scanned = await page.evaluate(async data => {
    type Reader = { decodeFromImageUrl(url: string): Promise<{ getText(): string }> };
    const { ZXingBrowser } = window as typeof window & { ZXingBrowser: { BrowserQRCodeReader: new () => Reader } };
    return (await new ZXingBrowser.BrowserQRCodeReader().decodeFromImageUrl(data)).getText();
  }, 'data:image/png;base64,' + image.toString('base64'));
  expect(scanned).toBe(order.payUrl);

  await page.goto(origin + '/#/pay?manual=1');
  await page.getByRole('button', { name: 'Enter receive link or code' }).click();
  await page.getByLabel('Receive link or code').fill(scanned);
  await expect(page.getByLabel('Transfer amount (USD)')).toHaveCount(0);
  await page.getByRole('button', { name: 'Merchant checkout' }).click();
  await expect(page).toHaveURL(order.payUrl);
  await expect(page.getByText('12.50 USD')).toBeVisible();
  await expect(page.getByText('Merchant · Paper Shop')).toBeVisible();
  await expect(page.getByText(order.note)).toHaveCount(0);
  expect(lookups).toContain(order.payUrl);

  await page.goto('http://127.0.0.1:5174/orders');
  await page.getByRole('link', { name: order.orderNo }).click();
  await page.getByRole('button', { name: 'Close order' }).click();
  await page.getByRole('button', { name: 'Confirm closure' }).click();
  await expect(page.getByText('Closed', { exact: true })).toBeVisible();
  await expect(page.locator('canvas')).toHaveCount(0);
  await page.goto(order.payUrl);
  await expect(page.getByText('Order closed')).toBeVisible();
  await expect(page.getByText('12.50 USD')).toBeVisible();
  expect(lookups).toContain(share);
});

test('merchant webhook settings, failed attempts and confirmed redelivery', async ({ page }) => {
  const merchant = await mockBackoffice(page, 'merchant');
  merchant.mustChangePassword = false;
  await page.addInitScript(raw => localStorage.setItem('dexwallet:merchant:session', JSON.stringify({ generation: 'hooks', token: raw })), token('merchant', 1));
  const url = 'https://shop.example/receive';
  const row = { eventIdx: 'event123', orderNo: 'books-123', state: 'attention', endpointVersion: 1,
    attempts: 6, createdAt: Date.now(), dueAt: 0, lastOutcome: 'http_error', httpStatus: 503 };
  const data = { merchantIdx: userIdx, available: true, publicKey: 'verificationKey', audience: 'local:merchant_webhook',
    version: 0, endpoint: '', items: [] as typeof row[] };
  await page.route('**/api/v1/merchant/webhook**', route => {
    const req = route.request();
    if (req.url().includes('/attempts?')) {
      expect(new URL(req.url()).searchParams.get('eventIdx')).toBe(row.eventIdx);
      return route.fulfill({ json: envelope({ items: [{ attempt: 6, endpointVersion: 1, outcome: 'http_error', httpStatus: 503,
        startedAt: row.createdAt, finishedAt: row.createdAt + 200 }] }) });
    }
    if (req.method() === 'POST') {
      const cmd = req.postDataJSON();
      expect(cmd.merchantIdx).toBe(userIdx);
      expect(cmd.expectedVersion).toBe(data.version);
      expect(cmd.reason).toBe('approved');
      if (cmd.operation === 'save') {
        expect(cmd.endpoint).toBe(url);
        data.version = 1; data.endpoint = url; data.items = [row];
      } else if (cmd.operation === 'retry') {
        expect(cmd.eventIdx).toBe(row.eventIdx);
        expect(cmd.expectedAttempts).toBe(row.attempts);
        row.state = 'delivered'; row.lastOutcome = 'accepted'; row.httpStatus = 200; row.attempts++;
      } else {
        expect(cmd.operation).toBe('disable');
        data.version++; data.endpoint = '';
      }
    }
    return route.fulfill({ json: envelope(data) });
  });
  await page.goto('http://127.0.0.1:5174/overview');
  await page.getByRole('link', { name: 'Integration settings' }).click();
  await page.getByRole('link', { name: 'Payment webhooks' }).click();
  await expect(page.getByText('verificationKey')).toBeVisible();
  const reason = page.getByLabel('Reason', { exact: true });
  await page.getByLabel('Callback URL').fill(url);
  await reason.fill('approved');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByRole('cell', { name: 'Needs attention HTTP error 503' })).toBeVisible();
  await expect(page.getByRole('link', { name: row.orderNo })).toHaveAttribute('href', '/orders/view/' + row.orderNo);
  await page.getByRole('button', { name: 'View attempts' }).click();
  await expect(page.getByRole('cell', { name: '503', exact: true })).toBeVisible();
  const retry = page.getByRole('button', { name: 'Retry delivery' });
  await expect(retry).toBeDisabled();
  await reason.fill('approved');
  await retry.click();
  await expect(page.getByText('Confirm resending the original event to the current URL')).toBeVisible();
  await retry.last().click();
  await expect(page.getByRole('cell', { name: 'Delivered Accepted 200' })).toBeVisible();
  await reason.fill('approved');
  await page.getByRole('button', { name: 'Disable', exact: true }).click();
  await expect(page.getByLabel('Callback URL')).toHaveValue('');
  await expect(page.getByRole('button', { name: 'Send test event' })).toBeDisabled();
});

test('merchant balance refund reserves the full payment and credits only after admin review', async ({ page }) => {
  for (const realm of ['merchant', 'admin']) {
    (await mockBackoffice(page, realm)).mustChangePassword = false;
    await page.addInitScript(({ key, raw }) => localStorage.setItem(key, JSON.stringify({ generation: 'refund', token: raw })),
      { key: 'dexwallet:' + realm + ':session', raw: token(realm, 1) });
  }
  await mockAccount(page);
  await seedSession(page);
  const shareToken = 'a'.repeat(32), paymentIdx = '01111111111111111', refundIdx = '02222222222222222';
  const order = { idx: userIdx, orderNo: 'book', merchantName: 'Paper Shop', title: 'Sketchbook', amountUsd: '12.50', paidAt: Date.now(),
    methods: ['balance'], paidMethod: 'balance', paymentIdx, feeUsd: '0.00', state: 'paid', expiresAt: Date.now() + 900000 };
  let state = '', attempts = 0;
  const refund = () => ({ refundState: state, refundIdx, refundAmountUsd: order.amountUsd, refundAttempt: 1, refundReason: 'duplicate purchase' });
  const details = () => ({ ...order, refundEnabled: true, refundableUsd: state ? '0.00' : order.amountUsd, ...(state && refund()) });
  await page.route('**/api/v1/merchant/orders/book', route => route.fulfill({ json: envelope(details()) }));
  await page.route('**/api/v1/merchant/orders/book/refund', route => {
    expect(route.request().postDataJSON()).toEqual({ paymentIdx, amountUsd: order.amountUsd, reason: 'duplicate purchase', attempt: 1 });
    state = ++attempts === 1 ? 'awaiting_funds' : 'pending';
    return route.fulfill({ json: envelope(details()) });
  });
  const adminRow = () => ({ ...order, state, merchantIdx: userIdx, payerIdx: '03333333333333333', idx: refundIdx, reason: 'duplicate purchase',
    attempt: 1, createdAt: Date.now(), reviewedAt: state === 'refunded' ? Date.now() : 0 });
  await page.route('**/api/v1/admin/balance-refunds?*', route => route.fulfill({ json: envelope({ items: [adminRow()] }) }));
  await page.route('**/api/v1/admin/balance-refunds/*/review', route => {
    expect(route.request().postDataJSON()).toEqual({ paymentIdx, amountUsd: order.amountUsd, decision: 'approve', reason: 'verified' });
    state = 'refunded';
    return route.fulfill({ json: envelope(adminRow()) });
  });
  await page.route('**/api/v1/user/merchant-checkout', route => route.fulfill({ json: envelope({ ...order, shareToken, ...refund() }) }));
  await page.route('**/api/v1/user/account-entries?*', route => route.fulfill({ json: envelope({ nextCursor: '', entries: [{
    idx: '04444444444444444', voucherIdx: '05555555555555555', businessType: 'merchant_refund', businessIdx: refundIdx, merchantOrderToken: shareToken,
    action: 'post', kind: 'usd_balance', unit: 'USD', direction: 'in', amount: '12.50', balanceAfter: '12.50',
    balancePart: 'available', activity: 'posted', createdAt: new Date().toISOString(),
  }] }) }));
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  const merchant = 'http://127.0.0.1:5174/orders/view/book', admin = 'http://127.0.0.1:5175/balance-refunds';
  await page.goto(merchant);
  await expect(button('Request full refund')).toBeDisabled();
  await page.getByLabel('Refund reason').fill('duplicate purchase');
  await button('Request full refund').click();
  await button('Submit refund request').click();
  await expect(page.getByText('Awaiting funds', { exact: true })).toBeVisible();
  await page.goto(admin);
  await button('View request').click();
  await page.getByLabel('Decision reason').fill('verified');
  await expect(button('Approve refund')).toBeDisabled();
  await page.goto(merchant);
  await button('Retry reservation').click();
  await button('Submit refund request').click();
  await expect(page.getByText('Pending review', { exact: true })).toBeVisible();
  await page.goto(admin);
  await button('View request').click();
  await page.getByLabel('Decision reason').fill('verified');
  await button('Approve refund').click();
  await button('Confirm decision').click();
  await expect(page.getByText('Refunded', { exact: true })).toBeVisible();
  await page.goto(merchant);
  await expect(page.getByText('Refunded', { exact: true })).toBeVisible();
  await expect(button('Request full refund')).toHaveCount(0);
  await page.goto('http://127.0.0.1:5173/#/checkout/' + shareToken);
  await expect(page.getByText('Returned to your USD balance with no fee · 12.50 USD')).toBeVisible();
  await page.getByRole('link', { name: 'View USD statement' }).click();
  await expect(page.getByText('Merchant refund', { exact: true }).first()).toBeVisible();
  await page.getByRole('link', { name: refundIdx }).click();
  await expect(page.getByText('Order paid', { exact: true })).toBeVisible();
  expect(attempts).toBe(2);
});

for (const combined of [false, true]) test(combined ?
  'merchant combined SOL refund separates the balance, chain principal and pending receipt' :
  'merchant SOL refund locks a quoted principal and shows approval separately from payout', async ({ page }) => {
  for (const realm of ['merchant', 'admin']) {
    (await mockBackoffice(page, realm)).mustChangePassword = false;
    await page.addInitScript(({ key, raw }) => localStorage.setItem(key, JSON.stringify({ generation: 'sol-refund', token: raw })),
      { key: 'dexwallet:' + realm + ':session', raw: token(realm, 1) });
  }
  await mockAccount(page);
  await seedSession(page);
  const shareToken = 'b'.repeat(32), paymentIdx = '01111111111111111', quoteIdx = '02333333333333333';
  const order = { idx: userIdx, orderNo: 'book', merchantName: 'Paper Shop', title: 'Sketchbook', amountUsd: combined ? '14.00' : '10.00', paidAt: Date.now(),
    methods: [combined ? 'combined' : 'chain'], paidMethod: combined ? 'combined' : 'chain', paymentIdx, feeUsd: '0.00', state: 'paid', expiresAt: Date.now() + 900000 };
  let state = '', funds = false, readOnly = combined;
  const total = combined ? '16.00' : '12.00';
  const terms = { ...(combined && { balanceUsd: '4.00' }), principalSol: '0.1', principalUsd: '12.00', feeCapUsd: '0.00', refundUsdPerSol: '120' };
  const reason = 'duplicate purchase';
  let increased = false;
  const details = () => ({ ...order, solRefundPreviewAvailable: !state, ...(state && { refundState: state, refundIdx: quoteIdx,
    ...(['exhausted', 'retry_ready'].includes(state) && { refundEnabled: true, refundSolSignature: 'failed-wire', refundMerchantGasSol: '0.000005' }),
    ...(state === 'refunded' && { refundSolSignature: 'refund-wire', refundMerchantGasSol: '0.000005', refundChargedFeeUsd: '0.00' }),
    ...(combined && { refundBalanceUsd: '4.00', refundChainUsd: '12.00' }),
    refundSol: '0.1', refundAmountUsd: total, refundFeeCapUsd: '0.00', refundUsdPerSol: '120', refundFeeCapSol: increased ? '0.00001' : '0.000005', refundReason: reason }) });
  await page.route('**/api/v1/merchant/orders/book', route => route.fulfill({ json: envelope(details()) }));
  await page.route('**/api/v1/merchant/orders/book/sol-refund-preview', route => {
    expect(route.request().method()).toBe('POST');
    return route.fulfill({ json: envelope({ ...terms, paymentIdx, orderNo: 'book', walletHint: '9ucco…VUVGf', originalUsdPerSol: '100',
      originalGasSol: '0.00001', paidSol: '0.10001', networkFeeSol: '0.000005', networkFeeUsd: '0.0006', expiresAt: Date.now() + 30000,
      estimatedDebitUsd: total, executionEnabled: !readOnly, ...(funds ? { quoteIdx, availableUsd: total, shortfallUsd: '0.00' } :
        { availableUsd: order.amountUsd, shortfallUsd: '2.00' }) }) });
  });
  await page.route('**/api/v1/merchant/orders/book/sol-refund', route => {
    expect(route.request().postDataJSON()).toEqual({ paymentIdx, quoteIdx, ...terms, feeCapSol: '0.000005', reason });
    state = 'pending';
    return route.fulfill({ json: envelope(details()) });
  });
  const increase = { quoteIdx: '03222222222222222', refundIdx: quoteIdx, payoutSignature: 'failed-wire', refundUsdPerSol: '120',
    addedSol: '0.000005', addedUsd: '0.00', feeCapSol: '0.00001', feeCapUsd: '0.00' };
  let expired = true;
  await page.route('**/api/v1/merchant/orders/book/sol-refund-fee-preview', route => {
    expect(route.request().method()).toBe('POST');
    return route.fulfill({ json: envelope({ ...increase, remainingSol: '0', retryFeeSol: '0.000005',
      ...(increased && { quoteIdx: undefined, addedSol: '0', remainingSol: '0.000005' }),
      availableUsd: '0.00', shortfallUsd: '0.00', expiresAt: Date.now() + (expired ? -1000 : 30000) }) });
  });
  await page.route('**/api/v1/merchant/orders/book/sol-refund-fee', route => {
    expect(route.request().postDataJSON()).toEqual(increase);
    expect(increased).toBe(false);
    increased = true;
    state = 'retry_ready';
    return route.fulfill({ json: envelope(details()) });
  });
  const adminRow = () => ({ ...order, ...terms, state, merchantIdx: userIdx, idx: quoteIdx, reason, feeCapSol: '0.000005',
    submittedAt: Date.now(), recipient: '9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf', paymentSignature: 'original-payment' });
  await page.route('**/api/v1/admin/sol-refunds?*', route => route.fulfill({ json: envelope({ items: [adminRow()] }) }));
  await page.route('**/api/v1/admin/sol-refunds/*/review', route => {
    expect(route.request().postDataJSON()).toEqual({ paymentIdx, expectedState: 'pending', decision: 'approve', reason: 'verified' });
    state = 'approved';
    return route.fulfill({ json: envelope(adminRow()) });
  });
  await page.route('**/api/v1/user/merchant-checkout', route => route.fulfill({ json: envelope({ ...order, shareToken, refundState: state, refundIdx: quoteIdx,
    ...(combined && { refundBalanceUsd: '4.00' }), refundSol: '0.1', refundSolSignature: state === 'approved' ? '' : 'refund-wire' }) }));
  if (combined) await page.route('**/api/v1/user/account-entries?*', route => route.fulfill({ json: envelope({ nextCursor: '', entries: [{
    idx: '04444444444444444', voucherIdx: '05555555555555555', businessType: 'merchant_sol_refund', businessIdx: quoteIdx, merchantOrderToken: shareToken,
    action: 'post', kind: 'usd_balance', unit: 'USD', direction: 'in', amount: '4.00', balanceAfter: '14.00',
    balancePart: 'available', activity: 'posted', createdAt: new Date().toISOString(),
  }] }) }));
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  const merchant = 'http://127.0.0.1:5174/orders/view/book';
  await page.goto(merchant);
  if (combined) {
    await button('Quote SOL refund').click();
    await expect(page.getByText(/Estimates only/)).toBeVisible();
    await expect(button('Request full refund')).toHaveCount(0);
    readOnly = false;
  }
  await button('Quote SOL refund').click();
  await expect(page.getByText(/another 2.00 USD/)).toBeVisible();
  await expect(button('Request full refund')).toHaveCount(0);
  funds = true;
  await button('Quote SOL refund').click();
  await expect(page.getByText('0.1 SOL · 12.00 USD')).toBeVisible();
  await page.getByLabel('Refund reason').fill(reason);
  await button('Request full refund').click();
  if (combined) {
    await expect(page.getByText(/Return to USD balance \(no fee\) · 4\.00 USD/)).toBeVisible();
    await expect(page.getByText(/0\.1 SOL → 9ucco…VUVGf/)).toBeVisible();
  }
  await button('Submit refund request').click();
  await expect(page.getByText('Pending review', { exact: true })).toBeVisible();
  await page.goto('http://127.0.0.1:5175/sol-refunds');
  await button('View request').click();
  await expect(page.getByText('original-payment')).toBeVisible();
  if (combined) await expect(page.getByText('4.00 USD', { exact: true })).toBeVisible();
  await page.getByLabel('Decision reason').fill('verified');
  await button('Approve refund').click();
  await button('Confirm decision').click();
  await expect(page.getByText('Approved, awaiting payout', { exact: true })).toBeVisible();
  await page.goto(merchant);
  await expect(page.getByText('Approved, awaiting payout', { exact: true })).toBeVisible();
  await expect(button('Quote SOL refund')).toHaveCount(0);
  await page.goto('http://127.0.0.1:5173/#/checkout/' + shareToken);
  await expect(page.getByText('Approved, awaiting SOL payout · 0.1 SOL')).toBeVisible();
  if (combined) await expect(page.getByText('Original USD balance payment (not yet refunded) · 4.00 USD')).toBeVisible();
  state = 'paying';
  await page.reload();
  await expect(page.getByText('Waiting for SOL confirmation · 0.1 SOL')).toBeVisible();
  await expect(page.getByText(/refund-wire/)).toBeVisible();
  state = 'exhausted';
  await page.goto(merchant);
  await button('Estimate retry fee').click();
  await expect(page.getByText('Quote expired. Request a new quote.')).toBeVisible();
  await expect(button('Increase Gas limit')).toHaveCount(0);
  expired = false;
  await button('Estimate retry fee').click();
  await expect(page.getByText('0.00001 SOL · 0.00 USD')).toBeVisible();
  await button('Increase Gas limit').click();
  await button('Confirm increase').click();
  await expect(page.getByText('Nonpayment verified, awaiting retry')).toBeVisible();
  await button('Estimate retry fee').click();
  await expect(page.getByText(/No increase is needed/)).toBeVisible();
  await expect(button('Increase Gas limit')).toHaveCount(0);
  state = 'refunded';
  await page.goto('http://127.0.0.1:5173/#/checkout/' + shareToken);
  await expect(page.getByText('Returned to your original wallet · 0.1 SOL')).toBeVisible();
  if (combined) {
    await expect(page.getByText('Returned to your USD balance with no fee · 4.00 USD')).toBeVisible();
    await page.getByRole('link', { name: 'View USD statement' }).click();
    await expect(page.getByText('Merchant refund', { exact: true }).first()).toBeVisible();
    await page.getByRole('link', { name: quoteIdx }).click();
    await expect(page.getByText('Returned to your original wallet · 0.1 SOL')).toBeVisible();
  }
  await page.goto(merchant);
  await expect(page.getByText('Refunded', { exact: true })).toBeVisible();
  await expect(page.getByText('refund-wire')).toBeVisible();
  await expect(page.getByText('Refund fee charged')).toBeVisible();
  await expect(button('Quote SOL refund')).toHaveCount(0);
});

for (const combined of [false, true]) test(combined ?
  'merchant combined USDC refund requires the separate USD amount and conditional reserve' :
  'merchant USDC refund requires separate consent only when the original account needs a reserve', async ({ page }) => {
  (await mockBackoffice(page, 'merchant')).mustChangePassword = false;
  await page.addInitScript(raw => localStorage.setItem('dexwallet:merchant:session', JSON.stringify({ generation: 'usdc-refund', token: raw })), token('merchant', 1));
  await mockAccount(page);
  await seedSession(page);
  const shareToken = 'c'.repeat(32), paymentIdx = '01111111111111111', quoteIdx = '02333333333333333';
  const order = { idx: userIdx, orderNo: 'book', merchantName: 'Paper Shop', title: 'Sketchbook', amountUsd: combined ? '0.02' : '0.01', paidAt: Date.now(),
    methods: [combined ? 'combined' : 'chain'], paidMethod: combined ? 'combined' : 'chain', paymentIdx, feeUsd: '0.00', state: 'paid', expiresAt: Date.now() + 900000 };
  const terms = { ...(combined && { balanceUsd: '0.01' }), principalUsdc: '0.01031', principalUsd: '0.01', refundUsdPerUsdc: '1.01', refundUsdPerSol: '2000', feeCapUsd: '0.01' };
  const reason = 'ordered twice';
  let missing = combined, pending = false, readOnly = combined;
  const details = () => ({ ...order, usdcRefundPreviewAvailable: !pending, ...(pending && { refundState: 'pending', refundIdx: quoteIdx,
    ...(combined && { refundBalanceUsd: '0.01', refundChainUsd: terms.principalUsd }),
    refundUsdc: terms.principalUsdc, refundAmountUsd: order.amountUsd, refundFeeCapUsd: '0.01', refundUsdPerSol: '2000',
    refundUsdPerUsdc: '1.01', refundFeeCapSol: '0.000005', refundFundingCapSol: '0.000754475', refundFundingCapUsd: '1.50', refundReason: reason }) });
  await page.route('**/api/v1/merchant/orders/book', route => route.fulfill({ json: envelope(details()) }));
  await page.route('**/api/v1/merchant/orders/book/usdc-refund-preview', route => route.fulfill({ json: envelope({
    ...terms, paymentIdx, executionEnabled: !readOnly, quoteIdx: readOnly ? undefined : quoteIdx, orderNo: 'book', walletHint: '9ucco…VUVGf', originalUsdPerUsdc: '0.97', originalFeeUsdc: '0.00103',
    paidUsdc: '0.01134', networkFeeSol: '0.000005', networkFeeUsd: '0.01', expiresAt: Date.now() + 30000,
    availableUsd: '2.00', shortfallUsd: '0.00', fundingSol: missing ? '0.000754475' : '0',
    fundingCapUsd: missing ? '1.50' : '0.00', estimatedDebitUsd: missing ? (combined ? '1.53' : '1.52') : (combined ? '0.03' : '0.02'),
  }) }));
  await page.route('**/api/v1/merchant/orders/book/usdc-refund', route => {
    expect(route.request().postDataJSON()).toEqual({ ...terms, quoteIdx, paymentIdx, reason, feeCapSol: '0.000005', fundingCapSol: '0.000754475', fundingCapUsd: '1.50' });
    pending = true;
    return route.fulfill({ json: envelope(details()) });
  });
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  const consent = page.getByRole('checkbox', { name: 'I authorize the separate account reserve' });
  await page.goto('http://127.0.0.1:5174/orders/view/book');
  if (combined) {
    await expect(page.getByText('USD balance and Devnet USDC refund')).toBeVisible();
    await button('Quote USDC refund').click();
    await expect(page.getByText(/Estimates only/)).toBeVisible();
    await expect(page.getByText(/merchant covers the USDC exchange rate change/)).toBeVisible();
    await expect(consent).toHaveCount(0);
    await expect(button('Request full refund')).toHaveCount(0);
    missing = readOnly = false;
  }
  await button('Quote USDC refund').click();
  await expect(page.getByText('0.01031 USDC · 0.01 USD')).toBeVisible();
  await expect(consent).toHaveCount(0);
  await page.getByLabel('Refund reason').fill(reason);
  await expect(button('Request full refund')).toBeEnabled();
  missing = true;
  await button('Quote USDC refund').click();
  await expect(page.getByText('0.000754475 SOL · 1.50 USD')).toBeVisible();
  await expect(page.getByText(combined ? '1.53 USD' : '1.52 USD', { exact: true })).toBeVisible();
  await expect(button('Request full refund')).toBeDisabled();
  await consent.check();
  await button('Request full refund').click();
  if (combined) await expect(page.getByText(/Return to USD balance \(no fee\) · 0\.01 USD/)).toBeVisible();
  await button('Submit refund request').click();
  await expect(page.getByText('Pending review', { exact: true })).toBeVisible();
  await page.route('**/api/v1/user/merchant-checkout', route => route.fulfill({ json: envelope({ ...order, shareToken, refundState: 'refunded', refundIdx: quoteIdx,
    ...(combined && { refundBalanceUsd: '0.01' }), refundUsdc: '0.01031', refundSolSignature: 'usdc-refund-wire' }) }));
  await page.goto('http://127.0.0.1:5173/#/checkout/' + shareToken);
  await expect(page.getByText('Returned to your original wallet · 0.01031 USDC')).toBeVisible();
  if (combined) await expect(page.getByText('Returned to your USD balance with no fee · 0.01 USD')).toBeVisible();
  await expect(page.getByText(/usdc-refund-wire/)).toBeVisible();
});

test('merchant test USDT refund separates Gas and the missing reserve without creating a refund', async ({ page }) => {
  (await mockBackoffice(page, 'merchant')).mustChangePassword = false;
  await page.addInitScript(raw => localStorage.setItem('dexwallet:merchant:session', JSON.stringify({ generation: 'usdt-refund', token: raw })), token('merchant', 1));
  const paymentIdx = '01111111111111111', testUsdtAssetId = 'solana-devnet:usdt:2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5';
  const order = { idx: userIdx, orderNo: 'book', merchantName: 'Paper Shop', title: 'Sketchbook', amountUsd: '0.01',
    methods: ['chain'], paidMethod: 'chain', paymentIdx, feeUsd: '0.00', state: 'paid', testUsdtRefundAssetId: testUsdtAssetId, expiresAt: Date.now() + 900000 };
  let restored = false;
  await page.route('**/api/v1/merchant/orders/book', route => route.fulfill({ json: envelope(order) }));
  await page.route('**/api/v1/merchant/orders/book/test-usdt-refund-preview', route => {
    expect(route.request().method()).toBe('POST');
    return route.fulfill({ json: envelope({
      orderNo: order.orderNo, paymentIdx, testUsdtAssetId, walletHint: '9ucco…VUVGf',
      paidTestUsdt: '0.011225', originalFeeTestUsdt: '0.00102', principalTestUsdt: '0.010205',
      originalUsdPerTestUsdt: '0.98', refundUsdPerTestUsdt: '1.02', refundUsdPerSol: '2000', principalValueUsd: '0.0104091',
      networkFeeSol: '0.000005', networkFeeUsd: '0.01', fundingSol: restored ? '0' : '0.000504475', fundingUsd: restored ? '0' : '1.00895',
      expiresAt: Date.now() + 30000,
    }) });
  });
  await page.goto('http://127.0.0.1:5174/orders/view/book');
  const preview = page.getByRole('button', { name: 'Estimate test USDT refund' });
  await preview.click();
  await expect(page.getByText(testUsdtAssetId)).toBeVisible();
  await expect(page.getByText('0.010205 test USDT · 0.0104091 USD')).toBeVisible();
  await expect(page.getByText('0.000005 SOL · 0.01 USD')).toBeVisible();
  await expect(page.getByText('0.000504475 SOL · 1.00895 USD')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Request full refund' })).toHaveCount(0);
  restored = true;
  await preview.click();
  await expect(page.getByText('0.000005 SOL · 0.01 USD')).toBeVisible();
  await expect(page.getByText(/Additional reserve/)).toHaveCount(0);
  await expect(page.getByRole('button', { name: /Quote USDC|Quote SOL|Request full refund/ })).toHaveCount(0);
});

for (const combined of [false, true]) test(combined ?
  'merchant combined test USDT refund separates the USD share and binds the original mint' :
  'merchant test USDT refund binds the original mint, reserve consent and payer receipt', async ({ page }) => {
  for (const realm of ['merchant', 'admin']) {
    (await mockBackoffice(page, realm)).mustChangePassword = false;
    await page.addInitScript(({ key, raw }) => localStorage.setItem(key, JSON.stringify({ generation: 'test-usdt', token: raw })),
      { key: 'dexwallet:' + realm + ':session', raw: token(realm, 1) });
  }
  await mockAccount(page);
  await seedSession(page);
  const paymentIdx = '01111111111111111', quoteIdx = '02333333333333333', shareToken = 'd'.repeat(32);
  const testUsdtAssetId = 'solana-devnet:usdt:2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5';
  const order = { idx: userIdx, orderNo: 'book', merchantName: 'Paper Shop', title: 'Sketchbook', amountUsd: combined ? '0.03' : '0.01', paidAt: Date.now(),
    methods: [combined ? 'combined' : 'chain'], paidMethod: combined ? 'combined' : 'chain', paymentIdx, feeUsd: '0.00', state: 'paid', testUsdtRefundAssetId: testUsdtAssetId, expiresAt: Date.now() + 900000 };
  const terms = { paymentIdx, quoteIdx, testUsdtAssetId, ...(combined && { balanceUsd: '0.01' }),
    principalTestUsdt: combined ? '0.020409' : '0.010205', principalUsd: combined ? '0.02' : '0.01', refundUsdPerTestUsdt: '1.02', refundUsdPerSol: '2000',
    feeCapUsd: '0.01', fundingCapUsd: '1.50' };
  const reason = 'duplicate purchase';
  let pending = false, readOnly = combined;
  const details = () => ({ ...order, ...(pending && { refundState: 'pending', refundIdx: quoteIdx, refundTestUsdt: terms.principalTestUsdt,
    ...(combined && { refundBalanceUsd: terms.balanceUsd, refundChainUsd: terms.principalUsd }),
    refundAmountUsd: order.amountUsd, refundFeeCapUsd: '0.01', refundUsdPerSol: '2000', refundUsdPerTestUsdt: '1.02',
    refundFeeCapSol: '0.000005', refundFundingCapSol: '0.000754475', refundFundingCapUsd: '1.50', refundReason: reason }) });
  await page.route('**/api/v1/merchant/orders/book', route => route.fulfill({ json: envelope(details()) }));
  await page.route('**/api/v1/merchant/orders/book/test-usdt-refund-preview', route => route.fulfill({ json: envelope({
    ...terms, quoteIdx: readOnly ? undefined : quoteIdx, orderNo: 'book', executionEnabled: !readOnly, walletHint: '9ucco…VUVGf', originalUsdPerTestUsdt: '0.98',
    originalFeeTestUsdt: combined ? '0.018367' : '0.00102', paidTestUsdt: combined ? '0.038776' : '0.011225', networkFeeSol: '0.000005', networkFeeUsd: '0.01',
    expiresAt: Date.now() + 30000, availableUsd: '2.00', shortfallUsd: '0.00', fundingSol: '0.000754475', estimatedDebitUsd: combined ? '1.54' : '1.52',
  }) }));
  await page.route('**/api/v1/merchant/orders/book/test-usdt-refund', route => {
    expect(route.request().postDataJSON()).toEqual({ ...terms, reason, feeCapSol: '0.000005', fundingCapSol: '0.000754475' });
    pending = true;
    return route.fulfill({ json: envelope(details()) });
  });
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  await page.goto('http://127.0.0.1:5174/orders/view/book');
  if (combined) {
    await expect(page.getByText('USD balance and Devnet test USDT refund')).toBeVisible();
    await button('Estimate test USDT refund').click();
    await expect(page.getByText(/Estimates only/)).toBeVisible();
    await expect(page.getByText(/merchant covers the test USDT exchange rate change/)).toBeVisible();
    await expect(page.getByText('1.54 USD', { exact: true })).toBeVisible();
    await expect(button('Request full refund')).toHaveCount(0);
    await expect(page.getByRole('checkbox')).toHaveCount(0);
    readOnly = false;
  }
  await button('Estimate test USDT refund').click();
  await expect(page.getByText(terms.principalTestUsdt + ' test USDT · ' + terms.principalUsd + ' USD')).toBeVisible();
  await expect(page.getByText(combined ? '1.54 USD' : '1.52 USD', { exact: true })).toBeVisible();
  await page.getByLabel('Refund reason').fill(reason);
  await expect(button('Request full refund')).toBeDisabled();
  await page.getByRole('checkbox', { name: 'I authorize the separate account reserve' }).check();
  await button('Request full refund').click();
  if (combined) await expect(page.getByText(/Return to USD balance \(no fee\) · 0\.01 USD/)).toBeVisible();
  await button('Submit refund request').click();
  await expect(page.getByText('Pending review', { exact: true })).toBeVisible();
  await expect(button('Estimate test USDT refund')).toHaveCount(0);
  const row = { ...order, ...terms, state: 'pending', merchantIdx: userIdx, idx: quoteIdx, reason, principalSol: '',
    feeCapSol: '0.000005', fundingCapSol: '0.000754475', submittedAt: Date.now(), recipient: 'original-wallet', paymentSignature: 'original-payment' };
  await page.route('**/api/v1/admin/sol-refunds?*', route => route.fulfill({ json: envelope({ items: [row] }) }));
  await page.goto('http://127.0.0.1:5175/sol-refunds');
  await button('View request').click();
  await expect(page.getByText(testUsdtAssetId)).toBeVisible();
  if (combined) await expect(page.getByText('0.01 USD', { exact: true })).toBeVisible();
  await expect(page.getByText('0.000754475 SOL · 1.50 USD')).toBeVisible();
  await page.route('**/api/v1/user/merchant-checkout', route => route.fulfill({ json: envelope({ ...order, shareToken, refundState: 'refunded',
    refundIdx: quoteIdx, ...(combined && { refundBalanceUsd: terms.balanceUsd }), refundTestUsdt: terms.principalTestUsdt, refundSolSignature: 'test-usdt-refund-wire' }) }));
  await page.goto('http://127.0.0.1:5173/#/checkout/' + shareToken);
  await expect(page.getByText('Returned to your original wallet · ' + terms.principalTestUsdt + ' Project test USDT')).toBeVisible();
  if (combined) await expect(page.getByText('Returned to your USD balance with no fee · 0.01 USD')).toBeVisible();
  await expect(page.getByText(/test-usdt-refund-wire/)).toBeVisible();
});

test('merchant Base ETH refund separates original change from principal and new Gas', async ({ page }) => {
  (await mockBackoffice(page, 'merchant')).mustChangePassword = false;
  await page.addInitScript(raw => localStorage.setItem('dexwallet:merchant:session', JSON.stringify({ generation: 'eth-refund', token: raw })), token('merchant', 1));
  const paymentIdx = '01111111111111111';
  const order = { idx: userIdx, orderNo: 'book', merchantName: 'Paper Shop', title: 'Sketchbook', amountUsd: '0.01',
    methods: ['chain'], paidMethod: 'chain', paymentIdx, state: 'paid', baseEthRefundPreviewAvailable: true, expiresAt: Date.now() + 900000 };
  await page.route('**/api/v1/merchant/orders/book', route => route.fulfill({ json: envelope(order) }));
  let expired = true;
  await page.route('**/api/v1/merchant/orders/book/base-eth-refund-preview', route => {
    expect(route.request().method()).toBe('POST');
    expect(route.request().postData()).toBeNull();
    return route.fulfill({ json: envelope({
      orderNo: 'book', paymentIdx, walletHint: '0xecd1…86A8', paidEth: '0.000024652738576038', originalUsdPerEth: '2000',
      originalFeeEth: '0.000005992950122509', changeEth: '0.000013659788453529', principalEth: '0.000005',
      principalValueUsd: '0.012', refundUsdPerEth: '2400', networkFeeEth: '0.00000014', networkFeeUsd: '0.000336',
      feeCapEth: '0.00000027', feeCapUsd: '0.000648', feeBudgetUsd: '0.00', principalUsd: '0.01',
      estimatedDebitUsd: '0.01', availableUsd: '0.00', shortfallUsd: '0.01', expiresAt: Date.now() + (expired ? -1 : 30000),
    }) });
  });
  await page.goto('http://127.0.0.1:5174/orders/view/book');
  const preview = page.getByRole('button', { name: 'Estimate ETH refund' });
  await preview.click();
  await expect(page.getByText('Quote expired. Request a new quote.')).toBeVisible();
  expired = false;
  await preview.click();
  for (const line of ['0xecd1…86A8', '0.000005992950122509 ETH', '0.000013659788453529 ETH', '0.000005 ETH · 0.012 USD',
    '0.00000014 ETH · 0.000336 USD', '0.00000027 ETH · 0.000648 USD']) {
    await expect(page.getByText(line, { exact: true })).toBeVisible();
  }
  await expect(page.getByText(/another 0.01 USD/)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Request full refund' })).toHaveCount(0);
  await expect(page.getByLabel('Refund reason')).toHaveCount(0);
});

for (const combined of [false, true]) test(combined ?
  'merchant combined Base ETH refund checks both shares through approval, retry and the USD statement' :
  'merchant Base ETH refund requires an explicit increase and keeps the two transaction hashes separate', async ({ page }) => {
  for (const realm of ['merchant', 'admin']) {
    (await mockBackoffice(page, realm)).mustChangePassword = false;
    await page.addInitScript(({ key, raw }) => localStorage.setItem(key, JSON.stringify({ generation: 'eth-refund', token: raw })),
      { key: 'dexwallet:' + realm + ':session', raw: token(realm, 1) });
  }
  await mockAccount(page);
  await seedSession(page);
  const shareToken = 'e'.repeat(32), paymentIdx = '01111111111111111', quoteIdx = '02333333333333333';
  const order = { idx: userIdx, orderNo: 'book', merchantName: 'Paper Shop', title: 'Sketchbook', amountUsd: combined ? '0.03' : '0.01', paidAt: Date.now(),
    methods: [combined ? 'combined' : 'chain'], paidMethod: combined ? 'combined' : 'chain', paymentIdx, feeUsd: '0.00', state: 'paid', expiresAt: Date.now() + 900000 };
  const terms = { ...(combined && { balanceUsd: '0.02' }), principalEth: '0.000005', principalUsd: '0.01', refundUsdPerEth: '2000', feeCapEth: '0.0000231', feeBudgetUsd: '0.04' };
  const reason = 'duplicate purchase', payoutHash = '0x' + 'a'.repeat(64), finalHash = '0x' + 'b'.repeat(64);
  const increase = { quoteIdx: '04444444444444444', paymentIdx, refundIdx: quoteIdx, payoutHash,
    previousCapEth: terms.feeCapEth, addedEth: '0.0000042', addedUsd: '0.01', feeCapEth: '0.0000273', feeCapUsd: '0.05', refundUsdPerEth: '2000' };
  let state = '', increased = false, readOnly = combined;
  const details = () => ({ ...order, baseEthRefundPreviewAvailable: !state, ...(state && { refundState: state, refundIdx: quoteIdx,
    refundEth: terms.principalEth, refundAmountUsd: order.amountUsd,
    ...(combined && { refundBalanceUsd: terms.balanceUsd, refundChainUsd: terms.principalUsd }), refundReason: reason, refundUsdPerEth: terms.refundUsdPerEth,
    refundFeeCapEth: increased ? increase.feeCapEth : terms.feeCapEth, refundFeeCapUsd: increased ? increase.feeCapUsd : terms.feeBudgetUsd,
    ...(state === 'retry_ready' && { refundEnabled: true, refundBaseHash: payoutHash, refundMerchantGasEth: '0.0000042' }) }) });
  await page.route('**/api/v1/merchant/orders/book', route => route.fulfill({ json: envelope(details()) }));
  await page.route('**/api/v1/merchant/orders/book/base-eth-refund-preview', route => route.fulfill({ json: envelope({
    ...terms, paymentIdx, executionEnabled: !readOnly, ...(!readOnly && { quoteIdx }), orderNo: 'book', walletHint: '0xecd1…86A8', paidEth: '0.000025', originalUsdPerEth: '2000',
    originalFeeEth: '0.000006', changeEth: '0.000014', principalValueUsd: '0.01', networkFeeEth: '0.0000105', networkFeeUsd: '0.021',
    feeCapUsd: '0.0462', estimatedDebitUsd: combined ? '0.07' : '0.05', availableUsd: '1.00', shortfallUsd: '0.00', expiresAt: Date.now() + 30000,
  }) }));
  await page.route('**/api/v1/merchant/orders/book/base-eth-refund', route => {
    expect(route.request().postDataJSON()).toEqual({ ...terms, quoteIdx, paymentIdx, reason });
    state = 'pending';
    return route.fulfill({ json: envelope(details()) });
  });
  const row = () => ({ ...terms, ...order, idx: quoteIdx, merchantIdx: userIdx, recipient: '0x' + '1'.repeat(40), paymentHash: '0x' + '2'.repeat(64),
    state, feeCapUsd: '0.04', reason, reviewReason: '', submittedAt: Date.now() });
  await page.route('**/api/v1/admin/base-refunds?*', route => route.fulfill({ json: envelope({ items: [row()] }) }));
  await page.route('**/api/v1/admin/base-refunds/*/review', route => {
    expect(route.request().postDataJSON()).toEqual({ paymentIdx, expectedState: 'pending', reason: 'verified', decision: 'approve' });
    state = 'approved';
    return route.fulfill({ json: envelope(row()) });
  });
  await page.route('**/api/v1/merchant/orders/book/base-refund-fee-preview', route => route.fulfill({ json: envelope({
    ...increase, shortfallUsd: '0.00', expiresAt: Date.now() + 30000,
  }) }));
  await page.route('**/api/v1/merchant/orders/book/base-refund-fee', route => {
    expect(route.request().postDataJSON()).toEqual(increase);
    increased = true;
    return route.fulfill({ json: envelope(details()) });
  });
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  const merchant = 'http://127.0.0.1:5174/orders/view/book';
  await page.goto(merchant);
  if (combined) {
    await button('Estimate ETH refund').click();
    await expect(page.getByText(/Estimates only/)).toBeVisible();
    await expect(button('Request full refund')).toHaveCount(0);
    readOnly = false;
  }
  await button('Estimate ETH refund').click();
  await expect(page.getByText(combined ? '0.02 USD + 0.01 USD + 0.04 USD' : '0.01 USD + 0.04 USD')).toBeVisible();
  await page.getByLabel('Refund reason').fill(reason);
  await button('Request full refund').click();
  if (combined) await expect(page.getByText(/Return to USD balance \(no fee\) · 0\.02 USD/)).toBeVisible();
  await button('Submit refund request').click();
  await expect(page.getByText('Pending review', { exact: true })).toBeVisible();
  await page.goto('http://127.0.0.1:5175/base-refunds');
  if (combined) await expect(page.getByText('0.02 USD + 0.000005 ETH')).toBeVisible();
  await button('View request').click();
  await expect(page.getByText(row().paymentHash)).toBeVisible();
  await page.getByLabel('Decision reason').fill('verified');
  await button('Approve refund').click();
  await button('Confirm decision').click();
  await expect(page.getByText('Approved, awaiting payout', { exact: true })).toBeVisible();
  state = 'retry_ready';
  await page.goto(merchant);
  await expect(page.getByText(payoutHash)).toBeVisible();
  if (combined) await expect(page.getByText('0.000005 ETH · 0.01 USD')).toBeVisible();
  await button('Estimate retry fee').click();
  await expect(page.getByText('0.0000042 ETH · 0.01 USD')).toBeVisible();
  await button('Increase Gas limit').click();
  await button('Confirm increase').click();
  await expect(button('Increase Gas limit')).toHaveCount(0);
  await expect(page.getByText('0.0000273 ETH · 0.05 USD')).toBeVisible();
  await page.route('**/api/v1/user/merchant-checkout', route => route.fulfill({ json: envelope({ ...order, shareToken, refundState: 'refunded',
    refundIdx: quoteIdx, ...(combined && { refundBalanceUsd: terms.balanceUsd }), refundEth: '0.000005', refundBaseHash: finalHash, baseAssetId: 'base-sepolia:eth',
    baseRefundState: 'confirmed', baseRefundEth: '0.000014', baseRefundHash: '0x' + 'c'.repeat(64) }) }));
  await page.goto('http://127.0.0.1:5173/#/checkout/' + shareToken);
  await expect(page.getByText('Returned to your original wallet · 0.000005 ETH')).toBeVisible();
  await expect(page.getByText('Full refund transaction hash', { exact: false })).toContainText(finalHash);
  await expect(page.getByText('ETH returned to the payment wallet · 0.000014 ETH · Return confirmed', { exact: false }))
    .toContainText('0x' + 'c'.repeat(64));
  if (combined) {
    await expect(page.getByText('Returned to your USD balance with no fee · 0.02 USD')).toBeVisible();
    await page.route('**/api/v1/user/account-entries?*', route => route.fulfill({ json: envelope({ nextCursor: '', entries: [{
      idx: '04444444444444444', voucherIdx: '05555555555555555', businessType: 'merchant_base_refund', businessIdx: quoteIdx,
      merchantOrderToken: shareToken, action: 'post', kind: 'usd_balance', unit: 'USD', direction: 'in', amount: '0.02',
      balanceAfter: '1.00', balancePart: 'available', activity: 'posted', createdAt: new Date().toISOString(),
    }] }) }));
    await page.getByRole('link', { name: 'View USD statement' }).click();
    await expect(page.getByText('Merchant refund', { exact: true }).first()).toBeVisible();
    await page.getByRole('link', { name: quoteIdx }).click();
    await expect(page.getByText('Returned to your original wallet · 0.000005 ETH')).toBeVisible();
  }
});

for (const combined of [false, true]) test(combined ?
  'merchant combined Base USDC refund separates both principals, ETH fees and original change' :
  'merchant Base USDC refund separates original change, principal FX and ETH Gas through review and settlement', async ({ page }) => {
  for (const realm of ['merchant', 'admin']) {
    (await mockBackoffice(page, realm)).mustChangePassword = false;
    await page.addInitScript(({ key, raw }) => localStorage.setItem(key, JSON.stringify({ generation: 'usdc-refund', token: raw })),
      { key: 'dexwallet:' + realm + ':session', raw: token(realm, 1) });
  }
  await mockAccount(page);
  await seedSession(page);
  const paymentIdx = '01111111111111111';
  const contract = '0x036CbD53842c5426634e7929541eC2318f3dCF7e';
  const gross = combined ? '0.011746' : '0.012094';
  const fee = combined ? '0.001117' : '0.001293';
  const change = combined ? '0.000424' : '0.000596';
  const order = { idx: userIdx, orderNo: 'book', merchantName: 'Paper Shop', title: 'Sketchbook', amountUsd: combined ? '0.02' : '0.01',
    methods: [combined ? 'combined' : 'chain'], paidMethod: combined ? 'combined' : 'chain', paymentIdx, state: 'paid', baseUsdcRefundPreviewAvailable: true, expiresAt: Date.now() + 900000 };
  const quoteIdx = '02333333333333333', reason = 'wrong size';
  const terms = { ...(combined && { balanceUsd: '0.01' }), principalUsdc: '0.010205', principalUsd: '0.01', refundUsdPerUsdc: '1.02', refundUsdPerEth: '2400',
    feeCapEth: '0.00000055', feeBudgetUsd: '0.00' };
  let expired = true, executionEnabled = false, funded = false, state = '';
  const details = () => ({ ...order, baseUsdcRefundPreviewAvailable: !state, ...(state && {
    refundIdx: quoteIdx, refundUsdc: terms.principalUsdc, refundState: state, refundReason: reason, refundAmountUsd: order.amountUsd,
    ...(combined && { refundBalanceUsd: terms.balanceUsd, refundChainUsd: terms.principalUsd }),
    refundFeeCapEth: terms.feeCapEth, refundFeeCapUsd: terms.feeBudgetUsd, refundUsdPerEth: terms.refundUsdPerEth, refundUsdPerUsdc: terms.refundUsdPerUsdc,
  }) });
  await page.route('**/api/v1/merchant/orders/book', route => route.fulfill({ json: envelope(details()) }));
  await page.route('**/api/v1/merchant/orders/book/base-usdc-refund-preview', route => {
    expect(route.request().method()).toBe('POST');
    expect(route.request().postData()).toBeNull();
    return route.fulfill({ json: envelope({
      orderNo: 'book', paymentIdx, contract, walletHint: '0xecd1…86A8', paidUsdc: gross, originalUsdPerUsdc: '0.98',
      executionEnabled, originalFeeUsdc: fee, changeUsdc: change, ...terms, principalValueUsd: '0.0104091',
      networkFeeEth: '0.00000027', networkFeeUsd: '0.000648', estimatedDebitUsd: order.amountUsd,
      availableUsd: funded ? '1.00' : '0.00', shortfallUsd: funded ? '0.00' : order.amountUsd, ...(funded && { quoteIdx }),
      feeCapUsd: '0.00132', expiresAt: Date.now() + (expired ? -1 : 30000),
    }) });
  });
  await page.goto('http://127.0.0.1:5174/orders/view/book');
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  await expect(button('Quote USDC refund')).toHaveCount(0);
  await expect(button('Estimate ETH refund')).toHaveCount(0);
  await button('Estimate Base USDC refund').click();
  await expect(page.getByText('Quote expired. Request a new quote.')).toBeVisible();
  expired = false;
  await button('Estimate Base USDC refund').click();
  for (const line of [contract, '0xecd1…86A8', gross + ' USDC · 0.98 USD/USDC', fee + ' USDC', change + ' USDC',
    '0.010205 USDC · 0.0104091 USD', '1.02 USD/USDC', '2400 USD/ETH', '0.00000027 ETH · 0.000648 USD', '0.00000055 ETH · 0.00132 USD']) {
    await expect(page.getByText(line, { exact: true })).toBeVisible();
  }
  await expect(page.getByText(/Estimates only/)).toBeVisible();
  if (combined) {
    await expect(page.getByRole('heading', { name: 'USD balance and Base Sepolia USDC refund' })).toBeVisible();
    await expect(page.getByText('Return to USD balance (no fee)')).toBeVisible();
  }
  await expect(button('Request full refund')).toHaveCount(0);
  executionEnabled = true;
  await button('Estimate Base USDC refund').click();
  await expect(page.getByText('The merchant needs another ' + order.amountUsd + ' USD', { exact: false })).toBeVisible();
  await expect(button('Request full refund')).toHaveCount(0);
  await expect(page.getByLabel('Refund reason')).toHaveCount(0);
  funded = true;
  await page.route('**/api/v1/merchant/orders/book/base-usdc-refund', route => {
    expect(route.request().postDataJSON()).toEqual({ ...terms, quoteIdx, paymentIdx, reason });
    state = 'pending';
    return route.fulfill({ json: envelope(details()) });
  });
  const row = () => ({ ...terms, ...order, idx: quoteIdx, merchantIdx: userIdx, recipient: '0x' + '1'.repeat(40), paymentHash: '0x' + '2'.repeat(64),
    state, feeCapUsd: terms.feeBudgetUsd, reason, reviewReason: '', submittedAt: Date.now() });
  await page.route('**/api/v1/admin/base-refunds?*', route => route.fulfill({ json: envelope({ items: [row()] }) }));
  await page.route('**/api/v1/admin/base-refunds/*/review', route => {
    expect(route.request().postDataJSON()).toEqual({ paymentIdx, expectedState: 'pending', reason: 'verified', decision: 'approve' });
    state = 'approved';
    return route.fulfill({ json: envelope(row()) });
  });
  await button('Estimate Base USDC refund').click();
  await expect(page.getByText(combined ? '0.01 USD + 0.01 USD + 0.00 USD' : '0.01 USD + 0.00 USD')).toBeVisible();
  await page.getByLabel('Refund reason').fill(reason);
  await button('Request full refund').click();
  await expect(page.getByText(/0.010205 USDC → 0xecd1…86A8/)).toBeVisible();
  if (combined) await expect(page.getByText(/Return to USD balance \(no fee\) · 0\.01 USD/)).toBeVisible();
  await button('Submit refund request').click();
  await expect(page.getByText('Pending review', { exact: true })).toBeVisible();
  await expect(page.getByText('0.010205 USDC · 0.01 USD')).toBeVisible();
  await expect(page.getByText('Devnet USDC refund')).toHaveCount(0);
  await expect(button('Estimate Base USDC refund')).toHaveCount(0);
  await page.goto('http://127.0.0.1:5175/base-refunds');
  await expect(page.getByText(combined ? '0.01 USD + 0.010205 USDC' : '0.010205 USDC', { exact: true })).toBeVisible();
  await button('View request').click();
  await expect(page.getByText('1.02 USD/USDC')).toBeVisible();
  await expect(page.getByText('2400 USD/ETH')).toBeVisible();
  await page.getByLabel('Decision reason').fill('verified');
  await button('Approve refund').click();
  await button('Confirm decision').click();
  await expect(page.getByText('Approved, awaiting payout', { exact: true })).toBeVisible();
  const shareToken = 'u'.repeat(32), finalHash = '0x' + 'b'.repeat(64);
  await page.route('**/api/v1/user/merchant-checkout', route => route.fulfill({ json: envelope({ ...order, shareToken, refundState: state,
    ...(combined && { refundBalanceUsd: terms.balanceUsd }),
    refundIdx: quoteIdx, refundUsdc: terms.principalUsdc, refundBaseHash: state === 'refunded' ? finalHash : '', baseAssetId: 'base-sepolia:usdc',
    baseRefundState: 'confirmed', baseRefundUsdc: change, baseRefundHash: '0x' + 'c'.repeat(64) }) }));
  if (combined) {
    await page.goto('http://127.0.0.1:5173/#/checkout/' + shareToken);
    await expect(page.getByText('Original USD balance payment (not yet refunded) · 0.01 USD')).toBeVisible();
    await expect(page.getByRole('link', { name: 'View USD statement' })).toHaveCount(0);
  }
  state = 'refunded';
  if (combined) await page.reload();
  else await page.goto('http://127.0.0.1:5173/#/checkout/' + shareToken);
  await expect(page.getByText('Returned to your original wallet · 0.010205 USDC')).toBeVisible();
  await expect(page.getByText('Full refund transaction hash', { exact: false })).toContainText(finalHash);
  await expect(page.getByText('USDC returned to the payment wallet · ' + change + ' USDC · Return confirmed', { exact: false }))
    .toContainText('0x' + 'c'.repeat(64));
  if (combined) {
    await expect(page.getByText('Returned to your USD balance with no fee · 0.01 USD')).toBeVisible();
    await expect(page.getByRole('link', { name: 'View USD statement' })).toBeVisible();
  }
});

test('merchant TON USDT refund quotes only the token principal and separates Gas and storage', async ({ page }) => {
  (await mockBackoffice(page, 'merchant')).mustChangePassword = false;
  await page.addInitScript(raw => localStorage.setItem('dexwallet:merchant:session', JSON.stringify({ generation: 'ton-refund', token: raw })), token('merchant', 1));
  const paymentIdx = '01111111111111111';
  const order = { idx: userIdx, orderNo: 'book', merchantName: 'Paper Shop', title: 'Sketchbook', amountUsd: '12.50',
    methods: ['chain'], paidMethod: 'chain', paymentIdx, state: 'paid', tonUsdtRefundPreviewAvailable: true, expiresAt: Date.now() + 900000 };
  let reads = 0, attempts = 0;
  await page.route('**/api/v1/merchant/orders/book', route => {
    reads++;
    return route.fulfill({ json: envelope(order) });
  });
  await page.route('**/api/v1/merchant/orders/book/ton-usdt-refund-preview', route => {
    expect(route.request().method()).toBe('POST');
    expect(route.request().postData()).toBeNull();
    attempts++;
    const first = attempts === 4;
    return route.fulfill({ json: envelope({
      orderNo: 'book', paymentIdx: attempts === 1 ? userIdx : paymentIdx, walletHint: '0:a393…ef7a',
      master: '0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e',
      paidUsdt: '2.70999', originalFeeUsdt: '0.709986', walletPaidTon: '0.000000402', changeUsdt: '0.000004',
      principalUsdt: '2', originalUsdPerUsdt: '6.25', refundUsdPerUsdt: '1.02', refundUsdPerTon: '1000',
      principalValueUsd: '2.04', networkFeeTon: '0.00288871', networkFeeUsd: '2.88871',
      accountFundingTon: first ? '0.000974433' : '0.00010534', accountFundingUsd: first ? '0.974433' : '0.10534',
      firstReceipt: first, estimatedDebitUsd: first ? '5.90' : '5.03', availableUsd: '5.50', shortfallUsd: first ? '0.40' : '0.00',
      expiresAt: Date.now() + (attempts === 2 ? -1 : 30000),
    }) });
  });
  await page.goto('http://127.0.0.1:5174/orders/view/book');
  const preview = page.getByRole('button', { name: 'Estimate TON test USDT refund' });
  await preview.click();
  await expect.poll(() => reads).toBeGreaterThan(1);
  await expect(page.getByText('0:a393…ef7a')).toHaveCount(0);
  await preview.click();
  await expect(page.getByText('Quote expired. Request a new quote.')).toBeVisible();
  await preview.click();
  for (const value of ['0:a393…ef7a', '2.70999 test USDT · 6.25 USD/USDT', '0.709986 test USDT', '0.000000402 TON',
    '0.000004 test USDT', '2 test USDT · 2.04 USD', '1.02 USD/USDT', '1000 USD/TON',
    '0.00288871 TON · 2.88871 USD', '0.00010534 TON · 0.10534 USD', '5.03 USD']) {
    await expect(page.getByText(value, { exact: true })).toBeVisible();
  }
  await expect(page.getByText(/needs a new test USDT account/)).toHaveCount(0);
  await preview.click();
  await expect(page.getByText(/needs a new test USDT account/)).toBeVisible();
  await expect(page.getByText(/needs another 0.40 USD/)).toBeVisible();
  await expect(page.getByText(/Estimates only/)).toBeVisible();
  await expect(page.getByRole('button', { name: /Request full refund|Estimate TON Testnet refund|Estimate test USDT refund/ })).toHaveCount(0);
  await expect(page.getByLabel('Refund reason')).toHaveCount(0);
});

test('merchant TON refund separates sent amount, net wallet gain and included recipient Gas without submission', async ({ page }) => {
  (await mockBackoffice(page, 'merchant')).mustChangePassword = false;
  await page.addInitScript(raw => localStorage.setItem('dexwallet:merchant:session', JSON.stringify({ generation: 'ton-refund', token: raw })), token('merchant', 1));
  const paymentIdx = '01111111111111111';
  const order = { idx: userIdx, orderNo: 'book', merchantName: 'Paper Shop', title: 'Sketchbook', amountUsd: '12.50',
    methods: ['chain'], paidMethod: 'chain', paymentIdx, state: 'paid', tonRefundPreviewAvailable: true, expiresAt: Date.now() + 900000 };
  let reads = 0, attempts = 0;
  await page.route('**/api/v1/merchant/orders/book', route => {
    reads++;
    return route.fulfill({ json: envelope(order) });
  });
  await page.route('**/api/v1/merchant/orders/book/ton-refund-preview', route => {
    expect(route.request().method()).toBe('POST');
    expect(route.request().postData()).toBeNull();
    attempts++;
    return route.fulfill({ json: envelope({
      orderNo: 'book', paymentIdx: attempts === 1 ? userIdx : paymentIdx, walletHint: '0:a393…ef7a',
      paidTon: '0.011221427', originalFeeTon: '0.001221414', changeTon: '0.000000013', principalTon: '0.01',
      originalUsdPerTon: '1250', refundUsdPerTon: '2', principalValueUsd: '0.02', sentTon: '0.010044242',
      estimatedGainTon: '0.010000014', recipientFeeTon: '0.000044228', networkFeeTon: '0.000556697', networkFeeUsd: '0.001113394',
      feeCapTon: '0.000556711', feeCapUsd: '0.001113422', expiresAt: Date.now() + (attempts === 2 ? -1 : 30000),
    }) });
  });
  await page.goto('http://127.0.0.1:5174/orders/view/book');
  const preview = page.getByRole('button', { name: 'Estimate TON Testnet refund' });
  await preview.click();
  await expect.poll(() => reads).toBeGreaterThan(1);
  await expect(page.getByText('0:a393…ef7a')).toHaveCount(0);
  await preview.click();
  await expect(page.getByText('Quote expired. Request a new quote.')).toBeVisible();
  await preview.click();
  for (const line of ['0:a393…ef7a', '0.011221427 TON · 1250 USD/TON', '0.001221414 TON', '0.000000013 TON',
    '0.01 TON · 0.02 USD', '2 USD/TON', '0.010044242 TON', '0.010000014 TON', '0.000044228 TON',
    '0.000556697 TON · 0.001113394 USD', '0.000556711 TON · 0.001113422 USD']) {
    await expect(page.getByText(line, { exact: true })).toBeVisible();
  }
  await expect(page.getByText(/Estimates only/)).toBeVisible();
  await expect(page.getByRole('button', { name: /Request full refund|Quote SOL refund|Estimate ETH refund/ })).toHaveCount(0);
  await expect(page.getByLabel('Refund reason')).toHaveCount(0);
});

for (const [jetton, combined] of [[false, false], [true, false], [false, true], [true, true]]) test(combined && jetton
  ? 'merchant combined TON USDT refund separates wallet principal from change and the USD credit'
  : combined
  ? 'merchant combined TON refund waits for the wallet receipt before returning the USD share'
  : jetton
  ? 'merchant TON USDT refund reserves both limits, raises funding alone and shows the token receipt'
  : 'merchant TON refund holds only authorized USD, supports fee increases, and exposes the wallet receipt', async ({ page }) => {
  for (const realm of ['merchant', 'admin']) {
    (await mockBackoffice(page, realm)).mustChangePassword = false;
    await page.addInitScript(({ key, raw }) => localStorage.setItem(key, JSON.stringify({ generation: 'ton-test', token: raw })),
      { key: 'dexwallet:' + realm + ':session', raw: token(realm, 1) });
  }
  await mockAccount(page);
  await seedSession(page);
  const paymentIdx = '01111111111111111', quoteIdx = '02222222222222222', reason = 'returned book';
  const mixedToken = jetton && combined;
  const order = { idx: userIdx, orderNo: 'book', merchantName: 'Paper Shop', title: 'Sketchbook', amountUsd: mixedToken ? '3.10' : '12.50',
    methods: [combined ? 'combined' : 'chain'], paidMethod: combined ? 'combined' : 'chain', paymentIdx, state: 'paid', expiresAt: Date.now() + 900000 };
  const terms = mixedToken
    ? { balanceUsd: '3.00', principalUsdt: '0.016', principalUsd: '0.01', refundUsdPerUsdt: '1.02', refundUsdPerTon: '1000', feeCapTon: '0.002884626', fundingCapTon: '0', feeBudgetUsd: '2.88' }
    : jetton
    ? { principalUsdt: '2', principalUsd: '2.04', refundUsdPerUsdt: '1.02', refundUsdPerTon: '1000', feeCapTon: '0.002888837', fundingCapTon: '0', feeBudgetUsd: '2.88' }
    : combined
      ? { balanceUsd: '3.00', principalTon: '0.0076', principalUsd: '7.60', refundUsdPerTon: '1000', feeCapTon: '0.000556713', feeBudgetUsd: '0.55' }
      : { principalTon: '0.01', principalUsd: '10.00', refundUsdPerTon: '1000', feeCapTon: '0.000556713', feeBudgetUsd: '0.55' };
  const extra = { paymentIdx, refundIdx: quoteIdx, quoteIdx: '03333333333333333', previousCapTon: terms.feeCapTon,
    refundUsdPerTon: '1000', bodyHash: '', ...(jetton
      ? { previousFundingTon: '0', addedFundingTon: '0.00010534', fundingCapTon: '0.00010534', addedTon: '0', feeCapTon: terms.feeCapTon, feeCapUsd: mixedToken ? '2.98' : '2.99', addedUsd: mixedToken ? '0.10' : '0.11' }
      : { feeCapTon: '0.000566713', feeCapUsd: '0.56', addedTon: '0.00001', addedUsd: '0.01' }) };
  const path = '**/api/v1/merchant/orders/book/' + (jetton ? 'ton-usdt-refund' : 'ton-refund');
  const preview = jetton ? 'Estimate TON test USDT refund' : 'Estimate TON Testnet refund';
  let state = '', funded = false, increased = false, enabled = !combined;
  const details = () => ({ ...order, tonRefundPreviewAvailable: !jetton && !state, tonUsdtRefundPreviewAvailable: jetton && !state, ...(state && { refundIdx: quoteIdx, refundState: state,
    refundTonUsdt: terms.principalUsdt, refundTonUsdPerUsdt: terms.refundUsdPerUsdt,
    refundFundingCapTon: increased && jetton ? '0.00010534' : terms.fundingCapTon,
    refundTon: terms.principalTon, refundUsdPerTon: terms.refundUsdPerTon, refundAmountUsd: mixedToken ? '3.01' : combined ? '10.60' : terms.principalUsd,
    ...(combined && { refundChainUsd: terms.principalUsd, refundBalanceUsd: '3.00' }),
    refundFeeCapTon: increased ? extra.feeCapTon : terms.feeCapTon, refundFeeCapUsd: increased ? extra.feeCapUsd : terms.feeBudgetUsd,
    refundReason: reason, refundEnabled: state === 'approved' }) });
  await page.route('**/api/v1/merchant/orders/book', route => route.fulfill({ json: envelope(details()) }));
  await page.route(path + '-preview', route => route.fulfill({ json: envelope({
    ...terms, paymentIdx, orderNo: 'book', walletHint: '0:a393…ef7a',
    executionEnabled: enabled, availableUsd: funded ? '12.50' : mixedToken ? '5.34' : jetton ? '4.37' : combined ? '10.60' : '10.00',
    ...(mixedToken ? {
      paidUsdt: '0.370944', originalFeeUsdt: '0.354941', changeUsdt: '0.000003', originalUsdPerUsdt: '6.25', principalValueUsd: '0.01632',
      walletPaidTon: '0.000000005', master: '0:' + 'f'.repeat(64), networkFeeTon: '0.002884614', networkFeeUsd: '2.884614',
      accountFundingTon: '0', accountFundingUsd: '0', estimatedDebitUsd: '5.89', maxDebitUsd: '5.89', maxShortfallUsd: funded ? '0.00' : '0.55',
    } : jetton ? {
      paidUsdt: '2.70999', originalFeeUsdt: '0.709986', changeUsdt: '0.000004', originalUsdPerUsdt: '6.25', principalValueUsd: '2.04',
      walletPaidTon: '0.000000402', master: '0:' + 'f'.repeat(64), networkFeeTon: '0.002888825', networkFeeUsd: '2.888825',
      accountFundingTon: '0', accountFundingUsd: '0', estimatedDebitUsd: '4.92', maxDebitUsd: '4.92', maxShortfallUsd: funded ? '0.00' : '0.55',
    } : combined ? {
      paidTon: '0.008848675', originalUsdPerTon: '1250', originalFeeTon: '0.001248661', changeTon: '0.000000014', principalValueUsd: '7.60',
      sentTon: '0.007640778', estimatedGainTon: '0.007600014', recipientFeeTon: '0.000040764', networkFeeTon: '0.000553233',
      networkFeeUsd: '0.553233', feeCapUsd: '0.556713', estimatedDebitUsd: '11.15',
    } : {
      paidTon: '0.011221427', originalUsdPerTon: '1250', originalFeeTon: '0.001221414', changeTon: '0.000000013', principalValueUsd: '10',
      sentTon: '0.010044242', estimatedGainTon: '0.010000014', recipientFeeTon: '0.000044228', networkFeeTon: '0.000556697',
      networkFeeUsd: '0.556697', feeCapUsd: '0.556713', estimatedDebitUsd: '10.55',
    }),
    shortfallUsd: funded ? '0.00' : '0.55', ...(funded && { quoteIdx }), expiresAt: Date.now() + 30000,
  }) }));
  await page.route(path, route => {
    expect(route.request().postDataJSON()).toEqual({ ...terms, paymentIdx, quoteIdx, reason });
    state = 'pending';
    return route.fulfill({ json: envelope(details()) });
  });
  const row = () => ({ ...order, ...terms, idx: quoteIdx, merchantIdx: userIdx, recipient: '0:' + 'a'.repeat(64), paymentHash: 'b'.repeat(64),
    state, feeCapUsd: terms.feeBudgetUsd, reason, reviewReason: '', submittedAt: Date.now() });
  await page.route('**/api/v1/admin/ton-refunds?*', route => route.fulfill({ json: envelope({ items: [row()] }) }));
  await page.route('**/api/v1/admin/ton-refunds/*/review', route => {
    expect(route.request().postDataJSON()).toEqual({ paymentIdx, expectedState: 'pending', reason: 'verified', decision: 'approve' });
    state = 'approved';
    return route.fulfill({ json: envelope(row()) });
  });
  await page.route('**/api/v1/merchant/orders/book/ton-refund-fee-preview', route => route.fulfill({ json: envelope({
    ...extra, shortfallUsd: '0.00', expiresAt: Date.now() + 30000,
  }) }));
  await page.route('**/api/v1/merchant/orders/book/ton-refund-fee', route => {
    expect(route.request().postDataJSON()).toEqual(extra);
    increased = true;
    return route.fulfill({ json: envelope(details()) });
  });
  const merchant = 'http://127.0.0.1:5174/orders/view/book';
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  await page.goto(merchant);
  if (combined) {
    await button(preview).click();
    await expect(page.getByText(jetton ? /Fee rules are pending review/ : /merchant covers necessary sending and receiving costs/)).toBeVisible();
    await expect(page.getByText(jetton ? '3.00 USD + 0.01 USD + 2.88 USD' : '3.00 USD + 7.60 USD + 0.55 USD')).toBeVisible();
    await expect(button('Request full refund')).toHaveCount(0);
    enabled = true;
  }
  await button(preview).click();
  await expect(page.getByText(/needs another 0.55 USD/)).toBeVisible();
  await expect(button('Request full refund')).toHaveCount(0);
  funded = true;
  await button(preview).click();
  await expect(page.getByText(mixedToken ? '5.89 USD' : jetton ? '4.92 USD' : combined ? '11.15 USD' : '10.55 USD', { exact: true }).last()).toBeVisible();
  await page.getByLabel('Refund reason').fill(reason);
  await button('Request full refund').click();
  await button('Submit refund request').click();
  await expect(page.getByText(quoteIdx)).toBeVisible();
  await page.goto('http://127.0.0.1:5175/ton-refunds');
  await button('View request').click();
  await expect(page.getByText(mixedToken ? '0.016 test USDT · 0.01 USD' : jetton ? '2 test USDT · 2.04 USD' : combined ? '0.0076 TON · 7.60 USD' : '0.01 TON · 10.00 USD')).toBeVisible();
  if (combined) await expect(page.getByText('3.00 USD', { exact: true })).toBeVisible();
  await page.getByLabel('Decision reason').fill('verified');
  await button('Approve refund').click();
  await button('Confirm decision').click();
  await expect(page.getByText('Approved, awaiting payout', { exact: true })).toBeVisible();
  await page.goto(merchant);
  await button('Recheck refund Gas').click();
  await button(jetton ? 'Increase refund budget' : 'Increase Gas limit').click();
  await button('Confirm increase').click();
  await expect(page.getByText(jetton ? '0.00010534 TON' : '0.000566713 TON · 0.56 USD', { exact: true })).toBeVisible();
  const shareToken = 'u'.repeat(32), receipt = 'c'.repeat(64);
  await page.route('**/api/v1/user/merchant-checkout', route => route.fulfill({ json: envelope({
    ...order, shareToken, refundState: state, refundIdx: quoteIdx, refundTon: terms.principalTon, refundTonUsdt: terms.principalUsdt,
    refundTonHash: state === 'refunded' ? receipt : undefined,
    ...(combined && { refundBalanceUsd: '3.00', ...(jetton ? { tonChangeDueUsdt: '0.000003' } : { tonChangeNetNano: '27' }), tonChangeReceiveHash: 'd'.repeat(64) }),
  }) }));
  const checkout = 'http://127.0.0.1:5173/#/checkout/' + shareToken;
  if (combined) {
    await page.goto(checkout);
    await expect(page.getByText('Original USD balance payment (not yet refunded) · 3.00 USD')).toBeVisible();
    await expect(page.getByRole('link', { name: 'View USD statement' })).toHaveCount(0);
  }
  state = 'refunded';
  if (combined) {
    await page.reload();
    await expect(page.getByText('Returned to your USD balance with no fee · 3.00 USD')).toBeVisible();
    await expect(page.getByRole('link', { name: 'View USD statement' })).toBeVisible();
    await expect(page.getByText('d'.repeat(64))).toBeVisible();
  } else await page.goto(checkout);
  await expect(page.getByText('Returned to your original wallet · ' + (jetton ? terms.principalUsdt + ' Project test USDT' : terms.principalTon + ' TON'))).toBeVisible();
  await expect(page.getByText('Full refund transaction hash', { exact: false })).toContainText(receipt);
});

const emptyEthTerms = { usdPerEth: '', netEth: '', feeCapEth: '', usedFeeEth: '', networkFeeEth: '', requestFeeEth: '' };

test('merchant fund statement filters and exports all matching movements and opens the original settlement', async ({ page }) => {
  (await mockBackoffice(page, 'merchant')).mustChangePassword = false;
  await page.addInitScript(raw => localStorage.setItem('dexwallet:merchant:session',
    JSON.stringify({ generation: 'statement', token: raw })), token('merchant', 1));
  const idx = '01234567890123456';
  const target = { merchantIdx: userIdx, network: 'solana-devnet', assetId: 'solana-devnet:sol',
    address: 'test-address', addressVersion: 3 };
  await page.route('**/api/v1/merchant/funds', route => route.fulfill({ json: envelope({ ...target,
    incomeUsd: '12.50', payableUsd: '12.50', refundHeldUsd: '0.00', settlementHeldUsd: '10.00',
    availableUsd: '2.50', minimumUsd: '10.00', canQuote: false, canApply: false } satisfies MerchantFundsData) }));
  await page.route('**/api/v1/merchant/sol-settlements?*', route => {
    const selected = new URL(route.request().url()).searchParams.get('settlementIdx');
    return route.fulfill({ json: envelope({ items: selected === idx ? [{ ...target, ...emptyEthTerms,
      settlementIdx: idx, state: 'pending', submittedAt: Date.now(), amountUsd: '10.00', usdPerSol: '100', feeCapSol: '0.000005',
      netSol: '0.099995', expiresAt: Date.now() + 60000, chargedUsd: '0.00', reviewEnabled: false }] : [] }) });
  });
  const hold: MerchantStatementItem = { referenceIdx: idx, occurredAt: Date.UTC(2026, 11, 22, 12), kind: 'settlement_hold',
    orderNo: '', payableDeltaUsd: '0.00', refundHeldDeltaUsd: '0.00', settlementHeldDeltaUsd: '10.00', availableDeltaUsd: '-10.00' };
  const paid: MerchantStatementItem = { ...hold, orderNo: 'book', referenceIdx: userIdx, kind: 'payment',
    payableDeltaUsd: '12.50', settlementHeldDeltaUsd: '0.00', availableDeltaUsd: '12.50' };
  await page.route('**/api/v1/merchant/fund-statement?*', route => {
    const params = new URL(route.request().url()).searchParams;
    const filtered = params.get('view') === 'settlement' && params.get('fromDate') === '2026-12-22' && params.get('settlementIdx') === idx;
    if (params.get('mode') === 'export') {
      expect(filtered).toBe(true);
      expect(params.has('page')).toBe(false);
      return route.fulfill({ json: envelope({ state: 'ready', limit: 1000, hasMore: false, items: [hold] }) });
    }
    const more = !filtered && !params.has('page');
    return route.fulfill({ json: envelope({ state: 'ready', limit: 50, hasMore: more, items: more ? [paid] : [hold] }) });
  });
  await page.goto('http://127.0.0.1:5174/settlements');
  await page.getByRole('link', { name: 'Account statement' }).click();
  const order = page.getByRole('link', { name: 'book', exact: true });
  await expect(order).toHaveAttribute('href', '/orders/view/book');
  await expect(page.getByText('+12.50')).toHaveCount(2);
  const next = page.getByRole('button', { name: 'Next', exact: true });
  await next.click();
  await expect(page.getByText('-10.00')).toBeVisible();
  await expect(next).toBeDisabled();
  await page.getByLabel('Category').selectOption('settlement');
  await page.getByLabel('From date (UTC)').fill('2026-12-22');
  await page.getByLabel('Settlement ID').fill(idx);
  const generate = page.getByRole('button', { name: 'Export results (CSV)' });
  await expect(generate).toHaveCount(0);
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  await generate.click();
  const download = page.waitForEvent('download');
  await page.getByRole('link', { name: 'Download CSV (1)' }).click();
  const file = await download;
  expect(file.suggestedFilename()).toBe('merchant-statement.csv');
  const csv = await readFile((await file.path())!, 'utf8');
  expect(csv).toContain('2026-12-22T12:00:00.000Z');
  expect(csv).toContain('"' + idx + '",0.00,0.00,10.00,-10.00');
  await page.getByRole('link', { name: idx }).click();
  await expect(page.getByText('0.099995 SOL')).toBeVisible();
  await page.goBack();
  await expect(page.getByLabel('Settlement ID')).toHaveValue(idx);
  await page.getByRole('button', { name: 'Reset filters' }).click();
  await expect(order).toBeVisible();
});

test('managed merchant links the enterprise, paid order, read-only settlement and versioned pause', async ({ page }) => {
  await openAdminSession(page);
  const merchantIdx = '01234567890123458';
  const profile: MerchantOnboardingData = {
    merchantIdx, enterpriseIdx: '01234567890123459', accountEmail: 'shop@example.com', revision: 4, state: 'active', reason: 'Verified',
    details: { displayName: 'Paper Shop', legalName: 'Paper Books Ltd', registrationNumber: 'Book-01', region: 'CN',
      contactName: 'Alice', contactEmail: 'contact@example.com', purpose: 'Books' },
  };
  const merchant: ManagedMerchantData = { profile, accountIdx: userIdx, accountStatus: 'active', incomeUsd: '50.00',
    payableUsd: '48.00', settlementHeldUsd: '10.00', refundHeldUsd: '12.50', availableUsd: '25.50' };
  const order: MerchantOrderExportRow = { idx: '01234567890123450', orderNo: 'book-01', title: 'Travel journal',
    amountUsd: '12.50', feeUsd: '0.00', paidMethod: 'balance', state: 'paid', deliveryState: 'pending', refundState: 'pending',
    createdAt: emptyWorkbench.asOf, postedAt: emptyWorkbench.asOf + 1000, expiresAt: emptyWorkbench.asOf + 60_000 };
  const entry: SolSettlementData = { ...emptyEthTerms, merchantIdx, network: 'solana-devnet', assetId: 'solana-devnet:sol',
    address: 'OriginalSettlementWallet', addressVersion: 3, settlementIdx: '01234567890123456', feePolicy: 'sol_actual_shared_v1',
    quoteIdx: '01234567890123457', reviewEnabled: true, amountUsd: '10.00', usdPerSol: '100', netSol: '0.099995',
    feeCapSol: '0.000005', expiresAt: Date.now() + 120_000, submittedAt: emptyWorkbench.asOf, requestedAt: 0,
    requestFeeSol: '', usdPerUsdc: '', netUsdc: '', usdPerTestUsdt: '', netTestUsdt: '', fundingCapSol: '', fundedSol: '',
    payoutSignature: '', chargedUsd: '0.00', networkFeeSol: '0', usedFeeSol: '0', closedAt: 0, state: 'pending', reviewReason: '' };
  const base = '**/api/v1/admin';
  await page.route(base + '/merchants/lookup', route => {
    const body = route.request().postDataJSON();
    if (body.by === 'email') expect(body.value).toBe(profile.accountEmail);
    else expect(body).toEqual({ by: 'merchant', value: merchantIdx });
    return route.fulfill({ json: envelope(merchant) });
  });
  await page.route(base + '/merchants/' + merchantIdx + '/orders?*', route => {
    const q = new URL(route.request().url()).searchParams;
    const match = !q.has('orderNo') || q.get('orderNo') === order.orderNo;
    return route.fulfill({ json: envelope({ items: match ? [order] : [] }) });
  });
  await page.route(base + '/merchants/' + merchantIdx + '/settlements?*', route => {
    const q = new URL(route.request().url()).searchParams;
    expect(q.has('orderNo')).toBe(false);
    return route.fulfill({ json: envelope({ items: [entry] }) });
  });
  let decisions = 0;
  await page.route(base + '/merchant-applications/' + merchantIdx + '/review', route => {
    const decision = profile.state === 'active' ? 'pause' : 'resume';
    expect(route.request().postDataJSON()).toEqual({ decision, revision: profile.revision, reason: 'Case 73' });
    decisions++;
    profile.revision++;
    if (decisions === 2) {
      profile.reason = 'Updated by another reviewer';
      return route.fulfill({ status: 409, json: { code: 'CONFLICT', message: 'Conflict', traceId: 'stale' } });
    }
    profile.state = decision === 'pause' ? 'paused' : 'active';
    profile.reason = 'Case 73';
    return route.fulfill({ json: envelope(profile) });
  });
  await page.goto('http://127.0.0.1:5175/merchants');
  await page.getByRole('combobox', { name: 'Find by', exact: true }).selectOption('email');
  await page.getByLabel('Main account email', { exact: true }).fill(profile.accountEmail);
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.getByText('Paper Books Ltd', { exact: true }).first()).toBeVisible();
  await expect(page.getByText('25.50 USD')).toBeVisible();
  const history = page.getByRole('region', { name: 'Merchant history' });
  await expect(history.getByText('Travel journal')).toBeVisible();
  expect(page.url()).not.toContain('shop');
  await page.screenshot({ path: `test-results/managed-merchant-${test.info().project.name}.png`, fullPage: true });
  await history.getByRole('textbox').fill('other');
  await history.getByRole('button', { name: 'Find records' }).click();
  await expect(history.getByText('Travel journal')).toHaveCount(0);
  await history.getByRole('button', { name: 'Settlement history' }).click();
  await history.locator('summary').click();
  await expect(history.getByText(entry.address, { exact: false })).toBeVisible();
  await expect(history.locator('.bo-settlement button')).toHaveCount(0);

  async function decide(button: string) {
    await page.getByText('View application and manage payments').click();
    await page.getByLabel('Decision reason').fill('Case 73');
    await page.getByRole('button', { name: button, exact: true }).click();
    await expect(page.getByText('Paper Shop (' + merchantIdx + ')?', { exact: false })).toBeVisible();
    await page.getByRole('button', { name: 'Confirm', exact: true }).click();
  }
  await decide('Pause new payments');
  await expect(page.locator('h2').filter({ hasText: 'New payments paused' })).toBeVisible();
  await expect(page.getByLabel('Merchant ID', { exact: true })).toHaveValue(merchantIdx);
  await decide('Resume merchant');
  await expect(page.getByRole('button', { name: 'Resume merchant' })).toBeDisabled();
  await page.getByRole('button', { name: 'Check merchant status again' }).click();
  await expect(page.getByText(/Reason · Updated by another reviewer/)).toBeVisible();
  await decide('Resume merchant');
  await expect(page.locator('h2').filter({ hasText: 'Enabled' })).toBeVisible();
  expect(decisions).toBe(3);
  await page.getByLabel('Merchant ID', { exact: true }).fill('new');
  await expect(history).toHaveCount(0);
  await page.route(base + '/reconciliation?*', route => route.fulfill({ json: envelope({
    ...balanced, merchant: 1, items: [{ kind: 'settlement_held', idx: merchantIdx, recordedUsd: '10.00', expectedUsd: '9.99', differenceUsd: '0.01' }],
  }) }));
  await page.getByRole('link', { name: 'USD reconciliation', exact: true }).click();
  await page.locator('main').getByRole('link', { name: merchantIdx, exact: true }).click();
  await expect(history.getByText('Travel journal')).toBeVisible();
});

test('merchant settlement reserves the quoted amount once and admin rejection releases it', async ({ page }) => {
  for (const realm of ['admin', 'merchant']) {
    const state = await mockBackoffice(page, realm);
    state.mustChangePassword = false;
    await page.addInitScript(({ realm, raw }) => localStorage.setItem('dexwallet:' + realm + ':session',
      JSON.stringify({ generation: 'funds-test', token: raw })), { realm, raw: token(realm, 1) });
  }
  const target = { merchantIdx: userIdx, network: 'solana-devnet', assetId: 'solana-devnet:sol',
    address: '9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf', addressVersion: 3 };
  const entry: SolSettlementData = { ...target, ...emptyEthTerms, feePolicy: '', quoteIdx: '', reviewEnabled: false, requestedAt: 0, requestFeeSol: '', usdPerUsdc: '', netUsdc: '', usdPerTestUsdt: '', netTestUsdt: '', fundingCapSol: '', fundedSol: '', payoutSignature: '', chargedUsd: '0.00', networkFeeSol: '0', usedFeeSol: '0', closedAt: 0, settlementIdx: '01234567890123456', amountUsd: '10.00', usdPerSol: '100',
    feeCapSol: '0.000005', netSol: '0.099995', expiresAt: Date.now() + 60_000, submittedAt: 0, state: 'quoted', reviewReason: '' };
  let applyCount = 0, enabled = false;
  await page.route('**/api/v1/merchant/funds', route => {
    const pending = entry.state === 'pending';
    return route.fulfill({ json: envelope({ ...target, incomeUsd: '25.00', payableUsd: '20.00', refundHeldUsd: '7.50',
      settlementHeldUsd: pending ? '10.00' : '0.00', availableUsd: pending ? '2.50' : '12.50',
      minimumUsd: '10.00', canQuote: true, canApply: enabled } satisfies MerchantFundsData) });
  });
  await page.route('**/api/v1/merchant/sol-settlements?*', route => route.fulfill({ json: envelope({ items: entry.submittedAt ? [entry] : [] }) }));
  await page.route('**/api/v1/admin/sol-settlements?*', route => route.fulfill({ json: envelope({ items: entry.state === 'pending' ? [entry] : [] }) }));
  await page.route('**/api/v1/merchant/sol-settlements/quote', route => {
    expect(route.request().postDataJSON()).toEqual({ amountUsd: '10', addressVersion: 3 });
    return route.fulfill({ json: envelope({ ...entry, settlementIdx: enabled ? entry.settlementIdx : '' }) });
  });
  await page.route('**/api/v1/merchant/sol-settlements/' + entry.settlementIdx + '/apply', route => {
    expect(route.request().postDataJSON()).toEqual({});
    entry.state = 'pending'; entry.submittedAt = Date.now();
    if (++applyCount === 1) return route.abort();
    return route.fulfill({ json: envelope(entry) });
  });
  await page.route('**/api/v1/admin/sol-settlements/' + entry.settlementIdx + '/reject', route => {
    expect(route.request().postDataJSON()).toEqual({ reason: 'Verify wallet address' });
    entry.state = 'rejected'; entry.reviewReason = 'Verify wallet address';
    return route.fulfill({ json: envelope(entry) });
  });
  const url = 'http://127.0.0.1:5174/settlements';
  await page.goto(url);
  const amount = page.getByLabel('Settlement amount (USD)');
  const preview = page.getByRole('button', { name: 'Estimate net payout' });
  const apply = page.getByRole('button', { name: 'Reserve funds and submit for review' });
  await expect(page.getByText('12.50 USD', { exact: true })).toBeVisible();
  await amount.fill('10.001');
  await expect(page.getByText(/at most two decimal places/)).toBeVisible();
  await amount.fill('9.99');
  await expect(page.getByText(/below the minimum request/)).toBeVisible();
  await amount.fill('12.51');
  await expect(page.getByText(/exceeds the funds available/)).toBeVisible();
  await expect(preview).toBeDisabled();
  await amount.fill('10');
  await preview.click();
  await expect(page.getByText('0.099995 SOL')).toBeVisible();
  await expect(apply).toHaveCount(0);
  enabled = true;
  await page.reload();
  await amount.fill('10');
  await preview.click();
  await expect(page.getByText('0.000005 SOL')).toBeVisible();
  await amount.fill('11');
  await expect(apply).toHaveCount(0);
  await amount.fill('10');
  await preview.click();
  await apply.click();
  await expect(page.getByText(/If submission is unconfirmed/)).toBeVisible();
  await expect(amount).toBeDisabled();
  await apply.click();
  await expect(page.getByText('2.50 USD', { exact: true })).toBeVisible();
  await expect(page.locator('summary')).toContainText('Pending review');
  expect(applyCount).toBe(2);
  await page.goto('http://127.0.0.1:5175/settlements');
  await page.locator('summary').click();
  await expect(page.getByText(target.address, { exact: false })).toBeVisible();
  await page.getByLabel('Decision reason').fill('Verify wallet address');
  await page.getByRole('button', { name: 'Reject and release funds' }).click();
  await expect(page.getByText('No settlement requests')).toBeVisible();
  await page.goto(url);
  await expect(page.getByText('12.50 USD', { exact: true })).toBeVisible();
  await page.locator('summary').click();
  await expect(page.getByText(/Verify wallet address/)).toBeVisible();
});

test('merchant settlement binds Gas consent, reapproval and one manual payout request to the same quote', async ({ page }) => {
  for (const realm of ['admin', 'merchant']) {
    (await mockBackoffice(page, realm)).mustChangePassword = false;
    await page.addInitScript(({ realm, raw }) => localStorage.setItem('dexwallet:' + realm + ':session',
      JSON.stringify({ generation: 'settlement-review', token: raw })), { realm, raw: token(realm, 1) });
  }
  const merchant = 'http://127.0.0.1:5174/settlements', admin = 'http://127.0.0.1:5175/settlements';
  const feePolicy = 'sol_actual_shared_v1', settlementIdx = '01234567890123456';
  const target = { merchantIdx: userIdx, network: 'solana-devnet', assetId: 'solana-devnet:sol',
    address: '9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf', addressVersion: 3 };
  const entry: SolSettlementData = { ...target, ...emptyEthTerms, settlementIdx, feePolicy, quoteIdx: '', reviewEnabled: true,
    amountUsd: '10.00', usdPerSol: '100', netSol: '0.099995', feeCapSol: '0.000005', expiresAt: Date.now() + 120_000,
    submittedAt: 0, requestedAt: 0, requestFeeSol: '', usdPerUsdc: '', netUsdc: '', usdPerTestUsdt: '', netTestUsdt: '', fundingCapSol: '', fundedSol: '', payoutSignature: '', chargedUsd: '0.00', networkFeeSol: '0', usedFeeSol: '0', closedAt: 0, state: 'quoted', reviewReason: '' };
  const first = '00123456789012345', next = '00123456789012346';
  const terms = { quoteIdx: next, netSol: '0.079995', usdPerSol: '125' };
  let requested = 0;
  await page.route('**/api/v1/merchant/funds', route => route.fulfill({ json: envelope({ ...target,
    incomeUsd: '10.00', payableUsd: '10.00', minimumUsd: '10.00', refundHeldUsd: '0.00',
    settlementHeldUsd: entry.submittedAt ? '10.00' : '0.00', availableUsd: entry.submittedAt ? '0.00' : '10.00',
    canQuote: true, canApply: true } satisfies MerchantFundsData) }));
  await page.route('**/api/v1/*/sol-settlements?*', route => route.fulfill({ json: envelope({ items: entry.submittedAt ? [entry] : [] }) }));
  await page.route('**/api/v1/merchant/sol-settlements/quote', route => route.fulfill({ json: envelope(entry) }));
  const url = '**/api/v1/merchant/sol-settlements/' + settlementIdx, review = '**/api/v1/admin/sol-settlements/' + settlementIdx;
  await page.route(url + '/apply', route => {
    expect(route.request().postDataJSON()).toEqual({ feePolicy });
    entry.state = 'pending'; entry.submittedAt = Date.now(); entry.quoteIdx = first;
    return route.fulfill({ json: envelope(entry) });
  });
  await page.route(url + '/requote', route => {
    expect(route.request().postDataJSON()).toEqual({ previousQuoteIdx: first });
    return route.fulfill({ json: envelope({ ...entry, ...terms, state: 'quoted', expiresAt: Date.now() + 120_000 }) });
  });
  await page.route(url + '/confirm', route => {
    expect(route.request().postDataJSON()).toEqual({ quoteIdx: next, feePolicy });
    Object.assign(entry, terms, { state: 'pending', reviewReason: '', expiresAt: Date.now() + 120_000 });
    return route.fulfill({ json: envelope(entry) });
  });
  await page.route(review + '/approve', route => {
    expect(route.request().postDataJSON()).toEqual({ quoteIdx: entry.quoteIdx, reason: 'Wallet checked' });
    entry.state = 'approved'; entry.reviewReason = 'Wallet checked';
    return route.fulfill({ json: envelope(entry) });
  });
  await page.route(review + '/request-payout', route => {
    expect(route.request().postDataJSON()).toEqual({ quoteIdx: next });
    requested++;
    entry.state = 'requested'; entry.requestedAt = Date.now(); entry.requestFeeSol = '0.000005';
    return route.fulfill({ json: envelope(entry) });
  });
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  const consent = page.getByRole('checkbox', { name: /I authorize actual network fees/ });
  const openRecord = async () => {
    const details = page.locator('details.bo-settlement');
    await expect(details).toBeVisible();
    if (!await details.evaluate(node => node.hasAttribute('open'))) await details.locator('summary').click();
    await expect(details).toHaveJSProperty('open', true);
  };
  const approve = async () => {
    await page.goto(admin);
    await openRecord();
    await expect(button('Request payout')).toHaveCount(0);
    await page.getByLabel('Decision reason').fill('Wallet checked');
    await button('Approve settlement').click();
    await expect(page.locator('summary')).toContainText('Approved, awaiting payout request');
  };
  await page.goto(merchant);
  await page.getByLabel('Settlement amount (USD)').fill('10');
  await button('Estimate net payout').click();
  const submit = button('Reserve funds and submit for review');
  await expect(submit).toBeDisabled();
  await consent.check();
  await submit.click();
  await expect(page.locator('summary')).toContainText('Pending review');
  await approve();
  entry.expiresAt = Date.now() - 1;
  await page.reload();
  await openRecord();
  await expect(button('Request payout')).toHaveCount(0);
  await page.goto(merchant);
  await openRecord();
  await button('Requote original address').click();
  await expect(page.getByText('0.079995 SOL')).toBeVisible();
  const confirm = button('Confirm new quote and resubmit for review');
  await expect(confirm).toBeDisabled();
  await consent.check();
  await confirm.click();
  await expect(page.locator('summary')).toContainText('Pending review');
  await approve();
  await openRecord();
  await button('Request payout').click();
  await expect(page.locator('summary')).toContainText('Requested, awaiting signature');
  await openRecord();
  await expect(button('Reject and release funds')).toHaveCount(0);
  await expect(button('Request payout')).toHaveCount(0);
  await page.goto(merchant);
  await expect(page.locator('summary')).toContainText('Requested, awaiting signature');
  expect(requested).toBe(1);
  entry.expiresAt = Date.now() - 1;
  await page.goto(admin);
  await expect(page.locator('summary')).toContainText('Merchant confirmation needed');
  await openRecord();
  await expect(page.getByText(/no signature or exported proposal/)).toBeVisible();
  await expect(button('Reject and release funds')).toBeDisabled();
  await expect(button('Request payout')).toHaveCount(0);

  entry.state = 'paying'; entry.payoutSignature = 'originalDevnetSignature';
  await page.reload();
  await expect(page.locator('summary')).toContainText('Signed, awaiting delivery');
  await openRecord();
  await expect(page.getByText(entry.payoutSignature)).toBeVisible();
  await expect(button('Reject and release funds')).toHaveCount(0);
  await page.goto(merchant);
  await openRecord();
  await expect(button('Requote original address')).toHaveCount(0);
  entry.state = 'fee_review'; entry.networkFeeSol = '0.000005';
  await page.reload();
  await expect(page.locator('summary')).toContainText('reviewing fee responsibility');
  await openRecord();
  await expect(button('Requote original address')).toHaveCount(0);
  entry.state = 'retry_ready'; entry.usedFeeSol = entry.feeCapSol;
  await page.reload();
  await openRecord();
  await expect(page.getByText(/Fee limit reached/)).toBeVisible();
  await expect(button('Requote original address')).toBeEnabled();
  await page.goto(admin);
  await openRecord();
  await expect(button('Stop retries and release remaining hold')).toBeDisabled();
  await expect(button('Request payout')).toHaveCount(0);
  await page.goto(merchant);
  entry.state = 'settled'; entry.chargedUsd = '9.99'; entry.closedAt = Date.now();
  entry.payoutSignature = 'verifiedReplacementSignature';
  await page.reload();
  await expect(page.locator('summary')).toContainText('Delivered and settled');
  await expect(page.locator('summary')).not.toContainText('Merchant confirmation needed');
  await openRecord();
  await expect(page.getByText(entry.payoutSignature)).toBeVisible();
  await expect(page.getByText('0.01 USD', { exact: true })).toBeVisible();
  await expect(button('Requote original address')).toHaveCount(0);
});

for (const tokenCase of [
  { name: 'USDC', assetId: 'solana-devnet:usdc', feePolicy: 'usdc_actual_shared_v1', priceField: 'usdPerUsdc',
    price: '10.01', netField: 'netUsdc', net: '0.847257', open: '0.998001' },
  { name: 'Test USDT', assetId: 'solana-devnet:usdt:2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5', feePolicy: 'test_usdt_actual_shared_v1',
    priceField: 'usdPerTestUsdt', price: '10.02', netField: 'netTestUsdt', net: '0.846412', open: '0.997005' },
] as const) {
  test(`merchant settlement separates Devnet ${tokenCase.name} reserve consent from Gas and removes it for an open account`, async ({ page }) => {
    (await mockBackoffice(page, 'merchant')).mustChangePassword = false;
    await page.addInitScript(raw => localStorage.setItem('dexwallet:merchant:session',
      JSON.stringify({ generation: 'token-settlement', token: raw })), token('merchant', 1));
    const target = { merchantIdx: userIdx, network: 'solana-devnet', assetId: tokenCase.assetId, addressVersion: 1,
      address: '9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf' };
    const entry: SolSettlementData = { ...target, ...emptyEthTerms, settlementIdx: '01234567890123456', feePolicy: tokenCase.feePolicy,
      quoteIdx: '', reviewEnabled: true, requestedAt: 0, requestFeeSol: '', payoutSignature: '', chargedUsd: '0.00',
      networkFeeSol: '0', usedFeeSol: '0', closedAt: 0, amountUsd: '10.00', usdPerSol: '2000', usdPerUsdc: '', usdPerTestUsdt: '',
      netSol: '', netUsdc: '', netTestUsdt: '', [tokenCase.priceField]: tokenCase.price, [tokenCase.netField]: tokenCase.net,
      feeCapSol: '0.000005', fundingCapSol: '0.000754475', fundedSol: '0',
      expiresAt: Date.now() + 120_000, submittedAt: 0, state: 'quoted', reviewReason: '' };
    await page.route('**/api/v1/merchant/funds', route => route.fulfill({ json: envelope({ ...target,
      incomeUsd: '12.50', payableUsd: '12.50', minimumUsd: '10.00', refundHeldUsd: '0.00',
      settlementHeldUsd: entry.submittedAt ? '10.00' : '0.00', availableUsd: entry.submittedAt ? '2.50' : '12.50',
      canQuote: true, canApply: true } satisfies MerchantFundsData) }));
    const path = '**/api/v1/merchant/sol-settlements';
    await page.route(path + '?*', route => route.fulfill({ json: envelope({ items: entry.submittedAt ? [entry] : [] }) }));
    await page.route(path + '/quote', route => route.fulfill({ json: envelope(entry) }));
    await page.route(path + '/' + entry.settlementIdx + '/apply', route => {
      expect(route.request().postDataJSON()).toEqual({ feePolicy: entry.feePolicy, fundingCapSol: '0.000754475' });
      entry.state = 'pending'; entry.submittedAt = Date.now(); entry.quoteIdx = '00123456789012345';
      return route.fulfill({ json: envelope(entry) });
    });
    await page.route(path + '/' + entry.settlementIdx + '/requote', route => route.fulfill({ json: envelope({
      ...entry, state: 'quoted', quoteIdx: '00123456789012346', fundingCapSol: '0', [tokenCase.netField]: tokenCase.open,
    }) }));
    const button = (name: string) => page.getByRole('button', { name, exact: true });
    await page.goto('http://127.0.0.1:5174/settlements');
    await page.getByLabel('Settlement amount (USD)').fill('10');
    await button('Estimate net payout').click();
    await expect(page.getByText(tokenCase.net + ' ' + tokenCase.name)).toBeVisible();
    await expect(page.getByText(tokenCase.price + ' USD', { exact: true })).toBeVisible();
    const gas = page.getByRole('checkbox', { name: /I authorize actual network fees/ });
    const reserve = page.getByRole('checkbox', { name: /I separately authorize/ });
    await gas.check();
    const submit = button('Reserve funds and submit for review');
    await expect(submit).toBeDisabled();
    await reserve.check();
    await submit.click();
    await expect(page.locator('summary')).toContainText('Pending review');
    await page.locator('summary').click();
    await button('Requote original address').click();
    await expect(page.getByText(tokenCase.open + ' ' + tokenCase.name)).toBeVisible();
    await expect(reserve).toHaveCount(0);
    await expect(gas).not.toBeChecked();
    await gas.check();
    await expect(button('Confirm new quote and resubmit for review')).toBeEnabled();
  });
}

for (const usdc of [false, true]) {
  test(`merchant settlement in Base ${usdc ? 'USDC' : 'ETH'} shows precise terms, bound consent and final cost`, async ({ page }) => {
    (await mockBackoffice(page, 'merchant')).mustChangePassword = false;
    await page.addInitScript(raw => localStorage.setItem('dexwallet:merchant:session',
      JSON.stringify({ generation: 'base-settlement', token: raw })), token('merchant', 1));
    const target = { merchantIdx: userIdx, network: 'base-sepolia', assetId: usdc ? 'base-sepolia:usdc' : 'base-sepolia:eth',
      addressVersion: 1, address: '0xecd14f7586f5053cecae148ae26309c2277d86a8' };
    const entry: SolSettlementData = { ...target, settlementIdx: '01234567890123456', quoteIdx: '', reviewEnabled: true,
      feePolicy: usdc ? 'base_usdc_actual_shared_v1' : 'base_eth_actual_shared_v1', submittedAt: 0, requestedAt: 0, closedAt: 0, amountUsd: '10.00',
      usdPerEth: '1000000', netEth: '0.000009766579999549', feeCapEth: '0.000000233420000451',
      requestFeeEth: '', networkFeeEth: '0', usedFeeEth: '0', chargedUsd: '0.00', payoutSignature: '',
      usdPerSol: '', netSol: '', requestFeeSol: '', networkFeeSol: '', usedFeeSol: '', feeCapSol: '',
      usdPerUsdc: '', netUsdc: '', usdPerTestUsdt: '', netTestUsdt: '', fundingCapSol: '', fundedSol: '',
      expiresAt: Date.now() + 120_000, state: 'quoted', reviewReason: '' };
    if (usdc) {
      entry.usdPerEth = '2000'; entry.netEth = ''; entry.feeCapEth = '0.000021';
      entry.usdPerUsdc = '0.98'; entry.netUsdc = '10.161224';
      entry.firstReceiptFeeEth = '0.000003';
    }
    await page.route('**/api/v1/merchant/funds', route => route.fulfill({ json: envelope({ ...target,
      incomeUsd: '12.50', payableUsd: '12.50', minimumUsd: '10.00', refundHeldUsd: '0.00',
      settlementHeldUsd: entry.submittedAt ? '10.00' : '0.00', availableUsd: entry.submittedAt ? '2.50' : '12.50',
      canQuote: true, canApply: true } satisfies MerchantFundsData) }));
    const path = '**/api/v1/merchant/sol-settlements';
    await page.route(path + '?*', route => route.fulfill({ json: envelope({ items: entry.submittedAt ? [entry] : [] }) }));
    await page.route(path + '/quote', route => route.fulfill({ json: envelope(entry) }));
    await page.route(path + '/' + entry.settlementIdx + '/apply', route => {
      expect(route.request().postDataJSON()).toEqual({ feePolicy: usdc ? 'base_usdc_actual_shared_v1' : 'base_eth_actual_shared_v1' });
      entry.submittedAt = Date.now(); entry.state = 'pending'; entry.quoteIdx = '00123456789012345';
      return route.fulfill({ json: envelope(entry) });
    });
    await page.goto('http://127.0.0.1:5174/settlements');
    await page.getByLabel('Settlement amount (USD)').fill('10');
    await page.getByRole('button', { name: 'Estimate net payout' }).click();
    if (usdc) {
      await expect(page.getByText('10.161224 USDC')).toBeVisible();
      await expect(page.getByText('0.98 USD')).toBeVisible();
      await expect(page.getByText('2000 USD')).toBeVisible();
      await expect(page.getByText(/extra gas for first USDC receipt/)).toBeVisible();
      await expect(page.getByText('0.000003 ETH')).toBeVisible();
      await expect(page.getByRole('checkbox')).toHaveCount(1);
      delete entry.firstReceiptFeeEth;
      await page.getByRole('button', { name: 'Estimate net payout' }).click();
      await expect(page.getByText(/extra gas for first USDC receipt/)).toHaveCount(0);
    } else {
      await expect(page.getByText(entry.netEth + ' ETH')).toBeVisible();
    }
    await expect(page.getByText(entry.feeCapEth + ' ETH')).toBeVisible();
    await expect(page.getByText(/L1 data and operator fees/)).toBeVisible();
    const submit = page.getByRole('button', { name: 'Reserve funds and submit for review' });
    await expect(submit).toBeDisabled();
    await page.getByRole('checkbox', { name: /I authorize actual network fees/ }).check();
    await submit.click();
    await expect(page.locator('summary')).toContainText('Pending review');
    entry.state = 'settled'; entry.closedAt = Date.now(); entry.chargedUsd = usdc ? '9.96' : '9.89';
    entry.payoutSignature = '0x' + 'a'.repeat(64);
    entry.networkFeeEth = entry.usedFeeEth = usdc ? '0.0000042' : '0.000000126330000451';
    await page.reload();
    await page.locator('summary').click();
    await expect(page.getByText('Transaction hash')).toBeVisible();
    await expect(page.getByText(entry.payoutSignature)).toBeVisible();
    await expect(page.getByText(entry.networkFeeEth + ' ETH').first()).toBeVisible();
    await expect(page.getByText(usdc ? '0.04 USD' : '0.11 USD', { exact: true })).toBeVisible();
    await expect(page.locator('details.bo-settlement')).not.toContainText('SOL');
  });
}

for (const usdt of [false, true]) {
  test(`merchant settlement in Nile ${usdt ? 'test USDT' : 'TRX'} updates the first receipt estimate before consent`, async ({ page }) => {
    (await mockBackoffice(page, 'merchant')).mustChangePassword = false;
    await page.addInitScript(raw => localStorage.setItem('dexwallet:merchant:session',
      JSON.stringify({ generation: 'nile-settlement', token: raw })), token('merchant', 1));
    const target = { merchantIdx: userIdx, network: 'tron-nile', assetId: usdt ? 'tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn' : 'tron-nile:trx',
      addressVersion: 1, address: 'TDHZum2JgP2ZgfnveW9f3VM3UjaafdJXio' };
    const entry: SolSettlementData = { ...target, settlementIdx: '01234567890123456', quoteIdx: '', reviewEnabled: true,
      feePolicy: usdt ? 'nile_usdt_actual_shared_v1' : 'nile_trx_actual_shared_v1', submittedAt: 0, requestedAt: 0, closedAt: 0, amountUsd: '10.00',
      usdPerEth: '', netEth: '', feeCapEth: '', requestFeeEth: '', networkFeeEth: '', usedFeeEth: '',
      ...(usdt
        ? { usdPerTrx: '0.3', feeCapTrx: '3.345', estimatedFeeTrx: '2.965', firstReceiptFeeTrx: '1.5',
          estimatedEnergyTrx: '2.965', estimatedBandwidthTrx: '0', energyLimitTrx: '3' }
        : { usdPerTrx: '5', netTrx: '0.9', feeCapTrx: '1.1', estimatedFeeTrx: '1.1', firstReceiptFeeTrx: '1.1' }),
      networkFeeTrx: '0', usedFeeTrx: '0', chargedUsd: '0.00', payoutSignature: '',
      usdPerSol: '', netSol: '', requestFeeSol: '', networkFeeSol: '', usedFeeSol: '', feeCapSol: '',
      usdPerUsdc: '', netUsdc: '', usdPerTestUsdt: usdt ? '1000' : '', netTestUsdt: usdt ? '0.008996' : '', fundingCapSol: '', fundedSol: '',
      expiresAt: Date.now() + 120_000, state: 'quoted', reviewReason: '' };
    await page.route('**/api/v1/merchant/funds', route => route.fulfill({ json: envelope({ ...target,
      incomeUsd: '12.50', payableUsd: '12.50', minimumUsd: '10.00', refundHeldUsd: '0.00',
      settlementHeldUsd: '0.00', availableUsd: '12.50', canQuote: true, canApply: true } satisfies MerchantFundsData) }));
    const path = '**/api/v1/merchant/sol-settlements';
    await page.route(path + '?*', route => route.fulfill({ json: envelope({ items: entry.submittedAt ? [entry] : [] }) }));
    await page.route(path + '/quote', route => route.fulfill({ json: envelope(entry) }));
    await page.route(path + '/' + entry.settlementIdx + '/apply', route => {
      expect(route.request().postDataJSON()).toEqual({ feePolicy: entry.feePolicy });
      entry.submittedAt = Date.now(); entry.state = 'pending'; entry.quoteIdx = '00123456789012345';
      return route.fulfill({ json: envelope(entry) });
    });
    await page.goto('http://127.0.0.1:5174/settlements');
    await page.getByLabel('Settlement amount (USD)').fill('10');
    const estimate = page.getByRole('button', { name: 'Estimate net payout' });
    await estimate.click();
    const extra = page.getByText(usdt ? /extra Energy for first Test USDT receipt/ : /extra cost to activate the receiving wallet/);
    await expect(extra).toBeVisible();
    if (usdt) {
      for (const amount of ['0.008996 Test USDT', '1000 USD', '0.3 USD', '3.345 TRX', '3 TRX', '1.5 TRX', '0 TRX']) {
        await expect(page.getByText(amount, { exact: true })).toBeVisible();
      }
      await expect(page.getByText('Estimated bandwidth cost')).toBeVisible();
      await expect(page.getByText('Estimated Energy cost')).toBeVisible();
    } else {
      await expect(page.getByText('0.9 TRX')).toBeVisible();
    }
    const consent = page.getByRole('checkbox');
    await consent.check();
    delete entry.firstReceiptFeeTrx;
    if (usdt) {
      entry.estimatedEnergyTrx = entry.estimatedFeeTrx = '1.465';
    } else {
      entry.estimatedFeeTrx = '0'; entry.netTrx = '1.733'; entry.feeCapTrx = '0.267';
    }
    await estimate.click();
    await expect(extra).toHaveCount(0);
    await expect(page.getByText('0 TRX', { exact: true })).toBeVisible();
    if (usdt) {
      await expect(page.getByText('1.465 TRX')).toHaveCount(2);
    } else {
      await expect(page.getByText('1.733 TRX')).toBeVisible();
      await expect(page.getByText('0.267 TRX')).toBeVisible();
    }
    await expect(consent).not.toBeChecked();
    const submit = page.getByRole('button', { name: 'Reserve funds and submit for review' });
    await expect(submit).toBeDisabled();
    await consent.check();
    await submit.click();
    await expect(page.locator('summary')).toContainText('Pending review');
    entry.state = 'settled'; entry.closedAt = Date.now(); entry.chargedUsd = usdt ? '9.43' : '8.66';
    if (usdt) entry.networkFeeTrx = entry.usedFeeTrx = '1.465';
    entry.payoutSignature = 'a'.repeat(64);
    await page.reload();
    await page.locator('summary').click();
    await expect(page.getByText('Transaction hash')).toBeVisible();
    await expect(page.getByText(usdt ? '0.57 USD' : '1.34 USD', { exact: true })).toBeVisible();
    await expect(page.locator('details.bo-settlement')).not.toContainText('SOL');
  });
}

for (const jetton of [false, true]) {
  test(jetton ? 'merchant TON USDT settlement requires consent only for positive funding'
    : 'merchant TON settlement separates sent amount, recipient costs and net gain', async ({ page }) => {
    (await mockBackoffice(page, 'merchant')).mustChangePassword = false;
    await page.addInitScript(raw => localStorage.setItem('dexwallet:merchant:session',
      JSON.stringify({ generation: 'ton-settlement', token: raw })), token('merchant', 1));
    const target = { merchantIdx: userIdx, network: 'ton-testnet', assetId: jetton
      ? 'ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e' : 'ton-testnet:ton',
      addressVersion: 1, address: '0:' + 'a'.repeat(64) };
    const entry: SolSettlementData = { ...target, settlementIdx: '01234567890123456', quoteIdx: '', reviewEnabled: true,
      feePolicy: 'ton_actual_shared_v1', submittedAt: 0, requestedAt: 0, closedAt: 0, amountUsd: '10.00',
      usdPerEth: '', netEth: '', feeCapEth: '', requestFeeEth: '', networkFeeEth: '', usedFeeEth: '',
      usdPerTon: '1000', sentTon: '0.009', estimatedGainTon: '0.0089', feeCapTon: '0.001', estimatedFeeTon: '0.00039',
      recipientFeeTon: '0.0001', networkFeeTon: '0', usedFeeTon: '0', chargedUsd: '0.00', payoutSignature: '',
      usdPerSol: '', netSol: '', requestFeeSol: '', networkFeeSol: '', usedFeeSol: '', feeCapSol: '',
      usdPerUsdc: '', netUsdc: '', usdPerTestUsdt: '', netTestUsdt: '', fundingCapSol: '', fundedSol: '',
      expiresAt: Date.now() + 120_000, state: 'quoted', reviewReason: '' };
    if (jetton) Object.assign(entry, { feePolicy: 'ton_usdt_actual_shared_v1', netTestUsdt: '0.009',
      usdPerTestUsdt: '1000', usdPerTon: '200', estimatedFundingTon: '0', estimatedFeeTon: '0.002771941', feeCapTon: '0.005',
      sentTon: undefined, estimatedGainTon: undefined, recipientFeeTon: undefined });
    await page.route('**/api/v1/merchant/funds', route => route.fulfill({ json: envelope({ ...target,
      incomeUsd: '12.50', payableUsd: '12.50', minimumUsd: '10.00', refundHeldUsd: '0.00',
      settlementHeldUsd: '0.00', availableUsd: '12.50', canQuote: true, canApply: true } satisfies MerchantFundsData) }));
    const path = '**/api/v1/merchant/sol-settlements';
    await page.route(path + '?*', route => route.fulfill({ json: envelope({ items: entry.submittedAt ? [entry] : [] }) }));
    const publicKey = 'b'.repeat(64);
    await page.route(path + '/quote', route => {
      expect(route.request().postDataJSON()).toEqual({ addressVersion: 1, amountUsd: '10', tonPublicKey: publicKey });
      return route.fulfill({ json: envelope(entry) });
    });
    await page.route(path + '/' + entry.settlementIdx + '/apply', route => {
      expect(route.request().postDataJSON()).toEqual({ feePolicy: entry.feePolicy,
        ...(jetton && { estimatedFundingTon: '0.000974433' }) });
      entry.submittedAt = Date.now(); entry.state = 'pending'; entry.quoteIdx = '00123456789012345';
      return route.fulfill({ json: envelope(entry) });
    });
    await page.goto('http://127.0.0.1:5174/settlements');
    await page.getByLabel('Settlement amount (USD)').fill('10');
    const estimate = page.getByRole('button', { name: 'Estimate net payout' });
    const key = page.getByLabel(/Receiving wallet public key/);
    await key.fill(publicKey);
    await estimate.click();
    for (const value of jetton ? ['0.009 Test USDT', '1000 USD', '200 USD', '0.005 TON', '0.002771941 TON']
      : ['0.009 TON', '0.0089 TON', '0.0001 TON', '0.00039 TON', '0.001 TON']) {
      await expect(page.getByText(value, { exact: true })).toBeVisible();
    }
    const consent = page.getByRole('checkbox', { name: /I authorize actual network fees/ });
    if (jetton) {
      await expect(page.getByRole('checkbox')).toHaveCount(1);
      await expect(page.getByText('Estimated token account top-up')).toHaveCount(0);
      entry.estimatedFundingTon = '0.000974433';
    }
    await consent.check();
    await key.clear();
    await expect(consent).toHaveCount(0);
    await key.fill(publicKey);
    await estimate.click();
    await expect(consent).not.toBeChecked();
    const submit = page.getByRole('button', { name: 'Reserve funds and submit for review' });
    await expect(submit).toBeDisabled();
    await consent.check();
    if (jetton) {
      await expect(page.getByText('Estimated token account top-up')).toBeVisible();
      await expect(submit).toBeDisabled();
      await page.getByRole('checkbox', { name: /authorize actual token account funding/ }).check();
    }
    await submit.click();
    await expect(page.locator('summary')).toContainText('Pending review');
    Object.assign(entry, { state: 'settled', closedAt: Date.now(), chargedUsd: '9.38', actualGainTon: '0.00889',
      networkFeeTon: '0.000388', usedFeeTon: '0.000388', platformStorageTon: '0.000000023', payoutSignature: 'c'.repeat(64) });
    if (jetton) Object.assign(entry, { actualGainTon: undefined, chargedUsd: '9.74', actualFundingTon: '0.000974433',
      networkFeeTon: '0.002771941', usedFeeTon: '0.003746374' });
    await page.reload();
    await page.locator('summary').click();
    for (const value of jetton ? ['0.26 USD', '0.003746374 TON', 'Actual reserve deposited', 'Combined network and reserve cap']
      : ['Actual wallet increase', '0.00889 TON', '0.000000023 TON', '0.62 USD', 'Signed message body hash']) {
      await expect(page.getByText(value, { exact: true })).toBeVisible();
    }
    await expect(page.locator('details.bo-settlement')).not.toContainText('SOL');
  });
}

for (const [assetId, symbol, receiptMint] of [
  ['ton-testnet:ton', 'TON', undefined],
  ['ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e', 'test USDT', '0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e'],
  ['base-sepolia:eth', 'ETH', undefined],
  ['base-sepolia:usdc', 'USDC', '0x036cbd53842c5426634e7929541ec2318f3dcf7e'],
  ['solana-devnet:sol', 'SOL', undefined],
  ['solana-devnet:usdc', 'USDC', '4zMMC9srt5Ri5X14GAgXhaHii3GnPAEERYPJgZJDncDU'],
  ['solana-devnet:usdt:2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5', 'test USDT', '2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5'],
] as const) test('exception desk reviews who pays for ' + assetId + ' without choosing an amount or signing for the wallet', async ({ page }) => {
  await openAdminSession(page);
  const base = assetId.startsWith('base-sepolia:');
  const ton = assetId.startsWith('ton-testnet:');
  const row: AdminExceptionItem = {
    kind: 'receipt', idx: '01234567890123457', requestIdx: '01234567890123458', signature: 'first-receipt',
    network: ton ? 'ton-testnet' : base ? 'base-sepolia' : 'solana-devnet', assetId, ...(receiptMint ? { receiptMint } : {}), recipient: 'registered-address', sender: 'payer', expectedSender: 'payer',
    expectedAssetId: assetId, quantity: '0.7', expectedQuantity: '1', shortQuantity: '0.3',
    liabilityQuantity: '0.7', canReviewReturn: false, canAllocate: false, canMatch: false, canReviewShortfall: true,
    revision: 2, position: 0, eventKind: 'solana_instruction', createdAt: emptyWorkbench.asOf, issues: ['underpaid'], merchantIdx: userIdx,
  };
  let reviewed = 0;
  await page.route('**/api/v1/admin/exceptions?*', route => route.fulfill({ json: envelope({
    asOf: emptyWorkbench.asOf, items: [reviewed ? { ...row, canReviewShortfall: false, shortfallState: 'ready' } : row],
    hasMore: false, liabilities: [{ network: row.network, assetId: row.assetId, quantity: row.quantity, eventCount: 1 }],
  }) }));
  await page.route('**/api/v1/admin/exceptions/' + row.idx + (ton ? '/review-ton-shortfall' : base ? '/review-base-shortfall' : '/review-sol-shortfall'), route => {
    expect(route.request().postDataJSON()).toEqual({ requestIdx: row.requestIdx, signature: row.signature,
      reason: 'verified the first payment', responsibility: 'payer', revision: 2 });
    reviewed++;
    return route.fulfill({ json: envelope({ eventIdx: row.idx, requestIdx: row.requestIdx }) });
  });
  await page.goto('http://127.0.0.1:5175/exceptions');
  await page.getByRole('button', { name: 'Review evidence' }).click();
  const drawer = page.getByRole('dialog');
  const submit = drawer.getByRole('button', { name: 'Allow new payment' });
  await expect(submit).toBeDisabled();
  await drawer.getByLabel('Payer pays').check();
  await expect(submit).toBeDisabled();
  await drawer.getByLabel('Evidence for the shortfall decision').fill('verified the first payment');
  await submit.click();
  await expect(page.getByText('Allow the original wallet to pay 0.3 ' + symbol + '?', { exact: false })).toBeVisible();
  await page.getByRole('button', { name: 'Confirm', exact: true }).click();
  await expect.poll(() => reviewed).toBe(1);
});
