import { useEffect, useState } from 'react';
import { Link, Navigate, useLocation, useSearchParams } from 'react-router';
import { pageOrigin } from '../../app/navigation';
import { Button } from 'antd-mobile';
import { formatAmount, useTranslation } from '@dexwallet/i18n';
import type { BusinessRecord, BusinessRecordsData } from '@dexwallet/api-contract/platform';
import { businessRecords, businessStatuses, type RecordScope } from '../../api/business-records';
import { Failure, useAuth } from '../../auth/context';
import { appDownloadPath } from '../transfers/app-download';
import outgoing from './icons/send.svg';
import { businessIdPattern } from './filters';
import { BusinessReference } from './business-reference';
import { DepositAsset } from './deposit-credit-receipt';
import { PendingPayment } from './pending-transfer';
import { paymentHistory } from '../payment/result';
import { useRecordReturn } from './visit';

const titles: Record<BusinessRecord['businessType'], string> = {
  transfer: 'entryTransfer', reward_transfer: 'rtTitle', reward: 'entryReward', point_draw: 'drawTitle',
  payment: 'entryPayment', combined_return: 'returnProgressTitle', withdrawal: 'entryWithdrawal', deposit: 'entryDeposit',
};

export function RecordNavigation({ view }: { view: 'entries' | RecordScope }) {
  const { launch } = useAuth();
  const { t } = useTranslation();
  const location = useLocation();
  const guide = !import.meta.env.NATIVE_APP && launch.mode === 'telegram';
  return <nav className="record-navigation" aria-label={t('historyViews')}>
    <Link to="/records" aria-current={view === 'entries' ? 'page' : undefined}>{t('historyEntries')}</Link>
    <Link to="/records?view=orders" aria-current={view === 'account' ? 'page' : undefined}>{t('historyOrders')}</Link>
    {(import.meta.env.NATIVE_APP || guide) && <Link to={guide ? appDownloadPath : '/records?view=chain'}
      state={view === 'chain' ? location.state : pageOrigin(location)} aria-current={view === 'chain' ? 'page' : undefined}>
      {t(guide ? 'historyApp' : 'historyChain')}
    </Link>}
  </nav>;
}

export function BusinessHistory({ scope }: { scope: RecordScope }) {
  const { launch } = useAuth();
  const { t } = useTranslation();
  const [search, setSearch] = useSearchParams();
  const location = useLocation();
  const [revision, refresh] = useState(0);
  if (scope === 'chain' && !import.meta.env.NATIVE_APP) {
    return <Navigate replace to={launch.mode === 'telegram' ? appDownloadPath : '/records'} state={{ from: '/records' }}/>;
  }
  if (scope === 'payments') return <div className="account-records payment-history">
    <div className="records-controls">
      <Link to="/records?view=orders">{t('historyOrders')}</Link>
      <button type="button" onClick={() => refresh(n => n + 1)}>{t('refreshRecords')}</button>
    </div>
    <PendingPayment details onConfirmed={() => refresh(n => n + 1)}/>
    <Orders key={revision} scope="payments" status="" businessIdx=""/>
  </div>;
  const businessIdx = search.get('businessIdx') ?? '';
  const status = businessStatuses.find(s => s === search.get('status')) ?? '';
  function change(nextStatus: string, nextIdx: string) {
    const next = new URLSearchParams({ view: scope === 'chain' ? 'chain' : 'orders' });
    if (nextStatus) next.set('status', nextStatus);
    if (nextIdx) next.set('businessIdx', nextIdx);
    setSearch(next, { replace: true, state: location.state });
  }
  return <div className="account-records">
    <RecordNavigation view={scope}/>
    <Link to={paymentHistory} state={pageOrigin(location)}>{t('resultOpen')}</Link>
    <p className="records-note">{t(scope === 'chain' ? 'historyChainScope' : 'historyOrderScope')}</p>
    <div className="history-status" role="group" aria-label={t('historyStatus')}>
      {['', ...businessStatuses].map(value => <button key={value} type="button" aria-pressed={value === status}
        onClick={() => change(value, businessIdx)}>{t(value ? 'history_' + value : 'recordsAll')}</button>)}
    </div>
    <ReferenceSearch key={businessIdx} value={businessIdx} submit={value => change(status, value)}/>
    <div className="records-controls">
      <button type="button" onClick={() => refresh(n => n + 1)}>{t('refreshRecords')}</button>
      {(businessIdx || status) && <button type="button" onClick={() => change('', '')}>{t('recordsClear')}</button>}
    </div>
    <Orders key={JSON.stringify([businessIdx, status, revision])} scope={scope} status={status} businessIdx={businessIdx}/>
  </div>;
}

function ReferenceSearch({ value, submit }: { value: string; submit: (value: string) => void }) {
  const { t } = useTranslation();
  const [draft, setDraft] = useState(value);
  const input = draft.trim();
  const invalid = !!input && !businessIdPattern.test(input);
  return <form className="history-search" onSubmit={e => { e.preventDefault(); if (!invalid) submit(input); }}>
    <input aria-label={t('entryBusinessId')} value={draft} placeholder={t('recordsExact')} autoComplete="off"
      onChange={e => setDraft(e.target.value)} />
    <button type="submit" disabled={invalid}>{t('historyFind')}</button>
    {invalid && <p role="alert">{t('recordsBadId')}</p>}
  </form>;
}

