import { CheckoutSplit } from '../../apps/user/src/view/merchant-checkout/split';
import { chooseWallet } from './choose-wallet';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import { expect, it, vi } from 'vitest';
import captured from '../../../backend/logic/chainassets/testdata/merchant-test-usdt-existing.json';
import { appResources } from '../../apps/user/src/locales';
import { isMerchantTestUsdt } from '../../apps/user/src/api/solana-assets';
import * as api from '../../apps/user/src/api/account';
import * as signing from '../../apps/user/src/app/native/chain-transfer/sol-deposit';
import CombinedSolReturns from '../../apps/user/src/view/merchant-checkout/combined-sol-returns';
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
  await chooseWallet();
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

it('updates the combined estimate after changing the USD share and never offers signing', async () => {
  const walletAddress = captured.quote.walletAddress;
  const row = { idx: captured.quote.orderIdx, amountUsd: '10.00', merchantName: 'Shop', title: 'Combined order',
    expiresAt: Date.now() + 120_000, state: 'open' as const, methods: ['combined'], shareToken: '2'.repeat(32), combinedSolPreviewAvailable: true };
  const sign = vi.spyOn(signing, 'signLocalMerchantSol');
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    expect(path).toBe('/v1/user/merchant-checkout/preview-combined-sol');
    const balanceUsd = request.mock.calls.length === 1 ? '3.00' : '2.98';
    expect(options?.body).toEqual({ shareToken: row.shareToken, walletAddress, balanceUsd, includeOffer: true });
    const first = balanceUsd === '3.00';
    return decode({ data: { orderIdx: row.idx, walletAddress, amountUsd: '10.00', balanceUsd, chainUsd: first ? '7.00' : '7.02',
      usdPerSol: '2000', principalSol: first ? '0.0035' : '0.00351', estimatedFeeSol: '0.00001', maxFeeSol: '0.00001',
      totalSol: first ? '0.00351' : '0.00352', requiredUsd: first ? '3.02' : '3.00', failureFeeCapUsd: '0.02',
      insufficientUsd: first, insufficientSol: !first, expiresAt: Date.now() + 30_000 } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}>
    <CheckoutSplit total={row.amountUsd} available="9.99">
      <SolCheckout combined="SOL" row={row} userIdx="payer" refresh={vi.fn()}/>
    </CheckoutSplit>
  </I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Adjust balance contribution' }));
  await chooseWallet();
  const share = await screen.findByRole('textbox', { name: 'Order amount paid from USD balance' });
  const preview = screen.getByRole('button', { name: 'Preview USD balance + SOL' });
  expect(preview).toBeEnabled();
  fireEvent.change(share, { target: { value: '10.00' } });
  expect(preview).toBeDisabled();
  fireEvent.change(share, { target: { value: '3.00' } });
  fireEvent.click(preview);
  expect(await screen.findByText('3.02 USD')).toBeVisible();
  expect(screen.getByText(/Insufficient available USD/)).toBeVisible();
  fireEvent.change(share, { target: { value: '2.98' } });
  expect(screen.queryByText('3.02 USD')).not.toBeInTheDocument();
  fireEvent.click(preview);
  expect(await screen.findByText('7.02 USD · 0.00351 SOL')).toBeVisible();
  expect(screen.getByText(/insufficient SOL/)).toBeVisible();
  expect(screen.queryByRole('button', { name: /confirm payment/i })).not.toBeInTheDocument();
  expect(request).toHaveBeenCalledTimes(2);
  expect(sign).not.toHaveBeenCalled();
});

it('quotes the USDC share and distinguishes platform funding from wallet costs', async () => {
  const walletAddress = captured.quote.walletAddress;
  const row = { idx: captured.quote.orderIdx, amountUsd: '10.00', merchantName: 'Shop', title: 'Mixed payment',
    expiresAt: Date.now() + 120_000, state: 'open' as const, methods: ['combined'], shareToken: '2'.repeat(32), combinedUsdcPreviewAvailable: true };
  const sign = vi.spyOn(signing, 'signLocalMerchantSol');
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    expect(path).toBe('/v1/user/merchant-checkout/offer-combined-usdc');
    expect(options?.body).toEqual({ shareToken: row.shareToken, walletAddress, balanceUsd: '3.00' });
    const first = request.mock.calls.length === 1;
    return decode({ data: { orderIdx: row.idx, walletAddress, amountUsd: row.amountUsd, balanceUsd: '3.00', chainUsd: '7.00',
      usdPerSol: '2000', usdPerUsdc: '0.97', principalUsdc: '7.216495', feeUsdc: '0.020618', totalUsdc: '7.237113',
      estimatedFeeSol: '0.00001', maxFeeSol: '0.00001', platformFundingSol: first ? '0.000754475' : '0',
      failureFeeCapUsd: '0.02', requiredUsd: '3.02', insufficientUsd: false, insufficientUsdc: !first, expiresAt: row.expiresAt } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}>
    <CheckoutSplit total={row.amountUsd} available="9.99">
      <SolCheckout combined="USDC" row={row} userIdx="payer" refresh={vi.fn()}/>
    </CheckoutSplit>
  </I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Adjust balance contribution' }));
  await chooseWallet();
  fireEvent.change(await screen.findByRole('textbox'), { target: { value: '3.00' } });
  const preview = screen.getByRole('button', { name: 'Preview USD balance + USDC' });
  fireEvent.click(preview);
  expect(await screen.findByText('7.237113 USDC')).toBeVisible();
  expect(screen.getByText('0.020618 USDC')).toBeVisible();
  expect(screen.getByText('3.02 USD')).toBeVisible();
  expect(screen.getByText(/0.000754475 SOL.*Your cost is zero/)).toBeVisible();
  expect(screen.queryByRole('button', { name: /confirm/i })).not.toBeInTheDocument();
  fireEvent.click(preview);
  expect(await screen.findByText(/insufficient USDC/)).toBeVisible();
  expect(screen.queryByText(/Your cost is zero/)).not.toBeInTheDocument();
  expect(request).toHaveBeenCalledTimes(2);
  expect(sign).not.toHaveBeenCalled();
});

it('binds the combined test USDT estimate to its mint and never signs during preview', async () => {
  const { assetId, mint, walletAddress } = captured.quote;
  if (!isMerchantTestUsdt(assetId)) throw new Error('Invalid test asset');
  const row = { idx: captured.quote.orderIdx, amountUsd: '10.00', merchantName: 'Shop', title: 'Mixed payment',
    expiresAt: Date.now() + 120_000, state: 'open' as const, methods: ['combined'], shareToken: '2'.repeat(32), combinedTestUsdtAssetId: assetId };
  const sign = vi.spyOn(signing, 'signLocalMerchantSol');
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    expect(path).toBe('/v1/user/merchant-checkout/offer-combined-sol-token');
    expect(options?.body).toEqual({ assetId, shareToken: row.shareToken, walletAddress, balanceUsd: '3.00' });
    const attempt = request.mock.calls.length;
    return decode({ data: { assetId, mint: attempt === 3 ? walletAddress : mint, orderIdx: row.idx, walletAddress,
      amountUsd: row.amountUsd, balanceUsd: '3.00', chainUsd: '7.00', usdPerSol: '2000', usdPerToken: '0.98',
      principalToken: '7.142858', feeToken: '0.020408', totalToken: '7.163266', estimatedFeeSol: '0.00001', maxFeeSol: '0.00001',
      platformFundingSol: attempt === 1 ? '0.000754475' : '0', failureFeeCapUsd: '0.02', requiredUsd: '3.02',
      insufficientUsd: false, insufficientToken: attempt === 2, expiresAt: row.expiresAt } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}>
    <CheckoutSplit total={row.amountUsd} available="9.99">
      <SolCheckout combined={assetId} row={row} userIdx="payer" refresh={vi.fn()}/>
    </CheckoutSplit>
  </I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Adjust balance contribution' }));
  await chooseWallet();
  fireEvent.change(await screen.findByRole('textbox'), { target: { value: '3.00' } });
  expect(screen.getByText(mint, { exact: false })).toBeVisible();
  const preview = screen.getByRole('button', { name: 'Preview USD balance + Project test USDT' });
  fireEvent.click(preview);
  expect(await screen.findByText('7.163266 Project test USDT')).toBeVisible();
  expect(screen.getByText('7.00 USD · 7.142858 Project test USDT')).toBeVisible();
  expect(screen.getByText('0.020408 Project test USDT')).toBeVisible();
  expect(screen.getByText('3.02 USD')).toBeVisible();
  expect(screen.getByText(/0.000754475 SOL.*Your cost is zero/)).toBeVisible();
  expect(screen.getByRole('button', { name: 'Change wallet' })).toBeEnabled();
  expect(screen.queryByRole('button', { name: /confirm|sign|reserve|authorize/i })).toBeNull();
  fireEvent.click(preview);
  expect(await screen.findByText(/insufficient Project test USDT/)).toBeVisible();
  expect(screen.queryByText(/Your cost is zero/)).not.toBeInTheDocument();
  fireEvent.click(preview);
  expect(await screen.findByRole('alert')).not.toHaveTextContent('insufficient');
  expect(screen.queryByText('7.163266 Project test USDT')).not.toBeInTheDocument();
  expect(request).toHaveBeenCalledTimes(3);
  expect(sign).not.toHaveBeenCalled();
});

it('recovers a test USDT reservation and refuses a different mint before unlocking the wallet', async () => {
  const { CombinedSolReceipt } = await import('../../apps/user/src/view/merchant-checkout/combined-sol');
  const { assetId, mint, walletAddress } = captured.quote;
  if (!isMerchantTestUsdt(assetId)) throw new Error('Invalid test asset');
  const quoteIdx = 'f'.repeat(32), shareToken = '4'.repeat(32), hash = 'c'.repeat(64);
  const row = { idx: captured.quote.orderIdx, amountUsd: '10.00', merchantName: 'Shop', title: 'Mixed payment',
    expiresAt: Date.now() + 30_000, state: 'open' as const, methods: ['combined'], shareToken, combinedTestUsdtAssetId: assetId };
  const q = { assetId, mint, quoteIdx, walletAddress, amountUsd: row.amountUsd, orderIdx: row.idx, balanceUsd: '3.00',
    chainUsd: '7.00', failureFeeCapUsd: '0.02', requiredUsd: '3.02', expiresAt: row.expiresAt, principalToken: '7.142858',
    totalToken: '7.163266', feeToken: '0.020408', usdPerToken: '0.98', estimatedFeeSol: '0.00001', maxFeeSol: '0.00001',
    usdPerSol: '2000', platformFundingSol: '0', insufficientUsd: false, insufficientToken: false };
  const reserved = { ...row, state: 'processing' as const, combinedTokenState: 'reserved_unsigned', combinedTokenReservedAssetId: assetId,
    combinedTokenReservedQuoteIdx: quoteIdx, combinedTokenReservedBalanceUsd: '3.00', combinedTokenReservedFailureUsd: '0.02',
    combinedTokenReserveExpiresAt: row.expiresAt, combinedTokenReservedTotalToken: q.totalToken, combinedTokenReservedWallet: walletAddress,
    combinedTokenSigningMessageSha256: hash };
  let wrongMint = true;
  const sign = vi.spyOn(signing, 'signLocalMerchantSol').mockResolvedValue('user-signed');
  vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith('/offer-combined-sol-token')) return decode({ data: q });
    if (path.endsWith('/reserve-combined-sol-token')) {
      expect(options?.body).toEqual({ shareToken, quoteIdx, balanceUsd: '3.00', failureFeeCapUsd: '0.02' });
      return decode({ data: { ...q, state: 'reserved_unsigned' } });
    }
    if (path.endsWith('/prepare-combined-sol-token-signing')) {
      expect(options?.body).toEqual({ shareToken, quoteIdx });
      return decode({ data: { ...q, amountUsd: q.chainUsd, mint: wrongMint ? walletAddress : mint, solFailureFeeCapUsd: '0.02', messageSha256: hash } });
    }
    expect(path).toBe('/v1/user/merchant-checkout/authorize-combined-sol-token');
    expect(options?.body).toEqual({ shareToken, quoteIdx, userSignature: 'user-signed', solFailureFeeCapUsd: '0.02' });
    return decode({ data: { ...reserved, combinedTokenState: 'accepted' } });
  });
  const refresh = vi.fn(), i18n = await createAppI18n('user', appResources, 'en');
  const ui = render(<I18nextProvider i18n={i18n}>
    <CheckoutSplit total={row.amountUsd} available="9.99">
      <SolCheckout combined={assetId} row={row} userIdx="payer" refresh={refresh}/>
    </CheckoutSplit>
  </I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Adjust balance contribution' }));
  await chooseWallet();
  fireEvent.change(await screen.findByRole('textbox'), { target: { value: '3.00' } });
  fireEvent.click(screen.getByRole('button', { name: /Preview USD balance/ }));
  fireEvent.click(await screen.findByRole('button', { name: 'Confirm USD reservation' }));
  await waitFor(() => expect(refresh).toHaveBeenCalledOnce());
  ui.rerender(<I18nextProvider i18n={i18n}><CombinedSolReceipt userIdx="payer" row={reserved} refresh={refresh}/></I18nextProvider>);
  const button = screen.getByRole('button', { name: 'Sign Project test USDT payment with the reserved wallet' });
  fireEvent.click(button);
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(sign).not.toHaveBeenCalled();
  wrongMint = false;
  fireEvent.click(button);
  await waitFor(() => expect(refresh).toHaveBeenCalledTimes(2));
  expect(sign).toHaveBeenCalledWith('payer', 'local', expect.objectContaining({ assetId, mint }), row.idx, '7.00', walletAddress, expect.any(AbortSignal), assetId);
});

it.each(['SOL', 'USDC'] as const)('reserves and releases the original %s combination without signing', async asset => {
  const usdc = asset === 'USDC';
  const { CombinedSolReceipt } = await import('../../apps/user/src/view/merchant-checkout/combined-sol');
  const walletAddress = captured.quote.walletAddress, quoteIdx = 'e'.repeat(32);
  const expiresAt = Date.now() + 45_000;
  const row = { idx: captured.quote.orderIdx, shareToken: '3'.repeat(32), amountUsd: '10.00', merchantName: 'Shop', title: 'Order',
    expiresAt, state: 'open' as const, methods: ['combined'], combinedSolPreviewAvailable: !usdc, combinedUsdcPreviewAvailable: usdc };
  const q = { quoteIdx, orderIdx: row.idx, walletAddress, amountUsd: row.amountUsd, balanceUsd: '3.00', chainUsd: '7.00',
    usdPerSol: '2000', estimatedFeeSol: '0.00001', maxFeeSol: '0.00001',
    ...(usdc ? { principalUsdc: '7.216495', totalUsdc: '7.237113', feeUsdc: '0.020618', usdPerUsdc: '0.97', platformFundingSol: '0', insufficientUsdc: false } :
      { principalSol: '0.0035', totalSol: '0.00351', insufficientSol: false }),
    requiredUsd: '3.02', failureFeeCapUsd: '0.02', insufficientUsd: false, expiresAt };
  const refresh = vi.fn(), sign = vi.spyOn(signing, 'signLocalMerchantSol');
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, opt) => {
    if (path.endsWith(usdc ? '/offer-combined-usdc' : '/preview-combined-sol')) return decode({ data: q });
    if (path.endsWith('/reserve-combined-' + asset.toLowerCase())) {
      expect(opt?.body).toEqual({ shareToken: row.shareToken, quoteIdx, balanceUsd: '3.00', failureFeeCapUsd: '0.02' });
      return decode({ data: { ...q, state: 'reserved_unsigned' } });
    }
    expect(path).toBe('/v1/user/merchant-checkout/release-combined-' + asset.toLowerCase());
    expect(opt?.body).toEqual({ shareToken: row.shareToken, quoteIdx });
    return decode({ data: { ...q, state: 'released' } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  const ui = render(<I18nextProvider i18n={i18n}>
    <CheckoutSplit total={row.amountUsd} available="9.99">
      <SolCheckout combined={asset} row={row} userIdx="payer" refresh={refresh}/>
    </CheckoutSplit>
  </I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Adjust balance contribution' }));
  await chooseWallet();
  fireEvent.change(await screen.findByRole('textbox'), { target: { value: '3.00' } });
  fireEvent.click(screen.getByRole('button', { name: 'Preview USD balance + ' + asset }));
  fireEvent.click(await screen.findByRole('button', { name: 'Confirm USD reservation' }));
  await waitFor(() => expect(refresh).toHaveBeenCalledOnce());
  ui.rerender(<I18nextProvider i18n={i18n}><CombinedSolReceipt userIdx="payer" refresh={refresh} row={{ ...row, state: 'processing',
    ...(usdc ? { combinedUsdcState: 'reserved_unsigned', combinedUsdcReservedQuoteIdx: quoteIdx, combinedUsdcReservedBalanceUsd: '3.00',
      combinedUsdcReservedFailureUsd: '0.02', combinedUsdcReservedTotalUsdc: '7.237113', combinedUsdcReservedWallet: walletAddress, combinedUsdcReserveExpiresAt: expiresAt } :
      { combinedSolReservedQuoteIdx: quoteIdx, combinedSolReservedBalanceUsd: '3.00', combinedSolReservedFailureUsd: '0.02',
    combinedSolReservedTotalSol: '0.00351', combinedSolReservedWallet: walletAddress, combinedSolReserveExpiresAt: expiresAt }) }}/></I18nextProvider>);
  expect(screen.getByRole('status')).toHaveTextContent('Reserved 3.00 USD of principal and 0.02 USD for failure fees');
  if (usdc) {
    expect(screen.getByText(/7.237113 USDC/)).toBeVisible();
    expect(screen.queryByRole('button', { name: /Sign .*payment/i })).not.toBeInTheDocument();
  }
  fireEvent.click(screen.getByRole('button', { name: 'Cancel reservation' }));
  await waitFor(() => expect(refresh).toHaveBeenCalledTimes(2));
  expect(request).toHaveBeenCalledTimes(3);
  expect(sign).not.toHaveBeenCalled();
});

it.each(['SOL', 'USDC'] as const)('signs only the reserved %s difference and tracks the accepted checkout', async asset => {
  const usdc = asset === 'USDC', hash = 'b'.repeat(64);
  const { CombinedSolReceipt } = await import('../../apps/user/src/view/merchant-checkout/combined-sol');
  const wallet = captured.quote.walletAddress, quoteIdx = '4'.repeat(32), expiresAt = Date.now() + 45_000;
  const row = { idx: captured.quote.orderIdx, amountUsd: '10.00', merchantName: 'Shop', title: 'Combined order',
    methods: ['combined'], state: 'processing' as const, expiresAt, shareToken: '3'.repeat(32), ...(usdc ? { combinedUsdcSigningMessageSha256: hash, combinedUsdcReservedQuoteIdx: quoteIdx, combinedUsdcReservedBalanceUsd: '3.00',
      combinedUsdcReservedFailureUsd: '0.02', combinedUsdcReservedTotalUsdc: '7.237113', combinedUsdcReservedWallet: wallet, combinedUsdcReserveExpiresAt: expiresAt } : {
    combinedSolReservedQuoteIdx: quoteIdx, combinedSolReservedBalanceUsd: '3.00', combinedSolReservedFailureUsd: '0.02',
    combinedSolReservedTotalSol: '0.00351', combinedSolReservedWallet: wallet, combinedSolReserveExpiresAt: expiresAt }) };
  const terms = { quoteIdx, orderIdx: row.idx, walletAddress: wallet, ...(usdc ? { totalUsdc: '7.237113', messageSha256: hash } : { totalSol: '0.00351' }), amountUsd: '7.00', solFailureFeeCapUsd: '0.02', expiresAt };
  let stale = true;
  const sign = vi.spyOn(signing, 'signLocalMerchantSol').mockResolvedValue('signed-original');
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith('/prepare-combined-' + asset.toLowerCase() + '-signing')) {
      expect(options?.body).toEqual({ shareToken: row.shareToken, quoteIdx });
      return decode({ data: stale ? (usdc ? { ...terms, messageSha256: '0'.repeat(64) } : { ...terms, amountUsd: row.amountUsd }) : terms });
    }
    expect(path).toBe('/v1/user/merchant-checkout/authorize-combined-' + asset.toLowerCase());
    expect(options?.body).toEqual({ shareToken: row.shareToken, quoteIdx, userSignature: 'signed-original', solFailureFeeCapUsd: '0.02' });
    return decode({ data: { ...row, [usdc ? 'combinedUsdcState' : 'combinedSolState']: 'accepted' } });
  });
  const refresh = vi.fn(), i18n = await createAppI18n('user', appResources, 'en');
  const receipt = (state: string) => <I18nextProvider i18n={i18n}><CombinedSolReceipt userIdx="payer" refresh={refresh}
    row={{ ...row, [usdc ? 'combinedUsdcState' : 'combinedSolState']: state, state: state === 'settled' ? 'paid' : 'processing' }}/></I18nextProvider>;
  const ui = render(receipt('reserved_unsigned'));
  const button = screen.getByRole('button', { name: 'Sign ' + asset + ' payment with the reserved wallet' });
  fireEvent.click(button);
  await waitFor(() => expect(screen.getByRole('alert')).toBeVisible());
  expect(sign).not.toHaveBeenCalled();
  stale = false;
  fireEvent.click(button);
  await waitFor(() => expect(refresh).toHaveBeenCalledOnce());
  expect(request).toHaveBeenCalledTimes(3);
  expect(sign).toHaveBeenCalledWith('payer', 'local', terms, row.idx, '7.00', wallet, expect.any(AbortSignal), asset);
  ui.rerender(receipt('accepted'));
  expect(screen.getByRole('status')).toHaveTextContent('Wallet signature accepted');
  expect(screen.queryByRole('button')).not.toBeInTheDocument();
  ui.rerender(receipt('settled'));
  expect(screen.getByRole('status')).toHaveTextContent('The USD balance paid 3.00 USD');
});


it('requires separate fee consent tied to the incoming transfer and its verified refund wallet', async () => {
  const shareToken = 'b'.repeat(32);
  const receipt = { signature: 'incoming', instruction: 1, amountSol: '0.0001', refundAddress: 'original-wallet', state: 'needs_consent', responsibility: 'payer' };
  const quoted = { ...receipt, feeRule: 'cumulative_v1', feeQuoteIdx: 'c'.repeat(32), feeCapUsd: '0.03', feeSol: '0.00001', usdPerSol: '3000', expiresAt: Date.now() + 30_000 };
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith('/combined-sol-returns')) return decode({ data: { items: [receipt] } });
    const key = { shareToken, signature: receipt.signature, instruction: 1 };
    if (path.endsWith('/quote-combined-sol-return')) {
      expect(options?.body).toEqual(key);
      return decode({ data: quoted });
    }
    expect(path).toMatch(/authorize-combined-sol-return$/);
    expect(options?.body).toEqual({ ...key, feeQuoteIdx: quoted.feeQuoteIdx, feeCapUsd: '0.03', feeRule: 'cumulative_v1' });
    return decode({ data: { ...quoted, state: 'authorized' } });
  });
  try {
    const i18n = await createAppI18n('user', appResources, 'en');
    render(<I18nextProvider i18n={i18n}><CombinedSolReturns shareToken={shareToken} refresh={0}/></I18nextProvider>);
    expect(await screen.findByText(/original-wallet/)).toBeVisible();
    expect(request).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('button', { name: /Authorize up to/ })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Get a new fee quote' }));
    const authorize = await screen.findByRole('button', { name: 'Authorize up to 0.03 USD' });
    await waitFor(() => expect(authorize).toBeEnabled());
    expect(screen.getByText(/Ordinary failed refunds and retries share your total limit of 0.03 USD/)).toBeVisible();
    expect(request).toHaveBeenCalledTimes(2);
    fireEvent.click(authorize);
    expect(await screen.findByText('Ready for platform signing')).toBeVisible();
    expect(screen.queryByRole('button', { name: /Authorize up to/ })).toBeNull();
  } finally { request.mockRestore(); }
});

