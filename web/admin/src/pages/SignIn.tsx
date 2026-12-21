import { useState, type FormEvent } from 'react';

import { ApiError, describe } from '../api/client';
import { useSignIn, type SignInKind } from '../api/hooks';
import { ShieldMark } from '../components/brand/Logo';
import { LangSwitch } from '../components/LangSwitch';
import { t } from '../i18n';

// Two ways in (spec 13.2): a HolliHop login, checked by HolliHop, or a
// SATMAKON account for someone HolliHop doesn't list. The last one used is
// remembered in this browser; the setup page sets it to SATMAKON.
export const KIND_KEY = 'mb.admin.signin';
/** The username the setup page just set, for this tab's sign-in. */
export const USERNAME_KEY = 'mb.admin.signin.username';

function savedKind(): SignInKind {
  return localStorage.getItem(KIND_KEY) === 'satmakon' ? 'satmakon' : 'hollihop';
}

function message(error: unknown, kind: SignInKind): string {
  if (!(error instanceof ApiError)) return describe(error);
  switch (error.code) {
    case 'invalid_credentials':
      return kind === 'satmakon' ? t('Wrong username or password.') : t('Wrong HolliHop login or password.');
    case 'not_admin':
      return t('This account can’t use the admin panel. Ask a manager, the CEO or the IT moderator to give you access.');
    case 'rate_limited':
      return t('Too many attempts. Wait 15 minutes and try again.');
    case 'unavailable':
      return t('HolliHop isn’t answering, so your password can’t be checked. Try again in a minute.');
    default:
      return describe(error);
  }
}

export function SignIn() {
  const [kind, setKind] = useState<SignInKind>(savedKind);
  const [login, setLogin] = useState(() => (savedKind() === 'satmakon' ? (sessionStorage.getItem(USERNAME_KEY) ?? '') : ''));
  const [password, setPassword] = useState('');
  const signIn = useSignIn();
  const satmakon = kind === 'satmakon';

  function choose(k: SignInKind) {
    setKind(k);
    localStorage.setItem(KIND_KEY, k);
    signIn.reset();
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    if (!login.trim() || !password) return;
    signIn.mutate({ kind, login: login.trim(), password });
  }

  return (
    <div className="signin">
      <LangSwitch className="signin-lang" />
      <form onSubmit={submit} noValidate>
        <div className="signin-head">
          <ShieldMark size={64} />
          <h1>{t('SATMAKON Admin')}</h1>
          <p className="muted" style={{ margin: 0 }}>
            {satmakon ? t('Sign in with your SATMAKON username and password.') : t('Sign in with your HolliHop login and password.')}
          </p>
        </div>
        <div className="card">
          <div className="seg signin-kind" role="group" aria-label={t('Account')}>
            <button type="button" className={satmakon ? undefined : 'on'} aria-pressed={!satmakon} onClick={() => choose('hollihop')}>
              {t('HolliHop login')}
            </button>
            <button type="button" className={satmakon ? 'on' : undefined} aria-pressed={satmakon} onClick={() => choose('satmakon')}>
              {t('SATMAKON account')}
            </button>
          </div>
          <div className="field">
            <label htmlFor="login">{satmakon ? t('Username') : t('HolliHop login')}</label>
            <input
              id="login"
              className="input"
              autoComplete="username"
              autoCapitalize="none"
              spellCheck={false}
              autoFocus={!login}
              value={login}
              onChange={(e) => setLogin(e.target.value)}
            />
          </div>
          <div className="field">
            <label htmlFor="password">{t('Password')}</label>
            <input
              id="password"
              className="input"
              type="password"
              autoComplete="current-password"
              autoFocus={!!login}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </div>
          {signIn.isError && (
            <div className="field-error" role="alert">
              {message(signIn.error, kind)}
            </div>
          )}
          <button className="btn" type="submit" disabled={signIn.isPending || !login.trim() || !password}>
            {signIn.isPending ? (satmakon ? t('Checking…') : t('Checking with HolliHop…')) : t('Sign in')}
          </button>
        </div>
        <p className="small faint" style={{ textAlign: 'center', margin: 0 }}>
          {satmakon ? t('Forgot your password? Ask whoever gave you access for a new link.') : t('SATMAKON doesn’t store your HolliHop password.')}
        </p>
      </form>
    </div>
  );
}
