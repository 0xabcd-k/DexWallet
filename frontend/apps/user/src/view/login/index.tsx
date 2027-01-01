import { useState } from 'react';
import { Navigate, useLocation, useNavigate, useSearchParams } from 'react-router';
import { Button, Dialog } from 'antd-mobile';
import { LanguageControl, useTranslation } from '@dexwallet/i18n';
import { useAuth } from '../../auth/context';
import { safeDestination } from '../../app/navigation';
import { identityResultUnknown } from '../../auth/identity-recovery';
import { showAppGuide } from '../transfers/app-download';
import EmailForm from './email-form';
import Telegram from './telegram';
import './style.less';

export default function Login() {
  const { t } = useTranslation();
  const auth = useAuth();
  const navigate = useNavigate();
  const { state } = useLocation();
  const [params] = useSearchParams();
  const [checkingEmail, checkEmail] = useState(false);
  const target = safeDestination(params.get('returnTo'), '/settings');
  const source = target === state?.from && target.split('?')[0] === '/settings' ? state.settingsSource : undefined;
  if (auth.session.credential) return <Navigate to={target} state={source} replace />;
  const mini = auth.launch.mode === 'telegram';
  const recovery = identityResultUnknown();
  const complete = () => navigate(target, { replace: true, state: source });
  return <section className="auth-page">
    {recovery && <p role="alert" className="settings-warning">{t('identityUnknown')}</p>}
    {!checkingEmail && <div className="auth-intro">
      <h2>DexWallet</h2>
      <p>{t(mini ? 'miniSignInBody' : 'signInIntro')}</p>
    </div>}
    {mini ? <>
      <Telegram automatic={!recovery && !params.has('manual')} onSuccess={complete}/>
      <Button block onClick={() => void showAppGuide(t, recovery ? 'recovery' : 'email')}>{t('signInEmailApp')}</Button>
    </> : <>
      <EmailForm onSuccess={complete} onChallenge={checkEmail}/>
      {!checkingEmail && <>
        <p className="muted">{t('signInFirst')}</p>
        <p className="auth-alternative">{t('signInAlternative')}</p>
        {import.meta.env.NATIVE_APP
          ? <Button block onClick={() => void Dialog.alert({ title: t('telegram'), content: t('nativeTelegramPending'), confirmText: t('settingsDismiss') })}>{t('signInTelegram')}</Button>
          : <Telegram onSuccess={complete}/>}
      </>}
    </>}
    {!checkingEmail && <footer>
      <LanguageControl app="user" />
      <p className="muted">{t('signInManage')}</p>
    </footer>}
    {!auth.session.persistent && <p role="status" className="muted">{t('memorySession')}</p>}
  </section>;
}
