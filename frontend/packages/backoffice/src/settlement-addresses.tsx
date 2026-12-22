import { QueueBack, useQueueFocus } from './queue-focus';
import { useEffect, useState } from 'react';
import { Button, Input, Space } from 'antd';
import { decodeData, decodeItems } from '@dexwallet/api-client';
import type { MerchantSettlementAddressesData, ReviewSettlementAddressRequest, SettlementAddressVersion, SubmitSettlementAddressRequest } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { Paging } from './paging';

type Version = SettlementAddressVersion;
const path = '/settlement-addresses';

function AddressDetails({ row }: { row: Version }) {
  const { t } = useTranslation();
  return <dl className="merchant-summary">
    <dt>{t('opRevision')}</dt><dd>{row.version}</dd>
    <dt>{t('saNetwork')}</dt><dd>{row.network}</dd>
    <dt>{t('saAsset')}</dt><dd>{row.assetId}</dd>
    <dt>{t('saAddress')}</dt><dd>{row.address}</dd>
    <dt>{t('saReviewStatus')}</dt><dd>{t('sa_' + row.state)}</dd>
    {row.reason && <><dt>{t('boReason')}</dt><dd>{row.reason}</dd></>}
  </dl>;
}

function AddressForm({ data, reload }: { data: MerchantSettlementAddressesData; reload: () => void }) {
  const { t } = useTranslation(), { client } = useAuth();
  const [network, setNetwork] = useState(''), [asset, setAsset] = useState(''), [address, setAddress] = useState('');
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  async function submit() {
    setBusy(true); setError(undefined);
    try {
      await client.request(path, decodeData<Version>, { method: 'POST', body: {
        merchantIdx: data.merchantIdx, expectedVersion: data.latestVersion, network, assetId: asset, address: address.trim(),
      } satisfies SubmitSettlementAddressRequest });
      reload();
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <form className="bo-form" onSubmit={e => { e.preventDefault(); void submit(); }}>
    <h2>{t('saNew')}</h2>
    <label>{t('saNetwork')}<select required disabled={busy} value={network} onChange={e => {
      setNetwork(e.target.value); setAsset(''); setAddress('');
    }}><option value="">{t('saChooseNetwork')}</option>
      {[...new Set(data.assets.map(x => x.network))].map(n => <option key={n}>{n}</option>)}</select></label>
    <label>{t('saAsset')}<select required disabled={busy || !network} value={asset} onChange={e => setAsset(e.target.value)}>
      <option value="">{t('saChooseAsset')}</option>
      {data.assets.filter(x => x.network === network).map(x => <option key={x.assetId} value={x.assetId}>{x.symbol} · {x.assetId}</option>)}</select></label>
    <label>{t('saAddress')}<Input required maxLength={128} disabled={busy} value={address} onChange={e => setAddress(e.target.value)}/></label>
    <Button type="primary" htmlType="submit" disabled={busy || !asset || !address.trim()}>{t('saSubmit')}</Button>
    {error !== undefined && <Failure error={error}/>}
  </form>;
}

function AddressHistory({ latest }: { latest: number }) {
  const { client } = useAuth(), { t } = useTranslation();
  const [version, setVersion] = useState('1'), [row, setRow] = useState<Version>();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  async function lookup() {
    setBusy(true); setRow(undefined); setError(undefined);
    try { setRow(await client.request(path + '/' + version, decodeData<Version>)); }
    catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <form className="bo-form" onSubmit={e => { e.preventDefault(); void lookup(); }}>
    <label>{t('saHistory')}<Input required type="number" min={1} max={latest} step={1} disabled={busy} value={version}
      onChange={e => { setVersion(e.target.value); setRow(undefined); setError(undefined); }}/></label>
    <Button htmlType="submit" disabled={busy}>{t('boSearch')}</Button>
    {row && <AddressDetails row={row}/>}
    {error !== undefined && <Failure error={error}/>}
  </form>;
}

export function MerchantSettlementAddresses() {
  const { client, session } = useAuth(), { t } = useTranslation();
  const [data, setData] = useState<MerchantSettlementAddressesData>(), [error, setError] = useState<unknown>();
  const [refresh, setRefresh] = useState(0);
  useEffect(() => {
    const c = new AbortController();
    setData(undefined); setError(undefined);
    void client.request(path, decodeData<MerchantSettlementAddressesData>, { signal: c.signal }).then(
      v => { if (!c.signal.aborted) setData(v); }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, session.generation, refresh]);
  const reload = () => setRefresh(n => n + 1);
  const current = data?.versions.find(v => v.version === data.currentVersion);
  const latest = data?.versions.find(v => v.version === data.latestVersion);
  return <section className="desktop-page"><h1>{t('saTitle')}</h1>
    <Button onClick={reload}>{t('opRefresh')}</Button>
    {error !== undefined ? <Failure error={error}/> : !data ? <p role="status">{t('common:loading')}</p> : <>
      <h2>{t('saEffective')}</h2>{current ? <AddressDetails row={current}/> : <p>{t('saNoCurrent')}</p>}
      {latest && latest.version !== current?.version && <><h2>{t('saLatest')}</h2><AddressDetails row={latest}/></>}
      {data.canSubmit ? <AddressForm data={data} reload={reload}/> : !latest && <p>{t('saNeedsApproval')}</p>}
      {data.latestVersion > 1 && <AddressHistory latest={data.latestVersion}/>}
    </>}
  </section>;
}

function AddressReview({ row, reload }: { row: Version; reload: () => void }) {
  const { client } = useAuth(), { t } = useTranslation();
  const [reason, setReason] = useState(''), [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  async function review(decision: ReviewSettlementAddressRequest['decision']) {
    setBusy(true); setError(undefined);
    try {
      await client.request(path + '/' + encodeURIComponent(row.merchantIdx) + '/' + row.version + '/review', decodeData<Version>,
        { method: 'POST', body: { decision, reason } satisfies ReviewSettlementAddressRequest });
      reload();
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <article className="bo-form"><h2>{t('moMerchantId')} {row.merchantIdx}</h2><AddressDetails row={row}/>
    <label>{t('moReviewReason')}<Input.TextArea required maxLength={512} disabled={busy} value={reason} onChange={e => setReason(e.target.value)}/></label>
    <Space><Button disabled={busy || !reason.trim()} onClick={() => void review('approve')}>{t('saApprove')}</Button>
      <Button disabled={busy || !reason.trim()} onClick={() => void review('return')}>{t('mo_return')}</Button></Space>
    {error !== undefined && <Failure error={error}/>}
  </article>;
}

export function SettlementAddressQueue() {
  const { client, session } = useAuth(), { t } = useTranslation();
  const [page, setPage] = useState(1), [refresh, setRefresh] = useState(0);
  const { idx, query } = useQueueFocus(page);
  const [rows, setRows] = useState<Version[]>(), [error, setError] = useState<unknown>();
  useEffect(() => {
    const c = new AbortController();
    setRows(undefined); setError(undefined);
    void client.request(path + query, decodeItems<Version>(), { signal: c.signal }).then(
      v => { if (!c.signal.aborted) setRows(v); }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, session.generation, query, refresh]);
  const reload = () => setRefresh(n => n + 1);
  return <section className="desktop-page"><h1>{t('saQueue')}</h1>{idx && <QueueBack/>}<Button onClick={reload}>{t('opRefresh')}</Button>
    {error !== undefined ? <Failure error={error}/> : !rows ? <p role="status">{t('common:loading')}</p> :
      rows.length ? rows.map(row => <AddressReview key={row.merchantIdx + '/' + row.version} row={row} reload={reload}/>) : <p>{t('saEmptyQueue')}</p>}
    {!idx && <Paging page={page} count={rows?.length ?? 0} busy={!rows && !error} onPage={setPage}/>}
  </section>;
}
