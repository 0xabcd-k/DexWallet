import { postEvent, retrieveLaunchParams, supports } from '@tma.js/bridge';
import { Dialog } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { MouseEvent } from 'react';

export const appDownloadPath = '/download-app';

export function openExternalLink(event: MouseEvent<HTMLAnchorElement>) {
  try {
    if (supports('web_app_open_link', retrieveLaunchParams().tgWebAppVersion)) {
      postEvent('web_app_open_link', { url: event.currentTarget.href });
      event.preventDefault();
    }
  } catch {
    // An older or unavailable bridge can still follow the HTTPS link.
  }
}

type Translate = ReturnType<typeof useTranslation>['t'];

function downloadLink(t: Translate) {
  const url = import.meta.env.APP_DOWNLOAD_URL;
  return url ? <a href={url} target="_blank" rel="noopener noreferrer" referrerPolicy="no-referrer" onClick={openExternalLink}>{t('appDownloadOfficial')}</a>
    : <p role="status">{t('appDownloadUnavailable')}</p>;
}

export function showAppGuide(t: Translate, reason: 'topUp' | 'beneficiary' | 'pay' | 'receive' | 'withdraw' | 'wallet' | 'account' | 'identity' | 'email' | 'recovery') {
  return Dialog.alert({
    title: t('settingsUseApp'), confirmText: t('settingsDismiss'),
    content: <><p>{t('settingsGuide_' + reason)}</p>{downloadLink(t)}</>,
  });
}

export default function AppDownload() {
  const { t } = useTranslation();
  return <section className="transfer-page">
    <h1>{t('appDownloadTitle')}</h1>
    <p>{t('appDownloadScope')}</p>
    <p>{t('appDownloadOrders')}</p>
    {downloadLink(t)}
  </section>;
}
