import { afterEach, expect, it, vi } from 'vitest';
import type { DepositQuoteData } from '../../packages/api-contract/src/platform';
import tokenBeneficiaryProof from '../../../backend/logic/chainreceipt/testdata/tron-usdt-beneficiary-deposit.json';
import beneficiaryProof from '../../../backend/logic/chainreceipt/testdata/tron-trx-beneficiary-deposit.json';
import tokenProof from '../../../backend/logic/chainreceipt/testdata/tron-usdt-self-deposit.json';
import f from '../../../backend/logic/chainreceipt/testdata/tron-trx-self-deposit.json';
import { authorizeTronDeposit, getTronOrder, nileDepositDigests } from '../../apps/user/src/app/native/chain-transfer/tron-deposit';
import * as client from '../../apps/user/src/api/account';
import { mnemonic } from './local-wallet-fixture';

const vault = vi.hoisted(() => ({ addListener: vi.fn(), protect: vi.fn(), acknowledge: vi.fn(), unprotect: vi.fn(), get: vi.fn() }));
vi.mock('../../apps/user/src/app/native/local-wallet/bridge', () => ({ nativeVault: vault }));
afterEach(() => { vi.restoreAllMocks(); vi.clearAllMocks(); });
const q = f.quote;
const quote: DepositQuoteData = { quoteIdx: q.QuoteIdx, assetId: q.AssetID, gasAssetId: q.GasAssetID, targetUsd: q.TargetUSD,
  estimatedGas: q.EstimatedGas, maxGas: q.MaxGas, gasUsd: q.GasUSD, usdPerCoin: q.USDPerCoin, netUsd: q.NetUSD, payQuantity: q.PayQuantity,
  walletFeePreview: true, walletAddress: q.WalletAddress, tronRecipient: q.Recipient, tronResourceOwner: q.FeePayer,
  tronRefBlock: q.TRONReference.ID, tronRefTime: q.TRONReference.Timestamp, delegatedBandwidth: q.DelegatedBandwidth, messageSha256: q.MessageSHA256,
  asOf: q.AsOf, quotedAt: q.QuotedAt, expiresAt: q.ExpiresAt, rateVersion: q.Version, canSubmit: false };

it('rebuilds the solidified transfer and binds its off-chain authorization to exactly one quote', () => {
  const digest = nileDepositDigests(quote);
  expect(Buffer.from(digest.tx).toString('hex')).toBe(f.evidence.transaction.txID);
  const other = nileDepositDigests({ ...quote, quoteIdx: 'a'.repeat(32) });
  expect(other.tx).toEqual(digest.tx);
  expect(other.order).not.toEqual(digest.order);
  for (const change of [{ maxGas: '1' }, { payQuantity: '0.01' }, { assetId: 'tron-mainnet:trx' }, { tronRefTime: quote.tronRefTime! + 1000 },
    { delegatedBandwidth: q.DelegatedBandwidth - 1 }, { tronRecipient: q.WalletAddress }, { tronResourceOwner: 'T' + '1'.repeat(33) }]) {
    expect(() => nileDepositDigests({ ...quote, ...change })).toThrow();
  }
});
it('rebuilds the solidified TRC-20 call and matches the token-specific signed order digest', () => {
  const t = tokenProof.quote;
  const terms = {
    ...quote, quoteIdx: t.QuoteIdx, assetId: t.AssetID, payQuantity: t.PayQuantity, messageSha256: t.MessageSHA256,
    delegatedEnergy: t.DelegatedEnergy, delegatedBandwidth: t.DelegatedBandwidth,
    tronRefTime: t.TRONReference.Timestamp, tronRefBlock: t.TRONReference.ID, expiresAt: t.ExpiresAt,
  };
  const digest = nileDepositDigests(terms);
  expect(Buffer.from(digest.tx).toString('hex')).toEqual(tokenProof.evidence.transaction.txID);
  expect(Buffer.from(digest.order).toString('hex')).toEqual('ec7b6b175a630e859b7e52bf8a26bbb45b4e1cf72805f370d57615aef004a6ca');
  for (const change of [{ payQuantity: '0.02' }, { delegatedEnergy: 0 }, { assetId: 'tron-nile:usdt:TXYZopYRdj2D9XRtbG411XZZ3kM5VkAeBf' }]) {
    expect(() => nileDepositDigests({ ...terms, ...change })).toThrow();
  }
});
const nativeVector = { sample: q, txID: 'ef74726e0853f4bf1ad13d7904808ce539991a3ef57bde527005ddff977924a8', userSignature: 'b7fb597b39fff22256cda44bf1977e21e22d16380d25e13ac1f4a3cf094699305ae61fa58b487c096256c3092cd72aaccd0534e98b009a67237a7efa3fa2839800' };

