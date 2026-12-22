import { postEvent, retrieveLaunchParams, supports } from '@tma.js/bridge';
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

export default function AppDownload() {
  const { t } = useTranslation();
  const url = import.meta.env.APP_DOWNLOAD_URL;
  return <section className="transfer-page">
    <h1>{t('appDownloadTitle')}</h1>
    <p>{t('appDownloadScope')}</p>
    <p>{t('appDownloadOrders')}</p>
    {url ? <a href={url} target="_blank" rel="noopener noreferrer" referrerPolicy="no-referrer" onClick={openExternalLink}>{t('appDownloadOfficial')}</a>
      : <p role="status">{t('appDownloadUnavailable')}</p>}
  </section>;
}
