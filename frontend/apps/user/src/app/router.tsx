import { Avatar } from '../view/tasks/avatar';
import backIcon from '../view/tasks/icons/back.svg';
import { ReceiptHeader } from './receipt-header';
import { OverlayDepth, overlayBackButton } from './payment-navigation';
import { useEffect, useRef, useState } from 'react';
import { useBlocker, createHashRouter, Navigate, Link, Outlet, useLocation } from 'react-router';
import { ConfigProvider, Empty } from 'antd-mobile';
import en from 'antd-mobile/es/locales/en-US';
import zh from 'antd-mobile/es/locales/zh-CN';
import { useTranslation } from '@dexwallet/i18n';
import { pageOrigin, safeDestination, safeReturn } from './navigation';
import SupportWidget from '../view/support';
import { HomeBar, WalletOverview, type WalletVisit } from '../view/home';
import Rewards, { RewardsLayout } from '../view/home/rewards';
import Records from '../view/records';
import RewardTransfers, { RewardTransferHistory, RewardTransferDetail } from '../view/reward-transfers';
import Draws, { DrawHistory, DrawDetail } from '../view/draws';
import InvitationResults from '../view/tasks/invitation-results';
import Tasks, { TaskDetail } from '../view/tasks';
import { RecordVisits } from '../view/records/visit';
import { TaskVisits } from '../view/tasks/visit';
import { CompletionHistory, CompletionDetail, RewardGrantDetail, InvitationLanding } from '../view/tasks/results';
import Login from '../view/login';
import Settings from '../view/settings';
import Holds from '../view/holds';
import Receive from '../view/transfers/receive';
import AppDownload, { appDownloadPath } from '../view/transfers/app-download';
import Pay from '../view/transfers/pay';
import MerchantCheckout from '../view/merchant-checkout';
import TransferDetail from '../view/transfers/detail';
import WithdrawalDetail from '../view/withdrawals/detail';
import BalanceDetail, { WithdrawalPage } from '../view/transfers/balance';
import { AuthProvider, RequireAuth, useAuth } from '../auth/context';
import type { LaunchContext } from './telegram/bootstrap';
import '../view/home/style.less';

