import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { ApiError } from '@dexwallet/api-client';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import * as balances from '../../apps/user/src/api/balances';
import * as client from '../../apps/user/src/api/account';
import { nativeCatalog } from '../../apps/user/src/app/native/local-wallet/bridge';
import { appResources } from '../../apps/user/src/locales';
import AppWithdrawal from '../../apps/user/src/view/withdrawals/app';

vi.mock('../../apps/user/src/app/native/local-wallet/bridge', () => ({
  nativeCatalog: { get: vi.fn(), set: vi.fn() }, nativeVault: { inspect: vi.fn().mockResolvedValue({ exists: true }) },
}));

const usd = (balance: string) => [{ kind: 'usd_balance', unit: 'USD', balance, heldBalance: '0.00', totalBalance: balance }];
beforeEach(() => { vi.spyOn(balances, 'getBalances').mockResolvedValue(usd('25.00')); });
afterEach(() => { vi.restoreAllMocks(); vi.clearAllMocks(); });
const recipient = '9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf';
const idx = '01234567890123456';
async function open() {
  const i18n = await createAppI18n('user', appResources, 'en');
  const view = render(<I18nextProvider i18n={i18n}><AppWithdrawal userIdx="user-1" onExit={vi.fn()}/></I18nextProvider>);
  return view;
}
async function openExternal() {
  const view = await open();
  fireEvent.click(await screen.findByRole('radio', { name: 'External address' }));
  return view;
}
async function selectAsset(symbol: string) {
  fireEvent.click(screen.getByRole('button', { name: /^Asset / }));
  const picker = await screen.findByRole('dialog', { name: 'Choose an asset' });
  fireEvent.click(within(picker).getByRole('button', { name: new RegExp('^' + symbol) }));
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
  const order = { idx, failureFeeRule: 'a05_sol_failure_v1', assetId: 'solana-devnet:sol', recipient, totalUsd: '5.00', netQuantity: '0.049995', feeQuantity: '0.000005', feeUsd: '0.0005', usdPerCoin: '100', rateSource: 'test_sheet', expiresAt: Date.now() + 30_000 };
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) => {
    if (url.endsWith('/withdrawal-channel')) return decode({ data: { available: true, minUsd: '5', maxUsd: '25' } });
    if (url.endsWith('/confirm')) {
      expect(saved).toBe(idx);
      confirmed = true;
      throw new Error('response lost');
    }
    return decode({ data: { ...order, status: confirmed ? 'pending_review' : 'quoted' } });
  });
  const view = await openExternal();
  fireEvent.change(await screen.findByLabelText('External receiving address'), { target: { value: recipient } });
  fireEvent.change(screen.getByLabelText('Withdrawal amount'), { target: { value: '5' } });
  fireEvent.click(screen.getByRole('button', { name: 'Get withdrawal quote' }));
  expect(await screen.findByText('0.049995 SOL')).toBeVisible();
  expect(screen.getByText('0.000005 SOL · $0.0005')).toBeVisible();
  expect(screen.getByText(/ordinary failure is charged from this USD hold, up to 0.000005 SOL/)).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'Confirm and hold USD' }));
  await screen.findByRole('alert');
  expect(screen.getByRole('heading', { name: 'Withdrawal result pending' })).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Confirm and hold USD' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Start a new quote' })).toBeNull();
  expect(request.mock.calls.find(x => x[0].endsWith('/confirm'))?.[2]?.body).toEqual({ failureFeeRule: 'a05_sol_failure_v1' });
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
it('shows the amount actually returned and the fee borne by the platform after a failed withdrawal', async () => {
  const signature = '4XiXjhvMfwj9v1TLZaheorDWX35DN12mhFYoa6sGKom2t9ptgkzw1ioQ2K5ayzFqsM9s3GfLZxyDZHGjFs4R2eWy';
  vi.mocked(nativeCatalog.get).mockResolvedValue({ value: idx });
  vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) =>
    decode({ data: url.endsWith('/withdrawal-channel') ? { available: false } : {
      idx, assetId: 'solana-devnet:sol', recipient, totalUsd: '5.00', feeQuantity: '0.000005', netQuantity: '0.001245',
      usdPerCoin: '4000', rateSource: 'test_sheet', feeUsd: '0.02', status: 'failed', txSignature: signature, expiresAt: 1,
      failureFeeRule: 'a05_sol_failure_v1', failureSlot: 527602972, failureDecision: 'platform_fault',
      failureActualFeeQuantity: '0.000005', failureActualFeeUsd: '0.02', failureUserFeeUsd: '0.00',
      failureHeldUsd: '0.00', failurePlatformCostUsd: '0.02', failurePlatformWasteUsd: '0.02', failureReturnedUsd: '5.00',
    } }));
  await open();
  fireEvent.click(await screen.findByRole('button', { name: 'Check original withdrawal' }));
  expect(await screen.findByText('Platform responsibility')).toBeVisible();
  expect(screen.getByText('SOL received').nextElementSibling).toHaveTextContent('0 SOL');
  expect(screen.getByText('Returned to USD balance').nextElementSibling).toHaveTextContent('$5.00');
  expect(screen.getByText('Fee charged to you').nextElementSibling).toHaveTextContent('$0.00');
  expect(screen.getByText('Unrecovered network cost (USD)').nextElementSibling).toHaveTextContent('$0.02');
  expect(screen.getByText('Gas attributable to platform error').nextElementSibling).toHaveTextContent('$0.02');
  expect(screen.queryByRole('button', { name: 'Cancel and release USD' })).toBeNull();
});
it.each([
  ['USDC', 'solana-devnet:usdc', 'a05_usdc_failure_v1'],
  ['USDT', 'solana-devnet:usdt:2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5', 'a05_test_usdt_failure_v1'],
])('quotes the selected %s asset and distinguishes its price from the SOL network fee', async (symbol, assetId, rule) => {
  vi.mocked(nativeCatalog.get).mockResolvedValue({ value: null });
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) =>
    decode({ data: url.endsWith('/withdrawal-channel') ? { available: true, usdcEnabled: symbol === 'USDC', testUsdtAssetId: symbol === 'USDT' ? assetId : undefined, minUsd: '5', maxUsd: '25' } : {
      idx, assetId, recipient, failureFeeRule: rule, netQuantity: symbol === 'USDC' ? '4.897448' : '5.10153', totalUsd: '5.00',
      firstReceiptFeeUsd: symbol === 'USDC' ? '0.2' : '0.00', feeQuantity: '0.000005', feeUsd: '0.0005', usdPerCoin: '0.98', gasUsdPerCoin: '100', rateSource: 'test_sheet',
      status: url.endsWith('/confirm') ? 'ready' : 'quoted', expiresAt: Date.now() + 30_000,
    } }));
  await openExternal();
  await selectAsset(symbol);
  expect(screen.queryByText(/Funding to open the receiving token account/)).toBeNull();
  fireEvent.change(screen.getByLabelText('External receiving address'), { target: { value: recipient } });
  fireEvent.change(screen.getByLabelText('Withdrawal amount'), { target: { value: '5' } });
  fireEvent.click(screen.getByRole('button', { name: 'Get withdrawal quote' }));
  expect(await screen.findByText((symbol === 'USDC' ? '4.897448 ' : '5.10153 ') + symbol)).toBeVisible();
  expect(!!screen.queryByText(/Funding to open the receiving token account/)).toBe(symbol === 'USDC');
  expect(screen.getByText('1 ' + symbol + ' = $0.98', {exact:false})).toBeVisible();
  if (symbol === 'USDT') expect(screen.getByText(assetId.slice('solana-devnet:usdt:'.length))).toBeVisible();
  expect(screen.getByText('1 SOL = $100')).toBeVisible();
  expect(screen.getByText('0.000005 SOL · $0.0005')).toBeVisible();
  expect(request.mock.calls.find(x => x[0].endsWith('/quote'))?.[2]?.body).toEqual({ assetId, recipient, totalUsd: '5' });
  fireEvent.click(screen.getByRole('button', { name: 'Confirm and hold USD' }));
  expect(await screen.findByText(/awaiting execution/)).toBeVisible();
  expect(request.mock.calls.find(x => x[0].endsWith('/confirm'))?.[2]?.body).toEqual({ failureFeeRule: rule });
});

