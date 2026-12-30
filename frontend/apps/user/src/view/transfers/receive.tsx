import { lazy, Suspense, useEffect, useState, type ReactNode } from 'react';
import { Button, Tabs } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { ReceiveCodeData } from '@dexwallet/api-contract/platform';
import { getReceiveCode } from '../../api/transfers';
import { Failure, useAuth } from '../../auth/context';
import { appDownloadPath } from './app-download';
import { Link, Navigate, useLocation, useSearchParams } from 'react-router';
import './style.less';
const NativeReceive = import.meta.env.NATIVE_APP ? lazy(() => import('../chain-transfer/receive')) : undefined;
export default function Receive() {
  const { t } = useTranslation(), { launch, session } = useAuth(), [params, setParams] = useSearchParams();
  const location = useLocation();
  const tab = params.get('tab') === 'chain' ? 'chain' : 'balance';
  function selectTab(key: string) {
    const next = new URLSearchParams(params);
    if (key === 'chain') next.set('tab', 'chain');
    else next.delete('tab');
    setParams(next, { state: location.state });
  }
  if (!NativeReceive && launch.mode === 'telegram') {
    if (tab === 'chain') return <Navigate replace to={appDownloadPath} state={{ from: '/receive' }}/>;
    return <section className="transfer-page"><h1>{t('receiveBalance')}</h1><BalanceReceive/>
      <Link to={appDownloadPath} state={{ from: '/receive' }}>{t('receiveChainInApp')}</Link>
    </section>;
  }
  const tabs = <Tabs activeKey={tab} onChange={selectTab}><Tabs.Tab title={t('receiveBalance')} key="balance"/><Tabs.Tab title={t('receiveChain')} key="chain"/></Tabs>;
  return <section className="transfer-page"><h1>{t('receive')}</h1>{tab === 'balance' ? <BalanceReceive tabs={tabs}/> : NativeReceive ? <Suspense fallback={<p role="status">{t('common:loading')}</p>}><NativeReceive key={session.generation} tabs={tabs}/></Suspense> : <>{tabs}<p>{t('chainPending')}</p></>}</section>;
}
function BalanceReceive({ tabs }: { tabs?: ReactNode }) {
  const { t } = useTranslation(); const { launch, session } = useAuth();
  const [data, setData] = useState<ReceiveCodeData>(); const [image, setImage] = useState('');
  const [error, setError] = useState<unknown>(); const [copied, setCopied] = useState(false); const [revision, setRevision] = useState(0);
  useEffect(() => {
    const controller = new AbortController(); let active = true;
    setError(undefined); setData(undefined); setImage('');
    void getReceiveCode(controller.signal).then(async result => {
      const { toDataURL } = await import('qrcode');
      const link = launch.mode === 'telegram' && result.telegramUrl ? result.telegramUrl : result.url;
      const png = await toDataURL(link, { errorCorrectionLevel: 'M', width: 320, margin: 4 });
      if (active) { setData(result); setImage(png); }
    }).catch(e => { if (active) setError(e); });
    return () => { active = false; controller.abort(); };
  }, [session.generation, revision, launch.mode]);
  const link = data && (launch.mode === 'telegram' && data.telegramUrl ? data.telegramUrl : data.url);
  return <>
    {image && <img className="receive-qr" src={image} alt={t('receiveQR')} />}
    {data && <><p>{data.user.nickname || t('defaultNickname')}</p><p className="transfer-idx">{data.user.idx}</p></>}
    {tabs}<p>{t('personalCodeNote')}</p>
      {link && <><label>{t('receiveLink')}<input readOnly value={link} onFocus={e => e.target.select()} /></label><Button onClick={() => { void navigator.clipboard.writeText(link).then(() => setCopied(true), setError); }}>{t(copied ? 'copied' : 'copyLink')}</Button></>}

    <p><Link to="/records?kind=usd_balance&direction=in&source=receive">{t('recordsReceived')}</Link></p>
    {error ? <><Failure error={error} /><Button onClick={() => setRevision(n => n + 1)}>{t('common:retry')}</Button></> : !data && <p role="status">{t('common:loading')}</p>}
  </>;
}
