import { CheckoutSplit } from '../../apps/user/src/view/merchant-checkout/split';
import { chooseWallet } from './choose-wallet';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import { expect, it, vi } from 'vitest';
import ethSample from '../../../scripts/payment_probe/testdata/base-merchant-eth.json';
import fixture from '../../../scripts/payment_probe/testdata/base-merchant-usdc.json';
import { appResources } from '../../apps/user/src/locales';
import * as api from '../../apps/user/src/api/account';
import { baseDepositETH, baseDepositUSDC } from '../../apps/user/src/app/native/chain-transfer/base-deposit-asset';
import * as signing from '../../apps/user/src/app/native/chain-transfer/base-deposit';
import BaseCheckout from '../../apps/user/src/view/merchant-checkout/base';

vi.mock('../../apps/user/src/app/native/local-wallet/repository', () => ({
  listWalletRecords: async () => [{ walletId: 'local', name: 'Base test wallet', available: true, state: 'ready',
    accounts: [{ network: 'base', address: fixture.authorizer }] },
    { walletId: 'second', name: 'Other wallet', available: true, state: 'ready',
      accounts: [{ network: 'base', address: '0x' + '1'.repeat(40) }] }],
}));

const changeGas = {
  basePaymentCapUsd: '0.00', baseChangeCapUsd: '0.02',
  changeGasEstimateEth: '0.000005', changeGasBudgetEth: '0.00001',
  changeGasEstimateUsd: '0.01', changeGasBudgetUsd: '0.02',
};
const q = {
  orderIdx: fixture.orderIdx, quoteIdx: fixture.quoteIdx, walletAddress: fixture.authorizer, recipient: fixture.payee,
  amountUsd: fixture.orderUsd, usdPerEth: fixture.usdPerEth, usdPerUsdc: fixture.usdPerUsdc,
  ...changeGas,
  principalUsdc: '0.010205', feeCapUsdc: '0.002328', totalUsdc: '0.012533', feeCapEth: '0.000001140662324822',
  validBefore: fixture.validBefore, expiresAt: (fixture.validBefore - 1) * 1000, digest: fixture.digest,
};
const ethQuote = { orderIdx: ethSample.orderIdx, quoteIdx: ethSample.quoteIdx, walletAddress: ethSample.authorizer,
    recipient: ethSample.payee, amountUsd: ethSample.orderUsd, usdPerEth: ethSample.usdPerEth, principalEth: '0.000005',
    ...changeGas,
    feeCapEth: '0.000003235401632019', totalEth: '0.000008235401632019', validBefore: ethSample.expiry,
    quotedAt: ethSample.start * 1000, expiresAt: (ethSample.start + 30) * 1000, digest: ethSample.digest };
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
it.each([
  { symbol: 'USDC', quote: q, total: '0.012533 USDC', cap: '0.002328 USDC (0.000001140662324822 ETH)' },
  { symbol: 'ETH', quote: ethQuote, total: '0.000008235401632019 ETH', cap: '0.000003235401632019 ETH' },
])('quotes and confirms $symbol from the asset selector', async ({ symbol, quote, total, cap }) => {
  vi.spyOn(Date, 'now').mockReturnValue(quote.expiresAt - 30000);
  const shareToken = '1'.repeat(32);
  const row = { idx: quote.orderIdx, amountUsd: quote.amountUsd, merchantName: 'Shop', title: 'Book',
    state: 'open' as const, expiresAt: quote.expiresAt, methods: ['chain'], baseUsdcAvailable: true, baseEthAvailable: true, shareToken };
  const sign = vi.spyOn(signing, 'signMerchantBase').mockResolvedValue('test-signature');
  vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith('/quote-base-' + symbol.toLowerCase())) {
      expect(options?.body).toEqual({ shareToken, walletAddress: quote.walletAddress, supportsBaseGasReserve: true });
      return decode({ data: quote });
    }
    expect(path).toBe('/v1/user/merchant-checkout/authorize-base-' + symbol.toLowerCase());
    expect(options?.body).toEqual({ shareToken, quoteIdx: quote.quoteIdx, userSignature: 'test-signature', basePaymentCapUsd: '0.00', baseChangeCapUsd: '0.02' });
    return decode({ data: { ...row, state: 'processing' } });
  });
  const refresh = vi.fn(), i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><BaseCheckout row={row} userIdx="payer" refresh={refresh}/></I18nextProvider>);
  fireEvent.change(screen.getByLabelText('Payment asset'), { target: { value: symbol } });
  await chooseWallet();
  fireEvent.click(await screen.findByRole('button', { name: 'Get Base Sepolia ' + symbol + ' quote' }));
  expect(await screen.findByText(total)).toBeVisible();
  expect(screen.getByText(cap)).toBeVisible();
  expect(screen.getByText(new RegExp('Change goes back in ' + symbol))).toBeVisible();
  expect(sign).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: /confirm payment/i }));
  await waitFor(() => expect(refresh).toHaveBeenCalledOnce());
  vi.mocked(Date.now).mockRestore();
});

