import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantCheckoutData, MerchantCombinedBaseEthPreviewData, MerchantBaseEthQuoteData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { userRequest } from '../../api/account';
import { cents } from '../../api/transfers';
import { nativeCatalog, nativeVault } from '../../app/native/local-wallet/bridge';
import { listWalletRecords } from '../../app/native/local-wallet/repository';
import { checkCombinedBaseEth, signMerchantBase } from '../../app/native/chain-transfer/base-deposit';
import { Failure } from '../../auth/context';

const prefix = '/v1/user/merchant-checkout/';
type Props = { row: MerchantCheckoutData; refresh: () => void };

export function CombinedBaseEthPreview({ row, wallet, refresh }: Props & { wallet: string }) {
  const { t } = useTranslation();
  const [balance, setBalance] = useState('');
  const [quote, setQuote] = useState<MerchantCombinedBaseEthPreviewData>();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const [checkOrder, setCheckOrder] = useState(false);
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
    setBusy(true); setQuote(undefined); setError(undefined);
    try {
      const q = await userRequest(prefix + 'offer-combined-base-eth', decodeData<MerchantCombinedBaseEthPreviewData>, {
        method: 'POST', signal: controller.signal, body: { shareToken: row.shareToken, walletAddress: wallet, balanceUsd: balance },
      });
      controller.signal.throwIfAborted();
      checkCombinedBaseEth(q, row, share, wallet);
      setQuote(q);
    } catch (e) {
      if (!controller.signal.aborted) setError(e);
    } finally {
      active.current = undefined;
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  async function reserve() {
    if (!quote?.quoteIdx || active.current || quote.insufficientUsd || quote.insufficientEth || Date.now() >= quote.expiresAt) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true); setError(undefined); setCheckOrder(true);
    try {
      const result = await userRequest(prefix + 'reserve-combined-base-eth', decodeData<MerchantCheckoutData>, {
        method: 'POST', signal: controller.signal, body: {
          shareToken: row.shareToken, quoteIdx: quote.quoteIdx, balanceUsd: quote.balanceUsd,
          basePaymentCapUsd: quote.basePaymentCapUsd, baseChangeCapUsd: quote.baseChangeCapUsd,
        },
      });
      if (result.idx !== row.idx || result.shareToken !== row.shareToken || result.combinedBaseEthQuoteIdx !== quote.quoteIdx ||
          result.combinedBaseEthWallet !== wallet || result.combinedBaseEthBalanceUsd !== quote.balanceUsd ||
          result.combinedBaseEthTotal !== quote.totalEth || result.basePaymentCapUsd !== quote.basePaymentCapUsd ||
          result.baseChangeCapUsd !== quote.baseChangeCapUsd) throw new Error('Unexpected ETH reservation');
      if (!controller.signal.aborted) refresh();
    } catch (e) {
      if (!controller.signal.aborted) setError(e);
    } finally {
      active.current = undefined;
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  if (checkOrder) return <>{error !== undefined && <Failure error={error}/>}<p role="status">{t('orderCheckResult')}</p></>;
  return <section>
    <p>{t('combinedBaseEthNotice')}</p>
    <label>{t('combinedBalanceShare')} <input inputMode="decimal" value={balance} disabled={busy}
      onChange={e => { setBalance(e.target.value); setQuote(undefined); setError(undefined); }}/></label>
    {balance && !valid && <p role="alert">{t('combinedInvalidShare', { total: row.amountUsd })}</p>}
    <Button loading={busy} disabled={!valid || busy || Date.now() >= row.expiresAt} onClick={() => void preview()}>{t('combinedBaseEthMode')}</Button>
    {error !== undefined && <Failure error={error}/>}
    {quote && <>
      <dl>
        <dt>{t('combinedBalanceShare')}</dt><dd>{quote.balanceUsd} USD</dd>
        <dt>1 ETH</dt><dd>{quote.usdPerEth} USD</dd>
        <dt>{t('combinedChainShare', { asset: 'ETH' })}</dt><dd>{quote.chainUsd} USD · {quote.principalEth} ETH</dd>
        <dt>{t('merchantBaseFeeCap')}</dt><dd>{quote.feeCapEth} ETH</dd>
        <dt>{t('combinedWalletTotal', { asset: 'ETH' })}</dt><dd>{quote.totalEth} ETH</dd>
        <dt>{t('merchantChangeEstimate')}</dt><dd>{quote.changeGasEstimateEth} ETH · {quote.changeGasEstimateUsd} USD</dd>
        <dt>{t('merchantChangeBudget')}</dt><dd>{quote.changeGasBudgetEth} ETH · {quote.changeGasBudgetUsd} USD</dd>
        <dt>{t('combinedFailureHold')}</dt><dd>{quote.basePaymentCapUsd} USD</dd>
        <dt>{t('baseReturnGas')}</dt><dd>{quote.baseChangeCapUsd} USD</dd>
        <dt>{t('combinedRequiredUsd')}</dt><dd>{quote.requiredUsd} USD</dd>
      </dl>
      {quote.insufficientUsd && <p role="alert">{t('combinedInsufficientUsd')}</p>}
      {quote.insufficientEth && <p role="alert">{t('combinedInsufficientAsset', { asset: 'ETH' })}</p>}
      {quote.quoteIdx && !quote.insufficientUsd && !quote.insufficientEth && <>
        <p>{t('combinedBaseEthConsent', { required: quote.requiredUsd })}</p>
        <Button color="primary" disabled={busy} onClick={() => void reserve()}>{t('combinedReserveAction')}</Button>
      </>}
      <p>{t('combinedBaseEthExpiry', { time: new Date(quote.expiresAt).toLocaleTimeString() })}</p>
    </>}
  </section>;
}

export function CombinedBaseEthReceipt({ row, userIdx, refresh }: Props & { userIdx: string }) {
  const { t } = useTranslation();
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false), [checkOrder, setCheckOrder] = useState(false);
  const [missing, setMissing] = useState(false);
  const active = useRef<AbortController>();
  const { combinedBaseEthQuoteIdx: quoteIdx, combinedBaseEthWallet: wallet, combinedBaseEthState: state,
    combinedBaseEthBalanceUsd: principal, combinedBaseEthExpiresAt: expiry } = row;
  const [expired, setExpired] = useState(!expiry || Date.now() >= expiry);
  useEffect(() => () => active.current?.abort(), []);
  useEffect(() => {
    if (state !== 'reserved_unsigned' || !expiry) return;
    const timer = setTimeout(() => setExpired(true), Math.max(0, expiry - Date.now()));
    return () => clearTimeout(timer);
  }, [state, expiry]);

  async function act(sign: boolean) {
    if (active.current || checkOrder || state !== 'reserved_unsigned' || !wallet || !quoteIdx || !principal || !expiry) return;
    const controller = new AbortController(), { signal } = controller;
    active.current = controller;
    setBusy(true); setError(undefined);
    try {
      const attempt = { shareToken: row.shareToken, quoteIdx };
      let userSignature: string | undefined;
      if (sign) {
        if (Date.now() >= expiry) return;
        const records = await listWalletRecords(userIdx, nativeCatalog, nativeVault);
        signal.throwIfAborted();
        const original = records.find(r => r.available && r.state === 'ready' && r.accounts.some(a =>
          a.network === 'base' && a.address.toLowerCase() === wallet.toLowerCase()));
        if (!original) { setMissing(true); return; }
        const q = await userRequest(prefix + 'prepare-combined-base-eth-signing', decodeData<MerchantBaseEthQuoteData>,
          { method: 'POST', signal, body: attempt });
        signal.throwIfAborted();
        const part = cents(principal), chain = cents(q.amountUsd);
        if (!part || !chain || part + chain !== cents(row.amountUsd) || q.quoteIdx !== quoteIdx ||
            q.expiresAt !== expiry || expiry > row.expiresAt || q.totalEth !== row.combinedBaseEthTotal ||
            !q.basePaymentCapUsd || !q.baseChangeCapUsd || q.basePaymentCapUsd !== row.basePaymentCapUsd ||
            q.baseChangeCapUsd !== row.baseChangeCapUsd || q.feeFundingPending) throw new Error('Inconsistent reserved ETH payment');
        userSignature = await signMerchantBase(userIdx, original.walletId, q, row.idx, q.amountUsd, wallet, signal);
        signal.throwIfAborted();
        if (Date.now() >= expiry) return;
      }
      setCheckOrder(true);
      const result = await userRequest(prefix + (sign ? 'authorize-combined-base-eth' : 'release-combined-base-eth'),
        decodeData<MerchantCheckoutData>, { method: 'POST', signal, body: sign ? {
          ...attempt, userSignature, basePaymentCapUsd: row.basePaymentCapUsd, baseChangeCapUsd: row.baseChangeCapUsd,
        } : attempt });
      if (result.idx !== row.idx || result.shareToken !== row.shareToken) throw new Error('Unexpected ETH order');
      if (!signal.aborted) refresh();
    } catch (e) {
      if (!signal.aborted) setError(e);
    } finally {
      active.current = undefined;
      if (!signal.aborted) setBusy(false);
    }
  }

  if (state === 'settled') return <p>{t('combinedSettledStatus', { principal })}</p>;
  if (state === 'failed') return <p role="status">{t('combinedBaseEthFailed', { principal })}</p>;
  if (state === 'accepted') return <p role="status">{t('combinedBaseEthPending', { principal })}</p>;
  if (state !== 'reserved_unsigned' || !expiry) return null;
  return <section>
    <p>{expired ? t('combinedBaseEthExpired') : t('combinedBaseEthReserved', { principal, time: new Date(expiry).toLocaleTimeString() })}</p>
    <p className="chain-address">{wallet}</p>
    <p>{t('combinedWalletTotal', { asset: 'ETH' })} · {row.combinedBaseEthTotal} ETH</p>
    {error !== undefined && <Failure error={error}/>}
    {missing && <p role="alert">{t('combinedBaseEthWalletMissing')}</p>}
    {checkOrder ? <p role="status">{t('orderCheckResult')}</p> : <>
      {!expired && !missing && <Button color="primary" disabled={busy} onClick={() => void act(true)}>{t('combinedSignAction', { asset: 'ETH' })}</Button>}
      <Button disabled={busy} onClick={() => void act(false)}>{t('combinedReleaseAction')}</Button>
    </>}
  </section>;
}
