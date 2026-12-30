import { registerPlugin } from '@capacitor/core';

const receiveImage = registerPlugin<{
  save(input: { png: string }): Promise<{ saved: boolean }>;
  share(input: { png: string; text: string }): Promise<void>;
}>('ReceiveImage');

export function save(png: string) { return receiveImage.save({ png }); }
export function share(png: string, text: string) { return receiveImage.share({ png, text }); }
