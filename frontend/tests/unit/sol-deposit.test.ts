import { createHash } from 'node:crypto';
import merchantUsdtCreated from '../../../backend/logic/chainassets/testdata/merchant-test-usdt-create.json';
import merchantUsdtExisting from '../../../backend/logic/chainassets/testdata/merchant-test-usdt-existing.json';
import merchantCreated from '../../../backend/logic/chainassets/testdata/merchant-usdc-create.json';
import merchantExisting from '../../../backend/logic/chainassets/testdata/merchant-usdc-existing.json';
import beneficiary from '../../../backend/logic/chainassets/testdata/sol-beneficiary-deposit.json';
import otherCreated from '../../../backend/logic/chainassets/testdata/usdc-beneficiary-deposit-create.json';
import otherExisting from '../../../backend/logic/chainassets/testdata/usdc-beneficiary-deposit-existing.json';
import created from '../../../backend/logic/chainassets/testdata/usdc-self-deposit-create.json';
import existing from '../../../backend/logic/chainassets/testdata/usdc-self-deposit-existing.json';
import usdtOtherCreated from '../../../backend/logic/chainassets/testdata/test-usdt-beneficiary-deposit-create.json';
import usdtOtherExisting from '../../../backend/logic/chainassets/testdata/test-usdt-beneficiary-deposit-existing.json';
import usdtCreated from '../../../backend/logic/chainassets/testdata/test-usdt-self-deposit-create.json';
import usdtExisting from '../../../backend/logic/chainassets/testdata/test-usdt-self-deposit-existing.json';
import { afterEach, expect, it, vi } from 'vitest';
import type { DepositQuoteData, SolDepositOrderData } from '../../packages/api-contract/src/platform';
import { isMerchantTestUsdt } from '../../apps/user/src/api/solana-assets';
import { previewDeposit } from '../../apps/user/src/app/native/chain-transfer/deposit';
import { authorizeSolDeposit, checkedMerchantSolMessage, checkedSolMessage } from '../../apps/user/src/app/native/chain-transfer/sol-deposit';
import { mnemonic } from './local-wallet-fixture';
import * as client from '../../apps/user/src/api/account';

const vault = vi.hoisted(() => ({ addListener: vi.fn(), protect: vi.fn(), unprotect: vi.fn(), acknowledge: vi.fn(), get: vi.fn() }));
vi.mock('../../apps/user/src/app/native/local-wallet/bridge', () => ({ nativeVault: vault }));
afterEach(() => { vi.restoreAllMocks(); vi.clearAllMocks(); });

// Independent fixed SystemProgram transfer + order memo vector with the public BIP39 test wallet.
const now = Date.now();
const quote: DepositQuoteData = { quoteIdx: '1'.repeat(32), solOrderIdx: '2'.repeat(32), walletAddress: 'HAgk14JpMQLgt6rVgv7cBQFJWFto5Dqxi472uT3DKpqk',
  solFeePayer: 'DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN', solRecipient: '7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5',
  assetId: 'solana-devnet:sol', gasAssetId: 'solana-devnet:sol', targetUsd: '0.01', netUsd: '0.01', usdPerCoin: '100', payQuantity: '0.00011',
  estimatedGas: '0.00001', maxGas: '0.00001', gasUsd: '0.001', rateVersion: 'test', asOf: now, quotedAt: now, expiresAt: now + 30000,
  messageSha256: 'dcd09fa7d4f66ba3de5f0e1cf615fb13c3a04e13361a919b7d5869f23ce1c922', canSubmit: false };
const order: SolDepositOrderData = { assetId: quote.assetId, quoteIdx: quote.quoteIdx!, orderIdx: quote.solOrderIdx!, state: 'awaiting_signature', executionState: 'waiting',
  messageBase64: 'AgACBbtu5UznH0IODqQvtEDIOd4fnBCsFVW9DjOSQOLewUk18DYnYkanW53jNJ7UKxXiMvZRj8IPX81PHWToH5vSWPdet76rPhnRbUWumOzXkErufS+rzXYQx2sGbk6vvio4ngAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAABUpTWpkpIQZNJOhxYNo4fHw1td28kruB5B+oQEEFRI3QJFNbwCH4iosm+L1MVUyRP1PvIerM6xlFR9kfaRhbXQIDAgECDAIAAACwrQEAAAAAAAQAMmRleHdhbGxldDpkZXBvc2l0OjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIy', messageSha256: quote.messageSha256!, lastValidBlockHeight: 120, quoteExpiresAt: quote.expiresAt, reviewAfter: quote.expiresAt + 60000 };
