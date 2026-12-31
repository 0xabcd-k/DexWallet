import { MemoryRouter, Route, Routes } from 'react-router';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import type { MerchantCheckoutData } from '../../packages/api-contract/src/platform';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import { afterAll, beforeAll, expect, it, vi } from 'vitest';
import { appResources } from '../../apps/user/src/locales';
import * as client from '../../apps/user/src/api/account';
import { chooseWallet } from './choose-wallet';

vi.mock('../../apps/user/src/auth/context', () => ({
  useAuth: () => ({ session: { generation: 'checkout', credential: { idx: '01234567890123456' } }, launch: { mode: 'app' } }),
  Failure: () => <p role="alert">Request failed</p>,
}));
vi.mock('../../apps/user/src/auth/session', () => ({ session: { capture: () => ({}) } }));
vi.mock('../../apps/user/src/app/native/local-wallet/repository', () => ({
  listWalletRecords: async () => [{ walletId: 'local', name: 'Local', available: true, state: 'ready',
    accounts: [{ network: 'solana', address: 'original-wallet' }] }],
}));

let Checkout: typeof import('../../apps/user/src/view/merchant-checkout').default;
beforeAll(async () => {
  vi.stubEnv('NATIVE_APP', 'true');
  Checkout = (await import('../../apps/user/src/view/merchant-checkout')).default;
});
afterAll(() => vi.unstubAllEnvs());

async function open(overrides: Partial<MerchantCheckoutData> = {}, available = '10.00', delay?: Promise<void>) {
  const row: MerchantCheckoutData = {
    idx: '02222222222222222', merchantName: 'Dex Coffee', title: 'Order', amountUsd: '29.90',
    methods: ['balance', 'chain', 'combined'], shareToken: 'c'.repeat(32), expiresAt: Date.now() + 60000,
    state: 'open', balancePaymentAvailable: true, solPaymentAvailable: true,
    combinedSolPreviewAvailable: true, combinedUsdcPreviewAvailable: true, ...overrides,
  };
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (path, decode) => {
    if (path.endsWith('/merchant-checkout')) return decode({ data: row });
    if (path.endsWith('-returns')) return decode({ data: { items: [] } });
    if (path.endsWith('/accounts')) return decode({ data: { accounts: [
      { kind: 'usd_balance', unit: 'USD', balance: available, heldBalance: '30.00', totalBalance: available === '10.00' ? '40.00' : '59.90' },
      { kind: 'reward_usd', unit: 'USD', balance: '0.00', heldBalance: '0.00', totalBalance: '0.00' },
      { kind: 'task_points', unit: 'POINT', balance: '0', heldBalance: '0', totalBalance: '0' },
    ] } });
    if (path.endsWith('/transfer-policy')) return decode({ data: { restrictedUntil: '', plan: { minAmount: '0.01', maxAmount: '100' }, remainingToday: '100' } });
    if (path.endsWith('/preview-combined-sol')) {
      await delay;
      return decode({ data: { orderIdx: row.idx, quoteIdx: 'a'.repeat(32), amountUsd: '29.90', walletAddress: 'original-wallet',
        balanceUsd: '10.00', chainUsd: '19.90', principalSol: '0.199', totalSol: '0.199005', usdPerSol: '100',
        estimatedFeeSol: '0.000005', maxFeeSol: '0.000005', failureFeeCapUsd: '0.00', requiredUsd: '10.00',
        insufficientUsd: false, insufficientSol: false, expiresAt: Date.now() + 30000 } });
    }
    throw new Error('Unexpected or lost response');
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><MemoryRouter initialEntries={['/checkout/' + row.shareToken]}>
    <Routes><Route path="/checkout/:token" element={<Checkout/>}/></Routes>
  </MemoryRouter></I18nextProvider>);
  await screen.findByText(row.title);
  return request;
}

const click = async (name: string) => fireEvent.click(await screen.findByRole('button', { name }));
const edit = (value: string) => fireEvent.change(screen.getByLabelText('Order amount paid from USD balance'), { target: { value } });

