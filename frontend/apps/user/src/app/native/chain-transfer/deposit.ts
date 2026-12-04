import { decodeData } from '@dexwallet/api-client';
import type { ChainAsset, ConfirmedDepositQuoteData, DepositQuoteData } from '@dexwallet/api-contract/platform';
import { userRequest } from '../../../api/account';
import { depositTokenMint, isSolanaBeneficiaryAsset, solanaDepositSOL, solanaDepositUSDC, solanaTestUSDTPrefix } from '../../../api/solana-assets';
import { validBaseDepositReserve, baseDepositETH, baseDepositUSDC, isBaseDepositETH, isBaseDepositUSDC } from './base-deposit-asset';
import { isNileDepositTRX, isNileDepositUSDT, nileDepositTRX } from '../../../api/tron-assets';
import { atomicAmount } from './api';

import { isNativeTon, isTestUSDTJetton, maxTonW5AdvanceNano, tonJettonTransferNano } from './ton-deposit-asset';

const depositQuoteTTLms = 30_000;

export const validDepositTarget = (value: string) => /^(0|[1-9]\d{0,17})(\.\d{1,2})?$/.test(value) && (atomicAmount(value, 2) ?? 0n) > 0n;

const units = (v: unknown, scale: number) => typeof v === 'string' ? atomicAmount(v, scale) : undefined;

// USD values use 36 decimal places for exact coin quantity × locked rate.
function validGrossDeposit(q: DepositQuoteData, budgetCents: bigint, netCents: bigint, assetDecimals: number, nativeDecimals: number): boolean {
  const sent = units(q.payQuantity, 18), rate = units(q.usdPerCoin, 18);
  const feeUsd = units(q.gasUsd, 36), fee = units(q.estimatedGas, nativeDecimals);
  const walletFee = units(q.tonSenderPaidGas ?? '0', nativeDecimals);
  if (sent === undefined || rate === undefined || feeUsd === undefined || fee === undefined ||
      walletFee === undefined || walletFee > fee || (fee === 0n && feeUsd !== 0n)) return false;
  if (!Number.isInteger(assetDecimals) || assetDecimals < 0 || assetDecimals > 18) return false;
  const cent = 10n ** 34n;
  const walletFeeUsd = fee === 0n ? 0n : feeUsd * walletFee / fee;
  const budget = budgetCents * cent;
  const remainder = budget - sent * rate - walletFeeUsd;
  const atomValue = rate * 10n ** BigInt(18 - assetDecimals);
  return units(q.grossUsd, 2) === budgetCents && units(q.targetUsd, 2) === netCents &&
    remainder >= 0n && remainder < atomValue && remainder < cent && netCents > 0n && (budget - feeUsd) / cent === netCents;
}

