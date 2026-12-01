// A match selects the internal page. The API verifies the complete scanned link.
export function orderLinkToken(code: string): string | undefined {
  return code.match(/(?:^order_|#\/checkout\/|\?startapp=order_)([0-9a-f]{32})$/)?.[1];
}
