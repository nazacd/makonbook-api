import { CalendarDays, EyeOff, SlidersHorizontal } from 'lucide-react';
import { useState } from 'react';

import { describe } from '../api/client';
import { useMe, useRatingGroups, useRatingHidden, useRatingSettings, useSaveRatingSettings, useSaveWeeklyFrom, useSetRatingHidden, type RatingSettings } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { msg, num, t, tn } from '../i18n';
import { addDays, dateTime, plainDate } from '../lib/dates';

// The rating's rules (spec 29.6) and the students kept off the board
// (29.10). Whoever has the rating right reads and changes them.

type Field = { key: Exclude<keyof RatingSettings, 'updated_by' | 'updated_at' | 'weekly_from' | 'weekly_started' | 'next_monday'>; label: string; help: string; min: number; max: number; step?: number; unit?: string };

const BOARD: Field[] = [
  {
    key: 'alpha',
    label: msg('Weight of the newest rating'),
    help: msg('In a group’s month figure, the newest rating (of a lesson, or of a week) counts this much and everything before it the rest. 0.4 means 40 %.'),
    min: 0.05,
    max: 1,
    step: 0.05,
  },
  { key: 'min_ratings', label: msg('Ratings for a group to count'), help: msg('A group counts in a student’s month once it has this many ratings in it.'), min: 1, max: 31 },
  {
    key: 'min_groups',
    label: msg('Groups for a place on the board'),
    help: msg('A student has a place once this many of their groups count. With 2, a student in one group never has a place.'),
    min: 1,
    max: 10,
  },
  { key: 'top', label: msg('Places the board shows'), help: msg('The board lists this many students, by a first name and an initial.'), min: 3, max: 200 },
];
const DUTY: Field[] = [
  { key: 'edit_days', label: msg('Extra days to rate'), help: msg('0: a lesson is rated on its own day and a week until its Sunday, until midnight. More: that many days longer. Fewer days count for weeks from the next one on: a week begun keeps the days it was given.'), min: 0, max: 14, unit: msg('days') },
  {
    key: 'required_per_week',
    label: msg('Lessons a week that must be rated'),
    help: msg('For a group that is switched on: its first lessons of each Monday-to-Sunday week.'),
    min: 1,
    max: 7,
    unit: msg('lessons'),
  },
  {
    key: 'fine_uzs',
    label: msg('Fine for a missed rating'),
    help: msg('For each student who had to be rated, for a lesson or for a week, and wasn’t. A fine keeps the amount it was made with.'),
    min: 0,
    max: 10_000_000,
    step: 500,
    unit: msg('soʻm'),
  },
  {
    key: 'reminder_hour',
    label: msg('Hour of the evening reminder'),
    help: msg('Teachers with ratings still missing are told once that evening, at this hour, Tashkent time.'),
    min: 0,
    max: 23,
    unit: msg('o’clock'),
  },
];

export function RatingSettingsPage() {
  const settings = useRatingSettings();
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={SlidersHorizontal} />
            {t('Rating rules')}
          </h1>
          <p className="muted">{t('How a month’s rating is worked out, and what teachers must do. A change applies from the moment it is saved.')}</p>
        </div>
      </div>
      {settings.isPending ? (
        <Loading />
      ) : settings.isError ? (
        <ErrorNotice error={settings.error} title={t('Couldn’t load the rules')} />
      ) : (
        <>
          <Weekly saved={settings.data} />
          <Rules key={settings.data.updated_at} saved={settings.data} />
        </>
      )}
      <Hidden />
    </div>
  );
}

