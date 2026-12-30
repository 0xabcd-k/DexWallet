import jettonDeposit from '../../../backend/logic/chainreceipt/testdata/ton-self-deposit-jetton-repeat.json';
import { MemoryRouter } from 'react-router';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import { afterEach, expect, it, vi } from 'vitest';
import type { ChainNetwork, DepositQuoteData } from '../../packages/api-contract/src/platform';
import * as client from '../../apps/user/src/api/account';
import * as catalog from '../../apps/user/src/app/native/chain-assets/api';
import * as walletSource from '../../apps/user/src/app/native/chain-assets/use-wallets';
import { previewDeposit } from '../../apps/user/src/app/native/chain-transfer/deposit';
import AppDeposits, { BeneficiaryDeposit, DepositEstimate } from '../../apps/user/src/view/chain-transfer/deposit';
import * as baseOrders from '../../apps/user/src/app/native/chain-transfer/base-deposit';
import { BaseDepositOrder, LastBaseDeposit } from '../../apps/user/src/view/chain-transfer/base-deposit';
import { BeneficiaryPaymentHistory } from '../../apps/user/src/view/chain-transfer/beneficiary-payments';
import { TonDepositOrder } from '../../apps/user/src/view/chain-transfer/ton-deposit';
import { LastSolDeposit } from '../../apps/user/src/view/chain-transfer/sol-deposit';
import { nativeCatalog } from '../../apps/user/src/app/native/local-wallet/bridge';
import { appResources } from '../../apps/user/src/locales';

vi.mock('../../apps/user/src/app/native/local-wallet/bridge', async (load) => ({
  ...await load<typeof import('../../apps/user/src/app/native/local-wallet/bridge')>(),
  nativeCatalog: { get: vi.fn().mockResolvedValue({ value: null }), set: vi.fn().mockResolvedValue(undefined) },
}));

const network: ChainNetwork = { id: 'base-sepolia', family: 'base', enabled: false, testnet: true, assets: [
  { id: 'base-sepolia:eth', symbol: 'ETH', contract: '', decimals: 18, origin: 'native', depositPreview: true },
  { id: 'base-sepolia:usdc', symbol: 'USDC', contract: 'test-usdc', decimals: 6, origin: 'issuer', depositPreview: true },
] };
const quote = (now = Date.now()): DepositQuoteData => ({ assetId: 'base-sepolia:usdc', targetUsd: '10.00', usdPerCoin: '0.98',
  payQuantity: '10.408164', gasAssetId: 'base-sepolia:eth', estimatedGas: '0.0001', gasUsd: '0.2', netUsd: '10.00',
  rateVersion: 'test-1', rateSource: 'kraken', asOf: now - 10000, quotedAt: now, expiresAt: now + 30000, canSubmit: false });
afterEach(() => vi.restoreAllMocks());
async function open() {
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><AppDeposits userIdx="uid123" open onClose={() => {}}/></I18nextProvider>);
}
it('shows only quoted test assets, ties results to the current input and expires a displayed estimate', async () => {
  const unavailable = { ...network.assets[1]!, id: 'base-sepolia:usdt', symbol: 'USDT', depositPreview: false };
  vi.spyOn(catalog, 'getCatalog').mockResolvedValue([{ ...network, assets: [...network.assets, unavailable] }]);
  let finish!: () => void;
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (_path, decode) => {
    await new Promise<void>(done => { finish = done; });
    return decode({ data: quote() });
  });
  await open();
  const asset = await screen.findByLabelText('Asset');
  expect(screen.getByRole('heading', { name: 'Top up USD' })).toBeInTheDocument();
  expect(screen.getByRole('option', { name: /USDT/ })).toBeDisabled();
  fireEvent.change(asset, { target: { value: 'base-sepolia:usdc' } });
  const amount = screen.getByLabelText('Target USD credit ($)');
  const submit = () => screen.getByRole('button', { name: 'Get estimate' });
  expect(submit()).toBeDisabled();
  fireEvent.change(amount, { target: { value: '0.001' } });
  expect(submit()).toBeDisabled();
  expect(screen.getByRole('alert')).toHaveTextContent('up to two decimals');
  expect(request).not.toHaveBeenCalled();
  fireEvent.change(amount, { target: { value: '10' } });
  fireEvent.click(submit());
  expect(request.mock.calls[0]?.[2]).toMatchObject({ body: { assetId: 'base-sepolia:usdc', targetUsd: '10' } });
  fireEvent.change(amount, { target: { value: '12' } });
  await act(async () => { finish(); });
  expect(screen.queryByText('10.408164 USDC')).toBeNull();
  fireEvent.change(amount, { target: { value: '10' } });
  fireEvent.click(submit()); await act(async () => { finish(); });
  expect(await screen.findByText('10.408164 USDC')).toBeInTheDocument();
  expect(screen.getByText('0.0001 ETH · $0.2')).toBeInTheDocument();
  expect(screen.getByText('$10.00')).toBeInTheDocument();
  expect(screen.getByText(/Kraken spot market/)).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Confirm payment' })).toBeNull();
  const later = Date.now() + 31000;
  vi.spyOn(Date, 'now').mockReturnValue(later);
  act(() => { document.dispatchEvent(new Event('visibilitychange')); });
  expect(await screen.findByText('Estimate expired. Request a new estimate.')).toBeInTheDocument();
  expect(screen.queryByText('10.408164 USDC')).toBeNull();
});
it('rejects a beneficiary quote that spends over budget, charges gas twice, or understates the transfer', async () => {
  const native = network.assets[0]!, asset = { ...network.assets[1]!, contract: '0x036CbD53842c5426634e7929541eC2318f3dCF7e' };
  const beneficiaryIdx = '01234567890123456';
  const terms = { ...quote(), beneficiaryIdx, grossUsd: '10.00', usdPerCoin: '1', payQuantity: '10', gasUsd: '1', targetUsd: '9.00', netUsd: '9.00' };
  const request = vi.spyOn(client, 'userRequest');
  for (const changes of [{ grossUsd: undefined }, { payQuantity: '10.000001' }, { payQuantity: '9.999999' }, { targetUsd: '8.00', netUsd: '8.00' }]) {
    request.mockImplementationOnce(async (_, decode) => decode({ data: { ...terms, ...changes } }));
    await expect(previewDeposit(asset, native, '10', new AbortController().signal, undefined, beneficiaryIdx)).rejects.toThrow('Invalid test deposit estimate');
  }
  request.mockImplementationOnce(async (_, decode) => decode({ data: terms }));
  await expect(previewDeposit(asset, native, '10', new AbortController().signal, undefined, beneficiaryIdx)).resolves.toMatchObject({ netUsd: '9.00' });
});

it('shows a retryable empty state when the server has no current test sheet', async () => {
  const list = vi.spyOn(catalog, 'getCatalog').mockResolvedValue([]);
  await open();
  expect(await screen.findByText('No current rates are available for a testnet deposit.')).toBeInTheDocument();
  expect(screen.queryByRole('combobox')).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
  await waitFor(() => expect(list).toHaveBeenCalledTimes(2));
});

