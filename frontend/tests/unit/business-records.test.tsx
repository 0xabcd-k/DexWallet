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
