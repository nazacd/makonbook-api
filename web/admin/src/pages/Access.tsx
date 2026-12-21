import { Copy, ShieldCheck } from 'lucide-react';
import { Fragment, useDeferredValue, useState } from 'react';

import { ApiError, describe } from '../api/client';
import {
  useAccess,
  useAccessHistory,
  useCreateAccount,
  useGrant,
  useMe,
  useNewSetupLink,
  useRevoke,
  useStaffSearch,
  type Access,
  type AccessChange,
  type Role,
  type SetupLink,
} from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { dateTime } from '../lib/dates';
import { useNow } from '../lib/now';
import { andList } from '../i18n';
import { ROLE_ABOUT, ROLE_NAME } from '../lib/nav';

// Who can use the panel, and as what (spec 13.1). The CEO and the IT
// moderator give every role but theirs (made on the server); a manager gives
// admins, methodists and examiners. The API says which roles the reader may
// give (`grantable`) and whom they may change (`can_change`). Someone
// HolliHop doesn't list gets a SATMAKON account (spec 13.2): a username, and a
// one-time link where they choose their password, shown here once to pass on.

type Member = { type: 'employee' | 'teacher' | 'account'; id: number; name: string };

const ORDER: Role[] = ['ceo', 'it', 'manager', 'admin', 'methodist', 'examiner'];

const TYPES: Record<string, Member['type']> = { Teacher: 'teacher', Employee: 'employee', Account: 'account' };

const memberOf = (a: { member_type: string; member_id: number; name: string }): Member => ({
  type: TYPES[a.member_type] ?? 'employee',
  id: a.member_id,
  name: a.name,
});

/** Where the person comes from, under their name. */
function origin(a: Access): string {
  if (a.member_type === 'Account') return `SATMAKON account, ${a.username ?? ''}`;
  return `HolliHop ${a.member_type.toLowerCase()} ${a.member_id}`;
}

function grantError(error: unknown): string {
  if (error instanceof ApiError) {
    switch (error.code) {
      case 'role_protected':
        return 'Your role can’t give this role, or change someone who has it.';
      case 'own_access':
        return 'You can’t change or remove your own access.';
      case 'fired':
        return 'HolliHop lists this person as fired.';
      case 'not_found':
        return 'HolliHop (or, for a teacher, SATMAKON) has no one with this id.';
      case 'username_taken':
        return 'Someone already has this username. Choose another.';
      case 'invalid_username':
        return 'A username is 3 to 30 characters: latin letters, digits, “_” or “.”, starting with a letter.';
    }
  }
  return describe(error);
}

