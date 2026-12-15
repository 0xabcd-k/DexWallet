// @vitest-environment node
import { createPublicKey, verify } from 'node:crypto';
import { afterEach, expect, it, vi } from 'vitest';
import type { DepositQuoteData } from '../../packages/api-contract/src/platform';
import fundedNative from '../../../backend/logic/chainreceipt/testdata/ton-funded-self.json';
import fundedToken from '../../../backend/logic/chainreceipt/testdata/ton-funded-other-jetton.json';
import proof from '../../../backend/logic/chainreceipt/testdata/ton-self-deposit-credit.json';
import jettonBeneficiary from '../../../backend/logic/chainreceipt/testdata/ton-jetton-beneficiary-deposit.json';
import beneficiary from '../../../backend/logic/chainreceipt/testdata/ton-beneficiary-deposit.json';
import jetton from '../../../backend/logic/chainreceipt/testdata/ton-self-deposit-jetton-repeat.json';
import combinedUsdt from '../../../backend/logic/chainreceipt/testdata/ton-combined-usdt-signing.json';
import combinedCheckout from '../../../backend/logic/chainreceipt/testdata/ton-combined-signing.json';
import tokenCheckout from '../../../backend/logic/chainreceipt/testdata/ton-merchant-usdt-signing.json';
import merchant from '../../../backend/logic/chainreceipt/testdata/ton-merchant-payment.json';
import { authorizeTonDeposit, getTonOrder, tonDepositDigests, merchantTonDigests } from '../../apps/user/src/app/native/chain-transfer/ton-deposit';
import { deriveAccounts, importMaterial } from '../../apps/user/src/app/native/local-wallet/crypto';
import * as client from '../../apps/user/src/api/account';
import { mnemonic, tonMnemonic } from './local-wallet-fixture';

vi.mock('../../apps/user/src/api/account', () => ({ userRequest: vi.fn() }));
const vault = vi.hoisted(() => ({ addListener: vi.fn(), protect: vi.fn(), acknowledge: vi.fn(), unprotect: vi.fn(), get: vi.fn() }));
vi.mock('../../apps/user/src/app/native/local-wallet/bridge', () => ({ nativeVault: vault }));
afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks(); vi.clearAllMocks(); vi.unstubAllGlobals(); });
const q = proof.Quote;
const terms: DepositQuoteData = { quoteIdx: q.QuoteIdx, assetId: q.AssetID, gasAssetId: q.GasAssetID, targetUsd: q.TargetUSD,
  estimatedGas: q.EstimatedGas, maxGas: q.MaxGas, gasUsd: q.GasUSD, usdPerCoin: q.USDPerCoin, netUsd: q.NetUSD, payQuantity: q.PayQuantity,
  walletFeePreview: true, walletAddress: q.WalletAddress, tonRecipient: q.Recipient, tonAuthorizationHash: q.TON.AuthorizationHash,
  tonValidUntil: q.TON.ValidUntil, tonUserSeqno: q.TON.UserSeqno, tonSimulatedGas: q.TON.SimulatedGas, relayAttached: q.RelayAttached,
  asOf: q.AsOf, quotedAt: q.QuotedAt, expiresAt: q.ExpiresAt, rateVersion: q.Version, canSubmit: false };

it('rebuilds the Testnet W5 payload and checks both actual signatures against the confirmed payer', () => {
  const digests = tonDepositDigests(terms);
  const pub = createPublicKey({ key: Buffer.from('302a300506032b6570032100' + q.TON.UserKey, 'hex'), type: 'spki', format: 'der' });
  expect(verify(null, digests.user, pub, Buffer.from(proof.UserSignature, 'hex'))).toBe(true);
  expect(verify(null, digests.order, pub, Buffer.from(proof.OrderSignature, 'hex'))).toBe(true);
  for (const change of [{ payQuantity: '0.02' }, { relayAttached: '0.01' }, { tonRecipient: q.WalletAddress },
    { tonUserSeqno: q.TON.UserSeqno + 1 }, { tonValidUntil: q.TON.ValidUntil + 1 }]) {
    expect(() => tonDepositDigests({ ...terms, ...change })).toThrow();
  }
  const other = tonDepositDigests({ ...terms, quoteIdx: '0'.repeat(32) });
  expect(verify(null, other.order, pub, Buffer.from(proof.OrderSignature, 'hex'))).toBe(false);
});

