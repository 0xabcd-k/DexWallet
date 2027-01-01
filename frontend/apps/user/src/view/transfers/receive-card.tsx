import { useRef, useState, type ReactNode } from 'react';
import { useOverlayBack } from '../../app/payment-navigation';
import { Dialog } from 'antd-mobile';
import { postEvent, retrieveLaunchParams, supports } from '@tma.js/bridge';
import { useTranslation } from '@dexwallet/i18n';
import { imageFile, receiptPNG, receiveFilename, type ReceiveContent } from './receive-image';

export function ReceiveCard({ tabs, code, failure, retry, children, telegram = false }: {
  tabs: ReactNode; code?: ReceiveContent | undefined; failure?: ReactNode; retry?: () => void; children?: ReactNode; telegram?: boolean;
}) {
  const { t } = useTranslation();
  const qr = useRef<HTMLImageElement>(null);
  return <>
    <div className="receive-card">
      <div className="receive-square">
        {code ? <img ref={qr} className="receive-qr" src={code.qr} alt={code.alt}/> : failure
          ? <div role="alert">{failure}{retry && <button type="button" onClick={retry}>{t('common:retry')}</button>}</div>
          : <div role="status">{t('common:loading')}</div>}
      </div>
      {tabs}
      {children}
    </div>
    <Actions key={code ? 'link' in code ? code.link : code.alt : 'pending'} code={code} telegram={telegram} qr={qr}/>
  </>;
}

function Actions({ code, telegram, qr }: {
  code: ReceiveContent | undefined; telegram: boolean; qr: React.RefObject<HTMLImageElement>;
}) {
  const { t } = useTranslation();
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState<'copied' | 'receiveSaved' | 'manual'>();
  const [preview, setPreview] = useState<{ png: string; mode: 'share' | 'save' }>();
  useOverlayBack(!!preview);
  const modal = useRef<HTMLDialogElement>(null);
  const value = code && ('link' in code ? code.link : code.address);
  const copyLabel = t(code && 'address' in code ? 'chainCopyAddress' : 'copyLink');
  const disabled = !code || busy;

  async function copy() {
    if (!value) return;
    setBusy(true);
    try { await navigator.clipboard.writeText(value); setStatus('copied'); }
    catch { setStatus('manual'); }
    finally { setBusy(false); }
  }

  async function exportImage(mode: 'share' | 'save') {
    if (!code || !qr.current) return;
    setBusy(true); setStatus(undefined);
    try {
      const png = receiptPNG(code, qr.current);
      if (mode === 'share' || (!import.meta.env.NATIVE_APP && telegram)) {
        setPreview({ png, mode });
        modal.current?.showModal();
      } else if (import.meta.env.NATIVE_APP) {
        const native = await import('../../app/native/receive-image');
        const result = await native.save(png);
        if (result.saved) setStatus('receiveSaved');
      } else {
        const a = document.createElement('a');
        a.download = receiveFilename; a.href = png; a.click();
      }
    } catch {
      await Dialog.alert({ content: t(mode === 'share' ? 'receiveShareFailed' : 'receiveSaveFailed'), confirmText: t('settingsDismiss') });
    } finally { setBusy(false); }
  }

  async function share() {
    if (!preview || !code) return;
    const text = [code.title, code.name, code.detail].join('\n');
    setBusy(true);
    try {
      if (import.meta.env.NATIVE_APP) {
        const native = await import('../../app/native/receive-image');
        await native.share(preview.png, 'link' in code ? text + '\n' + code.link : text);
      } else if ('link' in code) {
        const files = [imageFile(preview.png)];
        if (navigator.canShare?.({ files })) await navigator.share({ files, text, url: code.link });
        else if (telegram && supports('web_app_open_tg_link', retrieveLaunchParams().tgWebAppVersion)) {
          postEvent('web_app_open_tg_link', { path_full: '/share/url?' + new URLSearchParams({ url: code.link, text }) });
        } else await navigator.share({ text, url: code.link });
      }
      modal.current?.close();
    } catch (error) {
      if (error instanceof Error && error.name === 'AbortError') return;
      modal.current?.close();
      await Dialog.alert({ content: t('receiveShareFailed'), confirmText: t('settingsDismiss') });
    } finally { setBusy(false); }
  }

  return <>
    <div className="receive-actions">
      <button type="button" disabled={disabled} onClick={() => void copy()} aria-label={copyLabel}>
        <svg viewBox="0 0 24 24" aria-hidden="true"><rect x="8" y="8" width="13" height="13" rx="3"/><path d="M16 5a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2"/></svg>
        {t(status === 'copied' ? 'copied' : 'receiveCopy')}
      </button>
      <button type="button" disabled={disabled} onClick={() => void exportImage('save')}>
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 3v12m-5-5 5 5 5-5M3 15v4a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-4"/></svg>
        {t('receiveSave')}
      </button>
      <button type="button" disabled={disabled} onClick={() => void exportImage('share')}>
        <svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="6" cy="12" r="3"/><circle cx="18" cy="5" r="3"/><circle cx="18" cy="19" r="3"/><path d="m9 10.5 6-4m-6 7 6 4"/></svg>
        {t('receiveShare')}
      </button>
    </div>
    {status === 'manual' && <label className="receive-manual">{t('receiveManualCopy')}
      <input readOnly value={value} onFocus={e => e.target.select()}/></label>}
    {status === 'receiveSaved' && <p role="status">{t(status)}</p>}
    <dialog className="receive-preview" ref={modal} aria-label={t('receivePreview')} onClose={() => setPreview(undefined)}>
      {preview && <>
        <img src={preview.png} alt={code?.alt}/>
        {preview.mode === 'save' ? <>
          <p>{t('receiveLongPress')}</p>
          <a download={receiveFilename} href={preview.png}>{t('receiveSave')}</a>
        </> : <button type="button" disabled={busy} onClick={() => void share()}>{t('receiveShare')}</button>}
        <button type="button" data-payment-back onClick={() => modal.current?.close()}>{t('cancel')}</button>
      </>}
    </dialog>
  </>;
}
