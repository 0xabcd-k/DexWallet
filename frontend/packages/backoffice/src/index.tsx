import { createBrowserRouter, Link, Navigate } from 'react-router';
import {
  DesktopLayout,
  DesktopError,
  DesktopNotFound,
  Unavailable,
} from '@dexwallet/ui-desktop';
import { useTranslation } from '@dexwallet/i18n';
import { createBackofficeClient, type Realm } from './client';
import { Provider, Guard, useAuth } from './auth';
import { Login } from './login';
import './style.less';
export { backofficeResources } from './locales';
function Loading() {
  const { t } = useTranslation();
  return <p role="status">{t('common:loading')}</p>;
}
function Overview() {
  const { t } = useTranslation();
  const auth = useAuth();
  return (
    <>
      {auth.client.realm === 'merchant'
        ? <section className="desktop-page"><h1>{t('overview')}</h1><Link to="/orders/new">{t('orCreate')}</Link> · <Link to="/onboarding">{t('moTitle')}</Link></section>
        : <Unavailable title={t('overview')} />}
    </>
  );
}
export function createBackofficeRouter(
  realm: Realm,
  baseUrl: string,
  developmentRoutes: Parameters<typeof createBrowserRouter>[0] = [],
) {
  const client = createBackofficeClient(realm, baseUrl);
  const navigation = [
    { path: '/overview', labelKey: 'overview' },
    ...(realm === 'admin'
      ? [
          { path: '/tasks', labelKey: 'boTasks' },
          { path: '/draw-versions', labelKey: 'boDrawVersions' },
          { path: '/accounts', labelKey: 'boAccounts' },
          { path: '/ton-refunds', labelKey: 'tonRefundQueue' },
          { path: '/base-refunds', labelKey: 'baseRefundQueue' },
          { path: '/sol-refunds', labelKey: 'srQueue' },
          { path: '/balance-refunds', labelKey: 'rfQueue' },
          { path: '/merchant-applications', labelKey: 'moQueue' },
          { path: '/users', labelKey: 'boUsers' },
          { path: '/limits', labelKey: 'boLimits' },
          { path: '/withdrawals', labelKey: 'boWd' },
 { path: '/reward-transfers', labelKey: 'boRewardTransfers' },
          { path: '/audits', labelKey: 'boAudits' },
        ]
      : [{ path: '/orders', labelKey: 'orList' }, { path: '/webhook', labelKey: 'whTitle' }, { path: '/onboarding', labelKey: 'moTitle' }, { path: '/api-credential', labelKey: 'mcTitle' }]),
    { path: '/settlements', labelKey: realm === 'admin' ? 'stQueue' : 'stTitle' },
    { path: '/settlement-addresses', labelKey: realm === 'admin' ? 'saQueue' : 'saTitle' },
    { path: '/settings', labelKey: 'common:settings' },
  ];
  return createBrowserRouter([
    {
      element: <Provider client={client} />,
      hydrateFallbackElement: <Loading />,
      errorElement: <DesktopError />,
      children: [
        { path: '/login', element: <Login /> },
        {
          element: <Guard />,
          children: [
            {
              element: <DesktopLayout app={realm} navigation={navigation} />,
              children: [
                { index: true, element: <Navigate to="/overview" replace /> },
                { path: '/overview', element: <Overview /> },
                {
                  path: '/settings',
                  lazy: async () => ({
                    Component: (await import('./settings')).Settings,
                  }),
                },
                { path: '/settlements', lazy: async () => ({
                  Component: (await import('./settlements')).Settlements,
                }) },
                { path: '/settlement-addresses', lazy: async () => {
                  const pages = await import('./settlement-addresses');
                  return { Component: realm === 'admin' ? pages.SettlementAddressQueue : pages.MerchantSettlementAddresses };
                } },
                ...(realm === 'admin'
                  ? [
                      {
                        path: '/ton-refunds', lazy: async () => ({ Component: (await import('./ton-refund')).TonRefundQueue }),
                      }, {
                        path: '/base-refunds', lazy: async () => ({ Component: (await import('./base-refund')).BaseRefundQueue }),
                      },
                      {
                        path: '/sol-refunds', lazy: async () => ({ Component: (await import('./sol-refunds')).SolRefundQueue }),
                      },
                      {
                        path: '/balance-refunds', lazy: async () => ({ Component: (await import('./balance-refunds')).BalanceRefundQueue }),
                      },
                      {
                        path: '/merchant-applications', lazy: async () => ({ Component: (await import('./merchant-onboarding')).MerchantApplications }),
                      },
                      {
                        path: '/tasks', lazy: async () => ({ Component: (await import('./tasks')).ManagedTasks }),
                      },
                      { path: '/draw-versions', lazy: async () => ({ Component: (await import('./draw-versions')).DrawVersions }),
                      },
                      { path:'/withdrawals', lazy: async () => ({ Component: (await import('./withdrawals')).Withdrawals }) },
                      {
                        path: '/reward-transfers', lazy: async () => ({ Component: (await import('./reward-transfers')).RewardTransfers }),
 },
 {
 path: '/limits', lazy: async () => ({ Component: (await import('./limits')).Limits }),
                      },
                      {
                        path: '/accounts',
                        lazy: async () => ({
                          Component: (await import('./accounts')).Accounts,
                        }),
                      },
                      {
                        path: '/users',
                        lazy: async () => ({
                          Component: (await import('./users')).Users,
                        }),
                      },
                      {
                        path: '/audits',
                        lazy: async () => ({
                          Component: (await import('./audits')).Audits,
                        }),
                      },
                    ]
                  : [{ path: '/orders', lazy: async () => ({ Component: (await import('./merchant-orders')).MerchantOrders }) },
                     { path: '/orders/new', lazy: async () => ({ Component: (await import('./merchant-orders')).CreateOrder }) },
                     { path: '/orders/view/:orderNo', lazy: async () => ({ Component: (await import('./merchant-orders')).MerchantOrderDetail }) },
                     { path: '/webhook', lazy: async () => ({ Component: (await import('./merchant-webhook')).MerchantWebhook }) },
                     { path: '/api-credential', lazy: async () => ({ Component: (await import('./merchant-credential')).MerchantCredential }) },
                     { path: '/onboarding', lazy: async () => ({ Component: (await import('./merchant-onboarding')).MerchantOnboarding }) }]),
              ],
            },
          ],
        },
        { path: '*', element: <DesktopNotFound /> },
        ...developmentRoutes,
      ],
    },
  ]);
}
