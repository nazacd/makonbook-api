import { useState, type FormEvent } from 'react';
import { Link } from 'react-router';

import { ApiError } from '../api/client';
import { useAttached, useChangeSupportAccount, useSwitchSupport, type SupportTeacherDetail } from '../api/hooks';
import { Empty, ErrorNotice, Notice } from '../components/ui';
import { msg, t, tn } from '../i18n';
import { dateTime } from '../lib/dates';
import { useNow } from '../lib/now';
import { FIELDS } from './common';
import { PhoneNotice } from './PhoneNotice';

// A support teacher whose account the office made (spec 36.6): who they are
// and how they sign in, switching anyone off and on, and what was done.

/** The last 4 digits of the number: the first password. */
export const firstPassword = (phone: string) => phone.slice(-4);

export function AccountPanel({ data, account }: { data: SupportTeacherDetail; account: NonNullable<SupportTeacherDetail['account']> }) {
  const change = useChangeSupportAccount(data.profile.id);
  const [first, setFirst] = useState(account.first_name);
  const [last, setLast] = useState(account.last_name);
  const [phone, setPhone] = useState(account.phone);
  const changed = first.trim() !== account.first_name || last.trim() !== account.last_name || phone.trim() !== account.phone;
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (phone.trim() !== account.phone && !data.off_at && !window.confirm(t('Change the phone? They are signed out everywhere and sign in with the new number.'))) return;
    change.mutate({ first_name: first, last_name: last, phone });
  };
  return (
    <form className="panel" onSubmit={submit}>
      <h2>{t('Account')}</h2>
      <p className="small muted" style={{ margin: 0 }}>
        {data.off_at
          ? t('Switched off: they can’t sign in.')
          : account.own_password
            ? t('They sign in with {phone} and the password they chose.', { phone: account.phone })
            : t('The first time they sign in with {phone} and the password {password}, the last 4 digits of the phone, and choose a password of their own.', {
                phone: account.phone,
                password: firstPassword(account.phone),
              })}
      </p>
      <div className="grid-2" style={FIELDS}>
        <div className="field">
          <label htmlFor="a-first">{t('First name')}</label>
          <input id="a-first" className="input" required maxLength={60} value={first} onChange={(e) => setFirst(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="a-last">{t('Last name')}</label>
          <input id="a-last" className="input" required maxLength={60} value={last} onChange={(e) => setLast(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="a-phone">{t('Phone')}</label>
          <input id="a-phone" className="input" type="tel" required value={phone} onChange={(e) => setPhone(e.target.value)} />
        </div>
      </div>
      <p className="small muted" style={{ margin: 0 }}>
        {t('HolliHop doesn’t list them. When it does, with the same phone and name, this account becomes that teacher’s by itself, with everything in it.')}
      </p>
      {change.isError && <PhoneNotice error={change.error} title={t('Not saved')} />}
      <div className="toolbar">
        <button className="btn" type="submit" disabled={!changed || change.isPending}>
          {change.isPending ? t('Saving…') : t('Save')}
        </button>
      </div>
    </form>
  );
}

/** HolliHop deleted their card: the way back is a new account. */
export function DeletedNotice() {
  return (
    <Notice tone="warning" title={t('Gone from HolliHop')}>
      <p style={{ margin: '0 0 6px' }}>
        {t('HolliHop no longer has their card, so they can’t be switched on. If they work here again, add them as a new support teacher with the same phone. What they did before stays on this page.')}
      </p>
      <Link to="/support/teachers?add=new">{t('Add a new support teacher')}</Link>
    </Notice>
  );
}

/** Switches off (saying what goes with it), or says who did and switches on. */
export function SwitchPanel({ data }: { data: SupportTeacherDetail }) {
  const p = data.profile;
  const here = data.account !== null;
  const sw = useSwitchSupport(p.id);
  const attached = useAttached(p.id);
  const now = useNow();
  const [asking, setAsking] = useState(false);
  const [reason, setReason] = useState('');

  if (data.off_at || data.can_switch_on) {
    return (
      <Notice tone="warning" title={!data.off_at ? t('Can’t sign in now') : here ? t('The account is switched off') : t('No longer a support teacher')}>
        <p style={{ margin: '0 0 10px' }}>
          {data.off_at && data.off_by && <>{t('Switched off by {who} on {when}.', { who: data.off_by, when: dateTime(data.off_at) })} </>}
          {here
            ? t('They can’t sign in and students don’t find them. The history stays.')
            : !data.off_at
              ? t('HolliHop has no lessons for them, and they were let go. Switch them on, and they stay a support teacher.')
              : data.employed
                ? t('They are a teacher as before, only without support lessons and homework checks. The history stays.')
                : data.can_switch_on
                  ? t('HolliHop has no lessons for them, so they can’t sign in either. The history stays.')
                  : t('HolliHop has no lessons for them now, or says they left, so they can’t be switched on. The history stays.')}
        </p>
        {sw.isError && <PhoneNotice error={sw.error} title={t('Not switched on')} />}
        {data.can_switch_on && (
          <button
            className="btn small"
            disabled={sw.isPending}
            onClick={() =>
              window.confirm(
                !data.off_at
                  ? t('Switch {name} on again? They sign in with the last 4 digits of the phone.', { name: p.name })
                  : here || !data.employed
                  ? t('Switch {name} on again? They sign in with the last 4 digits of the phone, and their teachers are attached again by hand.', { name: p.name })
                  : t('Switch {name} on again? Their teachers are attached again by hand.', { name: p.name }),
              ) && sw.mutate({ on: true }, { onSuccess: sw.refresh })
            }>
            {sw.isPending ? t('Saving…') : t('Switch on')}
          </button>
        )}
      </Notice>
    );
  }

  // What the API counted, when something came in between.
  const counted = sw.error instanceof ApiError && sw.error.code === 'support_confirm' ? sw.error.more : undefined;
  const sessions = counted?.sessions ?? data.sessions.filter((s) => s.status === 'scheduled' && now < Date.parse(s.starts_at)).length;
  const waiting = counted?.waiting ?? data.waiting.reduce((n, w) => n + w.requests.length, 0);
  const teachers = counted?.teachers ?? attached.data?.teachers.length ?? 0;
  const some = sessions + waiting + teachers > 0;
  return (
    <div className="panel">
      <div className="setting">
        <span>
          <b>{here ? t('Switch off the account') : t('Switch off the support role')}</b>
          <div className="small muted">
            {here
              ? t('When they leave: they are signed out everywhere and can’t sign in, and students no longer find them. The history stays, and the account can be switched on again.')
              : t('They stay a teacher, only without support lessons and homework checks. The history stays, and the role can be switched on again.')}
          </div>
          {data.joined && (
            <div className="small" style={{ marginTop: 6 }}>
              {t('When they leave SATMAKON, use “Switch off” here: ending their lessons in HolliHop doesn’t end their access by itself.')}
            </div>
          )}
        </span>
        {!asking && (
          <button className="btn danger" onClick={() => setAsking(true)}>
            {t('Switch off')}
          </button>
        )}
      </div>
      {asking && (
        <div className="stack" style={{ gap: 12 }}>
          <Notice tone="warning" title={t('Switch {name} off?', { name: p.name })}>
            {some ? (
              <ul style={{ margin: '4px 0 0', paddingLeft: 18 }}>
                {sessions > 0 && <li>{tn(sessions, '{n} planned lesson is cancelled, and its students are told.', '{n} planned lessons are cancelled, and their students are told.')}</li>}
                {waiting > 0 && <li>{tn(waiting, '{n} waiting request is cancelled, and the student is told.', '{n} waiting requests are cancelled, and the students are told.')}</li>}
                {teachers > 0 && <li>{tn(teachers, '{n} teacher is left without a support teacher.', '{n} teachers are left without a support teacher.')}</li>}
              </ul>
            ) : (
              t('They have no lessons planned, no requests waiting and no teachers they serve.')
            )}
          </Notice>
          {sessions + waiting > 0 && (
            <div className="field">
              <label htmlFor="off-reason">{t('Why (the students read it, optional)')}</label>
              <input id="off-reason" className="input" maxLength={300} value={reason} onChange={(e) => setReason(e.target.value)} />
            </div>
          )}
          {sw.isError && !counted && <ErrorNotice error={sw.error} title={t('Not switched off')} />}
          <div className="toolbar">
            <button className="btn danger" disabled={sw.isPending || attached.isPending} onClick={() => sw.mutate({ on: false, confirm: some, reason: reason.trim() }, { onSuccess: sw.refresh })}>
              {sw.isPending ? t('Saving…') : t('Switch off')}
            </button>
            <button className="btn secondary" onClick={() => setAsking(false)}>
              {t('Keep|on')}
            </button>
          </div>
        </div>
      )}
    </div>
  );
}

const FIELD: Record<string, string> = {
  name: msg('Name'),
  phone: msg('Phone'),
  office: msg('Branch'),
  subjects: msg('Subjects'),
  headline: msg('Headline'),
  bio: msg('About|bio'),
  languages: msg('Languages'),
  room: msg('Room'),
  meeting_link: msg('Online lesson link'),
  notice_hours: msg('Notice, in hours'),
};

const DROPPED: Record<string, string> = {
  password: msg('the teacher’s password'),
  username: msg('one username'),
  email: msg('one email'),
  telegram: msg('one Telegram account'),
  photo: msg('one photo'),
  support_profile: msg('one support profile'),
};

type Entry = SupportTeacherDetail['log'][number];

/** One change in words: a line, and the details under it. */
function words({ action, detail: d }: Entry): [string, string[]] {
  switch (action) {
    case 'added':
      return [d.made_here ? t('Added here, without HolliHop') : t('Added from HolliHop'), []];
    case 'hours':
      return [t('Changed the weekly hours'), []];
    case 'photo':
      return [d.removed ? t('Removed the public photo') : t('Set the public photo'), []];
    case 'removed':
      return [t('Taken off the list'), []];
    case 'attached':
      return [t('Attached to {teacher}', { teacher: d.teacher ?? '' }), []];
    case 'detached':
      return [t('Detached from {teacher}', { teacher: d.teacher ?? '' }), []];
    case 'on':
      return [t('Switched on'), []];
    case 'off': {
      const more: string[] = [];
      if (d.sessions) more.push(tn(d.sessions, '{n} planned lesson cancelled', '{n} planned lessons cancelled'));
      if (d.waiting) more.push(tn(d.waiting, '{n} waiting request cancelled', '{n} waiting requests cancelled'));
      if (d.teachers?.length) more.push(t('Detached from {teacher}', { teacher: d.teachers.join(', ') }));
      if (d.reason) more.push(t('Why: {reason}', { reason: d.reason }));
      return [t('Switched off'), more];
    }
    case 'joined':
      return [
        t('Joined to the HolliHop teacher with the same phone'),
        [
          ...(d.dropped?.length ? [t('Both had these, and one of each was kept: {what}', { what: d.dropped.map((x) => t(DROPPED[x] ?? x)).join(', ') })] : []),
          ...(d.served_each_other ? [t('One was the other’s support teacher: detached')] : []),
          ...(d.overlaps ?? []).map((o) => t('Lessons at one hour, both kept: {when}, {topics}', { when: dateTime(o.starts_at), topics: o.topics.join(', ') })),
        ],
      ];
    case 'left_apart':
      return [t('Said to be someone else than the HolliHop person with the same phone'), []];
    case 'changed': {
      const more: string[] = [];
      if (d.name_to) more.push(t('Name: {from} to {to}', { from: d.name_from ?? '', to: d.name_to }));
      if (d.phone_to) more.push(t('Phone: {from} to {to}', { from: d.phone_from ?? '', to: d.phone_to }));
      if (d.office_to) more.push(t('Branch: {from} to {to}', { from: d.office_from ?? '', to: d.office_to }));
      if (d.active !== undefined) more.push(d.active ? t('Students find them') : t('Hidden from students'));
      const rest = (d.fields ?? []).filter((f) => !['name', 'phone', 'office', 'active'].includes(f) && FIELD[f]);
      if (rest.length) more.push(rest.map((f) => t(FIELD[f]!)).join(', '));
      return [t('Changed'), more];
    }
    default:
      return [action, []];
  }
}

export function SupportLog({ log }: { log: Entry[] }) {
  return (
    <div className="panel">
      <h2>{t('What the office did')}</h2>
      {log.length === 0 ? (
        <Empty>{t('Nothing yet.')}</Empty>
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>{t('When')}</th>
                <th>{t('Who')}</th>
                <th>{t('What')}</th>
              </tr>
            </thead>
            <tbody>
              {log.map((e, i) => {
                const [line, more] = words(e);
                return (
                  <tr key={i}>
                    <td className="small nowrap">{dateTime(e.at)}</td>
                    <td className="small">{e.by === 'HolliHop sync' ? t('HolliHop sync') : e.by}</td>
                    <td className="small">
                      {line}
                      {more.map((m) => (
                        <div key={m} className="faint">
                          {m}
                        </div>
                      ))}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
