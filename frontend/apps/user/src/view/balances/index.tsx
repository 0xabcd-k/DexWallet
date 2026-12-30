import { useEffect, useState } from 'react';
import { Link, useLocation } from 'react-router';
import { Button } from 'antd-mobile';
import { formatAmount, useTranslation } from '@dexwallet/i18n';
import type { AccountBalance } from '@dexwallet/api-contract/platform';
import { AccountKind, getBalances } from '../../api/balances';
import { Failure, useAuth } from '../../auth/context';
import { RewardWithdrawalButton } from '../reward-transfers/entry';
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
  if (state.error) return <><Failure error={state.error} /><Button onClick={refresh}>{t('common:retry')}</Button></>;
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
  const kinds: string[] = [AccountKind.reward, AccountKind.points];
  const names: Record<string, string> = { [AccountKind.reward]: 'rewardCash', [AccountKind.points]: 'taskPoints' };
  return <div className="balance-summary">
    {state.accounts.filter(account => kinds.includes(account.kind)).map(account => {
      const unit = account.kind === AccountKind.points ? t('pointsUnit') : account.unit;
      return <section className={account.kind === AccountKind.reward ? 'balance-card reward-cash-card' : 'balance-card'} key={account.kind} aria-labelledby={`balance-${account.kind}`}>
        <h2 id={`balance-${account.kind}`}>{t(names[account.kind]!)}</h2>
        <p className="balance-value">{formatAmount(account.balance, unit)}</p>
        {account.kind === AccountKind.reward ? <RewardWithdrawalButton /> :
          <Link to={`/records?kind=${encodeURIComponent(account.kind)}`} state={source}>{t('viewAccountEntries')}</Link>}
      </section>;
    })}
    <Button className="balance-refresh" size="small" onClick={refresh}>{t('refreshBalances')}</Button>
    <Link className="reward-ledger" to="/records?kind=reward_usd" state={source}>{t('rtLedger')}</Link>
  </div>;
}
