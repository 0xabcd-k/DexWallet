import { lazy, Suspense, useEffect, useState } from 'react';
import { Link, Navigate, useLocation, useSearchParams } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import { getReceiveCode } from '../../api/transfers';
import { useAuth } from '../../auth/context';
import { appDownloadPath, showAppGuide } from './app-download';
import { ReceiveCard } from './receive-card';
import { qrImage, type ReceiveImage } from './receive-image';
import './receive.less';

const NativeReceive = import.meta.env.NATIVE_APP ? lazy(() => import('../chain-transfer/receive')) : undefined;

export default function Receive() {
  const { t } = useTranslation();
  const { launch, session } = useAuth();
  const [params, setParams] = useSearchParams();
  const location = useLocation();
  const chain = params.get('tab') === 'chain';
  if (chain && !NativeReceive) return <Navigate replace to={appDownloadPath} state={{ from: '/receive' }}/>;
  function select(onChain: boolean) {
    if (chain === onChain) return;
    if (!NativeReceive) return void showAppGuide(t, 'receive');
    const next = new URLSearchParams(params);
    if (onChain) next.set('tab', 'chain');
    else next.delete('tab');
    setParams(next, { replace: true, state: location.state });
  }
  const tabs = <div className="receive-tabs" role="tablist" aria-label={t('receive')}>
    <button type="button" role="tab" aria-selected={!chain} onClick={() => select(false)}>{t('receiveBalance')}</button>
    <button type="button" role="tab" aria-selected={chain} onClick={() => select(true)}>{t('receiveChain')}</button>
  </div>;
  return <section className="receive-page" key={session.generation}>
    {chain && NativeReceive
      ? <Suspense fallback={<ReceiveCard tabs={tabs}/>}><NativeReceive tabs={tabs}/></Suspense>
      : <BalanceReceive tabs={tabs} userIdx={session.credential!.idx} telegram={launch.mode === 'telegram'}/>}
    {!chain && <Link className="receive-records" to="/records?kind=usd_balance&direction=in&source=receive"
      state={{ receiveSource: location.state }}>{t('recordsReceived')}<span aria-hidden="true">›</span></Link>}
  </section>;
}

function BalanceReceive({ tabs, userIdx, telegram }: { tabs: React.ReactNode; userIdx: string; telegram: boolean }) {
  const { t } = useTranslation();
  const [result, setResult] = useState<{ nickname: string; image: ReceiveImage }>();
  const [failed, setFailed] = useState(false);
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    void getReceiveCode(userIdx, controller.signal).then(async data => {
      const link = telegram && data.telegramUrl ? data.telegramUrl : data.url;
      const qr = await qrImage(link);
      if (!controller.signal.aborted) setResult({ nickname: data.user.nickname, image: { qr, link } });
    }).catch(() => { if (!controller.signal.aborted) setFailed(true); });
    return () => controller.abort();
  }, [userIdx, telegram, revision]);
  const nickname = result?.nickname || t('defaultNickname');
  return <>
    <ReceiveCard tabs={tabs} telegram={telegram}
      code={result && { ...result.image, title: t('receiveBalance'), name: nickname, detail: t('accountId') + ' · ' + userIdx, alt: t('receiveQR') }}
      failure={failed && t('receiveCodeUnavailable')} retry={() => { setFailed(false); setRevision(n => n + 1); }}>
      {result && <div className="receive-identity">
        <strong dir="auto">{nickname}</strong><span>{t('accountId')} · <bdi>{userIdx}</bdi></span>
      </div>}
    </ReceiveCard>
    <p className="receive-note">{t('personalCodeNote')}</p>
  </>;
}