it('prices only the selected Solana wallet and discards the result on wallet change', async () => {
  const sol = { id: 'solana-devnet:sol', symbol: 'SOL', contract: '', decimals: 9, origin: 'native' as const, depositPreview: true };
  vi.spyOn(catalog, 'getCatalog').mockResolvedValue([{ id: 'solana-devnet', family: 'solana', enabled: true, testnet: true, assets: [sol] }]);
  const a = '9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf', b = '7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5';
  vi.spyOn(walletSource, 'useViewingWallets').mockReturnValue({
    wallets: [a, b].map((address, i) => ({ id: address, name: 'Wallet ' + (i + 1), source: 'local', accounts: [{ network: 'solana', address }] })),
    loading: false, error: undefined, connectionError: false, refresh: vi.fn(),
  });
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (_path, decode, options) => {
    const walletAddress = (options?.body as { walletAddress?: string }).walletAddress;
    const now = Date.now();
    return decode({ data: { ...quote(), assetId: sol.id, gasAssetId: sol.id, usdPerCoin: '100', walletFeePreview: true,
      quotedAt: now, expiresAt: now + 30000, payQuantity: walletAddress ? '0.100012345' : '0.101',
      estimatedGas: walletAddress ? '0.000012345' : '0.001', gasUsd: walletAddress ? '0.0012345' : '0.1',
      ...(walletAddress ? { walletAddress: a, messageSha256: 'a'.repeat(64) } : {}),
    } });
  });
  await open();
  fireEvent.change(await screen.findByLabelText('Target USD credit ($)'), { target: { value: '10' } });
  fireEvent.click(screen.getByRole('button', { name: 'Get estimate' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Choose payment wallet' }));
  expect(screen.getByText(/Estimated 0.101 SOL/)).toBeInTheDocument();
  expect(within(screen.getByRole('region', { name: 'Choose payment wallet' })).getByText(/To your USD balance · uid123/)).toBeInTheDocument();
  fireEvent.click(screen.getByRole('button', { name: /Wallet 1/ }));
  const apply = () => screen.getByRole('button', { name: 'Use built-in wallet' });
  expect(request).toHaveBeenCalledTimes(1);
  fireEvent.click(apply());
  expect(await screen.findByText('0.100012345 SOL')).toBeInTheDocument();
  expect(request.mock.calls[1]?.[2]).toMatchObject({ body: { walletAddress: a } });
  fireEvent.click(screen.getByRole('button', { name: 'Change wallet' }));
  const search = screen.getByRole('searchbox', { name: 'Search wallets' });
  fireEvent.change(search, { target: { value: 'unknown' } });
  expect(screen.getByText('No matching wallet')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: /Use built-in/ })).toBeNull();
  fireEvent.change(search, { target: { value: b.slice(-7) } });
  fireEvent.click(screen.getByRole('button', { name: /Wallet 2/ }));
  expect(screen.queryByText('0.100012345 SOL')).toBeNull();
  expect(request).toHaveBeenCalledTimes(2);
  fireEvent.click(apply());
  expect(await screen.findByRole('alert')).toBeInTheDocument();
  expect(request.mock.calls[2]?.[2]).toMatchObject({ body: { walletAddress: b } });
  expect(screen.queryByText('0.100012345 SOL')).toBeNull();
});

const testMint = '2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5';
const usdc = { id: 'solana-devnet:usdc', symbol: 'USDC', contract: '4zMMC9srt5Ri5X14GAgXhaHii3GnPAEERYPJgZJDncDU', rate: '1', pay: '0.011' };
const usdt = { id: 'solana-devnet:usdt:' + testMint, symbol: 'USDT', contract: testMint, rate: '0.98', pay: '0.011225' };
it.each([
  { ...usdc, funding: '0', usd: '0' }, { ...usdc, funding: '0.00148844', usd: '0.148844' },
  { ...usdt, funding: '0', usd: '0' }, { ...usdt, funding: '0.00148844', usd: '0.148844' },
])('shows $funding SOL of platform account funding separately from the $symbol total', async ({ symbol, id, contract, rate, pay, funding, usd }) => {
  const native = { ...network.assets[0]!, id: 'solana-devnet:sol', symbol: 'SOL', decimals: 9 };
  const asset = { ...network.assets[1]!, id, symbol, contract, origin: symbol === 'USDT' ? 'test_fixture' as const : 'issuer' as const };
  const wallet = '9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf';
  const result = { ...quote(), assetId: asset.id, gasAssetId: native.id, usdPerCoin: rate, targetUsd: '0.01', netUsd: '0.01',
    estimatedGas: '0.00001', gasUsd: '0.001', payQuantity: pay, walletAddress: wallet, walletFeePreview: true, messageSha256: 'a'.repeat(64) };
  vi.spyOn(client, 'userRequest').mockImplementationOnce(async (_path, decode) =>
    decode({ data: { ...result, accountFunding: funding, accountFundingUsd: usd, quoteIdx: '1'.repeat(32),
      maxGas: result.estimatedGas, solOrderIdx: '2'.repeat(32), solRecipient: '5ZAhXYgaYEZ9UgH8KKFdncPjA4NBq2c1VbefvBd3Dgif',
      solFeePayer: 'DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN' } })).mockImplementationOnce(async (_path, decode) =>
    decode({ data: result })).mockImplementationOnce(async (_path, decode) =>
    decode({ data: { ...result, accountFunding: funding, accountFundingUsd: usd, assetId: id + '-other' } }));
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><DepositEstimate asset={asset} native={native} target="0.01" walletAddress={wallet}/></I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Get network fee for this wallet' }));
  expect(await screen.findByText(`${funding} SOL · $${usd}`)).toBeInTheDocument();
  expect(screen.getByText('0.00001 SOL · $0.001')).toBeInTheDocument();
  expect(screen.getByText(`1 ${symbol} = $${rate}`)).toBeInTheDocument();
  expect(screen.getByText(`${pay} ${symbol}`)).toBeInTheDocument();
  const retry = () => previewDeposit(asset, native, '0.01', new AbortController().signal, wallet);
  await expect(retry()).rejects.toThrow('Invalid test deposit estimate'); // Missing account funding
  await expect(retry()).rejects.toThrow('Invalid test deposit estimate'); // Another asset's quote
});

