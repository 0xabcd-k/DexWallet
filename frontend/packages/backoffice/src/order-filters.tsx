import { useEffect, useRef, useState } from 'react';
import { Button, Space } from 'antd';
import { Link } from 'react-router';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantOrderExportData, MerchantOrderExportRow } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { detailPath, orderQuery, orderViews, utcTime, type OrderFields, type OrderView } from './order-list';

const stateFilters = [
  ['paymentState', 'orState', 'or_', ['open', 'processing', 'paid', 'closed', 'expired']],
  ['refundState', 'omRefundState', 'rf_', ['none', 'awaiting_funds', 'pending', 'approved', 'paying', 'fee_review', 'retry_ready', 'exhausted', 'refunded', 'rejected']],
  ['deliveryState', 'omDeliveryState', 'wh_', ['none', 'pending', 'sending', 'delivered', 'attention']],
] as const;

// Quoting handles separators and newlines. Neutralize spreadsheet formulas
// even when a merchant-supplied title starts with whitespace or a control.
function csvCell(value: string) {
  const safe = /^[\s\u0000-\u001f]*[=+@\-＝＋＠－]/u.test(value) ? "'" + value : value;
  return '"' + safe.replaceAll('"', '""') + '"';
}

function orderFile(items: MerchantOrderExportRow[], t: ReturnType<typeof useTranslation>['t']) {
  const headers = ['orPlatform', 'orNo', 'orTitle', 'omCreated', 'orExpires', 'mdPosted', 'orAmount', 'orFee', 'orPaidVia', 'orState', 'omRefundState', 'omDeliveryState'];
  const rows = [headers.map(key => t(key)), ...items.map(r => [
    r.idx, r.orderNo, r.title, utcTime(r.createdAt), utcTime(r.expiresAt), r.postedAt ? utcTime(r.postedAt) : '',
    r.amountUsd, r.feeUsd, r.paidMethod ? t('or_' + r.paidMethod) : '', t('or_' + r.state),
    r.refundState ? t('rf_' + r.refundState) : t('rf_none'), r.deliveryState ? t('wh_' + r.deliveryState) : t('wh_none'),
  ])];
  const csv = rows.map(row => row.map(csvCell).join(',')).join('\r\n');
  return new Blob(['\ufeff', csv, '\r\n'], { type: 'text/csv;charset=utf-8' });
}

function OrderExport({ query }: { query: string }) {
  const { client } = useAuth(), { t } = useTranslation();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const [result, setResult] = useState<{ count: number; limit: number; url?: string }>();
  const request = useRef<AbortController>();
  useEffect(() => () => request.current?.abort(), []);
  useEffect(() => () => { if (result?.url) URL.revokeObjectURL(result.url); }, [result]);
  async function generate() {
    const c = new AbortController();
    request.current = c;
    setBusy(true); setResult(undefined); setError(undefined);
    try {
      const data = await client.request('/order-export' + query, decodeData<MerchantOrderExportData>, { signal: c.signal });
      if (c.signal.aborted) return;
      if (data.state === 'too_many') setResult({ count: 0, limit: data.limit });
      else if (data.state === 'ready') {
        const count = data.items.length;
        setResult(count ? { count, limit: 0, url: URL.createObjectURL(orderFile(data.items, t)) } : { count, limit: 0 });
      } else throw new Error('Unexpected export status');
    } catch (e) { if (!c.signal.aborted) setError(e); }
    finally { if (!c.signal.aborted) setBusy(false); }
  }
  return <div className="bo-order-export">
    <Button loading={busy} onClick={() => void generate()}>{t(busy ? 'omGenerating' : 'omExport')}</Button>
    {error !== undefined && <Failure error={error}/>}
    {result && <span role="status">{result.url
      ? <a href={result.url} download="orders.csv">{t('omDownload', { total: result.count })}</a>
      : result.limit ? t('omTooMany', { limit: result.limit }) : t('mdNoMatches')}</span>}
  </div>;
}

interface FilterProps {
  view: OrderView;
  page: number;
  fields: OrderFields;
  apply: (view: OrderView, fields: OrderFields) => void;
}

export function OrderFilters({ view, page, fields, apply }: FilterProps) {
  const { t, i18n } = useTranslation(), { session } = useAuth();
  const [draft, setDraft] = useState(fields);
  const field = (name: keyof OrderFields) => ({
    value: draft[name] ?? '',
    onChange: (e: React.ChangeEvent<HTMLInputElement | HTMLSelectElement>) => setDraft({ ...draft, [name]: e.target.value }),
  });
  const query = orderQuery(view, 1, fields);
  const dirty = orderQuery(view, 1, draft) !== query;
  const number = draft.orderNo?.trim();
  return <div className="bo-order-search">
    <form onSubmit={e => { e.preventDefault(); apply(view, draft); }}>
      <div className="bo-order-filter">
        <label>{t('mdFilter')}
          <select value={view} onChange={e => apply(orderViews[e.target.selectedIndex]!, draft)}>
            {orderViews.map(v => <option key={v} value={v}>{t('md_' + v)}</option>)}
          </select>
        </label>
        {stateFilters.map(([key, title, prefix, values]) =>
          <label key={key}>{t(title)}
            <select {...field(key)}>
              <option value="">{t('omAny')}</option>
              {values.map(v => <option key={v} value={v}>{t(prefix + v)}</option>)}
            </select>
          </label>)}
        <label>{t('omFrom')}<input type="date" max={draft.createdTo} {...field('createdFrom')}/></label>
        <label>{t('omTo')}<input type="date" min={draft.createdFrom} {...field('createdTo')}/></label>
        <label>{t('omMin')}<input inputMode="decimal" pattern="[0-9]+([.][0-9]{1,2})?" maxLength={21} {...field('minUsd')}/></label>
        <label>{t('omMax')}<input inputMode="decimal" pattern="[0-9]+([.][0-9]{1,2})?" maxLength={21} {...field('maxUsd')}/></label>
        <label>{t('orNo')}<input maxLength={64} pattern={'[A-Za-z0-9][A-Za-z0-9_\\-]{0,63}'} {...field('orderNo')}/></label>
        <label>{t('orPlatform')}<input maxLength={64} {...field('orderIdx')}/></label>
      </div>
      <div className="bo-order-bar">
        <Space wrap>
          <Button type="primary" htmlType="submit">{t('boSearch')}</Button>
          <Button onClick={() => { setDraft({}); apply('all', {}); }}>{t('omReset')}</Button>
          {number && /^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/.test(number) &&
            <Link to={detailPath(number) + orderQuery(view, page, fields)}>{t('omOpen')}</Link>}
        </Space>
        {dirty ? <span className="bo-order-sub">{t('omApplyFirst')}</span> :
          <OrderExport key={session.generation + query + i18n.resolvedLanguage} query={query}/>}
      </div>
    </form>
  </div>;
}
