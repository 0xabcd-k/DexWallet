import type { MerchantAPICredentialData } from '@dexwallet/api-contract/platform';

// The audience includes the deployment namespace. Keep it one shell argument.
function shellArgument(value: string) {
  return /^[a-zA-Z0-9_:.-]+$/.test(value) ? value : "'" + value.replaceAll("'", `'"'"'`) + "'";
}

export function apiCheckCommand(key: MerchantAPICredentialData) {
  return ['node merchant_api_check.mjs "$API_ORIGIN"', shellArgument(key.merchantIdx), key.version,
    shellArgument(key.audience), 'private.pem'].join(' ');
}