it.each([
  { ...nativeVector, beneficiaryIdx: undefined, orderSignature: '67a01cb5ac8eb0ff69ea29c3bfed9198ec5d17285de16d80ec490419ed5994f440c19781dd9acf0c9810f2e17cc4785e176b5f79aaaa1dd92a9dd0f430cf3ad900' },
  { ...nativeVector, beneficiaryIdx: '01234567890123456', orderSignature: '6812f6bfc291c7d79733506e7f66809bf6143c4b4a4f96f456530cf0d4096de416ad45fc6340c2299267bd47373aaf354fb37acf65f04cbc0988aa04eb911b0a01' },
  { sample: tokenBeneficiaryProof.quote, beneficiaryIdx: tokenBeneficiaryProof.quote.Beneficiary.Idx,
    txID: 'b61d9052774a475186c20faf4bb5d1a10260813298672c7add3b90b83e9a95e5', userSignature: '10e06d9dbcd1c30247532ab06be8aa0de9b5115d2f778f595f1dd174509bb07558e323f784cc6f17003ff4cc9b2a2dcc681f8eb9bcd59a83ed559250d47cfcb100', orderSignature: '21cacf0496cc252935ad305a68b7498143b8b87b029138c9a6690acf25dc164060d37627f487ae4393dd94d0f104248d2c3cbc52f48f5542c0023a9d4f4570bd01' },
])('signs both $sample.AssetID proofs for beneficiary $beneficiaryIdx with one unlock', async ({ sample, beneficiaryIdx, txID, userSignature, orderSignature }) => {
  // Expected secp256k1 signatures use the public BIP39 vector and the archived transaction bytes.
  const beneficiary = beneficiaryIdx ? { beneficiaryIdx, assetId: sample.AssetID } : {};
  const original = { ...quote, ...beneficiary, quoteIdx: sample.QuoteIdx, assetId: sample.AssetID,
    payQuantity: sample.PayQuantity, messageSha256: sample.MessageSHA256, expiresAt: sample.ExpiresAt,
    tronRefBlock: sample.TRONReference.ID, tronRefTime: sample.TRONReference.Timestamp, delegatedBandwidth: sample.DelegatedBandwidth,
    ...(sample.DelegatedEnergy ? { delegatedEnergy: sample.DelegatedEnergy } : {}) };
  const testQuote = { ...original, walletAddress: 'TUEZSdKsoDHQMeZwihtdoBiN46zxhGWYdH', messageSha256: txID };
  vault.protect.mockResolvedValue({ active: true, revision: 1 });
  vault.addListener.mockResolvedValue({ remove: vi.fn() });
  vault.get.mockResolvedValue({ secret: JSON.stringify({ version: 1, scheme: 'bip39', tonVersion: 'v5r1', words: mnemonic }) });
  const request = vi.spyOn(client, 'userRequest').mockImplementation(async (path, decode, options) => {
    if (path.endsWith('/' + sample.QuoteIdx)) return decode({ data: { ...beneficiary, quoteIdx: sample.QuoteIdx, state: 'awaiting_signature' } });
    expect(options?.body).toEqual({ quoteIdx: sample.QuoteIdx,
      userSignature, orderSignature });
    return decode({ data: { ...beneficiary, assetId: sample.AssetID, quoteIdx: sample.QuoteIdx, state: 'signed', txId: testQuote.messageSha256 } });
  });
  const signal = new AbortController().signal;
  await expect(authorizeTronDeposit('owner', 'wallet', original, Date.now()+30000, signal)).rejects.toThrow('LOCAL_VIEW_CLOSED');
  expect(request).toHaveBeenCalledTimes(1);
  expect((await authorizeTronDeposit('owner', 'wallet', testQuote, Date.now()+30000, signal)).state).toBe('signed');
  expect(vault.unprotect).toHaveBeenCalledTimes(2);
});
it('recovers the credited original after expiry without signing again and rejects a credited burn', async () => {
  const status = { assetId: q.AssetID, quoteIdx: q.QuoteIdx, txId: q.MessageSHA256, state: 'credited', actualFeeSun: '0', actualBandwidth: 266, creditedUsd: '0.01' };
  vi.spyOn(client, 'userRequest').mockImplementation(async (_, decode) => decode({ data: status }));
  const signal = new AbortController().signal;
  expect(await authorizeTronDeposit('owner', 'wallet', quote, 0, signal)).toEqual(status);
  expect(vault.get).not.toHaveBeenCalled();
  status.actualFeeSun = '800';
  await expect(getTronOrder(q.QuoteIdx, signal)).rejects.toThrow('Invalid Nile');
});

