import { useEffect, useState } from 'react';
import { Button, Input } from 'antd';
import { decodeData } from '@dexwallet/api-client';
import type { ChangeMerchantCredentialRequest, MerchantAPICredentialData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';

const path = '/api-credential';
const publicPEM = /^-----BEGIN PUBLIC KEY-----\s+[a-zA-Z0-9+/=\s]+-----END PUBLIC KEY-----$/;

function CredentialForm({ data, reload }: { data: MerchantAPICredentialData; reload: () => void }) {
  const { client } = useAuth(), { t } = useTranslation();
  const [operation, setOperation] = useState<ChangeMerchantCredentialRequest['operation']>('register');
  const [key, setKey] = useState(''), [reason, setReason] = useState('');
  const [confirmed, setConfirmed] = useState(false), [privatePasted, setPrivatePasted] = useState(false);
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const active = data.state === 'active';
  const valid = reason.trim() && (operation === 'revoke' || publicPEM.test(key.trim())) && (!active || confirmed);
  async function save() {
    setBusy(true); setError(undefined);
    try {
      const body: ChangeMerchantCredentialRequest = { merchantIdx: data.merchantIdx, expectedVersion: data.version, operation, reason };
      if (operation === 'register') body.publicKey = key.trim();
      await client.request(path, decodeData<MerchantAPICredentialData>, { method: 'POST', body });
      reload();
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <form className="bo-form" onSubmit={e => { e.preventDefault(); if (valid) void save(); }}>
    {active && <label>{t('mcAction')}<select disabled={busy} value={operation} onChange={e => {
      setOperation(e.target.value === 'revoke' ? 'revoke' : 'register'); setConfirmed(false); setKey(''); setPrivatePasted(false);
    }}><option value="register">{t('mcRotate')}</option><option value="revoke">{t('mcRevoke')}</option></select></label>}
    {operation === 'register' && <>
      <label>{t('mcPublicKey')}<Input.TextArea required rows={4} maxLength={1024} disabled={busy} value={key} spellCheck={false} onChange={e => {
        const value = e.target.value, privateKey = value.includes('PRIVATE KEY');
        setPrivatePasted(privateKey); setKey(privateKey ? '' : value); setConfirmed(false);
      }}/></label>
      <p>{t('mcKeyHelp')}</p>
      {(privatePasted || (key && !publicPEM.test(key.trim()))) && <p role="alert">{t('mcInvalidKey')}</p>}
    </>}
    <label>{t('boReason')}<Input required maxLength={512} disabled={busy} value={reason} onChange={e => setReason(e.target.value)}/></label>
    {active && <label><input type="checkbox" checked={confirmed} disabled={busy} onChange={e => setConfirmed(e.target.checked)}/> {t('mcConfirm', { version: data.version })}</label>}
    <Button htmlType="submit" type="primary" danger={operation === 'revoke'} disabled={busy || !valid}>
      {t(operation === 'revoke' ? 'mcRevoke' : active ? 'mcRotate' : 'mcRegister')}
    </Button>
    {error !== undefined && <><Failure error={error}/><p>{t('mcReload')}</p></>}
  </form>;
}

export function MerchantCredential() {
  const { client, session } = useAuth(), { t } = useTranslation();
  const [data, setData] = useState<MerchantAPICredentialData>(), [error, setError] = useState<unknown>();
  const [refresh, setRefresh] = useState(0);
  useEffect(() => {
    const c = new AbortController();
    setData(undefined); setError(undefined);
    void client.request(path, decodeData<MerchantAPICredentialData>, { signal: c.signal }).then(
      row => { if (!c.signal.aborted) setData(row); }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, session.generation, refresh]);
  const reload = () => setRefresh(n => n + 1);
  return <section className="desktop-page"><h1>{t('mcTitle')}</h1><Button onClick={reload}>{t('opRefresh')}</Button>
    {error !== undefined ? <Failure error={error}/> : !data ? <p role="status">{t('common:loading')}</p> : <>
      <dl className="merchant-summary">
        <dt>{t('mcStatus')}</dt><dd>{t('mc_' + data.state)}</dd>
        {data.merchantIdx && <><dt>{t('moMerchantId')}</dt><dd>{data.merchantIdx}</dd></>}
        {data.version > 0 && <><dt>{t('opRevision')}</dt><dd>{data.version}</dd></>}
        {data.fingerprint && <><dt>{t('mcFingerprint')}</dt><dd>{data.fingerprint}</dd></>}
        {data.canManage && <><dt>{t('mcAudience')}</dt><dd>{data.audience}</dd></>}
      </dl>
      {data.canManage ? <><CredentialForm key={data.merchantIdx + '/' + data.version} data={data} reload={reload}/>
        <details><summary>{t('mcIntegration')}</summary>
          <p>{t('mcSampleHelp')}</p>
          <a href={import.meta.env.BASE_URL + 'merchant_api_check.mjs'} download="merchant_api_check.mjs">{t('mcDownload')}</a>
          {data.state === 'active' && <pre><code>{`node merchant_api_check.mjs "$API_ORIGIN" ${data.merchantIdx} ${data.version} ${data.audience} private.pem`}</code></pre>}
        </details></> : <p>{t('mcNeedsApproval')}</p>}
    </>}
  </section>;
}