it('binds the ETH value, order, recipient and lifetime to the native merchant signature', () => {
  const quote = ethQuote;
  const clock = vi.spyOn(Date, 'now').mockReturnValue(quote.quotedAt + 1000);
  try {
    const check = (q: typeof quote) => signing.merchantBaseDigest(q, quote.orderIdx, quote.amountUsd, quote.walletAddress);
    expect(check(quote)).toHaveLength(32);
    for (const change of [{ feeCapEth: '0.000003235401632018' }, { totalEth: '0.000008235401632020' },
      { usdPerEth: '1999' }, { recipient: quote.walletAddress }, { quotedAt: quote.quotedAt + 1000 }, { digest: fixture.digest }]) {
      expect(() => check({ ...quote, ...change })).toThrow();
    }
  } finally { clock.mockRestore(); }
});

it('shows the pricing without requesting a signature when failure costs have no funding source', async () => {
  const expiresAt = Date.now() + 30000;
  const row = { idx: q.orderIdx, amountUsd: q.amountUsd, merchantName: 'Shop', title: 'Book', state: 'open' as const, expiresAt,
    methods: ['chain'], baseUsdcAvailable: true, shareToken: '1'.repeat(32) };
  const sign = vi.spyOn(signing, 'signMerchantBase');
  vi.spyOn(api, 'userRequest').mockImplementation(async (_url, decode) => decode({data: {...q, expiresAt, quoteIdx: '', digest: '', feeFundingPending: true}}));
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><BaseCheckout row={row} userIdx="payer" refresh={vi.fn()}/></I18nextProvider>);
  await chooseWallet();
  fireEvent.click(await screen.findByRole('button', {name: 'Get Base Sepolia USDC quote'}));
  expect(await screen.findByText(/Available USD cannot cover both fee reserves/)).toBeVisible();
  expect(screen.getByText('0.012533 USDC')).toBeVisible();
  expect(screen.queryByRole('button', {name: 'Confirm payment'})).toBeNull();
  expect(sign).not.toHaveBeenCalled();
  vi.restoreAllMocks();
});

it('rejects changed dollar authorizations or inconsistent ETH conversions before signing', () => {
  expect(() => signing.checkMerchantBaseGas(q)).not.toThrow();
  for (const change of [
    { basePaymentCapUsd: '0.01' }, { baseChangeCapUsd: '0.03' }, { changeGasBudgetUsd: '0.03' },
    { changeGasEstimateUsd: '0.02' }, { changeGasBudgetEth: '' }, { changeGasEstimateEth: '0.00002' },
  ]) expect(() => signing.checkMerchantBaseGas({ ...q, ...change })).toThrow();
});

