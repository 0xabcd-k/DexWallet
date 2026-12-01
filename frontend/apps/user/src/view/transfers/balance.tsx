import { lazy, Suspense, useReducer } from 'react';
import { Button, Dialog } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import { Link } from 'react-router';
import { appDownloadPath } from './app-download';
import Balances from '../balances';
import Records from '../records';
import { PendingDeposits } from '../records/pending-deposits';
import { useAuth } from '../../auth/context';

import { WithdrawalHistory } from '../withdrawals/history';

const NativeWithdrawal = import.meta.env.NATIVE_APP ? lazy(() => import('../withdrawals/app')) : undefined;
const NativeDeposit = import.meta.env.NATIVE_APP ? lazy(() => import('../chain-transfer/deposit')) : undefined;

export default function BalanceDetail() {
  const { t } = useTranslation(), { launch, session } = useAuth();
  const [revision, refresh] = useReducer((value: number) => value + 1, 0);
  const userIdx = session.credential!.idx;
  return <section className="transfer-page">
    <h1>{t('usdBalance')}</h1>
    {NativeDeposit && NativeWithdrawal ? <>
      <Suspense fallback={<p role="status">{t('common:loading')}</p>}><NativeDeposit key={userIdx} userIdx={userIdx}/></Suspense>
      <Suspense fallback={<p role="status">{t('common:loading')}</p>}><NativeWithdrawal key={userIdx} userIdx={userIdx} onChanged={refresh}/></Suspense>
    </> : <>
      {launch.mode === 'telegram' ? <nav className="balance-actions">
        <Link to="/receive" state={{ from: '/balance' }}>{t('receiveBalance')}</Link>
        <Link to={appDownloadPath} state={{ from: '/balance' }}>{t('deposit')}</Link>
        <Link to={appDownloadPath} state={{ from: '/balance' }}>{t('wdTitle')}</Link>
      </nav> : <>
        <Button block onClick={() => { void Dialog.alert({ title: t('deposit'), content: t('chainPending'), confirmText: t('confirm') }); }}>{t('deposit')}</Button>
        <Button block onClick={() => { void Dialog.alert({ title: t('wdTitle'), content: t('chainRequiresApp'), confirmText: t('confirm') }); }}>{t('wdTitle')}</Button>
      </>}
      <WithdrawalHistory key={userIdx}/>
    </>}
    <Balances key={'balances-' + revision} section="wallet"/>
    {!import.meta.env.NATIVE_APP && launch.mode === 'telegram' && <PendingDeposits key={session.generation} onRefresh={refresh}/>}
    <h2>{t('accountEntries')}</h2><Records key={'records-' + revision} usdOnly/>
  </section>;
}
