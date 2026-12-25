import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import { ApiError } from '@dexwallet/api-client';
import { afterEach, expect, it, vi } from 'vitest';
import type { SolSurplusItem } from '../../packages/api-contract/src/platform';
import { appResources } from '../../apps/user/src/locales';
import * as api from '../../apps/user/src/api/account';
import * as signing from '../../apps/user/src/app/native/chain-transfer/sign-local-sol';
import { displaySOL, refundMessage } from '../../apps/user/src/app/native/chain-transfer/sol-surplus';
import usdtFixture from '../../../backend/api/internal/logic/checkout/testdata/test-usdt-surplus.json';
import usdcFixture from '../../../backend/api/internal/logic/checkout/testdata/usdc-surplus.json';
import baseUsdcFixture from '../../../backend/api/internal/logic/checkout/testdata/base-usdc-surplus.json';
import baseFixture from '../../../backend/api/internal/logic/checkout/testdata/base-eth-surplus.json';
import { baseRefundMessage, baseSurplusDigest, displayETH } from '../../apps/user/src/app/native/chain-transfer/base-surplus';
import * as eth from '../../apps/user/src/app/native/chain-transfer/base-deposit';
import jettonFixture from '../../../backend/api/internal/logic/checkout/testdata/ton-usdt-surplus.json';
import tonFixture from '../../../backend/api/internal/logic/checkout/testdata/ton-surplus.json';
import * as tonRefund from '../../apps/user/src/app/native/chain-transfer/ton-surplus';
import { confirmSupplement } from '../../apps/user/src/app/native/chain-transfer/receipt-supplement';
import { ActiveShortfalls } from '../../apps/user/src/view/sol-surplus/shortfalls';
import { tonShortfallDigests } from '../../apps/user/src/app/native/chain-transfer/ton-shortfall';
import * as local from '../../apps/user/src/app/native/chain-transfer/sign-with-seed';
import tonShortfalls from '../../../backend/api/internal/logic/checkout/testdata/ton-shortfalls.json';
import { baseShortfallDigest } from '../../apps/user/src/app/native/chain-transfer/base-shortfall';
import baseShortfalls from '../../../backend/api/internal/logic/checkout/testdata/base-shortfalls.json';
import { shortfallMessage } from '../../apps/user/src/app/native/chain-transfer/sol-shortfall';
import tokenShortfalls from '../../../backend/api/internal/logic/checkout/testdata/spl-shortfalls.json';
import shortfall from '../../../backend/api/internal/logic/checkout/testdata/sol-shortfall.json';
import { WalletPicker } from '../../apps/user/src/view/sol-surplus';

const idx = '01234567890123456';
const ready: SolSurplusItem = {
  assetId: 'solana-devnet:sol', eventIdx: '01234567890123457', state: 'ready', responsibility: 'payer',
  wallet: '9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf',
  collector: '7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5',
  incoming: 'sp23awBQvj6YTdUpDxHoJ84YugvN8mEXQCzQVdsasGiwNbGLbHfAEU6Dxdkm3uLRt8qv3wcihJEZNuaMrYiGBzf',
  instruction: 0, excessAtoms: '50000', pendingAtoms: '50000', chargedAtoms: '0',
};
const outgoing = '3oXnmVKeXeeYxsCZoqVzbivccJPh1yZ6781WqkAqRn7DTH7Z1gcoy52AAhn8rB6Fjm1UQxJiy1VQeFk5Hz31fGLi';
const quote = {
  ...ready, quoteIdx: 'f'.repeat(32), sponsor: 'DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN',
  feeLamports: '5000', netAtoms: '45000', totalCapAtoms: '5000', validUntil: Math.floor(Date.now() / 1000) + 600,
};

vi.mock('../../apps/user/src/app/native/chain-assets/api', () => ({
  getCatalog: async () => [{
    id: 'solana-devnet', family: 'solana', enabled: true, testnet: true,
    assets: [{ id: usdtFixture.quote.assetId, origin: 'test_fixture', symbol: 'USDT', decimals: 6, contract: usdtFixture.quote.mint }],
  }, {
    id: 'ton-testnet', family: 'ton', enabled: true, testnet: true,
    assets: [{ id: jettonFixture.quote.assetId, origin: 'test_fixture', symbol: 'USDT', decimals: 6, contract: jettonFixture.quote.assetId.slice('ton-testnet:usdt:'.length) },
      { id: 'ton-testnet:ton', origin: 'native', symbol: 'TON', decimals: 9, contract: '' }],
  }, {
    id: 'base-sepolia', family: 'base', enabled: true, testnet: true,
    assets: [{ id: 'base-sepolia:eth', origin: 'native', symbol: 'ETH', decimals: 18, contract: '' },
      { id: 'base-sepolia:usdc', origin: 'issuer', symbol: 'USDC', decimals: 6, contract: baseUsdcFixture.quote.contract }],
  }],
}));
vi.mock('../../apps/user/src/app/native/local-wallet/repository', () => ({
  listWalletRecords: async () => [ready.wallet, ready.collector].map((address, i) => ({
    walletId: 'local' + i, name: 'Wallet ' + i, available: true, state: 'ready', accounts: [{ network: 'solana', address }, { network: 'base', address: baseFixture.quote.wallet },
      { network: 'ton-testnet', address: tonFixture.quote.wallet }],
  })),
}));
afterEach(() => vi.restoreAllMocks());

it('binds the original payment and previous attempt, recomputes each fee and checks the exact net with integer amounts', () => {
  expect(displaySOL('9007199254740993')).toBe('9007199.254740993 SOL');
  expect(displaySOL('1')).toBe('0.000000001 SOL');
  for (const change of [
    { wallet: ready.collector }, { incoming: outgoing }, { instruction: 1 }, { outgoing }, { collector: ready.wallet },
    { sponsor: 'junk\nNet refund: 1' }, { validUntil: 1 }, { netAtoms: '45001' }, { totalCapAtoms: '10000' },
    { feeLamports: '-1' }, { netAtoms: '0' }, { responsibility: 'platform' }, { excessAtoms: '50001' },
  ]) expect(() => refundMessage({ ...quote, ...change }, ready, ready.wallet)).toThrow();
  const platform = { ...quote, responsibility: 'platform', netAtoms: '50000', totalCapAtoms: '0' };
  expect(refundMessage(platform, platform, ready.wallet)).toContain('Net refund: 50000');
  const retry = { ...quote, outgoing, pendingAtoms: '45000', chargedAtoms: '5000', totalCapAtoms: '10000', netAtoms: '40000' };
  expect(refundMessage(retry, retry, ready.wallet)).toContain('Previous refund: ' + outgoing);
  expect(() => refundMessage({ ...retry, totalCapAtoms: '5000' }, retry, ready.wallet)).toThrow();
});

async function requestQuote() {
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><WalletPicker userIdx={idx}/></I18nextProvider>);
  const read = await screen.findByRole('button', { name: 'Sign to view refunds' });
  fireEvent.click(read);
  fireEvent.click(await screen.findByRole('button', { name: 'Get refund quote' }));
}

it.each(['duplicate', 'late', 'underpaid'])('binds the full %s payment to a distinct refund statement', returnKind => {
  const original = { ...ready, returnKind };
  const q = { ...quote, returnKind, executionEnabled: true };
  const message = refundMessage(q, original, ready.wallet);
  expect(message).toContain('DexWallet SOL ' + returnKind + ' refund v1');
  expect(message).toContain('Original receipt: 50000');
  expect(() => refundMessage(q, ready, ready.wallet)).toThrow();
  expect(() => refundMessage(quote, original, ready.wallet)).toThrow();
  expect(() => refundMessage({ ...q, returnKind: 'wrong' }, { ...original, returnKind: 'wrong' }, ready.wallet)).toThrow();
});

