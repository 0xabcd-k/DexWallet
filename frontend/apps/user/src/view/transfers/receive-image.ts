export type ReceiveImage = { qr: string; link: string };
export type ReceiveContent = { title: string; name: string; detail: string; alt: string } &
  (ReceiveImage | { qr: string; address: string });

const qrWidth = 896;

export async function qrImage(value: string) {
  const { toDataURL } = await import('qrcode');
  return toDataURL(value, { errorCorrectionLevel: 'M', width: qrWidth, margin: 4 });
}

// Export the same QR and full recipient as the visible card. Keep its quiet
// zone intact and wrap even the longest address without an ellipsis.
export function receiptPNG(code: ReceiveContent, qr: HTMLImageElement) {
  if (!qr.complete || !qr.naturalWidth) throw new Error('Receive image not loaded');
  const canvas = document.createElement('canvas');
  const width = 1120;
  const lines = code.detail.match(/.{1,38}/gu) ?? [];
  canvas.width = width;
  canvas.height = 1290 + lines.length * 46;
  const ctx = canvas.getContext('2d');
  if (!ctx) throw new Error('Canvas unavailable');
  ctx.fillStyle = '#ffffff';
  ctx.fillRect(0, 0, width, canvas.height);
  ctx.textAlign = 'center';
  ctx.fillStyle = '#067549';
  ctx.font = 'bold 44px sans-serif';
  ctx.fillText('DexWallet · ' + code.title, width / 2, 88, 1000);
  ctx.imageSmoothingEnabled = false;
  ctx.drawImage(qr, (width - qrWidth) / 2, 176);
  ctx.fillStyle = '#10251f';
  ctx.font = 'bold 48px sans-serif';
  ctx.fillText(code.name, width / 2, 1192, 992);
  ctx.fillStyle = '#314e43';
  ctx.font = '40px monospace';
  lines.forEach((line, i) => ctx.fillText(line, width / 2, 1258 + 46 * i, 1000));
  const png = canvas.toDataURL('image/png');
  if (!png.startsWith('data:image/png;base64,')) throw new Error('Could not export receive image');
  return png;
}

export const receiveFilename = 'DexWallet-QR.png';
export function imageFile(png: string) {
  const raw = atob(png.split(',')[1]!);
  return new File([Uint8Array.from(raw, ch => ch.charCodeAt(0))], receiveFilename, { type: 'image/png' });
}
