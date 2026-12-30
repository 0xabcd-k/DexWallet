import { useContext, useLayoutEffect, useRef, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { formatAmount, useTranslation } from '@dexwallet/i18n';
import { PaymentDepth } from '../../app/payment-navigation';
import { formatCents } from '../../api/reward-transfers';
import { cents } from '../../api/transfers';
import './review.less';

// Keep the entry form mounted while reviewing. Only the top page handles Back.
export function ReviewPage({ title, back, busy, children }: {
  title: string; back: () => void; busy?: boolean; children: ReactNode;
}) {
  const { t } = useTranslation();
  const depth = useContext(PaymentDepth);
  const heading = useRef<HTMLHeadingElement>(null);
  useLayoutEffect(() => {
    depth?.(n => n + 1);
    const previous = document.activeElement;
    heading.current?.focus();
    return () => {
      depth?.(n => n - 1);
      if (previous instanceof HTMLElement) previous.focus({ preventScroll: true });
    };
  }, [depth]);
  return createPortal(<section className="payment-review review-page" aria-label={title} onKeyDown={e => {
    if (e.key === 'Escape' && !busy && !e.defaultPrevented) { e.stopPropagation(); back(); }
  }}>
    <header>
      <button type="button" data-payment-back aria-label={t('back')} disabled={busy} onClick={back}>
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m15 5-7 7 7 7"/></svg>
      </button>
      <h1 tabIndex={-1} ref={heading}>{title}</h1>
    </header>
    {children}
  </section>, document.body);
}

export function ReviewAmount({ amount, unit, children }: { amount: string; unit: string; children?: ReactNode }) {
  const usd = unit === 'USD' ? cents(amount) : undefined;
  return <div className="review-amount">
    <bdi>{formatAmount(usd === undefined ? amount : formatCents(usd), unit)?.split(' ')[0]} <span>{unit}</span></bdi>{children}
  </div>;
}

export function BalanceSummary({ amount, available, problem }: { amount: string; available: string; problem: string }) {
  const { t } = useTranslation();
  const due = cents(amount), balance = cents(available);
  const total = formatAmount(due === undefined ? amount : formatCents(due), 'USD');
  const gap = due !== undefined && balance !== undefined && due > balance ? due - balance : 0n;
  return <>
    <dl className="review-facts">
      <dt>{t('payAsset')}</dt><dd>{t('usdBalance')}</dd>
      <dt>{t('availableBalance')}</dt><dd className={gap ? 'review-low' : ''}>{formatAmount(available, 'USD')}</dd>
      <dt>{t('transferFee')}</dt><dd>0.00 USD</dd>
      <dt>{t('reviewReceives')}</dt><dd>{total}</dd>
      <dt className="review-total">{t('reviewTotal')}</dt><dd className="review-total">{total}</dd>
    </dl>
    {problem && <p role="alert"><span>{t(problem)}</span>{problem === 'transferInsufficient' && gap > 0n && <>
      {' · '}{t('reviewGap', { amount: formatAmount(formatCents(gap), 'USD') })}
    </>}</p>}
  </>;
}