it.each([
  { proof: beneficiaryProof, digest: '51d32044eebda543f0f0bcbef0ab1147df62a9568dc398097505db0f4109a196' },
  { proof: tokenBeneficiaryProof, digest: 'fb21e06e85e1255bf41429dff7bdb568aa4688fe537efd5d5fc26d173be3bff6' },
])('binds the recipient in the second signature and restores the signed $proof.quote.AssetID payment', async ({ proof, digest }) => {
  const b = proof.quote;
  const terms = { ...quote, assetId: b.AssetID, ...(b.DelegatedEnergy ? { delegatedEnergy: b.DelegatedEnergy } : {}), quoteIdx: b.QuoteIdx, beneficiaryIdx: b.Beneficiary.Idx, messageSha256: b.MessageSHA256,
    walletAddress: b.WalletAddress, tronRecipient: b.Recipient, tronResourceOwner: b.FeePayer, payQuantity: b.PayQuantity,
    tronRefTime: b.TRONReference.Timestamp, tronRefBlock: b.TRONReference.ID, expiresAt: b.ExpiresAt, delegatedBandwidth: b.DelegatedBandwidth };
  const signed = nileDepositDigests(terms);
  expect(Buffer.from(signed.tx).toString('hex')).toBe(proof.evidence.transaction.txID);
  expect(Buffer.from(signed.order).toString('hex')).toBe(digest);
  const { beneficiaryIdx: _idx, ...self } = terms;
  for (const changed of [self, { ...terms, beneficiaryIdx: '09876543210987654' }]) {
    expect(nileDepositDigests(changed).tx).toEqual(signed.tx);
    expect(nileDepositDigests(changed).order).not.toEqual(signed.order);
  }
  expect(() => nileDepositDigests({ ...terms, beneficiaryIdx: '' })).toThrow('Invalid Nile beneficiary');
  const status = { quoteIdx: b.QuoteIdx, assetId: b.AssetID, state: 'credited', txId: b.MessageSHA256,
    actualBandwidth: b.DelegatedBandwidth, actualEnergy: b.DelegatedEnergy, actualFeeSun: '0', creditedUsd: '0.01' };
  vi.spyOn(client, 'userRequest').mockImplementationOnce(async (_, decode) => decode({ data: status }))
    .mockImplementationOnce(async (_, decode) => decode({ data: { ...status, beneficiaryIdx: b.Beneficiary.Idx } }));
  const signal = new AbortController().signal;
  await expect(authorizeTronDeposit('A', 'wallet', terms, 0, signal)).rejects.toThrow('Unexpected Nile order');
  expect((await authorizeTronDeposit('A', 'wallet', terms, 0, signal)).beneficiaryIdx).toBe(b.Beneficiary.Idx);
  expect(vault.get).not.toHaveBeenCalled();
});
