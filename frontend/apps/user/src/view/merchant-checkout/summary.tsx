import { useState } from 'react';
import type { MerchantCheckoutData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { cents } from '../../api/transfers';
import { formatCents } from '../../api/reward-transfers';
import { useSecondsLeft } from '../payment/use-seconds-left';

export function hasOriginalPayment(row: MerchantCheckoutData) {
  if (row.state !== 'open') return row.state === 'processing';
  const states = [row.solAttemptStatus, row.baseState, row.tonPaymentState];
  const reservations = [
    [row.combinedSolReservedQuoteIdx, row.combinedSolState], [row.combinedUsdcReservedQuoteIdx, row.combinedUsdcState],
    [row.combinedTokenReservedQuoteIdx, row.combinedTokenState], [row.combinedBaseEthQuoteIdx, row.combinedBaseEthState],
    [row.combinedBaseUsdcQuoteIdx, row.combinedBaseUsdcState],
  ];
  return !!(row.paymentIdx || row.combinedTonReservedQuoteIdx || row.combinedTonUsdtReservedQuoteIdx ||
    reservations.some(([id, state]) => (id || state) && state !== 'released' && state !== 'failed') ||
    states.some(state => state && !['failed', 'expired', 'expired_unpaid'].includes(state)));
}

export function balanceShare(row: MerchantCheckoutData) {
  return row.combinedSolReservedBalanceUsd ?? row.combinedUsdcReservedBalanceUsd ?? row.combinedTokenReservedBalanceUsd ??
    row.combinedBaseEthBalanceUsd ?? row.combinedBaseUsdcBalanceUsd ?? row.combinedTonBalanceUsd;
}

function OrderProgress({ row }: { row: MerchantCheckoutData }) {
  const { t } = useTranslation();
  const share = balanceShare(row);
  const principal = share ? cents(share) : undefined;
  const unsigned = [row.combinedSolState, row.combinedUsdcState, row.combinedTokenState, row.combinedBaseEthState, row.combinedBaseUsdcState]
    .includes('reserved_unsigned') || row.combinedTonReservedQuoteIdx || row.combinedTonUsdtReservedQuoteIdx;
  const received = row.solAttemptStatus === 'finalized' || row.baseState === 'credited' || row.tonPaymentState === 'credited';
  return <section className="checkout-progress">
    <h3>{t('checkoutProgress')}</h3>
    {!!principal && <div><span>{t('checkoutHeld')}</span><bdi>{share} USD</bdi></div>}
    {!!principal && <div><span>{t('checkoutRemainder')}</span><bdi>{formatCents(cents(row.amountUsd)! - principal)} USD</bdi></div>}
    <p>{t(received ? 'checkoutSettling' : unsigned ? 'checkoutAwaitSignature' : 'orderWait')}</p>
  </section>;
}

export function OrderSummary({ row, uncertain }: { row: MerchantCheckoutData; uncertain: boolean }) {
  const { t } = useTranslation();
  const [copied, setCopied] = useState<'copied' | 'checkoutCopyFailed'>();
  const tracking = hasOriginalPayment(row);
  const waiting = uncertain || tracking;
  const seconds = useSecondsLeft(row.state === 'open' && !waiting ? row.expiresAt : undefined);
  const state = waiting ? 'processing' : row.state === 'open' && !seconds ? 'expired' : row.state;
  const two = (n: number) => String(n).padStart(2, '0');
  const time = (seconds >= 3600 ? Math.floor(seconds / 3600) + ':' : '') + two(Math.floor(seconds / 60) % 60) + ':' + two(seconds % 60);
  async function copy() {
    try { await navigator.clipboard.writeText(row.idx); setCopied('copied'); }
    catch { setCopied('checkoutCopyFailed'); }
  }
  return <>
    <header className="checkout-summary" data-state={state}>
      <div className="checkout-title">
        <span>{t('orderMerchant')} · {row.merchantName}</span>
        <span role="status">{t('order_' + state)}</span>
      </div>
      <h2>{row.title}</h2>
      <strong>{row.amountUsd} USD</strong>
      <div className="checkout-identifier">
        <span>{t('returnOrderNumber')} · <bdi>{row.idx}</bdi></span>
        <button type="button" aria-label={t('checkoutCopy')} onClick={() => void copy()}>
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden>
            <rect x="8" y="8" width="12" height="13" rx="2"/><path d="M15 5V4a1 1 0 0 0-1-1H4a1 1 0 0 0-1 1v11a1 1 0 0 0 1 1h1"/>
          </svg>
        </button>
        {copied && <small role="status">{t(copied)}</small>}
      </div>
      {state === 'open' && <div className="checkout-deadline">
        <span>{t('orderDeadline')} · {new Date(row.expiresAt).toLocaleString()}</span>
        <time>{time}</time>
      </div>}
      {(state === 'closed' || state === 'expired') && <p>{t('orderEnded')}</p>}
    </header>
    {tracking && <OrderProgress row={row}/>}
  </>;
}
