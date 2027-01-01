import { useState } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router';
import { Button, Dialog } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { IdentitySummary } from '@dexwallet/api-contract/platform';
import { unbind } from '../../api/account';
import { Failure, useAuth } from '../../auth/context';
import { safeDestination } from '../../app/navigation';
import EmailForm from '../login/email-form';
import Telegram from '../login/telegram';
import { showAppGuide } from '../transfers/app-download';
import '../login/style.less';

type Identity = IdentitySummary['type'];
type Editing = { type: Identity; purpose: 'bind' | 'replace' };

export default function IdentitySettings() {
  const auth = useAuth(); const { t } = useTranslation(); const [params] = useSearchParams(); const navigate = useNavigate();
  const target = safeDestination(params.get('returnTo'), '/settings');
  const required = params.get('required');
  const returnToSource = params.has('returnTo') && target !== '/settings';
  const inTelegram = auth.launch.mode === 'telegram';
  const [editing, setEditing] = useState<Editing>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  function complete() {
    setEditing(undefined); setError(undefined);
    if (returnToSource) navigate(target, { replace: true });
  }
  function start(type: Identity, linked: boolean) {
    if (type === 'telegram') {
      if (inTelegram && linked) return showAppGuide(t, 'identity');
      if (import.meta.env.NATIVE_APP) {
        return Dialog.alert({ title: t('telegram'), content: t('nativeTelegramPending'), confirmText: t('settingsDismiss') });
      }
    }
    setError(undefined);
    setEditing({ type, purpose: linked ? 'replace' : 'bind' });
  }
  async function remove(identity: IdentitySummary) {
    const type = identity.type;
    if (type === 'telegram' && inTelegram) return showAppGuide(t, 'identity');
    const ticket = auth.session;
    setBusy(true); setError(undefined);
    try {
      const target = type === 'telegram' ? t('telegramStableId', { id: identity.subject }) : identity.displayName || identity.subject;
      const remaining = t(type === 'telegram' ? 'email' : 'telegram');
      if (!await Dialog.confirm({ title: t('unlinkIdentity', { identity: t(type) }),
        content: <><p>{t('identityUnlinkTarget', { target, remaining })}</p><p>{t('unlinkWarning')}</p></>,
        confirmText: t('confirm'), cancelText: t('cancel') })) return;
      await unbind({ identity: type }, ticket);
      complete();
    } catch (failure) { setError(failure); } finally { setBusy(false); }
  }
  return <section className="settings-section"><h2>{t('identities')}</h2>
    {(required === 'email' || required === 'telegram') && !auth.identities.some(i => i.type === required) && <p role="status">{t('identityNeeded', { identity: t(required) })}</p>}
    <div className="identity-list">{(['email', 'telegram'] as const).map(type => {
      const identity = auth.identities.find(i => i.type === type);
      const guide = type === 'telegram' && inTelegram && !!identity;
      const disabled = busy || !!editing || (!guide && !!identity && auth.identities.length < 2);
      return <div className="settings-identity" key={type}>
        <div className="identity-heading">
          <span className="identity-symbol" aria-hidden="true">{type === 'email' ? '@' : '↗'}</span>
          <div>
            <h3>{t(type)}</h3>
            {!identity ? <p>{t('notLinked')}</p> : type === 'telegram'
              ? <><p>{t('telegramStableId', { id: identity.subject })}</p>
                {identity.displayName && <p><bdi>{identity.displayName}</bdi></p>}</>
              : <p><bdi>{identity.displayName || identity.subject}</bdi></p>}
          </div>
          <div className="auth-actions">
            <Button disabled={disabled} onClick={() => void start(type, !!identity)}>{t(identity ? 'replace' : 'link')}</Button>
            {identity && <Button disabled={disabled} onClick={() => void remove(identity)}>{t('unlink')}</Button>}
          </div>
        </div>
        {editing?.type === type && <section className="settings-inline-form"><h4>{type === 'telegram' && auth.launch.telegramHint ? t('accountReviewTelegram') : t(editing.purpose === 'bind' ? 'linkIdentity' : 'replaceIdentity', { identity: t(editing.type) })}</h4>
          {editing.type === 'email' ? <EmailForm purpose={editing.purpose} onSuccess={complete} onPending={setBusy}/> :
            <Telegram purpose={editing.purpose} onSuccess={complete} onPending={setBusy}/>}
          <Button fill="none" disabled={busy} onClick={() => setEditing(undefined)}>{t('cancel')}</Button>
        </section>}
      </div>;
    })}</div>
    {auth.identities.length < 2 && <p className="muted">{t('identityOtherMethod')}</p>}
    {error !== undefined && <Failure error={error} />}{returnToSource && <Link to={target} replace>{t('returnToSource')}</Link>}
  </section>;
}
