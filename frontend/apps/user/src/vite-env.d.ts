/// <reference types="vite/client" />

interface ImportMetaEnv {
  readonly NATIVE_APP: boolean;
  readonly APP_SUPPORT_EMAIL: string;
  readonly APP_SUPPORT_TELEGRAM: string;
  readonly APP_DOWNLOAD_URL: string;
  readonly APP_API_URL: string;
  readonly TON_MANIFEST_URL: string;
  readonly DEV_TELEGRAM: boolean;
}