it('shows the entire late payment and withholds signing for an estimate', async () => {
  const sign = vi.spyOn(signing, 'signLocalSolMessage').mockResolvedValue('proof');
  vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode) => {
    const row = { ...ready, returnKind: 'late' };
    if (path.endsWith('/list')) return decode({ data: { items: [row], hasMore: false } });
    return decode({ data: { ...quote, returnKind: 'late' } });
  });
  await requestQuote();
  expect(await screen.findByText(/Estimate only/)).toBeVisible();
  expect(screen.getByText('Late payment')).toBeVisible();
  expect(screen.queryByText('Sign refund authorization')).toBeNull();
  expect(sign).toHaveBeenCalledTimes(1);
});

it('leaves small overpayments pending without a second signature or USD top-up', async () => {
  const sign = vi.spyOn(signing, 'signLocalSolMessage').mockResolvedValue('proof');
  vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode) => {
    if (path.endsWith('/list')) return decode({ data: { items: [ready], hasMore: false } });
    throw new ApiError('business', 422, 'INSUFFICIENT_BALANCE');
  });
  await requestQuote();
  expect(await screen.findByText(/No USD top-up is needed/)).toBeVisible();
  expect(screen.queryByText('Sign refund authorization')).toBeNull();
  expect(sign).toHaveBeenCalledTimes(1);
});

async function openPage() {
  await requestQuote();
  return screen.findByRole('button', { name: 'Sign refund authorization' });
}

it('signs a short read statement first, then the reviewed terms, and only reports receipt after refresh', async () => {
  const sign = vi.spyOn(signing, 'signLocalSolMessage').mockResolvedValueOnce('read-proof').mockResolvedValueOnce('refund-proof');
  let row = ready;
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith('/list')) return decode({ data: { items: [row], hasMore: false } });
    if (path.endsWith('/quote')) return decode({ data: quote });
    expect(path).toBe('/v1/user/sol-surplus-returns/authorize');
    expect(options?.body).toEqual({ eventIdx: ready.eventIdx, quoteIdx: quote.quoteIdx, walletSignature: 'refund-proof' });
    return decode({ data: { ...quote, state: 'authorized' } });
  });
  const confirm = await openPage();
  expect(screen.getByText('0.000045 SOL')).toBeVisible();
  expect(sign).toHaveBeenCalledTimes(1);
  const access = (request.mock.calls[0]![2]!.body as { access: { readUntil: number } }).access;
  expect(access.readUntil - Math.floor(Date.now() / 1000)).toBeGreaterThan(295);
  expect(new TextDecoder().decode(sign.mock.calls[0]![3])).toBe(
    `DexWallet SOL surplus inquiry v1\nNetwork: solana-devnet\nAccount: ${idx}\nWallet: ${ready.wallet}\nRead refunds and request quotes only. No payment or fee authorization.\nValid until (Unix): ${access.readUntil}`);
  fireEvent.click(confirm);
  expect(await screen.findByText('Approved · Awaiting platform signature')).toBeVisible();
  expect(screen.queryByText('Refund received')).toBeNull();
  expect(new TextDecoder().decode(sign.mock.calls[1]![3])).toBe(
    `DexWallet SOL surplus refund v1\nNetwork: solana-devnet\nIncoming: ${ready.incoming}/0\nCollector: ${ready.collector}\nRefund wallet: ${ready.wallet}\nSponsor: ${quote.sponsor}\nPrevious refund: \nResponsibility: payer\nAll amounts in lamports\nOriginal excess: 50000\nPending: 50000\nAlready charged: 0\nNetwork fee: 5000\nCumulative payer cap including failed attempts: 5000\nNet refund: 45000\nValid until (Unix): ${quote.validUntil}`);
  row = { ...ready, state: 'returned', outgoing, pendingAtoms: '0', chargedAtoms: '5000', lastFeeLamports: '5000', sentAtoms: '45000' };
  fireEvent.click(screen.getByText('Refresh status'));
  expect(await screen.findByText('Refund received')).toBeVisible();
  expect(sign).toHaveBeenCalledTimes(2);
  fireEvent.change(screen.getByLabelText('Original payment wallet'), { target: { value: 'local1' } });
  expect(screen.queryByText('Refund received')).toBeNull();
  expect(screen.getByText('Sign to view refunds')).toBeVisible();
});

it('requires a fresh status check after an ambiguous authorization response', async () => {
  const sign = vi.spyOn(signing, 'signLocalSolMessage').mockResolvedValue('proof');
  vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode) => {
    if (path.endsWith('/list')) return decode({ data: { items: [ready], hasMore: false } });
    if (path.endsWith('/quote')) return decode({ data: quote });
    throw new Error('lost response');
  });
  const confirm = await openPage();
  fireEvent.click(confirm);
  await waitFor(() => expect(screen.getByText(/Your authorization may already/)).toBeVisible());
  expect(confirm).toBeDisabled();
  fireEvent.click(screen.getByText('Refresh status'));
  expect(await screen.findByText('Get refund quote')).toBeVisible();
  expect(sign).toHaveBeenCalledTimes(2);
});

it.each([
  { token: usdcFixture, returnKind: 'duplicate', instruction: 0 },
  { token: usdtFixture, returnKind: 'late', instruction: 1 },
  { token: usdcFixture, returnKind: 'underpaid', instruction: 0 },
  { token: usdtFixture, returnKind: 'underpaid', instruction: 1 },
])('ties a $returnKind token refund to the full receipt, mint and transfer instruction', ({ token, returnKind, instruction }) => {
  const q = { ...token.quote, returnKind, instruction, executionEnabled: true, validUntil: Math.floor(Date.now() / 1000) + 30 };
  const expected = token.message.replace('surplus refund', returnKind + ' refund')
    .replace('Original excess', 'Original receipt').replace(q.incoming + '/0', q.incoming + '/' + instruction)
    .replace('1800000000', String(q.validUntil));
  expect(refundMessage(q, q, q.wallet)).toBe(expected);
  const legacy = { ...token.quote, instruction, validUntil: q.validUntil };
  expect(() => refundMessage(legacy, q, q.wallet)).toThrow();
  for (const change of [{ returnKind: returnKind === 'late' ? 'duplicate' : 'late' },
    { mint: ready.wallet }, { instruction: 1 - instruction }]) {
    expect(() => refundMessage({ ...q, ...change }, q, q.wallet)).toThrow();
  }
  const invalid = { ...q, instruction: 2 };
  expect(() => refundMessage(invalid, invalid, q.wallet)).toThrow();
});

