export function isWholeReceiptRefund(kind: string): boolean {
  return kind === 'duplicate' || kind === 'late' || kind === 'underpaid';
}
