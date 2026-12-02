import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import { expect, it, vi } from 'vitest';
import captured from '../../../backend/logic/chainassets/testdata/merchant-test-usdt-existing.json';
import { appResources } from '../../apps/user/src/locales';
import * as api from '../../apps/user/src/api/account';
import * as signing from '../../apps/user/src/app/native/chain-transfer/sol-deposit';
import SolCheckout from '../../apps/user/src/view/merchant-checkout/sol';

vi.mock('../../apps/user/src/app/native/local-wallet/repository', () => ({
  listWalletRecords: async () => [{ walletId: 'local', name: 'Local', available: true, state: 'ready',
    accounts: [{ network: 'solana', address: captured.quote.walletAddress }] }],
}));

it('shows the selected project mint, principal and fee before authorizing the original merchant quote', async () => {
  const q = { ...captured.quote, solFailureFeeCapUsd: '0.00', expiresAt: Date.now() + 30_000 };
  const shareToken = '1'.repeat(32);
  const row = { idx: q.orderIdx, amountUsd: q.amountUsd, merchantName: 'Shop', title: 'Test order',
    expiresAt: q.expiresAt, state: 'open' as const, methods: ['chain'], shareToken, solUsdcPaymentAvailable: true, solTestUsdtAssetId: q.assetId };
  const sign = vi.spyOn(signing, 'signLocalMerchantSol').mockResolvedValue('wallet-signature');
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith('/quote-sol-token')) {
      expect(options?.body).toEqual({ supportsSolGasReserve: true, shareToken, walletAddress: q.walletAddress, assetId: q.assetId });
      return decode({ data: q });
    }
    expect(path).toBe('/v1/user/merchant-checkout/authorize-sol');
    expect(options?.body).toEqual({ shareToken, quoteIdx: q.quoteIdx, userSignature: 'wallet-signature', solFailureFeeCapUsd: '0.00' });
    return decode({ data: { ...row, state: 'processing' } });
  });
  const refresh = vi.fn();
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><SolCheckout row={row} userIdx="payer" refresh={refresh}/></I18nextProvider>);
  const asset = await screen.findByLabelText('Payment asset');
  fireEvent.change(asset, { target: { value: q.assetId } });
  expect(screen.getByText(q.mint, { exact: false })).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'Get Devnet Project test USDT quote' }));
  expect(await screen.findByText('0.010205 Project test USDT')).toBeVisible();
  expect(screen.getByText('0.00102 Project test USDT (0.00001 SOL)')).toBeVisible();
  expect(screen.getByText('0.011225 Project test USDT')).toBeVisible();
  expect(screen.getByText(/separate USD hold of \$0\.00/)).toBeVisible();
  expect(() => signing.checkedMerchantSolMessage({ ...q, solFailureFeeCapUsd: '0.01' }, q.orderIdx, q.amountUsd, q.walletAddress, q.assetId as signing.MerchantSolanaCurrency)).toThrow(/USD reserve/);
  expect(sign).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: /confirm payment/i }));
  await waitFor(() => expect(refresh).toHaveBeenCalledOnce());
  expect(sign).toHaveBeenCalledWith('payer', 'local', q, q.orderIdx, q.amountUsd, q.walletAddress, expect.any(AbortSignal), q.assetId);
  expect(request).toHaveBeenCalledTimes(2);
});
