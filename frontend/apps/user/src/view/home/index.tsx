import { useLayoutEffect, useState, type MutableRefObject } from 'react';
import { Link, useLocation, useOutletContext } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import { useAuth } from '../../auth/context';
import Balances from '../balances';
import { RecentRecords } from '../records';
import { showAppGuide } from '../transfers/app-download';
import { Posters } from './posters';
import '../transfers/style.less';
import './overview.less';

export function HomeBar({ onOverview = false }: { onOverview?: boolean }) {
  const { t } = useTranslation();
  return <nav className="home-bar" aria-label={t('navigation')}>
    <svg className="home-rise" viewBox="0 0 132 25" aria-hidden="true">
      <path d="M0 25C29 25 31 1 66 1s37 24 66 24" />
    </svg>
    <Link to="/wallet" replace state={{ home: true }} aria-label={t('goHome')} onClick={event => {
      if (!onOverview || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
      event.preventDefault();
      window.scrollTo(0, 0);
    }}>
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 10 12 3l9 7v9a2 2 0 0 1-2 2h-4v-7H9v7H5a2 2 0 0 1-2-2Z"/></svg>
    </Link>
  </nav>;
}

const shortcuts = [
  { name: 'tasks', path: 'M8 5H6a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7a2 2 0 0 0-2-2h-2M9 3h6a1 1 0 0 1 1 1v3H8V4a1 1 0 0 1 1-1Zm-1 11 3 3 5-6' },
  { name: 'receive', path: 'M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h2v2h-2zM21 14v3m-7 4h3m3-1h1v1h-1z' },
  { name: 'pay', path: 'M3 9V5a2 2 0 0 1 2-2h4m6 0h4a2 2 0 0 1 2 2v4m0 6v4a2 2 0 0 1-2 2h-4m-6 0H5a2 2 0 0 1-2-2v-4m-1-3h20M8 7v1m4-1v1m4-1v1' },
];

export interface WalletVisit {
  generation: string;
  masked: boolean;
  top: number;
  poster: number;
}

export function WalletOverview() {
  const { session } = useAuth();
  return <Overview key={session.generation} generation={session.generation} />;
}

function Overview({ generation }: { generation: string }) {
  const visit = useOutletContext<MutableRefObject<WalletVisit | undefined>>();
  const { state } = useLocation();
  const { t } = useTranslation();
  const [previous] = useState(() => visit.current?.generation === generation ? visit.current : undefined);
  const [masked, setMasked] = useState(previous?.masked ?? false);
  const [poster, setPoster] = useState(previous?.poster ?? 0);
  useLayoutEffect(() => {
    window.scrollTo(0, state?.home ? 0 : previous?.top ?? 0);
  }, [previous, state]);
  useLayoutEffect(() => () => {
    visit.current = { generation, masked, poster, top: window.scrollY };
  }, [generation, masked, poster, visit]);

  const assets = <>
    <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m12 2 10 5-10 5L2 7zm-10 10 10 5 10-5M2 17l10 5 10-5" /></svg>
    {t('chainAssets')}
    <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m9 5 7 7-7 7" /></svg>
  </>;
  return <main className="wallet-overview">
    <header><h1><svg viewBox="0 0 32 32" aria-hidden="true">
      <path fill="currentColor" d="M2 3h14a13 13 0 0 1 0 26H2l5-7h9a6 6 0 1 0 0-12H7Z"/>
      <path fill="currentColor" d="m2 11 10 5-10 5Z"/>
    </svg>DexWallet</h1>
      <Link to="/settings" state={{ from: '/wallet' }} aria-label={t('common:settings')}>
        <svg viewBox="0 0 24 24" aria-hidden="true">
          <path d="m9 5 1-3h4l1 3 2 1 3-.4 2 3.5-2 2v2l2 2-2 3.5-3-.5-2 1-1 3h-4l-1-3-2-1-3 .5-2-3.5 2-2v-2l-2-2 2-3.5 3 .4Z"/>
          <circle cx="12" cy="12" r="3.5"/>
        </svg>
      </Link>
    </header>
    <div className="wallet-shortcuts">
      {shortcuts.map(({ name, path }) => <Link key={name} to={`/${name}`}>
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d={path}/></svg>{t(name)}
      </Link>)}
    </div>
    <div className="wallet-balance"><Balances section="wallet" overview={{ masked, toggle: () => setMasked(value => !value) }} /></div>
    <Posters selected={poster} select={setPoster} />
    {import.meta.env.NATIVE_APP
      ? <Link className="wallet-assets" to="/chain-assets">{assets}</Link>
      : <button type="button" className="wallet-assets" onClick={() => void showAppGuide(t, 'wallet')}>{assets}</button>}
    <RecentRecords masked={masked} />
  </main>;
}
