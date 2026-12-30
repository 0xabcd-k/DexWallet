import { prepareZXingModule, readBarcodes } from 'zxing-wasm/reader';
import readerURL from 'zxing-wasm/reader/zxing_reader.wasm?url';

// Bundle the decoder with the client. Photos and video frames stay on device.
prepareZXingModule({ overrides: { locateFile: () => readerURL } });

export async function scanQR(image: File | ImageData) {
  const codes = await readBarcodes(image, { formats: ['QRCode'] });
  return [...new Set(codes.filter(code => code.isValid).map(code => code.text.trim()))];
}