// Weekly ratings (spec 29.12): the Monday they begin on. It can be moved or
// taken back until it comes; then it stays, so nothing is fined twice.
function Weekly({ saved }: { saved: RatingSettings }) {
  const me = useMe().data;
  const save = useSaveWeeklyFrom();
  const first = saved.next_monday ?? '';
  const [chosen, setChosen] = useState<string | null>(null);
  const on = useRatingGroups(undefined).data?.groups.filter((g) => g.required).length;
  const canEdit = !!me?.rights.includes('rating');
  const from = saved.weekly_from ?? null;
  const day = chosen ?? from ?? first;
  const mondays = first ? Array.from({ length: 12 }, (_, i) => addDays(first, 7 * i)) : [];
  if (from && !saved.weekly_started && !mondays.includes(from)) mondays.push(from);
  return (
    <section className="card stack" style={{ gap: 12 }}>
      <div className="card-head" style={{ margin: 0 }}>
        <h2>
          <CalendarDays size={17} aria-hidden style={{ verticalAlign: -3, marginRight: 6 }} />
          {t('Weekly ratings')}
        </h2>
        {!from ? <span className="chip plain">{t('Not set')}</span> : saved.weekly_started ? <span className="chip success">{t('On since {date}', { date: plainDate(from) })}</span> : <span className="chip accent">{t('Begins on {date}', { date: plainDate(from) })}</span>}
      </div>
      <p className="muted" style={{ margin: 0 }}>
        {t('A teacher rates each student of a group once a week, 0 to 5, by Sunday 23:59, instead of lesson by lesson. A rating of a single lesson counts for its week too.')}
      </p>
      <ul className="small muted" style={{ margin: 0, paddingLeft: 18, display: 'grid', gap: 4 }}>
        <li>{t('Only groups that are switched on under Lesson calendars must be rated. Each student missed is one fine of {amount} soʻm a week.', { amount: num(saved.fine_uzs) })}</li>
        <li>{t('Nobody is fined for a week without lessons, for a student who was absent from every lesson or who joined on the day of the last one.')}</li>
        <li>{t('A holiday week: mark it as off under Weekly ratings, for a branch or the whole school, until it is counted. When the platform can’t be sure what happened (HolliHop’s lesson days weren’t read, or it was down on Sunday evening), the week isn’t counted and nobody is fined.')}</li>
        <li>{t('Only the main teacher pays a week’s fines: the one with the most of the group’s lessons that week. A substitute owes nothing; teachers with equally many lessons share them.')}</li>
        <li>{t('A week is counted on Monday at 12:00, so ratings from a phone that had no connection can still come. Extra days move that too.')}</li>
        <li>{t('The weeks before the Monday you choose stay as they are, with the rules of today.')}</li>
      </ul>
      {saved.weekly_started ? (
        <p className="small" style={{ margin: 0 }}>
          {t('It has begun, so the day can’t be changed any more. To stop asking a group for ratings, switch it off under Lesson calendars.')}
        </p>
      ) : (
        canEdit && (
          <form
            className="toolbar"
            style={{ gap: 8, flexWrap: 'wrap' }}
            onSubmit={(e) => {
              e.preventDefault();
              const ask = t('Begin weekly ratings on Monday, {date}? You can change it until then, not after.', { date: plainDate(day) });
              const who = on === undefined ? '' : '\n\n' + tn(on, '{n} group is switched on. Each student missed in a week will be a fine of {amount} soʻm.', '{n} groups are switched on. Each student missed in a week will be a fine of {amount} soʻm.', { amount: num(saved.fine_uzs) });
              if (window.confirm(ask + who)) save.mutate(day, { onSuccess: () => setChosen(null) });
            }}>
            <label className="toolbar" style={{ gap: 8 }}>
              <span>{t('Begin on Monday')}</span>
              <select className="select" value={day} onChange={(e) => setChosen(e.target.value)}>
                {mondays.map((d) => (
                  <option key={d} value={d}>
                    {plainDate(d)}
                  </option>
                ))}
              </select>
            </label>
            <button className="btn" disabled={save.isPending || day === from || !day}>
              {save.isPending ? t('Saving…') : from ? t('Change the day') : t('Set the day')}
            </button>
            {from && (
              <button type="button" className="btn secondary" disabled={save.isPending} onClick={() => save.mutate(null, { onSuccess: () => setChosen(null) })}>
                {t('Don’t begin')}
              </button>
            )}
          </form>
        )
      )}
      {!saved.weekly_started && <Notice tone="warning">{t('First make sure that the teachers have the new version of the app: only it can rate a week.')}</Notice>}
      {save.isError && (
        <Notice tone="error" title={t('Couldn’t save')}>
          {describe(save.error)}
        </Notice>
      )}
    </section>
  );
}

