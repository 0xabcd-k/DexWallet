import { Link, useLocation } from 'react-router';

const detailPaths = new Map([
  ['withdrawal', '/withdrawals'],
  ['withdrawal_fee', '/withdrawals'],
  ['reward_transfer', '/reward-transfers'],
  ['transfer', '/transfers'],
  ['point_draw', '/draws'],
  ['reward', '/reward-grants'],
]);

export function BusinessReference({ type, idx }: { type: string; idx: string }) {
  const location = useLocation();
  const path = detailPaths.get(type);
  return path
    ? <Link to={`${path}/${encodeURIComponent(idx)}`} state={{ from: location.pathname + location.search }}>{idx}</Link>
    : <>{idx}</>;
}
