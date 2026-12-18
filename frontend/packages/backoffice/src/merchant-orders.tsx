import { useEffect, useRef, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { Button, Checkbox, Input, QRCode, Space, Table } from 'antd';
import { decodeData, decodeItems } from '@dexwallet/api-client';
import type { CreateMerchantOrderRequest, MerchantOnboardingData, MerchantOrderData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { MerchantTonRefund, MerchantTonUsdtRefund } from './ton-refund';
import { MerchantBaseRefund } from './base-refund';
import { MerchantSolRefund } from './sol-refunds';
import { MerchantRefund } from './balance-refunds';
import { Paging } from './paging';

const path = '/orders';
const detailPath = (no: string) => '/orders/view/' + encodeURIComponent(no);
const methods = ['balance', 'chain', 'combined'] as const;
type Order = MerchantOrderData;
const validNumber = '[A-Za-z0-9][A-Za-z0-9_\\-]{0,63}';

export function MerchantOrders() {
  const { t } = useTranslation(), { client, session } = useAuth(), navigate = useNavigate();
  const [page, setPage] = useState(1), [refresh, setRefresh] = useState(0), [search, setSearch] = useState('');
  const [rows, setRows] = useState<Order[]>(), [error, setError] = useState<unknown>();
  useEffect(() => {
    const c = new AbortController();
    setRows(undefined); setError(undefined);
    void client.request(path + '?page=' + page, decodeItems<Order>(), { signal: c.signal }).then(
      v => { if (!c.signal.aborted) setRows(v); }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, session.generation, refresh, page]);
  return <section className="desktop-page"><h1>{t('orList')}</h1><Space>
    <Link to="/orders/new">{t('orCreate')}</Link><Button onClick={() => setRefresh(n => n + 1)}>{t('opRefresh')}</Button></Space>
    <form className="bo-form" onSubmit={e => { e.preventDefault(); void navigate(detailPath(search)); }}>
      <label>{t('orNo')}<Input required pattern={validNumber} maxLength={64} value={search} onChange={e => setSearch(e.target.value)}/></label>
      <Button htmlType="submit">{t('boSearch')}</Button>
    </form>
    {error !== undefined ? <Failure error={error}/> : !rows ? <p role="status">{t('common:loading')}</p> : <Table rowKey="idx" dataSource={rows} pagination={false}
      locale={{ emptyText: t('orEmpty') }} columns={[
        { title: t('orNo'), render: (_, row) => <Link to={detailPath(row.orderNo)}>{row.orderNo}</Link> },
        { title: t('orTitle'), dataIndex: 'title' }, { title: t('orAmount'), dataIndex: 'amountUsd' },
        { title: t('orState'), render: (_, row) => t('or_' + row.state) },
        { title: t('orExpires'), render: (_, row) => new Date(row.expiresAt).toLocaleString() },
      ]}/>}
    <Paging page={page} count={rows?.length ?? 0} busy={!rows && error === undefined} onPage={setPage}/>
  </section>;
}

export function CreateOrder() {
  const { t } = useTranslation(), { client, session } = useAuth(), navigate = useNavigate();
  const [profile, setProfile] = useState<MerchantOnboardingData>(), [error, setError] = useState<unknown>(), [busy, setBusy] = useState(false);
  const [form, setForm] = useState<CreateMerchantOrderRequest>({ orderNo: '', title: '', amountUsd: '', note: '', validMinutes: 15, methods: ['balance'] });
  useEffect(() => {
    const c = new AbortController();
    void client.request('/onboarding', decodeData<MerchantOnboardingData>, { signal: c.signal }).then(
      v => { if (!c.signal.aborted) setProfile(v); }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, session.generation]);
  async function create() {
    setBusy(true); setError(undefined);
    try {
      const row = await client.request(path, decodeData<Order>, { method: 'POST', body: form });
      await navigate(detailPath(row.orderNo), { replace: true });
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <section className="desktop-page"><Link to={path}>{t('orList')}</Link><h1>{t('orCreate')}</h1>
    {error !== undefined && <Failure error={error}/>}
    {profile?.state === 'active' ? <form className="bo-form" onSubmit={e => { e.preventDefault(); void create(); }}>
      <label>{t('orNo')}<Input required pattern={validNumber} maxLength={64} disabled={busy} value={form.orderNo} onChange={e => setForm({ ...form, orderNo: e.target.value })}/></label>
      <label>{t('orTitle')}<Input required maxLength={120} disabled={busy} value={form.title} onChange={e => setForm({ ...form, title: e.target.value })}/></label>
      <label>{t('orAmount')}<Input required inputMode="decimal" disabled={busy} value={form.amountUsd} onChange={e => setForm({ ...form, amountUsd: e.target.value })}/></label>
      <label>{t('orMinutes')}<Input required type="number" min={1} max={1440} disabled={busy} value={form.validMinutes || ''} onChange={e => setForm({ ...form, validMinutes: Number(e.target.value) })}/></label>
      <label>{t('orNote')}<Input.TextArea maxLength={512} disabled={busy} value={form.note} onChange={e => setForm({ ...form, note: e.target.value })}/></label>
      <fieldset><legend>{t('orMethods')}</legend><Checkbox.Group value={form.methods} disabled={busy}
        options={methods.map(value => ({ value, label: t('or_' + value) }))}
        onChange={values => setForm({ ...form, methods: values.map(String) })}/></fieldset>
      <Button htmlType="submit" type="primary" disabled={busy || !form.methods.length}>{t('orCreate')}</Button>
      {error !== undefined && form.orderNo && <Link to={detailPath(form.orderNo)}>{t('orFindOriginal')}</Link>}
    </form> : profile ? <p>{t('orNotActive')}</p> : error === undefined && <p role="status">{t('common:loading')}</p>}
  </section>;
}

export function MerchantOrderDetail() {
  const { t } = useTranslation(), { client, session } = useAuth(), { orderNo = '' } = useParams();
  const [row, setRow] = useState<Order>(), [error, setError] = useState<unknown>(), [refresh, setRefresh] = useState(0);
  const [closing, setClosing] = useState(false), [busy, setBusy] = useState(false), [copied, setCopied] = useState(false);
  const qr = useRef<HTMLDivElement>(null);
  const endpoint = path + '/' + encodeURIComponent(orderNo);
  useEffect(() => {
    const c = new AbortController();
    setRow(undefined); setError(undefined); setClosing(false); setCopied(false);
    void client.request(endpoint, decodeData<Order>, { signal: c.signal }).then(
      v => { if (!c.signal.aborted) setRow(v); }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, session.generation, endpoint, refresh]);
  useEffect(() => {
    if (row?.state !== 'open') return;
    const id = setTimeout(() => setRefresh(n => n + 1), Math.max(1000, row.expiresAt - Date.now() + 1));
    return () => clearTimeout(id);
  }, [row]);
  async function close() {
    setBusy(true); setError(undefined);
    try { await client.request(endpoint + '/close', decodeData<Order>, { method: 'POST' }); setRefresh(n => n + 1); }
    catch (e) { setError(e); } finally { setBusy(false); }
  }
  function saveCode() {
    const canvas = qr.current?.querySelector('canvas');
    if (!canvas) return;
    const link = document.createElement('a'); link.href = canvas.toDataURL('image/png'); link.download = orderNo + '.png'; link.click();
  }
  return <section className="desktop-page"><Link to={path}>{t('orList')}</Link><h1>{t('orDetail')}</h1>
    <Space><Button onClick={() => setRefresh(n => n + 1)}>{t('opRefresh')}</Button><Link to="/orders/new">{t('orCreate')}</Link></Space>
    {error !== undefined && <Failure error={error}/>}
    {row?.orderNo === orderNo ? <><dl className="merchant-summary">{[
      ['orNo', row.orderNo], ['orPlatform', row.idx], ['orReceipt', row.paymentIdx ?? ''], ['orPaidVia', row.paidMethod && t('or_' + row.paidMethod)], ['orFee', row.feeUsd], ['orState', t('or_' + row.state)], ['orTitle', row.title],
      ['orAmount', row.amountUsd], ['orMethods', row.methods.map(v => t('or_' + v)).join(' / ')],
      ['orExpires', new Date(row.expiresAt).toLocaleString()], ['orNote', row.note],
    ].filter(([, value]) => value).map(([key, value]) => <div key={key}><dt>{t(key!)}</dt><dd>{value}</dd></div>)}</dl>
      {row.state === 'paid' && (row.tonUsdtRefundPreviewAvailable || row.refundTonUsdt
        ? <MerchantTonUsdtRefund key={[row.paymentIdx, row.refundIdx, row.refundState, row.refundFeeCapTon, row.refundFundingCapTon].join('/')} order={row} reload={() => setRefresh(n => n + 1)}/>
        : row.tonRefundPreviewAvailable || row.refundTon
        ? <MerchantTonRefund key={[row.paymentIdx, row.refundIdx, row.refundState, row.refundFeeCapTon].join('/')} order={row} reload={() => setRefresh(n => n + 1)}/>
        : row.baseEthRefundPreviewAvailable || row.baseUsdcRefundPreviewAvailable || row.refundUsdPerEth
        ? <MerchantBaseRefund key={[row.paymentIdx, row.refundIdx, row.refundState, row.refundFeeCapEth].join('/')} order={row} reload={() => setRefresh(n => n + 1)}/>
        : <MerchantSolRefund order={row} reload={() => setRefresh(n => n + 1)}/>)}
      {row.state === 'paid' && <MerchantRefund order={row} reload={() => setRefresh(n => n + 1)}/>}
      {row.state === 'paid' && <Link to={'/webhook?orderNo=' + encodeURIComponent(row.orderNo)}>{t('whHistory')}</Link>}
      {row.state === 'open' && <><div ref={qr}><QRCode value={row.payUrl} type="canvas" size={256} marginSize={4} color="#000" bgColor="#fff"/></div>
        <p><a href={row.payUrl} target="_blank" rel="noreferrer">{t('orCheckout')}</a>
        {row.telegramUrl && <> · <a href={row.telegramUrl} target="_blank" rel="noreferrer">Telegram</a></>}</p>
        <Space wrap><Button onClick={() => void navigator.clipboard.writeText(row.payUrl).then(() => setCopied(true), setError)}>{t(copied ? 'orCopied' : 'orCopy')}</Button>
          <Button onClick={saveCode}>{t('orSaveCode')}</Button><Button onClick={() => setClosing(true)}>{t('orClose')}</Button></Space>
        {closing && <div className="bo-form"><p>{t('orCloseHint')}</p><Space><Button disabled={busy} onClick={() => setClosing(false)}>{t('boCancel')}</Button>
          <Button danger disabled={busy} onClick={() => void close()}>{t('orConfirmClose')}</Button></Space></div>}
      </>}
    </> : error === undefined && <p role="status">{t('common:loading')}</p>}
  </section>;
}
