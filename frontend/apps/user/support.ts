// Public destinations only. Never pass a configurable URL, subject or message to a client.
export function supportContacts(env: Record<string, string>) {
  const email = env.DEXWALLET_APP_SUPPORT_EMAIL?.trim() ?? '';
  const telegram = env.DEXWALLET_APP_SUPPORT_TELEGRAM?.trim() ?? '';
  const mailbox = /^[a-z0-9_+-]+(?:\.[a-z0-9_+-]+)*@(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/i;
  if (email && (email.length > 254 || email.indexOf('@') > 64 || !mailbox.test(email))) {
    throw new Error('Invalid DEXWALLET_APP_SUPPORT_EMAIL. Enter a single public mailbox.');
  }
  if (telegram && !/^@?[a-z][a-z0-9_]{4,31}$/i.test(telegram)) {
    throw new Error('Invalid DEXWALLET_APP_SUPPORT_TELEGRAM. Enter a public username.');
  }
  return { email, telegram: telegram.replace(/^@/, '') };
}