const splitRow = {
  idx: q.orderIdx, amountUsd: '10.00', merchantName: 'Shop', title: 'Book', state: 'open' as const,
  methods: ['combined'], combinedBaseEthPreviewAvailable: true, shareToken: '2'.repeat(32), expiresAt: Date.now() + 120_000,
};
const split = {
  orderIdx: splitRow.idx, walletAddress: q.walletAddress, amountUsd: '10.00', balanceUsd: '3.00', chainUsd: '7.00',
  usdPerEth: '2000', principalEth: '0.0035', feeCapEth: '0.000078334600000002', totalEth: '0.003578334600000002',
  changeGasEstimateEth: '0.0000042', changeGasBudgetEth: '0.00000924', changeGasEstimateUsd: '0.0084',
  changeGasBudgetUsd: '0.01848', basePaymentCapUsd: '0.15', baseChangeCapUsd: '0.01', requiredUsd: '3.16',
  insufficientUsd: true, insufficientEth: false, expiresAt: splitRow.expiresAt - 1000,
};
it('checks the split, wei, two separate USD limits and order deadline before displaying an ETH estimate', () => {
  const check = (value: typeof split) => signing.checkCombinedBase(value, splitRow, 300n, q.walletAddress, 'ETH');
  expect(() => check(split)).not.toThrow();
  for (const change of [
    { balanceUsd: '2.99' }, { chainUsd: '7.01' }, { requiredUsd: '3.17' }, { baseChangeCapUsd: '0.02' },
    { orderIdx: '0'.repeat(17) }, { walletAddress: q.recipient }, { expiresAt: splitRow.expiresAt + 1 },
    { totalEth: '0.003578334600000001' }, { principalEth: '0.0034', totalEth: '0.003478334600000002' },
  ]) expect(() => check({ ...split, ...change })).toThrow();
});

const baseTokenSplit = {
  orderIdx: splitRow.idx, walletAddress: q.walletAddress, amountUsd: '10.00', balanceUsd: '3.00', chainUsd: '7.00',
  usdPerEth: '2000', usdPerUsdc: '0.98', principalUsdc: '7.142858', feeCapUsdc: '0.051357', totalUsdc: '7.194215',
  feeCapEth: '0.000025164600000002', changeGasEstimateEth: '0.000011300000000002', changeGasBudgetEth: '0.000024860000000002',
  changeGasEstimateUsd: '0.022600000000004', changeGasBudgetUsd: '0.049720000000004',
  basePaymentCapUsd: '0.05', baseChangeCapUsd: '0.04', requiredUsd: '3.09',
  quoteIdx: q.quoteIdx, insufficientUsd: false, insufficientUsdc: false, expiresAt: splitRow.expiresAt - 1000,
};
it('checks Base USDC against both rates and rejects a signable or wrong-asset split preview', () => {
  const check = (value: signing.CombinedBaseQuote) => signing.checkCombinedBase(value, splitRow, 300n, q.walletAddress, 'USDC');
  expect(() => check(baseTokenSplit)).not.toThrow();
  expect(() => check(split)).toThrow();
  for (const change of [
    { usdPerUsdc: '1' }, { usdPerEth: '2010' }, { feeCapUsdc: '0.051356', totalUsdc: '7.194214' },
    { principalUsdc: '7.142857', totalUsdc: '7.194214' }, { totalUsdc: '7.194214' }, { requiredUsd: '3.10' },
    { walletAddress: q.recipient }, { quoteIdx: 'bad' }, { insufficientUsd: true }, { insufficientUsdc: true }, { digest: q.digest }, { expiresAt: Date.now() - 1 },
  ]) expect(() => check({ ...baseTokenSplit, ...change })).toThrow();
});