it.each([
  { name: 'USDC', tokenFixture: usdcFixture, net: '0.275259 USDC', funding: '0.309278 USDC' },
  { name: 'Project test USDT', tokenFixture: usdtFixture, net: '0.278572 USDT', funding: '0.306122 USDT' },
].flatMap(row => [ { ...row, kind: 'surplus' }, { ...row, kind: row.tokenFixture === usdcFixture ? 'duplicate' : 'late' } ]))(
  'shows the $name reserve separately for $kind and signs the same bytes as the refund service', async ({ name, tokenFixture, net, funding, kind }) => {
  const scope = kind === 'surplus' ? {} : { returnKind: kind, executionEnabled: true };
  const q = { ...tokenFixture.quote, ...scope, validUntil: Math.floor(Date.now() / 1000) + 30 };
  const item = { ...ready, ...scope, assetId: q.assetId, mint: q.mint, incoming: q.incoming, excessAtoms: q.excessAtoms, pendingAtoms: q.pendingAtoms };
  for (const change of [{ mint: ready.wallet }, { usdcUsd: '1' }, { tokenUsd: '1' },
    { assetId: 'solana-devnet:usdt:' + ready.wallet, mint: ready.wallet }, { fundingCapAtoms: '309279' }, { solUsd: '1e10' }, { netAtoms: '275260' }]) {
    expect(() => refundMessage({ ...q, ...change }, item, item.wallet)).toThrow();
  }
  const sign = vi.spyOn(signing, 'signLocalSolMessage').mockResolvedValueOnce('read').mockResolvedValueOnce('consent');
  vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith('/list')) {
      expect(options?.body).toMatchObject({ access: { assetId: q.assetId, wallet: q.wallet, readSignature: 'read' } });
      return decode({ data: { items: [item], hasMore: false } });
    }
    if (path.endsWith('/quote')) return decode({ data: q });
    expect(options?.body).toEqual({ eventIdx: q.eventIdx, quoteIdx: q.quoteIdx, walletSignature: 'consent', acceptFunding: true });
    return decode({ data: { ...q, state: 'authorized' } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><WalletPicker userIdx={idx}/></I18nextProvider>);
  await screen.findByRole('option', { name });
  fireEvent.change(await screen.findByLabelText('Original payment asset'), { target: { value: q.assetId } });
  fireEvent.click(screen.getByText('Sign to view refunds'));
  fireEvent.click(await screen.findByText('Get refund quote'));
  const confirm = await screen.findByRole('button', { name: 'Sign refund authorization' });
  expect(confirm).toBeDisabled();
  expect(screen.getByText(net)).toBeVisible();
  expect(screen.getByText(funding)).toBeVisible();
  expect(screen.getByText('Your estimated network fee in ' + name)).toBeVisible();
  if (kind !== 'surplus') expect(screen.getByText(kind === 'duplicate' ? 'Duplicate payment' : 'Late payment')).toBeVisible();
  const inquiry = new TextDecoder().decode(sign.mock.calls[0]![3]);
  expect(inquiry).toContain('Mint: ' + q.mint);
  expect(inquiry).toContain('DexWallet ' + (tokenFixture === usdtFixture ? 'Test USDT' : 'USDC') + ' surplus inquiry v1');
  fireEvent.click(screen.getByRole('checkbox'));
  fireEvent.click(confirm);
  expect(await screen.findByText('Approved · Awaiting platform signature')).toBeVisible();
  const expected = tokenFixture.message.replace('1800000000', String(q.validUntil)).replace('surplus refund', kind + ' refund')
    .replace('Original excess', kind === 'surplus' ? 'Original excess' : 'Original receipt');
  expect(new TextDecoder().decode(sign.mock.calls[1]![3])).toBe(expected);
});

it('verifies the exact Base signature bytes, cumulative failure cost and net above the JS safe integer limit', () => {
  const q = { ...baseFixture.quote, validUntil: Math.floor(Date.now() / 1000) + 30 };
  expect(baseRefundMessage(q, q, q.wallet)).toBe(baseFixture.message.replace('1800000000', String(q.validUntil)));
  expect(Array.from(baseSurplusDigest(baseFixture.message), byte => byte.toString(16).padStart(2, '0')).join('')).toBe(baseFixture.digest);
  expect(displayETH(q.netWei)).toBe('0.09007009254740993 ETH');
  for (const change of [{ netWei: '90070092547409931' }, { totalCapWei: q.budgetWei }, { budgetWei: '1e12' },
    { outgoing: q.incoming }, { sponsor: q.wallet }, { responsibility: 'platform' }, { wallet: q.collector }, { validUntil: 1 }]) {
    expect(() => baseRefundMessage({ ...q, ...change }, q, q.wallet)).toThrow();
  }
});

