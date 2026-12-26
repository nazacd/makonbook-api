import { Star } from 'lucide-react';
import { useState } from 'react';

import type { SupportSession, SupportTeacherInput, SupportWindow } from '../api/hooks';
import { andList, msg, num, t } from '../i18n';
import { clock, formatDay, schoolDayOf } from '../lib/dates';
import { quoted, weekday } from '../school/charts';

// Words and small pieces the support lessons' pages share (spec 36).

export const SUBJECT: Record<'english' | 'math', string> = { english: msg('Reading and Writing'), math: msg('Math') };

export const subjectsText = (s: string[]) => (s.length === 0 || s.length === 2 ? t('Both subjects') : s.map((x) => t(SUBJECT[x as 'english' | 'math'])).join(', '));

/** "Wed, 9 Dec 2026, 15:00 to 16:00". */
export const sessionWhen = (s: Pick<SupportSession, 'starts_at' | 'ends_at'>) =>
  t('{day}, {start} to {end}', {
    day: formatDay(schoolDayOf(s.starts_at), { weekday: 'short', month: 'short', year: true }),
    start: clock(s.starts_at),
    end: clock(s.ends_at),
  });

export function SessionChip({ s, now }: { s: SupportSession; now: number }) {
  if (s.status === 'cancelled') return <span className="chip danger">{t('Cancelled')}</span>;
  if (s.status === 'done') return <span className="chip success">{t('Held')}</span>;
  if (now >= Date.parse(s.ends_at)) return <span className="chip warning">{t('Not closed')}</span>;
  if (now >= Date.parse(s.starts_at)) return <span className="chip accent">{t('On now')}</span>;
  return <span className="chip plain">{t('Planned')}</span>;
}

export const STUDENT_STATUS: Record<string, string> = { booked: msg('Booked'), done: msg('Came|student'), missed: msg('Didn’t come|student'), cancelled: msg('Cancelled') };

/** What changed under a teacher's booking (36.7): the lesson stands until someone moves or cancels it. */
const PROBLEM: Record<NonNullable<SupportSession['bookings'][number]['problem']>['code'], string> = {
  support_off: msg('The support teacher is off'),
  lesson: msg('A student has a lesson then'),
  support_lesson: msg('The support teacher teaches then'),
  homework_check: msg('The support teacher checks homework then'),
  hours: msg('Outside the weekly hours'),
  detached: msg('No longer the support teacher of who booked'),
};

/** The teachers who booked a session for their students, their notes, and what has changed under it since. */
export function BookedBy({ s }: { s: SupportSession }) {
  const names = [...new Set([...s.bookings.map((b) => b.teacher.name), ...s.students.flatMap((x) => (x.booked_by ? [x.booked_by.name] : []))])];
  if (names.length === 0) return null;
  return (
    <div className="small" style={{ marginTop: 4, minWidth: 160 }}>
      {t('Booked by {name}', { name: andList(names) })}
      {s.bookings.map((b) => (
        <div key={b.id} className="faint">
          {b.problem && s.status === 'scheduled' && (
            <span className="chip warning" title={b.problem.message}>
              {b.problem.sure ? t(PROBLEM[b.problem.code]) : t('A student may have a lesson then')}
            </span>
          )}
          {b.note && <div>{t('For the support teacher: {note}', { note: quoted(b.note) })}</div>}
        </div>
      ))}
    </div>
  );
}

export function Stars({ value }: { value: number }) {
  const of5 = t('{value} of 5', { value: num(value, { maximumFractionDigits: 1 }) });
  return (
    <span className="nowrap" aria-label={of5} title={of5}>
      {[1, 2, 3, 4, 5].map((i) => (
        <Star key={i} size={13} aria-hidden fill={i <= Math.round(value) ? 'currentColor' : 'none'} style={{ color: 'var(--warning)', verticalAlign: '-2px' }} />
      ))}
    </span>
  );
}

/** A week of hours to edit: a row a window. */
export function HoursEditor({ hours, saving, onSave, error }: { hours: SupportWindow[]; saving: boolean; onSave: (h: SupportWindow[]) => void; error?: React.ReactNode }) {
  const [rows, setRows] = useState<SupportWindow[]>(hours);
  const set = (i: number, w: Partial<SupportWindow>) => setRows(rows.map((r, j) => (j === i ? { ...r, ...w } : r)));
  const changed = JSON.stringify(rows) !== JSON.stringify(hours);
  return (
    <div className="stack" style={{ gap: 10 }}>
      {rows.length === 0 && <p className="small muted">{t('No hours yet: sessions are planned inside them, so add at least one window.')}</p>}
      {rows.map((r, i) => (
        <div key={i} className="toolbar" style={{ gap: 8 }}>
          <select className="select" value={r.weekday} aria-label={t('Day')} onChange={(e) => set(i, { weekday: Number(e.target.value) })} style={{ minWidth: 140 }}>
            {[0, 1, 2, 3, 4, 5, 6].map((k) => (
              <option key={k} value={k + 1}>
                {weekday(k)}
              </option>
            ))}
          </select>
          <input className="input" type="time" step={300} value={r.starts} aria-label={t('From|time')} onChange={(e) => set(i, { starts: e.target.value })} style={{ width: 120 }} />
          <span className="small muted">{t('to')}</span>
          <input className="input" type="time" step={300} value={r.ends} aria-label={t('To|time')} onChange={(e) => set(i, { ends: e.target.value })} style={{ width: 120 }} />
          <button type="button" className="btn secondary small" onClick={() => setRows(rows.filter((_, j) => j !== i))}>
            {t('Remove')}
          </button>
        </div>
      ))}
      <div className="toolbar">
        <button type="button" className="btn secondary small" disabled={rows.length >= 21} onClick={() => setRows([...rows, { weekday: rows.at(-1)?.weekday ?? 1, starts: '15:00', ends: '18:00' }])}>
          {t('Add a window')}
        </button>
        <button type="button" className="btn small" disabled={!changed || saving} onClick={() => onSave(rows)}>
          {saving ? t('Saving…') : t('Save the hours')}
        </button>
      </div>
      {error}
    </div>
  );
}