it('previews Base USDC without reserving or signing, and clears the estimate on wallet change', async () => {
  const sign = vi.spyOn(signing, 'signMerchantBase');
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    expect(path).toBe('/v1/user/merchant-checkout/offer-combined-base-usdc');
    expect(options?.body).toEqual({ shareToken: splitRow.shareToken, walletAddress: q.walletAddress, balanceUsd: '3' });
    const short = request.mock.calls.length > 1;
    return decode({ data: short ? { ...baseTokenSplit, quoteIdx: undefined, insufficientUsd: true, insufficientUsdc: true } : baseTokenSplit });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}>
    <CheckoutSplit total={splitRow.amountUsd} available="9.99">
      <BaseCheckout combined="USDC" row={{ ...splitRow, combinedBaseUsdcPreviewAvailable: true }}
        userIdx="payer" refresh={vi.fn()}/>
    </CheckoutSplit>
  </I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Adjust balance contribution' }));
  await chooseWallet();
  const input = await screen.findByRole('textbox', { name: 'Order amount paid from USD balance' });
  const button = screen.getByRole('button', { name: 'Preview USD balance + Base Sepolia USDC' });
  fireEvent.change(input, { target: { value: '3' } });
  fireEvent.click(button);
  expect(await screen.findByText('7.194215 USDC')).toBeVisible();
  expect(screen.getByText('7.00 USD · 7.142858 USDC')).toBeVisible();
  expect(screen.getByText('0.051357 USDC (0.000025164600000002 ETH)')).toBeVisible();
  expect(screen.getByText('0.98 USD')).toBeVisible();
  expect(screen.getByText('3.09 USD')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Confirm USD reservation' })).toBeEnabled();
  fireEvent.click(button);
  expect(await screen.findByText(/insufficient USDC/)).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Confirm USD reservation' })).toBeNull();
  expect(screen.getByText(/Insufficient available USD/)).toBeVisible();
  await chooseWallet('second');
  expect(screen.queryByText('7.194215 USDC')).toBeNull();
  expect(request).toHaveBeenCalledTimes(2);
  expect(sign).not.toHaveBeenCalled();
  vi.restoreAllMocks();
});

it('previews only the ETH remainder and clears the result after changing the split or wallet', async () => {
  const sign = vi.spyOn(signing, 'signMerchantBase');
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    expect(path).toBe('/v1/user/merchant-checkout/offer-combined-base-eth');
    const second = request.mock.calls.length === 2;
    const balanceUsd = second ? '2.99' : '3';
    expect(options?.body).toEqual({ shareToken: splitRow.shareToken, walletAddress: q.walletAddress, balanceUsd });
    return decode({ data: second ? { ...split, balanceUsd, chainUsd: '7.01', principalEth: '0.003505',
      totalEth: '0.003583334600000002', requiredUsd: '3.15', insufficientUsd: false, insufficientEth: true } : split });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}>
    <CheckoutSplit total={splitRow.amountUsd} available="9.99">
      <BaseCheckout combined="ETH" row={splitRow} userIdx="payer" refresh={vi.fn()}/>
    </CheckoutSplit>
  </I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Adjust balance contribution' }));
  await chooseWallet();
  const input = await screen.findByRole('textbox', { name: 'Order amount paid from USD balance' });
  const preview = screen.getByRole('button', { name: 'Preview USD balance + Base Sepolia ETH' });
  fireEvent.change(input, { target: { value: '10.00' } });
  expect(preview).toBeDisabled();
  fireEvent.change(input, { target: { value: '3' } });
  fireEvent.click(preview);
  expect(await screen.findByText('3.16 USD')).toBeVisible();
  expect(screen.getByText('7.00 USD · 0.0035 ETH')).toBeVisible();
  expect(screen.getByText('0.003578334600000002 ETH')).toBeVisible();
  expect(screen.getByText(/Insufficient available USD/)).toBeVisible();
  fireEvent.change(input, { target: { value: '2.99' } });
  expect(screen.queryByText('3.16 USD')).toBeNull();
  fireEvent.click(preview);
  expect(await screen.findByText('3.15 USD')).toBeVisible();
  expect(screen.getByText(/insufficient ETH/)).toBeVisible();
  expect(screen.queryByRole('button', { name: /confirm payment/i })).toBeNull();
  await chooseWallet('second');
  expect(screen.queryByText('3.15 USD')).toBeNull();
  expect(request).toHaveBeenCalledTimes(2);
  expect(sign).not.toHaveBeenCalled();
  vi.restoreAllMocks();
});

