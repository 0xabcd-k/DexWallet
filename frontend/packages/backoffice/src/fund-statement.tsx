import { useEffect, useState } from 'react';
import { Button, Space, Table } from 'antd';
import { Link, useSearchParams } from 'react-router';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantStatementData, MerchantStatementItem, MerchantStatementRequestParams } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { CsvExport, csvFile } from './csv-export';
import { detailPath, utcTime } from './order-list';
import { Paging } from './paging';

const views = ['all', 'payment', 'refund', 'settlement'] as const;
const fields = ['fromDate', 'toDate', 'orderNo', 'settlementIdx'] as const;
type Filters = Omit<MerchantStatementRequestParams, 'mode' | 'page'>;
const deltas = [
  ['payableDeltaUsd', 'fsPayable'], ['refundHeldDeltaUsd', 'fsRefund'],
  ['settlementHeldDeltaUsd', 'fsSettlement'], ['availableDeltaUsd', 'fsAvailable'],
] as const;

function statementFile(items: MerchantStatementItem[], t: ReturnType<typeof useTranslation>['t']) {
  const headings = ['fsTime', 'fsKind', 'orNo', 'fsReference'];
  const rows = items.map(row => [
    new Date(row.occurredAt).toISOString(), t('fs_' + row.kind), row.orderNo, row.referenceIdx,
    ...deltas.map(([key]) => row[key]),
  ]);
  return csvFile([[...headings.map(key => t(key)), ...deltas.map(([, label]) => t(label) + ' (USD)')], ...rows], headings.length);
}

function search(filters: Filters, page = 1) {
  const query = new URLSearchParams();
  if (filters.view !== 'all') query.set('view', filters.view);
  for (const name of fields) {
    const value = filters[name]?.trim();
    if (value) query.set(name, value);
  }
  if (page > 1) query.set('page', String(page));
  return query.toString();
}

export function FundStatement() {
  const [params, setParams] = useSearchParams();
  const { session } = useAuth();
  const page = Number(params.get('page'));
  const filters: Filters = { view: views.find(v => v === params.get('view')) ?? 'all' };
  for (const field of fields) filters[field] = params.get(field) ?? '';
  const current = Number.isInteger(page) && page > 0 && page <= 1_000_000 ? page : 1;
  return <StatementPage key={session.generation + ':' + search(filters, current)} filters={filters} page={current}
    apply={(next, n) => setParams(search(next, n))}/>;
}

interface StatementProps {
  filters: Filters;
  page: number;
  apply: (filters: Filters, page?: number) => void;
}

function StatementPage({ filters, page, apply }: StatementProps) {
  const { client } = useAuth(), { t, i18n } = useTranslation();
  const [draft, setDraft] = useState(filters);
  const [refresh, setRefresh] = useState(0);
  const [data, setData] = useState<MerchantStatementData>(), [error, setError] = useState<unknown>();
  const path = '/fund-statement?mode=page&' + search(filters, page);
  useEffect(() => {
    const c = new AbortController();
    setData(undefined); setError(undefined);
    void client.request(path, decodeData<MerchantStatementData>, { signal: c.signal }).then(
      rows => { if (!c.signal.aborted) setData(rows); },
      e => { if (!c.signal.aborted) setError(e); },
    );
    return () => c.abort();
  }, [client, path, refresh]);
  const field = (name: keyof Filters) => ({
    value: draft[name] ?? '',
    onChange: (e: React.ChangeEvent<HTMLInputElement | HTMLSelectElement>) => setDraft({ ...draft, [name]: e.target.value }),
  });
  function submit(next: Filters) {
    if (search(next) === search(filters, page)) { setDraft(next); setRefresh(n => n + 1); }
    else apply(next);
  }
  return <section className="desktop-page">
    <div className="bo-order-bar"><h1>{t('fsTitle')}</h1><Link to="/settlements">{t('stTitle')}</Link></div>
    <p>{t('fsHint')}</p>
    <form className="bo-order-search" onSubmit={e => { e.preventDefault(); submit(draft); }}>
      <div className="bo-order-filter bo-statement-filter">
        <label>{t('fsView')}<select {...field('view')}>
          {views.map(v => <option key={v} value={v}>{t('fsView_' + v)}</option>)}
        </select></label>
        <label>{t('fsFrom')}<input type="date" max={draft.toDate} {...field('fromDate')}/></label>
        <label>{t('fsTo')}<input type="date" min={draft.fromDate} {...field('toDate')}/></label>
        <label>{t('orNo')}<input maxLength={64} {...field('orderNo')}/></label>
        <label>{t('stId')}<input maxLength={64} {...field('settlementIdx')}/></label>
      </div>
      <div className="bo-order-bar">
        <Space>
          <Button type="primary" htmlType="submit">{t('boSearch')}</Button>
          <Button onClick={() => submit({ view: 'all' })}>{t('omReset')}</Button>
        </Space>
        {search(draft) !== search(filters) ? <span className="bo-order-sub">{t('fsApplyFirst')}</span> :
          data && <CsvExport key={i18n.resolvedLanguage} path={'/fund-statement?mode=export&' + search(filters)}
            name="merchant-statement.csv" empty="fsEmpty" file={statementFile}/>}
      </div>
    </form>
    {error !== undefined ? <Failure error={error}/> : !data ? <p role="status">{t('common:loading')}</p> : <>
      <Table className="bo-order-table" size="middle" pagination={false} scroll={{ x: 960 }} locale={{ emptyText: t('fsEmpty') }}
        dataSource={data.items.map((row, key) => ({ ...row, key }))} columns={[
          { title: t('fsTime'), width: 185, render: (_, row) => <><strong>{t('fs_' + row.kind)}</strong>
            <div className="bo-order-sub">{utcTime(row.occurredAt)}</div></> },
          { title: t('fsReference'), width: 200, render: (_, row) => row.orderNo
            ? <><Link to={detailPath(row.orderNo)}>{row.orderNo}</Link><div className="bo-order-sub">{row.referenceIdx}</div></>
            : <Link to={'/settlements?settlementIdx=' + encodeURIComponent(row.referenceIdx)}>{row.referenceIdx}</Link> },
          ...deltas.map(([key, label]) => ({
            title: t(label), dataIndex: key, align: 'right' as const, render: (amount: string) => {
              const zero = amount === '0.00', negative = amount.startsWith('-');
              return <span className={zero ? 'bo-order-sub' : negative ? 'fs-out' : 'fs-in'}>{zero || negative ? amount : '+' + amount}</span>;
            },
          })),
        ]}/>
      <Paging page={page} count={data.items.length} hasMore={data.hasMore} busy={false} onPage={n => apply(filters, n)}/>
    </>}
  </section>;
}