it.each([
  { fixture: baseFixture, returnKind: 'underpaid', symbol: 'ETH', reason: 'Underpayment' },
  { fixture: baseUsdcFixture, returnKind: 'underpaid', symbol: 'USDC', reason: 'Underpayment' },
  { fixture: baseFixture, returnKind: 'duplicate', symbol: 'ETH', reason: 'Duplicate payment' },
  { fixture: baseUsdcFixture, returnKind: 'late', symbol: 'USDC', reason: 'Late payment' },
])('only signs the entire $returnKind Base $symbol receipt when enabled', async ({ fixture, returnKind, symbol, reason }) => {
  const q = { ...fixture.quote, validUntil: Math.floor(Date.now() / 1000) + 30, returnKind };
  const expected = fixture.message.replace('1800000000', String(q.validUntil))
    .replace('surplus refund', returnKind + ' refund').replace('Original excess', 'Original receipt');
  expect(baseRefundMessage(q, q, q.wallet)).toBe(expected);
  expect(() => baseRefundMessage(q, fixture.quote, q.wallet)).toThrow();
  expect(() => baseRefundMessage({ ...q, returnKind: returnKind === 'late' ? 'duplicate' : 'late' }, q, q.wallet)).toThrow();
  const unknown = { ...q, returnKind: 'unknown' };
  expect(() => baseRefundMessage(unknown, unknown, q.wallet)).toThrow();
  const sign = vi.spyOn(eth, 'signBaseDigest').mockResolvedValueOnce('read').mockResolvedValueOnce('consent');
  let executionEnabled = false;
  vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode) => {
    if (path.endsWith('/list')) return decode({ data: { items: [q], hasMore: false } });
    if (path.endsWith('/quote')) return decode({ data: { ...q, executionEnabled } });
    return decode({ data: { ...q, executionEnabled, state: 'authorized' } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><WalletPicker userIdx={idx}/></I18nextProvider>);
  await screen.findByRole('option', { name: 'Base Sepolia · ' + symbol });
  fireEvent.change(screen.getByLabelText('Original payment asset'), { target: { value: q.assetId } });
  fireEvent.click(await screen.findByText('Sign to view refunds'));
  fireEvent.click(await screen.findByText('Get refund quote'));
  expect(await screen.findByText(/Estimate only/)).toBeVisible();
  expect(screen.getByText(reason)).toBeVisible();
  expect(screen.queryByText('Sign refund authorization')).toBeNull();
  expect(sign).toHaveBeenCalledTimes(1);
  executionEnabled = true;
  fireEvent.click(screen.getByText('Close quote'));
  fireEvent.click(await screen.findByText('Get refund quote'));
  fireEvent.click(await screen.findByText('Sign refund authorization'));
  expect(await screen.findByText('Approved · Awaiting platform signature')).toBeVisible();
  expect(sign.mock.calls[1]![3]).toEqual(baseSurplusDigest(expected));
});

it('separates Base wallet inquiry from the ETH fee approval and keeps unused gas pending', async () => {
  const q = { ...baseFixture.quote, validUntil: Math.floor(Date.now() / 1000) + 30 };
  const sign = vi.spyOn(eth, 'signBaseDigest').mockResolvedValueOnce('read').mockResolvedValueOnce('consent');
  let delivered = false;
  vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    expect(path.startsWith('/v1/user/base-surplus-returns/')).toBe(true);
    if (path.endsWith('/list')) {
      expect(options?.body).toMatchObject({ access: { wallet: q.wallet, readSignature: 'read' } });
      const row = delivered ? { ...q, state: 'residual', pendingAtoms: '100000000000', chargedAtoms: '1800000000000', sentAtoms: q.netAtoms } : q;
      return decode({ data: { items: [row], hasMore: false } });
    }
    if (path.endsWith('/quote')) return decode({ data: q });
    expect(options?.body).toEqual({ eventIdx: q.eventIdx, quoteIdx: q.quoteIdx, walletSignature: 'consent' });
    delivered = true;
    return decode({ data: { ...q, state: 'authorized' } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><WalletPicker userIdx={idx}/></I18nextProvider>);
  await screen.findByRole('option', { name: 'Base Sepolia · ETH' });
  fireEvent.change(screen.getByLabelText('Original payment asset'), { target: { value: 'base-sepolia:eth' } });
  fireEvent.click(await screen.findByText('Sign to view refunds'));
  fireEvent.click(await screen.findByText('Get refund quote'));
  const confirm = await screen.findByRole('button', { name: 'Sign refund authorization' });
  expect(screen.getByText('0.09007009254740993 ETH')).toBeVisible();
  expect(screen.getByText('0.0000019 ETH')).toBeVisible();
  expect(screen.getByText(/No second transfer/)).toBeVisible();
  expect(screen.queryByRole('checkbox')).toBeNull();
  fireEvent.click(confirm);
  expect(await screen.findByText('Approved · Awaiting platform signature')).toBeVisible();
  expect(sign.mock.calls[1]![3]).toEqual(baseSurplusDigest(baseFixture.message.replace('1800000000', String(q.validUntil))));
  fireEvent.click(screen.getByText('Refresh status'));
  expect(await screen.findByText('Refund received · Difference pending')).toBeVisible();
  expect(screen.getByText('0.0000001 ETH')).toBeVisible();
  expect(sign).toHaveBeenCalledTimes(2);
});

it('binds the Base USDC contract, log, locked rates and the exact truncated cap to the wallet signature', () => {
  const q = { ...baseUsdcFixture.quote, validUntil: Math.floor(Date.now() / 1000) + 30 };
  expect(baseRefundMessage(q, q, q.wallet)).toBe(baseUsdcFixture.message.replace('1800000000', String(q.validUntil)));
  expect(Array.from(baseSurplusDigest(baseUsdcFixture.message), byte => byte.toString(16).padStart(2, '0')).join('')).toBe(baseUsdcFixture.digest);
  for (const change of [{ assetId: 'base-sepolia:eth' }, { contract: q.wallet }, { logIndex: 4 }, { logIndex: -1 }, { ethUsd: '0' },
    { usdcUsd: '1' }, { budgetAtoms: '2449', netAtoms: '95347', totalCapAtoms: '4653' }, { chargedAtoms: '0' }]) {
    expect(() => baseRefundMessage({ ...q, ...change }, q, q.wallet)).toThrow();
  }
});

it('quotes USDC separately on Base, signs only after showing fees and clears proof when switching to ETH', async () => {
  const q = { ...baseUsdcFixture.quote, validUntil: Math.floor(Date.now() / 1000) + 30 };
  const sign = vi.spyOn(eth, 'signBaseDigest').mockResolvedValueOnce('read').mockResolvedValueOnce('consent');
  vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith('/list')) {
      expect(options?.body).toMatchObject({ access: { assetId: q.assetId, wallet: q.wallet, readSignature: 'read' } });
      return decode({ data: { items: [q], hasMore: false } });
    }
    if (path.endsWith('/quote')) return decode({ data: q });
    expect(options?.body).toEqual({ eventIdx: q.eventIdx, quoteIdx: q.quoteIdx, walletSignature: 'consent' });
    return decode({ data: { ...q, state: 'authorized' } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><WalletPicker userIdx={idx}/></I18nextProvider>);
  await screen.findByRole('option', { name: 'Base Sepolia · USDC' });
  const select = screen.getByLabelText('Original payment asset');
  fireEvent.change(select, { target: { value: q.assetId } });
  fireEvent.click(await screen.findByText('Sign to view refunds'));
  fireEvent.click(await screen.findByText('Get refund quote'));
  const confirm = await screen.findByRole('button', { name: 'Sign refund authorization' });
  expect(screen.getByText('ETH/USD 2400 · USDC/USD 0.98')).toBeVisible();
  for (const amount of ['0.000001 ETH', '0.002448 USDC', '0.004652 USDC', '0.095348 USDC']) {
    expect(screen.getByText(amount)).toBeVisible();
  }
  expect(sign).toHaveBeenCalledTimes(1);
  fireEvent.click(confirm);
  expect(await screen.findByText('Approved · Awaiting platform signature')).toBeVisible();
  expect(sign.mock.calls[1]![3]).toEqual(baseSurplusDigest(baseUsdcFixture.message.replace('1800000000', String(q.validUntil))));
  fireEvent.change(select, { target: { value: baseFixture.quote.assetId } });
  expect(screen.queryByText('0.095348 USDC')).toBeNull();
  expect(screen.getByText('Sign to view refunds')).toBeVisible();
});

it('binds the TON source, previous attempt and cumulative cap to a fixed transfer independently of recipient fees', () => {
  const q = { ...tonFixture.quote, validUntil: Math.floor(Date.now() / 1000) + 60 };
  expect(tonRefund.tonRefundMessage(q, q, q.wallet)).toBe(tonFixture.message.replace('1900000000', String(q.validUntil)));
  for (const patch of [
    { incoming: '9'.repeat(64) }, { outgoing: '9'.repeat(64) }, { sponsor: q.wallet }, { sendNano: q.estimatedGainNano },
    { estimatedGainNano: '0' }, { estimatedGainNano: '4000001' }, { totalCapNano: '900000' },
    { chargedNano: '0' }, { publicKey: '1'.repeat(64) }, { validUntil: 1 },
  ]) expect(() => tonRefund.tonRefundMessage({ ...q, ...patch }, q, q.wallet)).toThrow();
});

it.each(['duplicate', 'late', 'underpaid'])('requires the same %s reason on the TON or test USDT receipt and authorization', async returnKind => {
  for (const fixture of [tonFixture, jettonFixture]) {
    const q = { ...fixture.quote, returnKind, validUntil: Math.floor(Date.now() / 1000) + 120 };
    const expected = fixture.message.replace('surplus refund', returnKind + ' refund')
      .replace('Original excess', 'Original receipt').replace('1900000000', String(q.validUntil));
    expect(tonRefund.tonRefundMessage(q, q, q.wallet)).toBe(expected);
    expect(() => tonRefund.tonRefundMessage(q, fixture.quote, q.wallet)).toThrow();
    const unknown = { ...q, returnKind: 'wrong' };
    expect(() => tonRefund.tonRefundMessage(unknown, unknown, q.wallet)).toThrow();
    await expect(tonRefund.approveTonRefund(idx, 'local0', q.wallet, q, { ...q, executionEnabled: false },
      new AbortController().signal, true)).rejects.toThrow(/estimate only/);
  }
});

it('shows TON sent and net wallet gain separately and keeps a residual read-only', async () => {
  const q = tonFixture.quote;
  const original = { ...q, returnKind: 'duplicate', sentNano: q.sendNano, gainNano: q.estimatedGainNano, lastFeeNano: '387735',
    pendingNano: '512265', chargedNano: '487735', state: 'residual' };
  vi.spyOn(tonRefund, 'proveTonWallet').mockResolvedValue({ wallet: q.wallet, publicKey: q.publicKey,
    readSignature: 'query', readUntil: Math.floor(Date.now() / 1000) + 240 });
  vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode) => {
    expect(path).toBe('/v1/user/ton-surplus-returns/list');
    return decode({ data: { items: [original], hasMore: false } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><WalletPicker userIdx={idx}/></I18nextProvider>);
  await screen.findByRole('option', { name: 'TON Testnet · TON' });
  fireEvent.change(screen.getByLabelText('Original payment asset'), { target: { value: q.assetId } });
  fireEvent.click(await screen.findByText('Sign to view refunds'));
  expect(await screen.findByText('0.003963572 TON')).toBeVisible();
  expect(screen.getByText('Duplicate payment')).toBeVisible();
  expect(screen.getByText('0.004 TON')).toBeVisible();
  expect(screen.getByText('0.000512265 TON')).toBeVisible();
  expect(screen.queryByText('Get refund quote')).toBeNull();
});

it('checks test USDT, the combined TON budget, both rates and the original wallet before signing', async () => {
  const q = { ...jettonFixture.quote, validUntil: Math.floor(Date.now() / 1000) + 120 };
  expect(tonRefund.tonRefundMessage(q, q, q.wallet)).toBe(jettonFixture.message.replace('1900000000', String(q.validUntil)));
  for (const patch of [{ assetId: tonFixture.quote.assetId }, { assetId: q.assetId + 'x' }, { sendAtoms: '25249' },
    { tonUsd: '2.51' }, { usdtUsd: '1' }, { totalCapAtoms: '24753' }, { estimatedFundingNano: '8000000' },
    { wallet: q.sponsor }, { chargedAtoms: '2474' }, { responsibility: 'platform' }]) {
    expect(() => tonRefund.tonRefundMessage({ ...q, ...patch }, q, q.wallet)).toThrow();
  }
  await expect(tonRefund.approveTonRefund(idx, 'local0', q.wallet, q, { ...q, executionEnabled: false }, new AbortController().signal, true)).rejects.toThrow(/estimate only/);
  await expect(tonRefund.approveTonRefund(idx, 'local0', q.wallet, q, q, new AbortController().signal, false)).rejects.toThrow(/funding/);
});

it.each([
  { fixture: tonFixture, returnKind: 'duplicate', enabled: false },
  { fixture: jettonFixture, returnKind: 'late', enabled: false },
  { fixture: jettonFixture, returnKind: 'late', enabled: true },
])('gates TON $returnKind refund and reserve consent for $fixture.quote.assetId with execution $enabled', async ({ fixture, returnKind, enabled }) => {
  const q = { ...fixture.quote, returnKind, executionEnabled: enabled || undefined, validUntil: Math.floor(Date.now() / 1000) + 120 };
  vi.spyOn(tonRefund, 'proveTonWallet').mockResolvedValue({ assetId: q.assetId, wallet: q.wallet, publicKey: q.publicKey,
    readSignature: 'query', readUntil: Math.floor(Date.now() / 1000) + 240 });
  vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode) => {
    if (path.endsWith('/list')) return decode({ data: { items: [q], hasMore: false } });
    expect(path).toBe('/v1/user/ton-surplus-returns/quote');
    return decode({ data: q });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><WalletPicker userIdx={idx}/></I18nextProvider>);
  await screen.findByRole('option', { name: fixture === tonFixture ? 'TON Testnet · TON' : /TON Testnet .*USDT/ });
  fireEvent.change(screen.getByLabelText('Original payment asset'), { target: { value: q.assetId } });
  fireEvent.click(await screen.findByText('Sign to view refunds'));
  fireEvent.click(await screen.findByText('Get refund quote'));
  if (!enabled) {
    expect(await screen.findByText(/Estimate only/)).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Sign refund authorization' })).toBeNull();
    expect(screen.queryByRole('checkbox')).toBeNull();
    return;
  }
  const button = await screen.findByRole('button', { name: 'Sign refund authorization' });
  expect(button).toBeDisabled();
  expect(screen.getByText('0.025248 USDT')).toBeVisible();
  expect(screen.getByText('0.024752 USDT')).toBeVisible();
  expect(screen.getByText('0.000014129 TON')).toBeVisible();
  fireEvent.click(screen.getByRole('checkbox'));
  expect(button).toBeEnabled();
});

const supplement = {
  assetId: ready.assetId,
  merchantIdx: '01234567890123458', requestIdx: '01234567890123459', proposalIdx: 'd'.repeat(32),
  wallet: ready.wallet, collector: ready.collector, totalAtoms: '1000000000', confirmed: false,
  first: { eventIdx: ready.eventIdx, signature: ready.incoming, instruction: 0, atoms: '700000000' },
  second: { eventIdx: '01234567890123460', signature: outgoing, instruction: 1, atoms: '300000000' },
};

it('separates SOL inquiry from confirmation and checks both signed receipt instructions', async () => {
  const sign = vi.spyOn(signing, 'signLocalSolMessage').mockResolvedValueOnce('read-proof').mockResolvedValueOnce('wallet-confirmation');
  const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path === '/v1/user/sol-supplements/list') {
      expect(options?.body).toMatchObject({ wallet: ready.wallet, page: 1, readSignature: 'read-proof' });
      return decode({ data: { items: [supplement], hasMore: false } });
    }
    expect(path).toBe('/v1/user/sol-supplements/confirm');
    expect(options?.body).toEqual({ requestIdx: supplement.requestIdx, proposalIdx: supplement.proposalIdx,
      signedUntil: expect.any(Number), walletSignature: 'wallet-confirmation' });
    return decode({ data: { ...supplement, confirmed: true } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><WalletPicker userIdx={idx} supplement/></I18nextProvider>);
  fireEvent.click(await screen.findByRole('button', { name: 'Sign to view receipts' }));
  const button = await screen.findByRole('button', { name: 'Sign to link both receipts' });
  expect(screen.getByText('1 SOL')).toBeVisible();
  expect(screen.getByText(/0\.3 SOL/)).toBeVisible();
  expect(sign).toHaveBeenCalledTimes(1);
  expect(new TextDecoder().decode(sign.mock.calls[0]![3])).toContain('Read paired receipts only. No allocation, payment or fee authorization.');
  fireEvent.click(button);
  expect(await screen.findByText('Receipts linked')).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Sign to link both receipts' })).toBeNull();
  expect(request).toHaveBeenCalledTimes(2);
  expect(new TextDecoder().decode(sign.mock.calls[1]![3])).toEqual([
    'DexWallet SOL supplement v1', 'Network: solana-devnet', 'Account: ' + idx, 'Wallet: ' + ready.wallet,
    'Collector: ' + ready.collector, 'Merchant: ' + supplement.merchantIdx, 'Request: ' + supplement.requestIdx,
    'Proposal: ' + supplement.proposalIdx, 'First: ' + ready.eventIdx + ' ' + ready.incoming + ' 0 700000000',
    'Second: ' + supplement.second.eventIdx + ' ' + outgoing + ' 1 300000000', 'Total lamports: 1000000000',
    'Apply these two receipts only. No new transfer or fee.',
    'Valid until (Unix): ' + (request.mock.calls[1]![2]?.body as { signedUntil: number }).signedUntil,
  ].join('\n'));
});

it('rejects mismatched or reused SOL receipts before asking the local wallet to sign', async () => {
  const sign = vi.spyOn(signing, 'signLocalSolMessage').mockResolvedValue('proof');
  for (const changed of [
    { confirmed: true }, { totalAtoms: '1000000001' }, { wallet: ready.collector },
    { second: { ...supplement.second, signature: ready.incoming } }, { second: { ...supplement.second, eventIdx: ready.eventIdx } },
  ]) {
    await expect(confirmSupplement(idx, 'local0', ready.wallet, ready.assetId, { ...supplement, ...changed }, new AbortController().signal)).rejects.toThrow();
  }
  expect(sign).not.toHaveBeenCalled();
});

for (const [label, fixture] of [['USDC', usdcFixture], ['Test USDT', usdtFixture]] as const) {
  it('binds ' + label + ' receipt inquiry and confirmation to one selected mint', async () => {
    const { assetId, mint } = fixture.quote;
    const item = {
      ...supplement, assetId, mint, totalAtoms: '1000000',
      first: { ...supplement.first, instruction: 1, atoms: '700001' },
      second: { ...supplement.second, instruction: 0, atoms: '299999' },
    };
    const sign = vi.spyOn(signing, 'signLocalSolMessage').mockResolvedValue('proof');
    vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
      if (path.endsWith('/list')) {
        expect(options?.body).toMatchObject({ assetId, wallet: ready.wallet, readSignature: 'proof' });
        return decode({ data: { items: [item], hasMore: false } });
      }
      return decode({ data: { ...item, confirmed: true } });
    });
    const i18n = await createAppI18n('user', appResources, 'en');
    render(<I18nextProvider i18n={i18n}><WalletPicker userIdx={idx} supplement/></I18nextProvider>);
    const select = await screen.findByLabelText('Payment asset');
    await waitFor(() => expect(select.querySelector('option[value="' + assetId + '"]')).toBeTruthy());
    fireEvent.change(select, { target: { value: assetId } });
    fireEvent.click(await screen.findByRole('button', { name: 'Sign to view receipts' }));
    const button = await screen.findByRole('button', { name: 'Sign to link both receipts' });
    expect(screen.getByText(mint)).toBeVisible();
    expect(screen.getByText('1 ' + (label === 'USDC' ? 'USDC' : 'USDT'))).toBeVisible();
    expect(screen.getByText(/0\.299999 /)).toBeVisible();
    const scope = '\nNetwork: solana-devnet\nMint: ' + mint + '\nDecimals: 6\nAccount: ' + idx;
    expect(new TextDecoder().decode(sign.mock.calls[0]![3])).toContain('DexWallet ' + label + ' supplement inquiry v1' + scope);
    fireEvent.click(button);
    expect(await screen.findByText('Receipts linked')).toBeVisible();
    const message = new TextDecoder().decode(sign.mock.calls[1]![3]);
    expect(message).toContain('DexWallet ' + label + ' supplement v1' + scope);
    expect(message).toContain('First: ' + ready.eventIdx + ' ' + ready.incoming + ' 1 700001\nSecond: ' +
      item.second.eventIdx + ' ' + outgoing + ' 0 299999\nTotal atoms: 1000000\n');
    const other = label === 'USDC' ? usdtFixture.quote : usdcFixture.quote;
    for (const fields of [{ mint: other.mint }, { assetId: other.assetId, mint: other.mint }, { totalAtoms: '999999' }]) {
      await expect(confirmSupplement(idx, 'local0', ready.wallet, assetId, { ...item, ...fields }, new AbortController().signal)).rejects.toThrow();
    }
    expect(sign).toHaveBeenCalledTimes(2);
    fireEvent.change(select, { target: { value: ready.assetId } });
    expect(screen.queryByText(mint)).toBeNull();
  });
}

