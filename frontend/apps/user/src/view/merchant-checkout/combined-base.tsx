import { CheckoutFees } from './fees';
import { useContribution } from './split';
import { useCheckoutWrite } from './write';
import { useCheckoutQuote } from './wallet';
import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantCheckoutData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { userRequest } from '../../api/account';
import { cents } from '../../api/transfers';
import { nativeCatalog, nativeVault } from '../../app/native/local-wallet/bridge';
import { listWalletRecords } from '../../app/native/local-wallet/repository';
import { checkCombinedBase, type CombinedBaseQuote, type MerchantBaseQuote, signMerchantBase } from '../../app/native/chain-transfer/base-deposit';
import { baseDepositETH, baseDepositUSDC } from '../../app/native/chain-transfer/base-deposit-asset';
import { Failure } from '../../auth/context';

const prefix = '/v1/user/merchant-checkout/';
type Props = { row: MerchantCheckoutData; refresh: () => void };

function reservation(row: MerchantCheckoutData) {
  if (row.baseAssetId === baseDepositUSDC && !row.combinedBaseEthQuoteIdx) {
    return {
      asset: 'USDC' as const, quoteIdx: row.combinedBaseUsdcQuoteIdx, wallet: row.combinedBaseUsdcWallet,
      state: row.combinedBaseUsdcState, principal: row.combinedBaseUsdcBalanceUsd,
      expiry: row.combinedBaseUsdcExpiresAt, total: row.combinedBaseUsdcTotal,
    };
  }
  if (row.baseAssetId === baseDepositETH && !row.combinedBaseUsdcQuoteIdx) {
    return {
      asset: 'ETH' as const, quoteIdx: row.combinedBaseEthQuoteIdx, wallet: row.combinedBaseEthWallet,
      state: row.combinedBaseEthState, principal: row.combinedBaseEthBalanceUsd,
      expiry: row.combinedBaseEthExpiresAt, total: row.combinedBaseEthTotal,
    };
  }
}

