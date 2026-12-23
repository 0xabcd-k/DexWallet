import { useEffect, useState } from 'react';
import { Link, useLocation } from 'react-router';
import { Button, Input, Table, Tag } from 'antd';
import { decodeData, decodeItems } from '@dexwallet/api-client';
import type {
  ManagedMerchantData, ManagedMerchantLookupRequest, MerchantOrderExportRow, SolSettlementData,
} from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { MerchantReview } from './merchant-onboarding';
import { FundsTotals, RecordDetails } from './settlements';
import { utcTime } from './order-list';
import { Paging } from './paging';

type Lookup = ManagedMerchantLookupRequest;
const fields = { merchant: 'moMerchantId', enterprise: 'moEnterprise', account: 'mmMain', email: 'mmEmail' };
const recordFields = { orderNo: 'orNo', orderIdx: 'mmOrderId', settlementIdx: 'stId' };
type Field = keyof typeof recordFields;
type Records = { orders: MerchantOrderExportRow[] } | { settlements: SolSettlementData[] };

function Orders({ rows }: { rows: MerchantOrderExportRow[] }) {
  const { t } = useTranslation();
  return <Table<MerchantOrderExportRow> rowKey="idx" pagination={false} dataSource={rows} scroll={{ x: 770 }}
    locale={{ emptyText: t('orEmpty') }} columns={[
      { title: t('orNo'), render: (_, r) => <><strong>{r.orderNo}</strong><small>{r.idx}</small></> },
      { title: t('orTitle'), dataIndex: 'title' },
      { title: t('orAmount'), align: 'right', render: (_, r) => <>{r.amountUsd}{r.paidMethod && <small>{t('or_' + r.paidMethod)}</small>}</> },
      { title: t('orState'), render: (_, r) => <>{t('or_' + r.state)}
        {r.refundState && <small>{t('mdRefundStatus', { state: t('rf_' + r.refundState) })}</small>}
        {r.deliveryState && <small>{t('omDelivery', { state: t('wh_' + r.deliveryState) })}</small>}</> },
      { title: t('omCreated'), render: (_, r) => <>{utcTime(r.createdAt)}
        {r.postedAt > 0 && <small>{t('mdPosted')} · {utcTime(r.postedAt)}</small>}</> },
    ]}/>;
}

function History({ merchantIdx, settlements }: { merchantIdx: string; settlements: boolean }) {
  const { client } = useAuth(), { t } = useTranslation();
  const [field, setField] = useState<Field>(settlements ? 'settlementIdx' : 'orderNo');
  const [value, setValue] = useState('');
  const [filter, setFilter] = useState({ field, value });
  const [page, setPage] = useState(1);
  const [data, setData] = useState<Records>();
  const [error, setError] = useState<unknown>();
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    setData(undefined);
    setError(undefined);
    const query = new URLSearchParams({ page: String(page) });
    if (filter.value) query.set(filter.field, filter.value);
    const path = '/merchants/' + merchantIdx;
    const request = settlements
      ? client.request(path + '/settlements?' + query, decodeItems<SolSettlementData>(), { signal }).then(settlements => ({ settlements }))
      : client.request(path + '/orders?' + query, decodeItems<MerchantOrderExportRow>(), { signal }).then(orders => ({ orders }));
    void request.then(
      result => { if (!signal.aborted) setData(result); },
      err => { if (!signal.aborted) setError(err); },
    );
    return () => controller.abort();
  }, [client, merchantIdx, settlements, filter, page]);
  const busy = !data && error === undefined;
  function search(raw: string) {
    setPage(1);
    setFilter({ field, value: raw.trim() });
  }
  return <>
    <form className="mm-filter" onSubmit={e => { e.preventDefault(); search(value); }}>
      {settlements ? <span>{t('stId')}</span> :
        <select aria-label={t('mmOrderField')} value={field} onChange={e => { setField(e.target.value as Field); setValue(''); }}>
          <option value="orderNo">{t('orNo')}</option><option value="orderIdx">{t('mmOrderId')}</option>
        </select>}
      <Input aria-label={t(recordFields[field])} value={value} onChange={e => setValue(e.target.value)} maxLength={64}/>
      <Button htmlType="submit" disabled={busy}>{t('mmFilter')}</Button>
      <Button disabled={busy} onClick={() => { setValue(''); search(''); }}>{t('omReset')}</Button>
    </form>
    {filter.value && <p>{t(recordFields[filter.field])} · <code>{filter.value}</code></p>}
    {error !== undefined ? <Failure error={error}/> : !data ? <p role="status">{t('common:loading')}</p> :
      'orders' in data ? <Orders rows={data.orders}/> : data.settlements.length ?
        data.settlements.map(row => <RecordDetails key={row.settlementIdx} row={row} admin expanded={!!filter.value}/>) : <p>{t('stEmpty')}</p>}
    <Paging page={page} count={data ? ('orders' in data ? data.orders : data.settlements).length : 0} busy={busy} onPage={setPage}/>
  </>;
}