it('rejects a quote for a different test USDT mint before allowing confirmation', async () => {
  const assetId = 'solana-devnet:usdt:2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5';
  vi.mocked(nativeCatalog.get).mockResolvedValue({ value: null });
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) =>
    decode({ data: url.endsWith('/withdrawal-channel') ? { available: true, minUsd: '5', maxUsd: '5', testUsdtAssetId: assetId } : {
      idx, recipient, assetId: 'solana-devnet:usdt:' + recipient, failureFeeRule: 'a05_test_usdt_failure_v1',
      netQuantity: '5.10153', totalUsd: '5.00', feeQuantity: '0.000005', feeUsd: '0.0005', usdPerCoin: '0.98',
      gasUsdPerCoin: '100', rateSource: 'test_sheet', status: 'quoted', expiresAt: Date.now() + 30_000,
    } }));
  await openExternal();
  await selectAsset('USDT');
  fireEvent.change(screen.getByLabelText('External receiving address'), { target: { value: recipient } });
  fireEvent.change(screen.getByLabelText('Withdrawal amount'), { target: { value: '5' } });
  fireEvent.click(screen.getByRole('button', { name: 'Get withdrawal quote' }));
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Confirm and hold USD' })).toBeNull();
  expect(request.mock.calls.filter(x => x[2]?.method === 'POST')).toHaveLength(1);
});

it('previews Base ETH independently of Solana, without confirming or saving a withdrawal', async () => {
  const wallet = '0xecd14f7586f5053cecae148ae26309c2277d86a8';
  vi.mocked(nativeCatalog.get).mockResolvedValue({ value: null });
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) =>
    decode({ data: url.endsWith('/withdrawal-channel') ? { available: false, baseEthPreviewEnabled: true, minUsd: '5', maxUsd: '25' } : {
      recipient: wallet, totalUsd: '5.00', netEth: '0.000499735020113648', estimatedFeeEth: '0.000000158879886352',
      feeBudgetEth: '0.000000264979886352', estimatedDebitUsd: '4.99', usdPerEth: '10000', rateSource: 'test_sheet', expiresAt: Date.now() + 15000,
    } }));
  await openExternal();
  expect(screen.getByRole('button', { name: 'Asset ETH' })).toBeEnabled();
  fireEvent.change(screen.getByLabelText('External receiving address'), { target: { value: wallet } });
  fireEvent.change(screen.getByLabelText('Withdrawal amount'), { target: { value: '5' } });
  fireEvent.click(screen.getByRole('button', { name: 'Preview ETH withdrawal' }));
  expect(await screen.findByText('0.000499735020113648 ETH')).toBeVisible();
  expect(screen.getByText('Estimated total debit').nextElementSibling).toHaveTextContent('$4.99');
  expect(screen.getByText('Network fee budget').nextElementSibling).toHaveTextContent('0.000000264979886352 ETH');
  expect(screen.queryByRole('button', { name: 'Confirm and hold USD' })).toBeNull();
  expect(nativeCatalog.set).not.toHaveBeenCalled();
  expect(request.mock.calls.filter(call => call[2]?.method === 'POST').map(call => call[0])).toEqual(['/v1/user/withdrawals/base-eth-preview']);
  fireEvent.change(screen.getByLabelText('Withdrawal amount'), { target: { value: '6' } });
  expect(screen.queryByText('Estimated total debit')).toBeNull();
});

