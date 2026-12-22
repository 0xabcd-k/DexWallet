import { useState } from 'react';
import { Button, Space } from 'antd';
import { Link } from 'react-router';
import { CsvExport, csvFile } from './csv-export';
import type { MerchantOrderExportRow } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { useAuth } from './auth';
import { detailPath, orderQuery, orderViews, utcTime, type OrderFields, type OrderView } from './order-list';

const stateFilters = [
  ['paymentState', 'orState', 'or_', ['open', 'processing', 'paid', 'closed', 'expired']],
  ['refundState', 'omRefundState', 'rf_', ['none', 'awaiting_funds', 'pending', 'approved', 'paying', 'fee_review', 'retry_ready', 'exhausted', 'refunded', 'rejected']],
  ['deliveryState', 'omDeliveryState', 'wh_', ['none', 'pending', 'sending', 'delivered', 'attention']],
] as const;

function orderFile(items: MerchantOrderExportRow[], t: ReturnType<typeof useTranslation>['t']) {
  const headers = ['orPlatform', 'orNo', 'orTitle', 'omCreated', 'orExpires', 'mdPosted', 'orAmount', 'orFee', 'orPaidVia', 'orState', 'omRefundState', 'omDeliveryState'];
  const rows = [headers.map(key => t(key)), ...items.map(r => [
    r.idx, r.orderNo, r.title, utcTime(r.createdAt), utcTime(r.expiresAt), r.postedAt ? utcTime(r.postedAt) : '',
    r.amountUsd, r.feeUsd, r.paidMethod ? t('or_' + r.paidMethod) : '', t('or_' + r.state),
    r.refundState ? t('rf_' + r.refundState) : t('rf_none'), r.deliveryState ? t('wh_' + r.deliveryState) : t('wh_none'),
  ])];
  return csvFile(rows);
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
          <CsvExport key={session.generation + query + i18n.resolvedLanguage}
            path={'/order-export' + query} name="orders.csv" empty="mdNoMatches" file={orderFile}/>}
      </div>
    </form>
  </div>;
}