for (const symbol of ['ETH', 'USDC'] as const) {
  it('checks Base ' + symbol + ' receipt amounts and identities before signing the displayed pair', async () => {
    const token = symbol === 'USDC';
    const { wallet, collector, incoming, outgoing } = baseFixture.quote;
    const assetId = token ? baseUsdcFixture.quote.assetId : baseFixture.quote.assetId;
    const item = {
      ...supplement, assetId, wallet, collector, ...(token ? { contract: baseUsdcFixture.quote.contract } : {}),
      totalAtoms: token ? '1000000' : '20000000000000000001',
      first: { eventIdx: ready.eventIdx, txHash: incoming, logIndex: token ? 5 : 0, atoms: token ? '700001' : '20000000000000000000' },
      second: { eventIdx: supplement.second.eventIdx, txHash: outgoing, logIndex: token ? 6 : 0, atoms: token ? '299999' : '1' },
    };
    const sign = vi.spyOn(eth, 'signBaseDigest').mockResolvedValueOnce('query').mockResolvedValueOnce('apply');
    const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
      if (path === '/v1/user/base-supplements/list') {
        expect(options?.body).toMatchObject({ wallet, assetId, readSignature: 'query' });
        return decode({ data: { items: [item], hasMore: false } });
      }
      expect(path).toBe('/v1/user/base-supplements/confirm');
      expect(options?.body).toEqual({ requestIdx: item.requestIdx, proposalIdx: item.proposalIdx, signedUntil: expect.any(Number), walletSignature: 'apply' });
      return decode({ data: { ...item, confirmed: true } });
    });
    const i18n = await createAppI18n('user', appResources, 'en');
    render(<I18nextProvider i18n={i18n}><WalletPicker userIdx={idx} supplement/></I18nextProvider>);
    await screen.findByRole('option', { name: 'Base Sepolia · ' + symbol });
    const select = screen.getByLabelText('Payment asset');
    fireEvent.change(select, { target: { value: assetId } });
    fireEvent.click(await screen.findByRole('button', { name: 'Sign to view receipts' }));
    const button = await screen.findByRole('button', { name: 'Sign to link both receipts' });
    expect(screen.getByText(token ? '1 USDC' : '20.000000000000000001 ETH')).toBeVisible();
    if (token) expect(screen.getByText(baseUsdcFixture.quote.contract)).toBeVisible();
    const prefix = (action: string) => [
      'DexWallet ' + symbol + ' ' + action + ' v1', 'Network: base-sepolia (84532)',
      ...(token ? ['Contract: ' + item.contract, 'Decimals: 6'] : ['Decimals: 18']),
      'Account: ' + idx, 'Wallet: ' + wallet,
    ];
    expect(sign.mock.calls[0]![3]).toEqual(baseSurplusDigest([
      ...prefix('supplement inquiry'), 'Read paired receipts only. No allocation, payment or fee authorization.',
      'Valid until (Unix): ' + (request.mock.calls[0]![2]?.body as { readUntil: number }).readUntil,
    ].join('\n')));
    for (const change of [
      { wallet: collector }, { contract: wallet }, { totalAtoms: '1' }, { totalAtoms: (1n << 256n).toString() },
      { second: { ...item.second, txHash: incoming } }, { second: { ...item.second, logIndex: token ? -1 : 1 } },
      { first: { ...item.first, eventIdx: item.second.eventIdx } },
    ]) {
      await expect(confirmSupplement(idx, 'local0', wallet, assetId, { ...item, ...change }, new AbortController().signal)).rejects.toThrow();
    }
    expect(sign).toHaveBeenCalledTimes(1);
    fireEvent.click(button);
    expect(await screen.findByText('Receipts linked')).toBeVisible();
    expect(sign.mock.calls[1]![3]).toEqual(baseSurplusDigest([
      ...prefix('supplement'), 'Collector: ' + collector, 'Merchant: ' + item.merchantIdx,
      'Request: ' + item.requestIdx, 'Proposal: ' + item.proposalIdx,
      'First: ' + [item.first.eventIdx, incoming, item.first.logIndex, item.first.atoms].join(' '),
      'Second: ' + [item.second.eventIdx, outgoing, item.second.logIndex, item.second.atoms].join(' '),
      'Total atoms: ' + item.totalAtoms, 'Apply these two receipts only. No new transfer or fee.',
      'Valid until (Unix): ' + (request.mock.calls[1]![2]?.body as { signedUntil: number }).signedUntil,
    ].join('\n')));
    fireEvent.change(select, { target: { value: ready.assetId } });
    expect(screen.queryByText('Receipts linked')).toBeNull();
  });
}

