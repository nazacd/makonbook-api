import { CalendarCheck } from 'lucide-react';
import { Link, useNavigate, useSearchParams } from 'react-router';

import { useLessons, type Lesson } from '../api/hooks';
import { Empty, ErrorNotice, Loading, OfficeSelect, Stat, useOfficeParam, PageIcon } from '../components/ui';
import { msg, num, t, tx } from '../i18n';
import { addDays, cap, isDate, longDate, schoolToday } from '../lib/dates';
import { useNow } from '../lib/now';

type Phase = 'taken' | 'open' | 'missed' | 'upcoming' | 'individual' | 'empty';

function phaseOf(l: Lesson, now: number): Phase {
  // Individual and pair lessons: attendance stays in HolliHop. (Online
  // lessons never reach the panel.)
  if (!l.attendance_enabled) return 'individual';
  if (l.session) return l.session.status === 'open' ? 'open' : 'taken';
  // Only newly opened groups come with nobody on the list; nothing to take.
  if (l.students === 0) return 'empty';
  return now > Date.parse(l.ends_at) ? 'missed' : 'upcoming';
}

const PHASE: Record<Phase, { label: string; tone: string }> = {
  taken: { label: msg('Taken|attendance'), tone: 'success' },
  open: { label: msg('In progress'), tone: 'accent' },
  missed: { label: msg('Not taken'), tone: 'warning' },
  upcoming: { label: msg('Upcoming'), tone: '' },
  individual: { label: msg('Individual'), tone: 'plain' },
  empty: { label: msg('No students'), tone: 'plain' },
};

// Every lesson of a day in the admin's branches, with how attendance went.
export function LessonsPage() {
  const [params, setParams] = useSearchParams();
  const [officeId, setOfficeId] = useOfficeParam();
  const now = useNow();
  const today = schoolToday(new Date(now));
  const raw = params.get('date');
  const date = isDate(raw) ? raw : today;
  const lessons = useLessons(date, officeId);
  const navigate = useNavigate();

  const setDate = (d: string) =>
    setParams(
      (p) => {
        if (d === today) p.delete('date');
        else p.set('date', d);
        return p;
      },
      { replace: true },
    );

  const list = lessons.data?.lessons ?? [];
  const phases = list.map((l) => phaseOf(l, now));
  const count = (p: Phase) => phases.filter((x) => x === p).length;
  const totals = list.reduce(
    (sum, l) => ({
      present: sum.present + (l.counts?.present ?? 0),
      late: sum.late + (l.counts?.late ?? 0),
      absent: sum.absent + (l.counts?.absent ?? 0),
    }),
    { present: 0, late: 0, absent: 0 },
  );

  // Group by branch, in the order the API sends (branch, then time).
  const groups: { office: string; rows: { lesson: Lesson; phase: Phase }[] }[] = [];
  list.forEach((lesson, i) => {
    const office = lesson.office || t('No branch');
    let g = groups[groups.length - 1];
    if (!g || g.office !== office) {
      g = { office, rows: [] };
      groups.push(g);
    }
    g.rows.push({ lesson, phase: phases[i]! });
  });

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={CalendarCheck} />
            {date === today ? t('Today') : cap(longDate(date))}</h1>
          <p className="muted">{date === today ? cap(longDate(date)) : t('Lessons and their attendance')}</p>
        </div>
        <div className="toolbar">
          <OfficeSelect value={officeId} onChange={setOfficeId} />
          <button className="btn secondary" onClick={() => setDate(addDays(date, -1))} aria-label={t('Previous day')}>
            ‹
          </button>
          <label>
            <span className="visually-hidden">{t('Date')}</span>
            <input className="input" type="date" value={date} onChange={(e) => isDate(e.target.value) && setDate(e.target.value)} />
          </label>
          <button className="btn secondary" onClick={() => setDate(addDays(date, 1))} aria-label={t('Next day')}>
            ›
          </button>
          {date !== today && (
            <button className="btn secondary" onClick={() => setDate(today)}>
              {t('Today')}
            </button>
          )}
        </div>
      </div>

      {lessons.isPending ? (
        <Loading />
      ) : lessons.isError ? (
        <ErrorNotice error={lessons.error} title={t('Couldn’t load the lessons')} />
      ) : list.length === 0 ? (
        <div className="table-wrap">
          <Empty>{t('No lessons on this day in HolliHop.')}</Empty>
        </div>
      ) : (
        <>
          <div className="stats">
            <Stat value={list.length} label={t('Lessons')} />
            <Stat value={count('taken') + count('open')} label={t('Attendance taken')} />
            <Stat value={count('missed')} label={t('Not taken')} />
            <Stat value={totals.present + totals.late} label={totals.late ? t('Attended ({n} late)', { n: num(totals.late) }) : t('Attended')} />
            <Stat value={totals.absent} label={t('Absent')} />
          </div>

          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{t('Time')}</th>
                  <th>{t('Group')}</th>
                  <th>{t('Teacher')}</th>
                  <th>{t('Room')}</th>
                  <th className="num">{t('Students')}</th>
                  <th>{t('Attendance')}</th>
                </tr>
              </thead>
              <tbody>
                {groups.map((g) => [
                  groups.length > 1 && (
                    <tr key={`office-${g.office}`} className="group-row">
                      <td colSpan={6}>{g.office}</td>
                    </tr>
                  ),
                  ...g.rows.map(({ lesson: l, phase }) => {
                    const open = l.session ? () => navigate(`/sessions/${l.session!.id}`) : undefined;
                    return (
                      <tr
                        key={l.group_id}
                        className={open ? 'clickable' : undefined}
                        onClick={open}
                        onKeyDown={(e) => open && (e.key === 'Enter' || e.key === ' ') && open()}
                        tabIndex={open ? 0 : undefined}
                        aria-label={open ? t('{group}: open attendance', { group: l.group_name }) : undefined}>
                        <td className="tabular nowrap">
                          {l.begin_time}–{l.end_time}
                        </td>
                        <td>
                          <div>{l.group_name}</div>
                          <div className="small faint">{l.discipline}</div>
                        </td>
                        <td>{l.teachers.join(', ') || <span className="faint">—</span>}</td>
                        <td>{l.classroom || <span className="faint">—</span>}</td>
                        <td className="num">{l.students}</td>
                        <td>
                          <div className="toolbar">
                            <span className={`chip ${PHASE[phase].tone}`}>{t(PHASE[phase].label)}</span>
                            {l.counts && (
                              <span className="small muted tabular">
                                {[
                                  t('{n}/{total} attended', { n: l.counts.present + l.counts.late, total: l.students }),
                                  l.counts.late > 0 && t('{n} late', { n: l.counts.late }),
                                  l.counts.absent > 0 && t('{n} absent', { n: l.counts.absent }),
                                ]
                                  .filter(Boolean)
                                  .join(', ')}
                              </span>
                            )}
                          </div>
                        </td>
                      </tr>
                    );
                  }),
                ])}
              </tbody>
            </table>
          </div>
          {count('missed') > 0 && (
            <p className="small faint" style={{ margin: 0 }}>
              {t('“Not taken”: the teacher didn’t start attendance in the app. Mark that lesson in HolliHop.')}
            </p>
          )}
          <p className="small faint" style={{ margin: 0 }}>
            {tx('Groups with no teacher, or finished groups still on HolliHop’s schedule, aren’t listed here: see {link}.', {
              link: <Link to="/issues">{t('HolliHop issues')}</Link>,
            })}
          </p>
        </>
      )}
    </div>
  );
}
