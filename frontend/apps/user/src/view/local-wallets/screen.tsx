import { useLayoutEffect, useRef, type ReactNode } from 'react';
import { Link, useLocation } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import { safeDestination, safeReturn } from '../../app/navigation';
import backIcon from '../tasks/icons/back.svg';
import './style.less';

interface ScreenProps {
  title: string;
  back?: (() => void) | undefined;
  busy?: boolean;
  children: ReactNode;
}

export function WalletScreen({ title, back, busy, children }: ScreenProps) {
  const { t } = useTranslation();
  const { state } = useLocation();
  const content = useRef<HTMLElement>(null);
  useLayoutEffect(() => { if (content.current) content.current.scrollTop = 0; }, [title]);
  const settings = typeof state?.from === 'string' && state.from.split('?')[0] === '/settings';
  const destination = settings ? safeDestination(state.from) : safeReturn(state);
  const source = settings ? state.settingsSource : destination === '/local-wallets' ? state?.walletSource : state?.returnState;
  const icon = <img src={backIcon} alt=""/>;
  return <>
    <header className="wallet-subheader account-heading">
      {back ? <button type="button" data-wallet-back disabled={busy} aria-label={t('back')} onClick={back}>{icon}</button>
        : <Link to={destination} state={source} replace data-wallet-back aria-label={t('back')}>{icon}</Link>}
      <h1>{title}</h1>
    </header>
    <main ref={content} className="identity-screen wallet-screen">{children}</main>
  </>;
}
