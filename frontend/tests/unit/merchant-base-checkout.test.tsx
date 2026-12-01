import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import { expect, it, vi } from 'vitest';
import fixture from '../../../scripts/payment_probe/testdata/base-merchant-usdc.json';
import { appResources } from '../../apps/user/src/locales';
import * as api from '../../apps/user/src/api/account';
import * as signing from '../../apps/user/src/app/native/chain-transfer/base-deposit';
import BaseCheckout from '../../apps/user/src/view/merchant-checkout/base';

vi.mock('../../apps/user/src/app/native/local-wallet/repository', () => ({
  listWalletRecords: async () => [{ walletId: 'local', name: 'Base test wallet', available: true, state: 'ready',
    accounts: [{ network: 'base', address: fixture.authorizer }] }],
}));

const q = {
  orderIdx: fixture.orderIdx, quoteIdx: fixture.quoteIdx, walletAddress: fixture.authorizer, recipient: fixture.payee,
  amountUsd: fixture.orderUsd, usdPerEth: fixture.usdPerEth, usdPerUsdc: fixture.usdPerUsdc,
  principalUsdc: '0.010205', feeCapUsdc: '0.002328', totalUsdc: '0.012533', feeCapEth: '0.000001140662324822',
  validBefore: fixture.validBefore, expiresAt: (fixture.validBefore - 1) * 1000, digest: fixture.digest,
};
it('rebuilds the Base Sepolia merchant signature and checks principal, fee and recipient before unlock', () => {
  vi.spyOn(Date, 'now').mockReturnValue(q.expiresAt - 1000);
  const check = (quote: typeof q) => signing.merchantBaseDigest(quote, q.orderIdx, q.amountUsd, q.walletAddress);
  expect(check(q)).toHaveLength(32);
  for (const tampered of [{ principalUsdc: '0.010204' }, { feeCapUsdc: '0.002327' }, { recipient: q.walletAddress },
    { orderIdx: '0'.repeat(17) }, { validBefore: q.validBefore + 1 }, { digest: '0x' + '0'.repeat(64) }]) {
    expect(() => check({ ...q, ...tampered })).toThrow();
  }
  vi.mocked(Date.now).mockRestore();
});
it('shows a maximum fee and the return terms before requesting a wallet signature', async () => {
  vi.spyOn(Date, 'now').mockReturnValue(q.expiresAt - 30000);
  const shareToken = '1'.repeat(32);
  const row = { idx: q.orderIdx, amountUsd: q.amountUsd, merchantName: 'Shop', title: 'Book',
    state: 'open' as const, expiresAt: q.expiresAt, methods: ['chain'], baseUsdcAvailable: true, shareToken };
  const sign = vi.spyOn(signing, 'signMerchantBase').mockResolvedValue('test-signature');
  vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith('/quote-base-usdc')) {
      expect(options?.body).toEqual({ shareToken, walletAddress: q.walletAddress });
      return decode({ data: q });
    }
    expect(path).toBe('/v1/user/merchant-checkout/authorize-base-usdc');
    expect(options?.body).toEqual({ shareToken, quoteIdx: q.quoteIdx, userSignature: 'test-signature' });
    return decode({ data: { ...row, state: 'processing' } });
  });
  const refresh = vi.fn(), i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><BaseCheckout row={row} userIdx="payer" refresh={refresh}/></I18nextProvider>);
  fireEvent.click(await screen.findByRole('button', { name: 'Get Base Sepolia USDC quote' }));
  expect(await screen.findByText('0.012533 USDC')).toBeVisible();
  expect(screen.getByText('0.002328 USDC (0.000001140662324822 ETH)')).toBeVisible();
  expect(screen.getByText(/Unused fee budget returns in USDC/)).toBeVisible();
  expect(sign).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: /confirm payment/i }));
  await waitFor(() => expect(refresh).toHaveBeenCalledOnce());
  vi.mocked(Date.now).mockRestore();
});
