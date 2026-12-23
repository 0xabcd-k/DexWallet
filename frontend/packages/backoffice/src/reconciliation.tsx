import { useEffect, useState } from 'react';
import { Link, useLocation, useSearchParams } from 'react-router';
import { Button, Table } from 'antd';
import { decodeData } from '@dexwallet/api-client';
import type { AdminReconciliationData as Report, AdminReconciliationItem as Issue,
  AdminReconciliationEvidenceData as Evidence } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { useAuth, Failure } from './auth';
import { utcTime } from './order-list';
import { BACKOFFICE_PAGE_SIZE, Paging } from './paging';
import { QueueBack } from './queue-focus';

const scopes = ['user', 'merchant', 'document', 'voucher'] as const;
const count = (report: Report) => scopes.reduce((total, scope) => total + report[scope], 0);

function useReconciliation<T extends Report | Evidence>(path: string, revision: number) {
  const { client, session } = useAuth();
  const [data, setData] = useState<T>();
  const [error, setError] = useState<unknown>();
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    setError(undefined);
    setData(undefined);
    void client.request(path, decodeData<T>, { signal }).then(
      value => { if (!signal.aborted) setData(value); },
      reason => { if (!signal.aborted) setError(reason); },
    );
    return () => controller.abort();
  }, [client, session.generation, path, revision]);
  return { data, error };
}

// Keep the full-history read independent of inbox filters and listener polling.
export function ReconciliationNotice({ revision, workQuery }: { revision: number; workQuery: string }) {
  const { t } = useTranslation();
  const { data, error } = useReconciliation<Report>('/reconciliation', revision);
  return <section className="rc-notice" aria-label={t('rcTitle')}>
    <div className="md-bar">
      <h2>{t('rcTitle')}</h2>
      {data && <span className="md-meta">{t('mdUpdated', { time: utcTime(data.asOf) })}</span>}
      <Link state={{ workQuery }} to="/reconciliation">{t('rcOpen')}</Link>
    </div>
    {error !== undefined ? <div role="alert">{t('rcFailed')}</div> : !data ? <span>{t('common:loading')}</span> :
      count(data) > 0 ? <strong role="alert">{t('rcCount', { total: count(data) })}</strong> : <span>{t('rcClear')}</span>}
  </section>;
}

function EvidenceList({ issue }: { issue: Issue }) {
  const { t } = useTranslation();
  const [page, setPage] = useState(1);
  const [revision, update] = useState(0);
  const query = new URLSearchParams({ kind: issue.kind, idx: issue.idx, page: String(page) });
  const { data, error } = useReconciliation<Evidence>('/reconciliation/evidence?' + query, revision);
  return <section className="rc-evidence" aria-label={t('rcEvidence')}>
    <div className="md-bar">
      <strong>{t('rcEvidence')}</strong>
      <Button disabled={!data && error === undefined} onClick={() => update(v => v + 1)}>{t('rcReload')}</Button>
    </div>
    <p>{t('rcEvidenceHelp')}</p>
    {error !== undefined ? <Failure error={error}/> : !data ? <p role="status">{t('common:loading')}</p> : <>
      {!data.items.length && <p>{t(page === 1 ? 'rcMissing' : 'workPastEnd')}</p>}
      {data.items.map((r, i) => <article key={i}>
        <div>{utcTime(r.at)}<small>{r.businessType} · {r.action}</small></div>
        <div>
          {r.orderNo && <strong>{r.orderNo}</strong>}
          {r.businessIdx && <div>{t('rcSource')} · <code>{r.businessIdx}</code></div>}
          {r.voucherIdx && <div>{t('rcVoucher')} · <code>{r.voucherIdx}</code></div>}
        </div>
        <div>{r.account}{r.userIdx && <small>{t('rcUser')} · {r.userIdx}</small>}</div>
        <strong>{r.amountUsd} USD</strong>
      </article>)}
      {(page > 1 || data.hasMore) && <Paging busy={false} count={data.items.length} hasMore={data.hasMore} page={page} onPage={setPage}/>}
    </>}
  </section>;
}

const figures = ['availableUsd', 'heldUsd', 'rewardUsd', 'payableUsd', 'refundHeldUsd', 'settlementHeldUsd'] as const;
const keyOf = (row: Issue) => row.kind + '/' + row.idx;

