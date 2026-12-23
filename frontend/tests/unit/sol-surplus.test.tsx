import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { createAppI18n, I18nextProvider } from '@dexwallet/i18n';
import { ApiError } from '@dexwallet/api-client';
import { afterEach, expect, it, vi } from 'vitest';
import type { SolSurplusItem } from '../../packages/api-contract/src/platform';
import { appResources } from '../../apps/user/src/locales';
import * as api from '../../apps/user/src/api/account';
import * as signing from '../../apps/user/src/app/native/chain-transfer/sign-local-sol';
import { displaySOL, refundMessage } from '../../apps/user/src/app/native/chain-transfer/sol-surplus';
import { WalletPicker } from '../../apps/user/src/view/sol-surplus';

const idx = '01234567890123456';
const ready: SolSurplusItem = {
  eventIdx: '01234567890123457', state: 'ready', responsibility: 'payer',
  wallet: '9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf',
  collector: '7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5',
  incoming: 'sp23awBQvj6YTdUpDxHoJ84YugvN8mEXQCzQVdsasGiwNbGLbHfAEU6Dxdkm3uLRt8qv3wcihJEZNuaMrYiGBzf',
  instruction: 0, excessLamports: '50000', pendingLamports: '50000', chargedLamports: '0',
};
const outgoing = '3oXnmVKeXeeYxsCZoqVzbivccJPh1yZ6781WqkAqRn7DTH7Z1gcoy52AAhn8rB6Fjm1UQxJiy1VQeFk5Hz31fGLi';
const quote = {
  ...ready, quoteIdx: 'f'.repeat(32), sponsor: 'DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN',
  feeLamports: '5000', netLamports: '45000', totalCapLamports: '5000', validUntil: Math.floor(Date.now() / 1000) + 600,
};

vi.mock('../../apps/user/src/app/native/local-wallet/repository', () => ({
  listWalletRecords: async () => [ready.wallet, ready.collector].map((address, i) => ({
    walletId: 'local' + i, name: 'Wallet ' + i, available: true, state: 'ready', accounts: [{ network: 'solana', address }],
  })),
}));
afterEach(() => vi.restoreAllMocks());

it('binds the original payment and previous attempt, recomputes each fee and checks the exact net with integer amounts', () => {
  expect(displaySOL('9007199254740993')).toBe('9007199.254740993 SOL');
  expect(displaySOL('1')).toBe('0.000000001 SOL');
  for (const change of [
    { wallet: ready.collector }, { incoming: outgoing }, { instruction: 1 }, { outgoing }, { collector: ready.wallet },
    { sponsor: 'junk\nNet refund: 1' }, { validUntil: 1 }, { netLamports: '45001' }, { totalCapLamports: '10000' },
    { feeLamports: '-1' }, { netLamports: '0' }, { responsibility: 'platform' }, { excessLamports: '50001' },
  ]) expect(() => refundMessage({ ...quote, ...change }, ready, ready.wallet)).toThrow();
  const platform = { ...quote, responsibility: 'platform', netLamports: '50000', totalCapLamports: '0' };
  expect(refundMessage(platform, platform, ready.wallet)).toContain('Net refund: 50000');
  const retry = { ...quote, outgoing, pendingLamports: '45000', chargedLamports: '5000', totalCapLamports: '10000', netLamports: '40000' };
  expect(refundMessage(retry, retry, ready.wallet)).toContain('Previous refund: ' + outgoing);
  expect(() => refundMessage({ ...retry, totalCapLamports: '5000' }, retry, ready.wallet)).toThrow();
});

async function requestQuote() {
  const i18n = await createAppI18n('user', appResources, 'en');
  render(<I18nextProvider i18n={i18n}><WalletPicker userIdx={idx}/></I18nextProvider>);
  const read = await screen.findByRole('button', { name: 'Sign to view refunds' });
  fireEvent.click(read);
  fireEvent.click(await screen.findByRole('button', { name: 'Get refund quote' }));
}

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
  row = { ...ready, state: 'returned', outgoing, pendingLamports: '0', chargedLamports: '5000', lastFeeLamports: '5000', sentLamports: '45000' };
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
