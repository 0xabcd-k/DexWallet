import { useEffect, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { Table } from 'antd';
import { decodeItems } from '@dexwallet/api-client';
import type { MerchantOrderData, MerchantOrderListRequestParams } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { Paging } from './paging';

export const orderViews = ['all', 'today', 'open', 'processing', 'refunding', 'attention'] as const;
export type OrderView = typeof orderViews[number];

export type OrderFields = Omit<MerchantOrderListRequestParams, 'page' | 'view'>;
const fieldNames: (keyof OrderFields)[] = [
  'orderNo', 'orderIdx', 'createdFrom', 'createdTo', 'minUsd', 'maxUsd', 'paymentState', 'refundState', 'deliveryState',
];

export function orderQuery(view: OrderView, page = 1, fields: OrderFields = {}) {
  const query = new URLSearchParams();
  if (view !== 'all') query.set('view', view);
  for (const key of fieldNames) {
    const value = fields[key]?.trim();
    if (value) query.set(key, value);
  }
  if (page > 1) query.set('page', String(page));
  return query.size ? '?' + query.toString() : '';
}

export function useOrderFilter() {
  const [params, setParams] = useSearchParams();
  const view = orderViews.find(v => v === params.get('view')) ?? 'all';
  const n = Number(params.get('page'));
  const page = Number.isInteger(n) && n >= 1 && n <= 1_000_000 ? n : 1;
  const fields: OrderFields = {};
  for (const key of fieldNames) {
    const value = params.get(key);
    if (value) fields[key] = value;
  }
  return { view, page, fields, setFilter: (v: OrderView, p = 1, next = fields) => setParams(orderQuery(v, p, next)) };
}

export const detailPath = (no: string) => '/orders/view/' + encodeURIComponent(no);
export const utcTime = (ms: number) => new Date(ms).toISOString().slice(0, 19).replace('T', ' ') + ' UTC';

interface OrderTableProps {
  view: OrderView;
  page: number;
  fields?: OrderFields;
  refresh: number;
  onPage?: (n: number) => void;
}

const previewSize = 5;

export function OrderTable({ view, page, fields, refresh, onPage }: OrderTableProps) {
  const { t } = useTranslation(), { client, session } = useAuth();
  const [rows, setRows] = useState<MerchantOrderData[]>(), [error, setError] = useState<unknown>();
  const query = orderQuery(view, page, fields);
  const path = '/orders' + (query || '?page=1');
  useEffect(() => {
    const c = new AbortController();
    setRows(undefined); setError(undefined);
    void client.request(path, decodeItems<MerchantOrderData>(), { signal: c.signal }).then(
      v => { if (!c.signal.aborted) setRows(v); }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, session.generation, refresh, path]);
  return <>
    {error !== undefined ? <Failure error={error}/> : !rows ? <p role="status">{t('common:loading')}</p> :
      <Table className="bo-order-table" rowKey="idx" dataSource={onPage ? rows : rows.slice(0, previewSize)}
        pagination={false} scroll={{ x: onPage ? 860 : 680 }} locale={{ emptyText: t(query ? 'mdNoMatches' : 'orEmpty') }} columns={[
          { title: t('orNo'), render: (_, row) => <div>
            <Link to={detailPath(row.orderNo) + query}>{row.orderNo}</Link>
            {onPage && <div className="bo-order-sub">{t('orPlatform')} · {row.idx}</div>}
          </div> },
          { title: t('orTitle'), dataIndex: 'title' },
          { title: t('orAmount'), align: 'right', render: (_, row) => <div>{row.amountUsd}
            {onPage && row.paidMethod && <div className="bo-order-sub">{t('or_' + row.paidMethod)}</div>}
          </div> },
          { title: t('orState'), render: (_, row) => <div className="bo-order-state">
            <span data-state={row.state}>{t('or_' + row.state)}</span>
            {row.refundState && <Link to={detailPath(row.orderNo) + query}>{t('mdRefundStatus', { state: t('rf_' + row.refundState) })}</Link>}
            {onPage && row.deliveryState && !row.webhookAttention && <Link to={'/webhook?orderNo=' + encodeURIComponent(row.orderNo)}>{t('omDelivery', { state: t('wh_' + row.deliveryState) })}</Link>}
            {row.webhookAttention && <Link to={'/webhook?orderNo=' + encodeURIComponent(row.orderNo)}>{t('mdDelivery')}</Link>}
          </div> },
          { title: t(view === 'today' ? 'mdPosted' : 'mdTime'), render: (_, row) => <div>
            {utcTime(row.postedAt ?? row.expiresAt)}
            {onPage && <div className="bo-order-sub">{t('omCreated')} · {utcTime(row.createdAt)}</div>}
          </div> },
        ]}/>}
    {onPage && <Paging page={page} count={rows?.length ?? 0} busy={!rows && error === undefined} onPage={onPage}/>}
  </>;
}
