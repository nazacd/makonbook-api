import { Hourglass } from 'lucide-react';
import { Link, useSearchParams } from 'react-router';

import { useAdminCourses, useCourseGroups, type CourseGroup, type FlowState } from '../api/hooks';
import { Empty, ErrorNotice, Loading, OfficeSelect, PageIcon, Stat, useOfficeParam } from '../components/ui';
import { msg, t, tn } from '../i18n';
import { plainDate } from '../lib/dates';

// The managers' delays (spec 42.6): every group of a live course in the
// admin's branches, where its lesson flow is, the extra stops its teachers
// added (each one a lesson of delay), and when the course should end and is
// now expected to.

export const FLOW_STATE: Record<FlowState, { label: string; tone: string }> = {
  not_yet: { label: msg('Not started|flow'), tone: 'plain' },
  learning: { label: msg('Learning|flow'), tone: 'accent' },
  done: { label: msg('Done|flow'), tone: 'success' },
};

export function FlowChip({ state }: { state: FlowState }) {
  const s = FLOW_STATE[state];
  return <span className={`chip ${s.tone}`}>{t(s.label)}</span>;
}

/** How late a group is: on time, early or late by days. */
export function Late({ days }: { days: number | null }) {
  if (days === null) return <span className="faint">{t('None')}</span>;
  if (days <= 0) return <span className="chip success">{days < 0 ? tn(-days, '{n} day early', '{n} days early') : t('On plan')}</span>;
  return <span className="chip warning">{tn(days, '{n} day late', '{n} days late')}</span>;
}

export function DelaysPage() {
  const [params, setParams] = useSearchParams();
  const course = params.get('course') ?? '';
  const [office, setOffice] = useOfficeParam();
  const courses = useAdminCourses();
  const groups = useCourseGroups(course, office);
  const setCourse = (v: string) =>
    setParams(
      (p) => {
        if (v) p.set('course', v);
        else p.delete('course');
        return p;
      },
      { replace: true },
    );
  const list = groups.data?.groups ?? [];
  const delayed = list.filter((g) => g.delay_lessons > 0).length;
  const late = list.filter((g) => (g.late_days ?? 0) > 0).length;
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={Hourglass} />
            {t('Course delays')}
          </h1>
          <p className="muted">
            {t('Where each group is in its course. Every extra stop a teacher adds is one lesson of delay; the expected end lays what is left on the group’s lesson days from today.')}
          </p>
        </div>
      </div>
      <div className="toolbar">
        <select className="select" aria-label={t('Course')} value={course} onChange={(e) => setCourse(e.target.value)}>
          <option value="">{t('Every course')}</option>
          {(courses.data?.courses ?? []).map((c) => (
            <option key={c.id} value={c.id}>
              {c.title}
            </option>
          ))}
        </select>
        <OfficeSelect value={office} onChange={setOffice} />
      </div>
      {groups.isPending ? (
        <Loading />
      ) : groups.isError ? (
        <ErrorNotice error={groups.error} />
      ) : list.length === 0 ? (
        <Empty>{t('No group studies a new course in these branches yet.')}</Empty>
      ) : (
        <>
          <div className="stats">
            <Stat value={list.length} label={t('Groups')} />
            <Stat value={delayed} label={t('With extra stops')} />
            <Stat value={late} label={t('Expected to end late')} />
          </div>
          <div className="panel">
            <div className="table-wrap">
              <table>
                <thead>
                  <tr>
                    <th>{t('Group')}</th>
                    <th>{t('Branch')}</th>
                    <th>{t('Course')}</th>
                    <th>{t('Teachers')}</th>
                    <th>{t('Now at')}</th>
                    <th className="num">{t('Lessons done')}</th>
                    <th className="num">{t('Extra stops')}</th>
                    <th>{t('Started')}</th>
                    <th>{t('Planned end')}</th>
                    <th>{t('Expected end')}</th>
                    <th>{t('Delay')}</th>
                  </tr>
                </thead>
                <tbody>
                  {list.map((g) => (
                    <Row key={g.group.id} g={g} />
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        </>
      )}
    </div>
  );
}

function Row({ g }: { g: CourseGroup }) {
  return (
    <tr>
      <td>
        <Link to={`/courses/groups/${g.group.id}`}>{g.group.name}</Link>
      </td>
      <td className="small">{g.office?.name ?? <span className="faint">{t('None')}</span>}</td>
      <td className="small">{g.course.title}</td>
      <td className="small">{g.teachers.map((x) => x.name).join(', ')}</td>
      <td className="small">
        {g.current ? (
          <>
            {g.current.title} <FlowChip state={g.current.state} />
          </>
        ) : (
          t('Finished')
        )}
      </td>
      <td className="num tabular">
        {g.lessons_done} / {g.lessons}
      </td>
      <td className="num tabular">
        {g.extra_stops}
        {g.open_reviews > 0 && (
          <div>
            <Link to="/courses/reviews" className="chip warning">
              {tn(g.open_reviews, '{n} to review', '{n} to review')}
            </Link>
          </div>
        )}
      </td>
      <td className="small nowrap">{g.started_on ? plainDate(g.started_on) : <span className="faint">{t('Not started|course')}</span>}</td>
      <td className="small nowrap">{g.planned_end ? plainDate(g.planned_end) : <span className="faint">{t('None')}</span>}</td>
      <td className="small nowrap">{g.expected_end ? plainDate(g.expected_end) : <span className="faint">{t('None')}</span>}</td>
      <td className="nowrap">
        <Late days={g.late_days} />
      </td>
    </tr>
  );
}