const reserved = {
  ...splitRow, baseAssetId: baseDepositETH, state: 'processing' as const, combinedBaseEthQuoteIdx: q.quoteIdx, combinedBaseEthState: 'reserved_unsigned',
  combinedBaseEthBalanceUsd: split.balanceUsd, combinedBaseEthWallet: split.walletAddress, combinedBaseEthTotal: split.totalEth,
  combinedBaseEthExpiresAt: split.expiresAt, basePaymentCapUsd: split.basePaymentCapUsd, baseChangeCapUsd: split.baseChangeCapUsd,
};

it('requires explicit consent to hold the USD share and both fee budgets without signing', async () => {
  const sign = vi.spyOn(signing, 'signMerchantBase');
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith('/offer-combined-base-eth')) return decode({ data: { ...split, quoteIdx: q.quoteIdx, insufficientUsd: false } });
    expect(path).toBe('/v1/user/merchant-checkout/reserve-combined-base-eth');
    expect(options?.body).toEqual({ shareToken: splitRow.shareToken, quoteIdx: q.quoteIdx, balanceUsd: '3.00',
      basePaymentCapUsd: '0.15', baseChangeCapUsd: '0.01' });
    return decode({ data: reserved });
  });
  const refresh = vi.fn(), i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}>
    <CheckoutSplit total={splitRow.amountUsd} available="9.99">
      <BaseCheckout combined="ETH" row={splitRow} userIdx="payer" refresh={refresh}/>
    </CheckoutSplit>
  </I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Adjust balance contribution' }));
  await chooseWallet();
  fireEvent.change(await screen.findByRole('textbox'), { target: { value: '3' } });
  fireEvent.click(screen.getByRole('button', { name: /Preview USD balance/ }));
  expect(await screen.findByText(/Reserve 3.16 USD in total/)).toBeVisible();
  expect(request).toHaveBeenCalledOnce();
  fireEvent.click(screen.getByRole('button', { name: 'Confirm USD reservation' }));
  await waitFor(() => expect(refresh).toHaveBeenCalledOnce());
  expect(sign).not.toHaveBeenCalled();
  vi.restoreAllMocks();
});

it.each(['authorize', 'cancel', 'changed budget', 'lost reply'])('recovers the original Base ETH reservation for %s', async action => {
  const { CombinedBaseReceipt } = await import('../../apps/user/src/view/merchant-checkout/combined-base');
  const prepared = {
    ...ethQuote, ...split, amountUsd: split.chainUsd, baseChangeCapUsd: action === 'changed budget' ? '0.02' : '0.01',
    walletAddress: split.walletAddress, quoteIdx: q.quoteIdx, orderIdx: splitRow.idx,
  };
  const attempt = { quoteIdx: q.quoteIdx, shareToken: splitRow.shareToken };
  const sign = vi.spyOn(signing, 'signMerchantBase').mockResolvedValue('test-signature');
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith('/prepare-combined-base-eth-signing')) {
      expect(options?.body).toEqual(attempt);
      return decode({ data: prepared });
    }
    if (action === 'cancel') {
      expect(path).toBe('/v1/user/merchant-checkout/release-combined-base-eth');
      expect(options?.body).toEqual(attempt);
      return decode({ data: splitRow });
    }
    expect(path).toBe('/v1/user/merchant-checkout/authorize-combined-base-eth');
    expect(options?.body).toEqual({ ...attempt, userSignature: 'test-signature', basePaymentCapUsd: '0.15', baseChangeCapUsd: '0.01' });
    if (action === 'lost reply') throw new Error('network');
    return decode({ data: { ...reserved, combinedBaseEthState: 'accepted' } });
  });
  const refresh = vi.fn(), i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><CombinedBaseReceipt row={reserved} userIdx="payer" refresh={refresh}/></I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: action === 'cancel' ? 'Cancel reservation' : /Sign ETH payment/ }));
  if (action === 'changed budget') {
    await screen.findByRole('alert');
    expect(request).toHaveBeenCalledOnce();
    expect(sign).not.toHaveBeenCalled();
  } else if (action === 'lost reply') {
    await screen.findByRole('alert');
    expect(screen.queryByRole('button', { name: /Sign ETH payment|Cancel reservation/ })).toBeNull();
    expect(sign).toHaveBeenCalledOnce();
  } else {
    await waitFor(() => expect(refresh).toHaveBeenCalledOnce());
    if (action === 'cancel') expect(sign).not.toHaveBeenCalled();
    else expect(sign).toHaveBeenCalledWith('payer', 'local', prepared, splitRow.idx, '7.00', split.walletAddress, expect.any(AbortSignal));
  }
  vi.restoreAllMocks();
});