function Target({ issue }: { issue: Issue }) {
  const { idx, kind } = issue;
  switch (kind) {
    case 'user_available': case 'user_held': case 'user_holds': case 'reward':
      return <Link to="/users" state={{ userIdx: idx }}>{idx}</Link>;
    case 'payable': case 'refund_held': case 'settlement_held':
      return <Link to="/merchants" state={{ merchantIdx: idx }}>{idx}</Link>;
    default: return <code>{idx}</code>;
  }
}

function basis(kind: Issue['kind']) {
  switch (kind) {
    case 'user_held': case 'user_available': case 'reward': case 'payable': return 'rcBasis_balance';
    case 'user_holds': case 'refund_held': case 'settlement_held': return 'rcBasis_holds';
    case 'voucher': return 'rcBasis_voucher';
    case 'unassigned': return 'rcBasis_unassigned';
    default: return 'rcBasis_document';
  }
}

export function Reconciliation() {
  const { t } = useTranslation();
  const [params, setParams] = useSearchParams();
  const { state } = useLocation();
  const [revision, update] = useState(0);
  const scope = scopes.find(s => params.get('scope') === s) ?? 'all';
  const n = Number(params.get('page'));
  const page = Number.isInteger(n) && n > 0 && n <= 1000000 ? n : 1;
  const query = new URLSearchParams({ scope, page: String(page) });
  const { data, error } = useReconciliation<Report>('/reconciliation?' + query, revision);
  function change(filter: string, next = 1) {
    setParams({ scope: filter, page: String(next) }, { state });
  }
  return <section className="merchant-dashboard reconciliation">
    <QueueBack workOnly/>
    <header className="md-bar">
      <div>
        <h1>{t('rcTitle')}</h1>
        {data && <div className="md-meta">{t('mdUpdated', { time: utcTime(data.asOf) })}</div>}
      </div>
      <Button disabled={!data && error === undefined} onClick={() => update(v => v + 1)}>{t('rcRun')}</Button>
    </header>
    {error !== undefined ? <><p>{t('rcFailed')}</p><Failure error={error}/></> :
      !data ? <p role="status">{t('common:loading')}</p> : <>
      <section className="md-orders">
        <h2>{t('rcFigures')}</h2>
        <dl>{figures.map(field => <div key={field}>
          <dt>{t('rc_' + field)}</dt><dd>{data[field]}</dd>
        </div>)}</dl>
        <p>{t('rcFiguresHelp')}</p>
      </section>
      <section className="md-orders">
        <h2>{t('rcIssues')}</h2>
        <div className="md-tabs">
          {(['all', ...scopes] as const).map(key => <button key={key} aria-pressed={scope === key}
            onClick={() => change(key)}>{t('rcScope_' + key)} · {key === 'all' ? count(data) : data[key]}</button>)}
        </div>
        <p>{t('rcHelp')}</p>
        <Table<Issue> key={query.toString() + '/' + revision} rowKey={keyOf} dataSource={data.items}
          scroll={{ x: 860 }} pagination={false} locale={{ emptyText: t(page > 1 ? 'workPastEnd' : scope === 'all' ? 'rcClear' : 'rcEmpty') }}
          expandable={{ columnWidth: 110, expandedRowRender: row => <EvidenceList issue={row}/>,
            expandIcon: ({ record, expanded, onExpand }) =>
              <Button type="link" aria-expanded={expanded} onClick={e => onExpand(record, e)}>{t(expanded ? 'workLess' : 'rcInspect')}</Button> }}
          columns={[
            { title: t('rcCheck'), render: (_, row) => <><strong>{t('rcKind_' + row.kind)}</strong>
              <small>{t(basis(row.kind))}</small></> },
            { title: t('rcTarget'), render: (_, row) => <>{row.orderNo && <div>{row.orderNo}</div>}<Target issue={row}/>
              {row.merchantIdx && <small>{t('moMerchantId')} · <Link to="/merchants" state={{ merchantIdx: row.merchantIdx }}>{row.merchantIdx}</Link></small>}</> },
            { title: t('rcRecorded'), dataIndex: 'recordedUsd', align: 'right' },
            { title: t('rcExpected'), dataIndex: 'expectedUsd', align: 'right' },
            { title: t('rcDifference'), align: 'right', render: (_, row) => <strong className="rc-delta">{row.differenceUsd}</strong> },
          ]}/>
        <Paging page={page} busy={false} count={data.items.length}
          hasMore={page * BACKOFFICE_PAGE_SIZE < (scope === 'all' ? count(data) : data[scope])}
          onPage={next => change(scope, next)}/>
      </section>
    </>}
  </section>;
}
