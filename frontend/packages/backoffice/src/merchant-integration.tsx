import { useEffect, useState } from 'react';
import { Button, Tabs } from 'antd';
import { Link } from 'react-router';
import { decodeData } from '@dexwallet/api-client';
import type { CreateMerchantOrderRequest, MerchantIntegrationData, SettlementAddressVersion } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { apiCheckCommand } from './merchant-examples';
import { utcTime } from './order-list';

function Example({ label, value }: { label: string; value: string }) {
  const { t } = useTranslation();
  const [result, setResult] = useState<'copied' | 'manual'>();
  async function copy() {
    try {
      await navigator.clipboard.writeText(value);
      setResult('copied');
    } catch { setResult('manual'); }
  }
  return <div className="mi-example">
    <div><strong>{label}</strong>
      <Button size="small" onClick={() => void copy()}>{t('miCopy')}</Button>
    </div>
    <pre><code>{value}</code></pre>
    {result && <span role="status">{t(result === 'copied' ? 'orCopied' : 'miManual')}</span>}
  </div>;
}

function Examples({ data }: { data: MerchantIntegrationData }) {
  const { t, i18n } = useTranslation();
  const { credential, webhook } = data;
  const command = credential.state === 'active' ? apiCheckCommand(credential) : '';
  const order: CreateMerchantOrderRequest = {
    orderNo: 'books-12', title: t('miItem'), amountUsd: '12.50', validMinutes: 15, methods: ['balance'],
  };
  const expected = { merchantIdx: credential.merchantIdx, audience: webhook.audience, publicKey: webhook.publicKey };
  return <section className="mi-guide">
    <h2>{t('miGuide')}</h2>
    <Tabs key={i18n.resolvedLanguage} items={[
      { key: 'check', label: t('miIdentity'), children: <>
        <p>{t('mcSampleHelp')} {t('miKeyHelp')}</p>
        <a href={import.meta.env.BASE_URL + 'merchant_api_check.mjs'} download="merchant_api_check.mjs">{t('mcDownload')}</a>
        {command ? <>
          <Example label="POST /v1/merchant-api/identity" value={command}/>
          <Example label="GET /v1/merchant-api/orders/:orderNo" value={command + ' ' + order.orderNo}/>
        </> : <p><Link to="/api-credential">{t('miNeedKey')}</Link></p>}
      </> },
      { key: 'order', label: t('miOrder'), children: <>
        <p>{t('miRequest')}</p>
        <Example label="POST /v1/merchant-api/orders" value={JSON.stringify(order, null, 2)}/>
        <p>{t('miRepeat')}</p>
        <code>POST /v1/merchant-api/orders/:orderNo/close</code>
      </> },
      { key: 'webhook', label: t('miVerify'), children: <>
        {webhook.available && webhook.publicKey && webhook.audience ? <>
          <p>{t('miVerifyHelp')}</p>
          <Example label="verifyWebhook(raw, headers, expected)" value={JSON.stringify(expected, null, 2)}/>
        </> : <p>{t('whOff')}</p>}
        <p><a href={import.meta.env.BASE_URL + 'merchant_webhook.mjs'} download="merchant_webhook.mjs">{t('whSample')}</a></p>
      </> },
    ]}/>
  </section>;
}

function Address({ row }: { row: SettlementAddressVersion }) {
  const { t } = useTranslation();
  return <div className="mi-address">
    <strong>{t('opRevision')} {row.version} · {t('sa_' + row.state)}</strong>
    <div>{row.assetId.startsWith(row.network + ':') ? row.assetId : row.network + ' · ' + row.assetId}</div>
    <code>{row.address}</code>
    {row.reason && <p>{row.reason}</p>}
  </div>;
}