export function AccessPage() {
  const me = useMe().data;
  const allowed = !!me?.rights.includes('access');
  const access = useAccess(allowed);
  const revoke = useRevoke();
  const newLink = useNewSetupLink();
  const [view, setView] = useState<'people' | 'history'>('people');
  const [editing, setEditing] = useState<Member | 'new' | null>(null);
  const [link, setLink] = useState<SetupLink | null>(null);

  if (!me || !allowed) {
    return <Notice tone="warning" title="Not in your panel">Ask a manager, the CEO or the IT moderator to change who can use the panel.</Notice>;
  }

  const grantable = access.data?.grantable ?? [];
  const current = editing && editing !== 'new' ? access.data?.access.find((a) => memberOf(a).type === editing.type && a.member_id === editing.id) : undefined;

  function remove(a: Access) {
    const account = a.member_type === 'Account' ? ' Their SATMAKON account is deleted with it.' : '';
    if (window.confirm(`Take away ${a.name || 'this person'}’s access? They’re signed out at once.${account}`)) {
      revoke.mutate(memberOf(a));
    }
  }

  function relink(a: Access) {
    const set = a.password_set ? ' Their password works until they use the new link.' : '';
    if (window.confirm(`Make a new setup link for ${a.name}? Any earlier link stops working.${set}`)) {
      newLink.mutate(a.member_id, { onSuccess: setLink });
    }
  }

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={ShieldCheck} />
            Admins
          </h1>
          <p className="muted">Who can use the panel, and as what. Everyone signs in with their own HolliHop login, or a SATMAKON account if HolliHop doesn’t list them.</p>
        </div>
        <div className="toolbar">
          <div className="seg" role="group" aria-label="Show">
            <button type="button" className={view === 'people' ? 'on' : undefined} aria-pressed={view === 'people'} onClick={() => setView('people')}>
              People
            </button>
            <button type="button" className={view === 'history' ? 'on' : undefined} aria-pressed={view === 'history'} onClick={() => setView('history')}>
              History
            </button>
          </div>
          {editing === null && grantable.length > 0 && (
            <button
              className="btn"
              onClick={() => {
                setEditing('new');
                setLink(null);
              }}>
              Give access
            </button>
          )}
        </div>
      </div>

      {editing !== null && (
        <AccessForm
          key={editing === 'new' ? 'new' : `${editing.type}-${editing.id}`}
          member={editing === 'new' ? null : editing}
          initial={current}
          grantable={grantable}
          offices={me.offices}
          onDone={() => setEditing(null)}
          onCreated={(l) => {
            setEditing(null);
            setLink(l);
          }}
        />
      )}

      {link && <LinkCard link={link} onDone={() => setLink(null)} />}

      {newLink.isError && (
        <Notice tone="error" title="Couldn’t make a new link">
          {grantError(newLink.error)}
        </Notice>
      )}

      {revoke.isError && (
        <Notice tone="error" title="Couldn’t take the access away">
          {grantError(revoke.error)}
        </Notice>
      )}

      {view === 'history' ? (
        <History />
      ) : access.isPending ? (
        <Loading />
      ) : access.isError ? (
        <ErrorNotice error={access.error} />
      ) : (
        <div className="table-wrap">
          <table className="acc-table">
            <thead>
              <tr>
                <th>Name</th>
                <th>Branches</th>
                <th>Last sign-in</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {ORDER.map((role) => {
                const people = access.data.access.filter((a) => a.role === role);
                if (people.length === 0) return null;
                return (
                  <Fragment key={role}>
                    <tr className="group-row">
                      <td colSpan={4}>
                        {ROLE_NAME[role]} <span className="acc-count">{people.length}</span>
                        <span className="acc-about">{ROLE_ABOUT[role]}</span>
                      </td>
                    </tr>
                    {people.map((a) => {
                      const self = a.member_type === me.member_type && a.member_id === me.member_id;
                      return (
                        <tr key={`${a.member_type}-${a.member_id}`}>
                          <td>
                            {a.name || <span className="faint">Not signed in yet</span>}
                            {self && <span className="small faint"> (you)</span>}
                            <div className="small faint">{origin(a)}</div>
                            {a.member_type === 'Account' && !a.password_set && <SetupState a={a} />}
                          </td>
                          <td>
                            {a.offices.length > 0 ? (
                              <span className="toolbar">
                                {a.offices.map((o) => (
                                  <span key={o.id} className="chip plain">
                                    {o.name}
                                  </span>
                                ))}
                              </span>
                            ) : (
                              <span className="small muted">All<span className="acc-label"> branches</span></span>
                            )}
                          </td>
                          <td className="small muted">
                            <span className="acc-label">Last sign-in </span>
                            {a.last_login_at ? dateTime(a.last_login_at) : 'Never'}
                          </td>
                          <td className="nowrap" style={{ textAlign: 'right' }}>
                            {a.can_change ? (
                              <span className="toolbar" style={{ justifyContent: 'flex-end' }}>
                                <button className="btn secondary small" onClick={() => setEditing(memberOf(a))}>
                                  Change
                                </button>
                                {a.member_type === 'Account' && (
                                  <button className="btn secondary small" disabled={newLink.isPending} onClick={() => relink(a)}>
                                    New link
                                  </button>
                                )}
                                <button className="btn danger small" disabled={revoke.isPending} onClick={() => remove(a)}>
                                  Remove
                                </button>
                              </span>
                            ) : role === 'ceo' || role === 'it' ? (
                              <span className="small faint">Set on the server</span>
                            ) : self ? null : (
                              <span className="small faint">The CEO or the IT moderator changes this</span>
                            )}
                          </td>
                        </tr>
                      );
                    })}
                  </Fragment>
                );
              })}
              {access.data.access.length === 0 && (
                <tr>
                  <td colSpan={4}>
                    <Empty>Nobody yet.</Empty>
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

/** A username guessed from a name in latin letters: "Madina Karimova" is madina.k. */
function suggestUsername(name: string): string {
  const words = name.toLowerCase().split(/\s+/).filter(Boolean);
  const first = words[0]?.replace(/[^a-z0-9]/g, '') ?? '';
  const last = words[1]?.match(/[a-z]/)?.[0] ?? '';
  if (!/^[a-z]/.test(first)) return '';
  return (last ? `${first}.${last}` : first).slice(0, 30);
}

function AccessForm({
  member,
  initial,
  grantable,
  offices,
  onDone,
  onCreated,
}: {
  member: Member | null; // null: giving someone access
  initial?: Access;
  grantable: Role[];
  offices: { id: number; name: string }[];
  onDone: () => void;
  onCreated: (link: SetupLink) => void;
}) {
  const [source, setSource] = useState<'hollihop' | 'account'>('hollihop');
  const [picked, setPicked] = useState<Member | null>(member);
  const [name, setName] = useState('');
  const [username, setUsername] = useState('');
  const [typed, setTyped] = useState(false); // the username was typed, not suggested
  const [role, setRole] = useState<Role | null>(initial && grantable.includes(initial.role) ? initial.role : null);
  const [officeIds, setOfficeIds] = useState<number[]>(initial?.offices.map((o) => o.id) ?? []);
  const grant = useGrant();
  const create = useCreateAccount();

  const isNew = !member && source === 'account';
  const needsBranches = role === 'admin';
  const who = isNew ? name.trim() !== '' && username.trim() !== '' : picked !== null;
  const valid = who && role !== null && (!needsBranches || officeIds.length > 0);
  const toggle = (id: number) => setOfficeIds((ids) => (ids.includes(id) ? ids.filter((x) => x !== id) : [...ids, id]));
  const busy = grant.isPending || create.isPending;
  const error = isNew ? create.error : grant.error;

  return (
    <form
      className="panel"
      onSubmit={(e) => {
        e.preventDefault();
        if (!valid || !role) return;
        const ids = needsBranches ? officeIds : [];
        if (isNew) create.mutate({ username: username.trim(), name: name.trim(), role, office_ids: ids }, { onSuccess: onCreated });
        else if (picked) grant.mutate({ member: picked, role, officeIds: ids }, { onSuccess: onDone });
      }}>
      <div className="card-head" style={{ margin: 0 }}>
        <h2>{member ? `Change ${member.name || 'their access'}` : 'Give someone access'}</h2>
        <button type="button" className="btn link" onClick={onDone}>
          Cancel
        </button>
      </div>

      {!member && (
        <div className="seg acc-source" role="group" aria-label="Who">
          <button type="button" className={source === 'hollihop' ? 'on' : undefined} aria-pressed={source === 'hollihop'} onClick={() => setSource('hollihop')}>
            In HolliHop
          </button>
          <button type="button" className={source === 'account' ? 'on' : undefined} aria-pressed={source === 'account'} onClick={() => setSource('account')}>
            New SATMAKON account
          </button>
        </div>
      )}

      {!member && source === 'hollihop' && <PersonPicker picked={picked} onPick={setPicked} />}

      {isNew && (
        <div className="acc-new">
          <div className="field">
            <label htmlFor="acc-name">Name</label>
            <input
              id="acc-name"
              className="input"
              placeholder="First name and surname"
              maxLength={100}
              value={name}
              onChange={(e) => {
                setName(e.target.value);
                if (!typed) setUsername(suggestUsername(e.target.value));
              }}
            />
          </div>
          <div className="field">
            <label htmlFor="acc-username">Username</label>
            <input
              id="acc-username"
              className="input"
              placeholder="madina.k"
              autoCapitalize="none"
              spellCheck={false}
              maxLength={30}
              value={username}
              onChange={(e) => {
                setUsername(e.target.value);
                setTyped(true);
              }}
            />
            <span className="small faint">Latin letters, digits, “_” or “.”, starting with a letter. They sign in with it.</span>
          </div>
          <p className="small muted acc-new-note">
            After saving you get a link to send them. It works once, for 48 hours: they choose their own password there.
          </p>
        </div>
      )}

      <div className="field">
        <label id="role-label">Role</label>
        <div className="acc-roles" role="radiogroup" aria-labelledby="role-label">
          {grantable.map((r) => (
            <label key={r} className={`acc-role ${role === r ? 'on' : ''}`}>
              <input type="radio" name="role" checked={role === r} onChange={() => setRole(r)} />
              <b>{ROLE_NAME[r]}</b>
              <span>{ROLE_ABOUT[r]}</span>
            </label>
          ))}
        </div>
      </div>

      {needsBranches && (
        <div className="field">
          <label>Branches</label>
          <div className="checks">
            {offices.map((o) => (
              <label key={o.id} className="check">
                <input type="checkbox" checked={officeIds.includes(o.id)} onChange={() => toggle(o.id)} /> {o.name}
              </label>
            ))}
          </div>
          <span className="small faint">An admin sees only these branches. Every other role sees all of them.</span>
        </div>
      )}

      {error && (
        <div className="field-error" role="alert">
          {grantError(error)}
        </div>
      )}

      <div className="toolbar">
        <button className="btn" type="submit" disabled={!valid || busy}>
          {busy ? 'Saving…' : isNew ? 'Make the account' : 'Save'}
        </button>
        {who && role === null && <span className="small faint">Choose a role.</span>}
        {needsBranches && officeIds.length === 0 && <span className="small faint">Choose at least one branch.</span>}
      </div>
    </form>
  );
}

// Find the person among the teachers and HolliHop's staff by name.
function PersonPicker({ picked, onPick }: { picked: Member | null; onPick: (m: Member | null) => void }) {
  const [q, setQ] = useState('');
  const term = useDeferredValue(q.trim());
  const staff = useStaffSearch(term);

  return (
    <div className="field">
      <label htmlFor="person">Person</label>
      <input id="person" className="input" placeholder="A teacher or HolliHop staff, by name" value={q} onChange={(e) => setQ(e.target.value)} autoComplete="off" />
      {term.length >= 2 &&
        (staff.isPending ? (
          <span className="small muted">Searching…</span>
        ) : staff.isError ? (
          <span className="field-error">{describe(staff.error)}</span>
        ) : staff.data.staff.length === 0 ? (
          <span className="small muted">No one found.</span>
        ) : (
          <div className="results" role="listbox" aria-label="People">
            {staff.data.staff.map((s) => {
              const m: Member = { type: s.member_type === 'Teacher' ? 'teacher' : 'employee', id: s.id, name: s.name };
              const selected = picked?.type === m.type && picked.id === m.id;
              return (
                <button
                  key={`${m.type}-${s.id}`}
                  type="button"
                  role="option"
                  aria-selected={selected}
                  className={`result ${selected ? 'selected' : ''}`}
                  disabled={s.fired}
                  onClick={() => onPick(m)}>
                  <span>
                    {s.name}
                    <div className="small faint">{[s.position, andList(s.offices)].filter(Boolean).join(', ')}</div>
                  </span>
                  {s.fired ? <span className="chip plain">Fired</span> : selected && <span className="chip accent">Chosen</span>}
                </button>
              );
            })}
          </div>
        ))}
    </div>
  );
}

function changeText(c: AccessChange): string {
  const branches = (os: { name: string }[]) => (os.length > 0 ? ` (${andList(os.map((o) => o.name))})` : '');
  if (!c.role_before && c.role_after) return `Given ${ROLE_NAME[c.role_after]}${branches(c.offices_after)}`;
  if (c.role_before && !c.role_after) return `Access taken away (was ${ROLE_NAME[c.role_before]}${branches(c.offices_before)})`;
  if (c.role_before && c.role_after && c.role_before !== c.role_after) {
    return `${ROLE_NAME[c.role_before]} to ${ROLE_NAME[c.role_after]}${branches(c.offices_after)}`;
  }
  return `Branches changed to ${andList(c.offices_after.map((o) => o.name))}`;
}

function History() {
  const history = useAccessHistory(true);
  if (history.isPending) return <Loading />;
  if (history.isError) return <ErrorNotice error={history.error} />;
  if (history.data.changes.length === 0) return <Empty>No changes yet.</Empty>;
  return (
    <div className="table-wrap">
      <table>
        <thead>
          <tr>
            <th>When</th>
            <th>Who</th>
            <th>What changed</th>
            <th>By</th>
          </tr>
        </thead>
        <tbody>
          {history.data.changes.map((c, i) => (
            <tr key={i}>
              <td className="small muted nowrap">{dateTime(c.at)}</td>
              <td>{c.name || (c.member_type === 'Account' ? 'A SATMAKON account' : `HolliHop ${c.member_type.toLowerCase()} ${c.member_id}`)}</td>
              <td>{changeText(c)}</td>
              <td className="small">{c.by || <span className="faint">On the server</span>}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** An account whose password isn't set yet: until when its link works. */
function SetupState({ a }: { a: Access }) {
  const now = useNow();
  const until = a.setup_expires_at;
  const live = !!until && new Date(until).getTime() > now;
  return (
    <div className="acc-setup">
      <span className={`chip ${live ? 'plain' : 'warning'}`}>{live ? 'Waiting for a password' : 'Link expired'}</span>
      {live && until && <span className="small faint">link works until {dateTime(until)}</span>}
      {!live && <span className="small faint">make a new link</span>}
    </div>
  );
}

/** A setup link, shown once: the reader copies it and sends it on. */
function LinkCard({ link, onDone }: { link: SetupLink; onDone: () => void }) {
  const url = `${window.location.origin}/setup#${link.token}`;
  const [copied, setCopied] = useState(false);
  async function copy() {
    try {
      await navigator.clipboard.writeText(url);
      setCopied(true);
    } catch {
      setCopied(false);
    }
  }
  return (
    <div className="panel acc-link" role="status">
      <div className="card-head" style={{ margin: 0 }}>
        <h2>Send this link to {link.name}</h2>
        <button type="button" className="btn link" onClick={onDone}>
          Done
        </button>
      </div>
      <p className="muted" style={{ margin: 0 }}>
        It works once, until {dateTime(link.expires_at)}. Whoever opens it sets the password, so send it to {link.name} alone, in a private
        message. Then they sign in with “SATMAKON account”, username <b>{link.username}</b>. This page won’t show the link again.
      </p>
      <div className="acc-link-row">
        <input className="input" readOnly value={url} onFocus={(e) => e.currentTarget.select()} aria-label="Setup link" />
        <button type="button" className="btn secondary" onClick={() => void copy()}>
          <Copy size={16} aria-hidden />
          {copied ? 'Copied' : 'Copy'}
        </button>
      </div>
    </div>
  );
}