it('shows the retired refund, its actual network fee and the active replacement separately', async () => {
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (_path, decode) => decode({ data: { items: [{
    signature: 'incoming', instruction: 0, amountSol: '0.0001', state: 'signed', responsibility: 'payer', returnSignature: 'active-transfer',
    priorAttempts: [{ signature: 'retired-transfer', outcome: 'failed', networkFeeSol: '0.000005', feeBearer: 'platform' }],
  }] } }));
  try {
    const i18n = await createAppI18n('user', appResources, 'en');
    render(<I18nextProvider i18n={i18n}><CombinedSolReturns shareToken={'a'.repeat(32)} refresh={0}/></I18nextProvider>);
    expect(await screen.findByText(/Earlier refund failed on-chain.*retired-transfer/)).toHaveTextContent('0.000005 SOL Covered by the platform');
    expect(screen.getByText(/Return transaction.*active-transfer/)).toBeVisible();
    expect(screen.queryByRole('button', { name: /Authorize/ })).toBeNull();
  } finally { request.mockRestore(); }
});

it.each([
  { test: false, reopen: false }, { test: false, reopen: true }, { test: true, reopen: true }, { test: true, reopen: false },
])('binds storage consent to the current token refund (test USDT $test, reopen $reopen)', async ({ test, reopen }) => {
  const shareToken = 'b'.repeat(32);
  const receipt = { ...(test ? { assetId: captured.quote.assetId, amountToken: '0.1' } : { assetId: 'solana-devnet:usdc', amountUsdc: '0.1' }),
    signature: 'incoming', instruction: 0,
    refundAddress: 'original-wallet', state: 'needs_consent', responsibility: 'payer' };
  let quote = 0;
  const quoted = () => ({ ...receipt, feeRule: 'cumulative_v1', feeQuoteIdx: String(quote).repeat(32),
    feeCapUsd: '0.03', feeSol: '0.00001', usdPerSol: '3000', expiresAt: Date.now() + 30_000,
    fundingCapUsd: reopen ? '2.67' : '0.00', ...(reopen && { fundingCapSol: '0.00089088' }) });
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith('/combined-sol-returns')) return decode({ data: { items: [receipt] } });
    if (path.endsWith('/quote-combined-sol-return')) {
      quote++;
      return decode({ data: quoted() });
    }
    expect(options?.body).toEqual({ shareToken, signature: receipt.signature, instruction: 0, feeQuoteIdx: quoted().feeQuoteIdx,
      feeCapUsd: '0.03', fundingCapUsd: quoted().fundingCapUsd, feeRule: 'cumulative_v1' });
    return decode({ data: { ...quoted(), state: 'authorized' } });
  });
  try {
    const i18n = await createAppI18n('user', appResources, 'en');
    render(<I18nextProvider i18n={i18n}><CombinedSolReturns shareToken={shareToken} refresh={0}/></I18nextProvider>);
    const label = test ? 'Project test USDT' : 'USDC';
    expect(await screen.findByText('Separate ' + label + ' return · 0.1 ' + label)).toBeVisible();
    if (test) expect(screen.getByText(captured.quote.mint)).toBeVisible();
    const reprice = screen.getByRole('button', { name: 'Get a new fee quote' });
    fireEvent.click(reprice);
    const authorize = await screen.findByRole('button', { name: /Authorize up to 0.03 USD/ });
    if (reopen) {
      expect(authorize).toBeDisabled();
      expect(authorize).toHaveTextContent('2.67 USD for storage');
      fireEvent.click(screen.getByRole('checkbox'));
      await waitFor(() => expect(authorize).toBeEnabled());
      fireEvent.click(reprice);
      await waitFor(() => expect(screen.getByRole('checkbox')).not.toBeChecked());
      expect(authorize).toBeDisabled();
      fireEvent.click(screen.getByRole('checkbox'));
    } else {
      expect(screen.queryByRole('checkbox')).toBeNull();
      expect(screen.queryByText(/storage reserve/)).toBeNull();
    }
    await waitFor(() => expect(authorize).toBeEnabled());
    fireEvent.click(authorize);
    expect(await screen.findByText('Ready for platform signing')).toBeVisible();
  } finally { request.mockRestore(); }
});

it('shows zero actual funding after an account was restored without another opening request', async () => {
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (_path, decode) => decode({ data: { items: [{
    signature: 'incoming', instruction: 0, assetId: 'solana-devnet:usdc', amountUsdc: '0.03', state: 'returned',
    responsibility: 'payer', fundingCapSol: '0.000754475', fundingCapUsd: '0.07', fundedSol: '0', chargedFundingUsd: '0.00',
  }] } }));
  try {
    const i18n = await createAppI18n('user', appResources, 'en');
    render(<I18nextProvider i18n={i18n}><CombinedSolReturns shareToken={'a'.repeat(32)} refresh={0}/></I18nextProvider>);
    expect(await screen.findByText(/Storage added: 0 SOL. You paid 0.00 USD/)).toBeVisible();
    expect(screen.queryByText(/needs to be reopened/)).toBeNull();
    expect(screen.queryByRole('button')).toBeNull();
  } finally { request.mockRestore(); }
});
