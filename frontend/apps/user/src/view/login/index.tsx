import { Navigate, useNavigate, useSearchParams } from 'react-router';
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
  const { t } = useTranslation(); const auth = useAuth(); const navigate = useNavigate(); const [params] = useSearchParams();
  const target = safeDestination(params.get('returnTo'), '/settings');
  if (auth.session.credential) return <Navigate to={target} replace />;
  const mini = auth.launch.mode === 'telegram';
  const recovery = identityResultUnknown();
  const complete = () => navigate(target, { replace: true });
  const telegram = <div className="auth-card"><h2>{t('telegram')}</h2>
    {import.meta.env.NATIVE_APP
      ? <Button block onClick={() => void Dialog.alert({ title: t('telegram'), content: t('nativeTelegramPending'), confirmText: t('settingsDismiss') })}>{t('signInTelegram')}</Button>
      : <Telegram automatic={!recovery && !params.has('manual')} onSuccess={complete} />}
  </div>;
  return <section className="auth-page"><p className="eyebrow">DexWallet</p><h1>{t('signIn')}</h1>
    {recovery && <p role="alert" className="settings-warning">{t('identityUnknown')}</p>}
    <p className="muted">{t(mini ? 'miniSignInBody' : 'signInBody')}</p>
    {mini && telegram}
    <div className="auth-card"><h2>{t('email')}</h2>
      {mini ? <Button block onClick={() => void showAppGuide(t, recovery ? 'recovery' : 'email')}>{t('signInEmailApp')}</Button>
        : <EmailForm onSuccess={complete} />}
    </div>
    {!mini && telegram}
    <LanguageControl app="user" />
    {!auth.session.persistent && <p role="status">{t('memorySession')}</p>}
  </section>;
}
