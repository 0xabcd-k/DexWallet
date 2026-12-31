import { CheckoutSplit } from '../../apps/user/src/view/merchant-checkout/split';
import { chooseWallet } from './choose-wallet';
import { fireEvent, render, screen } from '@testing-library/react';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import { expect, it, vi } from 'vitest';
import { ApiError } from '@dexwallet/api-client';
import { testJettonAsset, testJettonMaster } from '../../apps/user/src/app/native/chain-transfer/ton-deposit-asset';
import { nileDepositUSDTContract } from '../../apps/user/src/api/tron-assets';
import { appResources } from '../../apps/user/src/locales';
import * as api from '../../apps/user/src/api/account';
import combinedUsdt from '../../../backend/logic/chainreceipt/testdata/ton-combined-usdt-signing.json';
import combinedTon from '../../../backend/logic/chainreceipt/testdata/ton-combined-signing.json';
import CombinedTonReservation from '../../apps/user/src/view/merchant-checkout/combined-ton-reservation';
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
  await chooseWallet();
  const button = await screen.findByRole('button', { name: 'Estimate Nile TRX' });
  fireEvent.click(button);
  expect(await screen.findByText('0 TRX')).toBeVisible();
  expect(screen.getByText('0.267 TRX')).toBeVisible();
  expect(screen.getByText(/estimates only/i)).toBeVisible();
  await chooseWallet('payer2');
  expect(screen.queryByText('0 TRX')).toBeNull();
  fireEvent.click(button);
  expect(await screen.findByText('0.300334 TRX')).toBeVisible();
  expect(screen.getByRole('alert')).toHaveTextContent('Insufficient balance');
  expect(screen.getByRole('button', { name: 'Change wallet' })).toBeEnabled();
  expect(screen.queryByRole('button', { name: /confirm|sign|reserve|authorize/i })).toBeNull();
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
  await chooseWallet();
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
  await chooseWallet();
  const button = await screen.findByRole('button', { name: 'Estimate TON payment' });
  expect(screen.getByText('payer1-test')).toBeVisible();
  expect(screen.queryByText('payer2-test')).toBeNull();
  fireEvent.click(button);
  expect(await screen.findByText('0.011224184 TON')).toBeVisible();
  expect(screen.getByText('0.00122417 TON')).toBeVisible();
  expect(screen.getByText('0.00 USD')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Change wallet' })).toBeEnabled();
  expect(screen.queryByRole('button', { name: /confirm|sign|reserve|authorize/i })).toBeNull();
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
  await chooseWallet();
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
  await chooseWallet();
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

const splitOrder = {
  idx: 'nile-split', merchantName: 'Shop', title: 'Item', amountUsd: '3.01', state: 'open' as const, methods: ['combined'],
  shareToken: 'a'.repeat(32), combinedNileTrxPreviewAvailable: true, combinedNileUsdtPreviewAvailable: true,
};

async function renderNileSplit() {
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}>
    <CheckoutSplit total={splitOrder.amountUsd} available="3.00">
      <NetworkPreview network="combined-nile" row={{ ...splitOrder, expiresAt: Date.now() + 60000 }} userIdx="payer"/>
    </CheckoutSplit>
  </I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Adjust balance contribution' }));
  await chooseWallet();
  return screen.findByLabelText('Order amount paid from USD balance');
}

function splitEstimate() {
  return {
    amountUsd: '3.01', balanceUsd: '3.00', insufficientUsd: true,
    chain: {
      orderIdx: splitOrder.idx, amountUsd: '0.01', walletAddress: 'payer1', referenceBlock: 42, expiresAt: Date.now() + 25000,
      usdPerTrx: '0.3', estimatedBurnTrx: '0.267', burnWithoutBandwidthTrx: '0.267',
      principalTrx: '0.033334', estimatedTotalTrx: '0.300334', insufficientBalance: false,
    },
  };
}

