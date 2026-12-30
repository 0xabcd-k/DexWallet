import { useEffect, useRef, useState } from 'react';
import { useTranslation } from '@dexwallet/i18n';

export function Scanner({ onScan, paused, onPaste, onManual }: {
  onScan: (codes: string[]) => void; paused: boolean; onPaste: () => void; onManual: () => void;
}) {
  const { t } = useTranslation();
  const video = useRef<HTMLVideoElement>(null);
  const album = useRef<HTMLInputElement>(null);
  const callback = useRef(onScan); callback.current = onScan;
  const [error, setError] = useState<'cameraDenied' | 'cameraUnavailable'>();
  const [reading, setReading] = useState(false);
  const [hidden, setHidden] = useState(document.hidden);
  const currentPhoto = useRef<File>();
  useEffect(() => {
    const visibility = () => setHidden(document.hidden);
    document.addEventListener('visibilitychange', visibility);
    return () => { document.removeEventListener('visibilitychange', visibility); currentPhoto.current = undefined; };
  }, []);

  useEffect(() => {
    const player = video.current;
    if (!player || paused || reading || hidden || error) return;
    let active = true, stream: MediaStream | undefined, timer: number | undefined;
    function stop() {
      stream?.getTracks().forEach(track => track.stop());
      if (player && player.srcObject === stream) player.srcObject = null;
      window.clearTimeout(timer);
    }
    async function start(element: HTMLVideoElement) {
      try {
        stream = await navigator.mediaDevices.getUserMedia({ video: { facingMode: { ideal: 'environment' } }, audio: false });
        if (!active) { stop(); return; }
        element.srcObject = stream;
        await element.play();
        const { scanQR } = await import('./scan-qr');
        const canvas = document.createElement('canvas');
        const ctx = canvas.getContext('2d', { willReadFrequently: true });
        if (!ctx) throw new Error('Camera canvas unavailable');
        while (active) {
          if (element.readyState >= 2 && element.videoWidth && element.videoHeight) {
            // Scan only the square shown by object-fit: cover.
            const size = Math.min(element.videoWidth, element.videoHeight);
            const width = Math.min(1024, size);
            if (canvas.width !== width || canvas.height !== width) canvas.width = canvas.height = width;
            ctx.drawImage(element, (element.videoWidth - size) / 2, (element.videoHeight - size) / 2, size, size, 0, 0, width, width);
            const codes = await scanQR(ctx.getImageData(0, 0, width, width));
            if (!active) return;
            if (codes.length) { stop(); callback.current(codes); return; }
          }
          await new Promise<void>(done => { timer = window.setTimeout(done, 200); });
        }
      } catch (e) {
        stop();
        if (active) setError(!stream && e instanceof DOMException && e.name === 'NotAllowedError' ? 'cameraDenied' : 'cameraUnavailable');
      }
    }
    void start(player);
    return () => { active = false; stop(); };
  }, [reading, paused, hidden, error]);

  async function readPhoto(file: File) {
    currentPhoto.current = file;
    setReading(true);
    try {
      const { scanQR } = await import('./scan-qr');
      const values = await scanQR(file);
      if (currentPhoto.current === file) callback.current(values);
    } catch {
      if (currentPhoto.current === file) callback.current([]);
    } finally {
      if (currentPhoto.current === file) setReading(false);
    }
  }

  return <div className="pay-scan">
    <div className="pay-frame">
      <video ref={video} muted playsInline aria-label={t('scanReceive')}/>
      {error && <div role="alert">
        <svg aria-hidden="true" viewBox="0 0 32 32"><path d="M4 10h5l3-4h8l3 4h5v16H4z"/><circle cx="16" cy="17" r="5"/><path d="m4 4 24 24"/></svg>
        <strong>{t(error)}</strong>
        <p>{t('cameraHelp')}</p>
        <button type="button" onClick={() => setError(undefined)}>{t('enableCamera')}</button>
      </div>}
    </div>
    {!error && <p className="pay-hint">{t('scanHint')}</p>}
    <input type="file" accept="image/*" hidden ref={album} onChange={e => {
      const file = e.target.files?.[0]; e.target.value = '';
      if (file) void readPhoto(file);
    }}/>
    <div className="pay-tools">
      <button type="button" disabled={reading} onClick={() => album.current?.click()}>
        <svg aria-hidden="true" viewBox="0 0 24 24"><rect x="3" y="3" width="18" height="18" rx="4"/><circle cx="9" cy="9" r="2"/><path d="m3 17 5-4 3 3 5-6 5 6"/></svg>
        {t('scanAlbum')}
      </button>
      <button type="button" disabled={reading} onClick={onPaste}>
        <svg aria-hidden="true" viewBox="0 0 24 24"><rect x="8" y="3" width="8" height="4" rx="1"/><path d="M8 5H5v16h14V5h-3m-8 7h8m-8 4h6"/></svg>
        {t('pasteTarget')}
      </button>
    </div>
    <button type="button" className="pay-next" disabled={reading} onClick={onManual}>{t('manualTransfer')}</button>
  </div>;
}