const signature = 'mfAWpqfGcCpZYmLdaC5hERoYNF4VpSuv3xqdViFw5FPcB6FouimYwbovc3ES4GDCwuD2RHVkV4aw7ebgYqceXRd';

it('opens the order before device unlock and submits only the user signature', async () => {
  const sequence: string[] = [];
  vault.addListener.mockResolvedValue({ remove: vi.fn() });
  vault.protect.mockResolvedValue({ active: true, revision: 1 });
  vault.get.mockImplementation(async () => {
    sequence.push('unlock');
    return { secret: JSON.stringify({ version: 1, scheme: 'bip39', tonVersion: 'v5r1', words: mnemonic }) };
  });
  vi.spyOn(client, 'userRequest').mockImplementation(async (path, decode, options) => {
    sequence.push(path.split('/').pop()!);
    if (path.endsWith('/prepare')) return decode({ data: order });
    expect(options?.body).toEqual({ quoteIdx: quote.quoteIdx, userSignature: signature });
    return decode({ data: { ...order, state: 'accepted', acceptedAt: now + 1 } });
  });
  const accepted = await authorizeSolDeposit('userIdx','walletId',quote, Date.now() + 30000, new AbortController().signal);
  expect(accepted.state).toBe('accepted');
  expect(sequence).toEqual(['prepare','unlock','authorize']);
  expect(vault.unprotect).toHaveBeenCalledOnce();
});

it('rejects changes to the transfer amount, accounts, and order memo before device unlock', () => {
  expect(checkedSolMessage(quote, order).byteLength).toBeGreaterThan(200);
  const statusOnly = { ...order };
  delete statusOnly.messageBase64;
  expect(() => checkedSolMessage(quote, statusOnly)).toThrow();
  for (const q of [{ ...quote, payQuantity: '0.00012' }, { ...quote, solRecipient: quote.walletAddress! },
    { ...quote, solFeePayer: quote.solRecipient! }, { ...quote, maxGas: '0.1' }]) {
    expect(() => checkedSolMessage(q, order)).toThrow();
  }
  const changed = '3'.repeat(32);
  expect(() => checkedSolMessage({ ...quote, solOrderIdx: changed }, { ...order, orderIdx: changed })).toThrow();
  expect(vault.get).not.toHaveBeenCalled();
});