function MerchantSearch({ initialIdx }: { initialIdx: string }) {
  const { client } = useAuth(), { t } = useTranslation();
  const [by, setBy] = useState<Lookup['by']>('merchant');
  const [value, setValue] = useState(initialIdx);
  const [query, setQuery] = useState<Lookup | undefined>(initialIdx ? { by: 'merchant', value: initialIdx } : undefined);
  const [merchant, setMerchant] = useState<ManagedMerchantData>();
  const [error, setError] = useState<unknown>();
  const [saving, setSaving] = useState(false);
  const [settlements, setSettlements] = useState(false);

  useEffect(() => {
    if (!query) return;
    const controller = new AbortController();
    const { signal } = controller;
    void client.request('/merchants/lookup', decodeData<ManagedMerchantData>, { method: 'POST', body: query, signal }).then(
      result => { if (!signal.aborted) setMerchant(result); },
      err => { if (!signal.aborted) setError(err); },
    );
    return () => controller.abort();
  }, [client, query]);

  function lookup(next?: Lookup) {
    setQuery(next);
    setMerchant(undefined);
    setError(undefined);
    setSettlements(false);
  }
  function refresh() {
    if (!merchant) return;
    const idx = merchant.profile.merchantIdx;
    setBy('merchant'); setValue(idx);
    lookup({ by: 'merchant', value: idx });
  }

  const row = merchant?.profile;
  return <section className="desktop-page merchant-dashboard managed-merchants">
    <div className="md-bar"><h1>{t('mmTitle')}</h1><Link to="/merchant-applications">{t('moQueue')}</Link></div>
    <form className="mu-search md-orders" onSubmit={e => {
      e.preventDefault();
      if (!saving && value.trim()) lookup({ by, value: value.trim() });
    }}>
      <label>{t('muFindBy')}<select disabled={saving} value={by} onChange={e => {
        lookup(); setValue(''); setBy(e.target.value as Lookup['by']);
      }}>
        {Object.entries(fields).map(([key, label]) => <option key={key} value={key}>{t(label)}</option>)}
      </select></label>
      <label>{t(fields[by])}<Input autoComplete="off" value={value} disabled={saving} maxLength={254} required
        onChange={e => { lookup(); setValue(e.target.value); }}/></label>
      <Button type="primary" aria-label={t('boSearch')} htmlType="submit" disabled={saving || !value.trim()}
        loading={!!query && !merchant && error === undefined}>{t('boSearch')}</Button>
    </form>
    {error !== undefined && <Failure error={error}/>}
    {merchant && row && <>
      <section className="md-orders">
        <div className="md-bar">
          <h2>{row.details.displayName} <Tag color={row.state === 'active' ? 'green' : 'orange'}>{t('mo_' + row.state)}</Tag></h2>
          <Button disabled={saving} onClick={refresh}>{t('opRefresh')}</Button>
        </div>
        <dl className="mu-details">
          <div><dt>{t('moMerchantId')}</dt><dd>{row.merchantIdx}</dd></div>
          <div><dt>{t('mo_legalName')}</dt><dd>{row.details.legalName}</dd></div>
          <div><dt>{t('moEnterprise')}</dt><dd>{row.enterpriseIdx}</dd></div>
          <div><dt>{t('mmMain')}</dt><dd>{merchant.accountIdx}</dd></div>
          <div><dt>{t('mmEmail')}</dt><dd>{row.accountEmail}</dd></div>
          <div><dt>{t('mmAccountStatus')}</dt><dd>{t(merchant.accountStatus === 'active' ? 'boActive' : 'boDisabled')}</dd></div>
        </dl>
        {row.state === 'paused' && <p className="md-paused">{t('boReason')} · {row.reason}</p>}
        <FundsTotals funds={merchant}/>
        <details className="mm-review">
          <summary>{t('mmReview')}</summary>
          <MerchantReview row={row} onSaved={refresh} onBusy={setSaving}/>
        </details>
      </section>
      <section className="md-orders" aria-label={t('mmHistory')}>
        <div className="md-tabs">
          <button aria-pressed={!settlements} onClick={() => setSettlements(false)}>{t('orList')}</button>
          <button aria-pressed={settlements} onClick={() => setSettlements(true)}>{t('stHistory')}</button>
        </div>
        <History key={String(settlements)} merchantIdx={row.merchantIdx} settlements={settlements}/>
      </section>
    </>}
  </section>;
}

export function ManagedMerchants() {
  const { key, state } = useLocation();
  return <MerchantSearch key={key} initialIdx={state?.merchantIdx ?? ''}/>;
}
