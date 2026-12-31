import type { PropsWithChildren } from 'react';
import { MemoryRouter, Route, Routes } from 'react-router';
import { fireEvent, render, screen } from '@testing-library/react';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import { afterAll, beforeAll, expect, it, vi } from 'vitest';
import { appResources } from '../../apps/user/src/locales';
import * as client from '../../apps/user/src/api/account';

vi.mock('../../apps/user/src/auth/context', () => ({
  useAuth: () => ({ session: { generation: 'test', credential: { idx: '01234567890123456' } }, launch: { mode: 'app' } }),
  RequireAuth: ({ children }: PropsWithChildren) => children,
  Failure: () => <p role="alert">Request failed</p>,
}));
vi.mock('../../apps/user/src/auth/session', () => ({ session: { capture: () => ({}), matches: () => true } }));

let Records: typeof import('../../apps/user/src/view/records').default;
let DepositDetail: typeof import('../../apps/user/src/view/records/deposit-detail').default;
beforeAll(async () => {
  vi.stubEnv('NATIVE_APP', 'true');
  Records = (await import('../../apps/user/src/view/records')).default;
  DepositDetail = (await import('../../apps/user/src/view/records/deposit-detail')).default;
});
afterAll(() => {
  vi.unstubAllEnvs();
  vi.restoreAllMocks();
});

it('opens a submitted Base deposit from App history, rejects another quote and only reads the original receipt', async () => {
  const quoteIdx = 'a'.repeat(32), txHash = '0x' + 'b'.repeat(64);
  const record = { businessType: 'deposit', businessIdx: quoteIdx, quoteIdx, assetId: 'base-sepolia:usdc',
    status: 'completed', createdAt: '2026-12-30T07:00:00Z', amountUsd: '9.99' };
  const path = '/v1/user/base-deposit-orders/' + quoteIdx;
  let attempts = 0;
  const requests = vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) => {
    if (url.startsWith('/v1/user/business-records?')) {
      const scope = new URL(url, 'https://test.local').searchParams.get('scope');
      return decode({ data: { items: scope === 'chain' ? [record] : [], nextCursor: '' } });
    }
    if (url === path) return decode({ data: { quoteIdx: ++attempts === 1 ? 'c'.repeat(32) : quoteIdx,
      assetId: record.assetId, state: 'credited', creditedUsd: record.amountUsd, txHash, actualFeeWei: '1234' } });
    throw new Error('Unexpected request ' + url);
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<MemoryRouter initialEntries={['/records?view=orders']}><I18nextProvider i18n={i18n}>
    <Routes>
      <Route path="/records" element={<Records/>}/>
      <Route path="/chain-deposits/:network/:quoteIdx/:orderIdx" element={<DepositDetail/>}/>
    </Routes>
  </I18nextProvider></MemoryRouter>);
  fireEvent.click(screen.getByRole('link', { name: 'On-chain' }));
  fireEvent.click(await screen.findByRole('link', { name: quoteIdx }));
  expect(await screen.findByRole('alert')).toBeInTheDocument();
  expect(screen.queryByText(txHash)).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: i18n.t('wdRefresh') }));
  expect(await screen.findByText(txHash)).toBeInTheDocument();
  expect(screen.getByText('1234 wei')).toBeInTheDocument();
  expect(requests.mock.calls.filter(([url]) => url === path)).toHaveLength(2);
  for (const [, , options] of requests.mock.calls) {
    expect(options?.method ?? 'GET').toBe('GET');
    expect(options?.body).toBeUndefined();
  }
});

