import { Buffer } from '../local-wallet/buffer';
import { Address, WalletContractV4, WalletContractV5R1 } from '@ton/ton';

export function rawTonWithdrawalAddress(recipient: string) {
  return Address.parse(recipient).toRawString();
}

// These are the same default receiving addresses derived by the App for Testnet.
export function matchesTonWithdrawalKey(recipient: string, hex: string) {
  if (!/^[0-9a-f]{64}$/i.test(hex)) return false;
  try {
    const address = Address.parse(recipient);
    const publicKey = Buffer.from(hex, 'hex');
    const v4 = WalletContractV4.create({ workchain: 0, publicKey });
    const w5 = WalletContractV5R1.create({ publicKey, walletId: { networkGlobalId: -3, context: { walletVersion: 'v5r1', workchain: 0, subwalletNumber: 0 } } });
    return address.equals(v4.address) || address.equals(w5.address);
  } catch { return false; }
}
