import { fireEvent, render, screen } from '@testing-library/react';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import { expect, it, vi } from 'vitest';
import { appResources } from '../../apps/user/src/locales';
import * as api from '../../apps/user/src/api/account';
import CombinedTonReturns from '../../apps/user/src/view/merchant-checkout/combined-ton-returns';

const shareToken = 'c'.repeat(32);
const refund = {
  incomingHash: '2'.repeat(64), amountNano: '10000000', refundAddress: '0:' + 'a'.repeat(64), authorized: false,
  feeQuoteIdx: '3'.repeat(32), usdPerTon: '1250', feeCapNano: '800000', feeCapUsd: '1.00', responsibility: 'payer',
  usedFailureNano: '0',
};

async function show() {
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><CombinedTonReturns shareToken={shareToken} refresh={0}/></I18nextProvider>);
}

it('uses a separate cumulative grant for the verified TON transfer, with no authorization for platform costs', async () => {
  const pending = { ...refund, expiresAt: Date.now() + 30000 };
  const platform = { ...pending, incomingHash: '4'.repeat(64), feeQuoteIdx: '5'.repeat(32), responsibility: 'platform',
    feeCapUsd: '0.00', authorized: true, receiveHash: '7'.repeat(64), chargedUsd: '0.00' };
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith('/combined-ton-returns')) {
      expect(options?.body).toEqual({ shareToken });
      return decode({ data: { items: [pending, platform] } });
    }
    expect(path).toBe('/v1/user/merchant-checkout/authorize-combined-ton-return');
    expect(options?.body).toEqual({ shareToken, incomingHash: pending.incomingHash, feeQuoteIdx: pending.feeQuoteIdx,
      feeCapUsd: '1.00', feeRule: 'cumulative_v1' });
    return decode({ data: { items: [{ ...pending, authorized: true, usedFailureNano: '300000', failureState: 'retry_ready' }, platform] } });
  });
  await show();
  const button = await screen.findByRole('button', { name: 'Authorize up to 1.00 USD' });
  expect(screen.getAllByRole('button')).toHaveLength(1);
  expect(screen.getAllByText(/0.01 TON/)).toHaveLength(2);
  expect(screen.getByText(/Ordinary failed refunds and retries/)).toBeVisible();
  expect(screen.getByText('Refund confirmed')).toBeVisible();
  fireEvent.click(button);
  expect(await screen.findByText(/0.0005 TON/)).toBeVisible();
  expect(screen.queryByRole('button')).toBeNull();
  expect(request).toHaveBeenCalledTimes(2);
});

it('rejects a fee cap that does not correspond to the independent TON budget', async () => {
  vi.spyOn(api, 'userRequest').mockResolvedValueOnce({ items: [{ ...refund, expiresAt: Date.now() + 30000, feeCapUsd: '1.01' }] });
  await show();
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(screen.queryByRole('button')).toBeNull();
});