const reservedToken = {
  ...splitRow, state: 'processing' as const, baseAssetId: baseDepositUSDC, combinedBaseUsdcQuoteIdx: q.quoteIdx,
  combinedBaseUsdcState: 'reserved_unsigned', combinedBaseUsdcWallet: q.walletAddress,
  combinedBaseUsdcBalanceUsd: baseTokenSplit.balanceUsd, combinedBaseUsdcTotal: baseTokenSplit.totalUsdc,
  combinedBaseUsdcExpiresAt: baseTokenSplit.expiresAt, basePaymentCapUsd: '0.05', baseChangeCapUsd: '0.04',
};
it('reserves the USD share and two independent fee limits before requesting a USDC signature', async () => {
  const sign = vi.spyOn(signing, 'signMerchantBase');
  vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith('/offer-combined-base-usdc')) return decode({ data: baseTokenSplit });
    expect(path).toBe('/v1/user/merchant-checkout/reserve-combined-base-usdc');
    expect(options?.body).toEqual({ shareToken: splitRow.shareToken, quoteIdx: q.quoteIdx, balanceUsd: '3.00',
      basePaymentCapUsd: '0.05', baseChangeCapUsd: '0.04' });
    return decode({ data: reservedToken });
  });
  const refresh = vi.fn(), i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}>
    <CheckoutSplit total={splitRow.amountUsd} available="9.99">
      <BaseCheckout combined="USDC" row={splitRow} userIdx="payer" refresh={refresh}/>
    </CheckoutSplit>
  </I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Adjust balance contribution' }));
  await chooseWallet();
  fireEvent.change(await screen.findByRole('textbox'), { target: { value: '3' } });
  fireEvent.click(screen.getByRole('button', { name: /Preview USD balance/ }));
  expect(await screen.findByText(/Reserve 3.09 USD in total.*actual Gas in USDC/)).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'Confirm USD reservation' }));
  await waitFor(() => expect(refresh).toHaveBeenCalledOnce());
  expect(sign).not.toHaveBeenCalled();
  vi.restoreAllMocks();
});

