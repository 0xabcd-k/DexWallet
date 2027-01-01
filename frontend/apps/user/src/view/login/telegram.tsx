import { useEffect, useRef, useState } from 'react';
import { ApiError } from '@dexwallet/api-client';
import { Button, Dialog } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import { identityResultUnknown } from '../../auth/identity-recovery';
import { authenticate } from '../../api/account';
import { Failure, useAuth } from '../../auth/context';
import { approveIdentity } from './identity-impact';
import { session } from '../../auth/session';
import infoIcon from './info.svg';

const developmentTelegram = import.meta.env.DEV && import.meta.env.DEV_TELEGRAM;
export default function Telegram({ purpose, automatic = false, onSuccess, onPending }: { onPending?: (pending: boolean) => void; purpose?: 'bind' | 'replace'; automatic?: boolean; onSuccess: () => void }) {
  const { launch } = useAuth(); const { t } = useTranslation();
  const [busy, setBusy] = useState(false); const [error, setError] = useState<unknown>();
  const pending = useRef<Promise<boolean> | undefined>(undefined); const active = useRef(true);
  const success = useRef(onSuccess); success.current = onSuccess;
  async function run() {
    if (!purpose && identityResultUnknown()) {
      if (!await Dialog.confirm({ title: t('reviewSignIn'), content: t('verifyRetainedIdentity'), confirmText: t('confirm'), cancelText: t('cancel') }) || !active.current) return false;
    }
    const ticket = purpose ? session.capture() : await session.begin(session.capture());
    if (!ticket) throw new ApiError('cancelled');
    const material = { initData: launch.rawInitData };
    const approval = purpose ? await approveIdentity({ identity: 'telegram', purpose, ...material }, ticket, t, launch.mode !== 'telegram') : undefined;
    if ((purpose && !approval) || !active.current) return false;
    await authenticate('telegram', purpose ? { ...material, purpose, ...approval! } : material, ticket);
    return true;
  }
  async function submit(operation?: Promise<boolean>) {
    onPending?.(true); setBusy(true); setError(undefined);
    try { if (await (operation ?? run()) && active.current) success.current(); }
    catch (failure) { if (active.current) setError(failure); }
    finally { if (active.current) { onPending?.(false); setBusy(false); } }
  }
  useEffect(() => {
    active.current = true;
    if (automatic && launch.mode === 'telegram') { pending.current ??= run(); void submit(pending.current); }
    return () => { active.current = false; };
  }, []);
  return <div className="auth-form telegram-auth">
    {purpose && launch.telegramHint && <p>
      {launch.telegramHint.username && <><bdi>@{launch.telegramHint.username}</bdi> · </>}
      {t('telegramStableId', { id: String(launch.telegramHint.id) })}
    </p>}
    {!purpose && error !== undefined && <div className="telegram-failed">
      <h2>{t('loginUnavailable')}</h2>
      <Failure error={error}/>
      <img src={infoIcon} alt=""/>
      <p>{t('loginRetryHint')}</p>
    </div>}
    <Button block color={launch.mode === 'telegram' ? 'primary' : 'default'} loading={busy} disabled={busy || launch.mode !== 'telegram'} onClick={() => { void submit(); }}>{t(purpose ? 'useTelegramIdentity' : 'signInTelegram')}</Button>
    {(!developmentTelegram || launch.mode !== 'telegram') && <p className="muted">{t(launch.mode === 'telegram' ? 'telegramFreshProof' : 'telegramOpen')}</p>}
    {purpose && error !== undefined && <Failure error={error} />}
  </div>;
}