it.each(['ETH', 'USDC'])('confirms Base %s terms and reopens the original transaction with the USD refund', async symbol => {
  const token = symbol === 'USDC';
  const wallet = '0xecd14f7586f5053cecae148ae26309c2277d86a8';
  const hash = '0x' + 'cd'.repeat(32);
  const quote = { idx, assetId: token ? 'base-sepolia:usdc' : 'base-sepolia:eth', recipient: wallet, totalUsd: '5.00', netQuantity: token ? '5.096429' : '0.00049973',
    feeQuantity: '0.00000027', estimatedFeeQuantity: '0.00000016', estimatedDebitUsd: '4.99', feeUsd: '0.0027',
    usdPerCoin: token ? '0.98' : '10000', gasUsdPerCoin: '10000', rateSource: 'test_sheet', failureFeeRule: token ? 'a05_base_usdc_v1' : 'a05_base_eth_v1', expiresAt: Date.now() + 30_000 };
  vi.mocked(nativeCatalog.get).mockResolvedValue({ value: null });
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) => {
    if (url.endsWith('/withdrawal-channel')) return decode({ data: { available: false, baseEthPreviewEnabled: true, baseEthEnabled: !token, baseUsdcPreviewEnabled: token, baseUsdcEnabled: token, minUsd: '5', maxUsd: '5' } });
    if (url.endsWith('/quote')) return decode({ data: { ...quote, status: 'quoted' } });
    if (url.endsWith('/confirm')) return decode({ data: { ...quote, status: 'ready' } });
    return decode({ data: { ...quote, status: 'completed', txSignature: hash, actualFeeQuantity: '0.00000015', chargedUsd: '4.99', returnedUsd: '0.01' } });
  });
  await openExternal();
  fireEvent.change(await screen.findByLabelText('External receiving address'), { target: { value: wallet } });
  fireEvent.change(screen.getByLabelText('Withdrawal amount'), { target: { value: '5' } });
  fireEvent.click(screen.getByRole('button', { name: 'Get withdrawal quote' }));
  expect(await screen.findByText(/ordinary failure costs only the actual fee/)).toBeVisible();
  if (token) {
    expect(screen.getByText('1 ETH = $10000')).toBeVisible();
    expect(screen.getByText(/quoted USDC on success/)).toBeVisible();
  }
  fireEvent.click(screen.getByRole('button', { name: 'Confirm and hold USD' }));
  await screen.findByText(/USD held · awaiting execution/);
  expect(request.mock.calls.find(x => x[0].endsWith('/confirm'))?.[2]?.body).toEqual({ failureFeeRule: quote.failureFeeRule });
  fireEvent.click(screen.getByRole('button', { name: 'Check original withdrawal' }));
  expect(await screen.findByText('USD charged')).toBeVisible();
  expect(screen.getByText('USD charged').nextElementSibling).toHaveTextContent('$4.99');
  expect(screen.getByText('$0.01')).toBeVisible();
  expect(screen.getByRole('link', { name: hash })).toHaveAttribute('href', 'https://sepolia.basescan.org/tx/' + hash);
});

it.each([false, true])('confirms Nile terms and reopens the original settlement (project USDT: %s)', async token => {
  const contract = 'TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn';
  const totalUsd = token ? '1.01' : '0.30';
  const wallet = 'TDHZum2JgP2ZgfnveW9f3VM3UjaafdJXio';
  const hash = '257d12d3450fb5dbfede8dbb2e281fc3e33e8b01c4ca6eada2357c4c6a70bcde';
  const quote = { idx, assetId: token ? 'tron-nile:usdt:' + contract : 'tron-nile:trx', recipient: wallet, totalUsd, netQuantity: token ? '0.006632' : '0.733',
    feeQuantity: token ? '3.345' : '0.267', estimatedFeeQuantity: token ? '1.465' : '0', estimatedDebitUsd: token ? '0.44' : '0.21', feeUsd: token ? '1.0035' : '0.0801',
    ...(token && { estimatedEnergyTrx: '1.465', estimatedBandwidthTrx: '0', gasUsdPerCoin: '0.3' }),
    usdPerCoin: token ? '0.98' : '0.3', rateSource: 'test_sheet', failureFeeRule: token ? 'a05_nile_usdt_v1' : 'a05_nile_trx_v1', expiresAt: Date.now() + 30_000 };
  vi.mocked(nativeCatalog.get).mockResolvedValue({ value: null });
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) => {
    if (url.endsWith('/withdrawal-channel')) return decode({ data: { available: false, nileTrxEnabled: !token, nileUsdtEnabled: token, nileTrxPreviewEnabled: true, minUsd: '0.30', maxUsd: '5' } });
    if (url.endsWith('/quote')) return decode({ data: { ...quote, status: 'quoted' } });
    if (url.endsWith('/confirm')) return decode({ data: { ...quote, status: 'ready' } });
    return decode({ data: { ...quote, status: 'completed', txSignature: hash, actualFeeQuantity: token ? '1.81' : '0', chargedUsd: token ? '0.54' : '0.21', returnedUsd: token ? '0.47' : '0.09' } });
  });
  await openExternal();
  fireEvent.change(await screen.findByLabelText('External receiving address'), { target: { value: wallet } });
  fireEvent.change(screen.getByLabelText('Withdrawal amount'), { target: { value: totalUsd } });
  fireEvent.click(screen.getByRole('button', { name: 'Get withdrawal quote' }));
  expect(await screen.findByText(/ordinary failure costs only the actual fee/)).toBeVisible();
  expect(screen.getByText('Network fee budget').nextElementSibling).toHaveTextContent(token ? '3.345 TRX' : '0.267 TRX');
  if (token) {
    expect(screen.getByText('Estimated Energy fee').nextElementSibling).toHaveTextContent('1.465 TRX');
    expect(screen.getByText('Estimated bandwidth fee').nextElementSibling).toHaveTextContent('0 TRX');
    expect(screen.getByText('Token contract').nextElementSibling).toHaveTextContent(contract);
    expect(screen.getByText('1 TRX = $0.3')).toBeVisible();
    expect(screen.getByText('0.006632 USDT')).toBeVisible();
  }
  fireEvent.click(screen.getByRole('button', { name: 'Confirm and hold USD' }));
  await screen.findByText(/USD held · awaiting execution/);
  expect(request.mock.calls.find(x => x[0].endsWith('/confirm'))?.[2]?.body).toEqual({ failureFeeRule: quote.failureFeeRule });
  fireEvent.click(screen.getByRole('button', { name: 'Check original withdrawal' }));
  expect(await screen.findByText('USD charged')).toBeVisible();
  expect(screen.getByText('USD charged').nextElementSibling).toHaveTextContent(token ? '$0.54' : '$0.21');
  expect(screen.getByText(token ? '$0.47' : '$0.09')).toBeVisible();
  expect(screen.getByRole('link', { name: hash })).toHaveAttribute('href', 'https://nile.tronscan.org/#/transaction/' + hash);
});

