import { Link } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import { useAuth } from '../../auth/context';
import Balances from '../balances';
import Tasks from '../tasks';
import { RewardOverview } from '../tasks/results';

export default function Rewards() {
  const { t } = useTranslation();
  const { session } = useAuth();
  return <>
    <p className="eyebrow">{t('title')}</p>
    <div className="home-heading"><h1>{t('rewards')}</h1>
      {session.credential && <Link to="/reward-transfer-history">{t('rtHistory')}</Link>}
    </div>
    <Balances section="rewards" />
    {!session.credential && <p><Link to="/tasks">{t('tasks')}</Link></p>}
    <p><Link to="/draws">{t('drawTitle')}</Link></p>
    <Tasks embedded />
    <RewardOverview />
  </>;
}
