import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantCheckoutData, MerchantCombinedSolPreviewData, MerchantCombinedSolReservationData, MerchantSolQuoteData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { userRequest } from '../../api/account';
import { cents } from '../../api/transfers';
import { nativeCatalog, nativeVault } from '../../app/native/local-wallet/bridge';
import { listWalletRecords } from '../../app/native/local-wallet/repository';
import { signLocalMerchantSol } from '../../app/native/chain-transfer/sol-deposit';
import { Failure } from '../../auth/context';

export function CombinedSolPreview({ row, wallet, refresh }: { row: MerchantCheckoutData; wallet: string; refresh: () => void }) {
  const { t } = useTranslation();
  const [balance, setBalance] = useState('');
  const [quote, setQuote] = useState<MerchantCombinedSolPreviewData>();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const active = useRef<AbortController>();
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
      const q = await userRequest('/v1/user/merchant-checkout/preview-combined-sol', decodeData<MerchantCombinedSolPreviewData>, {
        method: 'POST', body: { shareToken: row.shareToken, walletAddress: wallet, balanceUsd: balance, includeOffer: true }, signal: controller.signal,
      });
      controller.signal.throwIfAborted();
      if (q.orderIdx !== row.idx || q.amountUsd !== row.amountUsd || q.walletAddress !== wallet ||
        cents(q.balanceUsd) !== share || cents(q.chainUsd) !== total - share || q.expiresAt > row.expiresAt || q.expiresAt <= Date.now()) {
        throw new Error('Unexpected combined SOL estimate');
      }
      setQuote(q);
    } catch (e) { if (!controller.signal.aborted) setError(e); }
    finally { if (!controller.signal.aborted) { active.current = undefined; setBusy(false); } }
  }

  async function reserve() {
    if (!quote?.quoteIdx || quote.insufficientUsd || quote.insufficientSol || active.current || Date.now() >= quote.expiresAt) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true); setError(undefined);
    try {
      const result = await userRequest('/v1/user/merchant-checkout/reserve-combined-sol', decodeData<MerchantCombinedSolReservationData>, {
        method: 'POST', body: { shareToken: row.shareToken, quoteIdx: quote.quoteIdx, balanceUsd: quote.balanceUsd, failureFeeCapUsd: quote.failureFeeCapUsd }, signal: controller.signal,
      });
      controller.signal.throwIfAborted();
      if (result.quoteIdx !== quote.quoteIdx || result.balanceUsd !== quote.balanceUsd || result.failureFeeCapUsd !== quote.failureFeeCapUsd ||
        result.totalSol !== quote.totalSol || result.walletAddress !== wallet || !['reserved_unsigned', 'released', 'accepted', 'settled', 'failed'].includes(result.state)) {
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
    <Button disabled={!valid || busy || Date.now() >= row.expiresAt} onClick={() => void preview()}>{t('combinedSolMode')}</Button>
    {error !== undefined && <Failure error={error}/>}
    {quote && <>
      <dl><dt>{t('combinedBalanceShare')}</dt><dd>{quote.balanceUsd} USD</dd>
        <dt>{t('combinedChainShare')}</dt><dd>{quote.chainUsd} USD · {quote.principalSol} SOL</dd>
        <dt>1 SOL</dt><dd>{quote.usdPerSol} USD</dd>
        <dt>{t('combinedNetworkFee')}</dt><dd>{quote.estimatedFeeSol} SOL · {t('combinedCap', { fee: quote.maxFeeSol })}</dd>
        <dt>{t('combinedWalletTotal')}</dt><dd>{quote.totalSol} SOL</dd>
        <dt>{t('combinedFailureHold')}</dt><dd>{quote.failureFeeCapUsd} USD</dd>
        <dt>{t('combinedRequiredUsd')}</dt><dd>{quote.requiredUsd} USD</dd></dl>
      {quote.quoteIdx && !quote.insufficientUsd && !quote.insufficientSol && <>
        <p>{t('combinedReserveConsent', { principal: quote.balanceUsd, fee: quote.failureFeeCapUsd })}</p>
        <Button color="primary" disabled={busy} onClick={() => void reserve()}>{t('combinedReserveAction')}</Button>
      </>}
      {quote.insufficientUsd && <p role="alert">{t('combinedInsufficientUsd')}</p>}
      {quote.insufficientSol && <p role="alert">{t('combinedInsufficientSol')}</p>}
    </>}
  </section>;
}

export function CombinedSolReceipt({ row, userIdx, refresh }: { row: MerchantCheckoutData; userIdx: string; refresh: () => void }) {
  const { t } = useTranslation();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const active = useRef<AbortController>();
  useEffect(() => () => active.current?.abort(), []);
  const [submitted, setSubmitted] = useState(false);
  const unsigned = !row.combinedSolState || row.combinedSolState === 'reserved_unsigned';
  useEffect(() => {
    if (busy || !unsigned || !row.combinedSolReserveExpiresAt) return;
    const timer = setTimeout(refresh, Math.max(5000, row.combinedSolReserveExpiresAt - Date.now()));
    return () => clearTimeout(timer);
  }, [busy, unsigned, row.combinedSolReserveExpiresAt, refresh]);
  async function sign() {
    const quoteIdx = row.combinedSolReservedQuoteIdx, wallet = row.combinedSolReservedWallet;
    if (active.current || submitted || !unsigned || !quoteIdx || !wallet) return;
    const controller = new AbortController(), { signal } = controller;
    active.current = controller;
    setBusy(true); setError(undefined);
    try {
      const q = await userRequest('/v1/user/merchant-checkout/prepare-combined-sol-signing', decodeData<MerchantSolQuoteData>,
        { method: 'POST', body: { shareToken: row.shareToken, quoteIdx }, signal });
      const full = cents(row.amountUsd), balance = cents(row.combinedSolReservedBalanceUsd!);
      if (full === undefined || !balance || balance >= full || cents(q.amountUsd) !== full - balance ||
        q.quoteIdx !== quoteIdx || q.walletAddress !== wallet || q.totalSol !== row.combinedSolReservedTotalSol ||
        q.solFailureFeeCapUsd !== row.combinedSolReservedFailureUsd || q.expiresAt !== row.combinedSolReserveExpiresAt) {
        throw new Error('Combined SOL signing terms differ from reserved order');
      }
      const wallets = await listWalletRecords(userIdx, nativeCatalog, nativeVault);
      const local = wallets.find(w => w.available && w.state === 'ready' && w.accounts.some(a => a.network === 'solana' && a.address === wallet));
      if (!local) throw new Error(t('combinedWalletMissing'));
      signal.throwIfAborted();
      const userSignature = await signLocalMerchantSol(userIdx, local.walletId, q, row.idx, q.amountUsd, wallet, signal, 'SOL');
      signal.throwIfAborted();
      if (Date.now() >= q.expiresAt) { refresh(); return; }
      setSubmitted(true);
      const receipt = await userRequest('/v1/user/merchant-checkout/authorize-combined-sol', decodeData<MerchantCheckoutData>, {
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
    if (!row.combinedSolReservedQuoteIdx || active.current) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true); setError(undefined);
    try {
      const result = await userRequest('/v1/user/merchant-checkout/release-combined-sol', decodeData<MerchantCombinedSolReservationData>, {
        method: 'POST', body: { shareToken: row.shareToken, quoteIdx: row.combinedSolReservedQuoteIdx }, signal: controller.signal,
      });
      controller.signal.throwIfAborted();
      if (result.quoteIdx !== row.combinedSolReservedQuoteIdx || result.state !== 'released') throw new Error('Unexpected combined release receipt');
      refresh();
    } catch (e) { if (!controller.signal.aborted) setError(e); }
    finally { if (!controller.signal.aborted) { active.current = undefined; setBusy(false); } }
  }
  return <section>
    <p role="status">{t(unsigned ? 'combinedReservedStatus' : row.combinedSolState === 'settled' ? 'combinedSettledStatus' : 'combinedSignedStatus', { principal: row.combinedSolReservedBalanceUsd, fee: row.combinedSolReservedFailureUsd,
      expiry: new Date(row.combinedSolReserveExpiresAt!).toLocaleString() })}</p>
    <p className="chain-address">{row.combinedSolReservedWallet} · {row.combinedSolReservedTotalSol} SOL</p>
    {error !== undefined && <Failure error={error}/>}
    {submitted && <p>{t('orderCheckResult')}</p>}
    {unsigned && !submitted && <>
      {row.combinedSolState === 'reserved_unsigned' && <Button color="primary" disabled={busy || Date.now() >= row.combinedSolReserveExpiresAt!} onClick={() => void sign()}>{t('combinedSignAction')}</Button>}
      <Button disabled={busy} onClick={() => void release()}>{t('combinedReleaseAction')}</Button>
    </>}
  </section>;
}