export function CombinedBasePreview({ row, wallet, refresh, asset }: Props & { wallet: string; asset: 'ETH' | 'USDC' }) {
  const { t } = useTranslation();
  const balance = useContribution()?.balance ?? '';
  const { quote, setQuote, clock, expired } = useCheckoutQuote<CombinedBaseQuote>(row.expiresAt);
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const [checkOrder, setCheckOrder] = useState(false);
  const active = useRef<AbortController>();
  const usdc = asset === 'USDC';
  const share = cents(balance), total = cents(row.amountUsd);
  const valid = share !== undefined && total !== undefined && share > 0n && share < total;

  useEffect(() => () => active.current?.abort(), []);

  async function preview() {
    if (!valid || active.current || Date.now() >= row.expiresAt) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true); setQuote(undefined); setError(undefined);
    try {
      const q = await userRequest(prefix + 'offer-combined-base-' + asset.toLowerCase(), decodeData<CombinedBaseQuote>, {
        method: 'POST', signal: controller.signal, body: { shareToken: row.shareToken, walletAddress: wallet, balanceUsd: balance },
      });
      controller.signal.throwIfAborted();
      checkCombinedBase(q, row, share, wallet, asset);
      setQuote(q);
    } catch (e) {
      if (!controller.signal.aborted) setError(e);
    } finally {
      active.current = undefined;
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  const write = useCheckoutWrite();
  async function reserve() {
    if (!quote?.quoteIdx || active.current || quote.insufficientUsd || shortAsset || Date.now() >= quote.expiresAt) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true); setError(undefined); setCheckOrder(true);
    try {
      await write(async () => {
        const result = await userRequest(prefix + 'reserve-combined-base-' + asset.toLowerCase(), decodeData<MerchantCheckoutData>, {
          method: 'POST', signal: controller.signal, body: {
            shareToken: row.shareToken, quoteIdx: quote.quoteIdx, balanceUsd: quote.balanceUsd,
            basePaymentCapUsd: quote.basePaymentCapUsd, baseChangeCapUsd: quote.baseChangeCapUsd,
          },
        });
        const held = reservation(result);
        if (result.idx !== row.idx || result.shareToken !== row.shareToken || held?.asset !== asset ||
            held.quoteIdx !== quote.quoteIdx || held.wallet !== wallet || held.principal !== quote.balanceUsd ||
            held.total !== ('totalUsdc' in quote ? quote.totalUsdc : quote.totalEth) || held.expiry !== quote.expiresAt ||
            result.basePaymentCapUsd !== quote.basePaymentCapUsd || result.baseChangeCapUsd !== quote.baseChangeCapUsd) {
          throw new Error('Unexpected Base reservation');
        }
        if (!controller.signal.aborted) refresh();
      });
    } catch (e) {
      if (!controller.signal.aborted) setError(e);
    } finally {
      active.current = undefined;
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  const shortAsset = quote && ('totalUsdc' in quote ? quote.insufficientUsdc : quote.insufficientEth);
  if (checkOrder) return <>{error !== undefined && <Failure error={error}/>}<p role="status">{t('orderCheckResult')}</p></>;
  return <section>
    {clock}
    <p>{t(usdc ? 'combinedBaseUsdcNotice' : 'combinedBaseEthNotice')}</p>
    <Button loading={busy} disabled={!valid || busy || Date.now() >= row.expiresAt} onClick={() => void preview()}>{t(busy && !quote ? 'checkoutQuoteLoading' : expired ? 'reviewRefresh' : usdc ? 'combinedBaseUsdcMode' : 'combinedBaseEthMode')}</Button>
    {error !== undefined && <Failure error={error}/>}
    {quote && <>
      <dl>
        <dt>{t('combinedBalanceShare')}</dt><dd>{quote.balanceUsd} USD</dd>
        <dt>1 ETH</dt><dd>{quote.usdPerEth} USD</dd>
        {'totalUsdc' in quote && <><dt>1 USDC</dt><dd>{quote.usdPerUsdc} USD</dd></>}
        <dt>{t('combinedChainShare', { asset })}</dt><dd>{quote.chainUsd} USD · {'totalUsdc' in quote ? quote.principalUsdc : quote.principalEth} {asset}</dd>
        <dt>{t('merchantBaseFeeCap')}</dt><dd>{'totalUsdc' in quote ? quote.feeCapUsdc + ' USDC (' + quote.feeCapEth + ' ETH)' : quote.feeCapEth + ' ETH'}</dd>
        <dt>{t('combinedWalletTotal', { asset })}</dt><dd style={shortAsset ? { color: 'var(--adm-color-danger)' } : undefined}>{'totalUsdc' in quote ? quote.totalUsdc : quote.totalEth} {asset}</dd>
        <dt>{t('merchantChangeEstimate')}</dt><dd>{quote.changeGasEstimateEth} ETH · {quote.changeGasEstimateUsd} USD</dd>
        <dt>{t('merchantChangeBudget')}</dt><dd>{quote.changeGasBudgetEth} ETH · {quote.changeGasBudgetUsd} USD</dd>
        <dt>{t('combinedFailureHold')}</dt><dd>{quote.basePaymentCapUsd} USD</dd>
        <dt>{t('baseReturnGas')}</dt><dd>{quote.baseChangeCapUsd} USD</dd>
        <dt>{t('combinedRequiredUsd')}</dt><dd style={quote.insufficientUsd ? { color: 'var(--adm-color-danger)' } : undefined}>{quote.requiredUsd} USD</dd>
      </dl>
      <CheckoutFees orderUsd={row.amountUsd} walletTotal={'totalEth' in quote ? quote.totalEth + ' ETH' : quote.totalUsdc + ' USDC'}
        cap={quote.feeCapEth + ' ETH'} failureUsd={quote.basePaymentCapUsd} changeUsd={quote.baseChangeCapUsd}/>
      {quote.insufficientUsd && <p role="alert">{t('combinedInsufficientUsd')}</p>}
      {shortAsset && <p role="alert">{t('combinedInsufficientAsset', { asset })}</p>}
      {quote.quoteIdx && !quote.insufficientUsd && !shortAsset && <>
        <p>{t('combinedBaseConsent', { required: quote.requiredUsd, asset })}</p>
        <Button color="primary" disabled={busy} onClick={() => void reserve()}>{t('combinedReserveAction')}</Button>
      </>}
      <p>{t('combinedBaseExpiry', { time: new Date(quote.expiresAt).toLocaleTimeString() })}</p>
    </>}
  </section>;
}

export function CombinedBaseReceipt(props: Props & { userIdx: string }) {
  const held = reservation(props.row);
  return held ? <ReservationActions {...props} held={held}/> : null;
}

function ReservationActions({ row, userIdx, refresh, held }: Props & {
  userIdx: string; held: NonNullable<ReturnType<typeof reservation>>;
}) {
  const { t } = useTranslation();
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false), [checkOrder, setCheckOrder] = useState(false);
  const [missing, setMissing] = useState(false);
  const active = useRef<AbortController>();
  const { quoteIdx, wallet, state, principal, expiry, asset, total } = held;
  const route = 'combined-base-' + asset.toLowerCase();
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
        const q = await userRequest(prefix + 'prepare-' + route + '-signing', decodeData<MerchantBaseQuote>,
          { method: 'POST', signal, body: attempt });
        signal.throwIfAborted();
        const part = cents(principal), chain = cents(q.amountUsd);
        if (!part || !chain || part + chain !== cents(row.amountUsd) || q.quoteIdx !== quoteIdx ||
            q.expiresAt !== expiry || expiry > row.expiresAt || ('totalUsdc' in q) !== (asset === 'USDC') ||
            ('totalEth' in q) !== (asset === 'ETH') || ('totalUsdc' in q ? q.totalUsdc : q.totalEth) !== total ||
            !q.basePaymentCapUsd || !q.baseChangeCapUsd || q.basePaymentCapUsd !== row.basePaymentCapUsd ||
            q.baseChangeCapUsd !== row.baseChangeCapUsd || q.feeFundingPending) throw new Error('Inconsistent reserved Base payment');
        userSignature = await signMerchantBase(userIdx, original.walletId, q, row.idx, q.amountUsd, wallet, signal);
        signal.throwIfAborted();
        if (Date.now() >= expiry) return;
      }
      setCheckOrder(true);
      const result = await userRequest(prefix + (sign ? 'authorize-' : 'release-') + route,
        decodeData<MerchantCheckoutData>, { method: 'POST', signal, body: sign ? {
          ...attempt, userSignature, basePaymentCapUsd: row.basePaymentCapUsd, baseChangeCapUsd: row.baseChangeCapUsd,
        } : attempt });
      if (result.idx !== row.idx || result.shareToken !== row.shareToken) throw new Error('Unexpected Base order');
      if (!signal.aborted) refresh();
    } catch (e) {
      if (!signal.aborted) setError(e);
    } finally {
      active.current = undefined;
      if (!signal.aborted) setBusy(false);
    }
  }

  if (state === 'settled') return <p>{t('combinedSettledStatus', { principal })}</p>;
  if (state === 'failed') return <p role="status">{t('combinedBaseFailed', { principal })}</p>;
  if (state === 'accepted') return <p role="status">{t('combinedBasePending', { principal })}</p>;
  if (state !== 'reserved_unsigned' || !expiry) return null;
  return <section>
    <p>{expired ? t('combinedBaseExpired') : t('combinedBaseReserved', { principal, time: new Date(expiry).toLocaleTimeString() })}</p>
    <p className="chain-address">{wallet}</p>
    <p>{t('combinedWalletTotal', { asset })} · {total} {asset}</p>
    {error !== undefined && <Failure error={error}/>}
    {missing && <p role="alert">{t('combinedBaseWalletMissing')}</p>}
    {checkOrder ? <p role="status">{t('orderCheckResult')}</p> : <>
      {!expired && !missing && <Button color="primary" disabled={busy} onClick={() => void act(true)}>{t('combinedSignAction', { asset })}</Button>}
      <Button disabled={busy} onClick={() => void act(false)}>{t('combinedReleaseAction')}</Button>
    </>}
  </section>;
}
