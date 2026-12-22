import { useEffect, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { Table } from 'antd';
import { decodeItems } from '@dexwallet/api-client';
import type { MerchantOrderData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { Paging } from './paging';

export const orderViews = ['all', 'today', 'open', 'processing', 'refunding', 'attention'] as const;
export type OrderView = typeof orderViews[number];

export function orderQuery(view: OrderView, page = 1) {
  const query = new URLSearchParams();
  if (view !== 'all') query.set('view', view);
  if (page > 1) query.set('page', String(page));
  return query.size ? '?' + query.toString() : '';
}

export function useOrderFilter() {
  const [params, setParams] = useSearchParams();
  const view = orderViews.find(v => v === params.get('view')) ?? 'all';
  const n = Number(params.get('page'));
  const page = Number.isInteger(n) && n >= 1 && n <= 1_000_000 ? n : 1;
  return { view, page, setFilter: (v: OrderView, p = 1) => setParams(orderQuery(v, p)) };
}

export const detailPath = (no: string) => '/orders/view/' + encodeURIComponent(no);
export const utcTime = (ms: number) => new Date(ms).toISOString().slice(0, 19).replace('T', ' ') + ' UTC';

interface OrderTableProps {
  view: OrderView;
  page: number;
  refresh: number;
  onPage?: (n: number) => void;
}

const previewSize = 5;

export function OrderTable({ view, page, refresh, onPage }: OrderTableProps) {
  const { t } = useTranslation(), { client, session } = useAuth();
  const [rows, setRows] = useState<MerchantOrderData[]>(), [error, setError] = useState<unknown>();
  useEffect(() => {
    const c = new AbortController();
    setRows(undefined); setError(undefined);
    const path = '/orders?page=' + page + (view === 'all' ? '' : '&view=' + view);
    void client.request(path, decodeItems<MerchantOrderData>(), { signal: c.signal }).then(
      v => { if (!c.signal.aborted) setRows(v); }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, session.generation, refresh, page, view]);

  const query = orderQuery(view, page);
  return <>
    {error !== undefined ? <Failure error={error}/> : !rows ? <p role="status">{t('common:loading')}</p> :
      <Table className="bo-order-table" rowKey="idx" dataSource={onPage ? rows : rows.slice(0, previewSize)}
        pagination={false} scroll={{ x: 680 }} locale={{ emptyText: t(view === 'all' && page === 1 ? 'orEmpty' : 'mdNoMatches') }} columns={[
          { title: t('orNo'), render: (_, row) => <Link to={detailPath(row.orderNo) + query}>{row.orderNo}</Link> },
          { title: t('orTitle'), dataIndex: 'title' },
          { title: t('orAmount'), dataIndex: 'amountUsd', align: 'right' },
          { title: t('orState'), render: (_, row) => <div className="bo-order-state">
            <span data-state={row.state}>{t('or_' + row.state)}</span>
            {row.refundState && <Link to={detailPath(row.orderNo) + query}>{t('mdRefundStatus', { state: t('rf_' + row.refundState) })}</Link>}
            {row.webhookAttention && <Link to={'/webhook?orderNo=' + encodeURIComponent(row.orderNo)}>{t('mdDelivery')}</Link>}
          </div> },
          { title: t(view === 'today' ? 'mdPosted' : 'mdTime'), render: (_, row) => utcTime(row.postedAt ?? row.expiresAt) },
        ]}/>}
    {onPage && <Paging page={page} count={rows?.length ?? 0} busy={!rows && error === undefined} onPage={onPage}/>}
  </>;
}