it.each([
  { asset: network.assets[0]!, pay: '0.0051', rate: '2000' },
  { asset: network.assets[1]!, pay: '10.408164', rate: '0.98' },
])('shows the selected Base $asset.symbol pre-signing fee and requires a fee block', async ({ asset, pay, rate }) => {
  const response = () => ({ ...quote(), assetId: asset.id, usdPerCoin: rate, payQuantity: pay, walletFeePreview: true });
  const wallet = '0xecd14F7586f5053CECae148Ae26309C2277D86A8';
  vi.spyOn(catalog, 'getCatalog').mockResolvedValue([{ ...network, enabled: true }]);
  vi.spyOn(walletSource, 'useViewingWallets').mockReturnValue({
    wallets: [{ id: 'local-base', name: 'Base wallet', source: 'local', accounts: [{ network: 'base', address: wallet }] }],
    loading: false, error: undefined, connectionError: false, refresh: vi.fn(),
  });
  const block = '0x' + 'b'.repeat(64);
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (_path, decode, options) => {
    const { walletAddress } = options?.body as { walletAddress?: string };
    return decode({ data: { ...response(), ...(walletAddress ? { walletAddress, feeBlockHash: block } : {}) } });
  });
  await open();
  fireEvent.change(await screen.findByLabelText('Asset'), { target: { value: asset.id } });
  fireEvent.change(screen.getByLabelText('Target USD credit ($)'), { target: { value: '10' } });
  fireEvent.click(screen.getByRole('button', { name: 'Get estimate' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Choose payment wallet' }));
  expect(!!screen.queryByText(/account already upgraded/)).toBe(asset.symbol === 'ETH');
  fireEvent.click(screen.getByRole('button', { name: /Base wallet/ }));
  fireEvent.click(screen.getByRole('button', { name: 'Use built-in wallet' }));
  expect(await screen.findByText('Estimated network fee before signing (included in total)')).toBeInTheDocument();
  expect(screen.getByText(`${pay} ${asset.symbol}`)).toBeInTheDocument();
  expect(request.mock.calls[1]?.[2]).toMatchObject({ body: { assetId: asset.id, walletAddress: wallet } });
  expect(screen.queryByRole('button', { name: 'Confirm payment' })).toBeNull();
  request.mockImplementationOnce(async (_path, decode) => decode({ data: {
    ...response(), walletAddress: wallet, messageSha256: 'a'.repeat(64),
  } }));
  await expect(previewDeposit(asset, network.assets[0]!, '10', new AbortController().signal, wallet)).rejects.toThrow('Invalid test deposit estimate');
});

it.each(['TRX', 'USDT'])('validates delegated Nile resources in the %s wallet estimate', async symbol => {
  const trx = { id: 'tron-nile:trx', symbol: 'TRX', origin: 'native' as const, contract: '', decimals: 6, depositPreview: true };
  const contract = 'TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn';
  const token = { ...trx, id: 'tron-nile:usdt:' + contract, symbol: 'USDT', origin: 'test_fixture' as const, contract };
  const isToken = symbol === 'USDT';
  const asset = isToken ? token : trx;
  const wallet = 'TDHZum2JgP2ZgfnveW9f3VM3UjaafdJXio';
  vi.spyOn(catalog, 'getCatalog').mockResolvedValue([{ id: 'tron-nile', family: 'tron', enabled: true, testnet: true, assets: [trx, token] }]);
  vi.spyOn(walletSource, 'useViewingWallets').mockReturnValue({
    wallets: [{ id: 'nile', name: 'Nile wallet', source: 'local', accounts: [{ network: 'tron', address: wallet }] }],
    loading: false, error: undefined, connectionError: false, refresh: vi.fn(),
  });
  const estimate = () => ({ ...quote(), assetId: asset.id, gasAssetId: trx.id, rateSource: 'test_sheet', targetUsd: '0.01', usdPerCoin: isToken ? '1' : '10', payQuantity: isToken ? '0.01' : '0.001',
    netUsd: '0.01', estimatedGas: '0', gasUsd: '0', walletFeePreview: true });
  const evidence = { walletAddress: wallet, messageSha256: 'a'.repeat(64), delegatedBandwidth: isToken ? 345 : 266, ...(isToken ? { delegatedEnergy: 14650 } : {}) };
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (_path, decode, options) => {
    const { walletAddress } = options?.body as { walletAddress?: string };
    return decode({ data: { ...estimate(), ...(walletAddress ? evidence : {}) } });
  });
  await open();
  fireEvent.change(await screen.findByLabelText('Asset'), { target: { value: asset.id } });
  fireEvent.change(await screen.findByLabelText('Target USD credit ($)'), { target: { value: '0.01' } });
  fireEvent.click(screen.getByRole('button', { name: 'Get estimate' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Choose payment wallet' }));
  fireEvent.click(screen.getByRole('button', { name: /Nile wallet/ }));
  fireEvent.click(screen.getByRole('button', { name: 'Use built-in wallet' }));
  expect(await screen.findByText('Estimated platform-delegated bandwidth (points)')).toBeInTheDocument();
  expect(screen.getByText(String(evidence.delegatedBandwidth))).toBeInTheDocument();
  expect(screen.getByText('0 TRX · $0')).toBeInTheDocument();
  expect(screen.getByText(isToken ? '0.01 USDT' : '0.001 TRX')).toBeInTheDocument();
  expect(!!screen.queryByText('Estimated platform-delegated Energy (units)')).toBe(isToken);
  if (isToken) expect(screen.getByText('14650')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Confirm payment' })).toBeNull();
  for (const change of [{ delegatedBandwidth: undefined }, { delegatedBandwidth: 0 }, { estimatedGas: '1' }, { messageSha256: '' }, { delegatedEnergy: isToken ? undefined : 100 }, { delegatedEnergy: 0 }]) {
    request.mockImplementationOnce(async (_path, decode) => decode({ data: { ...estimate(), ...evidence, ...change } }));
    await expect(previewDeposit(asset, trx, '0.01', new AbortController().signal, wallet)).rejects.toThrow('Invalid test deposit estimate');
  }
});

it('shows the W5 relay advance and remainder separately from the fee included in the TON payment', async () => {
  const ton = { id: 'ton-testnet:ton', symbol: 'TON', origin: 'native' as const, contract: '', decimals: 9, depositPreview: true };
  const wallet = '0:a393a594688a53f6138d88f3447a8991093cc387f0463d0acd955289fadbef7a';
  vi.spyOn(catalog, 'getCatalog').mockResolvedValue([{ id: 'ton-testnet', family: 'ton', enabled: true, testnet: true, assets: [ton] }]);
  vi.spyOn(walletSource, 'useViewingWallets').mockReturnValue({
    wallets: [{ id: 'w5', name: 'Tonkeeper testnet', source: 'external', accounts: [{ network: 'ton-testnet', address: wallet }] }],
    loading: false, error: undefined, connectionError: false, refresh: vi.fn(),
  });
  const base = { ...quote(), assetId: ton.id, gasAssetId: ton.id, targetUsd: '0.01', netUsd: '0.01', usdPerCoin: '1',
    payQuantity: '0.011246787', estimatedGas: '0.001246787', gasUsd: '0.001246787', walletFeePreview: true };
  const evidence = { walletAddress: wallet, emulatedMessageHash: 'a'.repeat(64), relayAttached: '0.003', relaySurplus: '0.002500974' };
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (_path, decode, options) =>
    decode({ data: { ...base, ...((options?.body as { walletAddress?: string }).walletAddress ? evidence : {}) } }));
  await open();
  fireEvent.change(await screen.findByLabelText('Target USD credit ($)'), { target: { value: '0.01' } });
  fireEvent.click(screen.getByRole('button', { name: 'Get estimate' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Choose payment wallet' }));
  fireEvent.click(screen.getByRole('button', { name: /Tonkeeper testnet/ }));
  fireEvent.click(screen.getByRole('button', { name: 'Use external wallet' }));
  expect(await screen.findByText('0.011246787 TON')).toBeInTheDocument();
  expect(screen.getByText('0.001246787 TON · $0.001246787')).toBeInTheDocument();
  expect(screen.getByText('0.003 TON')).toBeInTheDocument();
  expect(screen.getByText('0.002500974 TON')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Confirm payment' })).toBeNull();
  for (const change of [{ emulatedMessageHash: '' }, { relayAttached: undefined }, { relaySurplus: '0.004' }, { estimatedGas: '0' }, { messageSha256: 'b'.repeat(64) }]) {
    request.mockImplementationOnce(async (_path, decode) => decode({ data: { ...base, ...evidence, ...change } }));
    await expect(previewDeposit(ton, ton, '0.01', new AbortController().signal, wallet)).rejects.toThrow('Invalid test deposit estimate');
  }
});

it('quotes TON test USDT in token units and keeps refund and wallet reserve outside the network fee', async () => {
  const ton = { id: 'ton-testnet:ton', symbol: 'TON', origin: 'native' as const, contract: '', decimals: 9, depositPreview: true };
  const master = '0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e';
  const asset = { id: 'ton-testnet:usdt:' + master, symbol: 'USDT', origin: 'test_fixture' as const, contract: master, decimals: 6, depositPreview: true };
  const wallet = '0:a393a594688a53f6138d88f3447a8991093cc387f0463d0acd955289fadbef7a';
  const result = { ...quote(), assetId: asset.id, gasAssetId: ton.id, targetUsd: '0.01', netUsd: '0.01', usdPerCoin: '0.98',
    payQuantity: '0.017483', estimatedGas: '0.003581839', gasUsd: '0.007163678', tonSenderPaidGas: '0.000015298', walletFeePreview: true, walletAddress: wallet,
    emulatedMessageHash: 'a'.repeat(64), relayAttached: '0.050492631', relaySurplus: '0.000000014', jettonExcess: '0.047774744',
    accountFunding: '0.000006283', accountFundingUsd: '0.000012566', feeFundingPending: true, tonFailureFeeCapUsd: '0.00', tonGasUsdPerTon: '2' };
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (_path, decode) => decode({ data: result }));
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><DepositEstimate asset={asset} native={ton} target="0.01" walletAddress={wallet}/></I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Get network fee for this wallet' }));
  expect(await screen.findByText('0.017483 USDT')).toBeInTheDocument();
  for (const label of ['Amount sent on-chain', '0.000015298 TON', '0.003581839 TON · $0.007163678', '0.047774744 TON', '0.000006283 TON · $0.000012566', '0.050492631 TON', '0.05 TON', '0.000000014 TON']) {
    expect(screen.getByText(label)).toBeInTheDocument();
  }
  expect(screen.getByText(/payer would cover up to \$0\.00/)).toBeInTheDocument();
  for (const change of [{ tonFailureFeeCapUsd: '0.01' }, { tonGasUsdPerTon: '0.98' }, { feeFundingPending: false }]) {
    request.mockImplementationOnce(async (_path, decode) => decode({ data: { ...result, ...change } }));
    await expect(previewDeposit(asset, ton, '0.01', new AbortController().signal, wallet)).rejects.toThrow('Invalid TON failure fee preview');
  }
  for (const change of [{ relayAttached: '0.05' }, { relaySurplus: '0.000492632' }, { jettonExcess: undefined }, { jettonExcess: '0' }, { accountFunding: undefined }, { gasAssetId: asset.id }]) {
    request.mockImplementationOnce(async (_path, decode) => decode({ data: { ...result, ...change } }));
    await expect(previewDeposit(asset, ton, '0.01', new AbortController().signal, wallet)).rejects.toThrow();
  }
});

it.each([false, true])('only looks up the original quote after a lost confirmation (expired: %s)', async expired => {
  const wallet = '0xecd14F7586f5053CECae148Ae26309C2277D86A8';
  const asset = { ...network.assets[1]!, contract: '0x036CbD53842c5426634e7929541eC2318f3dCF7e' };
  const terms = { ...quote(), walletAddress: wallet, walletFeePreview: true, feeBlockHash: '0x' + 'a'.repeat(64),
    quoteIdx: '1'.repeat(32), maxGas: '0.0001', baseGasUsdPerEth: '2000', baseFailureFeeCapUsd: '0.20',
    baseFeePayer: '0x' + '3'.repeat(40), baseRecipient: '0x' + '2'.repeat(40), baseValidBefore: Math.floor(Date.now() / 1000) + 330 };
  const request = vi.spyOn(client, 'userRequest')
    .mockImplementationOnce(async (_path, decode) => decode({ data: terms }))
    .mockRejectedValueOnce(new Error('connection lost after confirmation'))
    .mockImplementationOnce(async (_path, decode) => decode({ data: { quote: terms, confirmedAt: terms.quotedAt + 1 } }));
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><DepositEstimate asset={asset} native={network.assets[0]!} target="10" walletAddress={wallet} local={{ userIdx: "payer", walletId: "base" }}/></I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Get network fee for this wallet' }));
  expect(await screen.findByText('Maximum network fee included in this quote')).toBeInTheDocument();
  fireEvent.click(screen.getByRole('button', { name: 'Confirm quote' }));
  expect(await screen.findByRole('alert')).toBeInTheDocument();
  expect(request.mock.calls[1]?.[0]).toBe('/v1/user/deposit-quotes/confirm');
  expect(request.mock.calls[1]?.[2]?.body).toEqual({ quoteIdx: terms.quoteIdx });
  expect(screen.queryByRole('button', { name: 'Get network fee for this wallet' })).toBeNull();
  if (expired) {
    vi.spyOn(Date, 'now').mockReturnValue(terms.expiresAt + 1000);
    act(() => { document.dispatchEvent(new Event('visibilitychange')); });
  }
  fireEvent.click(await screen.findByRole('button', { name: 'Check confirmation' }));
  expect(await screen.findByText(new RegExp(terms.quoteIdx))).toBeInTheDocument();
  expect(request.mock.calls[2]?.[0]).toBe('/v1/user/deposit-quotes/' + terms.quoteIdx);
  expect(request.mock.calls[2]?.[2]?.body).toBeUndefined();
  expect(screen.queryByRole('button', { name: 'Confirm quote' })).toBeNull();
});

it.each([[false, undefined], [true, undefined], [true, '0'], [true, '1488440']] as const)('recovers a finalized deposit and settlement (credited=%s, storage=%s)', async (credited, funding) => {
  const idx = '2'.repeat(32);
  const tx = 'tTrrbqujhmBRtQwWnDNeZfU1SaWBWbPVsCC7dUqAovpBA2t2NtEWkKJYryNpBH6meGE5jLgdk3m8VXnbRbaFBrD';
  vi.mocked(nativeCatalog.get).mockResolvedValueOnce({ value: idx });
  vi.spyOn(client, 'userRequest').mockImplementation(async (_path, decode) => decode({ data: {
    quoteIdx: idx, orderIdx: idx, state: 'accepted', executionState: 'finalized', txSignature: tx, actualFeeLamports: 10000,
    ...(funding !== undefined ? { assetId: funding === '0' ? usdc.id : usdt.id, actualFundingLamports: funding } : {}),
    acceptedAt: 10, quoteExpiresAt: 20, reviewAfter: 30, lastValidBlockHeight: 100, messageSha256: 'a'.repeat(64), messageBase64: 'Ag==', ...(credited ? { creditedAt: 31, creditedUsd: '0.01' } : {}),
  } }));
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<MemoryRouter><I18nextProvider i18n={i18n}><LastSolDeposit userIdx="testuser"/></I18nextProvider></MemoryRouter>);
  fireEvent.click(await screen.findByRole('button', { name: 'Check Solana deposit status' }));
  expect(await screen.findByRole('status')).toHaveTextContent(credited ? 'credited 0.01 test USD' : 'confirmed on Devnet. Test USD has not been credited.');
  if (credited) expect(screen.getByRole('link')).toHaveAttribute('href', '/records?kind=usd_balance');
  expect(screen.getByText(tx)).toBeInTheDocument();
  expect(screen.getByText('10000 lamports')).toBeInTheDocument();
  if (funding !== undefined) expect(screen.getByText(funding + ' lamports')).toBeInTheDocument();
});

it('looks up a finalized Base deposit without a wallet and opens the USD statement', async () => {
  const idx = 'a'.repeat(32), txHash = '0x' + 'b'.repeat(64);
  vi.mocked(nativeCatalog.get).mockResolvedValueOnce({ value: idx });
  const api = vi.spyOn(client, 'userRequest').mockImplementation(async (path, decode) => {
    expect(path).toBe('/v1/user/base-deposit-orders/' + idx);
    return decode({ data: { quoteIdx: idx, state: 'credited', txHash, actualFeeWei: '558417902115', creditedUsd: '0.01' } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<MemoryRouter><I18nextProvider i18n={i18n}><LastBaseDeposit userIdx="testuser"/></I18nextProvider></MemoryRouter>);
  fireEvent.click(await screen.findByRole('button', { name: 'Check Base deposit status' }));
  expect(await screen.findByText(txHash)).toBeInTheDocument();
  expect(screen.getByText('558417902115 wei')).toBeInTheDocument();
  expect(screen.getByRole('status')).toHaveTextContent('0.01 test USD');
  expect(screen.getByRole('link')).toHaveAttribute('href', '/records?kind=usd_balance');
  expect(api).toHaveBeenCalledOnce();
});

it.each([
  { symbol: 'USDC', beneficiaryIdx: undefined }, { symbol: 'ETH', beneficiaryIdx: undefined },
  { symbol: 'ETH', beneficiaryIdx: '01234567890123456' },
])('offers Base $symbol signing after confirming the wallet and beneficiary $beneficiaryIdx', async ({ symbol, beneficiaryIdx }) => {
  const native = network.assets[0]!, asset = symbol === 'ETH' ? native : { ...network.assets[1]!, contract: '0x036CbD53842c5426634e7929541eC2318f3dCF7e' };
  const wallet = '0x' + '1'.repeat(40), sponsor = '0x' + '3'.repeat(40), recipient = symbol === 'ETH' ? sponsor : '0x' + '2'.repeat(40);
  const now = Date.now(), terms = { ...quote(now), ...(beneficiaryIdx && { grossUsd: '10.00', targetUsd: '9.80', netUsd: '9.80', payQuantity: '0.005' }), assetId: asset.id, beneficiaryIdx, quoteIdx: 'd'.repeat(32), walletAddress: wallet, walletFeePreview: true,
    usdPerCoin: symbol === 'ETH' ? '2000' : '0.98', baseGasUsdPerEth: '2000', baseFailureFeeCapUsd: '0.20', feeBlockHash: '0x' + 'b'.repeat(64), maxGas: '0.0001', baseFeePayer: sponsor, baseRecipient: recipient, baseValidBefore: Math.floor(now / 1000) + 330 };
  vi.spyOn(client, 'userRequest').mockImplementation(async (path, decode) => decode({ data:
    path.endsWith('/confirm') ? { quote: terms, confirmedAt: now + 1 } : terms }));
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<MemoryRouter><I18nextProvider i18n={i18n}><DepositEstimate asset={asset} native={native} target="10"
    walletAddress={wallet} {...(beneficiaryIdx ? { beneficiaryIdx } : {})} local={{ userIdx: 'testuser', walletId: 'base' }}/></I18nextProvider></MemoryRouter>);
  fireEvent.click(screen.getByRole('button', { name: 'Get network fee for this wallet' }));
  const confirm = await screen.findByRole('button', { name: 'Confirm quote' });
  expect(screen.queryByRole('button', { name: `Authorize Base ${symbol} deposit` })).toBeNull();
  fireEvent.click(confirm);
  expect(await screen.findByRole('button', { name: `Authorize Base ${symbol} deposit` })).toBeEnabled();
  expect(screen.getAllByText(sponsor).length).toBeGreaterThan(0);
  expect(screen.getAllByText(recipient).length).toBeGreaterThan(0);
  const signal = new AbortController().signal;
  await expect(previewDeposit({ ...asset, contract: wallet }, native, '10', signal, wallet, beneficiaryIdx)).rejects.toThrow('Invalid test deposit estimate');
  if (beneficiaryIdx) {
    await expect(previewDeposit(asset, native, '10', signal, wallet, '09876543210987654')).rejects.toThrow('Invalid test deposit estimate');
    vi.mocked(client.userRequest).mockImplementationOnce(async (_, decode) => decode({ data: {
      ...terms, baseFeePayer: undefined, baseRecipient: undefined, baseValidBefore: undefined,
    } }));
    await expect(previewDeposit(asset, native, '10', signal, wallet, beneficiaryIdx)).rejects.toThrow('Invalid test deposit estimate');
  }
});

it.each([
  { token: false, beneficiaryIdx: undefined }, { token: true, beneficiaryIdx: undefined },
  { token: false, beneficiaryIdx: '01234567890123456' }, { token: true, beneficiaryIdx: '01234567890123456' },
])('keeps Nile wallet estimates read-only for token $token and recipient $beneficiaryIdx', async ({ token, beneficiaryIdx }) => {
  const beneficiary = beneficiaryIdx ? { beneficiaryIdx } : {};
  const txId = 'a'.repeat(64);
  const trx = { id: 'tron-nile:trx', symbol: 'TRX', origin: 'native' as const, contract: '', decimals: 6 };
  const owner = 'TPDBmTxJWYucGk5VjDsSi6jBdvVjpCnCsH', wallet = 'TDHZum2JgP2ZgfnveW9f3VM3UjaafdJXio';
  const contract = 'TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn';
  const asset = token ? { id: 'tron-nile:usdt:' + contract, symbol: 'USDT', origin: 'test_fixture' as const, decimals: 6, contract } : trx;
  const label = token ? 'Test USDT' : 'TRX';
  const signLabel = beneficiaryIdx ? `Authorize ${label} deposit for ${beneficiaryIdx}` : `Authorize ${label} deposit`;
  const terms = { ...quote(), ...beneficiary, ...(beneficiaryIdx && { grossUsd: '0.01' }), assetId: asset.id, gasAssetId: trx.id, targetUsd: '0.01', netUsd: '0.01',
    usdPerCoin: token ? '1' : '10', payQuantity: token ? '0.01' : '0.001', estimatedGas: '0', gasUsd: '0', walletFeePreview: true,
    walletAddress: wallet, messageSha256: txId, delegatedBandwidth: token ? 345 : 266, delegatedEnergy: token ? 14650 : undefined };
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (_path, decode) => decode({ data: { ...terms, feeFundingPending: true } }));
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<MemoryRouter><I18nextProvider i18n={i18n}><DepositEstimate asset={asset} native={trx} target="0.01"
    walletAddress={wallet} {...beneficiary} local={{ userIdx: 'self', walletId: 'nile' }}/></I18nextProvider></MemoryRouter>);
  fireEvent.click(screen.getByRole('button', { name: 'Get network fee for this wallet' }));
  expect(await screen.findByText(/available bandwidth can change/i)).toBeInTheDocument();
  expect(screen.getByText('0 TRX · $0')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Confirm quote' })).toBeNull();
  expect(screen.queryByRole('button', { name: signLabel })).toBeNull();

  // An older server may return a zero-fee offer, with or without signing terms.
  for (const legacy of [{}, { tronRefBlock: '1'.repeat(64), tronRefTime: Date.now() - 2000, tronRecipient: owner, tronResourceOwner: owner }]) {
    request.mockImplementationOnce(async (_path, decode) => decode({ data: { ...terms, quoteIdx: 'd'.repeat(32), maxGas: '0', ...legacy } }));
    await expect(previewDeposit(asset, trx, '0.01', new AbortController().signal, wallet, beneficiaryIdx)).rejects.toThrow('Invalid test deposit estimate');
  }
});

it('offers a TON order only to a wallet that supports the displayed USD reserve', async () => {
  const asset = { id: 'ton-testnet:ton', symbol: 'TON', origin: 'native' as const, contract: '', decimals: 9 };
  const wallet = '0:' + '1'.repeat(64), now = Date.now();
  const terms = { ...quote(now), assetId: asset.id, gasAssetId: asset.id, quoteIdx: 'a'.repeat(32), targetUsd: '1.00', netUsd: '1.00',
    usdPerCoin: '100', payQuantity: '0.01118', estimatedGas: '0.00118', maxGas: '0.00118', gasUsd: '0.118',
    walletAddress: wallet, walletFeePreview: true, emulatedMessageHash: 'b'.repeat(64), tonRecipient: '0:' + '2'.repeat(64),
    tonAuthorizationHash: 'c'.repeat(64), tonUserSeqno: 2, tonValidUntil: Math.floor(now / 1000) + 300, tonSimulatedGas: '0.001179',
    tonGasUsdPerTon: '100', tonFailureFeeCapUsd: '0.11', relayAttached: '0.000442', relaySurplus: '0.000000014' };
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (_path, decode) => decode({data:terms}));
  const signal = new AbortController().signal;
  await expect(previewDeposit(asset, asset, '1.00', signal, wallet)).rejects.toThrow();
  await expect(previewDeposit(asset, asset, '1.00', signal, wallet, undefined, true)).resolves.toMatchObject({tonFailureFeeCapUsd:'0.11'});
  expect(request.mock.lastCall?.[2]?.body).toMatchObject({supportsTonGasReserve:true});
  request.mockImplementationOnce(async (_path, decode) => decode({data:{...terms, tonFailureFeeCapUsd:'0.12'}}));
  await expect(previewDeposit(asset, asset, '1.00', signal, wallet, undefined, true)).rejects.toThrow();
});

it.each([undefined, '09876543210987654'])('keeps native TON indicative and recovers the recorded fee for %s', async beneficiaryIdx => {
  const asset = { id: 'ton-testnet:ton', symbol: 'TON', origin: 'native' as const, contract: '', decimals: 9 };
  const signLabel = beneficiaryIdx ? 'Authorize TON deposit for ' + beneficiaryIdx : 'Authorize TON deposit';
  const wallet = '0:' + '1'.repeat(64), receiveTxHash = 'f'.repeat(64);
  const now = Date.now();
  const terms = { ...quote(now), beneficiaryIdx, assetId: asset.id, gasAssetId: asset.id, quoteIdx: 'a'.repeat(32), targetUsd: '0.01', netUsd: '0.01',
    usdPerCoin: '1', ...(beneficiaryIdx && { grossUsd: '0.02' }), payQuantity: beneficiaryIdx ? '0.02' : '0.011163323', estimatedGas: '0.001163323', maxGas: '0.001163323', gasUsd: '0.001163323',
    walletAddress: wallet, walletFeePreview: true, emulatedMessageHash: 'b'.repeat(64), tonRecipient: '0:' + '2'.repeat(64),
    tonAuthorizationHash: 'c'.repeat(64), tonUserSeqno: 2, tonValidUntil: Math.floor(now / 1000) + 300, tonSimulatedGas: '0.001163294',
    relayAttached: '0.003', relaySurplus: '0.002577588' };
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (path, decode) => {
    if (path.endsWith('/preview')) return decode({ data: { ...terms, feeFundingPending: true, quoteIdx: undefined, maxGas: undefined,
      tonRecipient: undefined, tonAuthorizationHash: undefined, tonUserSeqno: undefined, tonValidUntil: undefined, tonSimulatedGas: undefined, tonJettonWalletCode: undefined } });
    expect(path).toBe('/v1/user/ton-deposit-orders/' + terms.quoteIdx);
    return decode({ data: { beneficiaryIdx, quoteIdx: terms.quoteIdx, state: 'credited', dispatchBodyHash: 'd'.repeat(64), receiveTxHash,
      actualFeeNano: '1163296', creditedUsd: '0.01' } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<MemoryRouter><I18nextProvider i18n={i18n}><DepositEstimate asset={asset} native={asset} target={beneficiaryIdx ? "0.02" : "0.01"} {...(beneficiaryIdx ? { beneficiaryIdx } : {})}
    walletAddress={wallet} local={{ userIdx: 'self', walletId: 'w5' }}/></I18nextProvider></MemoryRouter>);
  fireEvent.click(screen.getByRole('button', { name: 'Get network fee for this wallet' }));
  expect(await screen.findByText(/estimate only/i)).toBeInTheDocument();
  expect(screen.getByText('0.001163323 TON · $0.001163323')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: signLabel })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Confirm quote' })).toBeNull();
  request.mockImplementationOnce(async (_path, decode) => decode({ data: terms }));
  await expect(previewDeposit(asset, asset, beneficiaryIdx ? '0.02' : '0.01', new AbortController().signal, wallet, beneficiaryIdx)).rejects.toThrow('Invalid test deposit estimate');
  render(<MemoryRouter><I18nextProvider i18n={i18n}><TonDepositOrder idx={terms.quoteIdx}/></I18nextProvider></MemoryRouter>);
  fireEvent.click(screen.getByRole('button', { name: 'Check TON deposit' }));
  expect(await screen.findByText(receiveTxHash)).toBeInTheDocument();
  expect(screen.getByText('1163296 nanoTON')).toBeInTheDocument();
  if (beneficiaryIdx) {
    expect(screen.getByText('Order ' + terms.quoteIdx + ' credited ' + beneficiaryIdx + ' with 0.01 test USD.')).toHaveAttribute('role', 'status');
    expect(screen.queryByRole('link')).toBeNull();
  } else expect(screen.getByRole('link')).toHaveAttribute('href', '/records?kind=usd_balance');
  expect(screen.queryByRole('button', { name: signLabel })).toBeNull();
});

it.each([undefined, '09876543210987654'])('shows the Jetton wallet-paid estimate and the historical recoverable fee for %s', async beneficiaryIdx => {
  const q = jettonDeposit.Quote, now = Date.now();
  const native = { id: q.GasAssetID, symbol: 'TON', origin: 'native' as const, contract: '', decimals: 9 };
  const asset = { id: q.AssetID, symbol: 'USDT', origin: 'test_fixture' as const, contract: q.AssetID.slice('ton-testnet:usdt:'.length), decimals: 6 };
  const terms = { ...quote(now), beneficiaryIdx, assetId: asset.id, gasAssetId: native.id, quoteIdx: q.QuoteIdx, targetUsd: q.TargetUSD, netUsd: q.NetUSD,
    usdPerCoin: q.USDPerCoin, ...(beneficiaryIdx && { grossUsd: "0.02" }), payQuantity: beneficiaryIdx ? "0.020408" : q.PayQuantity, gasUsd: q.GasUSD, estimatedGas: q.EstimatedGas, maxGas: q.MaxGas,
    walletAddress: q.WalletAddress, walletFeePreview: true, emulatedMessageHash: q.EmulatedMessageHash, tonRecipient: q.Recipient,
    tonAuthorizationHash: q.TON.AuthorizationHash, tonUserSeqno: q.TON.UserSeqno, tonValidUntil: Math.floor(now / 1000) + 300,
    tonSimulatedGas: q.TON.SimulatedGas, tonSenderPaidGas: q.TON.SenderPaidGas, tonJettonWalletCode: q.TON.JettonWalletCode,
    relayAttached: q.RelayAttached, relaySurplus: q.RelaySurplus, jettonExcess: q.JettonExcess, accountFunding: q.AccountFunding, accountFundingUsd: q.AccountFundingUSD };
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (path, decode) => {
    if (path.endsWith('/preview')) return decode({ data: { ...terms, feeFundingPending: true, quoteIdx: undefined, maxGas: undefined,
      tonRecipient: undefined, tonAuthorizationHash: undefined, tonUserSeqno: undefined, tonValidUntil: undefined, tonSimulatedGas: undefined, tonJettonWalletCode: undefined } });
    return decode({ data: { quoteIdx: q.QuoteIdx, beneficiaryIdx, assetId: asset.id, state: 'credited', dispatchBodyHash: 'd'.repeat(64), receiveTxHash: 'e'.repeat(64),
      actualFeeNano: '3546798', jettonSenderFeeNano: '12', recoverableFeeNano: '3546786', jettonExcessNano: '47786383', jettonReserveNano: '0',
      relaySurplusNano: '2526650', creditedUsd: '0.01' } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<MemoryRouter><I18nextProvider i18n={i18n}><DepositEstimate asset={asset} native={native} target={beneficiaryIdx ? "0.02" : "0.01"} {...(beneficiaryIdx ? {beneficiaryIdx} : {})} walletAddress={q.WalletAddress}
    local={{ userIdx: 'self', walletId: 'w5' }}/></I18nextProvider></MemoryRouter>);
  fireEvent.click(screen.getByRole('button', { name: 'Get network fee for this wallet' }));
  expect(await screen.findByText(q.TON.SenderPaidGas + ' TON')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Confirm quote' })).toBeNull();
  request.mockImplementationOnce(async (_path, decode) => decode({ data: terms }));
  await expect(previewDeposit(asset, native, beneficiaryIdx ? '0.02' : '0.01', new AbortController().signal, q.WalletAddress, beneficiaryIdx)).rejects.toThrow('Invalid test deposit estimate');
  render(<MemoryRouter><I18nextProvider i18n={i18n}><TonDepositOrder idx={terms.quoteIdx}/></I18nextProvider></MemoryRouter>);
  fireEvent.click(screen.getByRole('button', { name: 'Check TON deposit' }));
  expect(await screen.findByText('3546786 nanoTON')).toBeInTheDocument();
  for (const amount of ['12','3546798','47786383','2526650','0']) expect(screen.getByText(amount + ' nanoTON')).toBeInTheDocument();
  if (beneficiaryIdx) expect(screen.queryByRole('link')).toBeNull();
  else expect(screen.getByRole('link')).toHaveAttribute('href', '/records?kind=usd_balance');
});

it('keeps the recipient fixed between the SOL estimate and wallet quote and rejects a self quote', async () => {
  const beneficiaryIdx = '01234567890123456', address = '9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf';
  const sol = { id: 'solana-devnet:sol', symbol: 'SOL', contract: '', origin: 'native' as const, decimals: 9, depositPreview: true, beneficiaryDeposit: true };
  vi.spyOn(catalog, 'getCatalog').mockResolvedValue([{ id: 'solana-devnet', family: 'solana', testnet: true, enabled: true, assets: [sol] }]);
  vi.spyOn(walletSource, 'useViewingWallets').mockReturnValue({ wallets: [{ id: 'w', name: 'Pay wallet', source: 'local', accounts: [{ network: 'solana', address }] }],
    loading: false, error: undefined, connectionError: false, refresh: vi.fn() });
  const preview = vi.spyOn(client, 'userRequest').mockImplementation(async (_path, decode, options) => {
    const input = options?.body as { walletAddress?: string; grossUsd: string; assetId: string; beneficiaryIdx: string };
    const { walletAddress } = input;
    expect(input).toMatchObject({ grossUsd: '10', assetId: sol.id, beneficiaryIdx });
    expect(input).not.toHaveProperty('targetUsd');
    const terms = { ...quote(), assetId: sol.id, gasAssetId: sol.id, grossUsd: '10.00', usdPerCoin: '100', payQuantity: '0.1', estimatedGas: '0.002', gasUsd: '0.2', targetUsd: '9.80', netUsd: '9.80', walletFeePreview: true };
    return decode({ data: walletAddress ? { ...terms, walletAddress, messageSha256: 'a'.repeat(64) } : { ...terms, beneficiaryIdx } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><BeneficiaryDeposit userIdx="payer" beneficiaryIdx={beneficiaryIdx} target="10" selected disabled={false} onSelect={vi.fn()} onClose={vi.fn()}/></I18nextProvider>);
  fireEvent.click(await screen.findByRole('button', { name: 'Get estimate' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Choose payment wallet' }));
  fireEvent.click(await screen.findByRole('button', { name: /Pay wallet/ }));
  expect(screen.queryByRole('button', { name: 'Get network fee for this wallet' })).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Use built-in wallet' }));
  expect(await screen.findByRole('alert')).toBeInTheDocument();
  expect(preview).toHaveBeenCalledTimes(2);
  expect(screen.queryByRole('button', { name: 'Confirm quote' })).toBeNull();
});

it('labels the quantity of each beneficiary payment with its own asset, including legacy SOL records', async () => {
  const row = { beneficiaryIdx: '01234567890123456', targetUsd: '0.01', acceptedAt: Date.now() };
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (_path, decode) => decode({ data: { items: [
    { ...row, grossUsd: '0.02', quoteIdx: 'a'.repeat(32), payQuantity: '0.011', assetId: 'solana-devnet:usdc' },
    { ...row, quoteIdx: 'b'.repeat(32), payQuantity: '0.00011' },
    { ...row, quoteIdx: 'c'.repeat(32), payQuantity: '0.011225', assetId: 'solana-devnet:usdt:2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5' },
  ] } }));
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><BeneficiaryPaymentHistory userIdx="payer"/></I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Blockchain payments to other users' }));
  expect(await screen.findByText(/^0\.011 USDC/)).toHaveTextContent('Deposit total (including gas) $0.02');
  expect(screen.getByText(/^0\.00011 SOL/)).toBeInTheDocument();
  expect(screen.getByText(/^0\.011225 USDT · Test substitute token/)).toBeInTheDocument();
  expect(request.mock.calls[0]?.[0]).toBe('/v1/user/sol-beneficiary-payments?includeTokens=true&includeFixtures=true');
});

it('switches payment history to Base and shows the credited recipient on the original order', async () => {
  const idx = 'd'.repeat(32), beneficiaryIdx = '01234567890123456';
  vi.spyOn(client, 'userRequest').mockImplementation(async (path, decode) => {
    if (path.startsWith('/v1/user/sol-beneficiary-payments?')) return decode({ data: { items: [] } });
    if (path === '/v1/user/base-beneficiary-payments?includeNative=true') return decode({ data: { items: [
      { quoteIdx: 'e'.repeat(32), beneficiaryIdx, assetId: 'base-sepolia:usdc', payQuantity: '0.012883', targetUsd: '0.01', acceptedAt: Date.now() },
      { quoteIdx: idx, beneficiaryIdx, assetId: 'base-sepolia:eth', payQuantity: '0.000010025614436343', targetUsd: '0.01', acceptedAt: Date.now() },
    ] } });
    expect(path).toBe('/v1/user/base-deposit-orders/' + idx);
    return decode({ data: { quoteIdx: idx, beneficiaryIdx, assetId: 'base-sepolia:eth', state: 'credited',
      txHash: '0x' + 'b'.repeat(64), actualFeeWei: '864249394174', creditedUsd: '0.01' } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><BeneficiaryPaymentHistory userIdx="payer"/></I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Blockchain payments to other users' }));
  expect(await screen.findByText('No Solana payments to other users yet.')).toBeInTheDocument();
  fireEvent.change(screen.getByLabelText('Network'), { target: { value: 'base' } });
  expect(await screen.findByText(/^0\.012883 USDC/)).toBeInTheDocument();
  const ethRow = screen.getByText(/^0\.000010025614436343 ETH/).closest('article')!;
  fireEvent.click(within(ethRow).getByRole('button', { name: i18n.t('baseLookup') }));
  expect(await screen.findByText('Order ' + idx + ' credited ' + beneficiaryIdx + ' with 0.01 test USD.')).toBeInTheDocument();
  expect(screen.queryByRole('link')).toBeNull();
});

it('shows native and test token payments in the Nile payer history and the credited Nile recipient after reopening the order', async () => {
  const idx = 'c'.repeat(32), beneficiaryIdx = '01234567890123456', contract = 'TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn', assetId = 'tron-nile:usdt:' + contract;
  vi.spyOn(client, 'userRequest').mockImplementation(async (path, decode) => {
    if (path.startsWith('/v1/user/sol-beneficiary-payments?')) return decode({ data: { items: [] } });
    if (path === '/v1/user/tron-beneficiary-payments?includeFixtures=true') return decode({ data: { items: [
      { quoteIdx: 'd'.repeat(32), beneficiaryIdx, assetId: 'tron-nile:trx', payQuantity: '0.001', targetUsd: '0.01', acceptedAt: Date.now() },
      { quoteIdx: idx, beneficiaryIdx, assetId, payQuantity: '0.01', targetUsd: '0.01', acceptedAt: Date.now() },
    ] } });
    expect(path).toBe('/v1/user/tron-deposit-orders/' + idx);
    return decode({ data: { quoteIdx: idx, beneficiaryIdx, assetId, state: 'credited',
      txId: 'a'.repeat(64), actualFeeSun: '0', actualBandwidth: 345, actualEnergy: 14650, creditedUsd: '0.01' } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><BeneficiaryPaymentHistory userIdx="payer"/></I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Blockchain payments to other users' }));
  fireEvent.change(screen.getByLabelText('Network'), { target: { value: 'tron' } });
  expect(await screen.findByText(/^0\.001 TRX/)).toBeInTheDocument();
  expect(screen.getByText('TRC-20 contract · ' + contract)).toBeInTheDocument();
  const row = screen.getByText(/^0\.01 USDT · Test substitute token/).closest('article')!;
  fireEvent.click(within(row).getByRole('button', { name: i18n.t('tronLookup') }));
  expect(await screen.findByText('Order ' + idx + ' credited ' + beneficiaryIdx + ' with 0.01 test USD.')).toBeInTheDocument();
  expect(screen.getByText('14650')).toBeInTheDocument();
  expect(screen.getByText('0 sun')).toBeInTheDocument();
  expect(screen.queryByRole('link')).toBeNull();
});

it('reopens the Jetton order in a mixed TON payer history', async () => {
  const idx = 'e'.repeat(32), beneficiaryIdx = '01234567890123456';
  const master = '0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e', assetId = 'ton-testnet:usdt:' + master;
  vi.spyOn(client, 'userRequest').mockImplementation(async (path, decode) => {
    if (path.startsWith('/v1/user/sol-beneficiary-payments?')) return decode({ data: { items: [] } });
    if (path === '/v1/user/ton-beneficiary-payments?includeFixtures=true') return decode({ data: { items: [
      { quoteIdx: idx, beneficiaryIdx, assetId, payQuantity: '0.017456', targetUsd: '0.01', acceptedAt: Date.now() },
      { quoteIdx: 'd'.repeat(32), beneficiaryIdx, assetId: 'ton-testnet:ton', payQuantity: '0.011171581', targetUsd: '0.01', acceptedAt: Date.now() },
    ] } });
    expect(path).toBe('/v1/user/ton-deposit-orders/' + idx);
    return decode({ data: { quoteIdx: idx, assetId, beneficiaryIdx, state: 'credited', dispatchBodyHash: 'a'.repeat(64),
      receiveTxHash: 'b'.repeat(64), actualFeeNano: '3553306', jettonSenderFeeNano: '3235', recoverableFeeNano: '3550071',
      jettonExcessNano: '47783160', jettonReserveNano: '0', relaySurplusNano: '2526619', creditedUsd: '0.01' } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><BeneficiaryPaymentHistory userIdx="payer"/></I18nextProvider>);
  fireEvent.click(screen.getByRole('button', { name: 'Blockchain payments to other users' }));
  fireEvent.change(screen.getByLabelText('Network'), { target: { value: 'ton' } });
  expect(await screen.findByText(/^0\.011171581 TON/)).toBeInTheDocument();
  expect(screen.getByText('Jetton master · ' + master)).toBeInTheDocument();
  const row = screen.getByText(/^0\.017456 USDT/).closest('article')!;
  fireEvent.click(within(row).getByRole('button', { name: i18n.t('tonOrderLookup') }));
  expect(await screen.findByText('Order ' + idx + ' credited ' + beneficiaryIdx + ' with 0.01 test USD.')).toBeInTheDocument();
  expect(screen.queryByRole('link')).toBeNull();
});

it('shows the Base payer reserve when funds are insufficient and keeps the wallet unsigned', async () => {
  const native = network.assets[0]!, wallet = '0x' + '1'.repeat(40);
  const terms = { ...quote(), assetId: native.id, usdPerCoin: '2000', walletAddress: wallet, walletFeePreview: true,
    feeBlockHash: '0x' + 'b'.repeat(64), feeFundingPending: true, baseGasUsdPerEth: '2000', baseFailureFeeCapUsd: '0.20' };
  const api = vi.spyOn(client, 'userRequest').mockImplementation(async (_, decode) => decode({ data: terms }));
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<MemoryRouter><I18nextProvider i18n={i18n}><DepositEstimate asset={native} native={native} target="10"
    walletAddress={wallet} local={{ userIdx: 'testuser', walletId: 'base' }}/></I18nextProvider></MemoryRouter>);
  fireEvent.click(screen.getByRole('button', { name: 'Get network fee for this wallet' }));
  expect(await screen.findByText(/requires \$0\.20 of available USD/)).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Confirm quote' })).toBeNull();
  expect(api).toHaveBeenCalledOnce();
});

it('allows a cancelled unlock to retry, but only queries the original after sending a signature', async () => {
  const idx = '6'.repeat(32), assetId = 'base-sepolia:usdc';
  const terms = { ...quote(), quoteIdx: idx, deadline: Date.now() + 30000, baseValidBefore: Math.floor(Date.now() / 1000) + 300 };
  const submit = vi.spyOn(baseOrders, 'authorizeBaseDeposit')
    .mockRejectedValueOnce(new Error('unlock cancelled'))
    .mockImplementationOnce(async (_user, _wallet, _quote, _deadline, _signal, sending) => {
      sending!();
      throw new Error('response lost');
    });
  const lookup = vi.spyOn(baseOrders, 'getBaseOrder')
    .mockResolvedValueOnce({ assetId, quoteIdx: idx, state: 'awaiting_signature' })
    .mockResolvedValueOnce({ assetId, quoteIdx: idx, state: 'credited', creditedUsd: '10.00', txHash: '0x' + '9'.repeat(64) });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<MemoryRouter><I18nextProvider i18n={i18n}>
    <BaseDepositOrder idx={idx} quote={terms} local={{ userIdx: 'payer', walletId: 'base' }}/>
  </I18nextProvider></MemoryRouter>);
  const sign = () => screen.queryByRole('button', { name: 'Authorize Base USDC deposit' });
  const check = () => screen.getByRole('button', { name: 'Check Base deposit status' });
  fireEvent.click(sign()!);
  expect(await screen.findByRole('alert')).toBeInTheDocument();
  expect(sign()).toBeEnabled();
  fireEvent.click(sign()!);
  expect(await screen.findByText(/Submission status unknown/)).toBeInTheDocument();
  expect(sign()).toBeNull();
  fireEvent.click(check());
  await waitFor(() => expect(check()).toBeEnabled());
  expect(sign()).toBeNull();
  expect(screen.queryByRole('link')).toBeNull();
  fireEvent.click(check());
  expect(await screen.findByRole('link')).toHaveAttribute('href', '/records?kind=usd_balance');
  expect(lookup.mock.calls.map(([id]) => id)).toEqual([idx, idx]);
  expect(submit).toHaveBeenCalledTimes(2);
});
