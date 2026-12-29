import { useEffect, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { Button, Table, Tag } from 'antd';
import { decodeData } from '@dexwallet/api-client';
import type { AdminReviewItem as Review, AdminReviewsData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { Paging } from './paging';
import { focusedQueuePath } from './queue-focus';
import { utcTime } from './order-list';
import { AuditLink } from './audit-filters';

const categories = {
  all: 'reviewsAll', reward: 'workKind_reward', withdrawal: 'workKind_withdrawal',
  refund: 'workGroup_refund', settlement: 'workGroup_settlement',
};
const settlementStates: Record<string, string> = {
  pending: 'rf_pending', approved: 'stApproved', requested: 'stRequested', rejected: 'rf_rejected',
  fee_review: 'stFeeReview', retry_ready: 'stRetryReady', paying: 'stPaying', failed: 'stFailed', settled: 'stSettled',
};
const feeDecisions: Record<string, string> = {
  merchant: 'reviewsFeeMerchant', platform: 'reviewsFeePlatform',
  ordinary_failure: 'boWdOrdinary', platform_fault: 'boWdPlatform',
};

function Status({ row, value }: { row: Review; value: string }) {
  const { t } = useTranslation();
  // The settlement audit retains the accepted quote even after a later repricing.
  const [state, quote] = value.split(' quote=');
  if (!state) return null;
  const key = feeDecisions[state] ?? (row.kind === 'settlement' ? settlementStates[state] :
    row.kind === 'reward' ? 'rt_' + state :
    state === 'pending_review' ? 'rf_pending' : state === 'failure_review' ? 'boWdFailureReview' :
    state === 'executing' ? 'reviewsExecuting' : row.kind === 'withdrawal' ? 'boWd_' + state : 'rf_' + state);
  return <>{key ? t(key, { defaultValue: state }) : state}{quote && <div className="bo-order-sub">{quote}</div>}</>;
}

function ReviewDetails({ row }: { row: Review }) {
  const { t } = useTranslation();
  return <dl className="review-details">
    <div><dt>{t('workRecord')}</dt><dd>{row.idx}</dd></div>
    <div><dt>{t('reviewsSubmitted')}</dt><dd>{utcTime(row.submittedAt)}</dd></div>
    {row.assetId && <div><dt>{t('workAsset')}</dt><dd>{row.assetId}</dd></div>}
    {row.reference && <div className="review-wide"><dt>{t('workReference')}</dt><dd>{row.reference}</dd></div>}
    {row.recipient && <div><dt>{t('reviewsDestination')}</dt><dd>{row.recipient}</dd></div>}
    {row.reason && <div><dt>{t(row.userIdx ? 'reviewsRisk' : 'rfReason')}</dt><dd>{row.reason}</dd></div>}
    {row.before && <div><dt>{t('boBefore')}</dt><dd><Status row={row} value={row.before}/></dd></div>}
    {row.reviewReason && <div><dt>{t('moReviewReason')}</dt><dd>{row.reviewReason}</dd></div>}
    {row.traceId && <div><dt>{t('boTrace')}</dt><dd>{row.traceId} <AuditLink fields={{ traceId: row.traceId }} label="auTrace"/></dd></div>}
    {!row.action && row.state === 'fee_review' && <div><dt>{t('workView')}</dt><dd>{t('reviewsFeeHelp')}</dd></div>}
  </dl>;
}

export function Reviews() {
  const { t } = useTranslation();
  const { client, session } = useAuth();
  const [params, setParams] = useSearchParams();
  const history = params.get('view') === 'history';
  const view = history ? 'history' : 'pending';
  const scope = Object.keys(categories).find(k => k === params.get('scope')) ?? 'all';
  const n = Number(params.get('page'));
  const page = Number.isInteger(n) && n > 0 && n <= 1000000 ? n : 1;
  const query = '?' + new URLSearchParams({ view, scope, page: String(page) });
  const [revision, refresh] = useState(0);
  const [data, setData] = useState<AdminReviewsData>();
  const [error, setError] = useState<unknown>();
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    setData(undefined); setError(undefined);
    void client.request('/reviews' + query, decodeData<AdminReviewsData>, { signal }).then(
      d => { if (!signal.aborted) setData(d); },
      e => { if (!signal.aborted) setError(e); },
    );
    return () => controller.abort();
  }, [client, session.generation, query, revision]);

  function change(next: string, category: string, p = 1) {
    if (view === next && category === scope && p === page) return;
    setData(undefined);
    setParams({ view: next, scope: category, page: String(p) });
  }

  return <section className="merchant-dashboard workbench">
    <header className="md-bar">
      <h1>{t('reviewsTitle')}</h1>
      <Button disabled={!data && error === undefined} onClick={() => refresh(n => n + 1)}>{t('opRefresh')}</Button>
    </header>
    <section className="md-orders">
      <div className="md-bar">
        <div className="md-tabs">
          <button aria-pressed={!history} onClick={() => change('pending', scope)}>{t('reviewsPending')}</button>
          <button aria-pressed={history} onClick={() => change('history', scope)}>{t('reviewsHistory')}</button>
        </div>
        <label>{t('reviewsScope')} <select value={scope} onChange={e => change(view, e.target.value)}>
          {Object.entries(categories).map(([value, label]) => <option key={value} value={value}>{t(label)}</option>)}
        </select></label>
      </div>
      <p>{t(history ? 'reviewsHistoryHelp' : 'reviewsPendingHelp')}</p>
      {error !== undefined ? <Failure error={error}/> : !data ? <p role="status">{t('common:loading')}</p> : <>
        <Table<Review> dataSource={data.items.map((row, key) => ({ ...row, key }))} pagination={false} scroll={{ x: 850 }}
          locale={{ emptyText: t(page > 1 ? 'workPastEnd' : history ? 'reviewsNoHistory' : 'reviewsNoPending') }}
          expandable={{ expandedRowRender: row => <ReviewDetails row={row}/>, columnWidth: 84,
            expandIcon: ({ record, expanded, onExpand }) => <Button type="link" aria-expanded={expanded}
              onClick={e => onExpand(record, e)}>{t(expanded ? 'workLess' : 'workDetails')}</Button> }}
          columns={[
            { title: t('workTarget'), render: (_, r) => <>
              <strong>{t('workKind_' + r.kind)}</strong>
              <div>{r.orderNo || r.idx}</div>
              <div className="bo-order-sub">{t(r.userIdx ? 'boRewardUser' : 'moMerchantId')} {r.userIdx || r.merchantIdx}</div>
            </> },
            { title: t('reviewsAmount'), align: 'right', render: (_, r) => <>
              <strong>{r.amountUsd} USD</strong>
              {r.heldUsd && <div className="bo-order-sub">{t('reviewsHeld')} · {r.heldUsd} USD</div>}
            </> },
            { title: t(history ? 'reviewsResolved' : 'reviewsSubmitted'), render: (_, r) => <>
              {utcTime(r.reviewedAt ?? r.submittedAt)}
              {r.reviewerIdx && <div className="bo-order-sub">{t('boRewardReviewer')} {r.reviewerIdx}</div>}
              {r.operatorName && <div className="bo-order-sub">{r.action === 'fee_decision' ?
                t('reviewsOperator') + ' ' + r.operatorName : t('boRealm_super')}</div>}
            </> },
            { title: t('reviewsCurrent'), render: (_, r) => <Tag color={history ? 'default' : 'orange'}>
              <Status row={r} value={r.state}/></Tag> },
            { title: t(history ? 'reviewsDecision' : 'workView'), render: (_, r) => history ? <>
              <strong>{t('boAction_' + r.action)}</strong>
              {r.after && <div><Status row={r} value={r.after}/></div>}
            </> : <Link to={focusedQueuePath(r.kind, r.idx)} state={{ reviewQuery: query }}>
              {t(r.state === 'fee_review' || r.state === 'awaiting_funds' ? 'workOpen' : 'reviewsReview')}
            </Link> },
          ]}/>
        <Paging busy={false} count={data.items.length} page={page} hasMore={data.hasMore}
          onPage={p => change(view, scope, p)}/>
      </>}
    </section>
  </section>;
}