it('finds the original split payment from App history and keeps a returned transfer separate from an outstanding one', async () => {
  const MerchantCheckout = (await import('../../apps/user/src/view/merchant-checkout')).default;
  const idx = '01111111111111111', token = 'a'.repeat(32), createdAt = '2026-12-30T07:00:00Z';
  const checkout = '/v1/user/merchant-checkout';
  const requests = vi.spyOn(client, 'userRequest').mockImplementation(async (path, decode) => {
    if (path.startsWith('/v1/user/business-records?scope=chain')) return decode({ data: { items: [{
      businessType: 'combined_return', businessIdx: idx, status: 'processing', amountUsd: '10.00',
      createdAt, merchantOrderToken: token,
    }], nextCursor: '' } });
    if (path === checkout) return decode({ data: {
      idx, shareToken: token, merchantName: 'Shop', title: 'Prior order', state: 'open', methods: ['combined', 'balance'],
      amountUsd: '10.00', balancePaymentAvailable: true, combinedReturns: [{
        releasedUsd: '3.00', releasedAt: createdAt, pendingCount: 1, returnedCount: 1,
      }],
    } });
    if (path === checkout + '/combined-sol-returns') return decode({ data: { items: [
      { signature: 'first', instruction: 0, amountSol: '0.0005', state: 'returned', returnSignature: 'confirmed' },
      { signature: 'second', instruction: 1, amountSol: '0.0008', state: 'signed' },
    ] } });
    if (path === checkout + '/combined-base-returns' || path === checkout + '/combined-ton-returns') return decode({ data: { items: [] } });
    throw new Error('Unexpected request ' + path);
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<MemoryRouter initialEntries={['/records?view=chain']}><I18nextProvider i18n={i18n}>
    <Routes>
      <Route path="/records" element={<Records/>}/>
      <Route path="/checkout/:token" element={<MerchantCheckout/>}/>
    </Routes>
  </I18nextProvider></MemoryRouter>);
  fireEvent.click(await screen.findByRole('link', { name: idx }));
  expect(await screen.findByText('Partially returned')).toBeVisible();
  expect(await screen.findByText('Refund confirmed')).toBeVisible();
  expect(screen.getByText('Tracking the signed return')).toBeVisible();
  expect(screen.getByText(/0\.0008 SOL/)).toBeVisible();
  expect(screen.queryByText('Order paid')).toBeNull();
  expect(screen.queryByRole('alert')).toBeNull();
  expect(requests.mock.calls.map(([path]) => path).slice(1).sort()).toEqual([
    checkout, checkout + '/combined-base-returns', checkout + '/combined-sol-returns', checkout + '/combined-ton-returns',
  ]);
});

it('shows only outgoing payments including App reservations and rejects an incoming row before listing it', async () => {
  const idx = '01111111111111111', token = 'b'.repeat(32), createdAt = '2026-12-30T07:00:00Z';
  const reservation = { businessType: 'payment', businessIdx: idx, status: 'processing', amountUsd: '18.00',
    createdAt, merchantOrderToken: token, assetId: 'solana-devnet:sol' };
  let incoming = false;
  vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) => {
    expect(new URL(url, 'https://test.local').searchParams.get('scope')).toBe('payments');
    const items = incoming ? [{ businessType: 'transfer', incoming: true, businessIdx: idx, status: 'completed', amountUsd: '3.00', createdAt }] : [reservation];
    return decode({ data: { items, nextCursor: '' } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<MemoryRouter initialEntries={['/records?view=payments']}><I18nextProvider i18n={i18n}><Records/></I18nextProvider></MemoryRouter>);
  expect(await screen.findByRole('link', { name: idx })).toHaveAttribute('href', '/checkout/' + token);
  expect(screen.getByRole('article')).toHaveTextContent('In progress');
  expect(screen.getByRole('article')).toHaveTextContent('Order amount 18.00 USD');
  incoming = true;
  fireEvent.click(screen.getByRole('button', { name: i18n.t('refreshRecords') }));
  expect(await screen.findByRole('alert')).toBeInTheDocument();
  expect(screen.queryByRole('article')).toBeNull();
});

it('keeps the original Solana receipt across a failed check and only shows credit after posting', async () => {
  const quoteIdx = 'a'.repeat(32), orderIdx = 'b'.repeat(32);
  const txSignature = 'tTrrbqujhmBRtQwWnDNeZfU1SaWBWbPVsCC7dUqAovpBA2t2NtEWkKJYryNpBH6meGE5jLgdk3m8VXnbRbaFBrD';
  let state = 'finalized';
  vi.spyOn(client, 'userRequest').mockImplementation(async (path, decode, options) => {
    expect(path.endsWith(quoteIdx)).toBe(true);
    expect(options?.method ?? 'GET').toBe('GET');
    if (state === 'offline') throw new Error('offline');
    return decode({ data: { quoteIdx, orderIdx, state: 'accepted', executionState: 'finalized', txSignature,
      actualFeeLamports: 10000, assetId: 'solana-devnet:sol', acceptedAt: 10, quoteExpiresAt: 20, reviewAfter: 30,
      lastValidBlockHeight: 100, messageSha256: 'a'.repeat(64), messageBase64: 'Ag==',
      ...(state === 'posted' && { creditedAt: 31, creditedUsd: '0.01' }) } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<MemoryRouter initialEntries={['/chain-deposits/solana-devnet/' + quoteIdx + '/' + orderIdx]}><I18nextProvider i18n={i18n}>
    <Routes><Route path="/chain-deposits/:network/:quoteIdx/:orderIdx" element={<DepositDetail/>}/></Routes>
  </I18nextProvider></MemoryRouter>);
  expect(await screen.findByText(txSignature)).toBeInTheDocument();
  expect(screen.getByRole('heading', { name: 'Crediting balance' })).toBeInTheDocument();
  const refresh = () => fireEvent.click(screen.getByRole('button', { name: i18n.t('wdRefresh') }));
  state = 'offline';
  refresh();
  expect(await screen.findByRole('alert')).toBeInTheDocument();
  expect(screen.getByText(txSignature)).toBeInTheDocument();
  expect(screen.queryByText('0.01 USD')).toBeNull();
  state = 'posted';
  refresh();
  expect(await screen.findByRole('heading', { name: 'Credited' })).toBeInTheDocument();
  expect(screen.getByText('0.01 USD')).toBeInTheDocument();
});