it('previews Base USDC to a zero-balance wallet with independent token and ETH rates', async () => {
  const wallet = '0xecd14f7586f5053cecae148ae26309c2277d86a9';
  vi.mocked(nativeCatalog.get).mockResolvedValue({ value: null });
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) =>
    decode({ data: url.endsWith('/withdrawal-channel') ? { available: false, baseUsdcPreviewEnabled: true, minUsd: '0.05', maxUsd: '5' } : {
      recipient: wallet, totalUsd: '0.05', netUsdc: '0.049669', estimatedFeeEth: '0.000000341884533031',
      feeBudgetEth: '0.000000662179775055', estimatedDebitUsd: '0.04', usdPerEth: '2000', usdPerUsdc: '0.98', rateSource: 'test_sheet', expiresAt: Date.now() + 15000,
    } }));
  await openExternal();
  expect(screen.getByRole('button', { name: 'Asset USDC' })).toBeEnabled();
  fireEvent.change(screen.getByLabelText('External receiving address'), { target: { value: wallet } });
  fireEvent.change(screen.getByLabelText('Withdrawal amount'), { target: { value: '0.05' } });
  fireEvent.click(screen.getByRole('button', { name: 'Preview USDC withdrawal' }));
  expect(await screen.findByText('0.049669 USDC')).toBeVisible();
  expect(screen.getByText('1 USDC = $0.98')).toBeVisible();
  expect(screen.getByText(/1 ETH = \$2000/)).toBeVisible();
  expect(screen.getByText('Network fee budget').nextElementSibling).toHaveTextContent('0.000000662179775055 ETH');
  expect(screen.queryByRole('button', { name: 'Confirm and hold USD' })).toBeNull();
  expect(nativeCatalog.set).not.toHaveBeenCalled();
  expect(request.mock.calls.filter(call => call[2]?.method === 'POST').map(call => call[0])).toEqual(['/v1/user/withdrawals/base-usdc-preview']);
});

it('shows a zero estimated TRX fee and the full burn budget without starting a withdrawal', async () => {
  const wallet = 'TDHZum2JgP2ZgfnveW9f3VM3UjaafdJXio';
  vi.mocked(nativeCatalog.get).mockResolvedValue({ value: null });
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) =>
    decode({ data: url.endsWith('/withdrawal-channel') ? { available: false, nileTrxPreviewEnabled: true, minUsd: '5', maxUsd: '25' } : {
      recipient: wallet, totalUsd: '5.00', netTrx: '16.398666', estimatedFeeTrx: '0', feeBudgetTrx: '0.268',
      estimatedDebitUsd: '4.91', usdPerTrx: '0.3', rateSource: 'test_sheet', expiresAt: Date.now() + 15000,
    } }));
  await openExternal();
  expect(screen.getByRole('button', { name: 'Asset TRX' })).toBeEnabled();
  fireEvent.change(screen.getByLabelText('External receiving address'), { target: { value: wallet } });
  fireEvent.change(screen.getByLabelText('Withdrawal amount'), { target: { value: '5' } });
  fireEvent.click(screen.getByRole('button', { name: 'Preview TRX withdrawal' }));
  expect(await screen.findByText('16.398666 TRX')).toBeVisible();
  expect(screen.getByText('Estimated network fee').nextElementSibling).toHaveTextContent('0 TRX');
  expect(screen.getByText('Network fee budget').nextElementSibling).toHaveTextContent('0.268 TRX');
  expect(screen.queryByRole('button', { name: 'Confirm and hold USD' })).toBeNull();
  expect(nativeCatalog.set).not.toHaveBeenCalled();
  expect(request.mock.calls.filter(call => call[2]?.method === 'POST').map(call => call[0])).toEqual(['/v1/user/withdrawals/nile-trx-preview']);
  fireEvent.change(screen.getByLabelText('External receiving address'), { target: { value: '' } });
  expect(screen.queryByText('16.398666 TRX')).toBeNull();
});

it('verifies an undeployed TON address before requesting a read-only preview and splits both wallets’ costs', async () => {
  const wallet = '0:0a8aa130219132959f7fe5096918597273462b12d12a2c51175844263b285e53';
  const pub = 'ad717fcbf82906341200620945abcec7bfb2bb60a3b3da5f2990b5344a680fbe';
  vi.mocked(nativeCatalog.get).mockResolvedValue({ value: null });
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) =>
    decode({ data: url.endsWith('/withdrawal-channel') ? { available: false, tonPreviewEnabled: true, minUsd: '0.11', maxUsd: '5' } : {
      recipient: wallet, publicKey: pub, recipientState: 'uninit', totalUsd: '0.11', sentTon: '0.01', estimatedGainTon: '0.009999997',
      recipientFeeTon: '0.000000003', platformFeeTon: '0.000387735', feeBudgetTon: '0.001', estimatedDebitUsd: '0.10', usdPerTon: '10',
      rateSource: 'test_sheet', expiresAt: Date.now() + 15000,
    } }));
  await openExternal();
  expect(screen.getByRole('button', { name: 'Asset TON' })).toBeEnabled();
  fireEvent.change(screen.getByLabelText('External receiving address'), { target: { value: wallet } });
  fireEvent.change(screen.getByLabelText('Withdrawal amount'), { target: { value: '0.11' } });
  const key = screen.getByLabelText(/Wallet public key/);
  fireEvent.change(key, { target: { value: '00'.repeat(32) } });
  const submit = screen.getByRole('button', { name: 'Preview TON withdrawal' });
  fireEvent.click(submit);
  expect(await screen.findByRole('alert')).toHaveTextContent('public key must derive');
  expect(request.mock.calls.filter(r => r[2]?.method === 'POST')).toHaveLength(0);
  fireEvent.change(key, { target: { value: pub } });
  fireEvent.click(submit);
  expect(await screen.findByText('0.009999997 TON')).toBeVisible();
  expect(screen.getByText('Amount sent by platform').nextElementSibling).toHaveTextContent('0.01 TON');
  expect(screen.getByText('Estimated total debit').nextElementSibling).toHaveTextContent('$0.10');
  expect(screen.getByText(/Deploy this wallet before spending/)).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Confirm and hold USD' })).toBeNull();
  expect(nativeCatalog.set).not.toHaveBeenCalled();
  const writes = request.mock.calls.filter(r => r[2]?.method === 'POST');
  expect(writes.map(r => r[0])).toEqual(['/v1/user/withdrawals/ton-preview']);
  expect(writes[0]?.[2]?.body).toEqual({ recipient: wallet, totalUsd: '0.11', publicKey: pub });
});

