import { Link, useLocation } from 'react-router';
import { pageOrigin } from '../../app/navigation';
import { combinedPrincipals } from '../../api/entries';
import { businessIdPattern } from './filters';

const detailPaths = new Map([
  ['withdrawal', '/withdrawals'],
  ['withdrawal_fee', '/withdrawals'],
  ['reward_transfer', '/reward-transfers'],
  ['transfer', '/transfers'],
  ['point_draw', '/draws'],
  ['reward', '/reward-grants'],
]);

export function BusinessReference({ type, idx, token, onFollow }: { type: string; idx: string; token?: string | undefined; onFollow?: (to: string) => void }) {
  const location = useLocation();
  const path = detailPaths.get(type);
  const to = token ? `/checkout/${token}` : path && `${path}/${encodeURIComponent(idx)}`;
  const returns = type === 'combined_return' || combinedPrincipals.has(type);
  return to
    ? <Link to={returns ? to + '?view=returns' : to} state={pageOrigin(location)} onClick={event => {
      if (!event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey) onFollow?.(to);
    }}>{idx}</Link>
    : location.pathname === '/wallet' && businessIdPattern.test(idx)
      ? <Link to={`/records?businessIdx=${encodeURIComponent(idx)}`}>{idx}</Link>
      : <>{idx}</>;
}
