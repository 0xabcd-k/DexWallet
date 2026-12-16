import { useEffect, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { Button, Input, Popconfirm, Space, Table } from 'antd';
import { decodeData, decodeItems } from '@dexwallet/api-client';
import type { MerchantAttemptData, MerchantDeliveryData, MerchantWebhookCommand, MerchantWebhookData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { Paging } from './paging';

const path = '/webhook';
const date = (v: number) => v ? new Date(v).toLocaleString() : '—';

function Attempts({ eventIdx }: { eventIdx: string }) {
  const { client } = useAuth(), { t } = useTranslation();
  const [page, setPage] = useState(1), [rows, setRows] = useState<MerchantAttemptData[]>(), [error, setError] = useState<unknown>();
  useEffect(() => {
    const c = new AbortController();
    setRows(undefined); setError(undefined);
    void client.request(path + '/attempts?eventIdx=' + encodeURIComponent(eventIdx) + '&page=' + page, decodeItems<MerchantAttemptData>(), { signal: c.signal })
      .then(v => { if (!c.signal.aborted) setRows(v); }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, page, eventIdx]);
  return <>
    {error !== undefined ? <Failure error={error}/> : <Table size="small" loading={!rows} rowKey="attempt" pagination={false} dataSource={rows} columns={[
      { title: '#', dataIndex: 'attempt' }, { title: t('whVersion'), dataIndex: 'endpointVersion' },
      { title: t('whStarted'), dataIndex: 'startedAt', render: date }, { title: t('whFinished'), dataIndex: 'finishedAt', render: date },
      { title: t('whOutcome'), render: (_, r) => t('wh_' + r.outcome) }, { title: 'HTTP', render: (_, r) => r.httpStatus || '—' },
    ]}/>}
    <Paging page={page} count={rows?.length ?? 0} busy={!rows && error === undefined} onPage={setPage}/>
  </>;
}

export function MerchantWebhook() {
  const { client, session } = useAuth(), { t } = useTranslation(), [params] = useSearchParams();
  const orderNo = params.get('orderNo') ?? '';
  const [page, setPage] = useState(1), [refresh, reload] = useState(0);
  const [data, setData] = useState<MerchantWebhookData>(), [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const [url, setUrl] = useState(''), [reason, setReason] = useState(''), [notice, setNotice] = useState('');
  useEffect(() => {
    const c = new AbortController();
    setData(undefined); setError(undefined);
    void client.request(path + '?page=' + page + '&orderNo=' + encodeURIComponent(orderNo), decodeData<MerchantWebhookData>, { signal: c.signal })
      .then(v => { if (!c.signal.aborted) { setData(v); setUrl(v.endpoint); setReason(''); } }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, session.generation, page, refresh, orderNo]);

  async function change(operation: MerchantWebhookCommand['operation'], row?: MerchantDeliveryData) {
    if (busy || !data || !reason.trim()) return;
    const body: MerchantWebhookCommand = { merchantIdx: data.merchantIdx, expectedVersion: data.version, operation, reason };
    if (operation === 'save') body.endpoint = url.trim();
    if (row) { body.eventIdx = row.eventIdx; body.expectedAttempts = row.attempts; }
    setBusy(true); setNotice(''); setError(undefined);
    try {
      await client.request(path, decodeData<MerchantWebhookData>, { method: 'POST', body });
      setNotice(operation === 'save' || operation === 'disable' ? 'boSaved' : 'whQueued');
      reload(n => n + 1);
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  const ready = !busy && !!reason.trim(), saved = !!data?.endpoint && data.endpoint === url.trim();
  return <section className="desktop-page">
    <h1>{t('whTitle')}</h1>
    <Space wrap><Button disabled={busy} onClick={() => { setNotice(''); reload(n => n + 1); }}>{t('opRefresh')}</Button>
      <a href={import.meta.env.BASE_URL + 'merchant_webhook.mjs'} download="merchant_webhook.mjs">{t('whSample')}</a>
      <Link to="/api-credential">{t('mcTitle')}</Link>
    </Space>
    {notice && <p role="status">{t(notice)}</p>}
    {error !== undefined && <Failure error={error}/>}
    {data ? <>
      {!data.available && <p role="alert">{t('whOff')}</p>}
      <dl className="merchant-summary">{[
        ['whMerchant', data.merchantIdx], ['whVersion', String(data.version)], ['whEndpoint', data.endpoint || t('whNone')],
        ['whAudience', data.audience], ['whKey', data.publicKey],
      ].map(([key, v]) => v && <div key={key}><dt>{t(key!)}</dt><dd>{v}</dd></div>)}</dl>
      <div className="bo-form">
        <p>{t('whHint')}</p>
        <label>{t('whEndpoint')}<Input disabled={busy || !data.available} maxLength={512} value={url} onChange={e => setUrl(e.target.value)}/></label>
        <label>{t('boReason')}<Input disabled={busy} maxLength={512} value={reason} onChange={e => setReason(e.target.value)}/></label>
        <Space wrap>
          <Button type="primary" disabled={!ready || !data.available || !url.trim() || saved} onClick={() => void change('save')}>{t('boSave')}</Button>
          <Button disabled={!ready || !data.available || !saved} onClick={() => void change('test')}>{t('whTest')}</Button>
          <Button danger disabled={!ready || !data.endpoint} onClick={() => void change('disable')}>{t('boDisable')}</Button>
        </Space>
      </div>
      <h2>{t('whHistory')}</h2>
      {orderNo && <p>{orderNo} · <Link to={path} onClick={() => setPage(1)}>{t('whAll')}</Link></p>}
      <Table rowKey="eventIdx" pagination={false} dataSource={data.items} scroll={{ x: 900 }} locale={{ emptyText: t('whEmpty') }}
        expandable={{ rowExpandable: r => r.attempts > 0, expandedRowRender: r => <Attempts eventIdx={r.eventIdx}/>,
          expandIcon: ({ expanded, onExpand, record }) => record.attempts > 0 && <Button type="link" size="small" aria-expanded={expanded}
            onClick={e => onExpand(record, e)}>{t('whDetails')}</Button> }}
        columns={[
          { title: t('orNo'), render: (_, r) => r.orderNo ? <Link to={'/orders/view/' + encodeURIComponent(r.orderNo)}>{r.orderNo}</Link> : t('whTestName') },
          { title: t('whType'), render: (_, r) => t(r.eventType === 'payment.refunded' ? 'rf_refunded' : r.orderNo ? 'or_paid' : 'whTestName') },
          { title: t('whEvent'), dataIndex: 'eventIdx' }, { title: t('whVersion'), dataIndex: 'endpointVersion' },
          { title: t('whCreated'), dataIndex: 'createdAt', render: date }, { title: t('whAttempts'), dataIndex: 'attempts' },
          { title: t('whResult'), render: (_, r) => <>{t('wh_' + r.state)}
            {r.lastOutcome && r.lastOutcome !== r.state && <div>{t('wh_' + r.lastOutcome)} {r.httpStatus || ''}</div>}</> },
          { title: t('whDue'), dataIndex: 'dueAt', render: date },
          { render: (_, r) => r.state === 'attention' && <Popconfirm title={t('whConfirm')} description={data.endpoint}
            okText={t('whRetry')} cancelText={t('boCancel')} onConfirm={() => change('retry', r)}>
            <Button disabled={!ready || !data.available || !saved}>{t('whRetry')}</Button>
          </Popconfirm> },
        ]}/>
      <Paging page={page} count={data.items.length} busy={busy} onPage={setPage}/>
    </> : error === undefined && <p role="status">{t('common:loading')}</p>}
  </section>;
}