it('confirms a TON quote for the same friendly address and can release the USD hold', async () => {
  const friendly = '0QAKiqEwIZEylZ9_5QlpGFlyc0YrEtEqLFEXWEQmOyheU2UH';
  const wallet = '0:0a8aa130219132959f7fe5096918597273462b12d12a2c51175844263b285e53';
  const publicKey = 'ad717fcbf82906341200620945abcec7bfb2bb60a3b3da5f2990b5344a680fbe';
  const rule = 'a05_ton_native_v1';
  vi.mocked(nativeCatalog.get).mockResolvedValue({value: null});
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) => {
    if (url.endsWith('/withdrawal-channel')) return decode({data: {available: false, tonPreviewEnabled: true, tonEnabled: true, minUsd: '0.11', maxUsd: '5'}});
    return decode({data: {idx, assetId: 'ton-testnet:ton', recipient: wallet, netQuantity: '0.01', tonRecipientState: 'uninit',
      estimatedGainTon: '0.009999997', estimatedRecipientFeeTon: '0.000000003', estimatedFeeQuantity: '0.000387735',
      totalUsd: '0.11', feeQuantity: '0.001', feeUsd: '0.01', estimatedDebitUsd: '0.10', usdPerCoin: '10',
      rateSource: 'test_sheet', failureFeeRule: rule, expiresAt: Date.now() + 30_000,
      status: url.endsWith('/confirm') ? 'ready' : url.endsWith('/cancel') ? 'cancelled' : 'quoted'}});
  });
  await openExternal();
  expect(screen.getByRole('button', { name: 'Asset TON' })).toBeEnabled();
  fireEvent.change(screen.getByLabelText('External receiving address'), {target:{value: friendly}});
  fireEvent.change(screen.getByLabelText(/Wallet public key/), {target:{value: publicKey}});
  fireEvent.change(screen.getByLabelText('Withdrawal amount'), {target:{value: '0.11'}});
  fireEvent.click(screen.getByRole('button', {name:'Get withdrawal quote'}));
  const confirm = await screen.findByRole('button', {name:'Confirm and hold USD'});
  expect(confirm).toBeEnabled();
  expect(screen.getByText('Amount sent by platform').nextElementSibling).toHaveTextContent('0.01 TON');
  expect(screen.getByText('Estimated wallet balance increase').nextElementSibling).toHaveTextContent('0.009999997 TON');
  expect(screen.queryByText(/additional network fee/i)).toBeNull();
  expect(request.mock.calls.find(c => c[0].endsWith('/quote'))?.[2]?.body).toEqual({assetId:'ton-testnet:ton', recipient:friendly, totalUsd:'0.11', publicKey});
  fireEvent.click(confirm);
  fireEvent.click(await screen.findByRole('button',{name:'Cancel and release USD'}));
  expect(await screen.findByText(/Cancelled.*USD released/i)).toBeVisible();
  expect(request.mock.calls.find(c => c[0].endsWith('/confirm'))?.[2]?.body).toEqual({failureFeeRule:rule});
});

it('shows the finalized TON wallet change and links to the receiving transaction', async () => {
  const bodyHash = '1'.repeat(64), receipt = '2'.repeat(64);
  vi.mocked(nativeCatalog.get).mockResolvedValue({value: idx});
  vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) =>
    decode({data: url.endsWith('/withdrawal-channel') ? {available: false} : {
      idx, assetId: 'ton-testnet:ton', recipient: '0:' + '3'.repeat(64), tonRecipientState: 'uninit',
      netQuantity: '0.01', estimatedGainTon: '0.01', estimatedRecipientFeeTon: '0', estimatedFeeQuantity: '0.00039',
      totalUsd: '0.11', feeQuantity: '0.001', feeUsd: '0.01', estimatedDebitUsd: '0.10', usdPerCoin: '10',
      rateSource: 'test_sheet', failureFeeRule: 'a05_ton_native_v1', expiresAt: Date.now() - 60000, status: 'completed',
      actualGainTon: '0.009999997', actualRecipientFeeTon: '0.000000003', actualFeeQuantity: '0.000387735',
      chargedUsd: '0.10', returnedUsd: '0.01', txSignature: bodyHash, tonReceiptHash: receipt,
    }}));
  await open();
  fireEvent.click(await screen.findByRole('button', {name: 'Check original withdrawal'}));
  expect(await screen.findByText('Receiving wallet balance change')).toBeVisible();
  expect(screen.getByText('Receiving wallet balance change').nextElementSibling).toHaveTextContent('0.009999997 TON');
  expect(screen.getByText('Fee paid by receiving wallet').nextElementSibling).toHaveTextContent('0.000000003 TON');
  expect(screen.getByRole('link', {name: receipt})).toHaveAttribute('href', 'https://testnet.tonviewer.com/transaction/' + receipt);
  expect(screen.queryByRole('link', {name: bodyHash})).toBeNull();
});

it('shows the full USD refund and sender transaction when a TON payment was skipped', async () => {
  const hash = '4'.repeat(64);
  vi.mocked(nativeCatalog.get).mockResolvedValue({value: idx});
  vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) =>
    decode({data: url.endsWith('/withdrawal-channel') ? {available: false} : {
      idx, assetId: 'ton-testnet:ton', recipient: '0:' + '3'.repeat(64), tonRecipientState: 'active',
      netQuantity: '0.05', estimatedGainTon: '0.04999', estimatedRecipientFeeTon: '0.00001', estimatedFeeQuantity: '0.00039',
      totalUsd: '2.55', feeQuantity: '0.001', feeUsd: '0.05', estimatedDebitUsd: '2.51', usdPerCoin: '50',
      rateSource: 'test_sheet', failureFeeRule: 'a05_ton_native_v1', expiresAt: 1, status: 'failed',
      txSignature: '1'.repeat(64), tonReceiptHash: hash, failureSlot: 101300805, failureDecision: 'platform_fault',
      failureActualFeeQuantity: '0.000321653', failureActualFeeUsd: '0.01608265', failureUserFeeUsd: '0.00',
      failureHeldUsd: '0.00', failurePlatformCostUsd: '0.01608265', failureReturnedUsd: '2.55',
    }}));
  await open();
  fireEvent.click(await screen.findByRole('button', {name: 'Check original withdrawal'}));
  expect(await screen.findByText('Platform responsibility')).toBeVisible();
  expect(screen.getByText('Returned to USD balance').nextElementSibling).toHaveTextContent('$2.55');
  expect(screen.getByText('Fee charged to you').nextElementSibling).toHaveTextContent('$0.00');
  expect(screen.getByText('Amount sent by platform').nextElementSibling).toHaveTextContent('0 TON');
  expect(screen.getByRole('link', {name: hash})).toHaveAttribute('href', 'https://testnet.tonviewer.com/transaction/' + hash);
  expect(screen.queryByText('Estimated wallet balance increase')).toBeNull();
});

