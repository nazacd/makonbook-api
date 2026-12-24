import { ShieldQuestionMark } from 'lucide-react';
import { useState } from 'react';
import { Link } from 'react-router';

import { describe } from '../api/client';
import { useCourseReviews, useJumpAction, useMe, type Jump } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon, useOfficeParam, OfficeSelect } from '../components/ui';
import { can } from '../lib/nav';
import { t, tn } from '../i18n';
import { dateTime, plainDate } from '../lib/dates';

// The large lesson changes to review (spec 42.6): a teacher who moves their
// group 3 lessons or more after its setup gives a reason; the change applies
// at once and waits here. A manager marks it reviewed, or undoes it while it
// is still the group's last action.

/** How far a change moved the group: forward or back, in lessons. */
export function JumpSize({ jump }: { jump: number }) {
  return (
    <span className={`chip ${Math.abs(jump) >= 3 ? 'warning' : 'plain'}`}>
      {jump >= 0 ? tn(jump, '{n} lesson forward', '{n} lessons forward') : tn(-jump, '{n} lesson back', '{n} lessons back')}
    </span>
  );
}

/** A change's planned and expected ends, before and after. */
export function JumpEnds({ j }: { j: Jump }) {
  const d = (s: string | null) => (s ? plainDate(s) : t('None'));
  return (
    <span className="small nowrap">
      {t('Expected end {before} → {after}', { before: d(j.before.expected_end), after: d(j.after.expected_end) })}
    </span>
  );
}

export function ReviewsPage() {
  const [all, setAll] = useState(false);
  const [office, setOffice] = useOfficeParam();
  const me = useMe().data;
  const q = useCourseReviews(all);
  const act = useJumpAction();
  const list = (q.data?.jumps ?? []).filter((j) => office === undefined || j.office?.id === office);
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={ShieldQuestionMark} />
            {t('Lesson changes to review')}
          </h1>
          <p className="muted">{t('A teacher who moves their group three lessons or more gives a reason. The change applies at once; check it here, or undo it while the group has not moved on.')}</p>
        </div>
      </div>
      <div className="toolbar">
        <label className="check">
          <input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} /> {t('Show the reviewed ones too')}
        </label>
        <OfficeSelect value={office} onChange={setOffice} />
      </div>
      {act.error ? <Notice tone="error">{describe(act.error)}</Notice> : null}
      {q.isPending ? (
        <Loading />
      ) : q.isError ? (
        <ErrorNotice error={q.error} />
      ) : list.length === 0 ? (
        <Empty>{t('Nothing to review.')}</Empty>
      ) : (
        <div className="panel">
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{t('When')}</th>
                  <th>{t('Group')}</th>
                  <th>{t('Teacher')}</th>
                  <th>{t('Change|lesson')}</th>
                  <th>{t('Reason')}</th>
                  <th>{t('Delay')}</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {list.map((j) => (
                  <tr key={j.id}>
                    <td className="small nowrap">{dateTime(j.at)}</td>
                    <td>
                      {me && can(me, 'courses') ? <Link to={`/courses/groups/${j.group.id}`}>{j.group.name}</Link> : j.group.name}
                      <div className="faint small">{j.office?.name}</div>
                    </td>
                    <td className="small">{j.teacher ?? t('Someone')}</td>
                    <td className="small">
                      {t('Moved from {from} to {to}', { from: j.from_title ?? t('None'), to: j.to_title })} <JumpSize jump={j.jump} />
                    </td>
                    <td className="small">{j.reason}</td>
                    <td>
                      <JumpEnds j={j} />
                    </td>
                    <td className="nowrap">
                      {j.undone_at ? (
                        <span className="chip plain">{t('Undone')}</span>
                      ) : j.reviewed_at ? (
                        <span className="chip success" title={j.reviewed_by ?? ''}>
                          {t('Reviewed')}
                        </span>
                      ) : (
                        <span className="toolbar">
                          <button type="button" className="btn small secondary" disabled={act.isPending || !me} onClick={() => act.mutate({ id: j.id, undo: false })}>
                            {t('Mark reviewed')}
                          </button>
                          <button
                            type="button"
                            className="btn small danger"
                            disabled={act.isPending || !me}
                            onClick={() => window.confirm(t('Put {group} back where it was before this change?', { group: j.group.name })) && act.mutate({ id: j.id, undo: true })}>
                            {t('Undo it')}
                          </button>
                        </span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}
    </div>
  );
}
