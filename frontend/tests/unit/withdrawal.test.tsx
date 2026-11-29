import { fireEvent, render, screen } from '@testing-library/react';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import { afterEach, expect, it, vi } from 'vitest';
import * as client from '../../apps/user/src/api/account';
import { nativeCatalog } from '../../apps/user/src/app/native/local-wallet/bridge';
import { appResources } from '../../apps/user/src/locales';
import AppWithdrawal from '../../apps/user/src/view/withdrawals/app';

vi.mock('../../apps/user/src/app/native/local-wallet/bridge', () => ({
  nativeCatalog: { get: vi.fn(), set: vi.fn() },
}));

afterEach(() => { vi.restoreAllMocks(); vi.clearAllMocks(); });
const recipient = '9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf';
const idx = '01234567890123456';
async function open() {
  const i18n = await createAppI18n('user', appResources, 'en');
  const view = render(<I18nextProvider i18n={i18n}><AppWithdrawal userIdx="user-1" onChanged={() => {}}/></I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Withdraw to blockchain' }));
  return view;
}
it('shows a disabled channel without offering to reserve funds', async () => {
  vi.mocked(nativeCatalog.get).mockResolvedValue({ value: null });
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (_url, decode) => decode({ data: { available: false } }));
  await open();
  expect(await screen.findByText('Blockchain withdrawals are currently unavailable.')).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Get withdrawal quote' })).toBeNull();
  expect(request.mock.calls.map(x => x[0])).toEqual(['/v1/user/withdrawal-channel']);
});
it('recovers the original held order after losing the confirmation response and restarting', async () => {
  let saved: string | null = null;
  let confirmed = false;
  vi.mocked(nativeCatalog.get).mockImplementation(async () => ({ value: saved }));
  vi.mocked(nativeCatalog.set).mockImplementation(async ({ value }) => { saved = value; });
  const order = { idx, assetId: 'solana-devnet:sol', recipient, totalUsd: '5.00', netQuantity: '0.049995', feeQuantity: '0.000005', feeUsd: '0.0005', usdPerCoin: '100', rateSource: 'test_sheet', expiresAt: Date.now() + 30_000 };
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) => {
    if (url.endsWith('/withdrawal-channel')) return decode({ data: { available: true, minUsd: '5', maxUsd: '25' } });
    if (url.endsWith('/confirm')) {
      expect(saved).toBe(idx);
      confirmed = true;
      throw new Error('response lost');
    }
    return decode({ data: { ...order, status: confirmed ? 'pending_review' : 'quoted' } });
  });
  const view = await open();
  fireEvent.change(await screen.findByLabelText('My receiving wallet address'), { target: { value: recipient } });
  fireEvent.change(screen.getByLabelText('Total USD to hold'), { target: { value: '5' } });
  fireEvent.click(screen.getByRole('button', { name: 'Get withdrawal quote' }));
  expect(await screen.findByText('0.049995 SOL')).toBeVisible();
  expect(screen.getByText('0.000005 SOL · $0.0005')).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'Confirm and hold USD' }));
  await screen.findByRole('alert');
  view.unmount();
  await open();
  fireEvent.click(await screen.findByRole('button', { name: 'Check original withdrawal' }));
  expect(await screen.findByText(/USD held · under review/)).toBeVisible();
  expect(request.mock.calls.filter(x => x[2]?.method === 'POST').map(x => x[0])).toEqual([
    '/v1/user/withdrawals/quote', '/v1/user/withdrawals/' + idx + '/confirm',
  ]);
});
it('links a finalized withdrawal to the original Devnet signature and removes the cancel action', async () => {
  const signature = '48Ush92KgFSpkTe4NCRM1dFoqs6DPFx8JbeUnsV2BwiNjx9RzpXciwqAabeEXaqa6wbsKvTLSMGAMr5iDn4iCEyM';
  vi.mocked(nativeCatalog.get).mockResolvedValue({ value: idx });
  vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) =>
    decode({ data: url.endsWith('/withdrawal-channel') ? { available: false } : {
      idx, assetId: 'solana-devnet:sol', recipient, totalUsd: '5.00', feeQuantity: '0.000005', netQuantity: '0.049995',
      feeUsd: '0.0005', usdPerCoin: '100', rateSource: 'test_sheet', status: 'completed', txSignature: signature, expiresAt: Date.now() - 60_000,
    } }));
  await open();
  fireEvent.click(await screen.findByRole('button', { name: 'Check original withdrawal' }));
  expect(await screen.findByText(/Completed · SOL delivered/)).toBeVisible();
  expect(screen.getByRole('link', { name: signature })).toHaveAttribute('href', 'https://explorer.solana.com/tx/' + signature + '?cluster=devnet');
  expect(screen.queryByRole('button', { name: 'Cancel and release USD' })).toBeNull();
});