type Subject = 'english' | 'math';

/** What students read about a support teacher, as the form holds it. */
export type SupportRecord = {
  office: number;
  subjects: Subject[];
  headline: string;
  bio: string;
  languages: string;
  room: string;
  link: string;
  notice: number;
};

/** Two fields a row where they fit. */
export const FIELDS = { gridTemplateColumns: 'repeat(auto-fit, minmax(min(200px, 100%), 1fr))', gap: 12 };

export const recordInput = (r: SupportRecord, active: boolean): SupportTeacherInput => ({
  office_id: r.office,
  active,
  subjects: r.subjects.length === 2 ? [] : r.subjects,
  headline: r.headline,
  bio: r.bio,
  languages: r.languages,
  room: r.room,
  meeting_link: r.link,
  notice_hours: r.notice,
});

export function BranchAndSubjects({ value: r, onChange, offices }: { value: SupportRecord; onChange: (r: SupportRecord) => void; offices: { id: number; name: string }[] }) {
  const toggle = (s: Subject) => onChange({ ...r, subjects: r.subjects.includes(s) ? r.subjects.filter((x) => x !== s) : [...r.subjects, s] });
  return (
    <div className="grid-2" style={FIELDS}>
      <div className="field">
        <label htmlFor="s-office">{t('Branch')}</label>
        <select id="s-office" className="select" value={r.office} onChange={(e) => onChange({ ...r, office: Number(e.target.value) })}>
          {offices.map((o) => (
            <option key={o.id} value={o.id}>
              {o.name}
            </option>
          ))}
        </select>
      </div>
      <div className="field">
        <label>{t('Subjects')}</label>
        <div className="toolbar" style={{ gap: 14, minHeight: 36 }}>
          {(['english', 'math'] as const).map((s) => (
            <label key={s} className="check" style={{ fontWeight: 500 }}>
              <input type="checkbox" checked={r.subjects.includes(s)} onChange={() => toggle(s)} /> {t(SUBJECT[s])}
            </label>
          ))}
        </div>
      </div>
    </div>
  );
}

export function AboutFields({ value: r, onChange }: { value: SupportRecord; onChange: (r: SupportRecord) => void }) {
  return (
    <>
      <div className="field">
        <label htmlFor="s-headline">{t('Headline')}</label>
        <input id="s-headline" className="input" maxLength={120} value={r.headline} onChange={(e) => onChange({ ...r, headline: e.target.value })} placeholder={t('Math support, algebra and data')} />
      </div>
      <div className="field">
        <label htmlFor="s-bio">{t('About|bio')}</label>
        <textarea id="s-bio" className="textarea" rows={4} maxLength={2000} value={r.bio} onChange={(e) => onChange({ ...r, bio: e.target.value })} />
      </div>
      <div className="grid-2" style={FIELDS}>
        <div className="field">
          <label htmlFor="s-lang">{t('Languages')}</label>
          <input id="s-lang" className="input" maxLength={120} value={r.languages} onChange={(e) => onChange({ ...r, languages: e.target.value })} placeholder={t('Uzbek, Russian, English')} />
        </div>
        <div className="field">
          <label htmlFor="s-room">{t('Room')}</label>
          <input id="s-room" className="input" maxLength={80} value={r.room} onChange={(e) => onChange({ ...r, room: e.target.value })} placeholder={t('Room 4')} />
        </div>
        <div className="field">
          <label htmlFor="s-link">{t('Online lesson link')}</label>
          {/* i18n-ignore: an address, not words */}
          <input id="s-link" className="input" type="url" maxLength={500} value={r.link} onChange={(e) => onChange({ ...r, link: e.target.value })} placeholder="https://meet.google.com/…" />
        </div>
        <div className="field">
          <label htmlFor="s-notice">{t('Notice, in hours')}</label>
          <input id="s-notice" className="input" type="number" min={0} max={72} value={r.notice} onChange={(e) => onChange({ ...r, notice: Math.max(0, Math.min(72, Number(e.target.value) || 0)) })} />
        </div>
      </div>
      <p className="small muted" style={{ margin: 0 }}>
        {t('Students join a session or cancel online until this long before it starts. The teacher can change the headline, about, languages, room and link themselves.')}
      </p>
    </>
  );
}
