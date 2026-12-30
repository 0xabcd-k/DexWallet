import { useEffect, useState } from 'react';
import { Link, useLocation } from 'react-router';
import { formatTime, LanguageControl, useTranslation } from '@dexwallet/i18n';
import { getTransferPolicy } from '../../api/transfers';
import { RequireAuth, useAuth } from '../../auth/context';
import { session } from '../../auth/session';
import { AccountActions, AccountProfile } from '../account';
import IdentitySettings from '../identities';
import { showAppGuide } from '../transfers/app-download';
import { identityResultUnknown } from '../../auth/identity-recovery';
import './style.less';

function WalletSettings() {
  const { t } = useTranslation();
  const location = useLocation();
  const links = [
    ['/local-wallets', 'localWallets', 'settingsLocalBody'],
    ['/wallet-connections', 'nativeWallets', 'settingsConnectedBody'],
    ['/chain-assets', 'chainAssets', 'settingsAssetsBody'],
    ...(import.meta.env.NATIVE_APP ? [
      ['/sol-supplements', 'supplementTitle', 'settingsSupplementBody'],
      ['/sol-surplus', 'surplusTitle', 'settingsSurplusBody'],
    ] as const : []),
  ] as const;
  return <section className="settings-section"><h2>{t('settingsWallets')}</h2>
    {links.map(([path, title, description]) => {
      const label = <><strong>{t(title)}</strong><small>{t(description)}</small></>;
      return import.meta.env.NATIVE_APP
        ? <Link key={path} className="settings-item" to={path}
            state={{ from: location.pathname + location.search, settingsSource: location.state }}>{label}</Link>
        : <button key={path} type="button" className="settings-item" onClick={() => void showAppGuide(t, 'wallet')}>{label}</button>;
    })}
  </section>;
}

// The server reports the end of a replacement restriction, including one
// already in effect at sign-in. Never restart the 24 hours on this device.
function ReplacementStatus() {
  const { t, i18n } = useTranslation();
  const [until, setUntil] = useState('');
  const [failed, setFailed] = useState(false);
  const [revision, refresh] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    setFailed(false);
    void getTransferPolicy(session.capture(), controller.signal).then(policy => {
      if (controller.signal.aborted) return;
      const value = policy.restrictedUntil;
      if (value === '' || Number.isFinite(Date.parse(value))) setUntil(value);
      else setFailed(true);
    }, () => { if (!controller.signal.aborted) setFailed(true); });
    return () => controller.abort();
  }, [revision]);
  useEffect(() => {
    if (!until) return;
    const timer = window.setTimeout(() => setUntil(''), Math.max(0, Date.parse(until) - Date.now()));
    return () => window.clearTimeout(timer);
  }, [until]);
  if (failed) return <div className="settings-warning">
    <p>{t('settingsRestrictionUnavailable')}</p>
    <button type="button" onClick={() => refresh(n => n + 1)}>{t('common:retry')}</button>
  </div>;
  if (!until || Date.parse(until) <= Date.now()) return null;
  return <aside className="settings-warning" role="status">
    <strong>{t('settingsRestricted')}</strong>
    <p>{t('settingsResume')} <time dateTime={until}>{formatTime(Date.parse(until), i18n.resolvedLanguage === 'zh-CN' ? 'zh-CN' : 'en')}</time></p>
    <p>{t('settingsStillAvailable')}</p>
  </aside>;
}

function SignIn() {
  const { t } = useTranslation();
  const { launch } = useAuth();
  const location = useLocation();
  const target = location.pathname + location.search;
  const recovery = identityResultUnknown();
  const guide = recovery && launch.mode === 'telegram';
  return <>
    {recovery && <p role="alert" className="settings-warning">{t('identityUnknown')}</p>}
    {guide && <button type="button" className="settings-item" onClick={() => void showAppGuide(t, 'recovery')}>{t('settingsUseApp')}</button>}
    <Link to={`/login?returnTo=${encodeURIComponent(target)}`} state={{ from: target }}>
      {t(guide ? 'reviewSignIn' : 'signIn')}
    </Link>
  </>;
}

export default function Settings() {
  const { t } = useTranslation(); const auth = useAuth();
  const location = useLocation();
  const accountReady = auth.session.credential && auth.user && !auth.error;
  return <section className="settings-page">
    <h1>{t('common:settings')}</h1>
    <section className="settings-section"><h2>{t('account')}</h2>
      {auth.session.credential ? <RequireAuth><AccountProfile key={auth.session.credential.idx} /></RequireAuth> : <SignIn/>}
      {accountReady && <ReplacementStatus key={auth.session.generation}/>}
    </section>
    <section className="settings-section"><h2>{t('preferences')}</h2><LanguageControl app="user" /></section>
    {accountReady && <>
      <IdentitySettings key={auth.session.credential?.idx}/>
      {(import.meta.env.NATIVE_APP || auth.launch.mode === 'telegram') && <WalletSettings/>}
    </>}
    <section className="settings-section">
      <Link className="settings-item settings-help" to="/settings/help"
        state={{ from: location.pathname + location.search, settingsSource: location.state }}>
        <strong>{t('helpTitle')}</strong>
        <small>{t(import.meta.env.APP_SUPPORT_EMAIL || import.meta.env.APP_SUPPORT_TELEGRAM ? 'helpEntry' : 'helpEntryOffline')}</small>
      </Link>
    </section>
    {accountReady && <>
      <section className="settings-section"><h2>{t('accountActions')}</h2>
        <p className="muted">{t(auth.launch.mode === 'telegram' ? 'settingsMiniActions' : 'settingsSessionOnly')}</p>
        <AccountActions />
      </section>
      {!auth.session.persistent && <p role="status" className="muted">{t('memorySession')}</p>}
    </>}
  </section>;
}
