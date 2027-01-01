import { Fragment, useState } from 'react';
import { Link, Outlet, useLocation } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import { AccountKind } from '../../api/balances';
import { safeReturn } from '../../app/navigation';
import { Failure, useAuth } from '../../auth/context';
import Balances from '../balances';
import Tasks from '../tasks';
import { Avatar } from '../tasks/avatar';
import backIcon from '../tasks/icons/back.svg';
import { useRewardSummary } from '../tasks/use-reward-summary';
import './rewards.less';

const PRO_TARGET = 2000;

export function RewardsLayout() {
  const { t } = useTranslation();
  const { session, user } = useAuth();
  const { pathname, search, state } = useLocation();
  const overview = pathname === '/rewards';
  const from = pathname + search;
  return <main className="rewards-page">
    <header className="rewards-header">
      <Link to={safeReturn(state, overview ? '/tasks' : '/wallet')} replace aria-label={t('back')}>
        <img src={backIcon} alt="" width="24" height="24" />
      </Link>
      <h1>{t(overview ? 'rewards' : 'tasks')}</h1>
      {overview && session.credential && <Link className="rewards-history" to="/reward-transfer-history" aria-label={t('rtHistory')}>
        {t('rewardHistoryShort')}
      </Link>}
      <Link className="rewards-shortcut" to={overview ? '/invitations' : '/rewards'} state={{ from }}
        aria-label={t(overview ? 'inviteResults' : 'rewards')}>
        {t(overview ? 'rewardInvites' : 'rewards')}<span aria-hidden="true">›</span>
      </Link>
      <Link className="rewards-account" to="/settings" state={{ from }} aria-label={t('common:settings')}>
        <Avatar key={user?.avatarUrl} name={user?.nickname || t('defaultNickname')} url={user?.avatarUrl} />
      </Link>
    </header>
    <Outlet />
  </main>;
}

function ProStatus() {
  const { t, i18n } = useTranslation();
  const [revision, setRevision] = useState(0);
  const { data, error } = useRewardSummary(revision);
  return <section className="reward-panel pro-status" aria-label={t('rewardPro')}>
    {data ? <>
      <div>
        <h2>{t(data.pro ? 'rewardProActive' : 'rewardProProgress')}</h2>
        <span>{data.pro ? t('rewardPermanent') :
          `${BigInt(data.proProgress).toLocaleString(i18n.resolvedLanguage)} / ${PRO_TARGET.toLocaleString(i18n.resolvedLanguage)}`}</span>
      </div>
      {data.pro ? <strong>{t('claimProBenefit')}</strong> : <>
        <progress aria-label={t('rewardProProgress')} value={Number(data.proProgress)} max={PRO_TARGET} />
        <p>{t('claimProRules')}</p>
      </>}
    </> : error !== undefined ? <>
      <Failure error={error} /><button onClick={() => setRevision(n => n + 1)}>{t('common:retry')}</button>
    </> : <p role="status">{t('common:loading')}</p>}
  </section>;
}

export default function Rewards() {
  const { t } = useTranslation();
  const { session } = useAuth();
  const [revision, setRevision] = useState(0);
  if (!session.credential) return <>
    <Balances section="rewards" />
    <nav className="rewards-links"><Link to="/tasks">{t('tasks')}</Link><Link to="/draws">{t('drawTitle')}</Link></nav>
  </>;
  return <>
    <Fragment key={`${session.generation}:${revision}`}>
      <Balances section="rewards" />
      <ProStatus />
      <Tasks embedded />
    </Fragment>
    <nav className="rewards-links">
      <Link to={`/records?kind=${AccountKind.reward}`} state={{ from: '/rewards' }}>{t('rtLedger')}</Link>
      <Link to="/task-completions" state={{ from: '/rewards' }}>{t('claimHistory')}</Link>
      <button onClick={() => setRevision(n => n + 1)}>{t('refreshBalances')}</button>
    </nav>
  </>;
}
