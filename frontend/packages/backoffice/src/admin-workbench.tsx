import { useEffect, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { Button, Table, Tag } from 'antd';
import { decodeData } from '@dexwallet/api-client';
import type { AdminWorkbenchData, AdminWorkbenchItem as Item } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { ReconciliationNotice } from './reconciliation';
import { ChannelHealth } from './channel-health';
import { paymentReviewPath } from './queue-focus';
import { utcTime } from './order-list';
import { BACKOFFICE_PAGE_SIZE, Paging } from './paging';

const groups = ['review', 'payment', 'refund', 'settlement', 'delivery'] as const;
const queues: Record<Item['kind'], string | null> = {
  application: '/merchant-applications', address: '/settlement-addresses', reward: '/reward-transfers',
  withdrawal: '/withdrawals', settlement: '/settlements', balance_refund: '/balance-refunds',
  sol_refund: '/sol-refunds', base_refund: '/base-refunds', ton_refund: '/ton-refunds',
  payment: null, receipt: null, delivery: null,
};
const settlementLabels: Record<string, string> = {
  pending: 'rf_pending', approved: 'stApproved', requested: 'stRequested', paying: 'stPaying',
  fee_review: 'stFeeReview', retry_ready: 'stRetryReady',
};

function destination(row: Item) {
  if (row.kind === 'delivery') return '/delivery-review?' + new URLSearchParams({ eventIdx: row.idx }).toString();
  if (row.kind === 'payment') return paymentReviewPath(row.idx, row.quoteIdx);
  if (row.kind === 'receipt') return paymentReviewPath(row.idx, undefined, row.eventIdx);
  const path = queues[row.kind];
  if (!path) return null;
  const params = new URLSearchParams({ focusIdx: row.idx });
  if (row.version) params.set('version', String(row.version));
  return path + '?' + params.toString();
}

function Stage({ row }: { row: Item }) {
  const { t } = useTranslation();
  const { kind, state } = row;
  const caption = kind === 'delivery' ? t('wh_' + (row.reason || 'unknown')) :
    kind === 'payment' ? t(state === 'overdue' ? 'workOverdue' : 'md_processing') :
    kind === 'receipt' ? t('workReceiptState', { context: state }) :
    kind === 'settlement' ? t(settlementLabels[state] ?? 'stQueue') :
    state === 'failure_review' ? t('boWdFailureReview') :
    state === 'pending_review' ? t('rf_pending') : t('rf_' + state);
  const attention = kind === 'delivery' || kind === 'receipt' || ['overdue', 'fee_review', 'failure_review', 'exhausted', 'awaiting_funds'].includes(state);
  return <Tag color={attention ? 'orange' : 'cyan'}>{caption}</Tag>;
}

function Evidence({ row }: { row: Item }) {
  const { t } = useTranslation();
  return <div className="work-evidence">
    <div>{t('workRecord')} · <code>{row.idx}</code></div>
    {row.orderNo && <div>{t('orNo')} · {row.orderNo}</div>}
    {row.assetId && <div>{t('workAsset')} · {row.assetId}</div>}
    {row.reference && <div>{t('workReference')} · <code>{row.reference}</code></div>}
    {row.kind === 'delivery' ? <>
      <div>{t(row.version === 1 ? 'omPaymentNotice' : 'omRefundNotice')} · {t('opRevision')} {row.version}
        {' · '}{t('workAttempts', { total: row.attempts ?? 0 })}{row.httpStatus ? ' · HTTP ' + row.httpStatus : ''}</div>
      <p>{t('workDeliveryHelp')}</p>
    </> : row.reason && <div>{t('workReason')} · {row.reason}</div>}
    {row.kind === 'payment' && <p>{t('workPaymentHelp')}</p>}
    {row.kind === 'receipt' && <p>{t('workReceiptHelp')}</p>}
    {row.kind.endsWith('_refund') && <p>{t('workRefundHelp')}</p>}
  </div>;
}

function Waiting({ now, since }: { now: number; since: number | undefined }) {
  const { t } = useTranslation();
  if (!since) return <span>{t('workNoTime')}</span>;
  const minutes = Math.max(0, Math.floor((now - since) / 60000));
  const age = minutes < 1 ? t('workJustNow') : minutes < 60 ? t('workMinutes', { minutes }) :
    t('workHours', { hours: Math.floor(minutes / 60), minutes: minutes % 60 });
  return <><strong>{age}</strong><div className="bo-order-sub">{utcTime(since)}</div></>;
}

export function AdminWorkbench() {
  const { t } = useTranslation(), { client, session } = useAuth();
  const [params, setParams] = useSearchParams();
  const scope = groups.find(g => g === params.get('scope')) ?? 'all';
  const sort = params.get('sort') === 'newest' ? 'newest' : 'oldest';
  const n = Number(params.get('page'));
  const page = Number.isInteger(n) && n > 0 && n <= 1000000 ? n : 1;
  const search = new URLSearchParams({ scope, sort, page: String(page) }).toString();
  const [revision, setRevision] = useState(0);
  const [data, setData] = useState<AdminWorkbenchData>(), [error, setError] = useState<unknown>();
  useEffect(() => {
    const c = new AbortController();
    setData(undefined); setError(undefined);
    void client.request('/workbench?' + search, decodeData<AdminWorkbenchData>, { signal: c.signal }).then(
      d => { if (!c.signal.aborted) setData(d); }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, session.generation, revision, search]);
  const total = data ? groups.reduce((sum, g) => sum + data[g], 0) : 0;
  function change(group: typeof scope, order: typeof sort = sort, next = 1) {
    if (group === scope && order === sort && page === next) return;
    setData(undefined);
    setParams({ scope: group, sort: order, page: String(next) });
  }
  return <section className="merchant-dashboard workbench">
    <header className="md-bar">
      <div><h1>{t('workTitle')}</h1>
        {data && <div className="md-meta">{t('mdUpdated', { time: utcTime(data.asOf) })}</div>}
      </div>
      <Button disabled={!data && error === undefined} onClick={() => setRevision(r => r + 1)}>{t('opRefresh')}</Button>
    </header>
    <ChannelHealth revision={revision} workQuery={'?' + search}/>
    <ReconciliationNotice revision={revision} workQuery={'?' + search}/>
    {error !== undefined ? <Failure error={error}/> : !data ? <p role="status">{t('common:loading')}</p> : <>
      <div className="work-groups">
        {groups.map(g => <button key={g} aria-pressed={scope === g} onClick={() => change(g)}>
          <span>{t('workGroup_' + g)}</span><strong>{data[g]}</strong>
        </button>)}
      </div>
      <section className="md-orders">
        <div className="md-bar">
          <div className="md-tabs">
            <button aria-pressed={scope === 'all'} onClick={() => change('all')}>{t('workAll')} · {total}</button>
            {scope !== 'all' && <strong>{t('workGroup_' + scope)}</strong>}
          </div>
          <label>{t('workAge')} <select value={sort} onChange={e => change(scope, e.target.value === 'newest' ? 'newest' : 'oldest')}>
            <option value="oldest">{t('workOldest')}</option><option value="newest">{t('workNewest')}</option>
          </select></label>
        </div>
        <p>{t('workHelp')}</p>
        <Table<Item> rowKey={r => JSON.stringify([r.kind, r.idx, r.version, r.reference])} dataSource={data.items}
          pagination={false} scroll={{ x: 850 }} locale={{ emptyText: t(page > 1 ? 'workPastEnd' : 'workEmpty') }}
          expandable={{ columnWidth: 92, expandedRowRender: row => <Evidence row={row}/>,
            expandIcon: ({ record, expanded, onExpand }) => <Button type="link" aria-expanded={expanded}
              onClick={e => onExpand(record, e)}>{t(expanded ? 'workLess' : 'workDetails')}</Button> }}
          columns={[
            { title: t('workKind'), render: (_, r) => <><div>{t('workKind_' + r.kind)}</div><Stage row={r}/>
              {r.reviewDueAt && <div className="bo-order-sub">
                <Tag color={r.reviewDueAt <= data.asOf ? 'orange' : 'green'}>
                  {t(!r.reviewOwner ? 'prUnassigned' : r.reviewDueAt <= data.asOf ? 'prDue' : 'prScheduled')}
                </Tag>
                {r.reviewOwner && <div>{r.reviewOwner}</div>}
                {utcTime(r.reviewDueAt)}
              </div>}</> },
            { title: t('workTarget'), render: (_, r) => <>
              <strong>{r.orderNo || r.idx}</strong>{r.version && r.kind !== 'delivery' ? ' · ' + t('opRevision') + ' ' + r.version : ''}
              {r.merchantIdx && r.idx !== r.merchantIdx && <div className="bo-order-sub">{t('moMerchantId')} {r.merchantIdx}</div>}
              {r.userIdx && <div className="bo-order-sub">{t('boRewardUser')} {r.userIdx}</div>}
            </> },
            { title: t('workAmount'), render: (_, r) => r.amountUsd ? r.amountUsd + ' USD' :
              r.quantity ? <>{r.quantity}<div className="bo-order-sub">{r.assetId}</div></> : '—' },
            { title: t('workAge'), render: (_, r) => <Waiting now={data.asOf} since={r.sinceAt}/> },
            { title: t('workView'), render: (_, r) => {
              const link = destination(r);
              return link ? <Link to={link} state={{ workQuery: '?' + search }}>{t(r.kind === 'delivery' ? 'drOpen' : r.kind === 'payment' || r.kind === 'receipt' ? 'prOpen' : 'workOpen')}</Link> :
                <span className="bo-order-sub">{t('workReadOnly')}</span>;
            } },
          ]}/>
        <Paging busy={false} count={data.items.length} page={page}
          hasMore={page * BACKOFFICE_PAGE_SIZE < (scope === 'all' ? total : data[scope])}
          onPage={next => change(scope, sort, next)}/>
      </section>
    </>}
  </section>;
}
