import { EyeOff, SlidersHorizontal } from 'lucide-react';
import { useState } from 'react';

import { describe } from '../api/client';
import { useMe, useRatingHidden, useRatingSettings, useSaveRatingSettings, useSetRatingHidden, type RatingSettings } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { msg, t } from '../i18n';
import { dateTime } from '../lib/dates';

// The rating's rules (spec 29.6) and the students kept off the board
// (29.10). Whoever has the rating right reads and changes them.

type Field = { key: Exclude<keyof RatingSettings, 'updated_by' | 'updated_at'>; label: string; help: string; min: number; max: number; step?: number; unit?: string };

const BOARD: Field[] = [
  {
    key: 'alpha',
    label: msg('Weight of the newest rating'),
    help: msg('In a group’s month figure, the newest lesson counts this much and everything before it the rest. 0.4 means 40 %.'),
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
  { key: 'edit_days', label: msg('Days a lesson stays open'), help: msg('0: a lesson is rated on its own day, until midnight. More: that many days after it.'), min: 0, max: 14, unit: msg('days') },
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
    help: msg('For each student of a lesson that had to be rated and wasn’t. A fine keeps the amount it was made with.'),
    min: 0,
    max: 10_000_000,
    step: 500,
    unit: msg('soʻm'),
  },
  {
    key: 'reminder_hour',
    label: msg('Hour of the evening reminder'),
    help: msg('Teachers with ratings still missing that day are told once, at this hour, Tashkent time.'),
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
        <Rules key={settings.data.updated_at} saved={settings.data} />
      )}
      <Hidden />
    </div>
  );
}

function Rules({ saved }: { saved: RatingSettings }) {
  const me = useMe().data;
  const save = useSaveRatingSettings();
  const [draft, setDraft] = useState(saved);
  const canEdit = !!me?.rights.includes('rating');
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
      {group(t('What teachers must do'), DUTY)}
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