for (const token of [false, true]) {
  it('binds ' + (token ? 'test USDT and its memo' : 'TON') + ' to two recipient transactions and the original wallet', async () => {
    const { wallet, collector, incoming, outgoing, publicKey } = tonFixture.quote;
    const assetId = token ? jettonFixture.quote.assetId : tonFixture.quote.assetId;
    const master = jettonFixture.quote.assetId.slice('ton-testnet:usdt:'.length);
    const memo = 'dw:' + 'a'.repeat(32);
    const item = {
      ...supplement, assetId, wallet, collector, ...(token ? { master, memo } : {}),
      first: { eventIdx: ready.eventIdx, txHash: incoming, atoms: token ? '700001' : '10000000000000000000' },
      second: { eventIdx: supplement.second.eventIdx, txHash: outgoing, atoms: token ? '299999' : '1' },
      totalAtoms: token ? '1000000' : '10000000000000000001',
    };
    const sign = vi.spyOn(tonRefund, 'signTonStatement')
      .mockResolvedValueOnce({ publicKey, signature: 'query' }).mockResolvedValueOnce({ publicKey, signature: 'apply' });
    const request = vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, options) => {
      if (path === '/v1/user/ton-supplements/list') {
        expect(options?.body).toMatchObject({ wallet, assetId, publicKey, readSignature: 'query' });
        return decode({ data: { items: [item], hasMore: false } });
      }
      expect(path).toBe('/v1/user/ton-supplements/confirm');
      expect(options?.body).toEqual({ requestIdx: item.requestIdx, proposalIdx: item.proposalIdx, publicKey,
        signedUntil: expect.any(Number), walletSignature: 'apply' });
      return decode({ data: { ...item, confirmed: true } });
    });
    const i18n = await createAppI18n('user', appResources, 'en');
    render(<I18nextProvider i18n={i18n}><WalletPicker userIdx={idx} supplement/></I18nextProvider>);
    await screen.findByRole('option', { name: token ? /TON Testnet .*USDT/ : 'TON Testnet · TON' });
    const select = screen.getByLabelText('Payment asset');
    fireEvent.change(select, { target: { value: assetId } });
    fireEvent.click(await screen.findByRole('button', { name: 'Sign to view receipts' }));
    const button = await screen.findByRole('button', { name: 'Sign to link both receipts' });
    expect(screen.getByText(token ? '1 USDT' : '10000000000.000000001 TON')).toBeVisible();
    expect(screen.getByText(new RegExp(incoming))).toBeVisible();
    expect(screen.getByText(new RegExp(outgoing))).toBeVisible();
    if (token) {
      expect(screen.getByText(master)).toBeVisible();
      expect(screen.getByText(memo)).toBeVisible();
    }
    const prefix = (action: string) => [
      'DexWallet ' + (token ? 'TON test USDT' : 'TON') + ' ' + action + ' v1', 'Network: ton-testnet (-3)',
      ...(token ? ['Master: ' + master, 'Decimals: 6'] : ['Decimals: 9']), 'Account: ' + idx, 'Wallet: ' + wallet,
    ];
    expect(sign.mock.calls[0]![3]).toBe([
      ...prefix('supplement inquiry'), 'Read paired receipts only. No allocation, payment or fee authorization.',
      'Valid until (Unix): ' + (request.mock.calls[0]![2]?.body as { readUntil: number }).readUntil,
    ].join('\n'));
    for (const change of [
      { wallet: collector }, { master: collector }, { memo: 'other order' }, { totalAtoms: '1' },
      { second: { ...item.second, txHash: incoming } }, { second: { ...item.second, txHash: '0x' + outgoing } },
      { first: { ...item.first, atoms: (1n << 120n).toString() }, totalAtoms: ((1n << 120n) + BigInt(item.second.atoms)).toString() },
    ]) {
      await expect(confirmSupplement(idx, 'local0', wallet, assetId, { ...item, ...change }, new AbortController().signal)).rejects.toThrow();
    }
    expect(sign).toHaveBeenCalledTimes(1);
    fireEvent.click(button);
    expect(await screen.findByText('Receipts linked')).toBeVisible();
    expect(sign.mock.calls[1]![3]).toBe([
      ...prefix('supplement'), 'Collector: ' + collector, ...(token ? ['Memo: ' + memo] : []), 'Merchant: ' + item.merchantIdx,
      'Request: ' + item.requestIdx, 'Proposal: ' + item.proposalIdx,
      'First: ' + [item.first.eventIdx, incoming, 0, item.first.atoms].join(' '),
      'Second: ' + [item.second.eventIdx, outgoing, 0, item.second.atoms].join(' '),
      'Total atoms: ' + item.totalAtoms, 'Apply these two receipts only. No new transfer or fee.',
      'Valid until (Unix): ' + (request.mock.calls[1]![2]?.body as { signedUntil: number }).signedUntil,
    ].join('\n'));
    fireEvent.change(select, { target: { value: ready.assetId } });
    expect(screen.queryByText('Receipts linked')).toBeNull();
  });
}