function Configuration({ data }: { data: MerchantIntegrationData }) {
  const { t } = useTranslation();
  const { credential, webhook } = data;
  const current = data.addresses.find(v => v.version === data.currentVersion);
  const latest = data.addresses.find(v => v.version === data.latestVersion);
  return <>
    <div className="mi-grid">
      <section>
        <h2><Link to="/api-credential">{t('mcTitle')}</Link></h2>
        <strong>{t('mc_' + credential.state)}</strong>
        {credential.version > 0 && <> · {t('opRevision')} {credential.version}</>}
        {credential.fingerprint && <><h3>{t('mcFingerprint')}</h3><code>{credential.fingerprint}</code></>}
        <h3>{t('mcAudience')}</h3><code>{credential.audience}</code>
        <p>{t('miOptional')}</p>
      </section>
      <section>
        <h2><Link to="/webhook">{t('whTitle')}</Link></h2>
        <strong>{t(!webhook.available ? 'miOff' : webhook.endpoint ? 'miConfigured' : 'whNone')}</strong>
        {webhook.version > 0 && <> · {t('whVersion')} {webhook.version}</>}
        {webhook.endpoint && <>
          <h3>{t('whEndpoint')}</h3><code>{webhook.endpoint}</code>
          <h3>{t('miLastTest')}</h3>
          <span>{t(webhook.testState === 'none' ? 'miUntested' : 'wh_' + webhook.testState)}</span>
          {webhook.testCreatedAt > 0 && <div className="bo-order-sub">{utcTime(webhook.testCreatedAt)}</div>}
        </>}
        <p>{t(webhook.available ? 'miTestHelp' : 'whOff')}</p>
      </section>
      <section>
        <h2><Link to="/settlement-addresses">{t('saTitle')}</Link></h2>
        {current ? <><h3>{t('saEffective')}</h3><Address row={current}/></> : <p>{t('saNoCurrent')}</p>}
        {latest && latest.version !== data.currentVersion && <><h3>{t('saLatest')}</h3><Address row={latest}/></>}
        <p>{t('miExisting')}</p>
      </section>
    </div>
    <section className="mi-methods">
      <h2>{t('miMethods')}</h2>
      <dl>
        <dt>{t('or_balance')}</dt>
        <dd>{t(data.balancePaymentsEnabled ? 'miBalance' : 'miUnavailable')}</dd>
        <dt>{t('or_chain')}</dt><dd>{t('miChain')}</dd>
        <dt>{t('or_combined')}</dt><dd>{t('miCombined')}</dd>
      </dl>
    </section>
    <Examples data={data}/>
  </>;
}

export function MerchantIntegration() {
  const { client, session } = useAuth(), { t } = useTranslation();
  const [data, setData] = useState<MerchantIntegrationData>(), [error, setError] = useState<unknown>();
  const [refresh, setRefresh] = useState(0);
  useEffect(() => {
    const c = new AbortController();
    setData(undefined); setError(undefined);
    void client.request('/integration', decodeData<MerchantIntegrationData>, { signal: c.signal }).then(
      v => { if (!c.signal.aborted) setData(v); }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, session.generation, refresh]);
  const approved = data?.state === 'active' || data?.state === 'paused';
  return <section className="merchant-dashboard merchant-integration">
    <header className="md-bar">
      <div>
        <h1>{t('miTitle')}{approved && <span data-paused={data.state === 'paused'}>{t('mo_' + data.state)}</span>}</h1>
        {approved && <div className="md-meta">
          <Link to="/onboarding">{data.displayName}</Link>
          <span>{t('moMerchantId')} {data.credential.merchantIdx}</span>
        </div>}
      </div>
      <Button disabled={!data && error === undefined} onClick={() => setRefresh(n => n + 1)}>{t('opRefresh')}</Button>
    </header>
    {error !== undefined ? <Failure error={error}/> : !data ? <p role="status">{t('common:loading')}</p> :
      !approved ? <section className="md-empty">
        <h2>{t('mo_' + data.state)}</h2>
        {data.reason && <p>{data.reason}</p>}
        <Link to="/onboarding">{t('mdProfile')}</Link>
      </section> : <>
        {data.state === 'paused' && <div className="md-paused" role="status">{t('miPaused')} {data.reason}</div>}
        <Configuration data={data}/>
      </>}
  </section>;
}
