import { useRouteError } from 'react-router';

import { t } from '../i18n';
import { Notice } from './ui';

// A deploy renames the page bundles, so a tab opened before it asks for files
// that are gone. Browsers word that failure differently.
const STALE_BUNDLE = /dynamically imported module|Importing a module script failed|Unable to preload CSS/i;
const RELOADED_AT = 'admin:reloaded-for-new-version';

export function isStaleBundle(error: unknown): boolean {
  return error instanceof Error && STALE_BUNDLE.test(error.message);
}

// reloadForNewVersion loads the current version of the panel. It reloads at
// most once a minute, so a bundle that is really missing can't loop.
export function reloadForNewVersion(): boolean {
  try {
    const last = Number(sessionStorage.getItem(RELOADED_AT) ?? 0);
    if (Date.now() - last < 60_000) return false;
    sessionStorage.setItem(RELOADED_AT, String(Date.now()));
  } catch {
    // No storage: reload anyway; the next failure lands on the error screen.
  }
  window.location.reload();
  return true;
}

export function RouteError() {
  const error = useRouteError();
  const stale = isStaleBundle(error);
  if (stale && reloadForNewVersion()) return null;
  return (
    <div style={{ padding: 24, maxWidth: 640 }}>
      <Notice tone="error" title={stale ? t('The admin panel was updated') : t('Something went wrong')}>
        <p>{stale ? t('Reload the page to get the new version.') : error instanceof Error ? error.message : String(error)}</p>
        <button className="btn" onClick={() => window.location.reload()}>
          {t('Reload')}
        </button>
      </Notice>
    </div>
  );
}