it.each(['authorize', 'cancel', 'wrong asset', 'different total', 'different cap'])('recovers the original Base USDC reservation for %s', async action => {
  const { CombinedBaseReceipt } = await import('../../apps/user/src/view/merchant-checkout/combined-base');
  const attempt = { quoteIdx: q.quoteIdx, shareToken: splitRow.shareToken };
  const prepared = { ...q, ...baseTokenSplit, amountUsd: '7.00' };
  const sign = vi.spyOn(signing, 'signMerchantBase').mockResolvedValue('test-signature');
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith('/prepare-combined-base-usdc-signing')) {
      expect(options?.body).toEqual(attempt);
      if (action === 'wrong asset') return decode({ data: { ...prepared, totalEth: prepared.totalUsdc } });
      if (action === 'different total') return decode({ data: { ...prepared, totalUsdc: '7.194216' } });
      if (action === 'different cap') return decode({ data: { ...prepared, baseChangeCapUsd: '0.05' } });
      return decode({ data: prepared });
    }
    if (action === 'cancel') {
      expect(path).toBe('/v1/user/merchant-checkout/release-combined-base-usdc');
      expect(options?.body).toEqual(attempt);
      return decode({ data: splitRow });
    }
    expect(path).toBe('/v1/user/merchant-checkout/authorize-combined-base-usdc');
    expect(options?.body).toEqual({ ...attempt, userSignature: 'test-signature', basePaymentCapUsd: '0.05', baseChangeCapUsd: '0.04' });
    return decode({ data: { ...reservedToken, combinedBaseUsdcState: 'accepted' } });
  });
  const refresh = vi.fn(), i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><CombinedBaseReceipt row={reservedToken} userIdx="payer" refresh={refresh}/></I18nextProvider>);
  expect(screen.getByText(/7.194215 USDC/)).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: action === 'cancel' ? 'Cancel reservation' : /Sign USDC payment/ }));
  if (action === 'authorize') {
    await waitFor(() => expect(refresh).toHaveBeenCalledOnce());
    expect(sign).toHaveBeenCalledWith('payer', 'local', prepared, splitRow.idx, '7.00', q.walletAddress, expect.any(AbortSignal));
  } else {
    if (action === 'cancel') await waitFor(() => expect(refresh).toHaveBeenCalledOnce());
    else await screen.findByRole('alert');
    expect(request).toHaveBeenCalledOnce();
    expect(sign).not.toHaveBeenCalled();
  }
  vi.restoreAllMocks();
});

const independent = {
  assetId: baseDepositETH,
  incomingHash: '0x' + 'b'.repeat(64), refundAddress: '0x' + 'd'.repeat(40), amountWei: '5000000000001',
  state: 'needs_consent', responsibility: 'payer', usedWei: '0', attempts: [],
};
const independentUSDC = { ...independent, assetId: baseDepositUSDC, amountWei: undefined, usdcAtoms: '10001' };
it.each([
  [independent, '0.000005000000000001 ETH'],
  [independentUSDC, '0.010001 USDC'],
] as const)('binds independent return consent to the incoming hash and its own cumulative fee quote %s', async (receipt, amount) => {
  const { default: Returns } = await import('../../apps/user/src/view/merchant-checkout/combined-base-returns');
  const shareToken = splitRow.shareToken, feeQuoteIdx = '3'.repeat(32);
  const quoted = { ...receipt, feeQuoteIdx, feeCapUsd: '0.04', feeCapWei: '23100000000000',
    usdPerEth: '2000', expiresAt: Date.now() + 30_000 };
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith('/combined-base-returns')) return decode({ data: { items: [receipt] } });
    if (path.endsWith('/quote-combined-base-return')) {
      expect(options?.body).toEqual({ shareToken, incomingHash: independent.incomingHash });
      return decode({ data: { items: [quoted] } });
    }
    expect(path).toMatch(/\/authorize-combined-base-return$/);
    expect(options?.body).toEqual({ shareToken, incomingHash: independent.incomingHash, feeQuoteIdx,
      feeCapUsd: '0.04', feeRule: 'cumulative_v1' });
    return decode({ data: { items: [{ ...quoted, state: 'authorized' }] } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><Returns shareToken={shareToken} refresh={1}/></I18nextProvider>);
  expect(await screen.findByText(text => text.endsWith(amount))).toBeTruthy();
  fireEvent.click(screen.getByText('Get a new fee quote'));
  const authorize = await screen.findByText('Authorize up to 0.04 USD');
  expect(screen.getByText(/failed refunds and retries share/)).toBeTruthy();
  fireEvent.click(authorize);
  await waitFor(() => expect(screen.queryByText('Authorize up to 0.04 USD')).toBeNull());
  expect(request).toHaveBeenCalledTimes(3);
  request.mockRestore();
});

