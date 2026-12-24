import { Hourglass } from 'lucide-react';
import { Link, useParams } from 'react-router';

import { useCourseGroup, type CourseGroupDetail } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { msg, t, tn } from '../i18n';
import { dateTime, plainDate } from '../lib/dates';
import { FlowChip, Late } from './DelaysPage';
import { JumpEnds, JumpSize } from './ReviewsPage';

// A group's lesson flow (spec 42.3): its places in order with who moved each
// on and when, its extra stops, and every action its teachers took.

type Flow = CourseGroupDetail['flow'];
type Mark = Flow['places'][number]['started'];

const ACTION: Record<Flow['log'][number]['action'], string> = {
  start: msg('Started learning'),
  done: msg('Confirmed done'),
  extra_stop: msg('Added an extra stop'),
  undo: msg('Undid'),
  set: msg('Set the group’s lesson'),
};

function By({ mark }: { mark: Mark }) {
  if (!mark) return <span className="faint">{t('None')}</span>;
  return (
    <>
      {dateTime(mark.at)}
      <div className="faint">{mark.by_migration ? t('From the old count') : (mark.teacher?.name ?? t('Someone'))}</div>
    </>
  );
}

export function CourseGroupPage() {
  const id = Number(useParams().id);
  const q = useCourseGroup(id);
  if (q.isPending) return <Loading />;
  if (q.isError) return <ErrorNotice error={q.error} />;
  const d = q.data;
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <div className="small">
            <Link to="/courses">{t('Course delays')}</Link>
          </div>
          <h1>
            <PageIcon icon={Hourglass} />
            {d.group.name}
          </h1>
          <p className="muted">
            {d.course.title}
            {d.office ? `, ${d.office.name}` : ''}
            {d.teachers.length > 0 ? `, ${d.teachers.map((x) => x.name).join(', ')}` : ''}
          </p>
        </div>
      </div>
      {d.seeded && d.flow.seeded_lesson !== null && (
        <Notice tone="info">{t('The flow began from the old count at lesson {n}; the lessons before it are marked done by migration.', { n: d.flow.seeded_lesson })}</Notice>
      )}
      <div className="stats">
        <div className="stat">
          <b className="tabular">
            {d.lessons_done} / {d.lessons}
          </b>
          <span>{t('Lessons done')}</span>
        </div>
        <div className="stat">
          <b className="tabular">{d.lessons_outside}</b>
          <span>{t('Taught outside the app')}</span>
        </div>
        <div className="stat">
          <b>{d.extra_stops}</b>
          <span>{t('Extra stops')}</span>
        </div>
        <div className="stat">
          <b>{d.planned_end ? plainDate(d.planned_end) : t('None')}</b>
          <span>{t('Planned end')}</span>
        </div>
        <div className="stat">
          <b>{d.expected_end ? plainDate(d.expected_end) : t('None')}</b>
          <span>{t('Expected end')}</span>
        </div>
        <div className="stat">
          <b>
            <Late days={d.late_days} />
          </b>
          <span>{t('Delay')}</span>
        </div>
      </div>

      <div className="panel">
        <h2>{t('Places')}</h2>
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>{t('Place|flow')}</th>
                <th>{t('State')}</th>
                <th>{t('Started')}</th>
                <th>{t('Done|flow')}</th>
              </tr>
            </thead>
            <tbody>
              {d.flow.places.map((p) => (
                <tr key={p.id}>
                  <td>{p.kind === 'extra_stop' ? <b>{p.title}</b> : p.title}</td>
                  <td>
                    <FlowChip state={p.state} />
                  </td>
                  <td className="small nowrap">
                    <By mark={p.started} />
                  </td>
                  <td className="small nowrap">
                    <By mark={p.done} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>

      <div className="panel">
        <h2>{t('Lesson changes')}</h2>
        {d.jump_list.length === 0 ? (
          <Empty>{t('The group’s lesson was never set by hand.')}</Empty>
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{t('When')}</th>
                  <th>{t('Who')}</th>
                  <th>{t('Change|lesson')}</th>
                  <th>{t('Reason')}</th>
                  <th>{t('Delay')}</th>
                  <th>{t('State')}</th>
                </tr>
              </thead>
              <tbody>
                {d.jump_list.map((j) => (
                  <tr key={j.id} className={j.undone_at ? 'faint' : undefined}>
                    <td className="small nowrap">{dateTime(j.at)}</td>
                    <td className="small">{j.teacher ?? t('Someone')}</td>
                    <td className="small">
                      {j.setup ? t('Set up at {to}', { to: j.to_title }) : t('Moved from {from} to {to}', { from: j.from_title ?? t('None'), to: j.to_title })}{' '}
                      {!j.setup && <JumpSize jump={j.jump} />}
                    </td>
                    <td className="small">{j.reason}</td>
                    <td>
                      <JumpEnds j={j} />
                    </td>
                    <td className="small">
                      {j.undone_at ? t('Undone') : j.needs_review ? (j.reviewed_at ? t('Reviewed') : t('Waiting for review')) : t('None')}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      <div className="panel">
        <h2>{t('Extra stops')}</h2>
        {d.extra_stop_list.length === 0 ? (
          <Empty>{t('No extra stops: the group is on plan.')}</Empty>
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{t('Lesson')}</th>
                  <th>{t('Added')}</th>
                  <th className="num">{t('Review')}</th>
                  <th className="num">{t('Fresh set')}</th>
                  <th className="num">{t('Level check')}</th>
                  <th>{t('State')}</th>
                </tr>
              </thead>
              <tbody>
                {d.extra_stop_list.map((x) => (
                  <tr key={x.id}>
                    <td>
                      {t('Lesson {n}: {title}', { n: x.lesson, title: x.lesson_title })}
                      {x.notes.map((n) => (
                        <div key={n} className="faint small">
                          {n}
                        </div>
                      ))}
                    </td>
                    <td className="small nowrap">
                      {dateTime(x.created_at)}
                      <div className="faint">{x.teacher?.name ?? t('Someone')}</div>
                    </td>
                    <td className="num tabular">{x.review.length}</td>
                    <td className="num tabular">{x.fresh.length}</td>
                    <td className="num tabular">{x.level_check.length}</td>
                    <td>{x.removed_at ? <span className="chip plain">{t('Undone')}</span> : <FlowChip state={x.state} />}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      <div className="panel">
        <h2>
          {t('What the teachers did')} <span className="muted tabular">{tn(d.flow.log.length, '{n} action', '{n} actions')}</span>
        </h2>
        {d.flow.log.length === 0 ? (
          <Empty>{t('Nothing yet: no lesson has started.')}</Empty>
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{t('When')}</th>
                  <th>{t('What')}</th>
                  <th>{t('Place|flow')}</th>
                  <th>{t('Who')}</th>
                </tr>
              </thead>
              <tbody>
                {d.flow.log.map((a) => (
                  <tr key={a.id} className={a.undone_at ? 'faint' : undefined}>
                    <td className="small nowrap">{dateTime(a.at)}</td>
                    <td className="small">
                      {t(ACTION[a.action])}
                      {a.undone_at && <div className="faint">{t('Undone on {when}', { when: dateTime(a.undone_at) })}</div>}
                    </td>
                    <td className="small">{a.place_title}</td>
                    <td className="small">{a.by_migration ? t('From the old count') : (a.teacher?.name ?? t('Someone'))}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  );
}