it('rebuilds the two-signer shortfall transfer and rejects a changed gap, collector, or fee', () => {
  const q = shortfall.quote;
  vi.spyOn(Date, 'now').mockReturnValue((q.validUntil - 45) * 1000);
  expect(Buffer.from(shortfallMessage(idx, q.wallet, q, q)).toString('base64')).toBe(shortfall.message);
  for (const patch of [{ collector: q.wallet }, { dueLamports: '300000001' }, { responsibility: 'platform' },
    { priorUsd: '0.00' }, { firstSignature: outgoing }, { feeUsd: '0.02' }, { validUntil: 1 }]) {
    expect(() => shortfallMessage(idx, q.wallet, q, { ...q, ...patch })).toThrow();
  }
});

it.each([true, false])('separates active SOL payment from receipt linking, execution %s', async enabled => {
  const q = { ...shortfall.quote, executionEnabled: enabled };
  vi.spyOn(Date, 'now').mockReturnValue((q.validUntil - 45) * 1000);
  const sign = vi.spyOn(signing, 'signLocalSolMessage').mockResolvedValueOnce('read').mockResolvedValueOnce('pay');
  vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, opts) => {
    if (path.endsWith('/list')) return decode({ data: { items: [q], hasMore: false } });
    if (path.endsWith('/quote')) return decode({ data: q });
    expect(path).toBe('/v1/user/sol-shortfalls/authorize');
    expect(opts?.body).toEqual({ attemptIdx: q.attemptIdx, walletSignature: 'pay' });
    return decode({ data: { ...q, state: 'authorized' } });
  });
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><WalletPicker userIdx={idx} supplement/></I18nextProvider>);
  fireEvent.click(await screen.findByText('Pay missing SOL'));
  fireEvent.click(await screen.findByText('Sign to view shortfalls'));
  fireEvent.click(await screen.findByText('Get payment quote'));
  expect(await screen.findByText('0.00001 SOL')).toBeVisible();
  expect(screen.getByText('0.3 SOL')).toBeVisible();
  expect(sign).toHaveBeenCalledTimes(1);
  if (!enabled) {
    expect(screen.queryByText('Sign and pay 0.3 SOL')).toBeNull();
    expect(screen.getByText(/Estimate only/)).toBeVisible();
    return;
  }
  fireEvent.click(screen.getByText('Sign and pay 0.3 SOL'));
  expect(await screen.findByText('Signed, awaiting platform submission')).toBeVisible();
  expect(Buffer.from(sign.mock.calls[1]![3]).toString('base64')).toBe(shortfall.message);
});

