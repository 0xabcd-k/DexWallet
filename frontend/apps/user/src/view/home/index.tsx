import { Link, useSearchParams } from 'react-router';
import '../transfers/style.less';
import { useTranslation } from '@dexwallet/i18n';
import Balances from '../balances';
import Records, { RecentRecords } from '../records';
import { RewardOverview } from '../tasks/results';
import Tasks from '../tasks';
import { useAuth } from '../../auth/context';
export default function Home({ section }: { section: string }) {
  const { t } = useTranslation();
  const { session } = useAuth();
  const [query] = useSearchParams();
  return <section className="home-page">{section !== 'records' && <p className="eyebrow">{t('title')}</p>}<div className="home-heading"><h1>{t(section)}</h1>
    {section === 'records' && query.get('source') === 'receive' &&
      <Link className="record-receive" to="/receive" replace aria-label={t('back')}>‹ {t('receive')}</Link>}
    {section === 'rewards' && session.credential && <Link to="/reward-transfer-history">{t('rtHistory')}</Link>}
  </div>
    {section === 'wallet' && <><div className="home-actions"><Link to="/tasks">{t('tasks')}</Link><Link to="/receive">{t('receive')}</Link><Link to="/pay">{t('pay')}</Link></div><Link to="/balance?kind=usd_balance">{t('usdBalance')}</Link>{import.meta.env.NATIVE_APP && <p><Link to="/chain-assets">{t('chainAssets')}</Link>{' · '}<Link to="/local-wallets">{t('localWallets')}</Link>{' · '}<Link to="/wallet-connections">{t('nativeWallets')}</Link></p>}</>}
    {section === 'rewards' && <>
      <Balances section="rewards" />
      {!session.credential && <p><Link to="/tasks">{t('tasks')}</Link></p>}
      <p><Link to="/draws">{t('drawTitle')}</Link></p>
      <Tasks embedded />
      <RewardOverview />
    </>}
    {section === 'wallet' && <><Balances section="wallet" /><RecentRecords /></>}
    {section === 'records' && <Records />}
  </section>;
}