it.each([[true, true], [true, false], [false, false]])('shows actual Jetton storage funding (first receipt %s, top-up %s)', async (first, funded) => {
  const wallet = '0:0a8aa130219132959f7fe5096918597273462b12d12a2c51175844263b285e53';
  const master = '0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e';
  vi.mocked(nativeCatalog.get).mockResolvedValue({value:null});
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (path, decode) => decode({data:
    path.endsWith('/withdrawal-channel') ? {available:false,tonPreviewEnabled:true,tonUsdtPreviewEnabled:true,minUsd:'0.1',maxUsd:'10'} : {
      recipient:wallet,totalUsd:'0.15',netUsdt:'0.1',networkFeeTon:'0.002771942',accountFundingTon:funded ? '0.000974433' : '0.000',
      accountFundingUsd:funded ? '0.00974433' : '0',firstReceipt:first,feeBudgetTon:'0.005',estimatedDebitUsd:funded?'0.13':'0.12',usdPerTon:'10',usdPerUsdt:'1',rateSource:'test_sheet',expiresAt:Date.now()+30000,
    }}));
  await openExternal();
  await selectAsset('USDT');
  fireEvent.change(screen.getByLabelText('External receiving address'), {target:{value:wallet}});
  fireEvent.change(screen.getByLabelText('Withdrawal amount'), {target:{value:'0.15'}});
  fireEvent.click(screen.getByRole('button',{name:'Preview USDT withdrawal'}));
  expect(await screen.findByText('0.1 USDT')).toBeVisible();
  expect(screen.getByText('Estimated network fee').nextElementSibling).toHaveTextContent('0.002771942 TON');
  if (funded) expect(screen.getByText(/Additional TON stored/).nextElementSibling).toHaveTextContent('0.000974433 TON · $0.00974433');
  else expect(screen.queryByText(/Additional TON stored/)).toBeNull();
  expect(screen.getByText('1 USDT = $1')).toBeVisible();
  expect(screen.queryByRole('button',{name:'Confirm and hold USD'})).toBeNull();
  expect(request.mock.calls.filter(c=>c[2]?.method==='POST').map(c=>c[0])).toEqual(['/v1/user/withdrawals/ton-usdt-preview']);
});

it.each([
  { receipt: 'first', funding: '0.000974433', usd: '0.00974433', label: /Additional TON stored/ },
  { receipt: 'existing', funding: '0.000002352', usd: '0.00002352', label: /TON added to the receiving/ },
  { receipt: 'first', funding: '0', usd: '0', label: /Additional TON stored/ },
])('reserves the USD budget for a Jetton order with $receipt receipt and $funding TON funding', async ({receipt, funding, usd, label}) => {
  const master = '0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e';
  const assetId = 'ton-testnet:usdt:' + master;
  const wallet = '0:0a8aa130219132959f7fe5096918597273462b12d12a2c51175844263b285e53';
  const storageFundingRule = 'a05_ton_usdt_success_v1';
  const failureFeeRule = 'a05_ton_usdt_failure_v1';
  vi.mocked(nativeCatalog.get).mockResolvedValue({ value: null });
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) => {
    if (url.endsWith('/withdrawal-channel')) return decode({ data: { available: false, minUsd: '0.01', maxUsd: '5', tonPreviewEnabled: true, tonUsdtPreviewEnabled: true, tonUsdtEnabled: true } });
    return decode({ data: {
      idx, assetId, recipient: wallet, totalUsd: '0.15', netQuantity: '0.1', feeQuantity: '0.005', feeUsd: '0.05',
      usdPerCoin: '1', gasUsdPerCoin: '10', rateSource: 'test_sheet', estimatedFeeQuantity: '0.00277',
      estimatedDebitUsd: funding === '0.000974433' ? '0.13' : '0.12', estimatedStorageTon: funding, estimatedStorageUsd: usd,
      tonRecipientState: 'active', jettonReceipt: receipt, storageFundingRule, failureFeeRule, expiresAt: Date.now() + 30000,
      status: url.endsWith('/confirm') ? 'ready' : url.endsWith('/cancel') ? 'cancelled' : 'quoted',
    } });
  });
  await openExternal();
  expect(screen.getByRole('button', { name: 'Asset USDT' })).toBeEnabled();
  fireEvent.change(screen.getByLabelText('External receiving address'), { target: { value: wallet } });
  fireEvent.change(screen.getByLabelText('Withdrawal amount'), { target: { value: '0.15' } });
  fireEvent.click(screen.getByRole('button', { name: 'Get withdrawal quote' }));
  const confirm = await screen.findByRole('button', { name: 'Confirm and hold USD' });
  expect(screen.getByText('0.1 USDT')).toBeVisible();
  expect(screen.getByText('0.00277 TON')).toBeVisible();
  expect(screen.getByText(master)).toBeVisible();
  if (funding === '0') {
    expect(screen.queryByText(label)).toBeNull();
    expect(screen.queryByText(/Any TON actually added/)).toBeNull();
  } else {
    expect(screen.getByText(label).nextElementSibling).toHaveTextContent(funding + ' TON · $' + usd);
    expect(screen.getByText(/Any TON actually added/)).toBeVisible();
  }
  expect(screen.getByText(/An ordinary failure costs only the actual fee, up to 0.005 TON/)).toBeVisible();
  fireEvent.click(confirm);
  fireEvent.click(await screen.findByRole('button', { name: 'Cancel and release USD' }));
  expect(await screen.findByText(/Cancelled.*USD released/i)).toBeVisible();
  expect(request.mock.calls.find(c => c[0].endsWith('/confirm'))?.[2]?.body).toEqual({ storageFundingRule, failureFeeRule });
});