for (const sample of tokenShortfalls) {
  const q = sample.quote;
  const usdc = q.assetId === 'solana-devnet:usdc';
  const unit = usdc ? 'USDC' : 'USDT';
  it('binds the exact ' + unit + ' shortfall mint, amount, instruction and rate', () => {
    vi.spyOn(Date, 'now').mockReturnValue((q.validUntil - 45) * 1000);
    const build = (patch = {}) => shortfallMessage(idx, q.wallet, q, { ...q, ...patch });
    expect(Buffer.from(build()).toString('base64')).toBe(sample.message);
    for (const patch of [
      { mint: q.wallet }, { assetId: ready.assetId }, { firstInstruction: usdc ? 1 : 0 },
      { dueAtoms: '300000' }, { dueLamports: '299999' }, { tokenUsd: '0' }, { tokenUsd: undefined },
    ]) expect(() => build(patch)).toThrow();
    expect(Buffer.from(build({ tokenUsd: '1.05' })).toString('base64')).not.toBe(sample.message);
  });

  it('shows the ' + unit + ' gap separately from SOL fees, then signs the token transfer', async () => {
    vi.spyOn(Date, 'now').mockReturnValue((q.validUntil - 45) * 1000);
    const sign = vi.spyOn(signing, 'signLocalSolMessage').mockResolvedValueOnce('read').mockResolvedValueOnce('pay');
    vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, opts) => {
      if (path.endsWith('/authorize')) {
        expect(opts?.body).toEqual({ attemptIdx: q.attemptIdx, walletSignature: 'pay' });
        return decode({ data: { ...q, state: 'authorized' } });
      }
      expect(opts?.body).toMatchObject({ assetId: q.assetId, wallet: q.wallet, readSignature: 'read' });
      if (path.endsWith('/list')) return decode({ data: { items: [q], hasMore: false } });
      return decode({ data: q });
    });
    const i18n = await createAppI18n('user', appResources, 'en');
    render(<I18nextProvider i18n={i18n}><WalletPicker userIdx={idx} supplement/></I18nextProvider>);
    const label = usdc ? 'USDC' : 'Project test USDT';
    await screen.findByRole('option', { name: label });
    const select = screen.getByLabelText('Payment asset');
    fireEvent.change(select, { target: { value: q.assetId } });
    fireEvent.click(await screen.findByText('Pay missing ' + label));
    fireEvent.click(await screen.findByText('Sign to view shortfalls'));
    fireEvent.click(await screen.findByText('Get payment quote'));
    expect(await screen.findByText('0.00001 SOL')).toBeVisible();
    expect(screen.getByText('0.299999 ' + unit)).toBeVisible();
    expect(screen.getByText(q.tokenUsd)).toBeVisible();
    expect(new TextDecoder().decode(sign.mock.calls[0]![3])).toContain('Mint: ' + q.mint + '\nDecimals: 6');
    fireEvent.click(screen.getByText('Sign and pay 0.299999 ' + unit));
    expect(await screen.findByText('Signed, awaiting platform submission')).toBeVisible();
    expect(Buffer.from(sign.mock.calls[1]![3]).toString('base64')).toBe(sample.message);
    fireEvent.change(select, { target: { value: ready.assetId } });
    expect(screen.queryByText('Signed, awaiting platform submission')).toBeNull();
  });
}

for (const { quote: q } of baseShortfalls) {
  const native = q.assetId === 'base-sepolia:eth';
  const unit = native ? 'ETH' : 'USDC';
  it('binds Base ' + unit + ' to the exact gap, fee and previous receipt', () => {
    vi.spyOn(Date, 'now').mockReturnValue((q.validUntil - 20) * 1000);
    const build = (patch = {}) => baseShortfallDigest(idx, q.wallet, q, { ...q, ...patch });
    expect('0x' + Buffer.from(build()).toString('hex')).toBe(q.digest);
    for (const patch of [{ firstInstruction: 8 }, { feeUsd: '0.31' }, { feeCapWei: '100000000000000' }, { priorUsd: '0.00' },
      { assetUsd: '0.98' }, { validBefore: q.validBefore + 1 }, { firstSignature: '0x' + 'b'.repeat(64) }, { dueAtoms: '5' }]) {
      expect(() => build(patch)).toThrow();
    }
  });
  it('shows the Base ' + unit + ' gap and separate USD limit before wallet consent', async () => {
    vi.spyOn(Date, 'now').mockReturnValue((q.validUntil - 20) * 1000);
    const sign = vi.spyOn(eth, 'signBaseDigest').mockResolvedValueOnce('read').mockResolvedValueOnce('pay');
    vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, opts) => {
      if (path === '/v1/user/base-shortfalls/list') return decode({ data: { items: [q], hasMore: false } });
      if (path === '/v1/user/base-shortfalls/quote') return decode({ data: q });
      expect(path).toBe('/v1/user/base-shortfalls/authorize');
      expect(opts?.body).toEqual({ attemptIdx: q.attemptIdx, walletSignature: 'pay' });
      return decode({ data: { ...q, state: 'authorized' } });
    });
    const i18n = await createAppI18n('user', appResources, 'en');
    render(<I18nextProvider i18n={i18n}><WalletPicker userIdx={idx} supplement/></I18nextProvider>);
    await screen.findByRole('option', { name: 'Base Sepolia · ' + unit });
    fireEvent.change(screen.getByLabelText('Payment asset'), { target: { value: q.assetId } });
    fireEvent.click(await screen.findByText('Pay missing ' + unit));
    fireEvent.click(await screen.findByText('Sign to view shortfalls'));
    fireEvent.click(await screen.findByText('Get payment quote'));
    expect(await screen.findByText('0.30 USD')).toBeVisible();
    expect(screen.getByText('0.01 USD')).toBeVisible();
    expect(sign).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByText('Sign and pay ' + (native ? '0.001 ETH' : '1 USDC')));
    expect(await screen.findByText('Signed, awaiting platform submission')).toBeVisible();
    expect('0x' + Buffer.from(sign.mock.calls[1]![3]).toString('hex')).toBe(q.digest);
  });
}

for (const { quote: q } of tonShortfalls) {
  const unit = q.assetId === 'ton-testnet:ton' ? 'TON' : 'test USDT';
  it('reconstructs both W5 and USD consents for the exact ' + unit + ' memo and amount', () => {
    vi.spyOn(Date, 'now').mockReturnValue((q.validUntil - 20) * 1000);
    const build = (patch = {}) => tonShortfallDigests(idx, q.wallet, q, { ...q, ...patch });
    expect(build().user.toString('hex')).toBe(q.authorizationHash);
    expect(build().order.toString('hex')).toBe(q.digest);
    for (const patch of [{ memo: 'dw:' + 'b'.repeat(32) }, { feeUsd: '0.11' }, { walletPaidNano: '11' }, { priorUsd: '0.00' },
      { assetUsd: '0.98' }, { validBefore: q.validBefore + 1 }, { firstSignature: 'b'.repeat(64) }, { dueAtoms: '5' },
      { userSeqno: 21 }, { emulatedHash: 'a'.repeat(64) }, { platformKey: q.userKey }]) {
      expect(() => build(patch)).toThrow();
    }
  });
  it('separates the read proof from the ' + unit + ' shortfall authorization', async () => {
    vi.spyOn(Date, 'now').mockReturnValue((q.validUntil - 20) * 1000);
    vi.spyOn(tonRefund, 'signTonStatement').mockResolvedValue({ signature: 'read', publicKey: q.userKey });
    const sign = vi.spyOn(local, 'signWithMaterial').mockResolvedValue({ walletSignature: 'pay', orderSignature: 'consent' });
    vi.spyOn(api, 'userRequest').mockImplementation(async (path, decode, opts) => {
      if (path === '/v1/user/ton-shortfalls/list') {
        expect(opts?.body).toMatchObject({ readSignature: 'read', publicKey: q.userKey });
        return decode({ data: { items: [q], hasMore: false } });
      }
      if (path === '/v1/user/ton-shortfalls/quote') return decode({ data: q });
      expect(path).toBe('/v1/user/ton-shortfalls/authorize');
      expect(opts?.body).toEqual({ attemptIdx: q.attemptIdx, walletSignature: 'pay', orderSignature: 'consent' });
      return decode({ data: { ...q, state: 'authorized' } });
    });
    const i18n = await createAppI18n('user', appResources, 'en');
    render(<I18nextProvider i18n={i18n}><ActiveShortfalls userIdx={idx} id="local" wallet={q.wallet} asset={q.assetId}/></I18nextProvider>);
    fireEvent.click(await screen.findByText('Sign to view shortfalls'));
    fireEvent.click(await screen.findByText('Get payment quote'));
    expect(await screen.findByText(q.feeUsd + ' USD')).toBeVisible();
    expect(screen.getByText(q.memo)).toBeVisible();
    expect(screen.getByText('0.01 USD')).toBeVisible();
    expect(sign).not.toHaveBeenCalled();
    fireEvent.click(screen.getByText(/^Sign and pay /));
    expect(await screen.findByText('Signed, awaiting platform submission')).toBeVisible();
    expect(sign).toHaveBeenCalledTimes(1);
  });
}