function Orders({ scope, status, businessIdx }: { scope: RecordScope; status: string; businessIdx: string }) {
  const { t, i18n } = useTranslation();
  const { restored, remember } = useRecordReturn();
  const saved = restored && 'items' in restored ? restored : undefined;
  const [page, setPage] = useState<BusinessRecordsData>(saved ?? { items: [], nextCursor: '' });
  const [request, load] = useState(saved ? undefined : { before: '' });
  const [error, setError] = useState<unknown>();
  const location = useLocation();

  useEffect(() => {
    if (!request) return;
    const controller = new AbortController();
    void businessRecords(scope, status, businessIdx, request.before, controller.signal).then(data => {
      if (controller.signal.aborted) return;
      setPage(previous => request.before ? { items: [...previous.items, ...data.items], nextCursor: data.nextCursor } : data);
      load(undefined);
    }, cause => {
      if (!controller.signal.aborted) setError(cause);
    });
    return () => controller.abort();
  }, [scope, status, businessIdx, request]);

  const locale = i18n.resolvedLanguage === 'zh-CN' ? 'zh-CN' : 'en';
  const clock = new Intl.DateTimeFormat(locale, { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
  const day = (row: BusinessRecord) => new Date(row.createdAt).toLocaleDateString(locale, { dateStyle: 'medium' });
  return <>
    {!request && !page.items.length && <p className="records-empty">{t(scope === 'payments' ? 'resultHistoryEmpty' : status || businessIdx ? 'historyNoMatch' : 'historyEmpty')}</p>}
    <ol className="records-list history-list" aria-label={t(scope === 'payments' ? 'paymentHistory' : scope === 'chain' ? 'historyChain' : 'historyOrders')}>
      {page.items.map((row, index) => {
        const kind = row.businessType;
        const title = kind === 'transfer' && row.status !== 'completed' ? titles.transfer : kind === 'transfer' ? (row.incoming ? 'historyReceived' : 'historySent') :
          row.forOther ? 'historyForOther' : titles[kind];
        const path = kind === 'deposit' ? `/chain-deposits/${row.assetId!.split(':')[0]}/${row.quoteIdx}/${row.businessIdx}` : '';
        const label = kind === 'transfer' && row.status !== 'completed' ? 'resultRequested' : kind === 'deposit' ? (row.status === 'completed' ? 'historyCredited' : 'historyTarget') :
          kind === 'withdrawal' || kind === 'reward_transfer' ? 'historyRequested' : kind === 'payment' || kind === 'combined_return' ? 'historyOrderAmount' : '';
        const state = kind === 'combined_return' ? (row.status === 'completed' ? 'returnAllDone' : 'returnTracking') :
          kind === 'payment' && row.status === 'completed' ? 'historyPaid' :
          kind === 'reward_transfer' && row.status === 'failed' ? 'rt_rejected' : 'history_' + row.status;
        const previous = page.items[index - 1];
        const heading = !previous || day(row) !== day(previous);
        const display = row.counterpartyNickname
          ? t(row.incoming ? 'statementFrom' : 'statementTo', { name: row.counterpartyNickname }) : row.taskTitle || t(title);
        return <li key={kind + ':' + row.businessIdx}>
          {heading && <time className="payment-day" dateTime={row.createdAt}>{day(row)}</time>}
          {scope === 'payments' ? <article className="statement-entry" data-status={row.status}>
            <span className="statement-icon"><img src={outgoing} alt=""/></span>
            <div className="statement-info">
              <strong><bdi>{display}</bdi></strong>
              <small><time dateTime={row.createdAt}>{clock.format(new Date(row.createdAt))}</time> · {t(state)}</small>
            </div>
            <div className="statement-value">
              {label && <span>{t(label)} </span>}
              {kind === 'transfer' && row.status === 'completed' && '−'}{formatAmount(row.amountUsd, 'USD')}
            </div>
            <div className="statement-meta">
              <BusinessReference type={kind} idx={row.businessIdx} token={row.merchantOrderToken} onFollow={to => remember(to, page)}/>
              {row.assetId && <span><DepositAsset assetId={row.assetId}/></span>}
            </div>
          </article> : <article>
          <div className="record-title"><strong><bdi>{display}</bdi></strong><span data-status={row.status}>{t(state)}</span></div>
          <p className="record-amount">{label && <span>{t(label)} </span>}
            {(row.amountUsd !== '0.00' || !row.points) && formatAmount(row.amountUsd, 'USD')}
            {row.points && <span> {kind === 'point_draw' && t('historyCost')} {formatAmount(row.points, t('pointsUnit'))}</span>}
          </p>
          <dl>
            {row.assetId && <><dt>{t('historyAsset')}</dt><dd><DepositAsset assetId={row.assetId}/></dd></>}
            <dt>{t('entryBusinessId')}</dt>
            <dd>{path ? <Link to={path} state={pageOrigin(location)}
              onClick={() => remember(path, page)}>{row.businessIdx}</Link> :
              <BusinessReference type={kind} idx={row.businessIdx} token={row.merchantOrderToken} onFollow={to => remember(to, page)}/>}</dd>
            <dt>{t('common:time')}</dt><dd><time dateTime={row.createdAt}>
              {new Date(row.createdAt).toLocaleTimeString(locale)}
            </time></dd>
          </dl>
        </article>}</li>;
      })}
    </ol>
    {error ? <><Failure error={error}/><Button onClick={() => { setError(undefined); load({ before: page.nextCursor }); }}>{t('common:retry')}</Button></> :
      request ? <p role="status">{t('common:loading')}</p> :
        page.nextCursor && <Button onClick={() => load({ before: page.nextCursor })}>{t('loadMoreRecords')}</Button>}
  </>;
}
