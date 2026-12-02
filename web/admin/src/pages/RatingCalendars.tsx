import { CalendarRange, Trash2 } from 'lucide-react';
import { Fragment, useState } from 'react';

import { describe } from '../api/client';
import { useDeleteRatingException, useRatingGroups, useSetRatingException, useSetRatingRequired, type RatingGroup } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, OfficeSelect, PageIcon, useOfficeParam } from '../components/ui';
import { shortDate } from '../lib/dates';

// Lesson calendars (spec 29.7): which groups' lessons must be rated, and the
// changes to their lesson days. The days themselves are HolliHop's schedule:
// here an admin only switches a group on, cancels a day or adds a lesson.

const WEEKDAY: Record<string, string> = { mon: 'Mon', tue: 'Tue', wed: 'Wed', thu: 'Thu', fri: 'Fri', sat: 'Sat', sun: 'Sun' };
type Show = 'all' | 'on' | 'off';

export function RatingCalendarsPage() {
  const [officeId, setOfficeId] = useOfficeParam();
  const groups = useRatingGroups(officeId);
  const setRequired = useSetRatingRequired();
  const [show, setShow] = useState<Show>('all');
  const [find, setFind] = useState('');
  const [open, setOpen] = useState<number | null>(null);

  const all = groups.data?.groups ?? [];
  const needle = find.trim().toLowerCase();
  const shown = all.filter((g) => (show === 'all' || (show === 'on') === g.required) && (!needle || g.name.toLowerCase().includes(needle) || g.teachers.some((t) => t.toLowerCase().includes(needle))));
  const off = shown.filter((g) => !g.required);
  const on = all.filter((g) => g.required).length;

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={CalendarRange} />
            Lesson calendars
          </h1>
          <p className="muted">Which groups’ lessons must be rated. Lesson days come from HolliHop’s schedule; cancel a day or add a lesson here.</p>
        </div>
        <div className="toolbar">
          <OfficeSelect value={officeId} onChange={setOfficeId} />
          <input className="input" type="search" placeholder="Group or teacher" aria-label="Find a group" value={find} onChange={(e) => setFind(e.target.value)} />
        </div>
      </div>

      <div className="toolbar" style={{ justifyContent: 'space-between' }}>
        <div className="seg" role="tablist" aria-label="Which groups">
          {(['all', 'on', 'off'] as const).map((s) => (
            <button key={s} role="tab" aria-selected={show === s} className={show === s ? 'on' : ''} onClick={() => setShow(s)}>
              {{ all: 'All', on: 'Must be rated', off: 'Not required' }[s]}
              <span className="count">{{ all: all.length, on, off: all.length - on }[s]}</span>
            </button>
          ))}
        </div>
        {off.length > 0 && (
          <button className="btn secondary" disabled={setRequired.isPending} onClick={() => window.confirm(`Switch on ${off.length} ${off.length === 1 ? 'group' : 'groups'}? Their first lessons of each week will have to be rated, and missed ratings are fined.`) && setRequired.mutate({ ids: off.map((g) => g.id), required: true })}>
            {setRequired.isPending ? 'Saving…' : `Switch on the ${off.length} shown`}
          </button>
        )}
      </div>
      {setRequired.isError && (
        <Notice tone="error" title="Couldn’t save">
          {describe(setRequired.error)}
        </Notice>
      )}

      {groups.isPending ? (
        <Loading />
      ) : groups.isError ? (
        <ErrorNotice error={groups.error} title="Couldn’t load the groups" />
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>Group</th>
                <th>Teachers</th>
                <th>Lesson days</th>
                <th title="This week’s lessons after the changes. The ones in bold must be rated when the group is switched on.">This week</th>
                <th>Changes</th>
                <th>Must be rated</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((g) => (
                <Fragment key={g.id}>
                  <tr>
                    <td style={{ minWidth: 220 }}>
                      <strong>{g.name}</strong>
                      <div className="small faint">{g.office || 'No branch'}</div>
                    </td>
                    <td className="small">{g.teachers.join(', ') || <span className="faint">Nobody on the schedule</span>}</td>
                    <td className="small nowrap">{g.weekdays.map((d) => WEEKDAY[d]).join(' · ') || <span className="faint">None</span>}</td>
                    <td className="small">
                      {g.week.length === 0 ? (
                        <span className="faint">No lessons</span>
                      ) : (
                        g.week.map((d, i) => (
                          <Fragment key={d.date}>
                            {i > 0 && <span className="faint"> · </span>}
                            <span className="nowrap" style={{ fontWeight: d.mandatory ? 800 : 400, color: d.mandatory ? undefined : 'var(--text-3)' }}>
                              {shortDate(d.date)}
                            </span>
                          </Fragment>
                        ))
                      )}
                    </td>
                    <td>
                      <button className="btn link nowrap" aria-expanded={open === g.id} onClick={() => setOpen(open === g.id ? null : g.id)}>
                        {g.exceptions.length > 0 ? `${g.exceptions.length} ${g.exceptions.length === 1 ? 'change' : 'changes'}` : 'Change a day'}
                      </button>
                    </td>
                    <td>
                      <button
                        className={`switch ${g.required ? 'on' : ''}`}
                        role="switch"
                        aria-checked={g.required}
                        aria-label={`${g.name}: lessons must be rated`}
                        title={g.updated_by ? `Last switched by ${g.updated_by}` : undefined}
                        disabled={setRequired.isPending}
                        onClick={() => setRequired.mutate({ ids: [g.id], required: !g.required })}>
                        <span />
                      </button>
                    </td>
                  </tr>
                  {open === g.id && (
                    <tr>
                      <td colSpan={6} style={{ background: 'var(--surface-2)' }}>
                        <Changes group={g} today={groups.data.today} />
                      </td>
                    </tr>
                  )}
                </Fragment>
              ))}
              {shown.length === 0 && (
                <tr>
                  <td colSpan={6}>
                    <Empty>{all.length === 0 ? 'No groups with lessons in these branches.' : 'No groups match.'}</Empty>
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

function Changes({ group: g, today }: { group: RatingGroup; today: string }) {
  const save = useSetRatingException();
  const remove = useDeleteRatingException();
  const [date, setDate] = useState(today);
  const [action, setAction] = useState<'cancelled' | 'added'>('cancelled');
  const [reason, setReason] = useState('');
  return (
    <div className="stack" style={{ gap: 10 }}>
      {g.exceptions.length > 0 && (
        <ul style={{ margin: 0, padding: 0, listStyle: 'none' }} className="stack">
          {g.exceptions.map((e) => (
            <li key={e.date} className="toolbar" style={{ gap: 10 }}>
              <span className={`chip ${e.action === 'cancelled' ? 'danger' : 'success'}`}>{e.action === 'cancelled' ? 'No lesson' : 'Extra lesson'}</span>
              <strong className="nowrap">{shortDate(e.date)}</strong>
              <span className="small muted">
                {e.reason || 'No reason given'} · {e.created_by}
              </span>
              {e.date >= today && (
                <button className="icon-btn" aria-label={`Take back the change of ${shortDate(e.date)}`} title="Take this change back" disabled={remove.isPending} onClick={() => remove.mutate({ id: g.id, date: e.date })}>
                  <Trash2 size={15} />
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
      <form
        className="toolbar"
        style={{ gap: 8, flexWrap: 'wrap' }}
        onSubmit={(e) => {
          e.preventDefault();
          save.mutate({ id: g.id, date, action, reason }, { onSuccess: () => setReason('') });
        }}>
        <input className="input" type="date" min={today} value={date} onChange={(e) => setDate(e.target.value)} aria-label="Day" required />
        <select className="select" value={action} onChange={(e) => setAction(e.target.value as 'cancelled' | 'added')} aria-label="What changes">
          <option value="cancelled">No lesson that day</option>
          <option value="added">An extra lesson</option>
        </select>
        <input className="input" style={{ flex: 1, minWidth: 180 }} placeholder="Why (a holiday, a make-up lesson…)" maxLength={220} value={reason} onChange={(e) => setReason(e.target.value)} aria-label="Reason" />
        <button className="btn" disabled={save.isPending}>
          {save.isPending ? 'Saving…' : 'Save the change'}
        </button>
      </form>
      {(save.isError || remove.isError) && (
        <Notice tone="error" title="Couldn’t save">
          {describe(save.error ?? remove.error)}
        </Notice>
      )}
      <p className="small faint" style={{ margin: 0 }}>
        Today and later days only. A past lesson that shouldn’t have counted: waive its fines under Missed ratings.
      </p>
    </div>
  );
}