function Loading() { const { t } = useTranslation('common'); return <p role="status">{t('loading')}</p>; }
function OverlayBack() {
  const blocker = useBlocker(({ historyAction }) => historyAction === 'POP' && !!overlayBackButton());
  useEffect(() => {
    if (blocker.state === 'blocked') { blocker.reset(); overlayBackButton()?.click(); }
  }, [blocker]);
  return null;
}
function Theme() {
  const { t, i18n } = useTranslation();
  const [depth, setDepth] = useState(0);
  const { session } = useAuth();
  const wallet = useRef<WalletVisit>(undefined);
  const { pathname } = useLocation();
  return <ConfigProvider locale={i18n.resolvedLanguage === 'zh-CN' ? zh : en}>
    <div className="mobile-shell">
      {import.meta.env.MODE === 'beta' && <aside className="beta-notice">{t('betaNotice')}</aside>}
      {depth > 0 && <OverlayBack/>}
      <OverlayDepth.Provider value={setDepth}>
        <TaskVisits><RecordVisits><Outlet context={wallet} /></RecordVisits></TaskVisits>
        <HomeBar onOverview={pathname === '/wallet'} />
        <SupportWidget key={session.generation} />
      </OverlayDepth.Provider>
    </div>
  </ConfigProvider>;
}
function RecordsLayout() {
  const { t } = useTranslation();
  const { user } = useAuth();
  const location = useLocation();
  const search = new URLSearchParams(location.search);
  const view = search.get('view');
  const fromReceive = search.get('source') === 'receive';
  const title = view === 'payments' ? 'paymentHistory' : view === 'orders' ? 'historyOrders' :
    view === 'chain' ? 'historyChain' : fromReceive && search.get('direction') === 'in' ? 'statementIncoming' : 'statementTitle';
  const back = fromReceive ? '/receive' : safeReturn(location.state, '/wallet');
  const backState = fromReceive ? location.state?.receiveSource : location.state?.returnState ?? location.state?.taskParent;
  return <><header className="wallet-subheader ledger-header">
    <Link to={back} state={backState} data-wallet-back replace aria-label={t('back')}>
      <img src={backIcon} alt="" />
    </Link>
    <h1>{t(title)}</h1>
    <Link to="/settings" aria-label={t('common:settings')} state={pageOrigin(location)}>
      <Avatar key={user?.avatarUrl} name={user?.nickname || t('defaultNickname')} url={user?.avatarUrl} />
    </Link>
  </header><main className="ledger-page"><Outlet /></main></>;
}
function ChildLayout() {
  const { t } = useTranslation(); const location = useLocation();
  const fallback = location.pathname.startsWith('/chain-deposits/') ? '/records?view=chain' : location.pathname === '/sol-surplus' || location.pathname === '/sol-supplements' ? '/settings' : location.pathname.startsWith('/withdrawals/') || location.pathname === '/balance/withdraw' || location.pathname === '/holds' ? '/balance' : location.pathname === '/identities' || location.pathname === '/login' || location.pathname === '/settings/help' ? '/settings' : '/wallet';
  if (import.meta.env.NATIVE_APP && ['/local-wallets', '/wallet-connections'].includes(location.pathname)) return <Outlet/>;
  const fromSettings = (location.pathname === '/settings/help' || location.pathname === '/login' ||
    (import.meta.env.NATIVE_APP && ['/chain-assets', '/sol-supplements', '/sol-surplus'].includes(location.pathname)))
    && typeof location.state?.from === 'string' && location.state.from.split('?')[0] === '/settings';
  const fromWallets = import.meta.env.NATIVE_APP && location.state?.from === '/local-wallets' &&
    ['/wallet-connections', '/chain-assets', '/sol-supplements', '/sol-surplus'].includes(location.pathname);
  const assetFromConnections = import.meta.env.NATIVE_APP && location.pathname === '/chain-assets' && location.state?.from === '/wallet-connections';
  const backState = fromSettings ? location.state.settingsSource : fromWallets ? location.state.walletSource :
    assetFromConnections ? location.state.connectionSource :
    location.state?.returnState ?? (location.pathname === '/settings' ? { from: location.state?.taskSource } : undefined);
  // Android Back must follow the same origin after a child has replaced its history entry.
  const headerBack = ['/balance', '/receive', '/holds', '/chain-assets', '/settings', '/settings/help'].includes(location.pathname)
    || !!location.state?.returnState;
  const back = {
    to: fromSettings ? safeDestination(location.state.from, fallback) : safeReturn(location.state, fallback),
    state: backState, replace: true, 'data-wallet-back': headerBack || undefined,
  };
  const accountTitle = location.pathname === '/settings' ? 'common:settings' : location.pathname === '/login' ? 'signIn' : undefined;
  if (accountTitle) return <>
    <header className="wallet-subheader account-heading">
      <Link {...back} aria-label={t('back')}><img src={backIcon} alt=""/></Link>
      <h1>{t(accountTitle)}</h1>
    </header>
    <main className="identity-screen" key={location.pathname}><Outlet/></main>
  </>;
  const detail = location.pathname.startsWith('/transfers/') ? 'transferDetail' :
    location.pathname.startsWith('/chain-deposits/') ? 'historyDeposit' :
    location.pathname.startsWith('/withdrawals/') ? 'wdDetail' : undefined;
  if (detail) return <><ReceiptHeader title={detail} fallback={detail === 'transferDetail' ? '/records?view=payments' : fallback}/><main><Outlet/></main></>;
  if (location.pathname.startsWith('/checkout/') && new URLSearchParams(location.search).get('view') !== 'returns') return <Outlet/>;
  const withdrawPage = import.meta.env.NATIVE_APP && location.pathname === '/balance/withdraw';
  const assetPage = import.meta.env.NATIVE_APP && location.pathname === '/chain-assets';
  const payPage = location.pathname === '/pay' || (import.meta.env.NATIVE_APP && location.pathname === '/chain-transfer');
  if (location.pathname === '/balance' || location.pathname === '/receive' || assetPage || payPage || withdrawPage) return <>
    <header className="wallet-subheader">
      <Link {...back} aria-label={t('back')}>
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m15 5-7 7 7 7"/></svg>
      </Link>
      <h1>{t(withdrawPage ? 'wdTitle' : payPage ? 'pay' : assetPage ? 'chainAssets' : location.pathname === '/receive' ? 'receive' : 'usdBalance')}</h1>
    </header>
    <main><Outlet/></main>
  </>;
  return <><header className="mobile-header"><Link {...back}>{t('back')}</Link><strong>{location.pathname.startsWith('/settings') ? 'DexWallet' : t(location.pathname.startsWith('/chain-deposits/') ? 'historyDeposit' : location.pathname.startsWith('/checkout/') ? 'orderCheckout' : location.pathname === appDownloadPath ? 'appDownloadTitle' : location.pathname === '/chain-transfer' ? 'transferChain' : location.pathname === '/sol-supplements' ? 'supplementTitle' : location.pathname === '/sol-surplus' ? 'surplusTitle' : location.pathname === '/chain-assets' ? 'chainAssets' : location.pathname.startsWith('/tasks') ? 'tasks' : location.pathname === '/receive' ? 'receive' : location.pathname === '/pay' ? 'pay' : location.pathname === '/balance/withdraw' ? 'usdWithdraw' : location.pathname.startsWith('/withdrawals/') ? 'wdDetail' : location.pathname.startsWith('/transfers/') ? 'transferDetail' : location.pathname === '/holds' ? 'holds' : location.pathname === '/identities' ? 'identities' : 'common:settings')}</strong></header><main><Outlet /></main></>;
}
function IdentityRedirect() {
  const location = useLocation();
  return <Navigate to={`/settings${location.search}`} replace />;
}
function NotFound() {
  const { t } = useTranslation();
  return <main><Link className="fallback-back" to="/wallet" replace>{t('back')}</Link><Empty description={t('common:notFound')} /></main>;
}
function RouteError() {
  const { t } = useTranslation();
  return <div className="mobile-shell"><main>
    <Link className="fallback-back" to="/wallet" replace>{t('back')}</Link><h1>{t('common:pageError')}</h1>
  </main><HomeBar /></div>;
}
export function createUserRouter(launch: LaunchContext) {
  return createHashRouter([{ element: <AuthProvider launch={launch}><Theme /></AuthProvider>, hydrateFallbackElement: <Loading />, errorElement: <RouteError />, children: [
    { index: true, element: <Navigate to="/wallet" replace /> },
    { path: '/wallet', element: <WalletOverview /> },
    { element: <RewardsLayout />, children: [
      { path: '/rewards', element: <Rewards /> },
      { path: '/tasks', element: <RequireAuth><Tasks /></RequireAuth> },
    ] },
    { element: <RecordsLayout />, children: [
      { path: '/records', element: <Records /> },
    ] },
    { path: '/tasks/:idx', element: <RequireAuth><TaskDetail /></RequireAuth> },
    { path: '/task-completions', element: <RequireAuth><CompletionHistory /></RequireAuth> },
    { path: '/task-completions/:idx', element: <RequireAuth><CompletionDetail /></RequireAuth> },
    { path: '/task-invitations/:idx', element: <RequireAuth><InvitationLanding /></RequireAuth> },
    { path: '/reward-transfers', element: <RequireAuth><RewardTransfers /></RequireAuth> },
    { path: '/reward-transfers/:idx', element: <RequireAuth><RewardTransferDetail /></RequireAuth> },
    { path: '/reward-transfer-history', element: <RequireAuth><RewardTransferHistory /></RequireAuth> },
    { path: '/draws', element: <RequireAuth><Draws /></RequireAuth> },
    { path: '/draws/:idx', element: <RequireAuth><DrawDetail /></RequireAuth> },
    { path: '/draw-history', element: <RequireAuth><DrawHistory /></RequireAuth> },
    { path: '/invitations', element: <RequireAuth><InvitationResults /></RequireAuth> },
    { path: '/reward-grants/:idx', element: <RequireAuth><RewardGrantDetail /></RequireAuth> },
    { element: <ChildLayout />, children: [
      ...(import.meta.env.NATIVE_APP ? [{
        path: '/chain-deposits/:network/:quoteIdx/:orderIdx',
        lazy: async () => ({ Component: (await import('../view/records/deposit-detail')).default }),
      }] : []),
      ...(import.meta.env.NATIVE_APP ? [{ path: '/sol-supplements', lazy: async () => ({ Component: (await import('../view/sol-surplus')).SolSupplements }) }, { path: '/sol-surplus', lazy: async () => ({ Component: (await import('../view/sol-surplus')).default }) }, { path: '/chain-transfer', lazy: async () => ({ Component: (await import('../view/chain-transfer')).default }) }, { path: '/chain-assets', lazy: async () => ({ Component: (await import('../view/chain-assets')).default }) }, { path: '/local-wallets', lazy: async () => ({ Component: (await import('../view/local-wallets')).default }) }, { path: '/wallet-connections', lazy: async () => ({ Component: (await import('../view/wallet-connections')).default }) }] : []),
      { path: '/settings', element: <Settings /> },
      { path: '/settings/help', lazy: async () => ({ Component: (await import('../view/settings/help')).default }) },
      ...(!import.meta.env.NATIVE_APP && launch.mode === 'telegram' ? [
        { path: appDownloadPath, element: <AppDownload /> },
        ...['/balance/withdraw', '/chain-deposits/:network/:quoteIdx/:orderIdx', '/sol-supplements', '/sol-surplus', '/chain-transfer', '/chain-assets', '/local-wallets', '/wallet-connections'].map(path => ({
          path, element: <Navigate replace to={appDownloadPath} state={{ from: '/wallet' }}/>,
        })),
      ] : []),
      { path: '/receive', element: <RequireAuth><Receive /></RequireAuth> },
      { path: '/checkout/:token', element: <RequireAuth><MerchantCheckout /></RequireAuth> },
      { path: '/pay', element: <RequireAuth><Pay /></RequireAuth> },
      ...(import.meta.env.NATIVE_APP ? [{ path: '/balance/withdraw', element: <WithdrawalPage /> }] : []),
      { path: '/balance', element: <RequireAuth><BalanceDetail /></RequireAuth> },
      { path: '/withdrawals/:idx', element: <RequireAuth><WithdrawalDetail /></RequireAuth> },
      { path: '/transfers/:idx', element: <RequireAuth><TransferDetail /></RequireAuth> },
      { path: '/holds', element: <RequireAuth><Holds /></RequireAuth> },
      { path: '/login', element: <Login /> },
      { path: '/account', element: <RequireAuth><Navigate to="/settings" replace /></RequireAuth> },
      { path: '/identities', element: <RequireAuth><IdentityRedirect /></RequireAuth> },
      ...(import.meta.env.DEV ? [{ path: '/__dev/details', element: <Settings /> }] : []),
    ] },
    ...(import.meta.env.DEV ? [{ path: '/__dev', lazy: async () => { const { DevPage } = await import('../view/dev'); return { Component: DevPage }; } }] : []),
    { path: '*', element: <NotFound /> },
  ] }]);
}
