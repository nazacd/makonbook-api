import { useEffect, useState, type FormEvent } from 'react';

import { ApiError, describe } from '../api/client';
import { useSetPassword, useSetupCheck } from '../api/hooks';
import { ShieldMark } from '../components/brand/Logo';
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
        return 'This link has expired or was already used. Ask whoever gave it to you for a new one.';
      case 'weak_password':
        return `The password needs at least ${MIN} characters and mustn’t contain your username.`;
      case 'rate_limited':
        return 'Too many attempts. Wait 15 minutes and try again.';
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
    body = <p className="field-error">This page needs the whole link you were sent. Open it again from the message.</p>;
  } else if (check.isPending) {
    body = <p className="muted">Checking the link…</p>;
  } else if (check.isError) {
    body = (
      <div className="field-error" role="alert">
        {problem(check.error)}
      </div>
    );
  } else if (save.isSuccess) {
    body = (
      <div className="signin-done">
        <p style={{ margin: 0 }}>
          Your password is set. Sign in with your SATMAKON account, username <b>{account?.username}</b>.
        </p>
        <button type="button" className="btn" onClick={signIn}>
          Sign in
        </button>
      </div>
    );
  } else {
    body = (
      <>
        <p style={{ margin: 0 }}>
          Hello, {account?.name}. Your username is <b>{account?.username}</b>. Choose a password for the panel.
        </p>
        <input type="text" hidden readOnly autoComplete="username" value={account?.username ?? ''} />
        <div className="field">
          <label htmlFor="password">New password</label>
          <input id="password" className="input" type="password" autoComplete="new-password" autoFocus value={password} onChange={(e) => setPassword(e.target.value)} />
          <span className={`small ${password && (tooShort || hasName) ? 'field-error' : 'faint'}`}>
            {hasName ? 'Without your username, please.' : `At least ${MIN} characters. A few words together are easy to remember.`}
          </span>
        </div>
        <div className="field">
          <label htmlFor="again">The same again</label>
          <input id="again" className="input" type="password" autoComplete="new-password" value={again} onChange={(e) => setAgain(e.target.value)} />
          {mismatch && <span className="small field-error">The two don’t match.</span>}
        </div>
        {save.isError && (
          <div className="field-error" role="alert">
            {problem(save.error)}
          </div>
        )}
        <button className="btn" type="submit" disabled={!valid || save.isPending}>
          {save.isPending ? 'Saving…' : 'Set the password'}
        </button>
        {account?.expires_at && <p className="small faint" style={{ margin: 0 }}>This link works once, until {dateTime(account.expires_at)}.</p>}
      </>
    );
  }

  return (
    <div className="signin">
      <form onSubmit={submit} noValidate>
        <div className="signin-head">
          <ShieldMark size={64} />
          <h1>Your SATMAKON account</h1>
        </div>
        <div className="card">{body}</div>
      </form>
    </div>
  );
}