const splQuotes: (typeof created.quote & { Beneficiary?: { Idx: string } })[] = [
  created.quote, existing.quote, usdtCreated.quote, usdtExisting.quote, otherCreated.quote, otherExisting.quote, usdtOtherCreated.quote, usdtOtherExisting.quote,
];
it.each(splQuotes)('verifies the finalized $AssetID signing message with storage funding $AccountFunding', async f => {
  const target = f.Beneficiary ? { beneficiaryIdx: f.Beneficiary.Idx } : {};
  const q = { ...quote, ...target, assetId: f.AssetID, quoteIdx: f.QuoteIdx, solOrderIdx: f.SolOrderIdx, walletAddress: f.WalletAddress,
    solFeePayer: f.FeePayer, solRecipient: f.Recipient, payQuantity: f.PayQuantity, accountFunding: f.AccountFunding, messageSha256: f.MessageSHA256 };
  const o = { ...order, ...target, assetId: q.assetId, quoteIdx: f.QuoteIdx, orderIdx: f.SolOrderIdx, messageBase64: f.SolMessage, messageSha256: f.MessageSHA256 };
  expect(checkedSolMessage(q, o).length).toBeGreaterThan(300);
  if (q.beneficiaryIdx) {
    const fixtureMint = f.AssetID.split(':')[2];
    const asset = fixtureMint
      ? { id: f.AssetID, symbol: 'USDT', origin: 'test_fixture' as const, contract: fixtureMint, decimals: 6 }
      : { id: f.AssetID, symbol: 'USDC', origin: 'issuer' as const, contract: '4zMMC9srt5Ri5X14GAgXhaHii3GnPAEERYPJgZJDncDU', decimals: 6 };
    const native = { id: f.GasAssetID, symbol: 'SOL', origin: 'native' as const, contract: '', decimals: 9 };
    const terms = { ...q, usdPerCoin: f.USDPerCoin, gasUsd: f.GasUSD, walletFeePreview: true, accountFundingUsd: f.AccountFundingUSD };
    const accepted = { ...o, state: 'accepted', acceptedAt: q.quotedAt + 1 };
    const request = vi.spyOn(client, 'userRequest')
      .mockImplementationOnce(async (_path, decode) => decode({ data: terms }))
      .mockImplementationOnce(async (_path, decode) => decode({ data: accepted }));
    const signal = new AbortController().signal;
    // The captured net-target offer cannot satisfy a new gross preview.
    // Its original confirmed terms still authorize the captured message.
    await expect(previewDeposit(asset, native, q.targetUsd, signal, q.walletAddress, q.beneficiaryIdx)).rejects.toThrow();
    expect(await authorizeSolDeposit('payer', 'wallet', terms, q.expiresAt, signal)).toMatchObject(accepted);
    expect(request).toHaveBeenCalledTimes(2);
    const other = { beneficiaryIdx: '09876543210987654' };
    expect(() => checkedSolMessage({ ...q, ...other }, { ...o, ...other })).toThrow();
  }
  for (const changes of [{ payQuantity: '0.012' }, { solRecipient: quote.walletAddress! }, { accountFunding: f.AccountFunding === '0' ? '0.001' : '0' }]) {
    expect(() => checkedSolMessage({ ...q, ...changes }, o)).toThrow();
  }
  for (const assetId of ['solana-devnet:usdt:' + f.WalletAddress, 'solana-devnet:usdt:4zMMC9srt5Ri5X14GAgXhaHii3GnPAEERYPJgZJDncDU']) {
    expect(() => checkedSolMessage({ ...q, assetId }, { ...o, assetId })).toThrow();
  }
  const alteredMint = Buffer.from(f.SolMessage, 'base64');
  const mintOffset = 4 + 32 * (f.AccountFunding === '0' ? 5 : 6);
  alteredMint[mintOffset] = alteredMint[mintOffset]! ^ 1;
  const hash = createHash('sha256').update(alteredMint).digest('hex');
  expect(() => checkedSolMessage({ ...q, messageSha256: hash }, { ...o, messageSha256: hash, messageBase64: alteredMint.toString('base64') })).toThrow();
  const changed = 'a'.repeat(32);
  expect(() => checkedSolMessage({ ...q, solOrderIdx: changed }, { ...o, orderIdx: changed })).toThrow();
});

it('verifies the Devnet beneficiary payment and refuses reassignment or conversion to a self-deposit', () => {
  const q = { ...quote, beneficiaryIdx: beneficiary.beneficiaryIdx, quoteIdx: beneficiary.quoteIdx, solOrderIdx: beneficiary.orderIdx,
    walletAddress: beneficiary.walletAddress, solFeePayer: beneficiary.feePayer, solRecipient: beneficiary.recipient,
    payQuantity: beneficiary.payQuantity, messageSha256: beneficiary.messageSha256 };
  const o = { ...order, beneficiaryIdx: q.beneficiaryIdx, quoteIdx: q.quoteIdx, orderIdx: q.solOrderIdx,
    messageBase64: beneficiary.messageBase64, messageSha256: q.messageSha256 };
  expect(Buffer.from(checkedSolMessage(q, o)).toString('base64')).toBe(beneficiary.messageBase64);
  const { beneficiaryIdx: _q, ...selfQuote } = q, { beneficiaryIdx: _o, ...selfOrder } = o;
  expect(() => checkedSolMessage(q, selfOrder)).toThrow();
  expect(() => checkedSolMessage(selfQuote, selfOrder)).toThrow();
  const other = '09876543210987654';
  expect(() => checkedSolMessage({ ...q, beneficiaryIdx: other }, { ...o, beneficiaryIdx: other })).toThrow();
});