it('estimates the shortfall only, keeps Nile USDT and TRX fees distinct, and never requests a reservation', async () => {
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    expect(options?.body).toEqual({ shareToken: splitOrder.shareToken, walletAddress: 'payer1', balanceUsd: '3' });
    if (path === '/v1/user/merchant-checkout/preview-combined-nile-trx') return decode({ data: splitEstimate() });
    expect(path).toBe('/v1/user/merchant-checkout/preview-combined-nile-usdt');
    return decode({ data: { ...splitEstimate(), insufficientUsd: false, chain: {
      orderIdx: splitOrder.idx, amountUsd: '0.01', walletAddress: 'payer1', referenceBlock: 43, expiresAt: Date.now() + 25000,
      contract: nileDepositUSDTContract, usdPerTrx: '0.30', usdPerUsdt: '0.98', principalUsdt: '0.010205',
      energyBurnTrx: '0.465', bandwidthBurnTrx: '0.345', estimatedBurnTrx: '0.81', energyLimitTrx: '15',
      burnWithoutBandwidthTrx: '0.345', insufficientTrx: true,
    } } });
  });
  const balance = await renderNileSplit();
  const estimate = await screen.findByRole('button', { name: 'Estimate Nile TRX' });
  for (const amount of ['0', '3.01', '0.001', '-1']) {
    fireEvent.change(balance, { target: { value: amount } });
    expect(estimate).toBeDisabled();
  }
  fireEvent.change(balance, { target: { value: '3' } });
  fireEvent.click(estimate);
  expect(await screen.findByText('0.033334 TRX')).toBeVisible();
  expect(screen.getByText('0.01 USD')).toBeVisible();
  expect(screen.getByText('3.00 USD')).toBeVisible();
  expect(screen.getByText('0.300334 TRX')).toBeVisible();
  expect(screen.getByRole('alert')).toHaveTextContent('Insufficient available USD');
  fireEvent.change(screen.getByLabelText('Payment asset'), { target: { value: 'USDT' } });
  expect(screen.queryByText('0.300334 TRX')).toBeNull();
  const tokenButton = screen.getByRole('button', { name: 'Estimate Nile test USDT' });
  fireEvent.click(tokenButton);
  expect(await screen.findByText('0.010205 USDT')).toBeVisible();
  expect(screen.getByText('0.81 TRX')).toBeVisible();
  expect(screen.getByRole('alert')).toHaveTextContent('Insufficient TRX');
  expect(screen.getByRole('button', { name: 'Change wallet' })).toBeEnabled();
  expect(screen.queryByRole('button', { name: /confirm|sign|reserve|authorize/i })).toBeNull();
  await chooseWallet('payer2');
  expect(screen.queryByText('0.010205 USDT')).toBeNull();
  expect(request).toHaveBeenCalledTimes(2);
});

it('discards old Nile fees on share edits and rejects a different USD split, rounded-down principal or inconsistent wallet total', async () => {
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (_, decode) => decode({ data: splitEstimate() }));
  const balance = await renderNileSplit();
  const button = await screen.findByRole('button', { name: 'Estimate Nile TRX' });
  fireEvent.change(balance, { target: { value: '3' } });
  fireEvent.click(button);
  expect(await screen.findByText('0.033334 TRX')).toBeVisible();
  fireEvent.change(balance, { target: { value: '2' } });
  expect(screen.queryByText('0.033334 TRX')).toBeNull();
  fireEvent.change(balance, { target: { value: '3' } });
  for (const changed of [{ amountUsd: '3.01' }, { principalTrx: '0.033333', estimatedTotalTrx: '0.300333' },
    { estimatedTotalTrx: '0.033334' }, { expiresAt: Date.now() - 1 }, { walletAddress: 'payer2' }]) {
    const q = splitEstimate();
    request.mockResolvedValueOnce({ ...q, chain: { ...q.chain, ...changed } });
    fireEvent.click(button);
    expect(await screen.findByRole('alert')).toBeVisible();
    expect(screen.queryByText('0.01 USD')).toBeNull();
  }
});

const tonSplitOrder = {
  idx: 'ton-split', merchantName: 'Shop', title: 'Item', amountUsd: '12.51', state: 'open' as const, methods: ['combined'],
  shareToken: 'e'.repeat(32), combinedTonPreviewAvailable: true, tonUsdtPreviewAvailable: true,
};

async function renderTonSplit() {
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}>
    <CheckoutSplit total={tonSplitOrder.amountUsd} available="12.50">
      <NetworkPreview network="combined-ton" row={{ ...tonSplitOrder, expiresAt: Date.now() + 60000 }} userIdx="payer"/>
    </CheckoutSplit>
  </I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Adjust balance contribution' }));
  await chooseWallet();
  return screen.findByRole('button', { name: 'Estimate TON payment' });
}

function tonSplitEstimate() {
  return {
    orderIdx: tonSplitOrder.idx, walletAddress: 'payer1-test', amountUsd: '12.51', balanceUsd: '12.50', chainUsd: '0.01',
    usdPerTon: '1200', principalTon: '0.000008334', simulatedGasTon: '0.001247514', gasBudgetTon: '0.001247528',
    totalTon: '0.001255862', changeBudgetTon: '0.000576059', failureBudgetUsd: '1.49', changeBudgetUsd: '0.69',
    requiredUsd: '14.68', insufficientUsd: true, expiresAt: Date.now() + 20000,
  };
}

