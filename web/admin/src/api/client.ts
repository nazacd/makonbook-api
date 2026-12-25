import createClient from 'openapi-fetch';

import { t } from '../i18n';
import type { components, paths } from './schema';

export type Schemas = components['schemas'];

// Same origin: the panel is served on the admin host, which also passes
// /v1/admin/* to the API. The session cookie is HttpOnly; the page never
// sees it.
export const api = createClient<paths>({ baseUrl: '', credentials: 'same-origin' });

/**
 * Every admin request that changes something must carry this header (a
 * page on another site can't add it), so it goes on every request.
 */
export const CSRF = { 'X-MakonBook-Admin': '1' } as const;
api.use({
  onRequest({ request }) {
    request.headers.set('X-MakonBook-Admin', '1');
    return request;
  },
});

/** An error answer from the API. Branch on `code`, never on `message`. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    readonly requestId?: string,
    /** For a rejected form: what is wrong with each field. */
    readonly fields?: Record<string, string>,
    /** The rest of the answer's error (`teacher`, `sessions`…), as the API says for the code. */
    readonly more?: Schemas['Error']['error'],
  ) {
    super(message);
  }
}

type Result<T> = { data?: T; error?: unknown; response: Response };

/** Returns the data of a call, or throws an ApiError. */
export async function call<T>(promise: Promise<Result<T>>): Promise<T> {
  let res: Result<T>;
  try {
    res = await promise;
  } catch {
    throw new ApiError(0, 'network', 'Can’t reach SATMAKON. Check the connection and try again.');
  }
  if (res.response.ok) return res.data as T;
  const body = (res.error ?? {}) as {
    error?: Schemas['Error']['error'];
  };
  throw new ApiError(
    res.response.status,
    body.error?.code ?? 'unknown',
    body.error?.message ?? `Unexpected answer (${res.response.status}).`,
    body.error?.request_id,
    body.error?.fields,
    body.error,
  );
}

/**
 * The words to show for an error: the panel's own in the panel's language,
 * the API's message as the API wrote it (in English, for now).
 */
export function describe(error: unknown): string {
  if (!(error instanceof ApiError)) return t('Something went wrong.');
  if (error.status >= 500 && error.code === 'internal') {
    return error.requestId
      ? t('SATMAKON had a problem. Try again; if it keeps happening, quote {id} to the developer.', { id: error.requestId })
      : t('SATMAKON had a problem. Try again; if it keeps happening, tell the developer the time.');
  }
  if (error.code === 'network') return t('Can’t reach SATMAKON. Check the connection and try again.');
  if (error.code === 'too_large') return t('The file is too large.');
  if (error.code === 'unknown' && /^Unexpected answer \(\d+\)\.$/.test(error.message)) return t('Unexpected answer ({status}).', { status: error.status });
  return error.message.charAt(0).toUpperCase() + error.message.slice(1) + (error.message.endsWith('.') ? '' : '.');
}
