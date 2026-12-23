import { Link, useLocation, useSearchParams } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';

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
  return <nav className="work-back">
    <Link to={'/overview' + query}>{t('workBack')}</Link>
    {!workOnly && <Link to={pathname}>{t('workQueue')}</Link>}
  </nav>;
}
