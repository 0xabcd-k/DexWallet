import { Link, useLocation, useSearchParams } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';

type ReviewKind = import('@dexwallet/api-contract/platform').AdminReviewItem['kind'];
const queues: Record<ReviewKind | 'application' | 'address', string> = {
  application: '/merchant-applications', address: '/settlement-addresses', reward: '/reward-transfers',
  withdrawal: '/withdrawals', settlement: '/settlements', balance_refund: '/balance-refunds',
  sol_refund: '/sol-refunds', base_refund: '/base-refunds', ton_refund: '/ton-refunds',
};

export function focusedQueuePath(kind: keyof typeof queues, idx: string, version?: number) {
  const params = new URLSearchParams({ focusIdx: idx });
  if (version) params.set('version', String(version));
  return queues[kind] + '?' + params.toString();
}

export function paymentReviewPath(orderIdx: string, quoteIdx?: string, eventIdx?: string) {
  if (!quoteIdx && !eventIdx) return null;
  const query = new URLSearchParams({ orderIdx });
  if (eventIdx) query.set('eventIdx', eventIdx);
  else if (quoteIdx) query.set('quoteIdx', quoteIdx);
  return '/payment-review?' + query.toString();
}

export function useQueueFocus(page: number) {
  const [params] = useSearchParams();
  const idx = params.get('focusIdx') || '';
  const search = new URLSearchParams({ page: idx ? '1' : String(page) });
  if (idx) {
    search.set('focusIdx', idx);
    const version = params.get('version');
    if (version) search.set('version', version);
  }
  return { idx, query: '?' + search.toString() };
}

export function QueueBack({ workOnly = false }: { workOnly?: boolean } = {}) {
  const { t } = useTranslation();
  const { pathname, state } = useLocation();
  const query = typeof state?.workQuery === 'string' && state.workQuery.startsWith('?') ? state.workQuery : '';
  const reviews = typeof state?.reviewQuery === 'string' && state.reviewQuery.startsWith('?') ? state.reviewQuery : '';
  return <nav className="work-back">
    {reviews ? <Link to={'/reviews' + reviews}>{t('reviewsBack')}</Link> :
      <Link to={'/overview' + query}>{t('workBack')}</Link>}
    {!workOnly && <Link to={pathname}>{t('workQueue')}</Link>}
  </nav>;
}
