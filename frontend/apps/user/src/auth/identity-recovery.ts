// Remember only that the user needs to verify their account. A proof, identity
// or request body must never be saved here or submitted again automatically.
const recoveryKey = 'dexwallet:user:identity-result-unknown';
let uncertain = false;
try { uncertain = sessionStorage.getItem(recoveryKey) === '1'; } catch { /* memory-only launch */ }

export function identityResultUnknown() { return uncertain; }

export function setIdentityResultUnknown(value: boolean) {
  uncertain = value;
  try {
    if (value) sessionStorage.setItem(recoveryKey, '1');
    else sessionStorage.removeItem(recoveryKey);
  } catch { /* keep the in-memory signal */ }
}
