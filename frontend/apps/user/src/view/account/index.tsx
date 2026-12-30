import { useState } from 'react';
import { useNavigate } from 'react-router';
import { Button, Input } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import { updateProfile } from '../../api/account';
import { Failure, signOut, useAuth } from '../../auth/context';
import { showAppGuide } from '../transfers/app-download';
import '../login/style.less';

export function AccountProfile() {
  const auth = useAuth(); const { t } = useTranslation();
  const [editing, edit] = useState(false);
  const [nickname, setNickname] = useState(auth.user?.nickname ?? '');
  const [busy, setBusy] = useState(false); const [error, setError] = useState<unknown>(); const [saved, setSaved] = useState(false);
  async function save() {
    if (busy || !nickname.trim()) return;
    setBusy(true); setError(undefined); setSaved(false);
    try { await updateProfile(nickname.trim()); edit(false); setSaved(true); auth.refresh(); } catch (failure) { setError(failure); } finally { setBusy(false); }
  }
  return <div className="settings-profile">
    <div className="profile-summary">
      {auth.user?.avatarUrl && /^https?:\/\//.test(auth.user.avatarUrl)
        ? <img className="profile-avatar" src={auth.user.avatarUrl} alt="" referrerPolicy="no-referrer" />
        : <span className="profile-initial" aria-hidden>{Array.from(auth.user?.nickname || t('defaultNickname'))[0]}</span>}
      <div><p className="profile-name">{auth.user?.nickname || t('defaultNickname')}</p>
        <p className="muted">{t('accountId')} · <code>{auth.user?.idx}</code></p>
      </div>
    </div>
    <button type="button" className="settings-item" aria-expanded={editing} disabled={busy} onClick={() => {
      edit(!editing); setNickname(auth.user?.nickname ?? ''); setSaved(false); setError(undefined);
    }}>{t(editing ? 'cancel' : 'editNickname')}</button>
    {editing && <form className="auth-form" onSubmit={event => { event.preventDefault(); void save(); }}>
      <label htmlFor="nickname">{t('nickname')}</label><Input id="nickname" value={nickname} onChange={setNickname} maxLength={128} disabled={busy} />
      <Button type="submit" color="primary" loading={busy} disabled={busy || !nickname.trim()}>{t('saveProfile')}</Button>
    </form>}{saved && <p role="status">{t('profileSaved')}</p>}
    {error !== undefined && <Failure error={error} />}
  </div>;
}

export function AccountActions() {
  const auth = useAuth(); const { t } = useTranslation(); const navigate = useNavigate();
  const [busy, setBusy] = useState(false); const [error, setError] = useState<unknown>();
  async function leave(switching: boolean) {
    if (auth.launch.mode === 'telegram') return showAppGuide(t, 'account');
    if (busy) return;
    setBusy(true); setError(undefined);
    try {
      await signOut(auth.session);
      navigate(switching ? '/login?manual=1&returnTo=%2Fsettings' : '/wallet', { replace: true });
    }
    catch (failure) { setError(failure); } finally { setBusy(false); }
  }
  return <>
    {error !== undefined && <Failure error={error} />}
    <div className="settings-account-actions">
      <Button disabled={busy} onClick={() => { void leave(true); }}>{t('switchAccount')}</Button>
      <Button disabled={busy} onClick={() => { void leave(false); }}>{t('signOut')}</Button>
    </div>
  </>;
}
