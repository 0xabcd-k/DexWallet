import { useEffect, useState } from 'react';
import { Link, useLocation } from 'react-router';
import { Button } from 'antd-mobile';
import { formatAmount, useTranslation } from '@dexwallet/i18n';
import type { AccountBalance } from '@dexwallet/api-contract/platform';
import { AccountKind, getBalances } from '../../api/balances';
import { Failure, useAuth } from '../../auth/context';
import { RewardWithdrawalButton } from '../reward-transfers/entry';
import pointsIcon from '../tasks/icons/reward-balance.svg';
import './style.less';

interface BalanceProps {
  section: 'wallet' | 'rewards';
  onRefreshUsd?: () => void;
  overview?: { masked: boolean; toggle: () => void };
}

export default function Balances(props: BalanceProps) {
  const { section } = props;
  const auth = useAuth(); const { t } = useTranslation();
  if (!auth.session.credential) return <div className="balance-sign-in"><p>{t('signInBalances')}</p>
    <Link to={`/login?returnTo=${encodeURIComponent(`/${section}`)}`}>{t('signIn')}</Link></div>;
  if (auth.loading) return <p role="status">{t('common:loading')}</p>;
  if (auth.error) return <><Failure error={auth.error} /><Button onClick={auth.refresh}>{t('common:retry')}</Button></>;
  return <AccountBalances key={`${auth.session.generation}:${section}`} {...props} />;
}

function AccountBalances({ section, overview, onRefreshUsd }: BalanceProps) {
  const location = useLocation();
  const source = { from: location.pathname + location.search };
  const { t } = useTranslation();
  const [revision, setRevision] = useState(0);
  const [state, setState] = useState<{ accounts?: AccountBalance[]; error?: unknown }>({});
  useEffect(() => {
    const controller = new AbortController(); let active = true;
    setState({});
    void getBalances(controller.signal).then(accounts => {
      if (active) setState({ accounts });
    }, error => {
      if (active) setState({ error });
    });
    return () => { active = false; controller.abort(); };
  }, [revision]);
  const refresh = () => setRevision(value => value + 1);
  const usd = state.accounts?.find(account => account.kind === AccountKind.usd);
  if (section === 'wallet' && !overview) {
    const amount = usd ? formatAmount(usd.balance, usd.unit)! : '—';
    return <div className="usd-available">
      <div>
        <span>{t('availableBalance')}</span>
        <strong style={{ fontSize: `clamp(16px, ${165 / amount.length}cqi, 36px)` }}>{amount}</strong>
      </div>
      {usd && <button type="button" onClick={onRefreshUsd ?? refresh} aria-label={t('refreshBalances')}>
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M20 9a8.5 8.5 0 1 0 .1 6M20 4v5h-5"/></svg>
      </button>}
      {state.error ? <><Failure error={state.error}/><Button onClick={refresh}>{t('common:retry')}</Button></> :
        !usd && <span role="status">{t('common:loading')}</span>}
    </div>;
  }
  if (state.error) return <>
    <Failure error={state.error} />
    <div className={section === 'rewards' ? 'rewards-links' : undefined}>
      <Button onClick={refresh}>{t('common:retry')}</Button>
      {section === 'rewards' && <Link to="/draws">{t('drawTitle')}</Link>}
    </div>
  </>;
  if (!state.accounts) return <p role="status">{t('common:loading')}</p>;
  if (overview && usd) {
    const amount = overview.masked ? '••••••' : formatAmount(usd.balance, usd.unit)!;
    return <section className="wallet-available" aria-label={t('usdBalance')}>
      <Link to="/balance?kind=usd_balance" aria-label={t('usdBalance')} aria-describedby="available-usd">
        <span>{t('overviewAvailable')} ›</span>
        <strong id="available-usd" style={{ fontSize: `clamp(16px, ${165 / amount.length}cqi, 36px)` }}>{amount}</strong>
      </Link>
      <button type="button" onClick={overview.toggle} aria-label={t(overview.masked ? 'showAmounts' : 'hideAmounts')}>
        <svg viewBox="0 0 24 24" aria-hidden="true">
          <path d="M2 12s3-7 10-7 10 7 10 7-3 7-10 7S2 12 2 12Z"/><circle cx="12" cy="12" r="3"/>
          {overview.masked && <path d="m3 3 18 18"/>}
        </svg>
      </button>
    </section>;
  }
  const reward = state.accounts.find(account => account.kind === AccountKind.reward)!;
  const points = state.accounts.find(account => account.kind === AccountKind.points)!;
  const cash = formatAmount(reward.balance, reward.unit)!.split(' ')[0]!;
  const count = formatAmount(points.balance, points.unit)!.split(' ')[0]!;
  return <>
    <section className="reward-panel reward-cash-card" aria-label={t('rewardCash')}>
      <div>
        <h2>{t('rewardCash')} · {reward.unit}</h2>
        <strong style={{ fontSize: `clamp(16px, ${165 / cash.length}cqi, 32px)` }}>
          {cash}<span className="reward-unit"> {reward.unit}</span>
        </strong>
      </div>
      <RewardWithdrawalButton />
    </section>
    <section className="reward-points" aria-label={t('taskPoints')}>
      <Link to={`/records?kind=${AccountKind.points}`} state={source} aria-label={t('viewAccountEntries')} aria-describedby="reward-count">
        <img src={pointsIcon} alt="" width="20" height="20" />
        <strong id="reward-count">{count}<span className="reward-unit"> {t('pointsUnit')}</span></strong>
      </Link>
      <Link to="/draws" aria-label={t('drawTitle')}>{t('rewardDraw')}</Link>
    </section>
  </>;
}
