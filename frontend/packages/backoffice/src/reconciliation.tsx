import { useEffect, useState } from 'react';
import { Link, useLocation, useSearchParams } from 'react-router';
import { Button, Table } from 'antd';
import { decodeData } from '@dexwallet/api-client';
import { TreasuryMovePanel, movePath } from './treasury-moves';
import type { AdminTreasuryMovesData, AdminTreasuryData, TreasuryAsset, TreasuryWallet, AdminChainUsdData as ChainReport, ChainUsdItem, AdminReceiptReconciliationData as ReceiptReport, ReceiptAmounts, ReceiptReconciliationItem, ReceiptReconciliationTotal,
  AdminReconciliationData as Report, AdminReconciliationItem as Issue,
  AdminReconciliationEvidenceData as Evidence } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { useAuth, Failure } from './auth';
import { utcTime } from './order-list';
import { BACKOFFICE_PAGE_SIZE, Paging } from './paging';
import { QueueBack } from './queue-focus';

const scopes = ['user', 'merchant', 'document', 'voucher'] as const;
const count = (report: Report) => scopes.reduce((total, scope) => total + report[scope], 0);

function useReconciliation<T extends Report | Evidence | ReceiptReport | ChainReport | AdminTreasuryData | AdminTreasuryMovesData>(path: string, revision: number) {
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
  const [params] = useSearchParams();
  if (params.get('book') === 'treasury') return <TreasuryBook key={params.toString()}/>;
  if (params.get('book') === 'chain-usd') return <ChainUSDBook/>;
  return params.get('book') === 'receipts' ? <ReceiptBook/> : <DollarBook/>;
}