it('previews only the TON shortfall from W5 and includes both independently rounded fee limits in available USD', async () => {
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    expect(path).toBe('/v1/user/merchant-checkout/preview-combined-ton');
    expect(options?.body).toEqual({ shareToken: tonSplitOrder.shareToken, walletAddress: 'payer1-test', balanceUsd: '12.5' });
    return decode({ data: tonSplitEstimate() });
  });
  const button = await renderTonSplit();
  const balance = screen.getByLabelText('Order amount paid from USD balance');
  expect(button).toBeEnabled();
  expect(screen.getByText('payer1-test')).toBeVisible();
  expect(screen.queryByText('payer2-test')).toBeNull();
  fireEvent.change(balance, { target: { value: '12.5' } });
  fireEvent.click(button);
  expect(await screen.findByText('0.000008334 TON')).toBeVisible();
  for (const text of ['0.01 USD', '12.50 USD', '1.49 USD', '0.000576059 TON · 0.69 USD', '14.68 USD', '0.001255862 TON']) {
    expect(screen.getByText(text)).toBeVisible();
  }
  expect(screen.getByRole('alert')).toHaveTextContent('Insufficient available USD');
  expect(screen.getByRole('button', { name: 'Change wallet' })).toBeEnabled();
  expect(screen.queryByRole('button', { name: /confirm|sign|reserve|authorize/i })).toBeNull();
  expect(screen.queryByRole('checkbox')).toBeNull();
  fireEvent.change(balance, { target: { value: '12.51' } });
  expect(button).toBeDisabled();
  expect(screen.queryByText('14.68 USD')).toBeNull();
  fireEvent.change(balance, { target: { value: '3' } });
  request.mockRejectedValueOnce(new ApiError('business', 422, 'INSUFFICIENT_BALANCE'));
  fireEvent.click(button);
  expect(await screen.findByRole('alert')).toHaveTextContent('insufficient TON');
  expect(request).toHaveBeenCalledTimes(2);
});

it('rejects mismatched or executable TON splits, including a one-nanoton underpayment and pooled fee rounding', async () => {
  const request = vi.spyOn(api, 'userRequest');
  const button = await renderTonSplit();
  const balance = screen.getByLabelText('Order amount paid from USD balance');
  fireEvent.change(balance, { target: { value: '12.50' } });
  for (const changed of [
    { chainUsd: '0.02' }, { walletAddress: 'payer2-test' }, { orderIdx: 'other' }, { expiresAt: Date.now() - 1 },
    { principalTon: '0.000008333', totalTon: '0.001255861' }, { totalTon: '0.001247528' },
    { failureBudgetUsd: '1.50', requiredUsd: '14.69' }, { requiredUsd: '12.50' }, { quoteIdx: 'bad-offer' },
  ]) {
    request.mockResolvedValueOnce({ ...tonSplitEstimate(), ...changed, insufficientUsd: false });
    fireEvent.click(button);
    expect(await screen.findByRole('alert')).toBeVisible();
    expect(screen.queryByText('0.01 USD')).toBeNull();
    expect(screen.queryByRole('checkbox')).toBeNull();
  }
});