it.each([['TON', beneficiary], ['test USDT', jettonBeneficiary]] as const)('verifies the captured %s transaction and binds the order to its beneficiary', async (_, fixture) => {
  const q = fixture.Quote;
  const original = { ...terms, assetId: q.AssetID, quoteIdx: q.QuoteIdx, walletAddress: q.WalletAddress,
    beneficiaryIdx: q.Beneficiary.Idx, tonRecipient: q.Recipient, payQuantity: q.PayQuantity, estimatedGas: q.EstimatedGas,
    relayAttached: q.RelayAttached, ...('JettonWalletCode' in q.TON ? { tonJettonWalletCode: q.TON.JettonWalletCode } : {}),
    maxGas: q.MaxGas, tonValidUntil: q.TON.ValidUntil, tonUserSeqno: q.TON.UserSeqno, tonAuthorizationHash: q.TON.AuthorizationHash, expiresAt: q.ExpiresAt };
  const pub = createPublicKey({ key: Buffer.from('302a300506032b6570032100' + q.TON.UserKey, 'hex'), type: 'spki', format: 'der' });
  const digest = tonDepositDigests(original);
  expect(verify(null, digest.user, pub, Buffer.from(fixture.UserSignature, 'hex'))).toBe(true);
  const signature = Buffer.from(fixture.OrderSignature, 'hex');
  expect(verify(null, digest.order, pub, signature)).toBe(true);
  const { beneficiaryIdx: _recipient, ...unbound } = original;
  for (const beneficiaryIdx of [undefined, '09876543210987654']) {
    expect(verify(null, tonDepositDigests(beneficiaryIdx ? { ...unbound, beneficiaryIdx } : unbound).order, pub, signature)).toBe(false);
    vi.mocked(client.userRequest).mockImplementation(async (_path, decode) => decode({ data: { quoteIdx: q.QuoteIdx, state: 'accepted', beneficiaryIdx } }));
    await expect(authorizeTonDeposit('user', 'local', original, q.ExpiresAt, new AbortController().signal)).rejects.toThrow('Unexpected TON order beneficiary');
  }
  if ('JettonWalletCode' in q.TON) {
    for (const assetId of [undefined, 'ton-testnet:ton']) {
      vi.mocked(client.userRequest).mockImplementation(async (_path, decode) => decode({ data: { quoteIdx: q.QuoteIdx, beneficiaryIdx: q.Beneficiary.Idx, assetId, state: 'accepted' } }));
      await expect(authorizeTonDeposit('user', 'local', original, q.ExpiresAt, new AbortController().signal)).rejects.toThrow('Unexpected TON order asset');
    }
  }
  expect(vault.get).not.toHaveBeenCalled();
});

it.each(['bip39', 'ton'] as const)('authorizes only the selected %s W5 and resumes a credited order without unlocking again', async scheme => {
  vi.stubGlobal('document', { visibilityState: 'visible' });
  vi.useFakeTimers({ toFake: ['Date'] }); vi.setSystemTime(q.QuotedAt);
  const material = await importMaterial(scheme === 'bip39' ? mnemonic : tonMnemonic, scheme, 'v5r1');
  const wallet = (await deriveAccounts(material)).find(a => a.network === 'ton-testnet')!;
  vault.protect.mockResolvedValue({ active: true, revision: 1 }); vault.addListener.mockResolvedValue({ remove: vi.fn() });
  vault.get.mockResolvedValue({ secret: JSON.stringify(material) });
  let credited = false;
  vi.mocked(client.userRequest).mockImplementation(async (path, decode, opts) => {
    if (path.endsWith('/authorize')) {
      expect(opts?.body).toMatchObject({ quoteIdx: q.QuoteIdx, userSignature: expect.stringMatching(/^[a-f0-9]{128}$/), orderSignature: expect.stringMatching(/^[a-f0-9]{128}$/) });
      return decode({ data: { state: 'accepted', quoteIdx: q.QuoteIdx } });
    }
    return decode({ data: credited ? { quoteIdx: q.QuoteIdx, state: 'credited', dispatchBodyHash: 'a'.repeat(64), receiveTxHash: 'b'.repeat(64), actualFeeNano: '1163296', creditedUsd: '0.01' } : { quoteIdx: q.QuoteIdx, state: 'awaiting_signature' } });
  });
  const signal = new AbortController().signal;
  await expect(authorizeTonDeposit('user','local',terms,q.ExpiresAt,signal)).rejects.toThrow('LOCAL_VIEW_CLOSED');
  const chosen = { ...terms, walletAddress: wallet.address };
  expect((await authorizeTonDeposit('user','local',chosen,q.ExpiresAt,signal)).state).toBe('accepted');
  credited = true;
  expect((await authorizeTonDeposit('user','local',chosen,0,signal)).state).toBe('credited');
  expect(vault.get).toHaveBeenCalledTimes(2);
});