it('does not authorize an inconsistent ETH cap, or bill a platform refund to the payer', async () => {
  const { default: Returns } = await import('../../apps/user/src/view/merchant-checkout/combined-base-returns');
  const i18n = await createAppI18n('user', appResources, 'en');
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode) => {
    const data = path.endsWith('/combined-base-returns') ? [independent, {
      ...independent, incomingHash: '0x' + 'f'.repeat(64), responsibility: 'platform', state: 'authorized',
    }] : [{ ...independent, feeQuoteIdx: '4'.repeat(32), feeCapUsd: '0.05', feeCapWei: '23100000000000',
      usdPerEth: '2000', expiresAt: Date.now() + 30000 }];
    return decode({ data: { items: data } });
  });
  render(<I18nextProvider i18n={i18n}><Returns shareToken={splitRow.shareToken} refresh={2}/></I18nextProvider>);
  fireEvent.click(await screen.findByText('Get a new fee quote'));
  await screen.findByRole('alert');
  expect(screen.queryByText(/Authorize up to/)).toBeNull();
  expect(request).toHaveBeenCalledTimes(2);
  request.mockRestore();
});

it.each([independent, { ...independentUSDC, usdcAtoms: '10000' }])('blocks a change of refund currency or amount during a USDC fee quote', async changed => {
  const { default: Returns } = await import('../../apps/user/src/view/merchant-checkout/combined-base-returns');
  const i18n = await createAppI18n('user', appResources, 'en');
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode) => {
    const receipt = path.endsWith('/combined-base-returns') ? independentUSDC : {
      ...changed, feeQuoteIdx: '5'.repeat(32), feeCapUsd: '0.04', feeCapWei: '23100000000000',
      usdPerEth: '2000', expiresAt: Date.now() + 30000,
    };
    return decode({ data: { items: [receipt] } });
  });
  render(<I18nextProvider i18n={i18n}><Returns shareToken={splitRow.shareToken} refresh={3}/></I18nextProvider>);
  fireEvent.click(await screen.findByText('Get a new fee quote'));
  await screen.findByRole('alert');
  expect(screen.queryByText(/Authorize up to/)).toBeNull();
  expect(request).toHaveBeenCalledTimes(2);
  request.mockRestore();
});

it('removes the expired amount and only requotes when the payer refreshes', async () => {
  const clock = vi.spyOn(Date, 'now').mockReturnValue(q.expiresAt - 30_000);
  const row = { idx: q.orderIdx, amountUsd: q.amountUsd, merchantName: 'Shop', title: 'Book',
    state: 'open' as const, expiresAt: q.expiresAt, methods: ['chain'], baseUsdcAvailable: true, shareToken: '1'.repeat(32) };
  const sign = vi.spyOn(signing, 'signMerchantBase');
  const read = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode) => {
    expect(path).toMatch(/quote-base-usdc$/);
    return decode({ data: { ...q, expiresAt: Date.now() + 10000 } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  const renderCheckout = () => <I18nextProvider i18n={i18n}><BaseCheckout row={row} userIdx="payer" refresh={vi.fn()}/></I18nextProvider>;
  const page = render(renderCheckout());
  fireEvent.click(await screen.findByRole('button', { name: 'Choose payment wallet' }));
  expect(screen.getByText(/Shop · Book/)).toBeVisible();
  expect(screen.getByText(new RegExp(row.idx))).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: /Base test wallet · Built-in/ }));
  expect(read).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: 'Use built-in wallet' }));
  fireEvent.click(screen.getByRole('button', { name: 'Get Base Sepolia USDC quote' }));
  expect(await screen.findByText('Quote valid for 10s')).toBeVisible();
  clock.mockReturnValue(q.expiresAt - 20000);
  page.rerender(renderCheckout());
  expect(screen.queryByText('0.012533 USDC')).toBeNull();
  expect(screen.queryByRole('button', { name: 'Confirm payment' })).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Refresh quote' }));
  expect(await screen.findByRole('button', { name: 'Confirm payment' })).toBeEnabled();
  expect(read).toHaveBeenCalledTimes(2);
  expect(sign).not.toHaveBeenCalled();
});
