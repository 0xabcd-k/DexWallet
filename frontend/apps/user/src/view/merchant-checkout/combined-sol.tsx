import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantCheckoutData, MerchantCombinedSolPreviewData, MerchantCombinedUsdcPreviewData, MerchantCombinedSolReservationData, MerchantCombinedUsdcReservationData, MerchantSolQuoteData, MerchantUsdcQuoteData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { userRequest } from '../../api/account';
import { cents } from '../../api/transfers';
import { nativeCatalog, nativeVault } from '../../app/native/local-wallet/bridge';
import { listWalletRecords } from '../../app/native/local-wallet/repository';
import { signLocalMerchantSol } from '../../app/native/chain-transfer/sol-deposit';
import { Failure } from '../../auth/context';

export function CombinedSolPreview({ row, wallet, refresh, asset }: { asset: 'SOL' | 'USDC'; row: MerchantCheckoutData; wallet: string; refresh: () => void }) {
  const { t } = useTranslation();
  const [balance, setBalance] = useState('');
  const [quote, setQuote] = useState<MerchantCombinedSolPreviewData | MerchantCombinedUsdcPreviewData>();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const active = useRef<AbortController>();
  const sol = asset === 'SOL' && quote && 'totalSol' in quote ? quote : undefined;
  const usdc = asset === 'USDC' && quote && 'totalUsdc' in quote ? quote : undefined;
  const share = cents(balance), total = cents(row.amountUsd);
  const valid = share !== undefined && total !== undefined && share > 0n && share < total;
  useEffect(() => () => active.current?.abort(), []);
  useEffect(() => {
    if (!quote) return;
    const timer = setTimeout(() => setQuote(undefined), Math.max(0, quote.expiresAt - Date.now()));
    return () => clearTimeout(timer);
  }, [quote]);

  async function preview() {
    if (!valid || active.current || Date.now() >= row.expiresAt) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true); setError(undefined); setQuote(undefined);
    try {
      const body = { shareToken: row.shareToken, walletAddress: wallet, balanceUsd: balance };
      const q = asset === 'USDC'
        ? await userRequest('/v1/user/merchant-checkout/offer-combined-usdc', decodeData<MerchantCombinedUsdcPreviewData>, {
          method: 'POST', body, signal: controller.signal,
        })
        : await userRequest('/v1/user/merchant-checkout/preview-combined-sol', decodeData<MerchantCombinedSolPreviewData>, {
          method: 'POST', body: { ...body, includeOffer: true }, signal: controller.signal,
        });
      controller.signal.throwIfAborted();
      if ((asset === 'USDC' ? !('totalUsdc' in q) : !('totalSol' in q)) || q.orderIdx !== row.idx || q.amountUsd !== row.amountUsd || q.walletAddress !== wallet ||
        cents(q.balanceUsd) !== share || cents(q.chainUsd) !== total - share || q.expiresAt > row.expiresAt || q.expiresAt <= Date.now()) {
        throw new Error('Unexpected combined payment estimate');
      }
      setQuote(q);
    } catch (e) { if (!controller.signal.aborted) setError(e); }
    finally { if (!controller.signal.aborted) { active.current = undefined; setBusy(false); } }
  }

  const offer = usdc ?? sol;
  const canReserve = offer?.quoteIdx && !offer.insufficientUsd && !(usdc?.insufficientUsdc ?? sol?.insufficientSol);
  async function reserve() {
    if (!canReserve || !offer || active.current || Date.now() >= offer.expiresAt) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true); setError(undefined);
    try {
      const options = { method: 'POST' as const, body: { shareToken: row.shareToken, quoteIdx: offer.quoteIdx,
        balanceUsd: offer.balanceUsd, failureFeeCapUsd: offer.failureFeeCapUsd }, signal: controller.signal };
      const result = usdc
        ? await userRequest('/v1/user/merchant-checkout/reserve-combined-usdc', decodeData<MerchantCombinedUsdcReservationData>, options)
        : await userRequest('/v1/user/merchant-checkout/reserve-combined-sol', decodeData<MerchantCombinedSolReservationData>, options);
      controller.signal.throwIfAborted();
      const sameTotal = usdc ? 'totalUsdc' in result && result.totalUsdc === usdc.totalUsdc : 'totalSol' in result && result.totalSol === sol?.totalSol;
      if (!sameTotal || result.quoteIdx !== offer.quoteIdx || result.balanceUsd !== offer.balanceUsd || result.failureFeeCapUsd !== offer.failureFeeCapUsd ||
        result.walletAddress !== wallet || result.expiresAt !== offer.expiresAt || !['reserved_unsigned', 'released', 'accepted', 'settled', 'failed'].includes(result.state)) {
        throw new Error('Unexpected combined reservation receipt');
      }
      refresh();
    } catch (e) { if (!controller.signal.aborted) setError(e); }
    finally { if (!controller.signal.aborted) { active.current = undefined; setBusy(false); } }
  }

  return <section>
    <label>{t('combinedBalanceShare')} <input inputMode="decimal" value={balance} disabled={busy}
      onChange={e => { setBalance(e.target.value); setQuote(undefined); setError(undefined); }}/></label>
    {balance && !valid && <p role="alert">{t('combinedInvalidShare', { total: row.amountUsd })}</p>}
    <Button disabled={!valid || busy || Date.now() >= row.expiresAt} onClick={() => void preview()}>{t(asset === 'USDC' ? 'combinedUsdcMode' : 'combinedSolMode')}</Button>
    {error !== undefined && <Failure error={error}/>}
    {quote && <>
      <dl><dt>{t('combinedBalanceShare')}</dt><dd>{quote.balanceUsd} USD</dd>
        <dt>{t('combinedChainShare', { asset })}</dt><dd>{quote.chainUsd} USD · {usdc?.principalUsdc ?? sol?.principalSol} {asset}</dd>
        {usdc && <><dt>1 USDC</dt><dd>{usdc.usdPerUsdc} USD</dd></>}
        <dt>1 SOL</dt><dd>{quote.usdPerSol} USD</dd>
        <dt>{t('combinedNetworkFee')}</dt><dd>{quote.estimatedFeeSol} SOL · {t('combinedCap', { fee: quote.maxFeeSol })}</dd>
        {usdc && <><dt>{t('combinedFeeInUsdc')}</dt><dd>{usdc.feeUsdc} USDC</dd></>}
        <dt>{t('combinedWalletTotal', { asset })}</dt><dd>{usdc?.totalUsdc ?? sol?.totalSol} {asset}</dd>
        <dt>{t('combinedFailureHold')}</dt><dd>{quote.failureFeeCapUsd} USD</dd>
        <dt>{t('combinedRequiredUsd')}</dt><dd>{quote.requiredUsd} USD</dd></dl>
      {usdc && usdc.platformFundingSol !== '0' && <p>{t('combinedPlatformFunding', { funding: usdc.platformFundingSol })}</p>}
      {canReserve && <>
        <p>{t('combinedReserveConsent', { principal: quote.balanceUsd, fee: quote.failureFeeCapUsd })}</p>
        <Button color="primary" disabled={busy} onClick={() => void reserve()}>{t('combinedReserveAction')}</Button>
      </>}
      {quote.insufficientUsd && <p role="alert">{t('combinedInsufficientUsd')}</p>}
      {(usdc?.insufficientUsdc || sol?.insufficientSol) && <p role="alert">{t('combinedInsufficientAsset', { asset })}</p>}
    </>}
  </section>;
}