function DollarBook() {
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
        <Link to="/reconciliation?book=receipts" state={state}>{t('rrTitle')}</Link> · <Link to="/reconciliation?book=chain-usd" state={state}>{t('cuTitle')}</Link> · <Link to="/reconciliation?book=treasury" state={state}>{t('trTitle')}</Link>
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

const receiptScopes = ['issues', 'all', 'pending', 'internal', 'managed'] as const;

// Keep every digit, including negative one-atom differences beyond Number's precision.
function coin(atoms: string, places: number) {
  if (!places || atoms === '0') return atoms;
  const sign = atoms.startsWith('-') ? '-' : '';
  const digits = atoms.slice(sign.length).padStart(places + 1, '0');
  const fraction = digits.slice(-places).replace(/0+$/, '');
  return sign + digits.slice(0, -places) + (fraction ? '.' + fraction : '');
}

function ReceiptAsset({ row }: { row: ReceiptReconciliationItem | ReceiptReconciliationTotal }) {
  return <><strong>{row.assetId}</strong><small>{row.network}</small>{row.mint && <small>{row.mint}</small>}</>;
}

function Breakdown({ amounts, decimals }: { amounts: ReceiptAmounts; decimals: number }) {
  const { t } = useTranslation();
  return <dl className="rr-breakdown">
    {(['allocatedAtoms', 'refundedAtoms', 'chargedAtoms', 'pendingAtoms', 'reservedAtoms', 'differenceAtoms'] as const)
      .map(field => <div key={field}>
        <dt>{t('rr_' + field)}</dt>
        <dd className={field === 'differenceAtoms' && amounts[field] !== '0' ? 'rc-delta' : undefined}>
          {coin(amounts[field], decimals)}
        </dd>
      </div>)}
  </dl>;
}

function ReceiptBook() {
  const { t } = useTranslation();
  const [params, setParams] = useSearchParams();
  const { state } = useLocation();
  const [revision, update] = useState(0);
  const scope = receiptScopes.find(key => key === params.get('scope')) ?? 'issues';
  const n = Number(params.get('page'));
  const page = Number.isInteger(n) && n > 0 && n <= 1000000 ? n : 1;
  const query = new URLSearchParams({ scope, page: String(page) });
  const { data, error } = useReconciliation<ReceiptReport>('/reconciliation/receipts?' + query, revision);
  const change = (filter: string, next = 1) => setParams({ book: 'receipts', scope: filter, page: String(next) }, { state });
  return <section className="merchant-dashboard reconciliation receipt-book">
    <QueueBack workOnly/>
    <header className="md-bar">
      <div>
        <h1>{t('rrTitle')}</h1>
        <Link to="/reconciliation" state={state}>{t('rcTitle')}</Link> · <Link to="/reconciliation?book=chain-usd" state={state}>{t('cuTitle')}</Link> · <Link to="/reconciliation?book=treasury" state={state}>{t('trTitle')}</Link>
        {data && <div className="md-meta">{t('mdUpdated', { time: utcTime(data.asOf) })}</div>}
      </div>
      <Button disabled={!data && error === undefined} onClick={() => update(v => v + 1)}>{t('rcRun')}</Button>
    </header>
    {error !== undefined ? <><p>{t('rcFailed')}</p><Failure error={error}/></> :
      !data ? <p role="status">{t('common:loading')}</p> : <>
      <section className="md-orders">
        <h2>{t('rrTotals')}</h2>
        <p>{t('rrBasis')}</p>
        {data.issueCount > 0 && <strong className="rc-delta" role="alert">{t('rrCount', { total: data.issueCount })}</strong>}
        <Table<ReceiptReconciliationTotal> pagination={false} scroll={{ x: 920 }} dataSource={data.totals}
          rowKey={r => [r.network, r.assetId, r.mint, r.decimals].join('/')} locale={{ emptyText: t('rrNone') }}
          columns={[
            { title: t('rrAsset'), width: 200, render: (_, r) => <><ReceiptAsset row={r}/>
              <small>{t('rrEvents', { total: r.eventCount, issues: r.issueCount })}</small></> },
            { title: t('rr_external'), width: 160, render: (_, r) => <strong>{coin(r.external.receivedAtoms, r.decimals)}</strong> },
            { title: t('rrFlow'), render: (_, r) => <Breakdown amounts={r.external} decimals={r.decimals}/> },
            { title: t('rrSeparate'), width: 155, render: (_, r) => <>
              <small>{t('rr_internal')}</small>{coin(r.internalAtoms, r.decimals)}
              <small>{t('rr_managed')}</small>{coin(r.managedAtoms, r.decimals)}</> },
          ]}/>
      </section>
      <section className="md-orders">
        <h2>{t('rrDetail', { total: data.count })}</h2>
        <div className="md-tabs">
          {receiptScopes.map(key => <button key={key} aria-pressed={scope === key} onClick={() => change(key)}>
            {t('rr_' + key)}
          </button>)}
        </div>
        <Table<ReceiptReconciliationItem> pagination={false} scroll={{ x: 960 }} dataSource={data.items} rowKey="eventIdx"
          locale={{ emptyText: t(page > 1 ? 'workPastEnd' : scope === 'issues' && data.totals.length ? 'rrClear' : 'rrNone') }}
          columns={[
            { title: t('rrEvent'), width: 255, render: (_, r) => <>
              <strong>{r.eventKind} #{r.position}</strong><small>{r.signature}</small><code>{r.eventIdx}</code>
              {r.requestIdx && <small>{t('rrRequest')} · {r.requestIdx}</small>}
              {r.partnerIdx && <small>{t('rrPartner')} · {r.partnerIdx}</small>}
            </> },
            { title: t('rrReceived'), width: 166, render: (_, r) => <>
              <ReceiptAsset row={r}/><small>{t('rr_' + r.source)}</small>{coin(r.amounts.receivedAtoms, r.decimals)}
            </> },
            { title: t('rrFlow'), render: (_, r) => r.source === 'external'
              ? <Breakdown amounts={r.amounts} decimals={r.decimals}/> : t('rrSeparate') },
            { title: t('rrReview'), width: 152, render: (_, r) => <>
              {r.issues.map(key => <div className="rc-delta" key={key}>{t('rrIssue_' + key)}</div>)}
              {r.canReview && <Link to={'/exceptions?scope=receipt&eventIdx=' + encodeURIComponent(r.eventIdx)}>{t('rrOpen')}</Link>}
            </> },
          ]}/>
        <Paging page={page} count={data.items.length} hasMore={data.hasMore} busy={false} onPage={next => change(scope, next)}/>
      </section>
    </>}
  </section>;
}

const creditScopes = ['issues', 'all', 'deposit', 'merchant'] as const;

function ChainUSDBook() {
  const { t } = useTranslation();
  const [params, setParams] = useSearchParams();
  const { state } = useLocation();
  const [revision, update] = useState(0);
  const scope = creditScopes.find(key => params.get('scope') === key) ?? 'issues';
  const n = Number(params.get('page'));
  const page = Number.isInteger(n) && n > 0 && n <= 1000000 ? n : 1;
  const query = new URLSearchParams({ scope, page: String(page) });
  const { data, error } = useReconciliation<ChainReport>('/reconciliation/chain-usd?' + query, revision);
  const change = (filter: string, next = 1) => setParams({ book: 'chain-usd', scope: filter, page: String(next) }, { state });
  return <section className="merchant-dashboard reconciliation receipt-book">
    <QueueBack workOnly/>
    <header className="md-bar">
      <div>
        <h1>{t('cuTitle')}</h1>
        <Link to="/reconciliation" state={state}>{t('rcTitle')}</Link> · <Link to="/reconciliation?book=receipts" state={state}>{t('rrTitle')}</Link> · <Link to="/reconciliation?book=treasury" state={state}>{t('trTitle')}</Link>
        {data && <div className="md-meta">{t('mdUpdated', { time: utcTime(data.asOf) })}</div>}
      </div>
      <Button disabled={!data && error === undefined} onClick={() => update(v => v + 1)}>{t('rcRun')}</Button>
    </header>
    {error !== undefined ? <><p>{t('rcFailed')}</p><Failure error={error}/></> :
      !data ? <p role="status">{t('common:loading')}</p> : <>
      <section className="md-orders">
        <dl>
          <div><dt>{t('cu_deposit')}</dt><dd>{data.deposits}</dd></div>
          <div><dt>{t('cu_merchant')}</dt><dd>{data.payments}</dd></div>
          <div><dt>{t('cu_issues')}</dt><dd>{data.issueCount}</dd></div>
        </dl>
        <p>{t('cuHelp')}</p>
        <h2>{t('cuDetail', { total: data.count })}</h2>
        <div className="md-tabs">
          {creditScopes.map(key => <button key={key} aria-pressed={scope === key} onClick={() => change(key)}>
            {t('cu_' + key)}
          </button>)}
        </div>
        <Table<ChainUsdItem> pagination={false} scroll={{ x: 1090 }} dataSource={data.items}
          rowKey={r => [r.network, r.quoteIdx, r.voucherIdx].join('/')}
          locale={{ emptyText: t(page > 1 ? 'workPastEnd' : scope === 'issues' && data.deposits + data.payments ? 'cuClear' : 'cuNone') }}
          columns={[
            { title: t('cuSource'), width: 230, render: (_, r) => <>
              <strong>{t('cu_' + r.kind)}</strong>
              {r.orderNo && <small>{r.orderNo}</small>}
              {r.orderIdx && <code>{r.orderIdx}</code>}
              {r.merchantIdx && <small>{t('cuMerchant')} · {r.merchantIdx}</small>}
              {r.userIdx && <small>{t(r.kind === 'merchant' ? 'cuPayer' : 'cuBeneficiary')} · {r.userIdx}</small>}
              {r.quoteIdx && <small>{t('cuQuote')} · {r.quoteIdx}</small>}
            </> },
            { title: t('cuReceipt'), width: 270, render: (_, r) => <>
              <strong>{r.assetId || r.network}</strong>
              <div>{r.quantity || '—'}</div>
              <small>{r.transaction || '—'}</small>
              {r.transaction && <small>{t(r.observed ? 'cuObserved' : 'cuOriginal')}</small>}
            </> },
            { title: t('cuUSD'), width: 186, render: (_, r) => <>
              {r.kind === 'merchant' && r.chainUsd && <small>{t('cuSplit')} · {r.chainUsd} + {r.balanceUsd || '—'}</small>}
              <div>{t('cuExpected')} · {r.expectedUsd || '—'}</div>
              <div>{t('cuRecorded')} · {r.recordedUsd || '—'}</div>
              <div>{t('cuPosted')} · {r.postedUsd || '—'}</div>
            </> },
            { title: t('cuVoucher'), width: 200, render: (_, r) => <>
              <code>{r.voucherIdx || '—'}</code>
              {r.voucherIdx !== r.linkedVoucherIdx && <small>{t('cuLinked')} · {r.linkedVoucherIdx || '—'}</small>}
            </> },
            { title: t('rrReview'), render: (_, r) => r.issues.length
              ? r.issues.map(key => <div key={key} className="rc-delta">{t('cuIssue_' + key)}</div>) : t('cuOK') },
          ]}/>
        <Paging page={page} count={data.items.length} hasMore={data.hasMore} busy={false} onPage={next => change(scope, next)}/>
      </section>
    </>}
  </section>;
}

const treasuryNetworks = ['solana-devnet', 'base-sepolia', 'tron-nile', 'ton-testnet'] as const;

function MoveRequests({ report }: { report: AdminTreasuryData }) {
  const { t } = useTranslation();
  const [scope, setScope] = useState<'active' | 'all'>('active');
  const [page, setPage] = useState(1);
  const [revision, reload] = useState(0);
  const { data, error } = useReconciliation<AdminTreasuryMovesData>(movePath + '?' + new URLSearchParams({ network: report.network, scope, page: String(page) }), revision);
  const load = (next: typeof scope) => { setScope(next); setPage(1); reload(n => n + 1); };
  return <section className="md-orders tr-moves">
    <div className="md-bar">
      <h2>{t('tmTitle')}</h2>
      <div className="md-tabs">
        {(['active', 'all'] as const).map(key => <button key={key} aria-pressed={scope === key} onClick={() => load(key)}>{t('tmScope_' + key)}</button>)}
      </div>
    </div>
    <p>{t(report.network === 'tron-nile' ? 'tmNileBoundary' : report.network === 'base-sepolia' ? 'tmBaseBoundary' : 'tmBoundary')}</p>
    {error !== undefined ? <Failure error={error}/> : !data ? <p role="status">{t('common:loading')}</p> : <>
      <TreasuryMovePanel report={report} data={data} reload={() => load('all')}/>
      <Paging page={page} count={data.items.length} hasMore={data.hasMore} busy={false} onPage={setPage}/>
    </>}
  </section>;
}

function TreasuryBook() {
  const [moves, setMoves] = useState(false);
  const { t } = useTranslation();
  const [params, setParams] = useSearchParams();
  const { state } = useLocation();
  const [revision, update] = useState(0);
  const network = treasuryNetworks.find(key => params.get('network') === key) ?? treasuryNetworks[0];
  const n = Number(params.get('page'));
  const page = Number.isInteger(n) && n > 0 && n <= 1000000 ? n : 1;
  const supportsMoves = network === 'solana-devnet' || network === 'base-sepolia' || network === 'tron-nile';
  const query = new URLSearchParams({ network, page: String(page) });
  const { data, error } = useReconciliation<AdminTreasuryData>('/reconciliation/treasury?' + query, revision);
  const change = (id: string, next = 1) => setParams({ book: 'treasury', network: id, page: String(next) }, { state });
  return <section className="merchant-dashboard reconciliation receipt-book">
    <QueueBack workOnly/>
    <header className="md-bar">
      <div>
        <h1>{t('trTitle')}</h1>
        <Link to="/reconciliation" state={state}>{t('rcTitle')}</Link> · <Link to="/reconciliation?book=receipts" state={state}>{t('rrTitle')}</Link> · <Link to="/reconciliation?book=chain-usd" state={state}>{t('cuTitle')}</Link>
        {data && <div className="md-meta">{t('mdUpdated', { time: utcTime(data.asOf) })}</div>}
      </div>
      <Button disabled={!data && error === undefined} onClick={() => update(v => v + 1)}>{t('rcRun')}</Button>
    </header>
    <div className="md-tabs">
      {treasuryNetworks.map(id => <button key={id} aria-pressed={network === id} onClick={() => change(id)}>
        {t('trNetwork_' + id)}
      </button>)}
    </div>
    {error !== undefined ? <><p>{t('rcFailed')}</p><Failure error={error}/></> :
      !data ? <p role="status">{t('common:loading')}</p> : <>
      {supportsMoves && <>
        <Button aria-expanded={moves} onClick={() => setMoves(v => !v)}>{t(moves ? 'tmClose' : 'tmTitle')}</Button>
        {moves && <MoveRequests key={network} report={data}/>}
      </>}
      <section className="md-orders">
        <h2>{t('trCoverage')}</h2>
        {!data.endpointConfigured && <p role="alert" className="rc-delta">{t('trOffline')}</p>}
        <p>{t('trFormula')}</p>
        <Table<TreasuryAsset> pagination={false} dataSource={data.assets} rowKey="assetId" scroll={{ x: 1030 }}
          columns={[
            { title: t('rrAsset'), width: 186, render: (_, a) => <code>{a.assetId}</code> },
            { title: t('trBalance'), align: 'right', render: (_, a) => a.payoutBalance || '—' },
            { title: t('trPending'), align: 'right', render: (_, a) => <>{a.pending}<small>{t('trEvents', { total: a.pendingCount })}</small></> },
            { title: t('trReserved'), align: 'right', render: (_, a) => <>{a.reserved}<small>{t('trFlight')} · {a.inFlight}</small></> },
            ...(supportsMoves ? [{ title: t('trInternal'), align: 'right' as const, dataIndex: 'internalInFlight' }] : []),
            { title: t('trOverlap'), align: 'right', dataIndex: 'refundOverlap' },
            { title: t('trHeadroom'), width: 220, align: 'right', render: (_, a) => <>
              <strong className={a.issues.length ? 'rc-delta' : ''}>{a.headroom || '—'}</strong>
              {a.issues.map(issue => <small className="rc-delta" key={issue}>{t('trIssue_' + issue)}</small>)}
            </> },
          ]}/>
        <small>{t('trBoundary')}</small>
      </section>
      <section className="md-orders">
        <h2>{t('trList', { total: data.registeredCount })}</h2>
        <p>{t('trWalletHelp')}</p>
        <Table<TreasuryWallet> pagination={false} dataSource={data.wallets} rowKey="address" scroll={{ x: 820 }}
          locale={{ emptyText: t(page > 1 ? 'workPastEnd' : 'trEmpty') }}
          columns={[
            { title: t('trWallet'), width: 265, render: (_, w) => <>
              <strong>{w.roles.map(role => t('trRole_' + role)).join(' · ')}</strong>
              <small>{w.address}</small>
            </> },
            { title: t('trSample'), render: (_, w) => w.balances.length ? w.balances.map(b => <div className="tr-sample" key={b.assetId}>
              <code>{b.assetId}</code>
              {b.quantity ? <strong>{b.quantity}</strong> : <span className="rc-delta">{t('trUnavailable')} · {b.errorCode}</span>}
              <small>{utcTime(b.queriedAt)}</small>
            </div>) : '—' },
          ]}/>
        <Paging page={page} count={data.wallets.length} hasMore={data.hasMore} busy={false} onPage={next => change(network, next)}/>
      </section>
    </>}
  </section>;
}