export function previewDeposit(asset: ChainAsset, native: ChainAsset, target: string, signal: AbortSignal, walletAddress?: string, beneficiaryIdx?: string, supportsTonGasReserve = false) {
  return userRequest('/v1/user/deposit-quotes/preview', value => {
    const q = decodeData<DepositQuoteData>(value);
    const targetCents = units(target, 2), net = units(q.netUsd, 2);
    const validAmount = !!targetCents && net !== undefined && (beneficiaryIdx
      ? validGrossDeposit(q, targetCents, net, asset.decimals, native.decimals)
      : q.grossUsd === undefined && units(q.targetUsd, 2) === targetCents && net >= targetCents);
    const baseFeeBlock = native.id === 'base-sepolia:eth' && (asset.id === native.id || asset.id === 'base-sepolia:usdc');
    const tonNetwork = native.id === 'ton-testnet:ton';
    const tonJetton = tonNetwork && asset.origin === 'test_fixture' && !!asset.contract && asset.id === 'ton-testnet:usdt:' + asset.contract;
    const tonRelay = !!walletAddress && tonNetwork && (asset.id === native.id || tonJetton);
    const validExcess = tonJetton && walletAddress ? (units(q.jettonExcess, native.decimals) ?? 0n) > 0n : q.jettonExcess === undefined;
    const attachment = units(q.relayAttached, native.decimals), surplus = units(q.relaySurplus, native.decimals);
    const jettonForward = tonJetton ? tonJettonTransferNano : 0n;
    const validRelay = tonRelay
      ? typeof q.emulatedMessageHash === 'string' && /^[a-f0-9]{64}$/.test(q.emulatedMessageHash) &&
        attachment !== undefined && attachment > jettonForward && attachment - jettonForward <= maxTonW5AdvanceNano && surplus !== undefined && surplus < attachment - jettonForward && (units(q.estimatedGas, native.decimals) ?? 0n) > 0n
      : q.emulatedMessageHash === undefined && q.relayAttached === undefined && q.relaySurplus === undefined;
    const tronTRX = native.id === 'tron-nile:trx' && asset.id === native.id;
    const tronToken = native.id === 'tron-nile:trx' && asset.origin === 'test_fixture' && !!asset.contract && asset.id === 'tron-nile:usdt:' + asset.contract;
    const needsBandwidth = (tronTRX || tronToken) && !!walletAddress;
    const validEnergy = tronToken && walletAddress
      ? typeof q.delegatedEnergy === 'number' && Number.isSafeInteger(q.delegatedEnergy) && q.delegatedEnergy > 0
      : q.delegatedEnergy === undefined;
    const validBandwidth = needsBandwidth
      ? typeof q.delegatedBandwidth === 'number' && Number.isSafeInteger(q.delegatedBandwidth) && q.delegatedBandwidth > 0 && units(q.estimatedGas, native.decimals) === 0n && units(q.gasUsd, native.decimals + 18) === 0n
      : q.delegatedBandwidth === undefined;
    const walletEvidence = tonRelay ? !q.feeBlockHash && !q.messageSha256 : baseFeeBlock
      ? typeof q.feeBlockHash === 'string' && /^0x[a-f0-9]{64}$/.test(q.feeBlockHash) && !q.messageSha256
      : (tronTRX || tronToken || native.id === 'solana-devnet:sol') && typeof q.messageSha256 === 'string' && /^[a-f0-9]{64}$/.test(q.messageSha256) && !q.feeBlockHash;
    const validSource = walletAddress
      ? q.walletAddress === walletAddress && q.walletFeePreview === true && walletEvidence
      : !q.walletAddress && !q.messageSha256 && !q.feeBlockHash;
    const tokenWallet = walletAddress && (tonJetton || (native.id === 'solana-devnet:sol' && asset.contract !== ''));
    const funding = units(q.accountFunding, native.decimals), fundingUsd = units(q.accountFundingUsd, native.decimals + 18);
    const validFunding = tokenWallet
      ? funding !== undefined && fundingUsd !== undefined && (funding === 0n) === (fundingUsd === 0n)
      : !q.accountFunding && !q.accountFundingUsd;
    const validOffer = q.quoteIdx === undefined && q.maxGas === undefined ||
      !!walletAddress && typeof q.quoteIdx === 'string' && /^[0-9a-f]{32}$/.test(q.quoteIdx) && q.maxGas === q.estimatedGas;
    const solTerms = q.solOrderIdx === undefined && q.solRecipient === undefined && q.solFeePayer === undefined ||
      (asset.id === solanaDepositSOL || asset.id === solanaDepositUSDC ||
        (asset.origin === 'test_fixture' && asset.decimals === 6 && asset.id === solanaTestUSDTPrefix + asset.contract && !!depositTokenMint(asset.id))) && !!walletAddress && !!q.quoteIdx && typeof q.solOrderIdx === 'string' && /^[a-f0-9]{32}$/.test(q.solOrderIdx) &&
      [q.solFeePayer, q.solRecipient].every(v => typeof v === 'string' && /^[1-9A-HJ-NP-Za-km-z]{32,44}$/.test(v));
    const hasBaseTerms = q.baseValidBefore !== undefined || q.baseRecipient !== undefined || q.baseFeePayer !== undefined;
    const baseAssetMatches = asset.id === baseDepositUSDC
      ? isBaseDepositUSDC(asset)
      : isBaseDepositETH(asset) &&
        typeof q.baseFeePayer === 'string' && q.baseFeePayer.toLowerCase() === q.baseRecipient?.toLowerCase();
    const validBase = !hasBaseTerms || (baseAssetMatches && !!walletAddress && !!q.quoteIdx && Number.isSafeInteger(q.baseValidBefore) && q.baseValidBefore! > Math.floor(q.expiresAt / 1000) &&
      [q.baseRecipient, q.baseFeePayer].every(a => typeof a === 'string' && /^0x[a-fA-F0-9]{40}$/.test(a) && !/^0x0{40}$/.test(a) && a.toLowerCase() !== walletAddress.toLowerCase()));
    const hasTron = [q.tronRefBlock, q.tronRefTime, q.tronRecipient, q.tronResourceOwner].some(v => v !== undefined);
    const validTron = !hasTron && (native.id !== nileDepositTRX || q.quoteIdx === undefined);
    const hasTonTerms = [q.tonValidUntil, q.tonUserSeqno, q.tonRecipient, q.tonAuthorizationHash, q.tonSimulatedGas, q.tonJettonWalletCode].some(v => v !== undefined);
    const senderPaid = units(q.tonSenderPaidGas, 9);
    const senderEstimateValid = q.tonSenderPaidGas === undefined || tonRelay && tonJetton && senderPaid !== undefined && senderPaid <= (units(q.estimatedGas, 9) ?? 0n);
    const tonOffer = hasTonTerms && supportsTonGasReserve && tonRelay && !!q.quoteIdx && !!q.tonFailureFeeCapUsd &&
      typeof q.tonAuthorizationHash === 'string' && /^[a-f0-9]{64}$/.test(q.tonAuthorizationHash) &&
      typeof q.tonRecipient === 'string' && /^0:[a-f0-9]{64}$/.test(q.tonRecipient) &&
      Number.isSafeInteger(q.tonValidUntil) && q.tonValidUntil! > q.expiresAt / 1000 &&
      Number.isSafeInteger(q.tonUserSeqno) && q.tonUserSeqno! > 0 &&
      (tonJetton ? !!q.tonJettonWalletCode : !q.tonJettonWalletCode) && (units(q.tonSimulatedGas, 9) ?? 0n) > 0n;
    const validTon = tonOffer || (!hasTonTerms && (!tonNetwork || q.quoteIdx === undefined));
    const indicative = q.feeFundingPending === true && !q.quoteIdx && !hasTonTerms && !hasTron && !hasBaseTerms && !q.solOrderIdx;
    const beneficiaryRoute = native.id === baseDepositETH
      ? isBaseDepositETH(native) && (isBaseDepositUSDC(asset) || isBaseDepositETH(asset)) && (!walletAddress || indicative || !!q.baseValidBefore)
      : isNativeTon(native) ? (isNativeTon(asset) || isTestUSDTJetton(asset)) && (!walletAddress || indicative || tonOffer)
      : native.id === nileDepositTRX ? isNileDepositTRX(native) && (isNileDepositTRX(asset) || isNileDepositUSDT(asset)) && (!walletAddress || indicative)
      : native.id === solanaDepositSOL && isSolanaBeneficiaryAsset(asset) && (!walletAddress || indicative || !!q.solOrderIdx);
    if (q.tonFailureFeeCapUsd !== undefined || q.tonGasUsdPerTon !== undefined) {
      const rate = units(q.tonGasUsdPerTon, 18), fee = units(q.estimatedGas, 9);
      if (!tonRelay || (!indicative && !tonOffer) || typeof q.tonFailureFeeCapUsd !== 'string' || !/^(0|[1-9]\d*)\.\d{2}$/.test(q.tonFailureFeeCapUsd) ||
          !rate || !fee || (!tonJetton && rate !== units(q.usdPerCoin, 18)) || units(q.gasUsd, 27) !== fee * rate ||
          units(q.tonFailureFeeCapUsd, 2) !== fee * rate / 10n ** 25n) throw new TypeError('Invalid TON failure fee preview');
    }
    if (((hasBaseTerms || q.baseFailureFeeCapUsd !== undefined || q.baseGasUsdPerEth !== undefined) && !validBaseDepositReserve(q)) || !senderEstimateValid || (q.feeFundingPending !== undefined && !indicative) || q.beneficiaryIdx !== beneficiaryIdx || (beneficiaryIdx !== undefined && !beneficiaryRoute) || !validTon || !validTron || !validBase || !solTerms || !validOffer || !validExcess || !validRelay || !validEnergy || !validBandwidth || !validFunding || !validSource || q.assetId !== asset.id || q.gasAssetId !== native.id || !validAmount ||
      (units(q.payQuantity, asset.decimals) ?? 0n) <= 0n || (units(q.usdPerCoin, 18) ?? 0n) <= 0n ||
      units(q.estimatedGas, native.decimals) === undefined || units(q.gasUsd, native.decimals + 18) === undefined ||
      (q.rateSource !== undefined && q.rateSource !== 'test_sheet' && q.rateSource !== 'kraken') ||
      typeof q.rateVersion !== 'string' || !q.rateVersion || !Number.isSafeInteger(q.asOf) || !Number.isSafeInteger(q.quotedAt) || !Number.isSafeInteger(q.expiresAt) ||
      q.asOf <= 0 || q.quotedAt < q.asOf || q.expiresAt <= q.quotedAt || q.expiresAt - q.quotedAt > depositQuoteTTLms || q.canSubmit !== false) throw new TypeError('Invalid test deposit estimate');
    return q;
  }, {
    method: 'POST', body: { assetId: asset.id, ...(beneficiaryIdx ? { grossUsd: target } : { targetUsd: target }), walletAddress, beneficiaryIdx, ...(supportsTonGasReserve && walletAddress && native.id === 'ton-testnet:ton' && { supportsTonGasReserve: true }), ...(walletAddress && native.id === baseDepositETH && { supportsBaseGasReserve: true }), ...(walletAddress && native.id === solanaDepositSOL && { supportsSolGasReserve: true }) }, signal,
    ...(walletAddress ? { timeoutMs: depositQuoteTTLms } : {}),
  });
}

export function confirmDepositQuote(quote: DepositQuoteData, lookupOnly: boolean, signal: AbortSignal) {
  const path = '/v1/user/deposit-quotes/' + (lookupOnly ? quote.quoteIdx : 'confirm');
  return userRequest(path, value => {
    const record = decodeData<ConfirmedDepositQuoteData>(value);
    if (!record.quote || record.quote.beneficiaryIdx !== quote.beneficiaryIdx || !Number.isSafeInteger(record.confirmedAt) || record.confirmedAt < quote.quotedAt || record.confirmedAt >= quote.expiresAt ||
      Object.entries(quote).some(([key, term]) => record.quote[key as keyof DepositQuoteData] !== term)) {
      throw new TypeError('Invalid deposit quote confirmation');
    }
    return record.confirmedAt;
  }, lookupOnly ? { signal } : { method: 'POST', body: { quoteIdx: quote.quoteIdx }, signal });
}
