// Only confirmed network transaction identifiers belong here. A TON message
// or a signing payload hash is not a transaction reference.
export function explorerLink(network: string, hash?: string) {
  if (!hash) return;
  switch (network) {
    case 'solana-devnet':
      if (/^[1-9A-HJ-NP-Za-km-z]{64,88}$/.test(hash)) return 'https://explorer.solana.com/tx/' + hash + '?cluster=devnet';
      break;
    case 'base-sepolia':
      if (/^0x[0-9a-f]{64}$/i.test(hash)) return 'https://sepolia.basescan.org/tx/' + hash;
      break;
    case 'tron-nile':
      if (/^[0-9a-f]{64}$/i.test(hash)) return 'https://nile.tronscan.org/#/transaction/' + hash;
      break;
    case 'ton-testnet':
      if (/^[0-9a-f]{64}$/i.test(hash)) return 'https://testnet.tonviewer.com/transaction/' + hash;
      break;
  }
}
