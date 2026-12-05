import { fireEvent, render, screen } from '@testing-library/react';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import { expect, it, vi } from 'vitest';
import { ApiError } from '@dexwallet/api-client';
import { nileDepositUSDTContract } from '../../apps/user/src/api/tron-assets';
import { appResources } from '../../apps/user/src/locales';
import * as api from '../../apps/user/src/api/account';
import NilePreview from '../../apps/user/src/view/merchant-checkout/nile';

vi.mock('../../apps/user/src/app/native/local-wallet/repository', () => ({
  listWalletRecords: async () => ['payer1', 'payer2'].map(walletId => ({
    walletId, name: walletId, available: true, state: 'ready', accounts: [{ network: 'tron', address: walletId }],
  })),
}));

it('shows a wallet-specific estimate and can only request another preview', async () => {
  const row = { idx: 'order1', amountUsd: '0.01', merchantName: 'Shop', title: 'Order', state: 'open' as const,
    expiresAt: Date.now() + 60000, methods: ['chain'], shareToken: 'a'.repeat(32) };
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    expect(path).toBe('/v1/user/merchant-checkout/preview-nile-trx');
    const wallet = (options?.body as { walletAddress: string }).walletAddress;
    expect(options?.body).toEqual({ shareToken: row.shareToken, walletAddress: wallet });
    const covered = wallet === 'payer1';
    return decode({ data: { orderIdx: row.idx, amountUsd: row.amountUsd, walletAddress: wallet, usdPerTrx: '0.3',
      principalTrx: '0.033334', estimatedBurnTrx: covered ? '0' : '0.267', burnWithoutBandwidthTrx: '0.267',
      estimatedTotalTrx: covered ? '0.033334' : '0.300334', insufficientBalance: !covered, referenceBlock: 42, expiresAt: Date.now() + 20000 } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><NilePreview row={row} userIdx="payer"/></I18nextProvider>);
  const button = await screen.findByRole('button', { name: 'Estimate Nile TRX' });
  fireEvent.click(button);
  expect(await screen.findByText('0 TRX')).toBeVisible();
  expect(screen.getByText('0.267 TRX')).toBeVisible();
  expect(screen.getByText(/estimates only/i)).toBeVisible();
  fireEvent.change(screen.getByRole('combobox'), { target: { value: 'payer2' } });
  expect(screen.queryByText('0 TRX')).toBeNull();
  fireEvent.click(button);
  expect(await screen.findByText('0.300334 TRX')).toBeVisible();
  expect(screen.getByRole('alert')).toHaveTextContent('Insufficient balance');
  expect(screen.getAllByRole('button')).toHaveLength(1);
  expect(request).toHaveBeenCalledTimes(2);
});

it('keeps Nile test USDT principal separate from both TRX fees and clears stale fees on insufficient tokens', async () => {
  const row = { idx: 'order2', amountUsd: '0.01', merchantName: 'Shop', title: 'Order', state: 'open' as const,
    expiresAt: Date.now() + 60000, methods: ['chain'], shareToken: 'b'.repeat(32), nileTrxPreviewAvailable: true, nileUsdtPreviewAvailable: true };
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    expect(path).toBe('/v1/user/merchant-checkout/preview-nile-usdt');
    expect(options?.body).toEqual({ shareToken:row.shareToken, walletAddress:'payer1' });
    return decode({ data: { orderIdx:row.idx, amountUsd:row.amountUsd, walletAddress:'payer1', contract:nileDepositUSDTContract,
      usdPerUsdt:'0.98', usdPerTrx:'0.30', principalUsdt:'0.010205', energyBurnTrx:'0.465', bandwidthBurnTrx:'0.345',
      estimatedBurnTrx:'0.81', energyLimitTrx:'15', burnWithoutBandwidthTrx:'0.345', insufficientTrx:true,
      referenceBlock:42, expiresAt:Date.now()+20000 } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><NilePreview row={row} userIdx="payer"/></I18nextProvider>);
  fireEvent.change(screen.getByLabelText('Payment asset'), {target:{value:'USDT'}});
  const button = await screen.findByRole('button',{name:'Estimate Nile test USDT'});
  fireEvent.click(button);
  expect(await screen.findByText('0.010205 USDT')).toBeVisible();
  expect(screen.getByText('0.81 TRX')).toBeVisible();
  expect(screen.getByText('Energy limit (excludes bandwidth)')).toBeVisible();
  expect(screen.getByRole('alert')).toHaveTextContent('Insufficient TRX');
  request.mockRejectedValueOnce(new ApiError('business',422,'INSUFFICIENT_BALANCE'));
  fireEvent.click(button);
  expect(await screen.findByText(/Insufficient project test USDT/)).toBeVisible();
  expect(screen.queryByText('0.81 TRX')).toBeNull();
  expect(screen.queryByRole('button',{name:'Confirm payment'})).toBeNull();
});
