import { fireEvent, render, screen } from '@testing-library/react';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import { expect, it, vi } from 'vitest';
import { ApiError } from '@dexwallet/api-client';
import { testJettonMaster } from '../../apps/user/src/app/native/chain-transfer/ton-deposit-asset';
import { nileDepositUSDTContract } from '../../apps/user/src/api/tron-assets';
import { appResources } from '../../apps/user/src/locales';
import * as api from '../../apps/user/src/api/account';
import originalCheckout from '../../../backend/logic/chainreceipt/testdata/ton-merchant-usdt-signing.json';
import { TonFeeConsent } from '../../apps/user/src/view/merchant-checkout/ton-fees';
import { signMerchantTon } from '../../apps/user/src/app/native/chain-transfer/ton-deposit';
import NetworkPreview from '../../apps/user/src/view/merchant-checkout/preview';

vi.mock('../../apps/user/src/app/native/chain-transfer/ton-deposit', () => ({ signMerchantTon: vi.fn() }));
vi.mock('../../apps/user/src/app/native/local-wallet/repository', () => ({
  listWalletRecords: async () => ['payer1', 'payer2'].map(walletId => ({
    walletId, name: walletId, available: true, state: 'ready', tonVersion: walletId === 'payer1' ? 'v5r1' : 'v4r2',
    accounts: [{ network: 'tron', address: walletId }, { network: 'ton-testnet', address: walletId + '-test' }, { network: 'ton-mainnet', address: walletId + '-main' }],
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
  render(<I18nextProvider i18n={i18n}><NetworkPreview network="nile" row={row} userIdx="payer"/></I18nextProvider>);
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
  render(<I18nextProvider i18n={i18n}><NetworkPreview network="nile" row={row} userIdx="payer"/></I18nextProvider>);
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

it('quotes the original TON order from a local testnet W5 and discards a quote from another order', async () => {
  const row = { idx: 'shop-ton', amountUsd: '0.02', merchantName: 'Shop', title: 'Order', state: 'open' as const,
    expiresAt: Date.now() + 60000, methods: ['chain'], shareToken: 'c'.repeat(32), tonPreviewAvailable: true, nileUsdtPreviewAvailable: true };
  let orderIdx = row.idx;
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    expect(path).toBe('/v1/user/merchant-checkout/preview-ton');
    expect(options?.body).toEqual({ shareToken: row.shareToken, walletAddress: 'payer1-test', includeFeeOffer: true });
    return decode({ data: { orderIdx, walletAddress: 'payer1-test', amountUsd: '0.02', usdPerTon: '2', principalTon: '0.01',
      simulatedGasTon: '0.00122417', gasBudgetTon: '0.001224184', totalTon: '0.011224184', failureBudgetUsd: '0.00', expiresAt: Date.now() + 20000 } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><NetworkPreview network="ton" row={row} userIdx="payer"/></I18nextProvider>);
  const button = await screen.findByRole('button', { name: 'Estimate TON payment' });
  expect(screen.getAllByRole('option')).toHaveLength(1);
  fireEvent.click(button);
  expect(await screen.findByText('0.011224184 TON')).toBeVisible();
  expect(screen.getByText('0.00122417 TON')).toBeVisible();
  expect(screen.getByText('0.00 USD')).toBeVisible();
  expect(screen.getAllByRole('button')).toHaveLength(1);
  orderIdx = 'another-order';
  fireEvent.click(button);
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(screen.queryByText('0.011224184 TON')).toBeNull();
  expect(request).toHaveBeenCalledTimes(2);
});

it('requires separate consent for both TON fee reserves and releases the original quote', async () => {
  const row = { idx: 'order', amountUsd: '12.50', merchantName: 'Shop', title: 'Order', state: 'open' as const,
    expiresAt: Date.now()+60000, methods: ['chain'], shareToken: 'b'.repeat(32), tonPreviewAvailable: true };
  const quoteIdx='1'.repeat(32), expiresAt=Date.now()+25000;
  const id={quoteIdx, shareToken:row.shareToken};
  const request=vi.spyOn(api,'userRequest').mockImplementation(async(path,decode,options)=>{
    if(path.endsWith('/preview-ton')) return decode({data:{quoteIdx, expiresAt, walletAddress:'payer1-test', orderIdx:row.idx,
      amountUsd:row.amountUsd,usdPerTon:'1250',principalTon:'0.01',simulatedGasTon:'0.00123',gasBudgetTon:'0.001230014',
      totalTon:'0.011230014',failureBudgetUsd:'1.53',changeBudgetTon:'0.000556',changeBudgetUsd:'0.69'}});
    if(path.endsWith('/reserve-ton-fees')){
      expect(options?.body).toEqual({...id,failureBudgetUsd:'1.53',changeBudgetUsd:'0.69'});
      return decode({data:{quoteIdx,expiresAt,state:'reserved'}});
    }
    expect(path).toBe('/v1/user/merchant-checkout/release-ton-fees');
    expect(options?.body).toEqual(id);
    return decode({data:{quoteIdx,expiresAt,state:'released'}});
  });
  const i18n=await createAppI18n('user',appResources,'en');
  render(<I18nextProvider i18n={i18n}><NetworkPreview network="ton" row={row} userIdx="payer"/></I18nextProvider>);
  fireEvent.click(await screen.findByRole('button',{name:'Estimate TON payment'}));
  const reserve=await screen.findByRole('button',{name:'Reserve USD for both fees'});
  expect(reserve).toBeDisabled();
  fireEvent.click(screen.getByLabelText(/Authorize up to 1.53 USD/));
  expect(reserve).toBeDisabled();
  fireEvent.click(screen.getByLabelText(/Authorize up to 0.69 USD/));
  expect(reserve).toBeEnabled();
  fireEvent.click(reserve);
  fireEvent.click(await screen.findByRole('button',{name:'Release fee reserves'}));
  expect(await screen.findByText('Fee reservations released.')).toBeVisible();
  expect(request).toHaveBeenCalledTimes(3);
});

it('shows the TON test USDT order estimate with wallet-paid gas and rejects a different master', async () => {
  const row = {
    idx: 'order-usdt', amountUsd: '0.02', merchantName: 'Shop', title: 'Order', state: 'open' as const,
    expiresAt: Date.now() + 60000, methods: ['chain'], shareToken: 'f'.repeat(32),
    tonPreviewAvailable: true, tonUsdtPreviewAvailable: true,
  };
  let master = testJettonMaster;
  let changeRequested = false;
  let changeAvailable = false;
  const expiresAt = Date.now() + 20000;
  const quoteIdx = '2'.repeat(32);
  vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith('/reserve-ton-fees')) {
      expect(options?.body).toEqual({ shareToken: row.shareToken, quoteIdx, assetId: 'ton-testnet:usdt:' + testJettonMaster, failureBudgetUsd: '0.00', changeBudgetUsd: '0.00' });
      return decode({ data: { quoteIdx, expiresAt, state: 'reserved' } });
    }
    expect(path).toBe('/v1/user/merchant-checkout/preview-ton-usdt');
    expect(options?.body).toEqual({ shareToken: row.shareToken, walletAddress: 'payer1-test', ...(changeRequested && { includeChangeEstimate: true, includeFeeOffer: true }) });
    if (changeRequested && !changeAvailable) throw new Error('Change preview unavailable');
    return decode({ data: {
      orderIdx: row.idx, amountUsd: '0.02', walletAddress: 'payer1-test', master,
      principalUsdt: '0.020409', simulatedGasTon: '0.003557814', gasBudgetTon: '0.003557839',
      walletPaidTon: '0.000010823', platformReserveTon: '0', feeBudgetUsdt: '0.007238', totalUsdt: '0.027647',
      usdPerTon: '2', usdPerUsdt: '0.98', expiresAt,
      ...(changeRequested && { quoteIdx, changeBudgetUsd: '0.00', failureBudgetUsd: '0.00', changeNetworkTon: '0.002891381', changeNetworkUsd: '0.005782762', changeReserveTon: '0.000093763' }),
    } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><NetworkPreview network="ton" row={row} userIdx="payer"/></I18nextProvider>);
  fireEvent.change(screen.getByLabelText('Payment asset'), { target: { value: 'USDT' } });
  const button = await screen.findByRole('button', { name: 'Estimate TON test USDT' });
  fireEvent.click(button);
  expect(await screen.findByText('0.027647 USDT')).toBeVisible();
  expect(screen.getByText('0.000010823 TON')).toBeVisible();
  const change = screen.getByRole('button', { name: 'Review fee limits' });
  changeRequested = true;
  fireEvent.click(change);
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(screen.getByText('0.027647 USDT')).toBeVisible();
  changeAvailable = true;
  fireEvent.click(change);
  expect(await screen.findByText('0.002891381 TON · 0.005782762 USD')).toBeVisible();
  expect(screen.getByText('0.000093763 TON')).toBeVisible();
  expect(screen.getByText(/full 0.007238 USDT fee budget/)).toBeVisible();
  const reserve = screen.getByRole('button', { name: 'Reserve USD for both fees' });
  fireEvent.click(screen.getByLabelText(/ordinary final failure after non-delivery/));
  expect(reserve).toBeDisabled();
  fireEvent.click(screen.getByLabelText(/TON actually added to my token wallet/));
  fireEvent.click(reserve);
  expect(await screen.findByRole('button', { name: 'Release fee reserves' })).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Sign test USDT payment' })).toBeNull();
  changeRequested = false;
  master = nileDepositUSDTContract;
  fireEvent.click(button);
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(screen.queryByText('0.027647 USDT')).toBeNull();
});

it('signs the reserved USDT quote with the selected wallet and reloads the original checkout', async () => {
  const quote = { ...originalCheckout.quote, expiresAt: Date.now() + 30000 };
  const token = 'e'.repeat(32);
  const refresh = vi.fn();
  const proof = { userSignature: 'a'.repeat(128), orderSignature: 'b'.repeat(128) };
  vi.mocked(signMerchantTon).mockResolvedValue(proof);
  vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    const id = { shareToken: token, quoteIdx: quote.quoteIdx, assetId: 'ton-testnet:usdt:' + testJettonMaster };
    if (path.endsWith('/reserve-ton-fees')) {
      expect(options?.body).toEqual({ ...id, failureBudgetUsd: quote.failureBudgetUsd, changeBudgetUsd: quote.changeBudgetUsd });
      return decode({ data: { ...id, expiresAt: quote.expiresAt, state: 'reserved' } });
    }
    expect(path).toBe('/v1/user/merchant-checkout/authorize-ton');
    expect(options?.body).toEqual({ ...id, ...proof });
    return decode({ data: { ...id, expiresAt: quote.expiresAt, state: 'accepted' } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><TonFeeConsent quote={quote} token={token} userIdx="payer" walletId="payer1" refresh={refresh}/></I18nextProvider>);
  expect(screen.queryByRole('button', { name: 'Sign test USDT payment' })).toBeNull();
  fireEvent.click(screen.getByLabelText(/ordinary final failure after non-delivery/));
  fireEvent.click(screen.getByLabelText(/TON actually added to my token wallet/));
  fireEvent.click(screen.getByRole('button', { name: 'Reserve USD for both fees' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Sign test USDT payment' }));
  expect(await screen.findByText('TON payment accepted')).toBeVisible();
  expect(signMerchantTon).toHaveBeenCalledWith('payer', 'payer1', quote, expect.any(AbortSignal));
  expect(refresh).toHaveBeenCalledOnce();
});
