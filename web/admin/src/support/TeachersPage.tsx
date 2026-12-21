import { LifeBuoy } from 'lucide-react';
import { useEffect, useState } from 'react';
import { Link, useNavigate } from 'react-router';

import { useAddSupportTeacher, useSupportCandidates, useSupportTeachers } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { num, t, tx } from '../i18n';
import { Stars, subjectsText } from './common';

// The support teachers (spec 36.1): HolliHop has no mark for one, so the
// office chooses them among HolliHop's teachers, each for one branch; a
// branch admin only for their own.

export function SupportTeachersPage() {
  const list = useSupportTeachers();
  const navigate = useNavigate();
  const [adding, setAdding] = useState(false);
  const rows = list.data?.teachers ?? [];
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={LifeBuoy} />
            {t('Support teachers')}
          </h1>
          <p className="muted">
            {t(
              'Teachers who give support lessons to their branch’s students. HolliHop doesn’t mark them, so choose them here among HolliHop’s teachers. Students ask for a topic; the support teacher plans a session for it.',
            )}
          </p>
        </div>
        {!adding && (
          <button className="btn" onClick={() => setAdding(true)}>
            {t('Add a support teacher')}
          </button>
        )}
      </div>
      {adding && <AddTeacher onClose={() => setAdding(false)} />}
      {list.isPending ? (
        <Loading />
      ) : list.isError ? (
        <ErrorNotice error={list.error} />
      ) : rows.length === 0 ? (
        <div className="table-wrap">
          <Empty>{t('No support teachers in your branches yet.')}</Empty>
        </div>
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>{t('Teacher')}</th>
                <th>{t('Branch')}</th>
                <th>{t('Subjects')}</th>
                <th className="num">{t('Waiting|requests')}</th>
                <th className="num">{t('Planned')}</th>
                <th className="num">{t('Held')}</th>
                <th>{t('Rating')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {rows.map((x) => {
                const open = () => navigate(`/support/teachers/${x.id}`);
                return (
                  <tr key={x.id} className="clickable" tabIndex={0} onClick={open} onKeyDown={(k) => (k.key === 'Enter' || k.key === ' ') && open()} aria-label={t('{name}: open', { name: x.name })}>
                    <td>
                      <b>{x.name}</b>
                      {x.headline && <div className="small muted">{x.headline}</div>}
                    </td>
                    <td>{x.office.name}</td>
                    <td className="small">{subjectsText(x.subjects)}</td>
                    <td className="num">{x.waiting}</td>
                    <td className="num">{x.planned}</td>
                    <td className="num">{x.done}</td>
                    <td className="small">
                      {x.ratings > 0 ? (
                        <>
                          <Stars value={x.average} /> <span className="tabular">{num(x.average, { minimumFractionDigits: 1, maximumFractionDigits: 1 })}</span>{' '}
                          <span className="faint">({x.ratings})</span>
                        </>
                      ) : (
                        <span className="faint">{t('None yet')}</span>
                      )}
                    </td>
                    <td>
                      {!x.employed ? (
                        <span className="chip danger">{t('Left HolliHop')}</span>
                      ) : x.active ? (
                        <span className="chip success">{t('On')}</span>
                      ) : (
                        <span className="chip plain">{t('Off')}</span>
                      )}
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

function AddTeacher({ onClose }: { onClose: () => void }) {
  const [q, setQ] = useState('');
  const [debounced, setDebounced] = useState('');
  useEffect(() => {
    const timer = setTimeout(() => setDebounced(q.trim()), 250);
    return () => clearTimeout(timer);
  }, [q]);
  const found = useSupportCandidates(debounced);
  const add = useAddSupportTeacher();
  const navigate = useNavigate();
  const offices = found.data?.offices ?? [];
  const [office, setOffice] = useState<Record<number, number>>({});
  const mine = new Set(offices.map((o) => o.id));
  const officeOf = (c: { id: number; offices: { id: number }[] }) => office[c.id] ?? c.offices.find((o) => mine.has(o.id))?.id ?? offices[0]?.id ?? 0;
  return (
    <div className="panel">
      <div className="toolbar" style={{ justifyContent: 'space-between' }}>
        <h2 style={{ margin: 0 }}>{t('Add a support teacher')}</h2>
        <button className="btn secondary small" onClick={onClose}>
          {t('Close')}
        </button>
      </div>
      <p className="small muted">
        {t(
          'HolliHop’s working teachers who aren’t support teachers yet. You see the ones teaching in your branches and the ones teaching no group. They help the students of the branch you choose.',
        )}
      </p>
      <input
        className="input"
        type="search"
        autoFocus
        placeholder={t('Find a teacher by name')}
        value={q}
        onChange={(e) => setQ(e.target.value)}
        aria-label={t('Find a teacher')}
        style={{ maxWidth: 360 }}
      />
      {add.isError && <ErrorNotice error={add.error} title={t('Not added')} />}
      {found.isPending ? (
        <Loading />
      ) : found.isError ? (
        <ErrorNotice error={found.error} />
      ) : offices.length === 0 ? (
        <Notice tone="warning">{t('You have no branch to add support teachers to.')}</Notice>
      ) : found.data.candidates.length === 0 ? (
        <Empty>{debounced ? t('Nobody by that name.') : t('No teacher to add.')}</Empty>
      ) : (
        <div className="table-wrap" style={{ maxHeight: 420, overflow: 'auto' }}>
          <table>
            <thead>
              <tr>
                <th>{t('Teacher')}</th>
                <th>{t('Teaches at')}</th>
                <th>{t('Support teacher of')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {found.data.candidates.map((c) => (
                <tr key={c.id}>
                  <td>
                    <b>{c.name}</b>
                    <div className="small faint">HolliHop {c.id}</div>
                  </td>
                  <td className="small">{c.offices.length > 0 ? c.offices.map((o) => o.name).join(', ') : <span className="faint">{t('No group now')}</span>}</td>
                  <td>
                    <select className="select" value={officeOf(c)} aria-label={t('{name}: branch', { name: c.name })} onChange={(e) => setOffice({ ...office, [c.id]: Number(e.target.value) })}>
                      {offices.map((o) => (
                        <option key={o.id} value={o.id}>
                          {o.name}
                        </option>
                      ))}
                    </select>
                  </td>
                  <td className="num">
                    <button
                      className="btn small"
                      disabled={add.isPending}
                      onClick={() =>
                        add.mutate(
                          { teacher_id: c.id, office_id: officeOf(c), active: true, notice_hours: 2, subjects: [] },
                          { onSuccess: (d) => void navigate(`/support/teachers/${d.profile.id}`) },
                        )
                      }>
                      {t('Add')}
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <p className="small muted" style={{ margin: 0 }}>
        {tx('Not in the list? They must be in HolliHop and not fired; a teacher of another branch is added by that branch’s admin, or by a manager. See also {topics}.', {
          topics: <Link to="/support/topics">{t('the topics')}</Link>,
        })}
      </p>
    </div>
  );
}