it.each(['TON', 'USDT'])('requires the split and both fee grants, then restores the same W5 %s payment before signing', async asset => {
  const jetton = asset === 'USDT';
  const scope = jetton ? { assetId: testJettonAsset } : {};
  const i18n = await createAppI18n('user', appResources, 'en');
  const quote = { ...(jetton ? combinedUsdt : combinedTon).quote, walletAddress: 'payer1-test', expiresAt: Date.now() + 30000 };
  const row = { ...tonSplitOrder, idx: quote.orderIdx, amountUsd: quote.amountUsd, combinedTonPaymentAvailable: !jetton, combinedTonPreviewAvailable: !jetton,
    combinedTonUsdtPreviewAvailable: jetton, combinedTonUsdtPaymentAvailable: jetton, expiresAt: Date.now() + 60000 };
  const id = { shareToken: row.shareToken, quoteIdx: quote.quoteIdx };
  const proof = { userSignature: 'a'.repeat(128), orderSignature: 'b'.repeat(128) };
  const refresh = vi.fn();
  vi.mocked(signMerchantTon).mockClear().mockResolvedValue(proof);
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith(jetton ? '/offer-combined-ton-usdt' : '/offer-combined-ton')) {
      expect(options?.body).toEqual({ shareToken: row.shareToken, walletAddress: quote.walletAddress, balanceUsd: '3' });
      return decode({ data: quote });
    }
    if (path.endsWith('/reserve-ton-fees')) {
      expect(options?.body).toEqual({ ...id, ...scope, balanceUsd: '3.00', failureBudgetUsd: quote.failureBudgetUsd, changeBudgetUsd: quote.changeBudgetUsd });
      return decode({ data: { ...id, expiresAt: quote.expiresAt, state: 'reserved' } });
    }
    if (path.endsWith(jetton ? '/prepare-combined-ton-usdt-signing' : '/prepare-combined-ton-signing')) {
      expect(options?.body).toEqual(id);
      return decode({ data: quote });
    }
    expect(path).toBe('/v1/user/merchant-checkout/authorize-ton');
    expect(options?.body).toEqual({ ...id, ...scope, ...proof });
    return decode({ data: { ...id, expiresAt: quote.expiresAt, state: 'accepted' } });
  });
  const first = render(<I18nextProvider i18n={i18n}>
    <CheckoutSplit total={tonSplitOrder.amountUsd} available="12.50">
      <NetworkPreview network="combined-ton" row={row} userIdx="payer" refresh={refresh}/>
    </CheckoutSplit>
  </I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Adjust balance contribution' }));
  await chooseWallet();
  const estimate = await screen.findByRole('button', { name: jetton ? 'Estimate TON test USDT' : 'Estimate TON payment' });
  fireEvent.change(screen.getByLabelText('Order amount paid from USD balance'), { target: { value: '3' } });
  fireEvent.click(estimate);
  const reserve = await screen.findByRole('button', { name: jetton ? /Reserve 7.02 USD/ : /Reserve 5.28 USD/ });
  const [failure, change] = screen.getAllByRole('checkbox');
  fireEvent.click(failure!);
  expect(reserve).toBeDisabled();
  fireEvent.click(change!);
  fireEvent.click(reserve);
  expect(await screen.findByRole('button', { name: /Release principal/ })).toBeVisible();
  expect(signMerchantTon).not.toHaveBeenCalled();
  expect(refresh).toHaveBeenCalledOnce();
  first.unmount();
  render(<I18nextProvider i18n={i18n}><CombinedTonReservation row={{ ...row, state: 'processing', combinedTonBalanceUsd: quote.balanceUsd,
    ...(jetton ? { combinedTonUsdtReservedQuoteIdx: quote.quoteIdx } : { combinedTonReservedQuoteIdx: quote.quoteIdx }) }} userIdx="payer" refresh={refresh}/></I18nextProvider>);
  fireEvent.click(await screen.findByRole('button', { name: jetton ? 'Sign test USDT payment' : 'Sign TON payment' }));
  expect(await screen.findByText('TON payment accepted')).toBeVisible();
  expect(signMerchantTon).toHaveBeenCalledWith('payer', 'payer1', quote, expect.any(AbortSignal));
  expect(request).toHaveBeenCalledTimes(4);
  expect(refresh).toHaveBeenCalledTimes(2);
});

// The two exchange rates intentionally differ so rounding and wallet-paid TON remain visible.
function tonUsdtSplitEstimate() {
  return {
    orderIdx: tonSplitOrder.idx, walletAddress: 'payer1-test', master: testJettonMaster, amountUsd: '12.51',
    balanceUsd: '3.00', chainUsd: '9.51', usdPerUsdt: '610', usdPerTon: '625',
    principalUsdt: '0.015591', simulatedGasTon: '0.003568088', gasBudgetTon: '0.003568113',
    walletPaidTon: '0.000021185', platformReserveTon: '0.000000002', feeBudgetUsdt: '0.003634', totalUsdt: '0.019225',
    changeNetworkTon: '0.002901527', changeNetworkUsd: '1.813454375', changeReserveTon: '0',
    failureBudgetUsd: '2.21', changeBudgetUsd: '1.81', requiredUsd: '7.02', insufficientUsd: false, expiresAt: Date.now() + 20000,
  };
}

async function renderTonUsdtSplit(native: boolean) {
  const row = { ...tonSplitOrder, combinedTonPreviewAvailable: native, combinedTonPaymentAvailable: native,
    combinedTonUsdtPreviewAvailable: true, expiresAt: Date.now() + 60000 };
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}>
    <CheckoutSplit total={tonSplitOrder.amountUsd} available="12.50">
      <NetworkPreview network="combined-ton" row={row} userIdx="payer"/>
    </CheckoutSplit>
  </I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Adjust balance contribution' }));
  await chooseWallet();
  if (native) fireEvent.change(screen.getByLabelText('Payment asset'), { target: { value: 'USDT' } });
  const button = await screen.findByRole('button', { name: 'Estimate TON test USDT' });
  fireEvent.change(screen.getByLabelText('Order amount paid from USD balance'), { target: { value: '3' } });
  return button;
}