it('rebuilds the signed test USDT transfer, the refund destination and the independently bound order', () => {
  const quote = jetton.Quote;
  const input: DepositQuoteData = { ...terms, assetId: quote.AssetID, quoteIdx: quote.QuoteIdx, walletAddress: quote.WalletAddress,
    tonRecipient: quote.Recipient, payQuantity: quote.PayQuantity, estimatedGas: quote.EstimatedGas, maxGas: quote.MaxGas,
    tonValidUntil: quote.TON.ValidUntil, tonUserSeqno: quote.TON.UserSeqno, tonJettonWalletCode: quote.TON.JettonWalletCode,
    tonAuthorizationHash: quote.TON.AuthorizationHash, relayAttached: quote.RelayAttached, expiresAt: quote.ExpiresAt };
  const pub = createPublicKey({ key: Buffer.from('302a300506032b6570032100' + quote.TON.UserKey, 'hex'), type: 'spki', format: 'der' });
  const d = tonDepositDigests(input);
  expect(verify(null, d.user, pub, Buffer.from(jetton.UserSignature, 'hex'))).toBe(true);
  expect(verify(null, d.order, pub, Buffer.from(jetton.OrderSignature, 'hex'))).toBe(true);
  for (const change of [{ payQuantity: '0.017444' }, { tonRecipient: '0:' + 'a'.repeat(64) }, { relayAttached: '0.003' },
    { tonJettonWalletCode: '00' }, { assetId: 'ton-testnet:usdt:' + '0'.repeat(64) }]) {
    expect(() => tonDepositDigests({ ...input, ...change })).toThrow();
  }
});

it('checks the platform storage, already-paid wallet fee and recoverable fee against the final receipt', async () => {
  const base = { quoteIdx: q.QuoteIdx, state: 'credited', dispatchBodyHash: 'a'.repeat(64), receiveTxHash: 'b'.repeat(64), creditedUsd: '0.01' };
  for (const parts of [
    {assetId: q.AssetID, actualFeeNano: '1163296', platformStorageNano: '12', recoverableFeeNano: '1163284', nativeRelaySurplusNano: '2577587'},
    {assetId: jetton.Quote.AssetID, actualFeeNano: '3546798', platformStorageNano: '27', jettonSenderFeeNano: '12',
      recoverableFeeNano: '3546759', jettonExcessNano: '1', jettonReserveNano: '0', relaySurplusNano: '0'},
  ]) {
    const order = {...base, ...parts};
    vi.mocked(client.userRequest).mockImplementation(async (_path, decode) => decode({data: order}));
    await expect(getTonOrder(q.QuoteIdx, new AbortController().signal)).resolves.toMatchObject(parts);
    vi.mocked(client.userRequest).mockImplementation(async (_path, decode) => decode({data: {...order, recoverableFeeNano: order.actualFeeNano}}));
    await expect(getTonOrder(q.QuoteIdx, new AbortController().signal)).rejects.toThrow('Inconsistent TON network fee');
  }
});

it.each([fundedNative, fundedToken])('checks the funded order signature against its USD rate, grant and sized relay', f => {
  const q = f.Quote;
  const input: DepositQuoteData = { ...terms, quoteIdx: q.QuoteIdx, assetId: q.AssetID, walletAddress: q.WalletAddress,
    tonFailureFeeCapUsd: q.TONFailureFeeCapUSD, tonGasUsdPerTon: q.GasUSDPerCoin, emulatedMessageHash: q.EmulatedMessageHash,
    estimatedGas: q.EstimatedGas, maxGas: q.MaxGas, gasUsd: q.GasUSD, payQuantity: q.PayQuantity, relayAttached: q.RelayAttached,
    tonRecipient: q.Recipient, tonValidUntil: q.TON.ValidUntil, tonUserSeqno: q.TON.UserSeqno, expiresAt: q.ExpiresAt,
    tonAuthorizationHash: q.TON.AuthorizationHash, ...('Beneficiary' in q && {beneficiaryIdx: q.Beneficiary.Idx}),
    ...('JettonWalletCode' in q.TON && {tonJettonWalletCode: q.TON.JettonWalletCode}) };
  const pub = createPublicKey({ key: Buffer.from('302a300506032b6570032100' + q.TON.UserKey, 'hex'), type: 'spki', format: 'der' });
  const sig = Buffer.from(f.OrderSignature, 'hex');
  expect(verify(null, tonDepositDigests(input).order, pub, sig)).toBe(true);
  expect(verify(null, tonDepositDigests({...input, emulatedMessageHash: '0'.repeat(64)}).order, pub, sig)).toBe(false);
  expect(() => tonDepositDigests({...input, tonFailureFeeCapUsd: '0.00'})).toThrow();
});

