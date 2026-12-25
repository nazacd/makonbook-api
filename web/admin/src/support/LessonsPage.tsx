import { CalendarClock } from 'lucide-react';
import { useSearchParams } from 'react-router';

import { useSupportLessons, useSupportTeachers } from '../api/hooks';
import { Empty, ErrorNotice, Loading, PageIcon } from '../components/ui';
import { t } from '../i18n';
import { addDays, dateTime, isDate, schoolToday } from '../lib/dates';
import { useNow } from '../lib/now';
import { Sessions } from './TeacherPage';

// Every support lesson of the admin's branches (spec 36.2): the sessions
// between two days and the requests still waiting for a time.

export function SupportLessonsPage() {
  const now = useNow();
  const today = schoolToday(new Date(now));
  const [params, setParams] = useSearchParams();
  const from = isDate(params.get('from')) ? params.get('from')! : addDays(today, -7);
  const to = isDate(params.get('to')) ? params.get('to')! : addDays(today, 30);
  const teacher = Number(params.get('teacher')) || 0;
  const set = (k: string, v: string) =>
    setParams(
      (p) => {
        if (v) p.set(k, v);
        else p.delete(k);
        return p;
      },
      { replace: true },
    );
  const teachers = useSupportTeachers();
  const lessons = useSupportLessons(from, to, teacher);
  const sessions = lessons.data?.sessions ?? [];
  const upcoming = sessions.filter((s) => s.status === 'scheduled');
  const past = sessions.filter((s) => s.status !== 'scheduled').reverse();
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={CalendarClock} />
            {t('Support lessons')}
          </h1>
          <p className="muted">{t('The sessions planned in your branches by support teachers or booked by teachers, and the students still waiting for one.')}</p>
        </div>
      </div>
      <div className="toolbar">
        <label className="small muted" htmlFor="l-from">
          {t('From')}
        </label>
        <input id="l-from" className="input" type="date" value={from} max={to} onChange={(e) => set('from', e.target.value)} style={{ width: 160 }} />
        <label className="small muted" htmlFor="l-to">
          {t('to')}
        </label>
        <input id="l-to" className="input" type="date" value={to} min={from} onChange={(e) => set('to', e.target.value)} style={{ width: 160 }} />
        <select className="select" aria-label={t('Support teacher')} value={teacher} onChange={(e) => set('teacher', e.target.value === '0' ? '' : e.target.value)}>
          <option value={0}>{t('Every support teacher')}</option>
          {(teachers.data?.teachers ?? []).map((x) => (
            <option key={x.id} value={x.id}>
              {x.name}, {x.office.name}
            </option>
          ))}
        </select>
      </div>
      {lessons.isPending ? (
        <Loading />
      ) : lessons.isError ? (
        <ErrorNotice error={lessons.error} />
      ) : (
        <>
          <div className="panel">
            <h2>
              {t('Waiting for a time')} <span className="muted tabular">{lessons.data.waiting.length}</span>
            </h2>
            {lessons.data.waiting.length === 0 ? (
              <Empty>{t('Nobody is waiting.')}</Empty>
            ) : (
              <div className="table-wrap">
                <table>
                  <thead>
                    <tr>
                      <th>{t('Student')}</th>
                      <th>{t('Topic')}</th>
                      <th>{t('Teacher')}</th>
                      <th>{t('Their note')}</th>
                      <th>{t('Asked|date')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {lessons.data.waiting.map((w) => (
                      <tr key={w.id}>
                        <td>{w.student.name}</td>
                        <td>{w.topic.name}</td>
                        <td className="small">{w.teacher.name}</td>
                        <td className="small">{w.note || <span className="faint">{t('None')}</span>}</td>
                        <td className="small nowrap">{dateTime(w.created_at)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
          <Sessions title={t('Planned')} list={upcoming} now={now} empty={t('Nothing planned in these days.')} teacher />
          <Sessions title={t('Held and cancelled')} list={past} now={now} empty={t('Nothing in these days.')} teacher />
        </>
      )}
    </div>
  );
}
