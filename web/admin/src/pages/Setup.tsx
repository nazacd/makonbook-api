import { useEffect, useState, type FormEvent } from 'react';

import { ApiError, describe } from '../api/client';
import { useSetPassword, useSetupCheck } from '../api/hooks';
import { ShieldMark } from '../components/brand/Logo';
import { LangSwitch } from '../components/LangSwitch';
import { t, tx } from '../i18n';
import { dateTime } from '../lib/dates';
import { KIND_KEY, USERNAME_KEY } from './SignIn';

// A SATMAKON account's setup link (spec 13.2): /setup#<token>. The token is
// read once and taken out of the address bar; the person chooses their
// password, and signs in with their SATMAKON account.

const MIN = 10;

function problem(error: unknown): string {
  if (error instanceof ApiError) {
    switch (error.code) {
      case 'setup_link_invalid':
        return t('This link has expired or was already used. Ask whoever gave it to you for a new one.');
      case 'weak_password':
        return t('The password needs at least {min} characters and mustn’t contain your username.', { min: MIN });
      case 'rate_limited':
        return t('Too many attempts. Wait 15 minutes and try again.');
    }
  }
  return describe(error);
}

export function SetupPage() {
  const [token] = useState(() => decodeURIComponent(window.location.hash.slice(1)));
  useEffect(() => {
    if (window.location.hash) history.replaceState(null, '', window.location.pathname);
  }, []);
  const check = useSetupCheck(token);
  const save = useSetPassword();
  const [password, setPassword] = useState('');
  const [again, setAgain] = useState('');

  const account = check.data;
  const tooShort = [...password].length < MIN;
  const hasName = !!account && password.toLowerCase().includes(account.username);
  const mismatch = again !== '' && again !== password;
  const valid = !tooShort && !hasName && again === password;

  function submit(e: FormEvent) {
    e.preventDefault();
    if (valid) save.mutate({ token, password });
  }

  function signIn() {
    localStorage.setItem(KIND_KEY, 'satmakon');
    if (account) sessionStorage.setItem(USERNAME_KEY, account.username);
    window.location.assign('/');
  }

  let body;
  if (!token) {
    body = <p className="field-error">{t('This page needs the whole link you were sent. Open it again from the message.')}</p>;
  } else if (check.isPending) {
    body = <p className="muted">{t('Checking the link…')}</p>;
  } else if (check.isError) {
    body = (
      <div className="field-error" role="alert">
        {problem(check.error)}
      </div>
    );
  } else if (save.isSuccess) {
    body = (
      <div className="signin-done">
        <p style={{ margin: 0 }}>{tx('Your password is set. Sign in with your SATMAKON account, username {username}.', { username: <b>{account?.username}</b> })}</p>
        <button type="button" className="btn" onClick={signIn}>
          {t('Sign in')}
        </button>
      </div>
    );
  } else {
    body = (
      <>
        <p style={{ margin: 0 }}>{tx('Hello, {name}. Your username is {username}. Choose a password for the panel.', { name: account?.name, username: <b>{account?.username}</b> })}</p>
        <input type="text" hidden readOnly autoComplete="username" value={account?.username ?? ''} />
        <div className="field">
          <label htmlFor="password">{t('New password')}</label>
          <input id="password" className="input" type="password" autoComplete="new-password" autoFocus value={password} onChange={(e) => setPassword(e.target.value)} />
          <span className={`small ${password && (tooShort || hasName) ? 'field-error' : 'faint'}`}>
            {hasName ? t('Without your username, please.') : t('At least {min} characters. A few words together are easy to remember.', { min: MIN })}
          </span>
        </div>
        <div className="field">
          <label htmlFor="again">{t('The same again')}</label>
          <input id="again" className="input" type="password" autoComplete="new-password" value={again} onChange={(e) => setAgain(e.target.value)} />
          {mismatch && <span className="small field-error">{t('The two don’t match.')}</span>}
        </div>
        {save.isError && (
          <div className="field-error" role="alert">
            {problem(save.error)}
          </div>
        )}
        <button className="btn" type="submit" disabled={!valid || save.isPending}>
          {save.isPending ? t('Saving…') : t('Set the password')}
        </button>
        {account?.expires_at && <p className="small faint" style={{ margin: 0 }}>{t('This link works once, until {when}.', { when: dateTime(account.expires_at) })}</p>}
      </>
    );
  }

  return (
    <div className="signin">
      <LangSwitch className="signin-lang" />
      <form onSubmit={submit} noValidate>
        <div className="signin-head">
          <ShieldMark size={64} />
          <h1>{t('Your SATMAKON account')}</h1>
        </div>
        <div className="card">{body}</div>
      </form>
    </div>
  );
}