function Rules({ saved }: { saved: RatingSettings }) {
  const me = useMe().data;
  const save = useSaveRatingSettings();
  const [draft, setDraft] = useState(saved);
  const canEdit = !!me?.rights.includes('rating');
  // Once a week is rated as a whole, no lesson has to be rated by itself.
  const duty = DUTY.filter((f) => f.key !== 'required_per_week' || !saved.weekly_started);
  const changed = [...BOARD, ...DUTY].some((f) => draft[f.key] !== saved[f.key]);
  const group = (title: string, fields: Field[]) => (
    <section className="card stack" style={{ gap: 14 }}>
      <h2 style={{ margin: 0 }}>{title}</h2>
      {fields.map((f) => (
        <label key={f.key} className="field setting">
          <span>
            <strong>{t(f.label)}</strong>
            <span className="small muted" style={{ display: 'block' }}>
              {t(f.help)}
            </span>
          </span>
          <span className="toolbar" style={{ gap: 6 }}>
            <input className="input" style={{ width: 120, textAlign: 'right' }} type="number" min={f.min} max={f.max} step={f.step ?? 1} value={draft[f.key]} disabled={!canEdit} onChange={(e) => setDraft({ ...draft, [f.key]: e.target.value === '' ? 0 : Number(e.target.value) })} />
            <span className="small muted" style={{ width: 52 }}>
              {f.unit ? t(f.unit) : ''}
            </span>
          </span>
        </label>
      ))}
    </section>
  );
  return (
    <form
      className="stack"
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate(draft);
      }}>
      {!canEdit && <Notice>{t('Only a manager, the CEO or the IT moderator changes the rules.')}</Notice>}
      {group(t('The month and the board'), BOARD)}
      {group(t('What teachers must do'), duty)}
      {save.isError && (
        <Notice tone="error" title={t('Couldn’t save')}>
          {describe(save.error)}
        </Notice>
      )}
      <div className="toolbar" style={{ justifyContent: 'space-between' }}>
        <span className="small faint">
          {saved.updated_by ? t('Last changed by {name}, {when}', { name: saved.updated_by, when: dateTime(saved.updated_at) }) : t('These are the rules the platform started with.')}
        </span>
        {canEdit && (
          <span className="toolbar">
            {changed && (
              <button type="button" className="btn link" onClick={() => setDraft(saved)}>
                {t('Undo')}
              </button>
            )}
            <button className="btn" disabled={!changed || save.isPending}>
              {save.isPending ? t('Saving…') : t('Save the rules')}
            </button>
          </span>
        )}
      </div>
    </form>
  );
}

function Hidden() {
  const [find, setFind] = useState('');
  const q = find.trim().length >= 2 ? find.trim() : '';
  const list = useRatingHidden(q);
  const set = useSetRatingHidden();
  const students = list.data?.students ?? [];
  return (
    <section className="card stack" style={{ gap: 12 }}>
      <div className="card-head" style={{ margin: 0 }}>
        <h2>
          <EyeOff size={17} aria-hidden style={{ verticalAlign: -3, marginRight: 6 }} />
          {t('Kept off the board')}
        </h2>
        <input className="input" type="search" placeholder={t('Find a student by name')} aria-label={t('Find a student')} value={find} onChange={(e) => setFind(e.target.value)} />
      </div>
      <p className="small muted" style={{ margin: 0 }}>
        {t('A student kept off the board still sees their own figure, and that they aren’t shown. The others move up.')}
      </p>
      {set.isError && (
        <Notice tone="error" title={t('Couldn’t save')}>
          {describe(set.error)}
        </Notice>
      )}
      {list.isPending ? (
        <Loading />
      ) : list.isError ? (
        <ErrorNotice error={list.error} />
      ) : students.length === 0 ? (
        <Empty>{q ? t('No student with that name in your branches.') : t('Nobody is kept off the board.')}</Empty>
      ) : (
        <div className="table-wrap">
          <table>
            <tbody>
              {students.map((s) => (
                <tr key={s.client_id}>
                  <td>
                    {s.last_name} {s.first_name}
                    {s.hidden_by && (
                      <div className="small faint">
                        {s.hidden_at ? t('Kept off by {name}, {when}', { name: s.hidden_by, when: dateTime(s.hidden_at) }) : t('Kept off by {name}', { name: s.hidden_by })}
                      </div>
                    )}
                  </td>
                  <td style={{ textAlign: 'right' }}>
                    {s.hidden ? <span className="chip warning">{t('Off the board')}</span> : <span className="chip plain">{t('On the board')}</span>}{' '}
                    <button className="btn secondary small" disabled={set.isPending} onClick={() => set.mutate({ clientId: s.client_id, hidden: !s.hidden })}>
                      {s.hidden ? t('Let back') : t('Keep off')}
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
