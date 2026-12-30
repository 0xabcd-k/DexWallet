import { lazy, Suspense, useReducer, useState } from 'react';
import { Link, useLocation, useNavigate } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import { showAppGuide } from './app-download';
import Balances from '../balances';
import { ActiveReservations } from '../holds/reservations';
import Records from '../records';
import { PendingDeposits } from '../records/pending-deposits';
import { RequireAuth, useAuth } from '../../auth/context';
import { WithdrawalHistory } from '../withdrawals/history';
import './balance.less';

const NativeWithdrawal = import.meta.env.NATIVE_APP ? lazy(() => import('../withdrawals/app')) : undefined;
const NativeDeposits = import.meta.env.NATIVE_APP ? lazy(() => import('../chain-transfer/deposit')) : undefined;

export function WithdrawalPage() {
  const { t } = useTranslation();
  const { session } = useAuth();
  const navigate = useNavigate();
  return <RequireAuth><section className="withdrawal-page" aria-label={t('wdTitle')}>
    <Suspense fallback={<p role="status">{t('common:loading')}</p>}>
      {NativeWithdrawal && session.credential && <NativeWithdrawal key={session.generation} userIdx={session.credential.idx} onExit={() => navigate('/balance', { replace: true })}/>}
    </Suspense>
  </section></RequireAuth>;
}

export default function BalanceDetail() {
  const { session } = useAuth();
  return <DollarAccount key={session.generation} userIdx={session.credential!.idx} />;
}

function DollarAccount({ userIdx }: { userIdx: string }) {
  const { t } = useTranslation();
  const { launch } = useAuth();
  const location = useLocation();
  const source = { from: location.pathname + location.search };
  const [balanceRevision, refreshBalance] = useReducer((value: number) => value + 1, 0);
  const [statementRevision, refreshStatement] = useReducer((value: number) => value + 1, 0);
  const [depositOpen, setDepositOpen] = useState(false);
  const withdraw = <>
    <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 16V3m-5 5 5-5 5 5M4 14v5a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-5"/></svg>
    {t('usdWithdraw')}
  </>;
  return <div className="usd-detail">
    <section aria-label={t('usdBalance')}>
      <Balances key={balanceRevision} section="wallet" onRefreshUsd={refreshBalance} />
      <div className="usd-actions">
        <button type="button" onClick={() => NativeDeposits ? setDepositOpen(true) : void showAppGuide(t, 'topUp')}>
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 3v13m-5-5 5 5 5-5M4 14v5a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-5"/></svg>
          {t('usdTopUp')}
        </button>
        {NativeWithdrawal
          ? <Link to="/balance/withdraw" state={source}>{withdraw}</Link>
          : <button type="button" onClick={() => void showAppGuide(t, 'withdraw')}>{withdraw}</button>}
        <Link to="/receive" state={source}>
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h2v2h-2zM21 14v3m-7 4h3m3-1h1v1h-1z"/></svg>
          {t('receive')}
        </Link>
      </div>
      <ActiveReservations key={`holds-${balanceRevision}`} />
    </section>
    <Records key={statementRevision} usdOnly/>
    <div className="usd-history">
      {NativeDeposits && <Suspense fallback={<p role="status">{t('common:loading')}</p>}>
        <NativeDeposits userIdx={userIdx} open={depositOpen} onClose={() => { setDepositOpen(false); refreshBalance(); refreshStatement(); }}/>
      </Suspense>}
      {launch.mode === 'telegram' && <PendingDeposits onRefresh={() => { refreshBalance(); refreshStatement(); }}/>}
      <WithdrawalHistory/>
    </div>
  </div>;
}
