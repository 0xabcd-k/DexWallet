import { base58 } from '@scure/base';
import { ed25519 } from '@noble/curves/ed25519.js';
import { signWithSeed } from './sign-with-seed';
import { HDKey } from 'micro-key-producer/slip10.js';
import { DERIVATION, WalletError } from '../local-wallet/crypto';

export function signLocalSolMessage(userIdx: string, walletId: string, address: string, msg: Uint8Array, signal: AbortSignal) {
  return signWithSeed(userIdx, walletId, signal, seed => {
    const root = HDKey.fromMasterSeed(seed), key = root.derive(DERIVATION.solana);
    try {
      if (base58.encode(key.publicKeyRaw) !== address) throw new WalletError('LOCAL_VIEW_CLOSED');
      return base58.encode(ed25519.sign(msg, key.privateKey));
    } finally {
      for (const node of [root, key]) { node.privateKey.fill(0); node.chainCode.fill(0); }
    }
  });
}