it('binds merchant, wallet, principal and fee split to the finalized Devnet message', () => {
  const q = {
    orderIdx: '04677764173951804',
    quoteIdx: '41c28183b6b51d1b764e94f63160ca36',
    walletAddress: '9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf',
    recipient: '7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5',
    feePayer: 'DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN',
    amountUsd: '0.01',
    usdPerSol: '100',
    principalSol: '0.0001',
    feeSol: '0.00001',
    totalSol: '0.00011',
    messageBase64: 'AgACBbtu5UznH0IODqQvtEDIOd4fnBCsFVW9DjOSQOLewUk1hFf4S6IYPSaG8ZZPHBE97QE8lNdUBPH9lBG0aUWCnrRet76rPhnRbUWumOzXkErufS+rzXYQx2sGbk6vvio4ngAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAABUpTWpkpIQZNJOhxYNo4fHw1td28kruB5B+oQEEFRI0h7A6VkYR1+N0XAiQyTYONGRO2CxblVePMLR6eq82oGQIDAgECDAIAAACwrQEAAAAAAAQARWRleHdhbGxldDptZXJjaGFudDowNDY3Nzc2NDE3Mzk1MTgwNDo0MWMyODE4M2I2YjUxZDFiNzY0ZTk0ZjYzMTYwY2EzNg==',
    messageSha256: '0669690dec41f89d531ba7ecc35b79621425a7b82197ffbbf9e9c53357f59e6a',
    expiresAt: Date.now() + 30000,
  };
  const check = (v: typeof q) => checkedMerchantSolMessage(v, v.orderIdx, v.amountUsd, v.walletAddress, 'SOL');
  expect(Buffer.from(check(q)).toString('base64')).toBe(q.messageBase64);
  for (const changes of [{ orderIdx: '04677764173951805' }, { quoteIdx: '1'.repeat(32) },
    { principalSol: '0.00009', feeSol: '0.00002' }, { usdPerSol: '101' }, { recipient: q.walletAddress },
    { amountUsd: '0.02' }, { messageBase64: order.messageBase64! }]) {
    expect(() => check({ ...q, ...changes })).toThrow();
  }
});

it.each([merchantCreated, merchantExisting])('checks the finalized merchant USDC transfer at slot $slot before unlock', ({ quote: captured }) => {
  const q = { ...captured, expiresAt: Date.now() + 30_000 };
  const check = (v: typeof q) => checkedMerchantSolMessage(v, q.orderIdx, q.amountUsd, q.walletAddress, 'USDC');
  expect(Buffer.from(check(q)).toString('base64')).toBe(captured.messageBase64);
  for (const changes of [
    { orderIdx: '1'.repeat(17) }, { quoteIdx: '2'.repeat(32) }, { amountUsd: '0.02' }, { walletAddress: q.recipient },
    { principalUsdc: '0.010309', feeUsdc: '0.001031' }, { totalUsdc: '0.011341' }, { usdPerUsdc: '1' }, { feeSol: '0.00002' },
    { recipient: q.walletAddress }, { mint: q.recipient }, { messageSha256: '0'.repeat(64) }, { expiresAt: Date.now() - 1 },
    { platformFundingSol: q.platformFundingSol === '0' ? '0.000754475' : '0' },
  ]) {
    expect(() => check({ ...q, ...changes })).toThrow();
  }
  expect(() => checkedMerchantSolMessage(q, q.orderIdx, q.amountUsd, q.walletAddress, 'SOL')).toThrow();
  expect(vault.get).not.toHaveBeenCalled();
});

it.each([merchantUsdtCreated, merchantUsdtExisting])('binds the chosen test mint and USDT amount to the merchant message at slot $slot', ({ quote: saved }) => {
  const q = { ...saved, expiresAt: Date.now() + 30_000 };
  const selected = q.assetId;
  if (!isMerchantTestUsdt(selected)) throw new Error('Missing fixture mint');
  const check = (v: typeof q) => checkedMerchantSolMessage(v, q.orderIdx, q.amountUsd, q.walletAddress, selected);
  expect(Buffer.from(check(q)).toString('base64')).toBe(saved.messageBase64);
  for (const changes of [
    { assetId: 'solana-devnet:usdc' }, { mint: merchantCreated.quote.mint },
    { assetId: 'solana-devnet:usdt:' + q.recipient, mint: q.recipient },
    { principalToken: '0.010204', feeToken: '0.001021' }, { totalToken: '0.011226' }, { usdPerToken: '1' },
    { platformFundingSol: q.platformFundingSol === '0' ? '0.000754475' : '0' },
    { quoteIdx: '2'.repeat(32) }, { recipient: q.walletAddress }, { messageBase64: merchantCreated.quote.messageBase64 },
  ]) expect(() => check({ ...q, ...changes })).toThrow();
  for (const other of ['USDC', 'SOL'] as const) {
    expect(() => checkedMerchantSolMessage(q, q.orderIdx, q.amountUsd, q.walletAddress, other)).toThrow();
  }
  expect(vault.get).not.toHaveBeenCalled();
});