it('restores a finalized Jetton withdrawal and shows the receipt, actual storage and returned USD', async () => {
  const receipt = '2'.repeat(64);
  vi.mocked(nativeCatalog.get).mockResolvedValue({value: idx});
  vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) =>
    decode({data: url.endsWith('/withdrawal-channel') ? {available: false} : {
      idx, assetId: 'ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e', recipient: '0:' + '3'.repeat(64),
      totalUsd: '0.07', feeQuantity: '0.005', netQuantity: '0.02', feeUsd: '0.05', usdPerCoin: '1', gasUsdPerCoin: '10',
      estimatedFeeQuantity: '0.002771941', estimatedStorageTon: '0.000974433', estimatedStorageUsd: '0.00974433', estimatedDebitUsd: '0.05',
      jettonReceipt: 'first', tonRecipientState: 'nonexist', storageFundingRule: 'a05_ton_usdt_success_v1',
      rateSource: 'test_sheet', status: 'completed', expiresAt: 1, txSignature: '1'.repeat(64), tonReceiptHash: receipt,
      actualStorageTon: '0.000974433', actualStorageUsd: '0.00974433', actualFeeQuantity: '0.002769808', chargedUsd: '0.05', returnedUsd: '0.02',
    }}));
  await open();
  fireEvent.click(await screen.findByRole('button', {name: 'Check original withdrawal'}));
  expect(await screen.findByText('0.02 USDT')).toBeVisible();
  expect(screen.getByText('TON added to the receiving token account').nextElementSibling).toHaveTextContent('0.000974433 TON');
  expect(screen.getByText('Returned to USD balance').nextElementSibling).toHaveTextContent('$0.02');
  expect(screen.getByRole('link', {name: receipt})).toHaveAttribute('href', 'https://testnet.tonviewer.com/transaction/' + receipt);
  expect(screen.getAllByRole('link')).toHaveLength(1);
});

it('restores a legacy failed Jetton withdrawal with its full USD refund', async () => {
  const hash = '4'.repeat(64);
  vi.mocked(nativeCatalog.get).mockResolvedValue({value: idx});
  vi.spyOn(client, 'userRequest').mockImplementation(async (url, decode) =>
    decode({data: url.endsWith('/withdrawal-channel') ? {available: false} : {
      idx, assetId: 'ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e',
      recipient: '0:' + '3'.repeat(64), tonRecipientState: 'active', jettonReceipt: 'first', storageFundingRule: 'a05_ton_usdt_success_v1',
      netQuantity: '0.02', estimatedFeeQuantity: '0.00037', estimatedStorageTon: '0.000002352', estimatedStorageUsd: '0.0002352',
      totalUsd: '0.07', feeQuantity: '0.0005', feeUsd: '0.05', estimatedDebitUsd: '0.05', usdPerCoin: '1', gasUsdPerCoin: '100',
      rateSource: 'test_sheet', expiresAt: 1, status: 'failed', txSignature: '1'.repeat(64), tonReceiptHash: hash,
      failureSlot: 101318887, failureDecision: 'no_charge', failureActualFeeQuantity: '0.000374215', failureActualFeeUsd: '0.0374215',
      failureUserFeeUsd: '0.00', failureHeldUsd: '0.00', failurePlatformCostUsd: '0.0374215', failureReturnedUsd: '0.07',
    }}));
  await open();
  fireEvent.click(await screen.findByRole('button', {name: 'Check original withdrawal'}));
  expect(await screen.findByText('0 USDT')).toBeVisible();
  expect(screen.getByText('Returned to USD balance').nextElementSibling).toHaveTextContent('$0.07');
  expect(screen.getByText('Fee charged to you').nextElementSibling).toHaveTextContent('$0.00');
  expect(screen.getByRole('link', {name: hash})).toHaveAttribute('href', 'https://testnet.tonviewer.com/transaction/' + hash);
  expect(screen.queryByText(/Additional TON stored/)).toBeNull();
});