it('estimates the USDT shortfall without enabling native TON signing or charging wallet-paid TON twice', async () => {
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    expect(path).toBe('/v1/user/merchant-checkout/preview-combined-ton-usdt');
    expect(options?.body).toEqual({ shareToken: tonSplitOrder.shareToken, walletAddress: 'payer1-test', balanceUsd: '3' });
    return decode({ data: tonUsdtSplitEstimate() });
  });
  const button = await renderTonUsdtSplit(true);
  expect(screen.getByRole('status')).toHaveTextContent('Estimate only');
  fireEvent.click(button);
  expect(await screen.findByText('0.019225 USDT')).toBeVisible();
  for (const value of ['9.51 USD', '0.015591 USDT', '0.003634 USDT', '0.000021185 TON', '0.000000002 TON', '2.21 USD', '1.81 USD', '7.02 USD']) {
    expect(screen.getByText(value)).toBeVisible();
  }
  expect(screen.getByRole('button', { name: 'Change wallet' })).toBeEnabled();
  expect(screen.queryByRole('button', { name: /confirm|sign|reserve|authorize/i })).toBeNull();
  expect(screen.queryByRole('checkbox')).toBeNull();
  request.mockResolvedValueOnce({ ...tonUsdtSplitEstimate(), changeReserveTon: '0.000012', changeBudgetUsd: '1.82', requiredUsd: '7.03' });
  fireEvent.click(button);
  expect(await screen.findByText('0.000012 TON')).toBeVisible();
  expect(screen.getByText('7.03 USD')).toBeVisible();
  fireEvent.change(screen.getByLabelText('Payment asset'), { target: { value: 'TON' } });
  expect(screen.queryByText('7.03 USD')).toBeNull();
  expect(screen.getByRole('button', { name: 'Estimate TON payment' })).toBeVisible();
  expect(request).toHaveBeenCalledTimes(2);
});

it('keeps a one-cent USDT shortfall visible with insufficient USD and distinguishes a short token balance', async () => {
  const request = vi.spyOn(api, 'userRequest').mockResolvedValueOnce({ ...tonUsdtSplitEstimate(), balanceUsd: '12.50',
    chainUsd: '0.01', principalUsdt: '0.000017', totalUsdt: '0.003651', requiredUsd: '16.52', insufficientUsd: true });
  const button = await renderTonUsdtSplit(false);
  expect(screen.queryByLabelText('Payment asset')).toBeNull();
  fireEvent.change(screen.getByLabelText('Order amount paid from USD balance'), { target: { value: '12.50' } });
  fireEvent.click(button);
  expect(await screen.findByText('0.000017 USDT')).toBeVisible();
  expect(screen.getByText('16.52 USD')).toBeVisible();
  expect(screen.getByRole('alert')).toHaveTextContent('Insufficient available USD');
  request.mockRejectedValueOnce(new ApiError('business', 422, 'INSUFFICIENT_BALANCE'));
  fireEvent.click(button);
  expect(await screen.findByText(/Insufficient project test USDT/)).toBeVisible();
  expect(screen.queryByText('16.52 USD')).toBeNull();
});

it('rejects other Jettons, substituted amounts, pooled USD limits and executable responses for the read-only split', async () => {
  const request = vi.spyOn(api, 'userRequest');
  const button = await renderTonUsdtSplit(false);
  for (const changed of [
    { master: '0:' + '0'.repeat(64) }, { walletAddress: 'payer2-test' }, { chainUsd: '12.51' },
    { principalUsdt: '0.01559', totalUsdt: '0.019224' }, { walletPaidTon: '0' }, { totalUsdt: '0.019226' },
    { changeReserveTon: '0.000012' }, { changeNetworkUsd: '1.81' }, { requiredUsd: '7.03' },
    { quoteIdx: 'a'.repeat(32) }, { tonAuthorizationHash: 'b'.repeat(64) },
  ]) {
    request.mockResolvedValueOnce({ ...tonUsdtSplitEstimate(), ...changed });
    fireEvent.click(button);
    expect(await screen.findByRole('alert')).toBeVisible();
    expect(screen.queryByText('9.51 USD')).toBeNull();
    expect(screen.queryByRole('checkbox')).toBeNull();
  }
});