export function CombinedSolReceipt({ row, userIdx, refresh }: { row: MerchantCheckoutData; userIdx: string; refresh: () => void }) {
  const { t } = useTranslation();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const active = useRef<AbortController>();
  useEffect(() => () => active.current?.abort(), []);
  const [submitted, setSubmitted] = useState(false);
  const usdc = Boolean(row.combinedUsdcReservedQuoteIdx);
  const quoteIdx = usdc ? row.combinedUsdcReservedQuoteIdx : row.combinedSolReservedQuoteIdx;
  const expiresAt = usdc ? row.combinedUsdcReserveExpiresAt : row.combinedSolReserveExpiresAt;
  const state = usdc ? row.combinedUsdcState : row.combinedSolState;
  const wallet = usdc ? row.combinedUsdcReservedWallet : row.combinedSolReservedWallet;
  const balanceUsd = usdc ? row.combinedUsdcReservedBalanceUsd : row.combinedSolReservedBalanceUsd;
  const failureUsd = usdc ? row.combinedUsdcReservedFailureUsd : row.combinedSolReservedFailureUsd;
  const totalAsset = usdc ? row.combinedUsdcReservedTotalUsdc : row.combinedSolReservedTotalSol;
  const asset = usdc ? 'USDC' : 'SOL';
  const canSign = state === 'reserved_unsigned' && (!usdc || !!row.combinedUsdcSigningMessageSha256);
  const unsigned = !state || state === 'reserved_unsigned';
  useEffect(() => {
    if (busy || !unsigned || !expiresAt) return;
    const timer = setTimeout(refresh, Math.max(5000, expiresAt - Date.now()));
    return () => clearTimeout(timer);
  }, [busy, unsigned, expiresAt, refresh]);
  async function sign() {
    if (!canSign || active.current || submitted || !quoteIdx || !wallet) return;
    const controller = new AbortController(), { signal } = controller;
    active.current = controller;
    setBusy(true); setError(undefined);
    try {
      const options = { method: 'POST' as const, body: { shareToken: row.shareToken, quoteIdx }, signal };
      const q = usdc
        ? await userRequest('/v1/user/merchant-checkout/prepare-combined-usdc-signing', decodeData<MerchantUsdcQuoteData>, options)
        : await userRequest('/v1/user/merchant-checkout/prepare-combined-sol-signing', decodeData<MerchantSolQuoteData>, options);
      const full = cents(row.amountUsd), balance = cents(balanceUsd ?? '');
      const sameAsset = usdc ? 'totalUsdc' in q && q.totalUsdc === totalAsset && q.messageSha256 === row.combinedUsdcSigningMessageSha256
        : 'totalSol' in q && q.totalSol === totalAsset;
      if (!sameAsset || full === undefined || !balance || balance >= full || cents(q.amountUsd) !== full - balance ||
        q.quoteIdx !== quoteIdx || q.orderIdx !== row.idx || q.walletAddress !== wallet || q.solFailureFeeCapUsd !== failureUsd || q.expiresAt !== expiresAt) {
        throw new Error('Combined signing terms differ from reserved order');
      }
      const wallets = await listWalletRecords(userIdx, nativeCatalog, nativeVault);
      const local = wallets.find(w => w.available && w.state === 'ready' && w.accounts.some(a => a.network === 'solana' && a.address === wallet));
      if (!local) throw new Error(t('combinedWalletMissing'));
      signal.throwIfAborted();
      const userSignature = await signLocalMerchantSol(userIdx, local.walletId, q, row.idx, q.amountUsd, wallet, signal, asset);
      signal.throwIfAborted();
      if (Date.now() >= q.expiresAt) { refresh(); return; }
      setSubmitted(true);
      const receipt = await userRequest(usdc ? '/v1/user/merchant-checkout/authorize-combined-usdc' : '/v1/user/merchant-checkout/authorize-combined-sol', decodeData<MerchantCheckoutData>, {
        method: 'POST', body: { shareToken: row.shareToken, quoteIdx, userSignature, solFailureFeeCapUsd: q.solFailureFeeCapUsd }, signal,
      });
      signal.throwIfAborted();
      if (receipt.idx !== row.idx || receipt.shareToken !== row.shareToken || receipt.amountUsd !== row.amountUsd) {
        throw new Error('Unexpected combined payment receipt');
      }
      refresh();
    } catch (e) { if (!signal.aborted) setError(e); }
    finally { if (!signal.aborted) { active.current = undefined; setBusy(false); } }
  }
  async function release() {
    if (!quoteIdx || active.current) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true); setError(undefined);
    try {
      const options = { method: 'POST' as const, body: { shareToken: row.shareToken, quoteIdx }, signal: controller.signal };
      const result = usdc
        ? await userRequest('/v1/user/merchant-checkout/release-combined-usdc', decodeData<MerchantCombinedUsdcReservationData>, options)
        : await userRequest('/v1/user/merchant-checkout/release-combined-sol', decodeData<MerchantCombinedSolReservationData>, options);
      controller.signal.throwIfAborted();
      if (result.quoteIdx !== quoteIdx || result.state !== 'released') throw new Error('Unexpected combined release receipt');
      refresh();
    } catch (e) { if (!controller.signal.aborted) setError(e); }
    finally { if (!controller.signal.aborted) { active.current = undefined; setBusy(false); } }
  }
  return <section>
    <p role="status">{t(unsigned ? 'combinedReservedStatus' : state === 'settled' ? 'combinedSettledStatus' : 'combinedSignedStatus', { principal: balanceUsd, fee: failureUsd,
      expiry: new Date(expiresAt!).toLocaleString() })}</p>
    <p className="chain-address">{wallet} · {totalAsset} {asset}</p>
    {error !== undefined && <Failure error={error}/>}
    {submitted && <p>{t('orderCheckResult')}</p>}
    {unsigned && !submitted && <>
      {usdc && !canSign && <p>{t('combinedUsdcRequote')}</p>}
      {canSign && <Button color="primary" disabled={busy || Date.now() >= expiresAt!} onClick={() => void sign()}>{t('combinedSignAction', { asset })}</Button>}
      <Button disabled={busy} onClick={() => void release()}>{t('combinedReleaseAction')}</Button>
    </>}
  </section>;
}