it('rebuilds both W5 signatures from a settled merchant checkout and binds the return grant', () => {
  const m = merchant.quote;
  const key = createPublicKey({key:Buffer.from('302a300506032b6570032100'+merchant.userKey,'hex'),type:'spki',format:'der'});
  const check = (q:typeof m) => verify(null,merchantTonDigests(q).order,key,Buffer.from(merchant.orderSignature,'hex'));
  expect(verify(null,merchantTonDigests(m).user,key,Buffer.from(merchant.userSignature,'hex'))).toBe(true);
  expect(check(m)).toBe(true);
  expect(check({...m,quoteIdx:'9'.repeat(32)})).toBe(false);
  expect(check({...m,changeBudgetTon:'0.0001',changeBudgetUsd:'0.12'})).toBe(false);
  expect(() => merchantTonDigests({...m,orderIdx:'00277032751826036'})).toThrow();
  expect(() => merchantTonDigests({...m,principalTon:'0.02'})).toThrow();
});

it('rebuilds the two Go digests for a fixed USDT merchant order and its separate return budget', () => {
  const q = tokenCheckout.quote;
  const hashes = merchantTonDigests(q);
  expect(hashes.user.toString('hex')).toBe(tokenCheckout.userDigest);
  expect(hashes.order.toString('hex')).toBe(tokenCheckout.orderDigest);
  expect(() => merchantTonDigests({ ...q, master: q.walletAddress })).toThrow();
  expect(() => merchantTonDigests({ ...q, orderIdx: '00277032751826036' })).toThrow();
  expect(() => merchantTonDigests({ ...q, totalUsdt: '0.03' })).toThrow();
  const other = merchantTonDigests({ ...q, changeNetworkTon: '0.001', changeReserveTon: '0', changeBudgetUsd: '1.25' });
  expect(other.user).toEqual(hashes.user);
  expect(other.order).not.toEqual(hashes.order);
});

it('binds both USD shares and the original TON fee limits to the confirmed combination', () => {
  const q = combinedCheckout.quote;
  const digest = merchantTonDigests(q);
  expect(digest.user.toString('hex')).toBe(combinedCheckout.userDigest);
  expect(digest.order.toString('hex')).toBe(combinedCheckout.orderDigest);
  expect(() => merchantTonDigests({ ...q, amountUsd: '12.51' })).toThrow();
  expect(() => merchantTonDigests({ ...q, requiredUsd: '3.00' })).toThrow();
  expect(() => merchantTonDigests({ ...q, failureBudgetUsd: '0.00' })).toThrow();
  const shifted = merchantTonDigests({ ...q, amountUsd: '13.50', balanceUsd: '4.00', requiredUsd: '6.28' });
  expect(shifted.order.equals(digest.order)).toBe(false);
});

it('binds the balance share and the original Jetton fee limits in the Go combined payment digest', () => {
  const q = combinedUsdt.quote;
  const digest = merchantTonDigests(q);
  expect(digest.user.toString('hex')).toBe(combinedUsdt.userDigest);
  expect(digest.order.toString('hex')).toBe(combinedUsdt.orderDigest);
  expect(() => merchantTonDigests({ ...q, amountUsd: '12.52' })).toThrow();
  expect(() => merchantTonDigests({ ...q, requiredUsd: '7.01' })).toThrow();
  expect(() => merchantTonDigests({ ...q, failureBudgetUsd: '0.00' })).toThrow();
  expect(() => merchantTonDigests({ ...q, insufficientUsd: true })).toThrow();
  const shifted = merchantTonDigests({ ...q, amountUsd: '13.51', balanceUsd: '4.00', requiredUsd: '8.02' });
  expect(shifted.user.equals(digest.user)).toBe(true);
  expect(shifted.order.equals(digest.order)).toBe(false);
});