const withdrawalLimits = { available: true, minUsd: '0.10', maxUsd: '25.01', baseEthPreviewEnabled: true, baseEthEnabled: true };
const solQuote = () => ({
  idx, assetId: 'solana-devnet:sol', recipient, totalUsd: '5.00', feeQuantity: '0.000005', feeUsd: '0.0005',
  netQuantity: '0.049995', usdPerCoin: '100', rateSource: 'test_sheet', expiresAt: Date.now() + 30_000,
  status: 'quoted', failureFeeRule: 'a05_sol_failure_v1',
});
function localCatalog() {
  const wallet = { walletId: 'local', name: 'Wallet A', state: 'ready', backedUp: true, scheme: 'bip39', tonVersion: 'v5r1',
    createdAt: '2026-10-10T00:00:00Z', accounts: [{ network: 'solana', path: 'test', address: recipient }] };
  vi.mocked(nativeCatalog.get).mockImplementation(async ({ key }) => ({
    value: key.includes('wallet-catalog') ? JSON.stringify({ version: 1, items: [wallet] }) : null,
  }));
}
it('uses available USD, not held USD, caps Max at the channel limit and never inserts zero while loading', async () => {
  vi.mocked(nativeCatalog.get).mockResolvedValue({ value: null });
  let finish!: (rows: ReturnType<typeof usd>) => void;
  vi.mocked(balances.getBalances).mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (_, decode) => decode({ data: withdrawalLimits }));
  await openExternal();
  const input = screen.getByLabelText('Withdrawal amount');
  const max = screen.getByRole('button', { name: 'Max' });
  expect(max).toBeDisabled();
  expect(input).toHaveValue('');
  await act(async () => finish([{ ...usd('5.17')[0]!, heldBalance: '60.00', totalBalance: '65.17' }]));
  fireEvent.click(max);
  expect(input).toHaveValue('5.17');
  fireEvent.change(screen.getByLabelText('External receiving address'), { target: { value: recipient } });
  fireEvent.change(input, { target: { value: '5.18' } });
  expect(screen.getByRole('alert')).toHaveTextContent('Insufficient balance');
  expect(screen.getByRole('button', { name: 'Get withdrawal quote' })).toBeDisabled();
  vi.mocked(balances.getBalances).mockResolvedValue(usd('200.30'));
  fireEvent.click(screen.getByRole('button', { name: appResources.en.refreshBalances }));
  await screen.findByText('200.30 USD');
  fireEvent.click(max);
  expect(input).toHaveValue('25.01');
  expect(request).toHaveBeenCalledOnce();
});
it('keeps the external draft when the local address changes by network and never substitutes an external recipient', async () => {
  localCatalog();
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (path, decode) =>
    decode({ data: path.endsWith('/withdrawal-channel') ? withdrawalLimits : solQuote() }));
  await open();
  expect(await screen.findByText(recipient)).toBeVisible();
  fireEvent.change(screen.getByLabelText('Withdrawal amount'), { target: { value: '5' } });
  const method = (name: string) => fireEvent.click(screen.getByRole('radio', { name }));
  method('External address');
  const external = '0x' + 'b'.repeat(40);
  fireEvent.change(screen.getByLabelText('External receiving address'), { target: { value: external } });
  method('Managed wallet');
  async function network(name: RegExp) {
    fireEvent.click(screen.getByRole('button', { name: /^Chain / }));
    const dialog = await screen.findByRole('dialog');
    fireEvent.click(within(dialog).getByRole('button', { name }));
  }
  await network(/Base Sepolia/);
  expect(await screen.findByText(/No receiving address/)).toBeVisible();
  expect(screen.getByRole('button', { name: 'Get withdrawal quote' })).toBeDisabled();
  method('External address');
  expect(screen.getByLabelText('External receiving address')).toHaveValue(external);
  expect(screen.getByLabelText('Withdrawal amount')).toHaveValue('5');
  method('Managed wallet');
  await network(/Solana Devnet/);
  await screen.findByText(recipient);
  fireEvent.click(screen.getByRole('button', { name: 'Get withdrawal quote' }));
  await screen.findByRole('heading', { name: 'Confirm withdrawal' });
  expect(request.mock.calls.at(-1)?.[2]?.body).toEqual({ assetId: 'solana-devnet:sol', recipient, totalUsd: '5' });
  expect(screen.queryByRole('button', { name: 'Choose payment wallet' })).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Back' }));
  expect(await screen.findByLabelText('Withdrawal amount')).toHaveValue('5');
  method('External address');
  expect(screen.getByLabelText('External receiving address')).toHaveValue(external);
});
it('shows both sets of terms after a released requote and never confirms the replacement automatically', async () => {
  vi.mocked(nativeCatalog.get).mockResolvedValue({ value: idx });
  const prior = { ...solQuote(), status: 'requote' };
  const next = { ...solQuote(), idx: '09876543210987654', feeQuantity: '0.00001', feeUsd: '0.001', netQuantity: '0.04999' };
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (path, decode) =>
    decode({ data: path.endsWith('/withdrawal-channel') ? withdrawalLimits : path.endsWith('/quote') ? next : prior }));
  await open();
  fireEvent.click(await screen.findByRole('button', { name: 'Check original withdrawal' }));
  expect(await screen.findByText('5.00 USD is available again')).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'Start a new quote' }));
  expect(await screen.findByLabelText('External receiving address')).toHaveValue(recipient);
  fireEvent.click(screen.getByRole('button', { name: 'Get withdrawal quote' }));
  const table = await screen.findByRole('table');
  expect(table).toHaveTextContent('0.049995 SOL');
  expect(table).toHaveTextContent('0.04999 SOL');
  expect(table).toHaveTextContent('$0.0005');
  expect(table).toHaveTextContent('$0.001');
  expect(screen.getByRole('button', { name: 'Confirm and hold USD' })).toBeEnabled();
  expect(request.mock.calls.filter(r => r[2]?.method === 'POST').map(r => r[0])).toEqual(['/v1/user/withdrawals/quote']);
});
it('does not prefill a recovered address on another network when the original channel is gone', async () => {
  vi.mocked(nativeCatalog.get).mockResolvedValue({ value: idx });
  const prior = { ...solQuote(), status: 'requote' };
  vi.spyOn(client, 'userRequest').mockImplementation(async (path, decode) =>
    decode({ data: path.endsWith('/withdrawal-channel') ? { ...withdrawalLimits, available: false } : prior }));
  await open();
  fireEvent.click(await screen.findByRole('button', { name: 'Check original withdrawal' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Start a new quote' }));
  expect(await screen.findByLabelText('External receiving address')).toHaveValue('');
  expect(screen.getByLabelText('Withdrawal amount')).toHaveValue('5.00');
  expect(screen.getByRole('button', { name: 'Get withdrawal quote' })).toBeDisabled();
});
it('expires an unsubmitted quote on return to the app without making a second order', async () => {
  localCatalog();
  const quote = solQuote();
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (path, decode) =>
    decode({ data: path.endsWith('/withdrawal-channel') ? withdrawalLimits : quote }));
  await open();
  await screen.findByText(recipient);
  fireEvent.change(screen.getByLabelText('Withdrawal amount'), { target: { value: '5' } });
  fireEvent.click(screen.getByRole('button', { name: 'Get withdrawal quote' }));
  const confirm = await screen.findByRole('button', { name: 'Confirm and hold USD' });
  vi.spyOn(Date, 'now').mockReturnValue(quote.expiresAt + 1);
  act(() => { document.dispatchEvent(new Event('visibilitychange')); });
  expect(confirm).toBeDisabled();
  expect(screen.getByText(/Quote expired/)).toBeVisible();
  expect(request.mock.calls.filter(r => r[2]?.method === 'POST')).toHaveLength(1);
});

it('refreshes available USD after a definite hold rejection and prevents another over-budget confirmation', async () => {
  localCatalog();
  vi.mocked(balances.getBalances).mockResolvedValueOnce(usd('10.00')).mockResolvedValue(usd('4.99'));
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (path, decode) => {
    if (path.endsWith('/confirm')) throw new ApiError('business', 422, 'INSUFFICIENT_BALANCE');
    return decode({ data: path.endsWith('/withdrawal-channel') ? withdrawalLimits : solQuote() });
  });
  await open();
  await screen.findByText(recipient);
  fireEvent.change(screen.getByLabelText('Withdrawal amount'), { target: { value: '5' } });
  fireEvent.click(screen.getByRole('button', { name: 'Get withdrawal quote' }));
  const confirm = await screen.findByRole('button', { name: 'Confirm and hold USD' });
  fireEvent.click(confirm);
  expect(await screen.findByText('4.99 USD')).toBeVisible();
  expect(confirm).toBeDisabled();
  expect(screen.queryByText('Withdrawal result pending')).toBeNull();
  expect(request.mock.calls.filter(r => r[0].endsWith('/confirm'))).toHaveLength(1);
});