it('uses only available USD, carries the shortfall into wallet selection and checks the original order after a lost reserve reply', async () => {
  const request = await open();
  expect(await screen.findByText('$19.90')).toBeVisible();
  await click('Choose payment wallet');
  expect(screen.getByText('19.90 USD')).toBeVisible();
  expect(screen.getByText(/Your balance covers 10.00 USD/)).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: /· Built-in$/ }));
  await click('Use built-in wallet');
  await click('Preview USD balance + SOL');
  await click('Fee details');
  const sheet = await screen.findByRole('dialog', { name: 'Fee details' });
  expect(within(sheet).getByText('10.00 USD + 0.199005 SOL')).toBeVisible();
  expect(sheet).toHaveTextContent('19.90 USD');
  fireEvent.keyDown(sheet, { key: 'Escape' });
  await click('Confirm USD reservation');
  await screen.findByText(appResources.en.orderCheckResult);
  expect(screen.queryByText('Confirm payment')).toBeNull();
  expect(screen.queryByText('Confirm USD reservation')).toBeNull();
  const writes = request.mock.calls.filter(([path]) => path.includes('reserve-combined'));
  expect(writes).toHaveLength(1);
  expect(writes[0]?.[2]?.body).toMatchObject({ balanceUsd: '10.00', failureFeeCapUsd: '0.00' });
});

it('requires a smaller contribution when fully covered and preserves it across networks without holding funds', async () => {
  const request = await open({ methods: ['chain', 'combined'], balancePaymentAvailable: false }, '29.90');
  await screen.findByText(/Your balance covers this order/);
  expect(await screen.findByRole('button', { name: 'Choose payment wallet' })).toBeDisabled();
  await click('Adjust balance contribution');
  for (const invalid of ['-1', '0.001', '30', '0', '29.90']) {
    edit(invalid);
    expect(screen.getByRole('button', { name: 'Choose payment wallet' })).toBeDisabled();
  }
  edit('9.34');
  await click('Use this amount');
  fireEvent.change(screen.getByLabelText('On-chain payment option'), { target: { value: 'combined-usdc' } });
  expect(screen.getByText('$20.56')).toBeVisible();
  await click('Do not use balance');
  expect(screen.getByRole('button', { name: 'On-chain payment' })).toHaveAttribute('aria-pressed', 'true');
  expect(request.mock.calls.some(([path]) => /quote|preview|reserve|authorize|pay-balance/.test(path))).toBe(false);
});

it('rejects an offer that arrives after editing and reverting the contribution', async () => {
  let finish!: () => void;
  await open({}, '10.00', new Promise<void>(resolve => { finish = resolve; }));
  await chooseWallet();
  await click('Preview USD balance + SOL');
  await screen.findByText('Getting quote…');
  await click('Adjust balance contribution');
  edit('9.34');
  edit('10.00');
  await act(async () => finish());
  expect(screen.queryByText('Confirm USD reservation')).toBeNull();
  expect(screen.queryByText('0.199005 SOL')).toBeNull();
  await click('Preview USD balance + SOL');
  await screen.findByText('Confirm USD reservation');
});

it('keeps an unavailable combination read-only even if USD could cover the full order', async () => {
  await open({ methods: ['combined'], balancePaymentAvailable: false, combinedSolPreviewAvailable: false, combinedUsdcPreviewAvailable: false }, '29.90');
  expect(await screen.findByText(/Combined payment is unavailable/)).toBeVisible();
  expect(screen.queryByText('Adjust balance contribution')).toBeNull();
  expect(screen.getByRole('button', { name: 'Confirm payment' })).toBeDisabled();
});

it('treats a finalized transfer awaiting accounting as in progress even when the order window elapsed', async () => {
  const request = await open({ state: 'processing', expiresAt: Date.now() - 3000, solAttemptStatus: 'finalized',
    combinedSolState: 'accepted', combinedSolReservedBalanceUsd: '10.00' });
  expect(await screen.findByText(/On-chain funds received/)).toBeVisible();
  expect(screen.getByText('19.90 USD')).toBeVisible();
  expect(screen.queryByText('Order paid')).toBeNull();
  expect(screen.queryByText('Confirm payment')).toBeNull();
  expect(request.mock.calls.some(([path]) => /accounts|transfer-policy|reserve|authorize|pay-balance/.test(path))).toBe(false);
});
